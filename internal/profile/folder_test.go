package profile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"
)

// A profile moved to a folder on another filesystem (/var/tmp is not the tmpfs the store lives on here) keeps working
// from its usual place, and comes back whole.
func TestProfileMovesToAFolderAndHome(t *testing.T) {
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	home := filepath.Join(s.root, "stardew", p.ID)
	mod := filepath.Join(home, "mods", "x", "file.dll")
	testfs.WriteAt(t, mod, []byte("dll"))
	parent := t.TempDir()

	if _, err := s.MoveToFolder("stardew", p.ID, "relative"); err == nil {
		t.Error("a relative folder was accepted")
	}
	if _, err := s.MoveToFolder("stardew", p.ID, s.root); err == nil {
		t.Error("a folder under the data folder was accepted")
	}
	moved, err := s.MoveToFolder("stardew", p.ID, parent)
	want := filepath.Join(parent, "stardew-"+p.ID)
	if err != nil || moved.Folder != want {
		t.Fatalf("moved = %+v, %v", moved, err)
	}
	if b, err := os.ReadFile(filepath.Clean(filepath.Join(want, "mods", "x", "file.dll"))); err != nil || string(b) != "dll" {
		t.Fatalf("file in the folder = %q, %v", b, err)
	}
	if _, err := s.SetAppearance("stardew", p.ID, "teal", ""); err != nil {
		t.Fatalf("write through the link: %v", err)
	}
	listed, err := s.List("stardew")
	if err != nil || len(listed) != 1 || listed[0].Folder != want || listed[0].Color != "teal" {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	if c, err := s.CheckFolder("stardew", p.ID); err != nil || !c.OK {
		t.Fatalf("check = %+v, %v", c, err)
	}
	if err := os.Rename(want, want+".away"); err != nil {
		t.Fatal(err)
	}
	if c, err := s.CheckFolder("stardew", p.ID); err != nil || c.OK || c.Problem == "" {
		t.Fatalf("a missing folder checked as %+v, %v", c, err)
	}
	if err := os.Rename(want+".away", want); err != nil {
		t.Fatal(err)
	}

	back, err := s.MoveHome("stardew", p.ID)
	if err != nil || back.Folder != "" || back.Color != "teal" {
		t.Fatalf("home = %+v, %v", back, err)
	}
	if fi, err := os.Lstat(home); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("usual place after the move home: %v, %v", fi, err)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Errorf("the folder was left behind: %v", err)
	}

	if _, err := s.MoveToFolder("stardew", p.ID, parent); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(s.trash, "stardew", p.ID, "mods", "x", "file.dll")); err != nil || string(b) != "dll" {
		t.Errorf("trashed profile file = %q, %v", b, err)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Errorf("deleting left the folder behind: %v", err)
	}
}

func TestMovesRefuseALinkToAFolderMortarDidNotMake(t *testing.T) {
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	home := filepath.Join(s.root, "stardew", p.ID)
	install := filepath.Join(t.TempDir(), "RealInstall")
	if err := os.MkdirAll(install, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(install, "game.exe")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}
	if err := safefs.LinkDir(home, install); err != nil {
		t.Fatal(err)
	}
	if err := s.bringHome("stardew", p.ID, home); err == nil {
		t.Error("bringHome followed a link to a folder with the wrong name")
	}
	if err := s.relocate("stardew", p.ID, home, filepath.Join(t.TempDir(), "stardew-"+p.ID)); err == nil {
		t.Error("relocate followed a link to a folder with the wrong name")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("the player's folder was touched: %v", err)
	}
}

