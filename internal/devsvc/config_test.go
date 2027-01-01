package devsvc

import (
	"os"
	"path/filepath"
	"slices"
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

func TestFollowOutputMovesToAReleaseBuildAndBack(t *testing.T) {
	svc, _ := testService(t, testTemplate)
	dir := fixtureProject(t, svc)
	const game = "lethal-company"
	p := settings.DevProject{Dir: dir, Name: "ShopDrop", Profile: "p"}
	p.Output = outputDir(p, configDebug)
	if err := svc.Settings.AddDevProject(game, p); err != nil {
		t.Fatal(err)
	}
	release := outputDir(p, configRelease)
	if err := os.MkdirAll(release, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(release, "ShopDrop.dll"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var moved string
	svc.Moved = func(_, output string) { moved = output }
	if out, err := svc.FollowOutput(game, dir); err != nil || out != release || moved != release {
		t.Fatalf("follow = %q, moved %q, %v", out, moved, err)
	}
	if got := svc.Settings.Get().GamePrefs(game).ExtraModsFolderList(); !slices.Equal(got, []string{release}) {
		t.Fatalf("extra folders = %v", got)
	}
	if out, err := svc.SetBuildConfig(game, dir, configDebug); err != nil || out != p.Output || moved != p.Output {
		t.Fatalf("held to debug = %q, moved %q, %v", out, moved, err)
	}
}
