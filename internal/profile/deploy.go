package profile

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/deploy"
	"github.com/Rethunk-Tech/mortar/internal/installer"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

// placedFile records, in the profile's root, the files SyncPackages put there, so it can take them away again.
const placedFile = ".mortar-packages.json"

// packageFiles are the files the profile's enabled packages lay out below the profile's root, by slash path, each the
// package that wins it (lowest priority first, so a later entry overrides), and how many files each entry wins over an
// earlier one.
func (s *Store) packageFiles(gameID, id string) (files map[string]packageFile, wins map[string]int, err error) {
	return s.packageFilesWith(gameID, id, false)
}

// packageFilesWith is packageFiles, with the entries marked DevOnly laid out too when withDev.
func (s *Store) packageFilesWith(gameID, id string, withDev bool) (files map[string]packageFile, wins map[string]int, err error) {
	info, ok := components.Game(gameID)
	if !ok || info.Deploy != components.DeployProfile {
		return nil, map[string]int{}, nil
	}
	p, dir, err := s.readDir(gameID, id)
	if err != nil {
		return nil, nil, err
	}
	set := packageSet{files: map[string]packageFile{}, wins: map[string]int{}, byFold: map[string]string{}}
	for _, e := range p.Entries {
		if e.IsOverlay() || !e.HasPackageEnabled() || e.isTrayEntry() || (e.DevOnly && !withDev) {
			continue
		}
		if err := s.addEntryFiles(&set, info, dir, gameID, id, e); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", entryLabel(e), err)
		}
	}
	return set.files, set.wins, nil
}

// packageSet is the files laid out so far by the entries before the one being added.
type packageSet struct {
	files  map[string]packageFile
	wins   map[string]int
	byFold map[string]string
}

// add lays rel out from src for the entry key; a file the entries before it laid out is replaced.
func (ps *packageSet) add(key, rel, src string) error {
	if !isLocalRel(rel) {
		return fmt.Errorf("%s leaves the profile", rel)
	}
	// A later entry's file replaces an earlier one that differs only in case: both are one file on Windows.
	fold := safefs.FoldCase(rel)
	var beaten []string
	if prev, taken := ps.byFold[fold]; taken {
		beaten = append(slices.Clone(ps.files[prev].beaten), ps.files[prev].key)
		delete(ps.files, prev)
		ps.wins[key]++
	}
	ps.byFold[fold] = rel
	ps.files[rel] = packageFile{src: src, key: key, beaten: beaten}
	return nil
}

// itemLayout is where an entry's store item is read from and the files it lays out. It is kept, since listing every
// package's files is the cost of laying a profile out and an item never changes: the store folder, which names its
// content and chosen root, what the store records about it and the FOMOD choices are all that decide it.
type itemLayout struct {
	dir   string
	files []installer.File
}

func (s *Store) itemLayout(gameID, id string, e Entry) (itemLayout, error) {
	key := e.StoreKey()
	var cacheKey string
	if s.items != nil {
		if dir, err := s.items.Path(gameID, key); err == nil {
			source, pkg, _, _ := s.items.Meta(gameID, key)
			cacheKey = fmt.Sprintf("%q %q %d %q %q %q %v", gameID, dir, itemStamp(dir), source, pkg, s.items.Name(gameID, key), e.Fomod)
		}
	}
	if v, ok := s.layouts.Load(cacheKey); ok && cacheKey != "" {
		if l, ok := v.(itemLayout); ok {
			return l, nil
		}
	}
	arch, l, driver, err := s.layoutOf(gameID, id, key, e.Fomod)
	if err != nil {
		return itemLayout{}, err
	}
	out := itemLayout{dir: arch.Dir, files: l.Files}
	// A FOMOD's conditions read what else is installed, so it is evaluated every time.
	if cacheKey != "" && driver != "fomod" {
		s.layouts.Store(cacheKey, out)
	}
	return out, nil
}

