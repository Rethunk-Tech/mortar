package profile

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"
)

func writeTimed(t *testing.T, path, body string, when time.Time) {
	t.Helper()
	testfs.WriteAt(t, path, []byte(body))
	if !when.IsZero() {
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanDriftUnknownDeletedChanged(t *testing.T) {
	t.Parallel()
	mods := t.TempDir()
	when := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	writeTimed(t, filepath.Join(mods, "keep-me", "manifest.json"), "a", when)
	writeTimed(t, filepath.Join(mods, "changed", "manifest.json"), "old", when)
	keepStat := mustFolderStat(t, filepath.Join(mods, "keep-me"), "")
	changeStat := mustFolderStat(t, filepath.Join(mods, "changed"), "")
	snap := ModsSnapshot{Folders: map[string]FolderStat{
		"keep-me": keepStat,
		"changed": changeStat,
		"gone":    {Files: 1, Size: 1, Newest: 1},
	}}

	writeTimed(t, filepath.Join(mods, "changed", "manifest.json"), "new", when.Add(time.Hour))
	writeTimed(t, filepath.Join(mods, "dropped", "manifest.json"), "x", when)

	names, err := liveFolders(mods, "")
	if err != nil {
		t.Fatal(err)
	}
	stats := map[string]FolderStat{}
	for key, folder := range names {
		st, err := folderStatAt(mods, "", folder, "")
		if err != nil {
			t.Fatal(err)
		}
		stats[key] = st
	}
	got := scanDrift(names, stats, []string{"keep-me", "changed", "gone"}, snap)
	kinds := make(map[DriftKind]string)
	for _, d := range got {
		kinds[d.Kind] = d.Key
	}
	if kinds[DriftUnknown] != "dropped" || kinds[DriftDeleted] != "gone" || kinds[DriftChanged] != "changed" {
		t.Fatalf("got %#v", got)
	}
	if _, ok := kinds[DriftKind("keep")]; ok {
		t.Fatal("keep-me reported")
	}
	for _, d := range got {
		if d.Key == "keep-me" {
			t.Fatalf("unchanged entry reported: %#v", d)
		}
	}
}

func mustFolderStat(t *testing.T, root, peer string) FolderStat {
	t.Helper()
	st, err := walkFolderStat(root, peer)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e env) mustInstall(t *testing.T, profileID, zip string) {
	t.Helper()
	if _, err := e.InstallArchive(t.Context(), "stardew", profileID, zip); err != nil {
		t.Fatal(err)
	}
}

func (e env) mustScanDrift(t *testing.T, profileID string) []Drift {
	t.Helper()
	got, err := e.ScanModsDrift("stardew", profileID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Every folder whose stat failed is reported, not just the first one a worker happened to reach.
func TestDriftCheckReportsEveryFailedFolder(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("folder permissions are not enforced here")
	}
	e := newEnv(t)
	p, err := e.Create("stardew", "P")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b-locked", "a-locked"} {
		dir := filepath.Join(e.mods(p.ID), name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := safefs.Chmod(dir, 0o300); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = safefs.Chmod(dir, 0o700) })
	}
	_, err = e.ScanModsDrift("stardew", p.ID)
	if err == nil {
		t.Fatal("unreadable folders passed")
	}
	for _, name := range []string{"a-locked", "b-locked"} {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("error names only part of the failures: %v", err)
		}
	}
}

// Files a mod writes while the game runs (its config.json, its data folder) are not outside edits.
func TestFolderStatIgnoresFilesTheModWrites(t *testing.T) {
	t.Parallel()
	for _, rel := range []string{"config.json", "data/x.json"} {
		mods := t.TempDir()
		when := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
		writeTimed(t, filepath.Join(mods, "mod", "manifest.json"), "a", when)
		st := mustFolderStat(t, filepath.Join(mods, "mod"), "")
		writeTimed(t, filepath.Join(mods, "mod", filepath.FromSlash(rel)), `{"x":1}`, when.Add(time.Hour))
		if after := mustFolderStat(t, filepath.Join(mods, "mod"), ""); after != st {
			t.Fatalf("%s counted as an outside edit: %+v vs %+v", rel, st, after)
		}
	}
}