// A profile made in a chosen folder lives there behind a link; one whose folder goes missing still lists, refuses work
// with the way out, and comes back by Locate (same id only) or leaves by Forget without touching the folder.
func TestCreateInAFolderAndRecoverAMissingOne(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()
	p, err := s.CreateIn("stardew", "Far", parent)
	want := filepath.Join(parent, "stardew-"+p.ID)
	if err != nil || p.Folder != want {
		t.Fatalf("created = %+v, %v", p, err)
	}
	if _, err := os.Stat(filepath.Join(want, "profile.json")); err != nil {
		t.Fatalf("profile.json is not in the chosen folder: %v", err)
	}
	other := mustCreate(t, s, "Other")
	for name, bad := range map[string]string{
		"data folder":     s.root,
		"inside another":  filepath.Join(s.root, "stardew", other.ID),
		"this one's own":  want,
		"through a link":  linkTo(t, want),
		"missing parent":  filepath.Join(parent, "nope"),
		"relative parent": "rel",
	} {
		if _, err := s.CreateIn("stardew", "Bad", bad); err == nil {
			t.Errorf("%s: a folder was accepted", name)
		}
	}
	if list, _ := s.List("stardew"); len(list) != 2 {
		t.Fatalf("a refused create left %d profiles", len(list))
	}

	if err := os.Rename(want, want+".away"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List("stardew")
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	var row Profile
	for _, q := range list {
		if q.ID == p.ID {
			row = q
		}
	}
	if !row.Missing || row.MissingReason == "" || row.Folder != want {
		t.Fatalf("missing row = %+v", row)
	}
	if _, err := s.Get("stardew", p.ID); err == nil {
		t.Error("a missing profile was read")
	}
	if _, err := s.Rename("stardew", p.ID, "x"); err == nil {
		t.Error("a missing profile was renamed")
	}
	if dam, _ := s.ListDamaged("stardew"); len(dam) != 1 || dam[0].ID != p.ID {
		t.Errorf("the needs-attention list = %+v", dam)
	}

	if _, err := s.LocateFolder("stardew", p.ID, t.TempDir()); err == nil {
		t.Error("a folder without the profile was accepted")
	}
	if _, err := s.LocateFolder("stardew", p.ID, filepath.Join(s.root, "stardew", other.ID)); err == nil {
		t.Error("another profile's folder was accepted")
	}
	back, err := s.LocateFolder("stardew", p.ID, want+".away")
	if err != nil || back.Missing || back.Folder != want+".away" {
		t.Fatalf("located = %+v, %v", back, err)
	}

	keep := t.TempDir()
	q, err := s.CreateIn("stardew", "Gone", keep)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(keep, "stardew-"+q.ID)
	if err := os.Rename(folder, folder+".away"); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetFolder("stardew", q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(folder+".away", "profile.json")); err != nil {
		t.Errorf("forgetting touched the folder: %v", err)
	}
	if err := s.ForgetFolder("stardew", other.ID); err == nil {
		t.Error("a profile that is not missing was forgotten")
	}
}

func linkTo(t *testing.T, dir string) string {
	t.Helper()
	l := filepath.Join(t.TempDir(), "via")
	if err := os.Symlink(dir, l); err != nil {
		t.Fatal(err)
	}
	return l
}

// A profile located at a folder under another name is still the player's profile: it moves home and deletes like any,
// and the renamed folder goes with it.
func TestALocatedRenamedFolderMovesHomeAndDeletes(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()
	for _, finish := range []string{"home", "delete"} {
		p, err := s.CreateIn("stardew", "Far", parent)
		if err != nil {
			t.Fatal(err)
		}
		made := filepath.Join(parent, "stardew-"+p.ID)
		renamed := filepath.Join(parent, "my "+finish)
		if err := os.Rename(made, renamed); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LocateFolder("stardew", p.ID, renamed); err != nil {
			t.Fatal(err)
		}
		if finish == "home" {
			back, err := s.MoveHome("stardew", p.ID)
			if err != nil || back.Folder != "" {
				t.Fatalf("home = %+v, %v", back, err)
			}
		} else if err := s.Delete("stardew", p.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(renamed); !os.IsNotExist(err) {
			t.Errorf("%s left the renamed folder behind: %v", finish, err)
		}
	}
}

// A create that fails after making the folder removes both it and the link.
func TestCreateInRollsBackItsFolder(t *testing.T) {
	s := newStore(t)
	parent := t.TempDir()
	home := filepath.Join(s.root, "stardew", "0123456789abcdef")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.createLinked("stardew", "0123456789abcdef", parent, home); err == nil {
		t.Fatal("a link was made over a folder")
	}
	if left, _ := os.ReadDir(parent); len(left) != 0 {
		t.Errorf("the failed create left %d entries behind", len(left))
	}

	p, err := s.CreateIn("stardew", "Far", parent)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.root, "stardew", p.ID)
	if err := removeProfileDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{dir, filepath.Join(parent, "stardew-"+p.ID)} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived the rollback: %v", gone, err)
		}
	}
}
