package devsvc

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/settings"
)

func TestWantedConfigFollowsTheNewestBuildUnlessHeld(t *testing.T) {
	p := settings.DevProject{Dir: t.TempDir(), Name: "Mod"}
	write := func(config string, age time.Duration) {
		t.Helper()
		f := filepath.Join(outputDir(p, config), "Mod.dll")
		if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(f, at, at); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		if got := wantedConfig(p); got != want {
			t.Fatalf("config = %q, want %q", got, want)
		}
	}
	check(configDebug)
	write(configDebug, time.Hour)
	write(configRelease, time.Minute)
	check(configRelease)
	write(configDebug, 0)
	check(configDebug)
	p.Config = configRelease
	check(configRelease)
}
