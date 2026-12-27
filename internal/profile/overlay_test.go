package profile

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/mod"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

const (
	overlayModID = 27345
	overlayDir   = "[CP] No Sell Effects"
)

func overlaySource(fileID int, name string) Source {
	return Source{Kind: KindNexus, Name: name, ModID: overlayModID, FileID: fileID, Version: "1.0.0", ModName: "No Sell Effects"}
}

func mainZip(t *testing.T, version, art string) string {
	t.Helper()
	return buildZip(t, "main-"+version+".zip", map[string]string{
		overlayDir + "/manifest.json": `{"Name":"No Sell Effects","Author":"me","Version":"` + version + `","UniqueID":"x.nosell"}`,
		overlayDir + "/content.json":  "content " + version,
		overlayDir + "/assets/a.png":  art,
	})
}

func readLive(t *testing.T, e env, profileID, key, rel string) string {
	t.Helper()
	b, err := safefs.ReadFile(filepath.Join(e.mods(profileID), key, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func installOverlayPair(t *testing.T) (env, Profile, string, string) {
	t.Helper()
	e := newEnv(t)
	p, _ := e.Create("stardew", "P")
	if _, err := e.InstallSource(t.Context(), "stardew", p.ID, mainZip(t, "1.0.0", "A-main"), overlaySource(1, "main.zip")); err != nil {
		t.Fatal(err)
	}
	opt := buildZip(t, "opt.zip", map[string]string{overlayDir + "/assets/a.png": "A-opt", overlayDir + "/assets/new.png": "N-opt"})
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, opt, overlaySource(2, "opt.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Remap != nil || len(res.Added) != 1 || res.Added[0] != "opt.zip" {
		t.Fatalf("overlay install = %+v", res)
	}
	return e, res.Profile, store.NexusKey(overlayModID, 1), store.NexusKey(overlayModID, 2)
}

func TestOverlayInstallsOverItsMainFile(t *testing.T) {
	t.Parallel()
	e, p, baseKey, optKey := installOverlayPair(t)
	if len(p.Entries) != 2 || p.Entries[1].OverlayOf != baseKey || p.Entries[1].OverlayFrom != overlayDir || p.Entries[1].OverlayTo != overlayDir || len(p.Entries[1].Mods) != 0 {
		t.Fatalf("entries = %+v", p.Entries)
	}
	if got := readLive(t, e, p.ID, baseKey, overlayDir+"/assets/a.png"); got != "A-opt" {
		t.Fatalf("overlaid file = %q", got)
	}
	storeDir, _ := e.items.Path("stardew", baseKey)
	if b, _ := safefs.ReadFile(filepath.Join(storeDir, overlayDir, "assets", "a.png")); string(b) != "A-main" {
		t.Fatalf("store item written: %q", b)
	}
	if datadir.Exists(filepath.Join(e.mods(p.ID), optKey)) {
		t.Fatal("an optional file got a folder of its own")
	}
	mods, err := e.UserMods("stardew", p.ID)
	if err != nil || len(mods) != 1 {
		t.Fatalf("mods = %+v, %v", mods, err)
	}
	drift, err := e.ScanModsDrift("stardew", p.ID)
	if err != nil || len(drift) != 0 {
		t.Fatalf("drift = %+v, %v", drift, err)
	}
}

func TestOverlayWithoutMainFileIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.Create("stardew", "P")
	opt := buildZip(t, "opt.zip", map[string]string{overlayDir + "/assets/a.png": "A-opt"})
	_, err := e.InstallSource(t.Context(), "stardew", p.ID, opt, overlaySource(2, "opt.zip"))
	var ie *InstallError
	want := "opt.zip has no manifest. Install the main file of No Sell Effects first, then this optional file goes on top of it."
	if !errors.As(err, &ie) || ie.Msg != want || !errors.As(err, new(*NoBaseError)) || usererr.KindOf(err) != usererr.NotFound {
		t.Fatalf("err = %v", err)
	}
	local := buildZip(t, "loose.zip", map[string]string{"readme.txt": "x"})
	if _, err := e.InstallArchive(t.Context(), "stardew", p.ID, local); !errors.As(err, new(*NoModError)) {
		t.Fatalf("local without a manifest = %v", err)
	}
}

func TestTranslationFromItsOwnPageLaysOverItsMod(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.Create("stardew", "P")
	base := buildZip(t, "main.zip", map[string]string{
		"Bazaar/[CP] Bazaar/manifest.json": `{"Name":"Bazaar","Author":"me","Version":"1.0.0","UniqueID":"x.bazaar"}`,
		"Bazaar/[CP] Bazaar/i18n/zh.json":  "zh",
		"Bazaar/Code/manifest.json":        `{"Name":"Bazaar Code","Author":"me","Version":"1.0.0","UniqueID":"x.bazaar.code"}`,
		"Bazaar/Code/i18n/default.json":    "zh",
	})
	if _, err := e.InstallSource(t.Context(), "stardew", p.ID, base, overlaySource(1, "main.zip")); err != nil {
		t.Fatal(err)
	}
	page := overlaySource(2, "english.zip")
	page.ModID = overlayModID + 1
	english := buildZip(t, "english.zip", map[string]string{
		"Bazaar/[CP] Bazaar/i18n/default.json": "en",
		"Bazaar/Code/i18n/default.json":        "en",
	})
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, english, page)
	if err != nil || len(res.Profile.Entries) != 2 || len(res.Profile.Entries[0].Mods) != 2 {
		t.Fatalf("install = %+v, %v", res, err)
	}
	for _, m := range res.Profile.Entries[0].Mods {
		if got := readLive(t, e, p.ID, res.Profile.Entries[0].Key, m.Folder+"/i18n/default.json"); got != "en" {
			t.Errorf("%s text = %q", m.Folder, got)
		}
	}
}

func TestOverlayBaseByFoldersNeedsOneFit(t *testing.T) {
	t.Parallel()
	a := Entry{Key: "a", Mods: []Component{{Folder: "Pack/A"}}}
	twin := Entry{Key: "b", Mods: []Component{{Folder: "A"}}}
	if got, ok := overlayBaseByFolders([]Entry{a}, []string{"x/a/i18n/default.json"}); !ok || got.Key != "a" {
		t.Fatalf("one fit = %+v, %v", got, ok)
	}
	if _, ok := overlayBaseByFolders([]Entry{a, twin}, []string{"A/i18n/default.json"}); ok {
		t.Fatal("two fits chose one")
	}
	if _, ok := overlayBaseByFolders([]Entry{a}, []string{"A/i18n/default.json", "readme.txt"}); ok {
		t.Fatal("a file outside the mod's folders was accepted")
	}
}

func TestMapOverlay(t *testing.T) {
	t.Parallel()
	base := []string{"Mod/manifest.json", "Mod/content.json", "Mod/assets/a.png", "Mod/i18n/default.json"}
	mods := []Component{{ID: "smapi:x", Folder: "Mod"}}
	cases := []struct {
		name     string
		files    []string
		from, to string
		ok       bool
	}{
		{"wrapper named like the mod", []string{"mod/assets/z.png"}, "mod", "Mod", true},
		{"wrapper whose children match", []string{"Optional Dark/assets/z.png"}, "Optional Dark", "Mod", true},
		{"root of the mod folder", []string{"content.json", "assets/a.png", "extra.txt"}, "", "Mod", true},
		{"same layout as the entry", []string{"Mod/content.json", "Mod/assets/a.png", "Other/x.png"}, "", "", true},
		{"nothing fits", []string{"readme.txt", "pics/b.png"}, "", "", false},
	}
	for _, c := range cases {
		from, to, ok := mapOverlay(c.files, base, mods)
		if ok != c.ok || from != c.from || to != c.to {
			t.Errorf("%s: got (%q, %q, %v), want (%q, %q, %v)", c.name, from, to, ok, c.from, c.to, c.ok)
		}
	}
}

func TestOverlayAmbiguousAsksForTarget(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.Create("stardew", "P")
	if _, err := e.InstallSource(t.Context(), "stardew", p.ID, mainZip(t, "1.0.0", "A-main"), overlaySource(1, "main.zip")); err != nil {
		t.Fatal(err)
	}
	opt := buildZip(t, "opt.zip", map[string]string{"Pics/b.png": "B", "readme.txt": "r"})
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, opt, overlaySource(2, "opt.zip"))
	if err != nil || res.Remap == nil || res.Remap.Overlay == nil || len(res.Remap.Overlay.Targets) != 1 || len(res.Profile.Entries) != 1 {
		t.Fatalf("ask = %+v, %v", res, err)
	}
	res, err = e.InstallOverlay("stardew", p.ID, res.Remap.Key, "Pics", overlayDir+"/assets", res.Remap.Source)
	if err != nil || len(res.Profile.Entries) != 2 {
		t.Fatalf("answer = %+v, %v", res, err)
	}
	if got := readLive(t, e, p.ID, store.NexusKey(overlayModID, 1), overlayDir+"/assets/b.png"); got != "B" {
		t.Fatalf("placed = %q", got)
	}
}

