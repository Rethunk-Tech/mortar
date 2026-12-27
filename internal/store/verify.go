package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/archive"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// VerifyEvery is how long a verified item is left alone by the background pass.
const VerifyEvery = 7 * 24 * time.Hour

const (
	verifyFile   = "verify.json"
	manifestsDir = ".manifests"
)

type fileSum struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// hashRecord is the hash of every file of an item as it was when stored. It lives beside the store, not inside the
// item, so it is never copied into a profile.
type hashRecord struct {
	FormatVersion int                `json:"formatVersion"`
	Files         map[string]fileSum `json:"files"`
}

// Damage is how an item differs from what was recorded when it was stored.
type Damage struct {
	Missing []string `json:"missing"`
	Changed []string `json:"changed"`
	Extra   []string `json:"extra"`
}

// Empty reports that the item matches what was recorded.
func (d Damage) Empty() bool { return len(d.Missing)+len(d.Changed)+len(d.Extra) == 0 }

// Count is the number of files that differ.
func (d Damage) Count() int { return len(d.Missing) + len(d.Changed) + len(d.Extra) }

type verifyEntry struct {
	Verified time.Time `json:"verified"`
	Damage   *Damage   `json:"damage,omitempty"`
}

// verifyState maps game -> key -> the last verification.
type verifyState struct {
	FormatVersion int                               `json:"formatVersion"`
	Items         map[string]map[string]verifyEntry `json:"items"`
}

func (s *Store) manifestPath(game, key string) string {
	return filepath.Join(s.root, manifestsDir, game, key+".json")
}

func (s *Store) loadVerify() verifyState {
	st := verifyState{}
	if _, err := datadir.ReadJSON(filepath.Join(s.root, verifyFile), &st); err != nil {
		slog.Warn("store verify state unreadable, starting over", "err", err)
		st = verifyState{}
	}
	if st.Items == nil {
		st.Items = map[string]map[string]verifyEntry{}
	}
	for ref, e := range s.unsaved {
		if st.Items[ref.Game] == nil {
			st.Items[ref.Game] = map[string]verifyEntry{}
		}
		st.Items[ref.Game][ref.Key] = e
	}
	return st
}

func (s *Store) saveVerify(st verifyState) error {
	st.FormatVersion = datadir.FormatVersion
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return err
	}
	if err := datadir.WriteVersioned(filepath.Join(s.root, verifyFile), st); err != nil {
		return err
	}
	s.unsaved, s.savedAt = nil, time.Now()
	return nil
}

// verifySaveEvery spaces the writes of verify.json while many items are checked.
const verifySaveEvery = time.Second

// sumTree hashes every regular file under dir except the completion marker, keyed by slash-separated path.
func sumTree(ctx context.Context, dir string) (map[string]fileSum, error) {
	return sumTreeUntil(ctx.Err, dir)
}

// sumTreeUntil hashes every regular file under dir, stopping when stop returns an error.
func sumTreeUntil(stop func() error, dir string) (map[string]fileSum, error) {
	out := map[string]fileSum{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := stop(); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == CompleteMarker || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sum, err := safefs.HashFile(p, sha256.New())
		if err != nil {
			return err
		}
		out[rel] = fileSum{Size: info.Size(), SHA256: sum}
		return nil
	})
	return out, err
}

func diffSums(want, got map[string]fileSum) Damage {
	d := Damage{Missing: []string{}, Changed: []string{}, Extra: []string{}}
	for rel, w := range want {
		g, ok := got[rel]
		switch {
		case !ok:
			d.Missing = append(d.Missing, rel)
		case g != w:
			d.Changed = append(d.Changed, rel)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			d.Extra = append(d.Extra, rel)
		}
	}
	slices.Sort(d.Missing)
	slices.Sort(d.Changed)
	slices.Sort(d.Extra)
	return d
}

