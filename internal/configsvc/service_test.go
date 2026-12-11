package configsvc

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/modconfig"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/testenv"
	"github.com/Rethunk-Tech/mortar/internal/testenv/modfixture"
)

type fakeProfiles struct {
	dir, folder, config, shipped string
	mods                         []profile.Mod
	dlls                         map[string]profile.PluginDLL
}

func (f fakeProfiles) ProfileDir(string, string) (string, error) { return f.dir, nil }
func (f fakeProfiles) ModFolder(_, _, _ string, id mod.ID) (string, error) {
	if id != "Author.Mod" {
		return "", errors.New("no such mod")
	}
	return f.folder, nil
}

func (f fakeProfiles) ReadConfig(string, string, string, mod.ID) (string, error) {
	return f.config, nil
}

func (f fakeProfiles) ShippedConfig(string, string, string, mod.ID) (string, bool) {
	return f.shipped, f.shipped != ""
}

func (fakeProfiles) ContentSchema(string, string, string, mod.ID) (modconfig.Schema, error) {
	return modconfig.Schema{}, nil
}

func (f fakeProfiles) UserMods(string, string) ([]profile.Mod, error) { return f.mods, nil }

func (f fakeProfiles) ConfigView(string, string) (profile.ConfigView, error) {
	return profile.ConfigView{
		ModFolder:     func(key string, id mod.ID) (string, error) { return f.ModFolder("", "", key, id) },
		ReadConfig:    func(key string, id mod.ID) (string, error) { return f.ReadConfig("", "", key, id) },
		ShippedConfig: func(key string, id mod.ID) (string, bool) { return f.ShippedConfig("", "", key, id) },
		PluginGUIDs:   func(id mod.ID) []string { return f.PluginGUIDs("", "", id) },
	}, nil
}

func (fakeProfiles) SeedConfigs(string, string) error { return nil }

func (f fakeProfiles) PluginDLLs(string, string) map[string]profile.PluginDLL { return f.dlls }

func (fakeProfiles) PluginGUIDs(_, _ string, id mod.ID) []string {
	switch id {
	case "thunderstore:Ex-BetterStuff":
		return []string{"com.example.BetterStuff"}
	case "folder:carryon":
		return []string{"carryon"}
	case "thunderstore:Ex-Fixture":
		return []string{"com.fixture.plugin"}
	}
	return nil
}