func overlayEntry(p Profile, key string) Entry {
	for _, en := range p.Entries {
		if en.Key == key {
			return en
		}
	}
	return Entry{}
}

func TestOverlayAlternativesSwitchEachOtherOff(t *testing.T) {
	t.Parallel()
	e, p, baseKey, optKey := installOverlayPair(t)
	second := buildZip(t, "opt2.zip", map[string]string{overlayDir + "/assets/a.png": "A-two"})
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, second, overlaySource(3, "opt2.zip"))
	if err != nil {
		t.Fatal(err)
	}
	optKey2 := store.NexusKey(overlayModID, 3)
	art, added := overlayDir+"/assets/a.png", overlayDir+"/assets/new.png"
	if !overlayEntry(res.Profile, optKey).OverlayOff || readLive(t, e, p.ID, baseKey, art) != "A-two" {
		t.Fatalf("adding an alternative should switch the other off: %+v", res.Profile.Entries)
	}
	if datadir.Exists(filepath.Join(e.mods(p.ID), baseKey, filepath.FromSlash(added))) {
		t.Fatal("a file only the switched-off alternative brought stayed")
	}
	sets, err := e.OverlayFiles("stardew", p.ID, baseKey)
	if err != nil || len(sets) != 2 {
		t.Fatalf("sets = %+v, %v", sets, err)
	}
	if s := sets[0]; s.Key != optKey || !slices.Equal(s.Replaces, []string{art}) || !slices.Equal(s.Adds, []string{added}) ||
		!slices.Equal(s.Alternatives, []string{optKey2}) {
		t.Fatalf("first set = %+v", s)
	}
	got, err := e.SetOverlayEnabled("stardew", p.ID, optKey, true)
	if err != nil || !overlayEntry(got, optKey2).OverlayOff || readLive(t, e, p.ID, baseKey, art) != "A-opt" ||
		readLive(t, e, p.ID, baseKey, added) != "N-opt" {
		t.Fatalf("switching one on = %+v, %v", got.Entries, err)
	}
	if _, err := e.SetModEnabled("stardew", p.ID, optKey, mod.ID(optKey), false); err != nil {
		t.Fatal(err)
	}
	if got := readLive(t, e, p.ID, baseKey, art); got != "A-main" {
		t.Fatalf("after both off = %q", got)
	}
	if datadir.Exists(filepath.Join(e.mods(p.ID), baseKey, filepath.FromSlash(added))) {
		t.Fatal("a file only the optional file brought stayed")
	}
	drift, err := e.ScanModsDrift("stardew", p.ID)
	if err != nil || len(drift) != 0 {
		t.Fatalf("drift = %+v, %v", drift, err)
	}
	if _, err := e.SetOverlayEnabled("stardew", p.ID, optKey2, true); err != nil {
		t.Fatal(err)
	}
	if got := readLive(t, e, p.ID, baseKey, art); got != "A-two" {
		t.Fatalf("back on = %q", got)
	}
	got, err = e.RemoveEntry("stardew", p.ID, optKey2)
	if err != nil || len(got.Entries) != 2 || readLive(t, e, p.ID, baseKey, art) != "A-main" {
		t.Fatalf("remove overlay = %+v, %v", got.Entries, err)
	}
	got, err = e.RemoveEntries("stardew", p.ID, []string{baseKey, optKey})
	if err != nil || len(got.Entries) != 0 {
		t.Fatalf("remove base = %+v, %v", got.Entries, err)
	}
}