func TestScanDriftLinkedShippedFileUnchanged(t *testing.T) {
	t.Parallel()
	mods := t.TempDir()
	store := t.TempDir()
	when := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	writeTimed(t, filepath.Join(store, "manifest.json"), "a", when)
	if err := os.MkdirAll(filepath.Join(mods, "mod"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(store, "manifest.json"), filepath.Join(mods, "mod", "manifest.json")); err != nil {
		t.Fatal(err)
	}
	st := mustFolderStat(t, filepath.Join(mods, "mod"), store)
	after := mustFolderStat(t, filepath.Join(mods, "mod"), store)
	if after != st {
		t.Fatalf("hardlink counted as modified: %+v vs %+v", st, after)
	}
	names, err := liveFolders(mods, "")
	if err != nil {
		t.Fatal(err)
	}
	got := scanDrift(names, map[string]FolderStat{"mod": after}, []string{"mod"}, ModsSnapshot{Folders: map[string]FolderStat{"mod": st}})
	if len(got) != 0 {
		t.Fatalf("linked shipped file: %#v", got)
	}
}

func TestScanModsDriftOnProfile(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	dir, err := s.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(dir, "mods")
	when := time.Date(2026, 3, 2, 8, 0, 0, 0, time.UTC)
	writeTimed(t, filepath.Join(mods, "local-one", "manifest.json"), "one", when)
	p.Entries = []Entry{{Key: "local-one"}}
	if err := writeProfile(dir, p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanModsDrift("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	writeTimed(t, filepath.Join(mods, "loose", "manifest.json"), "x", when)
	if err := os.RemoveAll(filepath.Join(mods, "local-one")); err != nil {
		t.Fatal(err)
	}
	writeTimed(t, filepath.Join(mods, "local-two", "manifest.json"), "two", when)
	p.Entries = []Entry{{Key: "local-one"}, {Key: "local-two"}}
	if err := writeProfile(dir, p); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(dir, ModsSnapshot{Folders: map[string]FolderStat{
		"local-one": {Files: 1, Size: 3, Newest: when.UnixNano()},
		"local-two": {Files: 1, Size: 3, Newest: when.UnixNano()},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ScanModsDrift("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[DriftKind]bool)
	for _, d := range got {
		seen[d.Kind] = true
	}
	if !seen[DriftUnknown] || !seen[DriftDeleted] {
		t.Fatalf("profile scan = %#v", got)
	}
}

func TestInstallThenScanReportsNoDrift(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	zip := buildZip(t, "mod.zip", map[string]string{"A/manifest.json": manifestJSON("X.A")})
	e.mustInstall(t, p.ID, zip)
	got := e.mustScanDrift(t, p.ID)
	if len(got) != 0 {
		t.Fatalf("after Mortar install: %#v", got)
	}
}

func TestParkUnknownFoldersKeepsEarlierCopy(t *testing.T) {
	t.Parallel()
	s := newEnv(t)
	p := mustCreate(t, s, "Farm")
	writeFile(t, s.mods(p.ID), "dropped/first.txt", "first")
	if _, err := s.Mods("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	writeFile(t, s.mods(p.ID), "dropped/second.txt", "second")
	if _, err := s.UserMods("stardew", p.ID); err != nil {
		t.Fatal(err)
	}

	hold := filepath.Join(s.root, "stardew", p.ID, modsHoldDir)
	if got := testfs.Read(t, filepath.Join(hold, "dropped", "first.txt")); got != "first" {
		t.Fatalf("first parked folder = %q", got)
	}
	if got := testfs.Read(t, filepath.Join(hold, "dropped-2", "second.txt")); got != "second" {
		t.Fatalf("second parked folder = %q", got)
	}
}

func TestSwitchingAModOffIsNotDrift(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	zip := buildZip(t, "pack.zip", map[string]string{
		"A/manifest.json": manifestJSON("X.A"),
		"A/assets/a.png":  "a",
		"B/manifest.json": manifestJSON("X.B"),
	})
	e.mustInstall(t, p.ID, zip)
	if _, err := e.ScanModsDrift("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	e.disable(t, p.ID, "smapi:X.A")
	got := e.mustScanDrift(t, p.ID)
	if len(got) != 0 {
		t.Fatalf("after switching a mod off: %#v", got)
	}
}

func TestRefreshDependenciesReadsOptionalFromStoreManifest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	zip := buildZip(t, "pack.zip", map[string]string{
		"A/manifest.json": `{"UniqueID":"X.A","Name":"A","Version":"1.0","Dependencies":[{"UniqueID":"X.Opt","IsRequired":"false"}]}`,
	})
	e.mustInstall(t, p.ID, zip)
	if _, err := e.update("stardew", p.ID, func(p *Profile, _ string) error {
		p.Entries[0].Mods[0].Optional = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.RefreshDependencies("stardew"); err != nil {
		t.Fatal(err)
	}
	got, err := e.read("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if opt := got.Entries[0].Mods[0].Optional; len(opt) != 1 || opt[0] != "smapi:X.Opt" {
		t.Fatalf("Optional = %v, want [X.Opt]", opt)
	}
}

func TestRefreshDependenciesReadsTheContentPackFramework(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	e.mustInstall(t, p.ID, buildZip(t, "pack.zip", map[string]string{
		"A/manifest.json": `{"UniqueID":"X.A","Name":"A","Version":"1.0","ContentPackFor":{"UniqueID":"X.Framework"}}`,
	}))
	if _, err := e.update("stardew", p.ID, func(p *Profile, _ string) error {
		p.Entries[0].Mods[0].ContentPackFor = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.RefreshDependencies("stardew"); err != nil {
		t.Fatal(err)
	}
	got, err := e.read("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if host := got.Entries[0].Mods[0].ContentPackFor; host != "smapi:X.Framework" {
		t.Fatalf("ContentPackFor = %q, want smapi:X.Framework", host)
	}
}

func TestRestoreModsFolderUndoesTrash(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	dir, _ := e.profileDir("stardew", p.ID)
	im := filepath.Join(dir, "mods", "Loose")
	if err := os.MkdirAll(im, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(im, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	token, err := e.trashModsFolder("stardew", p.ID, "Loose")
	if err != nil || token == "" {
		t.Fatalf("trash = %q, %v", token, err)
	}
	if _, err := os.Stat(im); err == nil {
		t.Fatal("folder still in mods")
	}
	if err := os.MkdirAll(im, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := e.RestoreModsFolder("stardew", p.ID, token); err == nil {
		t.Fatal("restore over a taken name accepted")
	}
	if err := os.RemoveAll(im); err != nil {
		t.Fatal(err)
	}
	e.Running = func(string, string) bool { return true }
	if err := e.RestoreModsFolder("stardew", p.ID, token); err == nil {
		t.Fatal("restore while running accepted")
	}
	e.Running = nil
	if err := e.RestoreModsFolder("stardew", p.ID, "../x"); err == nil {
		t.Fatal("bad token accepted")
	}
	if err := e.RestoreModsFolder("stardew", p.ID, token); err != nil {
		t.Fatal(err)
	}
	if b, err := safefs.ReadFile(filepath.Join(im, "a.txt")); err != nil || string(b) != "x" {
		t.Fatalf("restored file = %q, %v", b, err)
	}
}

func TestListStoreItemMatchesSeparateWalks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	when := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	writeTimed(t, filepath.Join(root, "manifest.json"), "{}", when)
	writeTimed(t, filepath.Join(root, "assets", "a.png"), "png", when.Add(time.Hour))
	writeTimed(t, filepath.Join(root, "config.json"), "user", when.Add(2*time.Hour))
	got, err := listStoreItem(root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := relFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	st := mustFolderStat(t, root, "")
	if len(got.Files) != len(files) || got.Stat != st {
		t.Fatalf("one walk = %v %+v, separate walks = %v %+v", got.Files, got.Stat, files, st)
	}
	for f := range files {
		if _, ok := got.Files[f]; !ok {
			t.Fatalf("one walk is missing %s", f)
		}
	}
}

// A store item is listed once: the listing survives a restart until the item's folder is replaced.
func TestStoreListingKeptAcrossStarts(t *testing.T) {
	testfs.DataHome(t)
	reset := func() {
		storeListings.mu.Lock()
		storeListings.byPath, storeListings.used, storeListings.loaded, storeListings.dirty = nil, nil, false, false
		storeListings.mu.Unlock()
	}
	reset()
	t.Cleanup(reset)
	peer := t.TempDir()
	writeTimed(t, filepath.Join(peer, "sub", "a.dll"), "a", time.Time{})
	first, err := storeListingFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	saveStoreListings()
	storeListings.mu.Lock()
	held := len(storeListings.byPath)
	storeListings.mu.Unlock()
	if held != 0 {
		t.Fatalf("%d saved listings stayed in memory", held)
	}
	reset()
	// Removing a nested file leaves the item folder's own mtime alone, so only a kept listing still names it.
	if err := os.Remove(filepath.Join(peer, "sub", "a.dll")); err != nil {
		t.Fatal(err)
	}
	got, err := storeListingFor(peer)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Files[filepath.Join("sub", "a.dll")]; !ok || got.Stat != first.Stat {
		t.Fatalf("after a restart the item was listed again: %+v", got)
	}
}

func TestRefreshDependenciesReadsAPackagesThunderstoreManifest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, zip := e.lcZip(t, "p.zip", map[string]string{
		"manifest.json": `{"name":"Mod","version_number":"1.0.0","dependencies":["BepInEx-BepInExPack-5.4.2100","Ns-Lib-2.0.1"]}`, "Mod.dll": "x",
	})
	res, err := e.InstallSource(t.Context(), "lethal-company", p.ID, zip, Source{Kind: KindThunderstore, Name: "Ns-Mod", Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	want := []mod.ID{"thunderstore:Ns-Lib"}
	if got := res.Profile.Entries[0].Mods[0].Needs; !slices.Equal(got, want) {
		t.Fatalf("Needs at install = %v, want %v", got, want)
	}
	if _, err := e.update("lethal-company", p.ID, func(p *Profile, _ string) error {
		p.Entries[0].Mods[0].Needs = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.RefreshDependencies("lethal-company"); err != nil {
		t.Fatal(err)
	}
	got, err := e.read("lethal-company", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if needs := got.Entries[0].Mods[0].Needs; !slices.Equal(needs, want) {
		t.Fatalf("Needs after refresh = %v, want %v", needs, want)
	}
}

func TestFolderStatKeptListingsStillSeeEditsAndNewFiles(t *testing.T) {
	testfs.DataHome(t)
	reset := func() {
		dirListings.mu.Lock()
		dirListings.byPath, dirListings.used, dirListings.loaded, dirListings.dirty = nil, nil, false, false
		dirListings.mu.Unlock()
	}
	reset()
	t.Cleanup(reset)
	root := t.TempDir()
	old := time.Now().Add(-time.Hour)
	writeTimed(t, filepath.Join(root, "sub", "a.json"), "a", old)
	for _, dir := range []string{filepath.Join(root, "sub"), root} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	first := mustFolderStat(t, root, "")
	saveDirListings()
	reset()

	// An edit in place leaves every folder's time alone; the file's own stat still shows it.
	writeTimed(t, filepath.Join(root, "sub", "a.json"), "edited", old.Add(time.Minute))
	edited := mustFolderStat(t, root, "")
	if edited.Files != 1 || edited.Size == first.Size || edited.Newest == first.Newest {
		t.Fatalf("in-place edit unseen: %+v, was %+v", edited, first)
	}

	writeTimed(t, filepath.Join(root, "sub", "b.json"), "b", old)
	added := mustFolderStat(t, root, "")
	if added.Files != 2 {
		t.Fatalf("new nested file unseen: %+v", added)
	}
}

func TestSetWinnerThenScanReportsNoDrift(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	var winner string
	for _, id := range []string{"X.Win", "X.Lose"} {
		zip := buildZip(t, id+".zip", map[string]string{"A/manifest.json": manifestJSON(id)})
		res, err := e.InstallArchive(t.Context(), "stardew", p.ID, zip)
		if err != nil {
			t.Fatal(err)
		}
		if winner == "" {
			winner = res.Profile.Entries[len(res.Profile.Entries)-1].Key
		}
	}
	if _, err := e.ScanModsDrift("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetWinner("stardew", p.ID, winner, "smapi:X.Win", "smapi:X.Lose", true); err != nil {
		t.Fatal(err)
	}
	got := e.mustScanDrift(t, p.ID)
	if len(got) != 0 {
		t.Fatalf("after Mortar's own make-win: %#v", got)
	}
}

func TestKnownEntryFoldersOmitsOverlayAndPackage(t *testing.T) {
	t.Parallel()
	p := Profile{Entries: []Entry{
		{Key: "mod"},
		{Key: "pkg", Package: true},
		{Key: "ov", OverlayOf: "mod"},
		{Key: ""},
	}}
	if got, want := knownEntryFolders(p), []string{"mod", ".mod"}; !slices.Equal(got, want) {
		t.Fatalf("knownEntryFolders = %v, want %v", got, want)
	}
}

func TestGobCacheSweepsGoneKeysOncePerProcessAndAfterAQuarterGrowth(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "c.gob")
	checked := 0
	c := &gobCache[int]{path: func() (string, error) { return file, nil }, gone: func(string) bool { checked++; return false }}
	for i := range 8 {
		c.put(strings.Repeat("k", i+1), i)
	}
	c.save()
	if checked != 8 {
		t.Fatalf("first save checked %d keys, want 8", checked)
	}
	c.put("kk", 100) // changed, not grown
	c.save()
	if checked != 8 {
		t.Fatalf("second save checked again: %d", checked)
	}
	c.put("new1", 1)
	c.put("new2", 1)
	c.put("new3", 1) // 11 > 8 + 2
	c.save()
	if checked != 8+11 {
		t.Fatalf("grown map checked %d keys in total, want 19", checked)
	}
}

func TestListingsSaveInTheBackgroundAndEndsOnItsHook(t *testing.T) {
	testfs.DataHome(t)
	done := make(chan struct{}, 8)
	listingsSaved = func() {
		select {
		case done <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { listingsSaved = nil })
	dirListings.put(t.TempDir(), dirListing{ModTime: 1})
	saveListingsInBackground()
	path, err := dirListingsPath()
	if err != nil {
		t.Fatal(err)
	}
	// A save another test started may end first; wait for the one that wrote this file.
	for {
		<-done
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
}

func TestRebuildTrashesTheHeldCopyOfAPlacedMod(t *testing.T) {
	t.Parallel()
	s := newEnv(t)
	s.item(t, "local-a", map[string]string{"manifest.json": manifestJSON("X.A")})
	p := mustCreate(t, s, "Farm")
	if _, err := s.AddEntry("stardew", p.ID, "local-a", Source{}); err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(s.root, "stardew", p.ID, modsHoldDir)
	writeFile(t, hold, "local-a/config.json", "mine")
	writeFile(t, hold, "dropped/keep.txt", "keep")
	if _, err := s.Mods("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	if datadir.Exists(filepath.Join(hold, "local-a")) || !datadir.Exists(filepath.Join(hold, "dropped")) {
		t.Fatal("only the copy of the placed mod should leave the held-back folder")
	}
	kept, _ := filepath.Glob(filepath.Join(s.removedModsDir("stardew", p.ID), "*", "local-a", "config.json"))
	if len(kept) != 1 || testfs.Read(t, kept[0]) != "mine" {
		t.Fatalf("trashed copies = %v", kept)
	}
}
