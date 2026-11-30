package bepinex5

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/loader"
	"github.com/Rethunk-Tech/mortar/internal/overlay"
)

func TestArmOverlayWritesAndClearsTheBridgeConfig(t *testing.T) {
	var l loader.OverlayArmer = Loader{}
	dir := t.TempDir()
	path := filepath.Join(dir, filepath.FromSlash(overlay.ProfileConfigFile))
	if err := l.ArmOverlay(dir, true, 8123, "tok"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := l.ArmOverlay(dir, false, 8123, "tok"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config kept after off: %v", err)
	}
}