func (s *Store) writeManifest(game, key string, files map[string]fileSum) error {
	path := s.manifestPath(game, key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return datadir.WriteVersioned(path, hashRecord{FormatVersion: datadir.FormatVersion, Files: files})
}

// recordInstalled records the hashes of a freshly installed item and clears any earlier verdict on the key. A
// failure only means the item is baselined by its first verification instead.
func (s *Store) recordInstalled(game, key, dir string) {
	files, err := sumTreeUntil(func() error { return nil }, dir)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		err = s.writeManifest(game, key, files)
	}
	if err != nil {
		slog.Warn("store: record hashes", "game", game, "key", key, "err", err)
		_ = safefs.Remove(s.manifestPath(game, key))
	}
	st := s.loadVerify()
	if st.Items[game] != nil {
		delete(st.Items[game], key)
		if err := s.saveVerify(st); err != nil {
			slog.Warn("store: clear verification", "game", game, "key", key, "err", err)
		}
	}
}

// forget drops what is recorded about removed items.
func (s *Store) forget(game string, keys ...string) {
	for _, key := range keys {
		_ = safefs.Remove(s.manifestPath(game, key))
	}
	st := s.loadVerify()
	changed := false
	for _, key := range keys {
		if _, ok := st.Items[game][key]; ok {
			delete(st.Items[game], key)
			changed = true
		}
	}
	if changed {
		if err := s.saveVerify(st); err != nil {
			slog.Warn("store verify state", "err", err)
		}
	}
}

// RecordEdit updates the recorded hash of rel after Mortar itself changed that file from before, so Verify does not
// call the change damage. A file that already differed from its record keeps it.
func (s *Store) RecordEdit(game, key, rel string, before []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.folder(game, key)
	if err != nil {
		return err
	}
	var rec hashRecord
	found, err := datadir.ReadJSON(s.manifestPath(game, key), &rec)
	if err != nil || !found {
		return err
	}
	rel = filepath.ToSlash(rel)
	if rec.Files[rel] != (fileSum{Size: int64(len(before)), SHA256: fmt.Sprintf("%x", sha256.Sum256(before))}) {
		return nil
	}
	path := filepath.Join(dir, filepath.FromSlash(rel))
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	sum, err := safefs.HashFile(path, sha256.New())
	if err != nil {
		return err
	}
	rec.Files[rel] = fileSum{Size: info.Size(), SHA256: sum}
	return s.writeManifest(game, key, rec.Files)
}

// HasBaseline reports that hashes are recorded for the item, so Verify compares instead of recording.
func (s *Store) HasBaseline(game, key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var want hashRecord
	found, err := datadir.ReadJSON(s.manifestPath(game, key), &want)
	return err == nil && found
}

// BaselineFromArchive records the item's hashes from archivePath extracted the way an install extracts it, so the
// next Verify compares the stored files with the archive instead of with themselves. The caller vouches that the
// archive is the one the item came from.
func (s *Store) BaselineFromArchive(ctx context.Context, game, key, archivePath string) error {
	if err := checkKey(game, key); err != nil {
		return err
	}
	gdir := filepath.Join(s.root, blobsDir)
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(gdir, tempPrefix)
	if err != nil {
		return err
	}
	defer func() { _ = safefs.RemoveAll(tmp) }()
	if err := archive.Extract(archivePath, tmp); err != nil {
		return err
	}
	stripJunk(tmp)
	files, err := sumTree(ctx, tmp)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeManifest(game, key, files)
}

// Verify hashes the item's files and compares them with the hashes recorded when it was stored, reporting
// missing, changed and extra files. An item stored before hashes were recorded is baselined by its first
// verification, which cannot find earlier damage. The result is remembered for Damaged and VerifyDue.
func (s *Store) Verify(ctx context.Context, game, key string) (Damage, error) {
	d, err := s.VerifyDeferred(ctx, game, key)
	if err != nil {
		return d, err
	}
	return d, s.SaveVerdicts()
}