func TestOverlayRestoreSwitchesItsAlternativeOff(t *testing.T) {
	t.Parallel()
	e, p, baseKey, optKey := installOverlayPair(t)
	second := buildZip(t, "opt2.zip", map[string]string{overlayDir + "/assets/a.png": "A-two"})
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, second, overlaySource(3, "opt2.zip"))
	if err != nil {
		t.Fatal(err)
	}
	optKey2 := store.NexusKey(overlayModID, 3)
	removed := overlayEntry(res.Profile, optKey2)
	if _, err := e.RemoveEntry("stardew", p.ID, optKey2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetOverlayEnabled("stardew", p.ID, optKey, true); err != nil {
		t.Fatal(err)
	}
	art := overlayDir + "/assets/a.png"
	got, err := e.RestoreEntries("stardew", p.ID, []Entry{removed})
	if err != nil {
		t.Fatal(err)
	}
	if !overlayEntry(got, optKey).OverlayOff || overlayEntry(got, optKey2).OverlayOff {
		t.Fatalf("restoring an optional file should switch its alternative off: %+v", got.Entries)
	}
	if live := readLive(t, e, p.ID, baseKey, art); live != "A-two" {
		t.Fatalf("restored live file = %q", live)
	}
}

func TestOverlayNewVersionTakesItsPlace(t *testing.T) {
	t.Parallel()
	e, p, baseKey, optKey := installOverlayPair(t)
	if _, err := e.SetOverlayEnabled("stardew", p.ID, optKey, false); err != nil {
		t.Fatal(err)
	}
	if NewestFromPage(p, overlayModID, 2) != 2 || NewestFromPage(p, overlayModID, 0) != 1 {
		t.Fatal("NewestFromPage counts an optional file's own versions only for it")
	}
	v2 := buildZip(t, "opt-2.zip", map[string]string{overlayDir + "/assets/a.png": "A-opt2"})
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, v2, overlaySource(5, "opt-2.zip").WithReplacing(2))
	newKey := store.NexusKey(overlayModID, 5)
	if err != nil || len(res.Profile.Entries) != 2 {
		t.Fatalf("new version = %+v, %v", res.Profile.Entries, err)
	}
	if o := res.Profile.Entries[1]; o.Key != newKey || !o.OverlayOff || o.OverlayOf != baseKey || o.OverlayTo != overlayDir {
		t.Fatalf("replaced entry = %+v", o)
	}
	if _, err := e.SetOverlayEnabled("stardew", p.ID, newKey, true); err != nil {
		t.Fatal(err)
	}
	if got := readLive(t, e, p.ID, baseKey, overlayDir+"/assets/a.png"); got != "A-opt2" {
		t.Fatalf("new version laid = %q", got)
	}
	if datadir.Exists(filepath.Join(e.mods(p.ID), baseKey, overlayDir, "assets", "new.png")) {
		t.Fatal("a file only the old version brought stayed")
	}
}

