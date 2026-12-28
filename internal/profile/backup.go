package profile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/scratch"

	"github.com/Rethunk-Tech/mortar/internal/loader/smapi/smapimanifest"
	"github.com/Rethunk-Tech/mortar/internal/usererr"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

// restoreDir holds a restored profile's mod config files until their mods are placed, by entry key: a mod restored
// from a backup is downloaded again, and its folder only exists once its store item does.
const restoreDir = "restore"

// maxBackupConfig caps one mod config file in a backup, as a share caps it.
const maxBackupConfig = 1 << 20

// backupTrees are the profile's own folders a backup carries whole: its history and the loader's config folders.
var backupTrees = []string{snapshotsDir, historyFilesDir}

// backupTreeRoots are backupTrees plus the profile's loader config folders, which depend on the profile's loader.
func backupTreeRoots(game string, p Profile) []string {
	return append(slices.Clone(backupTrees), loaderConfigRoots(game, p)...)
}

// backupFiles are the profile's own files a backup carries.
var backupFiles = []string{historyFile, snapshotKeysFile}

// Backup returns the profile and its files that are not mod files: history, snapshots and kept config captures, the
// cover, the loader's config folder, and each mod folder's .json config files (as mods/<key>/<path>), by slash path.
func (s *Store) Backup(game, id string) (Profile, map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, dir, err := s.readDir(game, id)
	if err != nil {
		return Profile{}, nil, err
	}
	files := map[string][]byte{}
	read := func(rel string) error {
		b, found, err := safefs.ReadFileIfExists(filepath.Join(dir, filepath.FromSlash(rel)))
		if found {
			files[rel] = b
		}
		return err
	}
	names := slices.Clone(backupFiles)
	if coverType(p.Cover) != "" {
		names = append(names, p.Cover)
	}
	for _, rel := range names {
		if err := read(rel); err != nil {
			return Profile{}, nil, err
		}
	}
	walk := func(root, prefix string, keep func(rel string, size int64) bool) error {
		err := safefs.WalkFiles(root, func(rel, path string, size int64) error {
			if !keep(rel, size) {
				return nil
			}
			b, err := safefs.ReadFile(path)
			files[prefix+rel] = b
			return err
		})
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, tree := range backupTreeRoots(game, p) {
		if err := walk(filepath.Join(dir, filepath.FromSlash(tree)), tree+"/", func(string, int64) bool { return true }); err != nil {
			return Profile{}, nil, err
		}
	}
	modsDir := datadir.ModsDirOf(dir)
	for _, e := range p.Entries {
		if e.Source.Bundled() || e.IsOverlay() || !e.hasFolder() {
			continue
		}
		folder := liveEntryDir(modsDir, e.Key)
		err := walk(folder, "mods/"+e.Key+"/", func(rel string, size int64) bool {
			return modConfigRel(rel) && size <= maxBackupConfig
		})
		if err != nil {
			return Profile{}, nil, err
		}
	}
	return p, files, nil
}

// BackupDirs are the folders a backup of p carries whole, by the slash prefix their files go under in it: the store
// item of each entry keep chooses (store/<key>/), and the profile's saves folder when it keeps its own (saves/). A
// folder that is not there is left out.
func (s *Store) BackupDirs(game string, p Profile, keep func(Entry) bool) (map[string]string, error) {
	out := map[string]string{}
	for _, e := range p.Entries {
		if e.Source.Bundled() || !keep(e) {
			continue
		}
		dir, err := s.items.Dir(game, e.StoreKey())
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out["store/"+e.StoreKey()+"/"] = dir
	}
	if p.SeparateSaves {
		dir, err := s.SavesFolder(game, p.ID)
		if err != nil {
			return nil, err
		}
		if datadir.Exists(dir) {
			out[savesPrefix] = dir
		}
	}
	return out, nil
}

const savesPrefix = "saves/"

// ChangedPrefix is where a backup carries the changed and adopted copies of a profile's files, by their path below the
// profile's root: they are the player's data and exist nowhere else.
const ChangedPrefix = "changed/"

// legacyStagedDir is where earlier releases staged the changed copies inside the profile and left them.
const legacyStagedDir = ".backup-changed"

// StageChanged copies the profile's changed and adopted files (see ChangedFiles) into a scratch folder of this
// backup's own and returns it, "" when there are none. The caller deletes it.
func (s *Store) StageChanged(game, id string) (stage string, err error) {
	rels, err := s.ChangedFiles(game, id)
	if err != nil {
		return "", err
	}
	_, dir, err := s.readDir(game, id)
	if err != nil {
		return "", err
	}
	if err := safefs.RemoveAll(filepath.Join(dir, legacyStagedDir)); err != nil || len(rels) == 0 {
		return "", err
	}
	stage, err = scratch.DirIn(s.dataDir, "mortar-backup-")
	if err != nil {
		return "", err
	}
	for _, rel := range rels {
		to := filepath.Join(stage, filepath.FromSlash(rel))
		if err = datadir.MkdirParent(to); err == nil {
			err = datadir.CopyFile(filepath.Join(dir, filepath.FromSlash(rel)), to)
		}
		if err != nil {
			return "", errors.Join(err, safefs.RemoveAll(stage))
		}
	}
	return stage, nil
}

// ChangedSize is how many bytes StageChanged would copy.
func (s *Store) ChangedSize(game, id string) (int64, error) {
	rels, err := s.ChangedFiles(game, id)
	if err != nil {
		return 0, err
	}
	_, dir, err := s.readDir(game, id)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, rel := range rels {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return 0, err
		}
		n += info.Size()
	}
	return n, nil
}

