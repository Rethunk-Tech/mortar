package profile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/go-safefs"
)

func sidecarPath(s *Store, id string) string {
	return filepath.Join(s.root, "stardew", "."+id+".name")
}

func TestSidecarWrittenOnMoveCreateAndRename(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()
	p := mustCreate(t, s, "Farm")
	if _, err := os.Stat(sidecarPath(s, p.ID)); !os.IsNotExist(err) {
		t.Fatalf("unlinked create wrote a sidecar: %v", err)
	}
	moved, err := s.MoveToFolder("stardew", p.ID, parent)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := safefs.ReadFile(sidecarPath(s, moved.ID)); err != nil || string(b) != "Farm" {
		t.Fatalf("move sidecar = %q, %v", b, err)
	}
	q, err := s.CreateIn("stardew", "Far", parent)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := safefs.ReadFile(sidecarPath(s, q.ID)); err != nil || string(b) != "Far" {
		t.Fatalf("create sidecar = %q, %v", b, err)
	}
	renamed, err := s.Rename("stardew", q.ID, "Renamed")
	if err != nil || renamed.Name != "Renamed" {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	if b, err := safefs.ReadFile(sidecarPath(s, q.ID)); err != nil || string(b) != "Renamed" {
		t.Fatalf("rename sidecar = %q, %v", b, err)
	}
}

func TestSidecarBackfillOnList(t *testing.T) {
	s := newStore(t)
	p, err := s.CreateIn("stardew", "Far", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := sidecarPath(s, p.ID)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List("stardew"); err != nil {
		t.Fatal(err)
	}
	if b, err := safefs.ReadFile(path); err != nil || string(b) != "Far" {
		t.Fatalf("absent sidecar after List = %q, %v", b, err)
	}
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List("stardew"); err != nil {
		t.Fatal(err)
	}
	if b, err := safefs.ReadFile(path); err != nil || string(b) != "Far" {
		t.Fatalf("stale sidecar after List = %q, %v", b, err)
	}
}

func TestMissingProfileListsSidecarName(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()
	p, err := s.CreateIn("stardew", "Far", parent)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(parent, "stardew-"+p.ID)
	if err := os.Rename(want, want+".away"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List("stardew")
	if err != nil || len(list) != 1 || !list[0].Missing || list[0].Name != "Far" {
		t.Fatalf("missing with sidecar = %+v, %v", list, err)
	}
}

func TestMissingProfileEmptyNameWithoutSidecar(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()
	p, err := s.CreateIn("stardew", "Far", parent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sidecarPath(s, p.ID)); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(parent, "stardew-"+p.ID)
	if err := os.Rename(want, want+".away"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List("stardew")
	if err != nil || len(list) != 1 || !list[0].Missing || list[0].Name != "" {
		t.Fatalf("missing without sidecar = %+v, %v", list, err)
	}
}

func TestSidecarRemovedOnForgetMoveHomeAndDelete(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()

	p, err := s.CreateIn("stardew", "Gone", parent)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(parent, "stardew-"+p.ID)
	if err := os.Rename(folder, folder+".away"); err != nil {
		t.Fatal(err)
	}
	path := sidecarPath(s, p.ID)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetFolder("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("forget left sidecar: %v", err)
	}

	q, err := s.CreateIn("stardew", "Home", parent)
	if err != nil {
		t.Fatal(err)
	}
	qPath := sidecarPath(s, q.ID)
	if _, err := s.MoveHome("stardew", q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(qPath); !os.IsNotExist(err) {
		t.Fatalf("move home left sidecar: %v", err)
	}

	r, err := s.CreateIn("stardew", "Del", parent)
	if err != nil {
		t.Fatal(err)
	}
	rPath := sidecarPath(s, r.ID)
	if err := s.Delete("stardew", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rPath); !os.IsNotExist(err) {
		t.Fatalf("delete left sidecar: %v", err)
	}
}

func TestScanIgnoresNameSidecar(t *testing.T) {
	s := newStore(t)
	gameDir := filepath.Join(s.root, "stardew")
	if err := os.MkdirAll(gameDir, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef"
	if err := os.WriteFile(filepath.Join(gameDir, "."+id+".name"), []byte("Ghost"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := s.List("stardew")
	if err != nil || len(list) != 0 {
		t.Fatalf("List treated sidecar as a profile: %+v, %v", list, err)
	}
	counts, err := s.ProfileCounts()
	if err != nil || counts["stardew"] != 0 {
		t.Fatalf("ProfileCounts treated sidecar as a profile: %v, %v", counts, err)
	}
	ents, err := os.ReadDir(gameDir)
	if err != nil || len(ents) != 1 {
		t.Fatalf("setup: %v, %v", ents, err)
	}
	if isProfileDir(filepath.Join(gameDir, ents[0].Name()), ents[0]) || isBrokenLink(filepath.Join(gameDir, ents[0].Name()), ents[0]) {
		t.Fatal("isProfileDir or isBrokenLink accepted a sidecar")
	}
}
