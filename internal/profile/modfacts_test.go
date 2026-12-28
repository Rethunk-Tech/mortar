package profile

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/source"
)

// addPackage puts a Thunderstore package's files in the store under its lower-case name for Lethal Company and records it in p.
func addPackage(t *testing.T, e env, p Profile, name string, files map[string]string) {
	t.Helper()
	key := strings.ToLower(name)
	src := t.TempDir()
	for rel, body := range files {
		writeFile(t, src, rel, body)
	}
	if err := addAnyDir(t, e.items, "lethal-company", key, src); err != nil {
		t.Fatal(err)
	}
	if _, err := e.update("lethal-company", p.ID, func(p *Profile, _ string) error {
		p.Entries = append(p.Entries, Entry{
			Key: key, Package: true, Source: Source{Kind: KindThunderstore, Name: name, Version: "1.0.0"},
			Mods: []Component{{ID: mod.NewID(mod.FormatThunderstore, name), Name: name, Version: "1.0.0"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestModFactsReadsWhatABepInExPackageShipsAndWhatTheIndexSays(t *testing.T) {
	// The fixture assembly declares plugin com.fixture.plugin 1.2.3 with hard dependencies com.fixture.hard and
	// com.fixture.min, and a soft one that is left out.
	dll, err := os.ReadFile(filepath.Join("..", "dotnet", "testdata", "mod.dll"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	p, err := e.Create("lethal-company", "Lobby")
	if err != nil {
		t.Fatal(err)
	}
	addPackage(t, e, p, "Ns-Plug", map[string]string{"manifest.json": "{}", "BepInEx/plugins/mod.dll": string(dll)})
	addPackage(t, e, p, "Ns-Patch", map[string]string{"BepInEx/patchers/p.dll": "patcher"})
	addPackage(t, e, p, "Ns-Both", map[string]string{"plugins/mod.dll": string(dll), "patchers/p.dll": "patcher"})
	addPackage(t, e, p, "Ns-Lib", map[string]string{"lib.dll": "not an assembly"})
	addPackage(t, e, p, "Ns-Sounds", map[string]string{"manifest.json": "{}", "sounds/a.ogg": "ogg"})

	if _, err := e.update("lethal-company", p.ID, func(p *Profile, _ string) error {
		p.Entries = append(p.Entries, Entry{
			Key: "gh", Source: Source{Kind: KindGitHub, Repo: "Owner/Repo", Version: "v1.0.0"},
			Mods: []Component{{ID: "github:Owner/Repo", Name: "Repo", Version: "1.0.0"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var asked, askedGitHub map[string]string
	e.SourceFacts = func(game, kind string, installed map[string]string) map[string]source.Facts {
		if kind == KindGitHub {
			askedGitHub = installed
			return map[string]source.Facts{"owner/repo": {Latest: "1.1.0", Downloads: 40}}
		}
		asked = installed
		return map[string]source.Facts{"ns-plug": {
			Released: "2025-12-01T00:00:00Z", Latest: "2.0.0", LatestReleased: "2026-01-15T10:00:00Z",
			Updated: "2026-01-16", Rating: 7, Downloads: 900, Categories: []string{"Tools"},
		}}
	}
	got, err := e.ModFacts("lethal-company", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if asked["ns-plug"] != "1.0.0" || len(asked) != 5 {
		t.Fatalf("the index was asked %v", asked)
	}
	if askedGitHub["owner/repo"] != "v1.0.0" || len(askedGitHub) != 1 {
		t.Fatalf("github was asked %v", askedGitHub)
	}
	if g := got["github:Owner/Repo"]; g.Latest != "1.1.0" || g.Downloads != 40 {
		t.Fatalf("github mod = %+v", g)
	}
	plug := got["thunderstore:Ns-Plug"]
	if !slices.Equal(plug.IDs, []string{"com.fixture.plugin"}) || !slices.Equal(plug.PluginVersions, []string{"1.2.3"}) ||
		!slices.Equal(plug.HardDeps, []string{"com.fixture.hard", "com.fixture.min"}) || plug.Kind != KindPlugin {
		t.Fatalf("plugin package = %+v", plug)
	}
	if plug.Released != "2025-12-01T00:00:00Z" || plug.Latest != "2.0.0" || plug.LatestReleased != "2026-01-15T10:00:00Z" ||
		plug.Updated != "2026-01-16" || plug.Rating != 7 || plug.Downloads != 900 || !slices.Equal(plug.Categories, []string{"Tools"}) {
		t.Fatalf("source facts = %+v", plug)
	}
	for key, kind := range map[string]string{"Ns-Patch": KindPatcher, "Ns-Both": KindBoth, "Ns-Lib": KindLibrary, "Ns-Sounds": KindAssets} {
		f := got["thunderstore:"+key]
		if f.Kind != kind || f.Latest != "" {
			t.Errorf("%s = %+v, want kind %s and no index facts", key, f, kind)
		}
	}
}

// Every site category of an installed package reaches the frontend from the cached listing, in the site's order; a
// package the listing lacks keeps the one category its entry recorded.
func TestModFactsCarryEverySiteCategoryOfAPackage(t *testing.T) {
	e := newEnv(t)
	p, err := e.Create("lethal-company", "Lobby")
	if err != nil {
		t.Fatal(err)
	}
	addPackage(t, e, p, "Ns-Listed", map[string]string{"manifest.json": "{}"})
	addPackage(t, e, p, "Ns-Gone", map[string]string{"manifest.json": "{}"})
	if _, err := e.update("lethal-company", p.ID, func(p *Profile, _ string) error {
		for i := range p.Entries {
			p.Entries[i].Source.Category = "Picked"
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.SourceFacts = func(_, kind string, installed map[string]string) map[string]source.Facts {
		out := map[string]source.Facts{}
		if _, ok := installed["ns-listed"]; ok {
			out["ns-listed"] = source.Facts{Categories: []string{"Tools", "Mods", "Libraries"}}
		}
		return out
	}
	got, err := e.ModFacts("lethal-company", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := got["thunderstore:Ns-Listed"].Categories; !slices.Equal(c, []string{"Tools", "Mods", "Libraries"}) {
		t.Errorf("listed categories = %v", c)
	}
	if c := got["thunderstore:Ns-Gone"].Categories; !slices.Equal(c, []string{"Picked"}) {
		t.Errorf("unlisted categories = %v", c)
	}
}

func TestModFactsNameTheIDsOfManifestAndFolderMods(t *testing.T) {
	e := newEnv(t)
	p := mustCreate(t, e, "Farm")
	build := t.TempDir()
	built := time.Date(2026, 10, 26, 18, 0, 0, 0, time.UTC)
	if err := os.WriteFile(filepath.Join(build, "Dev.dll"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(build, "Dev.dll"), built, built); err != nil {
		t.Fatal(err)
	}
	if _, err := e.update("stardew", p.ID, func(p *Profile, _ string) error {
		p.Entries = append(p.Entries,
			Entry{Key: "cp", Source: Source{Kind: KindNexus}, Mods: []Component{{ID: "smapi:Pathoschild.ContentPatcher", Name: "Content Patcher"}}},
			Entry{Key: "vs", Source: Source{Kind: KindNexus}, Mods: []Component{{ID: "folder:vs", Name: "VS Mod", ModID: "vsmod"}}},
			Entry{Key: "dev", Source: Source{Kind: KindLocal, Folder: build}, Mods: []Component{{ID: "smapi:Me.Dev", Name: "Dev"}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := e.ModFacts("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f := got["smapi:Pathoschild.ContentPatcher"]; !slices.Equal(f.IDs, []string{"Pathoschild.ContentPatcher"}) || f.Kind != "" {
		t.Fatalf("SMAPI mod = %+v", f)
	}
	if f := got["folder:vs"]; !slices.Equal(f.IDs, []string{"vsmod"}) {
		t.Fatalf("folder mod = %+v", f)
	}
	// A mod built into a watched folder is as new as its last build.
	if f := got["smapi:Me.Dev"]; f.Updated != "2026-10-26T18:00:00Z" {
		t.Fatalf("development mod = %+v", f)
	}
}

func TestPackageScansAreCachedAndBounded(t *testing.T) {
	dll, err := os.ReadFile(filepath.Join("..", "dotnet", "testdata", "mod.dll"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	p, err := e.Create("lethal-company", "Lobby")
	if err != nil {
		t.Fatal(err)
	}
	addPackage(t, e, p, "Ns-Plug", map[string]string{"mod.dll": string(dll)})
	entry := Entry{Key: "ns-plug", Package: true, Source: Source{Kind: KindThunderstore, Name: "Ns-Plug"}}
	first, ok := e.scanPackage("lethal-company", entry)
	if !ok || !slices.Equal(first.ids, []string{"com.fixture.plugin"}) {
		t.Fatalf("scan = %+v, %v", first, ok)
	}
	// The DLL is gone from the store, so only the cache can answer the same again.
	dir, err := e.items.Path("lethal-company", "ns-plug")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "mod.dll")); err != nil {
		t.Fatal(err)
	}
	if again, ok := e.scanPackage("lethal-company", entry); !ok || !slices.Equal(again.ids, first.ids) || again.kind != first.kind {
		t.Fatalf("second scan = %+v, %v", again, ok)
	}
	for i := range 2 * scanCacheMax {
		e.scans.put("k"+strconv.Itoa(i), packageScan{kind: KindAssets})
	}
	if n := len(e.scans.m); n > scanCacheMax {
		t.Fatalf("cache holds %d scans, bound %d", n, scanCacheMax)
	}
}

// The plugins folder holds what the last launch deployed; a rebuilt package's store copy is what the next launch runs.
func TestPluginDLLsPreferAPackagesStoreCopyOverTheDeployedOne(t *testing.T) {
	dll, err := os.ReadFile(filepath.Join("..", "dotnet", "testdata", "mod.dll"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	p, err := e.Create("lethal-company", "Lobby")
	if err != nil {
		t.Fatal(err)
	}
	addPackage(t, e, p, "Ns-Plug", map[string]string{"mod.dll": string(dll)})
	dir, err := e.ProfileDir("lethal-company", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "BepInEx/plugins/Ns-Plug/mod.dll", string(dll))
	store, err := e.items.Path("lethal-company", "ns-plug")
	if err != nil {
		t.Fatal(err)
	}
	got := e.PluginDLLs("lethal-company", p.ID)["com.fixture.plugin"]
	if !strings.HasPrefix(got.Path, store) || got.Name != "Fixture Plugin" {
		t.Fatalf("plugin = %+v, want the store copy under %s", got, store)
	}
}

func TestModFactsGivesADevelopBuildItsProjectsCategories(t *testing.T) {
	e := newEnv(t)
	p, err := e.Create("lethal-company", "Dev")
	if err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(t.TempDir(), "out")
	writeFile(t, build, "Mod.dll", "x")
	if _, err := e.update("lethal-company", p.ID, func(p *Profile, _ string) error {
		p.Entries = append(p.Entries, Entry{
			Key: "dev", Source: Source{Kind: KindLocal, Folder: build},
			Mods: []Component{{ID: "local:Dev", Name: "Dev", Version: "1.0.0"}},
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.DevCategories = func(game, folder string) []string {
		if game == "lethal-company" && folder == build {
			return []string{"Mods", "Equipment"}
		}
		return nil
	}
	facts, err := e.ModFacts("lethal-company", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := facts["local:Dev"]
	if !slices.Equal(got.Categories, []string{"Mods", "Equipment"}) || got.Category != "Equipment" {
		t.Fatalf("categories = %v, category = %q", got.Categories, got.Category)
	}
}
