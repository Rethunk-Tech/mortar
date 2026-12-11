package launchsvc

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/datadir/datadirtest"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/launch"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/testenv"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

func runEnv(t *testing.T) (*Service, profile.Profile, string, string) {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("APPDATA", cfg)
	home := t.TempDir()
	datadirtest.Use(t, filepath.Join(home, "data"))
	_, profiles := testenv.Stores(t)
	p := testenv.Profile(t, profiles, "stardew", "A")
	return newTestService(t, home, nil, profiles), p, cfg, home
}

// writeBepInExLog gives the profile at dir a BepInEx folder holding LogOutput.log with body.
func writeBepInExLog(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "BepInEx"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BepInEx", "LogOutput.log"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMissingFileCauseNamesKyuyaPack(t *testing.T) {
	modsDir := filepath.Join(t.TempDir(), "mods")
	path := filepath.Join(modsDir, "nexus-11780-74182", "[FS]Kyuya??s hats Pack", "assets", "hat.png")
	got, ok := missingFileCause([]profile.Mod{{Key: "nexus-11780-74182", Name: "[FS]Kyuya's hats Pack", ID: "smapi:Kyuya.Hats"}}, modsDir,
		[]string{fmt.Sprintf("ContentLoadException: Could not find a part of the path '%s'", path)})
	if !ok {
		t.Fatal("missing-file cause was not classified")
	}
	if got.ModName != "[FS]Kyuya's hats Pack" || got.Reason != "missing-file" ||
		got.Detail != "[FS]Kyuya's hats Pack: a file it needs could not be opened. Reinstall it." {
		t.Fatalf("cause = %#v", got)
	}
}

