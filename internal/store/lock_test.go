package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A read must not wait behind another item's extraction and scan, and an add that knows the item's origin is one
// index write that the profile's following Touch does not repeat.
func TestReadsGoOnDuringAnInstall(t *testing.T) {
	s := OpenAt(t.TempDir())
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := s.AddHashedDir(t.Context(), "stardew", src)
	if err != nil {
		t.Fatal(err)
	}
	filling, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- s.admit(t.Context(), "stardew", "nexus-1-2", false, Origin{Source: "modrinth", Package: "p", Version: "1", Name: "N"},
			func() (string, error) { return strings.Repeat("a", 64), nil },
			func(tmp string) error {
				close(filling)
				<-release
				return os.WriteFile(filepath.Join(tmp, "b.txt"), []byte("b"), 0o600)
			}, func() int64 { return 0 })
	}()
	<-filling
	read := make(chan error, 1)
	go func() {
		_, err := s.Path("stardew", held)
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Path waited for the install")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if source, pkg, version, _ := s.Meta("stardew", "nexus-1-2"); source != "modrinth" || pkg != "p" || version != "1" || s.Name("stardew", "nexus-1-2") != "N" {
		t.Fatalf("origin = %q %q %q", source, pkg, version)
	}
	before, err := os.Stat(s.indexPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Touch("stardew", "nexus-1-2"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(s.indexPath())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("touching a key just bound rewrote the index")
	}
}