// itemStamp tells one copy of a store item's folder from the next: a repair puts a fresh copy under the same name.
func itemStamp(dir string) int64 {
	info, err := os.Stat(filepath.Join(dir, store.CompleteMarker))
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

// addEntryFiles lays out the files of the entry e, converted to a REDmod when it was.
func (s *Store) addEntryFiles(set *packageSet, info components.GameInfo, dir, gameID, id string, e Entry) error {
	arch, err := s.itemLayout(gameID, id, e)
	if err != nil {
		return err
	}
	ginfo := installerGame(gameID)
	layoutFiles, generated := s.convertedLayout(gameID, e, arch.files)
	for _, f := range layoutFiles {
		if (e.File != "" && f.Rel != e.File) || ginfo.IsShared(f.Target) {
			continue
		}
		src := filepath.Join(arch.dir, filepath.FromSlash(f.Src))
		if f.Zip {
			if src, err = zipCached(dir, e.StoreKey(), src); err != nil {
				return err
			}
		}
		if err := set.add(e.Key, path.Join(targetPrefix(info, f.Target), path.Clean(f.Rel)), src); err != nil {
			return err
		}
	}
	if generated == nil {
		return nil
	}
	src, err := writeGenerated(dir, e.Key, generated.Info)
	if err != nil {
		return err
	}
	return set.add(e.Key, path.Join(targetPrefix(info, installer.TargetMods), generated.InfoRel), src)
}

// zipsDir holds, in the profile's root, the zips built from the store items of the mods a zip-only loader reads, which
// are what the profile's mods folder is filled from.
const zipsDir = ".mortar-zips"

// zipSeq makes concurrent builds of one zip write to different temp files.
var zipSeq atomic.Uint64

// zipCached is the zip of the store item folder src, built once per store key because an item never changes.
func zipCached(dir, key, src string) (string, error) {
	zp := filepath.Join(dir, zipsDir, key+".zip")
	if safefs.IsFile(zp) {
		return zp, nil
	}
	tmp := fmt.Sprintf("%s.%d-%d.tmp", strings.TrimSuffix(zp, ".zip"), os.Getpid(), zipSeq.Add(1))
	if err := installer.ZipDir(src, tmp); err != nil {
		_ = safefs.Remove(tmp)
		return "", err
	}
	return zp, safefs.Rename(tmp, zp)
}

// staleTmpAge is how old a zip build's temp file must be before pruneZips treats it as a crash leftover.
const staleTmpAge = time.Hour

// pruneZips removes the cached zips none of files lays out any more. It runs under the profile's layout lock, which
// the read-only queries that also build zips do not hold, so a temp file is removed only once it is too old to be an
// in-flight build's.
func pruneZips(dir string, files map[string]packageFile) {
	keep := map[string]bool{}
	for _, f := range files {
		if filepath.Dir(f.src) == filepath.Join(dir, zipsDir) {
			keep[filepath.Base(f.src)] = true
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, zipsDir))
	if err != nil {
		return
	}
	for _, e := range entries {
		if keep[e.Name()] {
			continue
		}
		if strings.HasSuffix(e.Name(), ".tmp") {
			if info, err := e.Info(); err != nil || time.Since(info.ModTime()) < staleTmpAge {
				continue
			}
		}
		_ = safefs.Remove(filepath.Join(dir, zipsDir, e.Name()))
	}
}

// packageFile is a file a package lays out: where it is read from, the entry that wins it, and the entries before it
// that ship the same file, in package order.
type packageFile struct {
	src, key string
	beaten   []string
}

func targetPrefix(info components.GameInfo, id string) string {
	t, _ := info.Target(id)
	return t.ProfileFolder()
}

// PackageFileOwners maps each file the enabled packages lay out below the profile's root, by slash path, to the key
// of the entry whose copy is there. A game that is redirected has none.
func (s *Store) PackageFileOwners(gameID, id string) (map[string]string, error) {
	files, _, err := s.packageFiles(gameID, id)
	owners := make(map[string]string, len(files))
	for rel, f := range files {
		owners[rel] = f.key
	}
	return owners, err
}

// FileConflict is a file two or more enabled packages ship: the entry that wins it and the entries it beats. A later
// entry in the profile's package order replaces an earlier one's copy.
type FileConflict struct {
	Path   string   `json:"path"`
	Winner string   `json:"winner"`
	Beaten []string `json:"beaten"`
}

// FileConflicts lists the files more than one enabled package ships, by path. A game that is redirected has none.
func (s *Store) FileConflicts(gameID, id string) ([]FileConflict, error) {
	files, _, err := s.packageFiles(gameID, id)
	if err != nil {
		return nil, err
	}
	var out []FileConflict
	for rel, f := range files {
		if len(f.beaten) > 0 {
			out = append(out, FileConflict{Path: rel, Winner: f.key, Beaten: f.beaten})
		}
	}
	slices.SortFunc(out, func(a, b FileConflict) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// PackageOverrides counts, for each entry key, the files it wins over an earlier package. A game that is
// redirected holds its mods in the profile's mods folder and has none.
func (s *Store) PackageOverrides(gameID, id string) (map[string]int, error) {
	_, wins, err := s.packageFiles(gameID, id)
	return wins, err
}

// changedDir holds, by slash path, the changed copies of files whose package is no longer laid out (switched off,
// replaced by an update that dropped the file, or removed), so the settings a mod saved come back with the mod.
const changedDir = "changed"

// replacedDir holds, by slash path, the unrecorded copies SyncPackages moved aside for a package's file. Nothing restores
// them: they are what an older install left, not settings the player made.
const replacedDir = "replaced"

// placedRec is what SyncPackages recorded of a file it placed: the hash of the bytes, and the size and modification
// time the profile's copy had right after, so a later sync tells a copy a mod or the player changed (written back
// from the shared folder, adopted, or edited) from one it laid out.
type placedRec struct {
	Hash  string `json:"h"`
	Size  int64  `json:"s"`
	MTime int64  `json:"t"`
	// Key is the entry that laid the file out, so a later sync can tell a file an update of that entry dropped from
	// one whose entry was switched off or removed.
	Key string `json:"k,omitempty"`
}

func readPlaced(dir string) map[string]placedRec {
	prev := map[string]placedRec{}
	if b, err := safefs.ReadFile(filepath.Join(dir, placedFile)); err == nil {
		if json.Unmarshal(b, &prev) != nil {
			prev = map[string]placedRec{}
		}
	}
	return prev
}

// changedSince reports a placed file whose content is no longer what was recorded.
func changedSince(rec placedRec, dst string) bool {
	st, err := os.Stat(dst)
	if err != nil {
		return false
	}
	if st.Size() == rec.Size && st.ModTime().UnixNano() == rec.MTime {
		return false
	}
	h, err := safefs.HashFile(dst, sha256.New())
	return err != nil || h != rec.Hash
}

// pending is the record written before a file is placed: the hash it will have, and no size, so a crash between the
// copy and the full record still lets a later sync tell the file's own bytes from anyone else's.
func pending(hash string) placedRec { return placedRec{Hash: hash, Size: -1} }

func recordOf(hash, dst string) (placedRec, error) {
	h := hash
	st, err := os.Stat(dst)
	if err != nil {
		return placedRec{}, err
	}
	return placedRec{Hash: h, Size: st.Size(), MTime: st.ModTime().UnixNano()}, nil
}

// syncPackages lays the enabled packages' files out in the profile, where the loader reads them, and takes away the
// files of packages no longer enabled. A package's config file is taken when the package brings or changes it
// (seedConfigs), and the player's later edits stay. So does any other file a mod or the player changed since it was laid out (a script mod's saved
// settings): it is never overwritten from the store, and when its package goes away it is held under `changed/` and
// comes back with the package. A file with no record that differs from the package's is an older install's leftover: the
// package's file replaces it and the old bytes are kept under `replaced/`. A game that is redirected has nothing to sync.
func (s *Store) syncPackages(gameID, id string, withDev bool) error {
	l := s.bg.lock(syncKey(gameID, id))
	l.Lock()
	defer l.Unlock()
	files, _, err := s.packageFilesWith(gameID, id, withDev)
	if err != nil || files == nil {
		return err
	}
	p, dir, err := s.readDir(gameID, id)
	if err != nil {
		return err
	}
	pruneZips(dir, files)
	if err := s.parkModConfigs(gameID, p, dir); err != nil {
		return err
	}
	run := &syncRun{dir: dir, files: files, prev: readPlaced(dir), succ: successors(p), srcHash: map[string]string{}}
	run.next = maps.Clone(run.prev)
	gone, kept, err := run.dropStale(s.oldFilesMode(gameID))
	if err != nil {
		return err
	}
	if err := run.holdAdopted(gone, kept); err != nil {
		return err
	}
	s.expireHeldCopies(dir)
	roots := loaderConfigRoots(gameID, p)
	if err := run.nameAhead(roots); err != nil {
		return err
	}
	stampOwners(run.next, files)
	if err := writePlaced(dir, run.next); err != nil {
		return err
	}
	defer run.discardStaged()
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if isConfig(rel, roots) {
			continue
		}
		if err := run.place(rel); err != nil {
			return err
		}
	}
	if err := run.commitStaged(); err != nil {
		return err
	}
	if err := seedConfigs(dir, p, roots, files); err != nil {
		return err
	}
	stampOwners(run.next, files)
	return writePlaced(dir, run.next)
}

// syncRun is the state of one syncPackages pass: prev is the placed record at the start, next what is written back.
type syncRun struct {
	dir     string
	files   map[string]packageFile
	prev    map[string]placedRec
	next    map[string]placedRec
	succ    map[string]string
	srcHash map[string]string
	// staged are the files copied beside their destination, waiting for commitStaged.
	staged []string
}

// stagedSuffix names a copy that is not yet known to be on disk.
const stagedSuffix = ".mortar-new"

// commitStaged flushes the staged copies, renames them into place, flushes the renames and only then records them, so
// the record never names a file a crash could leave short.
func (r *syncRun) commitStaged() error {
	dsts := make([]string, len(r.staged))
	tmps := make([]string, len(r.staged))
	for i, rel := range r.staged {
		dsts[i] = filepath.Join(r.dir, filepath.FromSlash(rel))
		tmps[i] = dsts[i] + stagedSuffix
	}
	if err := flushUnder(r.dir, tmps); err != nil {
		return err
	}
	for i := range dsts {
		// An empty folder in the way goes too.
		if err := safefs.Remove(dsts[i]); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := safefs.Rename(tmps[i], dsts[i]); err != nil {
			return err
		}
	}
	if err := flushUnder(r.dir, dsts); err != nil {
		return err
	}
	for i, rel := range r.staged {
		h, err := r.hashOf(rel)
		if err != nil {
			return err
		}
		if r.next[rel], err = recordOf(h, dsts[i]); err != nil {
			return err
		}
	}
	return nil
}

// discardStaged removes the copies a failed sync left staged.
func (r *syncRun) discardStaged() {
	for _, rel := range r.staged {
		_ = safefs.Remove(filepath.Join(r.dir, filepath.FromSlash(rel)) + stagedSuffix)
	}
}

func (r *syncRun) hashOf(rel string) (string, error) {
	if h, ok := r.srcHash[rel]; ok {
		return h, nil
	}
	h, err := safefs.HashFile(r.files[rel].src, sha256.New())
	r.srcHash[rel] = h
	return h, err
}

// dropStale takes away the placed files no enabled package ships any more and returns their paths, and the paths of
// the changed files it left in place because an update dropped them in Keep mode.
func (r *syncRun) dropStale(mode string) (gone []string, kept map[string]bool, err error) {
	lays := map[string]bool{}
	for _, f := range r.files {
		lays[f.key] = true
	}
	kept = map[string]bool{}
	var holds []holdReq
	for rel, rec := range r.prev {
		if _, keep := r.files[rel]; keep {
			continue
		}
		dst := filepath.Join(r.dir, filepath.FromSlash(rel))
		if changedSince(rec, dst) {
			// A changed file whose entry was updated to a version that no longer ships it follows oldFilesOnUpdate;
			// one whose entry was switched off or removed is held, to come back with it.
			owner := r.succ[rec.Key]
			dropped := rec.Key != "" && owner != "" && lays[owner]
			switch {
			case dropped && mode == settings.OldFilesKeep:
				delete(r.next, rel)
				kept[rel] = true
				continue
			case dropped && mode == settings.OldFilesDelete:
			case dropped && asideKey(owner) != "":
				if err := setAsideDropped(r.dir, asideKey(owner), rel); err != nil {
					return nil, nil, err
				}
			default:
				holds = append(holds, changedHold(r.dir, rel, rec.Key))
			}
		}
		delete(r.next, rel)
		gone = append(gone, rel)
	}
	if err := holdMany(r.dir, holds); err != nil {
		return nil, nil, err
	}
	for _, rel := range gone {
		removeUp(r.dir, filepath.Join(r.dir, filepath.FromSlash(rel)))
	}
	return gone, kept, nil
}

// nameAhead names every file this sync may place first, with the hash it will have, so one that stops part way is
// still taken away by the next. A profile copy with no record that differs from the store is not named here: it is
// replaced later, after it is moved aside.
func (r *syncRun) nameAhead(roots []string) error {
	for rel := range r.files {
		if isConfig(rel, roots) {
			continue
		}
		if _, known := r.next[rel]; known {
			continue
		}
		if info, err := os.Lstat(filepath.Join(r.dir, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			continue
		}
		h, err := r.hashOf(rel)
		if err != nil {
			return err
		}
		r.next[rel] = pending(h)
	}
	return nil
}

// place lays one package file out in the profile unless what is there already stands.
func (r *syncRun) place(rel string) error {
	dst := filepath.Join(r.dir, filepath.FromSlash(rel))
	rec, recorded := r.prev[rel]
	info, statErr := os.Lstat(dst)
	if statErr == nil && info.IsDir() {
		statErr = errors.New("a folder is in the way")
	}
	absent := statErr != nil && info == nil
	switch {
	case statErr == nil && !recorded:
		// The store's own bytes, which a lost record may have left, are adopted. Any other bytes are an older
		// install's leftover, which would otherwise hold the package at a version it is not: the package's file
		// replaces it and the old bytes are kept.
		h, err := r.hashOf(rel)
		if err != nil {
			return err
		}
		if mine, err := safefs.HashFile(dst, sha256.New()); err == nil && mine == h {
			r.next[rel], err = recordOf(h, dst)
			return err
		}
		if err := holdReplaced(r.dir, rel); err != nil {
			return err
		}
	case statErr == nil && changedSince(rec, dst):
		if stands, err := r.clearChanged(rel, dst, rec); err != nil || stands {
			return err
		}
		absent = true
	case statErr == nil && r.current(rel, rec, dst):
		if rec.Size < 0 {
			var err error
			r.next[rel], err = recordOf(rec.Hash, dst)
			return err
		}
		return nil
	}
	if err := datadir.MkdirParent(dst); err != nil {
		return err
	}
	if absent {
		if restored, err := r.restoreHeld(rel); err != nil || restored {
			return err
		}
	}
	r.staged = append(r.staged, rel)
	return datadir.CopyFileNoSync(r.files[rel].src, dst+stagedSuffix)
}

// clearChanged moves a changed copy out of the way of the entry that now lays rel out, unless that entry is the copy's
// own mod (an update or roll back carries the player's changes), when the copy stands; the record keeps it ownable
// when the package goes. The copy of an entry switched off or removed waits for that entry, as when nothing else lays
// it out; one an enabled entry still ships is rescued.
func (r *syncRun) clearChanged(rel, dst string, rec placedRec) (stands bool, err error) {
	if rec.Key == "" || r.sameMod(rec.Key, r.files[rel].key) {
		return true, nil
	}
	if !slices.Contains(r.files[rel].beaten, rec.Key) {
		return false, holdChanged(r.dir, rel, rec.Key)
	}
	return r.rescueBeaten(rel, dst)
}

// restoreHeld puts back the copy of rel held for the entry that lays it out, recorded as a changed copy of that
// entry's file so it stays and is held again when the entry goes.
func (r *syncRun) restoreHeld(rel string) (bool, error) {
	winner := r.files[rel].key
	restored, err := restoreChanged(r.dir, rel, func(held string) bool { return r.sameMod(held, winner) })
	if err != nil || !restored {
		return false, err
	}
	h, err := r.hashOf(rel)
	r.next[rel] = placedRec{Hash: h, Size: -1, Key: winner}
	return true, err
}

// rescueBeaten moves a changed copy of a file another entry now wins (a reorder, a history revert) to a rescue name beside
// it, so the winner's file can go down as FileConflicts reports. A copy that already holds the winner's bytes is
// recorded as placed instead, and done is true.
func (r *syncRun) rescueBeaten(rel, dst string) (done bool, err error) {
	h, err := r.hashOf(rel)
	if err != nil {
		return false, err
	}
	if mine, err := safefs.HashFile(dst, sha256.New()); err == nil && mine == h {
		r.next[rel], err = recordOf(h, dst)
		return true, err
	}
	rescue := deploy.FreeRescueName(dst)
	slog.Warn("sync: a changed file another package now wins; its bytes are kept", "path", rel, "rescue", rescue)
	return false, safefs.Rename(dst, rescue)
}

// current reports whether the copy at dst, unchanged since rec, is already the winning package's file. A store item never
// changes, so the copy the same entry laid out is judged by size and time; another entry's (a reorder, a roll back) by
// hash, since a loser's copy laid out later is newer than the winner's store file and may have its size.
func (r *syncRun) current(rel string, rec placedRec, dst string) bool {
	if rec.Key == "" || rec.Key == r.files[rel].key {
		return placedCurrent(r.files[rel].src, dst)
	}
	h, err := r.hashOf(rel)
	return err == nil && h == rec.Hash
}

// ownedFolder is the entry's own folder below the content root of a file path (Mods/mc for Mods/mc/x.cfg), "" for a
// file at the root.
func ownedFolder(rel string) string {
	parts := strings.Split(rel, "/")
	if len(parts) < 3 {
		return ""
	}
	return strings.Join(parts[:2], "/")
}

// sameMod reports whether held, the entry that held a copy, is winner or an entry an update chain replaced with winner.
// A copy held before owners were recorded belongs to any mod.
func (r *syncRun) sameMod(held, winner string) bool {
	seen := map[string]bool{}
	for k := held; k != "" && !seen[k]; k = r.succ[k] {
		if k == winner {
			return true
		}
		seen[k] = true
	}
	return held == ""
}

// holdAdopted holds the files in a folder no package lays out any more that no record names (adopted from play), so
// they leave the profile with the package that owned the folder. The files kept stay where they are.
func (r *syncRun) holdAdopted(gone []string, kept map[string]bool) error {
	dir := r.dir
	wanted := map[string]bool{}
	for rel := range r.files {
		wanted[ownedFolder(rel)] = true
	}
	done := map[string]bool{}
	var holds []holdReq
	var roots []string
	for _, rel := range gone {
		folder := ownedFolder(rel)
		if folder == "" || wanted[folder] || done[folder] {
			continue
		}
		done[folder] = true
		root := filepath.Join(dir, filepath.FromSlash(folder))
		roots = append(roots, root)
		err := safefs.WalkRegular(root, func(path string, _ fs.DirEntry) error {
			p, err := filepath.Rel(dir, path)
			if p = filepath.ToSlash(p); !kept[p] {
				holds = append(holds, changedHold(dir, p, r.prev[rel].Key))
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	if err := holdMany(dir, holds); err != nil {
		return err
	}
	for _, root := range roots {
		removeUp(dir, root)
	}
	return nil
}

// stampOwners names, on each record of a file the enabled packages lay out, the entry that lays it out.
func stampOwners(rec map[string]placedRec, files map[string]packageFile) {
	for rel, f := range files {
		if r, ok := rec[rel]; ok && r.Key != f.key {
			r.Key = f.key
			rec[rel] = r
		}
	}
}

// successors maps the key of each entry an update replaced to the entry that replaced it.
func successors(p Profile) map[string]string {
	out := map[string]string{}
	for _, e := range p.Entries {
		if e.PreviousKey != "" {
			out[e.PreviousKey] = e.Key
		}
		for _, o := range e.replacedEntries() {
			out[o.Key] = e.Key
		}
	}
	return out
}

// asideKey is key when the old-files folder can be named after it, else "".
func asideKey(key string) string {
	if name, err := safeFolder(key); err != nil || name != key {
		return ""
	}
	return key
}

// setAsideDropped moves a changed file an update dropped to the entry's old-files set, where the Keep or Delete
// question finds it by its path in the profile.
func setAsideDropped(dir, key, rel string) error {
	to := filepath.Join(dir, oldFilesDir, key, droppedFilesDir, filepath.FromSlash(rel))
	if err := datadir.MkdirParent(to); err != nil {
		return err
	}
	return safefs.Rename(filepath.Join(dir, filepath.FromSlash(rel)), to)
}

// restoreDropped puts back a file an update set aside for the Keep or Delete question, when a roll back lays its
// path out again before the question was answered.
func restoreDropped(dir, rel string) (bool, error) {
	sets, found, err := safefs.ReadDirIfExists(filepath.Join(dir, oldFilesDir))
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	for _, set := range sets {
		root := filepath.Join(dir, oldFilesDir, set.Name(), droppedFilesDir)
		from := filepath.Join(root, filepath.FromSlash(rel))
		if _, err := os.Lstat(from); err != nil {
			continue
		}
		if err := safefs.Rename(from, filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			return false, err
		}
		removeUp(filepath.Join(dir, oldFilesDir), from)
		return true, nil
	}
	return false, nil
}

// holdDropped moves the files of an old-files set that are named by their path in the profile under changed/, so a
// set whose entry is gone still gives its files back when their mod returns.
func holdDropped(dir, key string) error {
	root := filepath.Join(dir, oldFilesDir, key, droppedFilesDir)
	files, err := relFiles(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var holds []holdReq
	for rel := range files {
		holds = append(holds, holdReq{filepath.Join(root, rel), filepath.ToSlash(rel), key})
	}
	return holdMany(dir, holds)
}

// holdReq is one copy to hold: from is the file, rel the profile path it came from and key the entry that owns it.
type holdReq struct{ from, rel, key string }

func changedHold(dir, rel, key string) holdReq {
	return holdReq{filepath.Join(dir, filepath.FromSlash(rel)), rel, key}
}

// holdChanged moves a changed copy aside under changed/, owned by the entry key that laid it out.
func holdChanged(dir, rel, key string) error {
	return holdMany(dir, []holdReq{changedHold(dir, rel, key)})
}

// holdMany moves each copy under changed/: at its rel, or beside an earlier hold of rel at the first free numbered
// name, so each mod's copy waits for its own mod. Both records are written once, the owners before any file moves,
// so a crash cannot leave a held copy without its owner.
func holdMany(dir string, reqs []holdReq) error {
	if len(reqs) == 0 {
		return nil
	}
	owners := readHeldOwners(dir)
	names := make([]string, len(reqs))
	taken := map[string]bool{}
	for i, req := range reqs {
		name := req.rel
		for n := 2; taken[name] || datadir.Exists(filepath.Join(dir, changedDir, filepath.FromSlash(name))); n++ {
			name = fmt.Sprintf("%s.%d", req.rel, n)
		}
		taken[name] = true
		names[i] = name
		owners[name] = heldOwner{Path: req.rel, Key: req.key}
	}
	if err := writeHeldOwners(dir, owners); err != nil {
		return err
	}
	held := readHeld(dir)
	var err error
	for i, req := range reqs {
		to := filepath.Join(dir, changedDir, filepath.FromSlash(names[i]))
		if err = datadir.MkdirParent(to); err == nil {
			err = safefs.Rename(req.from, to)
		}
		if err != nil {
			break
		}
		held[names[i]] = time.Now().Unix()
	}
	return errors.Join(err, writeHeld(dir, held))
}

// holdReplaced moves an unrecorded copy that a package's file is about to replace under replaced/, which nothing puts
// back, so removing and re-adding the package never brings the old bytes with it.
func holdReplaced(dir, rel string) error {
	to := filepath.Join(dir, replacedDir, filepath.FromSlash(rel))
	if err := datadir.MkdirParent(to); err != nil {
		return err
	}
	if err := safefs.Rename(filepath.Join(dir, filepath.FromSlash(rel)), to); err != nil {
		return err
	}
	return markHeld(dir, replacedDir+"/"+rel, time.Now(), true)
}

// restoreChanged puts back the copy of rel held by an entry owns accepts and reports whether there was one. A copy held
// before owners were recorded sits at rel with no record and is anyone's.
func restoreChanged(dir, rel string, owns func(key string) bool) (bool, error) {
	owners := readHeldOwners(dir)
	name := ""
	for _, n := range slices.Sorted(maps.Keys(owners)) {
		if o := owners[n]; o.Path == rel && owns(o.Key) && datadir.Exists(filepath.Join(dir, changedDir, filepath.FromSlash(n))) {
			name = n
			break
		}
	}
	if _, recorded := owners[rel]; name == "" && !recorded {
		name = rel
	}
	if name == "" {
		return restoreDropped(dir, rel)
	}
	from := filepath.Join(dir, changedDir, filepath.FromSlash(name))
	if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
		return restoreDropped(dir, rel)
	} else if err != nil {
		return false, err
	}
	if err := safefs.Rename(from, filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
		return false, err
	}
	removeUp(filepath.Join(dir, changedDir), from)
	delete(owners, name)
	if err := writeHeldOwners(dir, owners); err != nil {
		return false, err
	}
	return true, markHeld(dir, name, time.Time{}, false)
}

// SeedConfigs copies the config files the enabled packages ship into the profile (seedConfigs), so a package's
// settings can be edited before the first launch lays the rest of it out.
//
// Laying out every package is the cost, and the config page asks for it on every read, so a profile whose packages and
// their switched-off mods have not changed since the last seed is not seeded again.
func (s *Store) SeedConfigs(gameID, id string) error {
	p, dir, err := s.readDir(gameID, id)
	if err != nil {
		return err
	}
	at, sig := gameID+"/"+id, seedSignature(p)
	s.seededMu.Lock()
	done := s.seeded[at] == sig
	s.seededMu.Unlock()
	if done {
		return nil
	}
	files, _, err := s.packageFiles(gameID, id)
	if err != nil || files == nil {
		return err
	}
	if err := seedConfigs(dir, p, loaderConfigRoots(gameID, p), files); err != nil {
		return err
	}
	s.seededMu.Lock()
	if s.seeded == nil {
		s.seeded = map[string]string{}
	}
	s.seeded[at] = sig
	s.seededMu.Unlock()
	return nil
}

// seedSignature is what decides which packages' configs a seed copies: each entry's key, the mods switched off in it and
// everything else that decides whether packageFiles lays it out.
func seedSignature(p Profile) string {
	h := fnv.New64a()
	for _, e := range p.Entries {
		_, _ = fmt.Fprintf(h, "%s|%v|%v|%v|", e.Key, e.Disabled, e.DevOnly, e.HasPackageEnabled())
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

// isConfig reports whether rel, a package file's slash path, lies in one of the profile's loader config folders.
func isConfig(rel string, roots []string) bool {
	return slices.ContainsFunc(roots, func(root string) bool {
		return strings.HasPrefix(strings.ToLower(rel), strings.ToLower(strings.TrimSuffix(root, "/")+"/"))
	})
}

// takenFile records, by slash path, the hash of each package config file the profile has taken, and the entry that
// shipped it.
const takenFile = ".mortar-configs.json"

type takenRec struct {
	Hash string `json:"h"`
	Key  string `json:"k"`
}

// seedConfigs copies the config files the enabled packages ship into the profile. A package's file is taken once,
// when the package brings it or an update changes it, the way r2modman and Gale install a package's config folder: a
// theme pack's file for another mod overrides that mod's settings, and the player's later edits stay. The copy it
// replaces is kept under `replaced/`. A profile seeded before this record existed takes nothing over files it already
// has. Removing an entry forgets what it shipped, so adding it again applies its files again.
func seedConfigs(dir string, p Profile, roots []string, files map[string]packageFile) error {
	path := filepath.Join(dir, takenFile)
	taken := map[string]takenRec{}
	raw, err := safefs.ReadFile(path)
	adopting := errors.Is(err, fs.ErrNotExist)
	if err == nil && json.Unmarshal(raw, &taken) != nil {
		taken = map[string]takenRec{}
	}
	present := map[string]bool{}
	for _, e := range p.Entries {
		present[e.Key] = true
	}
	maps.DeleteFunc(taken, func(_ string, r takenRec) bool { return r.Key != "" && !present[r.Key] })
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if !isConfig(rel, roots) {
			continue
		}
		if err := takeConfig(dir, rel, files[rel], taken, adopting); err != nil {
			return err
		}
	}
	return datadir.WriteJSON(path, taken)
}

func takeConfig(dir, rel string, f packageFile, taken map[string]takenRec, adopting bool) error {
	hash, err := safefs.HashFile(f.src, sha256.New())
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, filepath.FromSlash(rel))
	had, seen := taken[rel]
	taken[rel] = takenRec{Hash: hash, Key: f.key}
	if _, err := os.Lstat(dst); err == nil {
		if adopting || (seen && had.Hash == hash) {
			return nil
		}
		if cur, err := safefs.HashFile(dst, sha256.New()); err == nil && cur == hash {
			return nil
		}
		if err := holdReplaced(dir, rel); err != nil {
			return err
		}
	} else if _, err := os.Lstat(filepath.Join(dir, ConfigAsideDir, filepath.Base(dst))); err == nil {
		// A copy set aside is the player's; switching the mod on brings it back.
		return nil
	}
	if err := datadir.MkdirParent(dst); err != nil {
		return err
	}
	return datadir.CopyFile(f.src, dst)
}

func writePlaced(dir string, rec map[string]placedRec) error {
	return datadir.WriteJSON(filepath.Join(dir, placedFile), rec)
}

// placedCurrent reports a placed file that still matches its source: same size and not older.
func placedCurrent(src, dst string) bool {
	a, err := os.Stat(src)
	if err != nil {
		return false
	}
	b, err := os.Stat(dst)
	return err == nil && a.Size() == b.Size() && !b.ModTime().Before(a.ModTime())
}

// removeUp removes a file, then the folders it leaves empty below root.
func removeUp(root, file string) {
	if safefs.Remove(file) != nil {
		return
	}
	for d := filepath.Dir(file); d != root && safefs.UnderRoot(root, d) && safefs.Remove(d) == nil; d = filepath.Dir(d) {
	}
}

// HasPackageEnabled reports whether the entry is switched on: an overlay by its own flag, otherwise an entry with no
// mods to switch off or with at least one switched on.
func (e Entry) HasPackageEnabled() bool {
	if e.IsOverlay() {
		return !e.OverlayOff
	}
	return len(e.Mods) == 0 || slices.ContainsFunc(e.Mods, func(m Component) bool { return e.Enabled(m.ID) })
}