func BenchmarkSchema(b *testing.B) {
	testfs.DataHome(b)
	_, profiles := testenv.Stores(b)
	shape := modfixture.Real
	shape.FilesMedian, shape.FilesSpread = 1, 0
	shape.PatchesMedian, shape.PatchesSpread = 1, 0
	id := modfixture.Profile(b, profiles, shape)
	mods, err := profiles.UserMods("stardew", id)
	if err != nil || len(mods) == 0 {
		b.Fatalf("mods: %v", err)
	}
	modID := mods[0].ID
	folder, err := profiles.ModFolder("stardew", id, "", modID)
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "config.json"), []byte(`{"Speed":2}`), 0o600); err != nil {
		b.Fatal(err)
	}
	s := &Service{Profiles: profiles}
	b.ResetTimer()
	for b.Loop() {
		if _, err := s.Schema("stardew", id, string(modID), "config.json"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFilesOfAPackageAreItsPluginsConfigs(t *testing.T) {
	s, _ := newService(t)
	files, err := s.Files("g", "p", "thunderstore:Ex-BetterStuff")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name != "com.example.betterstuff.cfg" {
		t.Fatalf("files = %+v, want the plugin's .cfg", files)
	}
	if files, _ := s.Files("g", "p", "thunderstore:Ex-Other"); len(files) != 0 {
		t.Fatalf("another package's files = %+v, want none", files)
	}
}

func newService(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "BepInEx", "config")
	if err := os.MkdirAll(cfg, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "com.example.betterstuff.cfg"), []byte(fixture(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "mods", "m")
	if err := os.MkdirAll(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "config.json"), []byte(`{"Speed": 2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := fakeProfiles{dir: dir, folder: folder, config: `{"Speed": 2}`, shipped: `{"Speed": 1}`}
	return &Service{Profiles: p}, filepath.Join(cfg, "com.example.betterstuff.cfg")
}

func TestFilesSetResetOnABepInExFile(t *testing.T) {
	s, path := newService(t)
	files, err := s.Files("lc", "p", "com.example.betterstuff")
	if err != nil || len(files) != 1 || files[0].Format != FormatBepInEx || files[0].Label != "LC Better Stuff" {
		t.Fatalf("files %+v %v", files, err)
	}
	if err := s.Set(t.Context(), "lc", "p", "com.example.betterstuff", files[0].Name, "General", "LeaveDelay", "60"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(t.Context(), "lc", "p", "com.example.betterstuff", files[0].Name, "General", "LeaveDelay", "9999"); err == nil {
		t.Fatal("out of range must be refused")
	}
	if n, err := s.ResetAll(t.Context(), "lc", "p", "com.example.betterstuff", files[0].Name); err != nil || n != 0 {
		t.Fatalf("reset all: %d %v", n, err)
	}
	got, _ := os.ReadFile(filepath.Clean(path))
	want := strings.NewReplacer(
		"LeaveDelay = 120", "LeaveDelay = 90",
		"ScrapMultiplier = 1.25", "ScrapMultiplier = 1",
		"Mode = Hard", "Mode = Normal",
		"Label = Night Shift", "Label = Crew",
		"Tint = FF8800FF", "Tint = FFFFFFFF",
	).Replace(fixture(t))
	if string(got) != want {
		t.Fatalf("reset all must change only values:\n%s", got)
	}
}

func TestJSONFileGoesThroughTheProfileSetter(t *testing.T) {
	s, _ := newService(t)
	var field, value string
	s.SetJSON = func(_, _ string, _ mod.ID, sets []profile.ConfigSet) error {
		field, value = sets[0].Field, sets[0].Value
		return nil
	}
	files, _ := s.Files("stardew", "p", "Author.Mod")
	if len(files) != 1 || files[0].Format != FormatSMAPI {
		t.Fatalf("files %+v", files)
	}
	if err := s.Reset(t.Context(), "stardew", "p", "Author.Mod", "config.json", "", "Speed"); err != nil || field != "Speed" || value != "1" {
		t.Fatalf("reset wrote %q=%q: %v", field, value, err)
	}
	s.Running = func(string, string) bool { return true }
	if err := s.Set(t.Context(), "stardew", "p", "Author.Mod", "config.json", "", "Speed", "3"); err != nil || value != "3" {
		t.Fatalf("a running game's config was not written: %v", err)
	}
	s.Starting = func(string, string) bool { return true }
	if err := s.Set(t.Context(), "stardew", "p", "Author.Mod", "config.json", "", "Speed", "4"); err == nil {
		t.Fatal("a launch placing files must block writes")
	}
}

func TestResetAllLeavesEntriesWithoutADefaultAndCountsThem(t *testing.T) {
	s, _ := newService(t)
	base := s.Profiles
	s.Profiles = noExtra{base, `{"Speed": 2, "Extra": "x"}`}
	var wrote []string
	s.SetJSON = func(_, _ string, _ mod.ID, sets []profile.ConfigSet) error {
		for _, c := range sets {
			wrote = append(wrote, c.Field+"="+c.Value)
		}
		return nil
	}
	n, err := s.ResetAll(t.Context(), "stardew", "p", "Author.Mod", "config.json")
	if err != nil || n != 1 || len(wrote) != 1 || wrote[0] != "Speed=1" {
		t.Fatalf("skipped %d wrote %v err %v", n, wrote, err)
	}
}

type noExtra struct {
	Profiles
	config string
}

func (n noExtra) ReadConfig(string, string, string, mod.ID) (string, error) { return n.config, nil }

func TestSetRefusesNamesOutsideTheConfigFolder(t *testing.T) {
	s, _ := newService(t)
	for _, name := range []string{"../../evil.cfg", "sub/x.cfg", "x.json", "/etc/passwd"} {
		if _, err := s.cfgPath("lethal-company", "p", name); err == nil {
			t.Errorf("cfgPath accepted %q", name)
		}
	}
}

func TestSMAPITypesComeFromTheValueThenTheShippedDefault(t *testing.T) {
	t.Parallel()
	shipped := `{"Enabled":true,"Count":3,"Ratio":0.5,"Name":"x","Mode":true}`
	current := `{"Enabled":null,"Count":"7","Ratio":0.25,"Name":"y","Mode":"maybe","Extra":false}`
	sc, err := jsonSchema(ConfigFile{Name: jsonName, Format: FormatSMAPI}, current, shipped, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range sc.Sections[0].Entries {
		got[e.Key] = e.Type
	}
	want := map[string]string{"Enabled": TypeBool, "Count": TypeInt, "Ratio": TypeFloat, "Name": TypeString, "Mode": TypeString, "Extra": TypeBool}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s is %s, want %s", k, got[k], w)
		}
	}
}

func TestContentPatcherFieldsTypeFromConfigSchema(t *testing.T) {
	t.Parallel()
	cp, err := modconfig.Parse([]byte(`{"ConfigSchema":{
		"MistEffects":{"AllowValues":"true, false","Default":"true","Description":"Mist"},
		"Mixed":{"AllowValues":"False, True","Default":"False"},
		"Season":{"AllowValues":"Spring, Summer","Default":"Spring"},
		"Crops":{"AllowValues":"Corn, Kale","AllowMultiple":true,"Default":"Corn"},
		"Nick":{},
		"NotYet":{"AllowValues":"true, false","Default":"false"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	current := `{"MistEffects":"true","Mixed":"True","Season":"Summer","Crops":"Corn, Kale","Nick":"default"}`
	sc, err := jsonSchema(ConfigFile{Name: jsonName, Format: FormatSMAPI}, current, "", nil, cp)
	if err != nil {
		t.Fatal(err)
	}
	type shape struct {
		typ, def string
		values   int
		flags    bool
	}
	got := map[string]shape{}
	for _, e := range sc.Sections[0].Entries {
		got[e.Key] = shape{e.Type, e.Default, len(e.Values), e.Flags}
	}
	want := map[string]shape{
		"MistEffects": {TypeBool, "true", 0, false},
		"Mixed":       {TypeBool, "False", 0, false},
		"Season":      {TypeEnum, "Spring", 2, false},
		"Crops":       {TypeEnum, "Corn", 2, true},
		"Nick":        {TypeString, "", 0, false},
		"NotYet":      {TypeBool, "false", 0, false},
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %+v, want %+v", k, got[k], w)
		}
	}
}

// A Vintage Story mod's settings are the profile's copy of ModConfig, matched to the mod by the mod id its
// modinfo.json gives, in the file name's own spelling.
func TestModConfigJSONIsMatchedByModIDAndEditedInPlace(t *testing.T) {
	s, _ := newService(t)
	p, ok := s.Profiles.(fakeProfiles)
	if !ok {
		t.Fatal("not the fake profile store")
	}
	mc := filepath.Join(p.dir, "ModConfig")
	if err := os.MkdirAll(mc, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"CarryOnConfig.json": `{"InteractDistance": 2.5, "Allowed": true}`, "OtherMod.json": `{"A": 1}`} {
		if err := os.WriteFile(filepath.Join(mc, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p.mods = []profile.Mod{{ID: "folder:carryon", Name: "Carry On", Enabled: true}}
	s.Profiles = p
	files, err := s.Files("vintage-story", "p", "folder:carryon")
	if err != nil || len(files) != 1 || files[0].Name != "CarryOnConfig.json" || files[0].Format != FormatJSON {
		t.Fatalf("files = %+v, %v", files, err)
	}
	if err := s.Set(t.Context(), "vintage-story", "p", "folder:carryon", "CarryOnConfig.json", "", "InteractDistance", "3"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Clean(filepath.Join(mc, "CarryOnConfig.json"))); !strings.Contains(string(got), `"InteractDistance": 3`) || strings.Index(string(got), "InteractDistance") > strings.Index(string(got), "Allowed") {
		t.Fatalf("file = %s", got)
	}
	// A copied mod config swap goes back over the profile's folder when the game exits, so a running game refuses.
	s.Running = func(string, string) bool { return true }
	if err := s.Set(t.Context(), "vintage-story", "p", "folder:carryon", "CarryOnConfig.json", "", "InteractDistance", "4"); err == nil {
		t.Fatal("a swapped-in mod config folder was written while the game ran")
	}
	s.Running = nil
	list, err := s.Mods("vintage-story", "p")
	if err != nil || len(list.Mods) != 1 || len(list.Other) != 2 || !slices.ContainsFunc(list.Other, func(f ModFile) bool { return f.Name == "OtherMod.json" }) {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

// A mod's other text files in BepInEx's config folder (its package's subfolder, or a file named for it) are listed for
// that mod and edited whole; anything else is listed as nobody's.
func TestTextFilesAreMatchedByPackageAndEditedWhole(t *testing.T) {
	s, cfgPath := newService(t)
	cfg := filepath.Dir(cfgPath)
	for name, body := range map[string]string{
		"Ex-BetterStuff/rules.yaml": "speed: 2\n",
		"BetterStuff.toml":          "speed = 2\n",
		"BetterStuff.sync.json":     `{"version":1,"settings":[]}`,
		"Unrelated.xml":             "\ufeff<x/>",
		"Ex-BetterStuff/icon.png":   "png",
	} {
		p := filepath.Join(cfg, filepath.FromSlash(name))
		testfs.WriteAt(t, p, []byte(body))
	}
	const id = "thunderstore:Ex-BetterStuff"
	files, err := s.Files("g", "p", id)
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, f := range files {
		if f.Format == FormatText {
			text = append(text, f.Name)
		}
	}
	slices.Sort(text)
	if !slices.Equal(text, []string{"BetterStuff.toml", "Ex-BetterStuff/rules.yaml"}) {
		t.Fatalf("text files = %v", text)
	}
	list, err := s.Mods("g", "p")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list.Other, func(f ModFile) bool { return f.Name == "Unrelated.xml" && f.Format == FormatText }) {
		t.Fatalf("other files = %+v, want Unrelated.xml", list.Other)
	}
	if got, err := s.Text("g", "p", id, "Ex-BetterStuff/rules.yaml"); err != nil || got != "speed: 2\n" {
		t.Fatalf("text %q %v", got, err)
	}
	if err := s.SetText("g", "p", id, "Ex-BetterStuff/rules.yaml", "speed: 3\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := safefs.ReadFile(filepath.Join(cfg, "Ex-BetterStuff", "rules.yaml")); string(b) != "speed: 3\n" {
		t.Fatalf("written %q", b)
	}
	if got, _ := s.Text("g", "p", "", "Unrelated.xml"); got != "<x/>" {
		t.Fatalf("a BOM reached the editor: %q", got)
	}
	if err := s.SetText("g", "p", "", "Unrelated.xml", "<y/>"); err != nil {
		t.Fatal(err)
	}
	if b, _ := safefs.ReadFile(filepath.Join(cfg, "Unrelated.xml")); string(b) != "\ufeff<y/>" {
		t.Fatalf("the BOM was not kept: %q", b)
	}
	if err := s.SetText("g", "p", id, "../escape.yaml", "x"); err == nil {
		t.Fatal("a name outside the config folder was written")
	}
	s.Starting = func(string, string) bool { return true }
	if err := s.SetText("g", "p", id, "BetterStuff.toml", "x"); err == nil {
		t.Fatal("a file was written while its game was starting")
	}
}

func TestKeptHostValuesWaitForTheGameToClose(t *testing.T) {
	s, path := newService(t)
	running := true
	s.Running = func(string, string) bool { return running }
	files, err := s.Files("lc", "p", "com.example.betterstuff")
	if err != nil {
		t.Fatal(err)
	}
	s.hostKept = map[hostKey][]edit{{"lc", "p", "com.example.betterstuff", files[0].Name}: {{"General", "LeaveDelay", "60"}}}
	if _, err := s.Schema("lc", "p", "com.example.betterstuff", files[0].Name); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Clean(path)); !strings.Contains(string(got), "LeaveDelay = 120") {
		t.Fatal("a kept value was written while the game ran")
	}
	running = false
	schema, err := s.Schema("lc", "p", "com.example.betterstuff", files[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Clean(path)); !strings.Contains(string(got), "LeaveDelay = 60") {
		t.Fatalf("the kept value was not written once the game closed:\n%s", got)
	}
	for _, sec := range schema.Sections {
		for _, e := range sec.Entries {
			if e.Key == "LeaveDelay" && e.Value != "60" {
				t.Fatalf("schema after writing shows %+v", e)
			}
		}
	}
}

func TestKeptHostValuesSurviveARestartAndFlushWhenTheGameCloses(t *testing.T) {
	testfs.DataHome(t)
	s, path := newService(t)
	files, err := s.Files("lc", "p", "com.example.betterstuff")
	if err != nil {
		t.Fatal(err)
	}
	s.hostMu.Lock()
	s.loadKept()
	s.hostKept[hostKey{"lc", "p", "com.example.betterstuff", files[0].Name}] = []edit{{"General", "LeaveDelay", "60"}}
	s.saveKept()
	s.hostMu.Unlock()

	running := true
	next := &Service{Profiles: s.Profiles, Running: func(string, string) bool { return running }}
	next.FlushKept()
	if got, _ := os.ReadFile(filepath.Clean(path)); !strings.Contains(string(got), "LeaveDelay = 120") {
		t.Fatal("a kept value was written while the game ran")
	}
	running = false
	next.FlushKept()
	if got, _ := os.ReadFile(filepath.Clean(path)); !strings.Contains(string(got), "LeaveDelay = 60") {
		t.Fatalf("the kept value was not written on unlock:\n%s", got)
	}
	if again := (&Service{Profiles: s.Profiles}); len(func() map[hostKey][]edit { again.loadKept(); return again.hostKept }()) != 0 {
		t.Fatal("a written value stayed kept")
	}
}

func TestApplyBepInExParsesOnceAndKeepsEveryEdit(t *testing.T) {
	t.Parallel()
	text := "[A]\r\n\r\n## x\r\n# Setting type: Int32\r\n# Default value: 1\r\nOne = 1\r\n\r\n# Setting type: Int32\r\n# Default value: 2\r\nTwo = 2\r\n"
	got, err := applyBepInEx(text, []edit{{"A", "One", "7"}, {"A", "Two", "8"}, {"A", "One", "9"}}, bound{}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("One = 1", "One = 9", "Two = 2", "Two = 8").Replace(text)
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestApplyBepInExRestoresAValueSetBackToItsOriginal(t *testing.T) {
	t.Parallel()
	text := "[A]\n\n# Setting type: Int32\n# Default value: 1\nOne = 1\n"
	got, err := applyBepInEx(text, []edit{{"A", "One", "9"}, {"A", "One", "1"}}, bound{}, false)
	if err != nil || got != text {
		t.Fatalf("got %q, %v; want the file unchanged", got, err)
	}
}