func writeOwnedLog(t *testing.T, svc *Service, p profile.Profile, cfg, home, extra string) {
	t.Helper()
	modsDir, err := svc.profiles.ModsDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg, "StardewValley", "ErrorLogs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(home, modsDir)
	if err != nil {
		t.Fatal(err)
	}
	body := "SMAPI 4.5.2 with Stardew Valley 1.6.15 build 24356 on Unix\n" +
		"[19:43:46 INFO  SMAPI] Mods go here: ~/" + rel + "\n" + extra
	if err := os.WriteFile(filepath.Join(dir, "SMAPI-latest.txt"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRecordStoresOwnedLogAndBoundsHistory(t *testing.T) {
	svc, p, cfg, home := runEnv(t)
	mods, err := svc.profiles.ModsDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	g := game.Find("stardew")
	writeOwnedLog(t, svc, p, cfg, home, "[19:43:50 ERROR Content Patcher] boom\n"+
		"[19:43:51 WARN  Pet Against Crows] Possible conflicts with this mod detected.\n")
	started := time.Now().Add(-2 * time.Second)
	svc.record(g, p.ID, started, false)
	runs, err := svc.Runs("stardew", p.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %v, %v", runs, err)
	}
	got := runs[0]
	if got.Outcome != launch.OutcomeRan || got.LoaderVersion != "4.5.2" || got.GameVersion != "1.6.15" {
		t.Fatalf("meta = %#v", got)
	}
	if got.Errors != 1 || got.Warnings != 1 || got.Unclassified != 1 || got.DurationMs < 1000 {
		t.Fatalf("counts = %#v", got)
	}
	text, err := svc.RunLog("stardew", p.ID, got.ID)
	if err != nil || !strings.Contains(text, "Content Patcher") || !strings.Contains(text, "Mods go here:") {
		t.Fatalf("log = %q, %v", text, err)
	}
	issues, err := svc.LastRunIssues("stardew", p.ID)
	if err != nil || issues.RunID != got.ID || len(issues.Mods) != 0 {
		t.Fatalf("no installed user mod must map; issues = %#v, %v", issues, err)
	}
	lines, err := svc.RunLines("stardew", p.ID, got.ID)
	if err != nil || len(lines) == 0 {
		t.Fatalf("lines = %v, %v", lines, err)
	}

	other, err := svc.profiles.Create("stardew", "B")
	if err != nil {
		t.Fatal(err)
	}
	if runs, err := svc.Runs("stardew", other.ID); err != nil || len(runs) != 0 {
		t.Fatalf("other profile: %v, %v", runs, err)
	}

	for range maxRuns {
		writeOwnedLog(t, svc, p, cfg, home, "[19:43:50 ERROR Content Patcher] n\n")
		svc.record(g, p.ID, time.Now(), false)
	}
	runs, err = svc.Runs("stardew", p.ID)
	if err != nil || len(runs) != maxRuns {
		t.Fatalf("bounded = %d, %v", len(runs), err)
	}
	dir := runsDir(mods)
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	txt := 0
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".txt") {
			txt++
		}
	}
	if txt != maxRuns {
		t.Fatalf("log files = %d", txt)
	}
}

func TestLastRunSummaryIncludesModSnapshot(t *testing.T) {
	svc, p, cfg, home := runEnv(t)
	writeOwnedLog(t, svc, p, cfg, home, "[19:43:50 ERROR Alpha] old error\n")
	g := game.Find("stardew")
	ref := launch.ModRef{Name: "Alpha", ID: "smapi:me.mod", Key: "old-key", Version: "1.0", SourceVersion: "1.0"}
	svc.record(g, p.ID, time.Now(), false, []launch.ModRef{ref})
	_, summary, err := svc.LastRunSummary("stardew", p.ID)
	if err != nil || len(summary.ModRefs) != 1 || summary.ModRefs[0] != ref {
		t.Fatalf("summary refs = %#v, %v", summary.ModRefs, err)
	}
}

func TestRecordFailedLaunchAndUnownedLogUsesSession(t *testing.T) {
	svc, p, cfg, _ := runEnv(t)
	g := game.Find("stardew")
	dir := filepath.Join(cfg, "StardewValley", "ErrorLogs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SMAPI-latest.txt"), []byte("[19:43:46 INFO  SMAPI] Mods go here: ~/someone-else\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	buf := &launch.Buffer{}
	buf.Add(launch.Entry{Time: "19:43:50", Level: launch.Error, Mod: "Farm", Message: "broke"})
	svc.logs["stardew/"] = session{buf: buf, profile: p.ID}
	svc.noteFailure(g, "Steam would not start")
	svc.record(g, p.ID, time.Now(), true)
	runs, err := svc.Runs("stardew", p.ID)
	if err != nil || len(runs) != 1 || runs[0].Outcome != launch.OutcomeFailed || runs[0].Error != "Steam would not start" {
		t.Fatalf("failed = %#v, %v", runs, err)
	}
	if svc.LaunchFailure("stardew", "") != "Steam would not start" {
		t.Fatal("a waiting caller reads the cause")
	}
	svc.set(Status{Game: "stardew", State: Launching})
	if svc.LaunchFailure("stardew", "") != "" {
		t.Fatal("the next start clears the cause")
	}
	text, err := svc.RunLog("stardew", p.ID, runs[0].ID)
	if err != nil || !strings.Contains(text, "broke") || strings.Contains(text, "someone-else") {
		t.Fatalf("must copy the session, not the other profile's log: %q, %v", text, err)
	}
}

func TestLastRunSummaryNamesWhyAFailedRunWithoutALogNeverStarted(t *testing.T) {
	svc, p, _, _ := runEnv(t)
	g := game.Find("stardew")
	svc.noteFailure(g, "the game did not start in time")
	svc.record(g, p.ID, time.Now(), true)

	_, summary, err := svc.LastRunSummary("stardew", p.ID)

	if err != nil || summary.StartFailure != "the game did not start in time" {
		t.Fatalf("summary = %+v, %v", summary, err)
	}
}

func TestClosedRunWithCrashMarksCrashed(t *testing.T) {
	svc, p, cfg, home := runEnv(t)
	writeOwnedLog(t, svc, p, cfg, home, "[19:43:51 ALERT SMAPI] The game crashed: boom\n")
	g := game.Find("stardew")
	svc.record(g, p.ID, time.Now(), false)
	runs, err := svc.Runs("stardew", p.ID)
	if err != nil || len(runs) != 1 || runs[0].Outcome != launch.OutcomeCrashed {
		t.Fatalf("crashed = %#v, %v", runs, err)
	}
}

func TestSearchRuns(t *testing.T) {
	svc, p, _, _ := runEnv(t)
	mods, err := svc.profiles.ModsDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	dir := runsDir(mods)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	index := runIndex{Runs: []Run{
		{ID: "new", Started: "2026-10-02T12:00:00Z", Outcome: launch.OutcomeFailed},
		{ID: "old", Started: "2026-10-01T12:00:00Z", Outcome: launch.OutcomeRan},
	}}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), mustJSON(t, index), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("nothing\nTarget NEW\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("target old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := svc.SearchRuns("stardew", p.ID, "TARGET")
	if err != nil {
		t.Fatal(err)
	}
	if got.Truncated || len(got.Hits) != 2 || got.Hits[0].RunID != "new" || got.Hits[0].LineNumber != 2 ||
		got.Hits[0].Line != "Target NEW" || got.Hits[0].Seq != 2 || got.Hits[1].RunID != "old" {
		t.Fatalf("search = %#v", got)
	}
	empty, err := svc.SearchRuns("stardew", p.ID, "  ")
	if err != nil || len(empty.Hits) != 0 {
		t.Fatalf("empty search = %#v, %v", empty, err)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRecordKeepsThePresetName(t *testing.T) {
	svc, p, cfg, home := runEnv(t)
	writeOwnedLog(t, svc, p, cfg, home, "")
	svc.mu.Lock()
	svc.logs["stardew/"] = session{profile: p.ID, preset: "Debug"}
	svc.mu.Unlock()
	svc.record(game.Find("stardew"), p.ID, time.Now(), false)
	runs, err := svc.Runs("stardew", p.ID)
	if err != nil || len(runs) != 1 || runs[0].Preset != "Debug" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
}

func TestRecordStoresTheBepInExLogOfTheProfile(t *testing.T) {
	datadirtest.Use(t, filepath.Join(t.TempDir(), "data"))
	_, profiles := testenv.Stores(t)
	p := testenv.Profile(t, profiles, "lethal-company", "A")
	dir, err := profiles.ProfileDir("lethal-company", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(dir, "BepInEx")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const body = "[Info   :   BepInEx] BepInEx 5.4.22 - Lethal Company\n[Error  :   BepInEx] Error loading [Foo]: boom\n" +
		"[Warning:   BepInEx] Something new\n"
	if err := os.WriteFile(filepath.Join(logDir, "LogOutput.log"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, t.TempDir(), nil, profiles)
	svc.record(game.Find("lethal-company"), p.ID, time.Now(), false)
	runs, err := svc.Runs("lethal-company", p.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %v, %v", runs, err)
	}
	if got, err := svc.RunLog("lethal-company", p.ID, runs[0].ID); err != nil || got != body {
		t.Fatalf("stored log = %q, %v", got, err)
	}
	if runs[0].Unclassified != 1 {
		t.Fatalf("unclassified = %d, want 1", runs[0].Unclassified)
	}
}

func TestUnityCrashMarkers(t *testing.T) {
	for text, want := range map[string]bool{
		"Crash!!!\nSymbolInfo:": true, "Fatal error in GC": true, "Exception: x\n  at Foo": false,
	} {
		if unityCrashed(text) != want {
			t.Errorf("unityCrashed(%q) = %v", text, !want)
		}
	}
}

func TestFailureBeforeTheGameStartsIsARunOfItsOwn(t *testing.T) {
	svc, p, cfg, home := runEnv(t)
	writeOwnedLog(t, svc, p, cfg, home, "[19:43:51 ERROR Farm] last run's error\n")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(cfg, "StardewValley", "ErrorLogs", "SMAPI-latest.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	stale := &launch.Buffer{}
	stale.Add(launch.Entry{Level: launch.Info, Mod: "Farm", Message: "last run's console"})
	svc.logs["stardew/"] = session{buf: stale, profile: p.ID, preset: "Old"}
	svc.failBeforeRun(svc.profileSlot(game.Find("stardew"), p.ID), p.ID, usererr.New(usererr.Invalid, "no Proton prefix"))
	if svc.LaunchFailure("stardew", "") != "no Proton prefix" {
		t.Fatal("a caller waiting on the launch must read the cause")
	}
	runs, err := svc.Runs("stardew", p.ID)
	if err != nil || len(runs) != 1 || runs[0].Outcome != launch.OutcomeFailed || runs[0].Error != "no Proton prefix" ||
		runs[0].Preset != "" || runs[0].Errors != 0 || runs[0].GameVersion != "" {
		t.Fatalf("runs = %#v, %v", runs, err)
	}
	text, err := svc.RunLog("stardew", p.ID, runs[0].ID)
	if err != nil || !strings.Contains(text, "no Proton prefix") || strings.Contains(text, "last run's") {
		t.Fatalf("the run's log must be its own: %q, %v", text, err)
	}
}

func TestCauseNamesTheModSMAPILoggedTheErrorFor(t *testing.T) {
	svc, p, _, _ := runEnv(t)
	addSweepMod(t, svc.profiles, p.ID, "Author.FTM", "Farm Type Manager")
	addSweepMod(t, svc.profiles, p.ID, "Author.Maps", "Map Pack")
	crash := "[21:10:02 TRACE Map Pack] Caught an exception while probing, ignored.\n" +
		"[21:10:03 ERROR SMAPI] An error occurred in the base update loop: NullReferenceException\n" +
		"[21:10:03 ERROR Farm Type Manager] This mod failed in the GameLoop.UpdateTicked event. Technical details:\n" +
		"NullReferenceException: Object reference not set to an instance of an object.\n"
	if got := svc.cause("stardew", p.ID, crash); got.ModName != "Farm Type Manager" || got.Reason != "mod-exception" {
		t.Fatalf("exception cause = %#v", got)
	}
	asset := "[21:10:01 ERROR game] Failed loading asset 'Maps/Farm' from the content manager.\n" +
		"[21:10:01 ERROR Map Pack] Could not edit Maps/Farm: the file is missing.\n" + crash
	if got := svc.cause("stardew", p.ID, asset); got.ModName != "Map Pack" || got.Reason != "asset-load" {
		t.Fatalf("asset cause = %#v", got)
	}
}

func TestRunEndNoticeOnlyForACrash(t *testing.T) {
	svc, p, cfg, home := runEnv(t)
	var notices []RunEndNotice
	svc.NotifyRunEnd = func(n RunEndNotice) { notices = append(notices, n) }
	g := game.Find("stardew")
	writeOwnedLog(t, svc, p, cfg, home, "[19:43:50 ERROR Farm] broke\n")
	svc.record(g, p.ID, time.Now(), false)
	svc.logs["stardew/"] = session{profile: p.ID, haveExit: true, exit: launch.Exit{Signal: "SIGTERM", Stopped: true}}
	svc.record(g, p.ID, time.Now(), false)
	if len(notices) != 0 {
		t.Fatalf("errors and a stop are not crashes: %#v", notices)
	}
	svc.logs["stardew/"] = session{profile: p.ID, haveExit: true, exit: launch.Exit{Code: 139, Signal: "SIGSEGV"}}
	svc.record(g, p.ID, time.Now(), false)
	if len(notices) != 1 || notices[0].Title != "Stardew Valley crashed" || !strings.Contains(notices[0].Body, "SIGSEGV") {
		t.Fatalf("a crash the exit status shows must notify: %#v", notices)
	}
}

func TestLastRunIDFollowsTheIndex(t *testing.T) {
	svc, p, _, _ := runEnv(t)
	mods, err := svc.profiles.ModsDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := svc.LastRunID("stardew", p.ID); err != nil || id != "" {
		t.Fatalf("no index = %q, %v", id, err)
	}
	dir := runsDir(mods)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{{"a"}, {"bb", "a"}, {"a"}} {
		index := runIndex{Runs: []Run{}}
		for _, id := range ids {
			index.Runs = append(index.Runs, Run{ID: id})
		}
		if err := os.WriteFile(filepath.Join(dir, "index.json"), mustJSON(t, index), 0o600); err != nil {
			t.Fatal(err)
		}
		if id, err := svc.LastRunID("stardew", p.ID); err != nil || id != ids[0] {
			t.Fatalf("index %v = %q, %v", ids, id, err)
		}
	}
}

// A run of several copies keeps each later copy's log, and leaves out one an earlier run wrote.
func TestCopyLogsReadsEachLaterCopysLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "LogOutput.log")
	started := time.Now().Add(-time.Minute)
	for name, body := range map[string]string{"LogOutput.log.1": "[Error  : Unity Log] client\n", "LogOutput.log.2": "old\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := started.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "LogOutput.log.2"), old, old); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(dir, "copy3", "LogOutput.log")
	if err := os.MkdirAll(filepath.Dir(own), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("own root\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	copyLog := func(n int) string { return filepath.Join(dir, fmt.Sprintf("copy%d", n), "LogOutput.log") }
	got := copyLogs(path, copyLog, true, dir, dir, started, 3)
	if !strings.Contains(got, "Copy 2 (LogOutput.log.1):\n[Error  : Unity Log] client") || strings.Contains(got, "old") {
		t.Fatalf("copy logs = %q", got)
	}
	if !strings.Contains(got, "Copy 3 (LogOutput.log):\nown root") {
		t.Fatalf("copy 3 not read from its own root: %q", got)
	}
}
