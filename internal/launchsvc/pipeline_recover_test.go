//go:build !windows

package launchsvc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/deploy"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/launchplan"
	"github.com/Rethunk-Tech/mortar/internal/savesiso"
)

// crashedLaunch leaves what a launch that died mid-game leaves: a deploy journal over a displaced player's file, and
// a save swap, both under the journals of the slot's install.
type crashedLaunch struct {
	install, dll, saves, prof, deployDir, savesDir string
	placed                                         deploy.Manifest
	swapped                                        savesiso.Manifest
}

func leaveCrashedLaunch(t *testing.T, svc *Service) crashedLaunch {
	t.Helper()
	sl := svc.selectedSlot(game.Find("stardew"))
	root := t.TempDir()
	c := crashedLaunch{install: filepath.Join(root, "game"), saves: filepath.Join(root, "Saves"), prof: filepath.Join(root, "prof")}
	c.dll = filepath.Join(c.install, "winhttp.dll")
	src := filepath.Join(root, "store", "winhttp.dll")
	for path, body := range map[string]string{c.dll: "the player's own", src: "proxy", filepath.Join(c.saves, "shared.sav"): "shared"} {
		testfs.WriteAt(t, path, []byte(body))
	}
	var err error
	if c.deployDir, err = journalDir(sl.inst); err != nil {
		t.Fatal(err)
	}
	if c.savesDir, err = savesJournal(sl.inst); err != nil {
		t.Fatal(err)
	}
	d := &deploy.Place{}
	plan, err := d.Plan(deploy.View{JournalDir: c.deployDir}, c.install, []launchplan.PlanFile{{Src: src, Dst: "winhttp.dll"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.placed, err = d.Apply(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	if c.swapped, err = savesiso.Apply(c.savesDir, c.saves, c.prof, true); err != nil {
		t.Fatal(err)
	}
	return c
}

func keepPlacedLaunch(t *testing.T, svc *Service) (install, dll, journal string) {
	t.Helper()
	sl := svc.selectedSlot(game.Find("stardew"))
	root := t.TempDir()
	install = filepath.Join(root, "game")
	dll = filepath.Join(install, "winhttp.dll")
	src := filepath.Join(root, "store", "winhttp.dll")
	testfs.WriteAt(t, dll, []byte("the player's own"))
	testfs.WriteAt(t, src, []byte("proxy"))
	var err error
	if journal, err = journalDir(sl.inst); err != nil {
		t.Fatal(err)
	}
	d := deploy.Place{Mode: deploy.Mode{Reuse: deploy.ReuseStat}}
	plan, err := d.Plan(deploy.View{JournalDir: journal}, install, []launchplan.PlanFile{{Src: src, Dst: "winhttp.dll"}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := d.Apply(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Purge(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	return install, dll, journal
}

func TestRecoverGameDeploysLeavesAKeptJournal(t *testing.T) {
	svc, _ := envStartEnv(t)
	_, dll, journal := keepPlacedLaunch(t, svc)
	found, err := svc.RecoverGameDeploys(t.Context(), "stardew")
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("startup recovery treated a kept journal as leftover")
	}
	if !deploy.HasJournal(journal) {
		t.Fatal("startup recovery purged a kept journal")
	}
	if left := svc.LeftoverJournals("stardew"); len(left) != 0 {
		t.Fatalf("a kept journal is listed as leftover: %v", left)
	}
	if b, _ := safefs.ReadFile(dll); string(b) != "proxy" {
		t.Fatalf("the placed file = %q, want it still there", b)
	}
}

func TestStartDeployVanillaTakesBackKeptFiles(t *testing.T) {
	svc, _ := envStartEnv(t)
	install, dll, journal := keepPlacedLaunch(t, svc)
	plan := launchplan.New(launchplan.ModeVanilla)
	plan.AddFile(launchplan.PlanFile{Src: dll, Dst: "winhttp.dll"})
	inst := game.Install{ID: svc.selectedSlot(game.Find("stardew")).inst, Dir: install}
	dep, err := startDeploy(t.Context(), inst, plan, nil, deploy.Mode{}, nil)
	if err != nil || dep.d != nil {
		t.Fatalf("vanilla: %v %v", dep, err)
	}
	if deploy.HasJournal(journal) {
		t.Fatal("a vanilla Play left the kept journal")
	}
	if b, _ := safefs.ReadFile(dll); string(b) != "the player's own" {
		t.Fatalf("winhttp.dll = %q, want the player's own file back", b)
	}
}

func TestRecoverGameDeploysPutsBackWhatACrashedLaunchChanged(t *testing.T) {
	svc, _ := envStartEnv(t)
	svc.procDir = t.TempDir()
	c := leaveCrashedLaunch(t, svc)
	found, err := svc.RecoverGameDeploys(t.Context(), "stardew")
	if err != nil || !found {
		t.Fatalf("found %v, err %v", found, err)
	}
	if b, _ := safefs.ReadFile(c.dll); string(b) != "the player's own" {
		t.Fatalf("the player's file = %q", b)
	}
	if b, _ := safefs.ReadFile(filepath.Join(c.saves, "shared.sav")); string(b) != "shared" {
		t.Fatalf("the shared saves = %q", b)
	}
	if deploy.HasJournal(c.deployDir) || savesiso.HasJournal(c.savesDir) {
		t.Fatal("a journal is left after recovery")
	}
	if found, _ := svc.RecoverGameDeploys(t.Context(), "stardew"); found {
		t.Fatal("recovery found a journal that was already finished")
	}
}

func TestRecoverGameDeploysLeavesAnActiveLaunchAlone(t *testing.T) {
	svc, p := envStartEnv(t)
	svc.procDir = t.TempDir()
	c := leaveCrashedLaunch(t, svc)
	svc.set(Status{Game: "stardew", Install: svc.selectedSlot(game.Find("stardew")).inst, State: Launching, Profile: p.ID})
	if _, err := svc.RecoverGameDeploys(t.Context(), "stardew"); err != nil {
		t.Fatal(err)
	}
	if !deploy.HasJournal(c.deployDir) || !savesiso.HasJournal(c.savesDir) {
		t.Fatal("the journals of a running launch were recovered")
	}
	if left := svc.LeftoverJournals("stardew"); len(left) != 0 {
		t.Fatalf("a running launch's journals are leftovers: %v", left)
	}
}

func TestLeftoverJournalsNamesBothJournalsOfAnIdleInstall(t *testing.T) {
	svc, _ := envStartEnv(t)
	svc.procDir = t.TempDir()
	if left := svc.LeftoverJournals("stardew"); len(left) != 0 {
		t.Fatalf("leftovers with nothing crashed: %v", left)
	}
	if left := svc.LeftoverJournals("nosuchgame"); left != nil {
		t.Fatalf("leftovers of an unknown game: %v", left)
	}
	c := leaveCrashedLaunch(t, svc)
	left := svc.LeftoverJournals("stardew")
	if len(left) != 2 || left[0] != c.deployDir || left[1] != c.savesDir {
		t.Fatalf("leftovers = %v, want the deploy and saves journals", left)
	}
}

func TestUnwindTakesBackTheDeployAndTheSaveSwap(t *testing.T) {
	svc, _ := envStartEnv(t)
	c := leaveCrashedLaunch(t, svc)
	d := &deploy.Place{}
	dep := &deployment{d: d, m: c.placed, saves: &c.swapped}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	dep.unwind(cancelled)
	dep.unwind(t.Context())
	var nilDep *deployment
	nilDep.unwind(t.Context())
	if b, _ := safefs.ReadFile(c.dll); string(b) != "the player's own" {
		t.Fatalf("the player's file = %q", b)
	}
	if b, _ := safefs.ReadFile(filepath.Join(c.saves, "shared.sav")); string(b) != "shared" {
		t.Fatalf("the shared saves = %q", b)
	}
	if deploy.HasJournal(c.deployDir) || savesiso.HasJournal(c.savesDir) {
		t.Fatal("a journal is left after unwind")
	}
}

func TestRecoverGameDeploysFindsEitherJournal(t *testing.T) {
	if found, err := mustService(t).RecoverGameDeploys(t.Context(), "nosuchgame"); found || err != nil {
		t.Fatalf("an unknown game: found %v, err %v", found, err)
	}
	for _, only := range []string{"deploy", "saves"} {
		svc := mustService(t)
		c := leaveCrashedLaunch(t, svc)
		if only == "deploy" {
			if err := savesiso.Purge(c.swapped); err != nil {
				t.Fatal(err)
			}
		} else {
			d := &deploy.Place{}
			if err := d.Purge(t.Context(), c.placed); err != nil {
				t.Fatal(err)
			}
		}
		found, err := svc.RecoverGameDeploys(t.Context(), "stardew")
		if err != nil || !found {
			t.Fatalf("only the %s journal: found %v, err %v", only, found, err)
		}
		if deploy.HasJournal(c.deployDir) || savesiso.HasJournal(c.savesDir) {
			t.Fatalf("only the %s journal: one is left", only)
		}
	}
}

func mustService(t *testing.T) *Service {
	t.Helper()
	svc, _ := envStartEnv(t)
	svc.procDir = t.TempDir()
	return svc
}

func TestAnUnreadableProcessListCountsAsInUse(t *testing.T) {
	svc := mustService(t)
	c := leaveCrashedLaunch(t, svc)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc.procDir = blocker
	if _, err := svc.RecoverGameDeploys(t.Context(), "stardew"); err != nil {
		t.Fatal(err)
	}
	if !deploy.HasJournal(c.deployDir) || !savesiso.HasJournal(c.savesDir) {
		t.Fatal("journals were recovered while the game's processes could not be read")
	}
}

func TestAFailedDeployTakesBackWhatItPlaced(t *testing.T) {
	_ = mustService(t)
	root := t.TempDir()
	inst := game.Install{ID: "install-a", Dir: filepath.Join(root, "game")}
	good, missing := filepath.Join(root, "good.dll"), filepath.Join(root, "missing.dll")
	for path, body := range map[string]string{good: "proxy", filepath.Join(inst.Dir, "a.dll"): "the player's own"} {
		testfs.WriteAt(t, path, []byte(body))
	}
	plan := &launchplan.Plan{Files: []launchplan.PlanFile{{Src: good, Dst: "a.dll"}}}
	// Canceled once the journal is written: the deploy fails with its record on disk and nothing placed yet.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := startDeploy(ctx, inst, plan, nil, deploy.Mode{}, nil); err == nil {
		t.Fatal("a canceled deploy succeeded")
	}
	if dir, _ := journalDir(inst.ID); deploy.HasJournal(dir) {
		t.Fatal("the canceled deploy left its journal")
	}
	missingPlan := &launchplan.Plan{Files: []launchplan.PlanFile{{Src: missing, Dst: "b.dll"}}}
	if _, err := startDeploy(t.Context(), inst, missingPlan, nil, deploy.Mode{}, nil); err == nil {
		t.Fatal("a deploy with a missing source succeeded")
	}
	if b, _ := safefs.ReadFile(filepath.Join(inst.Dir, "a.dll")); string(b) != "the player's own" {
		t.Fatalf("the player's file after a failed deploy = %q", b)
	}
	if dir, _ := journalDir(inst.ID); deploy.HasJournal(dir) {
		t.Fatal("the failed deploy left its journal")
	}
}

func TestSwapSavesGivesTheProfileItsOwnAndUndoesIt(t *testing.T) {
	svc, p := envStartEnv(t)
	svc.procDir = t.TempDir()
	g := game.Find("stardew")
	if _, err := svc.profiles.SetSeparateSaves("stardew", p.ID, true, false); err != nil {
		t.Fatal(err)
	}
	shared, err := game.SavesDir(svc.home, svc.settings.Get(), "stardew", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(shared, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := safefs.WriteFile(filepath.Join(shared, "shared.sav"), []byte("shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, selected := svc.installs(g)
	dep := &deployment{}
	if err := svc.swapSaves(t.Context(), "stardew", selected, p.ID, "", dep); err != nil {
		t.Fatal(err)
	}
	if dep.saves == nil || dep.finish == nil {
		t.Fatalf("the swap is not tracked for undoing: %+v", dep)
	}
	if _, err := os.Stat(filepath.Join(shared, "shared.sav")); err == nil {
		t.Fatal("the game still sees the shared saves")
	}
	// A crash leaves the swap; the next launch finishes it before making its own.
	again := &deployment{}
	if err := svc.swapSaves(t.Context(), "stardew", selected, p.ID, "", again); err != nil {
		t.Fatalf("a launch after a crashed one: %v", err)
	}
	again.unwind(t.Context())
	if b, _ := safefs.ReadFile(filepath.Join(shared, "shared.sav")); string(b) != "shared" {
		t.Fatalf("the shared saves after the undo = %q", b)
	}
	// A profile that keeps no saves of its own is not swapped.
	if _, err := svc.profiles.SetSeparateSaves("stardew", p.ID, false, false); err != nil {
		t.Fatal(err)
	}
	none := &deployment{}
	if err := svc.swapSaves(t.Context(), "stardew", selected, p.ID, "", none); err != nil || none.saves != nil {
		t.Fatalf("a shared-saves profile was swapped: %v %+v", err, none)
	}
}

func TestLeftoverJournalsNamesTheModConfigSwap(t *testing.T) {
	svc, _ := envStartEnv(t)
	svc.procDir = t.TempDir()
	root := t.TempDir()
	mj, err := modConfigJournal(svc.selectedSlot(game.Find("stardew")).inst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := savesiso.Apply(mj, filepath.Join(root, "config"), filepath.Join(root, "prof"), true); err != nil {
		t.Fatal(err)
	}
	if left := svc.LeftoverJournals("stardew"); len(left) != 1 || left[0] != mj {
		t.Fatalf("leftovers = %v, want the mod config journal", left)
	}
}