// SaveVerdicts writes the verdicts VerifyDeferred has not written yet.
func (s *Store) SaveVerdicts() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.unsaved) == 0 {
		return nil
	}
	return s.saveVerify(s.loadVerify())
}

// VerifyDeferred is Verify for a caller checking many items, which calls SaveVerdicts at the end: verify.json is
// rewritten only about once a second.
func (s *Store) VerifyDeferred(ctx context.Context, game, key string) (Damage, error) {
	s.mu.Lock()
	dir, err := s.folder(game, key)
	s.mu.Unlock()
	if err != nil {
		return Damage{}, err
	}
	got, err := sumTree(ctx, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Damage{}, usererr.Wrap(usererr.NotFound, &Error{Game: game, Key: key, Err: ErrNotFound})
	}
	if err != nil {
		return Damage{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var want hashRecord
	found, rerr := datadir.ReadJSON(s.manifestPath(game, key), &want)
	if rerr != nil {
		slog.Warn("store: hash record unreadable, recording again", "game", game, "key", key, "err", rerr)
		found = false
	}
	d := Damage{}
	if found {
		d = diffSums(want.Files, got)
	} else if err := s.writeManifest(game, key, got); err != nil {
		return Damage{}, err
	}
	entry := verifyEntry{Verified: time.Now().UTC()}
	if !d.Empty() {
		entry.Damage = &d
	}
	if s.unsaved == nil {
		s.unsaved = map[Ref]verifyEntry{}
	}
	s.unsaved[Ref{Game: game, Key: key}] = entry
	if time.Since(s.savedAt) < verifySaveEvery {
		return d, nil
	}
	return d, s.saveVerify(s.loadVerify())
}

// Damaged lists the game's items whose last verification found differences.
func (s *Store) Damaged(game string) map[string]Damage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Damage{}
	for key, e := range s.loadVerify().Items[game] {
		if e.Damage != nil {
			out[key] = *e.Damage
		}
	}
	return out
}

// Refs lists the complete store items, least recently verified first. With due set it leaves out those verified
// within VerifyEvery.
func (s *Store) Refs(due bool, now time.Time) ([]Ref, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, err := s.loadIndex()
	if err != nil {
		return nil, err
	}
	st := s.loadVerify()
	type aged struct {
		ref Ref
		at  time.Time
	}
	var all []aged
	for game, keys := range idx {
		for key, r := range keys {
			dir, err := s.destOf(game, key, r.Blob)
			if err != nil || !s.completeItem(dir) {
				continue
			}
			at := st.Items[game][key].Verified
			if due && now.Sub(at) < VerifyEvery {
				continue
			}
			all = append(all, aged{Ref{Game: game, Key: key}, at})
		}
	}
	slices.SortFunc(all, func(a, b aged) int { return a.at.Compare(b.at) })
	out := make([]Ref, len(all))
	for i, a := range all {
		out[i] = a.ref
	}
	return out, nil
}

// Quarantine sets a damaged item aside so a fresh copy can be stored under its key; restore puts it back when
// that fails. A copy that is not restored is a leftover temp folder, which Cleanup deletes.
func (s *Store) Quarantine(game, key string) (restore func() error, err error) {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, err := s.loadIndex()
	if err != nil {
		return nil, err
	}
	dir, err := s.locate(idx, game, key)
	if err != nil {
		return nil, err
	}
	aside := filepath.Join(filepath.Dir(dir), tempPrefix+"damaged-"+key)
	if err := safefs.RemoveAll(aside); err != nil {
		return nil, err
	}
	if err := safefs.Rename(dir, aside); err != nil {
		return nil, &Error{Game: game, Key: key, Err: err}
	}
	return func() error {
		s.installMu.Lock()
		defer s.installMu.Unlock()
		s.mu.Lock()
		defer s.mu.Unlock()
		if datadir.Exists(dir) {
			return nil
		}
		return safefs.Rename(aside, dir)
	}, nil
}