// ChangedFiles lists, by slash path below the profile's root, the files in the profile's content folder that SyncPackages
// did not lay out as they are now (a mod rewrote one, or one was adopted from the shared folder) and the copies held
// under changed/ for packages that are switched off.
func (s *Store) ChangedFiles(game, id string) ([]string, error) {
	_, dir, err := s.readDir(game, id)
	if err != nil {
		return nil, err
	}
	return ChangedFilesIn(game, dir)
}

// ChangedFilesIn is ChangedFiles for the profile folder dir.
func ChangedFilesIn(game, dir string) ([]string, error) {
	info, ok := components.Game(game)
	if !ok || info.Deploy != components.DeployProfile {
		return nil, nil
	}
	t, ok := info.Target("mods")
	if !ok {
		return nil, nil
	}
	rec := readPlaced(dir)
	var out []string
	for _, root := range []string{t.ProfileFolder(), changedDir} {
		err := safefs.WalkFiles(filepath.Join(dir, filepath.FromSlash(root)), func(rel, file string, _ int64) error {
			rel = strings.TrimSuffix(root, "/") + "/" + rel
			if r, placed := rec[rel]; placed && !changedSince(r, file) {
				return nil
			}
			out = append(out, rel)
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	slices.Sort(out)
	return out, nil
}

// restoreChangedFiles puts a backup's changed copies into a restored profile, where SyncPackages keeps them.
func (s *Store) restoreChangedFiles(game, id, from string) error {
	if from == "" {
		return nil
	}
	_, dir, err := s.readDir(game, id)
	if err != nil {
		return err
	}
	var written []string
	err = safefs.WalkFiles(from, func(rel, path string, _ int64) error {
		rel = filepath.ToSlash(rel)
		// A backup stages whatever a mod wrote during play, binary state included, so the location rule applies and the
		// file-type one does not; a path outside changed/ or the content folder still never lands.
		if !ValidChangedLocation(game, rel) || linkOnPath(dir, rel) {
			return fmt.Errorf("the backup holds a changed file the profile cannot take: %s", rel)
		}
		to := filepath.Join(dir, filepath.FromSlash(rel))
		if err := datadir.MkdirParent(to); err != nil {
			return err
		}
		written = append(written, rel)
		return datadir.CopyFile(path, to)
	})
	if err != nil {
		return err
	}
	return s.markCopiesChanged(game, id, dir, written)
}

type progressKey struct{}

// WithProgress has RestoreBackup call fn as it gets through a backup's store items, then its mods.
func WithProgress(ctx context.Context, fn func(done, total int)) context.Context {
	return context.WithValue(ctx, progressKey{}, fn)
}

func reportProgress(ctx context.Context, done, total int) {
	if fn, ok := ctx.Value(progressKey{}).(func(int, int)); ok {
		fn(done, total)
	}
}

// flushUnder syncs files written below root without their own fsync, and the folders that hold them, so it runs before
// anything records that they are there.
func flushUnder(root string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var dirs []string
	for _, f := range files {
		for d := filepath.Dir(f); !seen[d]; d = filepath.Dir(d) {
			seen[d] = true
			dirs = append(dirs, d)
			if d == root || d == filepath.Dir(d) {
				break
			}
		}
	}
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	return safefs.Flush(root, files, dirs)
}

// writeNoSync replaces path with data, leaving the flush to flushUnder.
func writeNoSync(path string, data []byte) error {
	return safefs.WriteStreamNoSync(path, 0o600, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// RestoreBackup makes a new profile from a backup, under a name no profile of the game has, and returns it with the entries
// whose store items are missing here, which the caller downloads again. Every setting and entry of p comes back except
// the bundled entries, which are this computer's own. A mod's config files wait in restore/ until its folder is placed.
//
// dirs are the backup's folders as BackupDirs names them, already unpacked: each store item is added to the store
// first, so its entry is not missing, and the saves become the new profile's own. A mod whose files cannot be placed
// stays in the profile and is returned as unplaced. Cancelling ctx leaves no new profile.
func (s *Store) RestoreBackup(ctx context.Context, game string, p Profile, files map[string][]byte, dirs map[string]string) (made Profile, missing, unplaced []Entry, err error) {
	// A backup is a file from anywhere and a bad key is never an honest one, so the whole restore is refused rather than
	// the entry quietly dropped.
	for _, e := range p.Entries {
		if !e.namesLocal() {
			return Profile{}, nil, nil, usererr.Wrap(usererr.Invalid, fmt.Errorf("the backup holds a mod named %q, which leaves the mods folder", e.Key))
		}
	}
	for rel, data := range files {
		if !backupPath(game, rel, p, len(data)) {
			return Profile{}, nil, nil, fmt.Errorf("the backup holds %q, which is not a profile file", rel)
		}
	}
	added := 0
	for prefix, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return Profile{}, nil, nil, err
		}
		if prefix == savesPrefix || prefix == ChangedPrefix {
			continue
		}
		key, ok := strings.CutPrefix(strings.TrimSuffix(prefix, "/"), "store/")
		if !ok || !slices.ContainsFunc(p.Entries, func(e Entry) bool { return e.StoreKey() == key && !e.Source.Bundled() }) {
			return Profile{}, nil, nil, fmt.Errorf("the backup holds %q, which is no entry's store item", prefix)
		}
		if err := s.items.AddBackupDir(ctx, game, key, dir); err != nil {
			return Profile{}, nil, nil, err
		}
		added++
		reportProgress(ctx, added, len(dirs))
	}
	all, err := s.listOK(game)
	if err != nil {
		return Profile{}, nil, nil, err
	}
	created, err := s.Create(game, UniqueName(Names(all), p.Name))
	if err != nil {
		return Profile{}, nil, nil, err
	}
	out, missing, unplaced, err := s.restoreInto(ctx, game, created, p, files, dirs[savesPrefix])
	if err == nil {
		err = s.restoreChangedFiles(game, created.ID, dirs[ChangedPrefix])
	}
	if err != nil {
		return Profile{}, nil, nil, errors.Join(err, s.Delete(game, created.ID))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	placed, err := s.replaceTrayLocked(game, out.ID)
	if err != nil {
		return placed, missing, unplaced, err
	}
	return placed, missing, unplaced, nil
}

// restoredFields is the new profile cur with the fields of a backup's profile p that are only data. A field that
// names a program, a place on this computer or a launch command (the prefix and environment of the profile and of its
// presets, the install, the folder link, the setting overrides) stays cur's: a backup is a file from anywhere, and
// nothing it says may choose what Play runs. A field added to Profile is local until it is listed here.
func restoredFields(cur, p Profile) Profile {
	out := cur
	out.Notes, out.Cover = p.Notes, p.Cover
	out.IntentSince, out.IntentOffered, out.LastChange = p.IntentSince, p.IntentOffered, p.LastChange
	out.Groups, out.Origin, out.ImportedFrom, out.Collection, out.CopyOf = p.Groups, p.Origin, p.ImportedFrom, p.Collection, p.CopyOf
	out.Color, out.Icon, out.Favourite = p.Color, p.Icon, p.Favourite
	out.ModOrder = slices.Clone(p.ModOrder)
	out.LaunchOptions, out.DefaultLaunchPreset = p.LaunchOptions, p.DefaultLaunchPreset
	out.LaunchPresets = slices.Clone(p.LaunchPresets)
	for i := range out.LaunchPresets {
		out.LaunchPresets[i].LaunchPrefix, out.LaunchPresets[i].LaunchEnv = "", ""
	}
	out.ModsUpTo, out.SeparateSaves, out.Server, out.TestCopies = p.ModsUpTo, p.SeparateSaves, p.Server, p.TestCopies
	out.CacheSet, out.Loader, out.Modpack = p.CacheSet, p.Loader, p.Modpack
	return out
}

func (s *Store) restoreInto(ctx context.Context, game string, created, p Profile, files map[string][]byte, saves string) (made Profile, missing, unplaced []Entry, err error) {
	s.mu.Lock()
	locked := true
	unlock := func() {
		if locked {
			s.mu.Unlock()
			locked = false
		}
	}
	defer unlock()
	cur, dir, err := s.readDir(game, created.ID)
	if err != nil {
		return Profile{}, nil, nil, err
	}
	out := restoredFields(cur, p)
	out.Created, out.Updated = time.Now().UTC().Truncate(time.Second), time.Now().UTC().Truncate(time.Second)
	if _, ok := files[p.Cover]; !ok || coverType(p.Cover) == "" {
		out.Cover = ""
	}
	out.Entries = slices.DeleteFunc(slices.Clone(cur.Entries), func(e Entry) bool { return !e.Source.Bundled() })
	for _, e := range p.Entries {
		if e.Source.Bundled() {
			continue
		}
		out.Entries = append(out.Entries, e)
		if _, err := s.items.Path(game, e.StoreKey()); err != nil {
			missing = append(missing, e)
		}
	}
	var written []string
	for rel, data := range files {
		if key, rest, ok := strings.Cut(strings.TrimPrefix(rel, "mods/"), "/"); ok && strings.HasPrefix(rel, "mods/") {
			rel = restoreDir + "/" + key + "/" + rest
		}
		to := filepath.Join(dir, filepath.FromSlash(rel))
		if err := datadir.MkdirParent(to); err != nil {
			return Profile{}, nil, nil, err
		}
		if err := writeNoSync(to, data); err != nil {
			return Profile{}, nil, nil, err
		}
		written = append(written, to)
	}
	if err := flushUnder(dir, written); err != nil {
		return Profile{}, nil, nil, err
	}
	if err := writeProfile(dir, out); err != nil {
		return Profile{}, nil, nil, err
	}
	// Mods whose store items are here already, or came in the backup, are placed now; the rest arrive with their
	// downloads.
	unlock()
	if unplaced, err = s.placeRestored(ctx, game, out, missing); err != nil {
		return Profile{}, nil, nil, err
	}
	if saves != "" {
		if err := datadir.CopyTree(saves, filepath.Join(dir, "saves")); err != nil {
			return Profile{}, nil, nil, err
		}
	}
	return out, missing, unplaced, nil
}

// placeRestored places the mods of p whose store items are here, returning those whose files cannot be. It takes
// s.mu for one mod at a time, so a large restore does not stall every other profile change.
func (s *Store) placeRestored(ctx context.Context, game string, out Profile, missing []Entry) (unplaced []Entry, err error) {
	for i, e := range out.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reportProgress(ctx, i, len(out.Entries))
		if e.Source.Bundled() || e.IsOverlay() || !e.hasFolder() || slices.ContainsFunc(missing, func(m Entry) bool { return m.Key == e.Key }) {
			continue
		}
		if err := s.placeOne(game, out.ID, e.Key); err != nil {
			if safefs.IsDiskFull(err) {
				return nil, fmt.Errorf("place %s: %w", e.Key, err)
			}
			slog.Warn("restore: mod not placed", "game", game, "key", e.Key, "err", err)
			unplaced = append(unplaced, e)
		}
	}
	return unplaced, nil
}

// placeOne places the entry key as the profile holds it now; one removed or already placed since the restore began
// is left alone.
func (s *Store) placeOne(game, id, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, dir, err := s.readDir(game, id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(p.Entries, func(e Entry) bool { return e.Key == key })
	if i < 0 || entryDirExists(datadir.ModsDirOf(dir), key) {
		return nil
	}
	return s.placeEntry(game, dir, p, p.Entries[i])
}

// modConfigRel reports whether rel, below a mod's folder in the profile, is a config file a backup carries: a .json
// that is not the package manifest.
func modConfigRel(rel string) bool {
	return strings.EqualFold(filepath.Ext(rel), ".json") && !strings.EqualFold(filepath.Base(rel), smapimanifest.FileName)
}

// backupPath reports whether rel, a file of size bytes, is a file a backup of p may carry.
func backupPath(game, rel string, p Profile, size int) bool {
	if !isLocalRel(rel) {
		return false
	}
	if slices.Contains(backupFiles, rel) || (rel == p.Cover && coverType(rel) != "") {
		return true
	}
	if slices.ContainsFunc(backupTreeRoots(game, p), func(t string) bool { return strings.HasPrefix(rel, t+"/") }) {
		return true
	}
	key, rest, ok := strings.Cut(strings.TrimPrefix(rel, "mods/"), "/")
	return ok && strings.HasPrefix(rel, "mods/") && rest != "" && modConfigRel(rest) && size <= maxBackupConfig &&
		slices.ContainsFunc(p.Entries, func(e Entry) bool { return e.Key == key })
}

// applyRestored lays the config files a restore kept for the entry key over its newly placed folder, then drops them.
func applyRestored(dir, modsDir, key string) error {
	src := filepath.Join(dir, restoreDir, key)
	if !datadir.Exists(src) {
		return nil
	}
	dst := liveEntryDir(modsDir, key)
	var written []string
	err := safefs.WalkRegular(src, func(path string, _ fs.DirEntry) error {
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		b, err := safefs.ReadFile(path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if err := datadir.MkdirParent(to); err != nil {
			return err
		}
		written = append(written, to)
		return writeNoSync(to, b)
	})
	if err == nil {
		// The kept copies go only once the placed ones are on disk.
		err = flushUnder(dst, written)
	}
	if err != nil {
		return err
	}
	if err := safefs.RemoveAll(src); err != nil {
		return err
	}
	// The folder goes once the last mod it waited for is placed; until then it still holds the others.
	if left, err := os.ReadDir(filepath.Join(dir, restoreDir)); err == nil && len(left) == 0 {
		return safefs.RemoveAll(filepath.Join(dir, restoreDir))
	}
	return nil
}