func TestOverlayFollowsMainFileUpdate(t *testing.T) {
	t.Parallel()
	e, p, _, optKey := installOverlayPair(t)
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, mainZip(t, "1.1.0", "A-main2"), overlaySource(4, "main-1.1.zip"))
	if err != nil || !res.Updated {
		t.Fatalf("update = %+v, %v", res, err)
	}
	newKey := store.NexusKey(overlayModID, 4)
	var over Entry
	for _, en := range res.Profile.Entries {
		if en.Key == optKey {
			over = en
		}
	}
	if over.OverlayOf != newKey {
		t.Fatalf("overlay still names %q", over.OverlayOf)
	}
	if got := readLive(t, e, p.ID, newKey, overlayDir+"/assets/a.png"); got != "A-opt" {
		t.Fatalf("overlay after update = %q", got)
	}
	if got := readLive(t, e, p.ID, newKey, overlayDir+"/content.json"); got != "content 1.1.0" {
		t.Fatalf("main file after update = %q", got)
	}
	if datadir.Exists(filepath.Join(e.mods(p.ID), newKey, overlayDir, "assets", "a.png"+conflictSuffix)) {
		t.Fatal("the overlaid file was carried over as a user edit")
	}
	drift, err := e.ScanModsDrift("stardew", p.ID)
	if err != nil || len(drift) != 0 {
		t.Fatalf("drift = %+v, %v", drift, err)
	}
	back, err := e.RollBack("stardew", p.ID, newKey)
	if err != nil {
		t.Fatal(err)
	}
	if got := readLive(t, e, p.ID, back.Entries[0].Key, overlayDir+"/assets/a.png"); got != "A-opt" {
		t.Fatalf("overlay after roll back = %q", got)
	}
}

