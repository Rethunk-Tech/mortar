package overlay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/bridge"
)

func TestWriteBridgeConfigUsesPascalCaseAndMode(t *testing.T) {
	dir := t.TempDir()
	mod := filepath.Join(dir, bridge.SMAPI.ModFolder)
	if err := WriteBridgeConfig(mod, BridgeConfig{OverlayEnabled: true, OverlayPort: 8123, OverlayToken: "secret-token"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mod, "config.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows reports every file as 0666; only POSIX modes can show the file is private.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	raw, err := safefs.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"OverlayEnabled", "OverlayPort", "OverlayToken"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("missing %s: %s", k, raw)
		}
	}
	if m["OverlayEnabled"] != true || m["OverlayPort"] != float64(8123) || m["OverlayToken"] != "secret-token" {
		t.Fatalf("config = %s", raw)
	}
}

func TestWriteProfileConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := BridgeConfig{OverlayEnabled: true, OverlayPort: 8123, OverlayToken: "tok"}
	if err := WriteProfileConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, filepath.FromSlash(ProfileConfigFile))
	raw, err := safefs.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m["OverlayEnabled"] != true || m["OverlayPort"] != float64(8123) || m["OverlayToken"] != "tok" {
		t.Fatalf("config %s (%v)", raw, err)
	}
	if info, err := os.Stat(path); err != nil || (info.Mode().Perm() != 0o600 && runtime.GOOS != "windows") {
		t.Fatalf("mode %v %v", info, err)
	}
	cfg.OverlayEnabled = false
	if err := WriteProfileConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config kept after off: %v", err)
	}
	if err := WriteProfileConfig(dir, cfg); err != nil {
		t.Fatalf("off twice: %v", err)
	}
}

func TestWriteBridgeConfigOffClearsEnabled(t *testing.T) {
	dir := t.TempDir()
	mod := filepath.Join(dir, bridge.SMAPI.ModFolder)
	if err := WriteBridgeConfig(mod, BridgeConfig{OverlayEnabled: true, OverlayPort: 9000, OverlayToken: "keep"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteBridgeConfig(mod, BridgeConfig{OverlayEnabled: false, OverlayPort: 9000, OverlayToken: "keep"}); err != nil {
		t.Fatal(err)
	}
	raw, err := safefs.ReadFile(filepath.Join(mod, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c BridgeConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.OverlayEnabled || c.OverlayPort != 9000 || c.OverlayToken != "keep" {
		t.Fatalf("%+v", c)
	}
}

func TestApplyToModsWritesEachBridgeFolder(t *testing.T) {
	mods := t.TempDir()
	a := filepath.Join(mods, "bridge-1.0.1", bridge.SMAPI.ModFolder)
	b := filepath.Join(mods, "other", "NotBridge")
	if err := os.MkdirAll(a, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ApplyToMods(mods, BridgeConfig{OverlayEnabled: false, OverlayPort: 8123, OverlayToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a, "config.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b, "config.json")); err == nil {
		t.Fatal("wrote config into a non-bridge folder")
	}
}

func TestFileURLQueryNames(t *testing.T) {
	got := FileURL("/data/overlay/index.html", 8123, "ab&c")
	if !strings.HasPrefix(got, "file:///data/overlay/index.html?") {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(got, "port=8123") || !strings.Contains(got, "token=ab") {
		t.Fatalf("got %q", got)
	}
}

func TestWritePageLaysOutIndex(t *testing.T) {
	dir := t.TempDir()
	if err := WritePage(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := safefs.ReadFile(PagePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "params.get(\"token\")") || !strings.Contains(string(raw), "params.get(\"port\")") {
		t.Fatalf("page missing query params: %s", raw[:min(200, len(raw))])
	}
}

func TestPageReadsTheStardewLayoutKeys(t *testing.T) {
	for _, key := range []string{"dayOfWeek", "daysLeftInSeason", "friendName", "friendHearts", "petName", "petType", "petWatered"} {
		if !strings.Contains(string(page), "data."+key) {
			t.Fatalf("page does not read %s", key)
		}
	}
}

func TestPageHasALayoutForEachBridgeGame(t *testing.T) {
	for _, game := range []string{`"lethal-company"`, `valheim:`, `layouts[data.game]`} {
		if !strings.Contains(string(page), game) {
			t.Fatalf("page has no %s layout", game)
		}
	}
}