func TestOverlayRevertAndRebuild(t *testing.T) {
	t.Parallel()
	e, p, baseKey, _ := installOverlayPair(t)
	art := overlayDir + "/assets/a.png"
	events, err := e.History("stardew", p.ID)
	if err != nil || len(events) < 2 {
		t.Fatalf("history = %+v, %v", events, err)
	}
	if err := os.RemoveAll(filepath.Join(e.mods(p.ID), baseKey)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.UserMods("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	if got := readLive(t, e, p.ID, baseKey, art); got != "A-opt" {
		t.Fatalf("rebuilt = %q", got)
	}
	reverted, err := e.Revert("stardew", p.ID, events[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reverted.Entries) != 1 || readLive(t, e, p.ID, baseKey, art) != "A-main" {
		t.Fatalf("revert = %+v", reverted.Entries)
	}
}

func TestOverlayPlacedWithoutAskingAndOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.Create("stardew", "P")
	if _, err := e.InstallSource(t.Context(), "stardew", p.ID, mainZip(t, "1.0.0", "A-main"), overlaySource(1, "main.zip")); err != nil {
		t.Fatal(err)
	}
	opt := buildZip(t, "opt.zip", map[string]string{overlayDir + "/assets/a.png": "A-opt"})
	src := overlaySource(2, "opt.zip").WithOverlay(overlayDir, overlayDir).WithOverlayOff(true)
	res, err := e.InstallSource(t.Context(), "stardew", p.ID, opt, src)
	if err != nil || res.Remap != nil {
		t.Fatalf("install = %+v, %v", res, err)
	}
	o := overlayEntry(res.Profile, store.NexusKey(overlayModID, 2))
	if !o.OverlayOff || o.OverlayFrom != overlayDir || o.OverlayTo != overlayDir {
		t.Fatalf("entry = %+v", o)
	}
	if got := readLive(t, e, p.ID, store.NexusKey(overlayModID, 1), overlayDir+"/assets/a.png"); got != "A-main" {
		t.Fatalf("an off optional file was laid: %q", got)
	}
}

func TestANexusPluginWithoutAManifestInstallsInABepInExGame(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, err := e.Create("lethal-company", "LC")
	if err != nil {
		t.Fatal(err)
	}
	// Nexus's usual BepInEx mod: the plugin's DLL and nothing else, no manifest to say it is a mod.
	for i, files := range []map[string]string{
		{"Foo.dll": "MZ"},
		{"BepInEx/plugins/Bar/Bar.dll": "MZ"},
	} {
		z := testfs.WriteZip(t, filepath.Join(t.TempDir(), "p.zip"), files)
		res, err := e.InstallSource(t.Context(), "lethal-company", p.ID, z, Source{Kind: KindNexus, Name: "p.zip", ModID: 100 + i, FileID: 1})
		if err != nil || len(res.Added) != 1 {
			t.Fatalf("%v: %+v, %v", files, res, err)
		}
	}
}
