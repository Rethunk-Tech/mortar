package profile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/settings"

	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

func addFarmMod(t *testing.T, e env) Profile {
	t.Helper()
	p := mustCreate(t, e, "Farm")
	if _, err := e.AddEntry("stardew", p.ID, "local-a", Source{Kind: KindLocal, Name: "a.zip"}); err != nil {
		t.Fatal(err)
	}
	return p
}

// mustHistory is the profile's non-empty event list.
func (e env) mustHistory(t *testing.T, profileID string) []HistoryEvent {
	t.Helper()
	events, err := e.History("stardew", profileID)
	if err != nil || len(events) == 0 {
		t.Fatalf("history: %v %v", events, err)
	}
	return events
}

// mustSetMeA turns the Me.A mod that addFarmMod adds on or off.
func (e env) mustSetMeA(t *testing.T, profileID string, enabled bool) {
	t.Helper()
	if _, err := e.SetModEnabled("stardew", profileID, "local-a", "smapi:Me.A", enabled); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryRecordsEachOperation(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	e.item(t, "local-a2", map[string]string{"manifest.json": `{"Name":"Me.A","Author":"me","Version":"2.0.0","UniqueID":"Me.A"}`})
	p := addFarmMod(t, e)
	if _, err := e.AddEntry("stardew", p.ID, "local-b", Source{Kind: KindLocal, Name: "b.zip"}); err != nil {
		t.Fatal(err)
	}
	e.mustSetMeA(t, p.ID, false)
	e.mustSetMeA(t, p.ID, true)
	if _, err := e.SetPinned("stardew", p.ID, "local-a", true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.UpdateEntry("stardew", p.ID, "local-a", "local-a2"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemoveEntry("stardew", p.ID, "local-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddEntry("stardew", p.ID, "local-b", Source{Kind: KindLocal, Name: "b.zip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetModsEnabled("stardew", p.ID, []EnableRef{
		{Key: "local-a2", ID: "smapi:Me.A"},
		{Key: "local-b", ID: "smapi:Me.B"},
	}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.recordSnapshot("stardew", p.ID, historyImported, HistoryEvent{Change: ChangeImported}, 2); err != nil {
		t.Fatal(err)
	}
	restoredID, err := e.recordSnapshot("stardew", p.ID, historyRestored, HistoryEvent{Change: ChangeRestored}, 2)
	if err != nil {
		t.Fatal(err)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restoredID != events[0].ID {
		t.Fatalf("recordSnapshot returned %q, newest event %q", restoredID, events[0].ID)
	}
	want := []string{
		historyRestored, historyImported, historyBulk, historyAdded, historyRemoved,
		historyUpdated, historyPinned, historyEnabled, historyDisabled, historyAdded, historyAdded,
	}
	if len(events) < len(want) {
		t.Fatalf("got %d events, want at least %d: %+v", len(events), len(want), kinds(events))
	}
	got := kinds(events)
	for i, k := range want {
		if got[i] != k {
			t.Fatalf("event %d kind = %q, want %q (all %v)", i, got[i], k, got)
		}
	}
}

func kinds(events []HistoryEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Kind
	}
	return out
}

func TestHistoryRevertRestoresEntries(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	afterAdd := e.mustHistory(t, p.ID)
	snap, err := e.Snapshot("stardew", p.ID, afterAdd[0].SnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddEntry("stardew", p.ID, "local-b", Source{Kind: KindLocal, Name: "b.zip"}); err != nil {
		t.Fatal(err)
	}
	reverted, err := e.Revert("stardew", p.ID, afterAdd[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reverted.Entries, snap) {
		t.Fatalf("entries after revert = %+v, want %+v", reverted.Entries, snap)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil || len(events) == 0 || events[0].Kind != historyReverted {
		t.Fatalf("revert event = %+v, %v", events, err)
	}
	if events[0].Change != ChangeReverted || !events[0].Target.Equal(afterAdd[0].At) {
		t.Fatalf("the revert event names the time it went back to: %+v, want %v", events[0], afterAdd[0].At)
	}
}

func TestHistoryRevertCarriesModifiedConfig(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.item(t, "local-a", map[string]string{
		"manifest.json": manifestJSON("Me.A"),
		"config.json":   "shipped",
	})
	p := addFarmMod(t, e)
	afterAdd := e.mustHistory(t, p.ID)
	writeFile(t, e.mods(p.ID), "local-a/config.json", "mine")
	e.mustSetMeA(t, p.ID, false)
	if _, err := e.Revert("stardew", p.ID, afterAdd[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := testfs.Read(t, filepath.Join(e.mods(p.ID), "local-a", "config.json")); got != "mine" {
		t.Fatalf("config after revert = %q, want mine", got)
	}
}

func TestHistoryRevertMissingStoreKeys(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	events := e.mustHistory(t, p.ID)
	if err := e.items.Remove([]store.Ref{{Game: "stardew", Key: "local-a"}}); err != nil {
		t.Fatal(err)
	}
	_, err := e.Revert("stardew", p.ID, events[0].ID)
	missing, ok := errors.AsType[*MissingKeys](err)
	if !ok || len(missing.Keys) == 0 {
		t.Fatalf("Revert = %v, want MissingKeys", err)
	}
	if !strings.Contains(err.Error(), "Me.A") {
		t.Fatalf("Revert error %q, want named mod", err)
	}
}

func TestApplyEntrySnapshotKeepsAnUnplaceableMod(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	dir, err := e.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := e.read("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var unplaced []string
	e.Unplaced = func(name string) { unplaced = append(unplaced, name) }
	// A switched-off folder the store item does not hold.
	want := cloneEntries(cur.Entries)
	want[0].Mods[0].Folder, want[0].Disabled = "gone", []mod.ID{want[0].Mods[0].ID}
	if err := e.applyEntrySnapshot("stardew", &cur, dir, want); err != nil {
		t.Fatal(err)
	}
	if len(cur.Entries) != len(want) || len(unplaced) != 1 {
		t.Fatalf("entries %d, unplaced %v", len(cur.Entries), unplaced)
	}
	if _, err := os.Stat(filepath.Join(dir, "mods", want[0].Key)); err != nil {
		t.Fatalf("the live folder went: %v", err)
	}
}

func TestHistoryBounded(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	// Fill the log to its cap directly: reaching it one profile write at a time costs a full save per event.
	data, err := s.loadHistory("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	seed := HistoryEvent{ID: "seed", SnapshotID: "seed"}
	data.Events = slices.Repeat([]HistoryEvent{seed}, maxHistory)
	if err := writeHistory(data.dir, data, 0); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if _, err := s.update("stardew", p.ID, func(p *Profile, _ string) error {
			p.Entries = []Entry{{Key: "k", Mods: []Component{{ID: "smapi:x", Name: "X", Version: "1", Folder: "."}}}}
			p.Entries[0].Mods[0].Version = "1"
			if i%2 == 0 {
				p.Entries[0].Pinned = true
			} else {
				p.Entries[0].Pinned = false
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := s.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != maxHistory {
		t.Fatalf("len = %d, want %d", len(events), maxHistory)
	}
}

func TestHistoryDeduplicatesSnapshots(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	entries := []Entry{{Key: "k", Mods: []Component{{ID: "smapi:x", Name: "X", Version: "1", Folder: "."}}}}
	for _, version := range []string{"1", "2", "1"} {
		next := cloneEntries(entries)
		next[0].Mods[0].Version = version
		if _, err := s.update("stardew", p.ID, func(p *Profile, _ string) error {
			p.Entries = next
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := s.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := readHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	sidecars, err := os.ReadDir(filepath.Join(dir, snapshotsDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Events) != 3 || len(sidecars) != 2 {
		t.Fatalf("history events=%d snapshots=%d, want 3 and 2", len(data.Events), len(sidecars))
	}
	raw, err := safefs.ReadFile(filepath.Join(dir, historyFile))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"snapshots"`)) {
		t.Fatal("history.json embeds snapshot bodies")
	}
}

func TestCorruptHistoryIsQuarantined(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	dir, err := s.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, historyFile)
	if err := safefs.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	data, err := readHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Events) != 0 || len(data.Snapshots) != 0 {
		t.Fatalf("empty history = %+v", data)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt history still exists: %v", err)
	}
	matches, err := filepath.Glob(path + ".corrupt-*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("quarantined history = %v, %v", matches, err)
	}
}

func TestProfileUpdateKeepsFilesWhenHistoryFails(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := mustCreate(t, e, "Farm")
	dir, err := e.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, historyFile), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := e.AddEntry("stardew", p.ID, "local-a", Source{Kind: KindLocal, Name: "a.zip"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 1 || got.Entries[0].Key != "local-a" {
		t.Fatalf("profile after history failure = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(e.mods(p.ID), "local-a")); err != nil {
		t.Fatalf("installed entry was rolled back: %v", err)
	}
}

// A queue item that names a batch nobody opened (a replaced mod's item mints one, and a batch closed before its
// downloads finish leaves one behind) must not rewrite the newest event: that event belongs to its own change, and
// diffed against nothing it reads as the whole profile changing.
func TestHistoryBatchClosedRecordsNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, key := range []string{"a", "b", "c"} {
		e.item(t, key, map[string]string{"manifest.json": manifestJSON(key)})
	}
	p := mustCreate(t, e, "Farm")
	e.setHistoryQuiet(p.ID, true)
	for _, key := range []string{"a", "b", "c"} {
		if _, err := e.AddEntry("stardew", p.ID, key, Source{}); err != nil {
			t.Fatal(err)
		}
	}
	e.setHistoryQuiet(p.ID, false)
	if _, err := e.recordSnapshot("stardew", p.ID, historyImported, HistoryEvent{Change: ChangeImported}, 3); err != nil {
		t.Fatal(err)
	}
	imported := e.mustHistory(t, p.ID)
	if len(imported) != 1 {
		t.Fatalf("history = %+v, want the one import event", imported)
	}
	id, err := e.RecordHistoryBatch("stardew", p.ID, "never-opened")
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		t.Fatalf("recorded %q for a batch that was never opened", id)
	}
	events := e.mustHistory(t, p.ID)
	if len(events) != 1 || !reflect.DeepEqual(events[0], imported[0]) {
		t.Fatalf("history = %+v, want the import event untouched", events)
	}
}

// A history written by a build that recorded one change twice reads as the one change it was.
func TestHistoryCollapsesOnlyAnExactDuplicateBulkChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.item(t, "local-a", map[string]string{"manifest.json": manifestJSON("Me.A")})
	p := addFarmMod(t, e)
	dir, err := e.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	head := e.mustHistory(t, p.ID)[0]
	at := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	bulk := func(id string, change HistoryChange, count int) HistoryEvent {
		return HistoryEvent{ID: id, Kind: historyBulk, Change: change, Count: count, At: at, SnapshotID: head.SnapshotID}
	}
	data := emptyHistoryAt(dir)
	data.Counted = true
	data.Events = []HistoryEvent{
		head,
		bulk("a", ChangeMods, 2), bulk("b", ChangeMods, 2),
		bulk("c", ChangeMods, 3),
		bulk("d", ChangeEnabled, 2),
		{ID: "e", Kind: "mod", Change: ChangeMods, Count: 2, At: at, SnapshotID: head.SnapshotID},
	}
	if err := writeHistory(dir, data, 0); err != nil {
		t.Fatal(err)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ev := range events {
		if ev.ID == "b" || ev.ID == head.ID {
			continue
		}
		ids = append(ids, ev.ID)
	}
	want := []string{"e", "d", "c", "a"}
	if !slices.Equal(ids, want) {
		t.Fatalf("history = %+v, want %v", ids, want)
	}
}

func TestHistoryReadCollapsesAnEventRecordedTwice(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.item(t, "local-a", map[string]string{"manifest.json": manifestJSON("Me.A")})
	p := addFarmMod(t, e)
	dir, err := e.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	head := e.mustHistory(t, p.ID)[0]
	at := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	doubled := HistoryEvent{Kind: historyBulk, Change: ChangeMods, Count: 2, At: at, SnapshotID: head.SnapshotID}
	first, second := doubled, doubled
	first.ID, second.ID = "one", "two"
	data := emptyHistoryAt(dir)
	data.Counted = true
	data.Events = []HistoryEvent{head, first, second}
	if err := writeHistory(dir, data, 0); err != nil {
		t.Fatal(err)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("history = %+v, want the added event and one of the double", events)
	}
	if events[0].ID != "one" || events[0].Count != 2 {
		t.Fatalf("doubled event = %+v, want the first of the pair once", events[0])
	}
}

func TestHistoryBatchRecordsOneUpdatedSnapshot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, key := range []string{"a", "b", "c"} {
		e.item(t, key, map[string]string{"manifest.json": manifestJSON(key)})
	}
	p := mustCreate(t, e, "Farm")
	if err := e.OpenHistoryBatch("stardew", p.ID, "batch-1"); err != nil {
		t.Fatal(err)
	}
	changes := map[string]bool{}
	for _, key := range []string{"a", "b", "c"} {
		changed, err := e.AddEntry("stardew", p.ID, key, Source{})
		if err != nil {
			t.Fatal(err)
		}
		changes[changed.LastChange] = true
	}
	recorded, err := e.RecordHistoryBatch("stardew", p.ID, "batch-1")
	if err != nil {
		t.Fatal(err)
	}
	// Recording a state the batch already holds leaves history.json alone.
	dir, err := e.ProfileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	file, old := filepath.Join(dir, historyFile), time.Unix(1, 0)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	if id, err := e.RecordHistoryBatch("stardew", p.ID, "batch-1"); err != nil || id != recorded {
		t.Fatalf("record again = %q, %v, want %q", id, err, recorded)
	}
	if info, err := os.Stat(file); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("history.json rewritten: %v", err)
	}
	if err := e.CloseHistoryBatch("stardew", p.ID); err != nil {
		t.Fatal(err)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != historyBulk || events[0].Count != 3 {
		t.Fatalf("batch history = %+v", events)
	}
	if len(changes) != 1 || !changes[events[0].ID] || recorded != events[0].ID {
		t.Fatalf("batched changes returned %v and %q, want only the bulk event %q", changes, recorded, events[0].ID)
	}
	snapshot, err := e.Snapshot("stardew", p.ID, events[0].SnapshotID)
	if err != nil || len(snapshot) != 3 {
		t.Fatalf("batch snapshot = %+v, %v", snapshot, err)
	}
}

func TestHistoryRevertRefusedWhileRunning(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	events := e.mustHistory(t, p.ID)
	e.Running = func(game, id string) bool { return game == "stardew" && id == p.ID }
	_, err := e.Revert("stardew", p.ID, events[0].ID)
	if _, ok := errors.AsType[*RunningError](err); !ok {
		t.Fatalf("Revert = %v, want RunningError", err)
	}
}

func TestModDiffCounts(t *testing.T) {
	t.Parallel()
	a1 := Entry{Key: "a", Mods: []Component{{ID: "smapi:A.Mod", Name: "Alpha", Version: "1.0"}}}
	a2 := Entry{Key: "a2", Mods: []Component{{ID: "smapi:A.Mod", Name: "Alpha", Version: "2.0"}}}
	b := Entry{Key: "b", Mods: []Component{{ID: "smapi:B.Mod", Name: "Beta", Version: "1.0"}}}
	c := Entry{Key: "c", Mods: []Component{{ID: "smapi:C.Mod", Name: "Gamma", Version: "1.0"}}}
	before := []Entry{a1, b}
	after := []Entry{a2, c}
	added, removed, updated := ModDiffCounts(before, after)
	if added != 1 || removed != 1 || updated != 1 {
		t.Fatalf("got +%d −%d ~%d, want +1 −1 ~1", added, removed, updated)
	}
}

func TestHistoryIncludesModDiffCounts(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	if _, err := e.AddEntry("stardew", p.ID, "local-b", Source{Kind: KindLocal, Name: "b.zip"}); err != nil {
		t.Fatal(err)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 2 {
		t.Fatalf("events: %+v", events)
	}
	// Newest first: second add should show +1 with no removes or updates.
	if events[0].Added != 1 || events[0].Removed != 0 || events[0].Updated != 0 {
		t.Fatalf("latest event counts = +%d −%d ~%d, want +1 −0 ~0", events[0].Added, events[0].Removed, events[0].Updated)
	}
}

func TestClassifyHistoryTreatsDisabledAsASet(t *testing.T) {
	t.Parallel()
	base := Entry{Key: "pack", Mods: []Component{
		{ID: "smapi:A.One", Name: "One"},
		{ID: "smapi:B.Two", Name: "Two"},
	}}
	base.Disabled = []mod.ID{"smapi:A.One", "smapi:B.Two"}
	reordered := base
	reordered.Disabled = []mod.ID{"smapi:B.Two", "smapi:A.One"}
	got := classifyHistory([]Entry{base}, []Entry{reordered})
	if got.Kind == historyEnabled || got.Change == ChangeEnabled {
		t.Fatalf("reordered Disabled recorded enable: %+v", got)
	}
	cased := base
	cased.Disabled = []mod.ID{"smapi:a.one", "smapi:B.Two"}
	got = classifyHistory([]Entry{base}, []Entry{cased})
	if got.Kind == historyEnabled || got.Change == ChangeEnabled {
		t.Fatalf("case-only Disabled recorded enable: %+v", got)
	}
	if !rebuildsOnly([]Entry{{
		Key: "k1", Source: Source{Kind: KindLocal, Folder: "/dev/out"},
		Mods:     []Component{{ID: "smapi:A.One", Name: "One", Version: "1", Folder: "."}},
		Disabled: []mod.ID{"smapi:A.One", "smapi:B.Two"},
	}}, []Entry{{
		Key: "k2", Source: Source{Kind: KindLocal, Folder: "/dev/out"},
		Mods:     []Component{{ID: "smapi:A.One", Name: "One", Version: "1", Folder: "."}},
		Disabled: []mod.ID{"smapi:B.Two", "smapi:a.one"},
	}}) {
		t.Fatal("a rebuild that only reordered Disabled was recorded")
	}
}

func TestClassifyHistoryNamesTheEntryThatChanged(t *testing.T) {
	t.Parallel()
	a := Entry{Key: "gmcm", Mods: []Component{{ID: "smapi:spacechase0.GenericModConfigMenu", Name: "Generic Mod Config Menu"}}}
	b := Entry{Key: "npc", Mods: []Component{{ID: "smapi:Bouhm.NPCMapLocations", Name: "NPC Map Locations"}}}
	before := []Entry{a, b}
	after := []Entry{a, b}
	after[0].Disabled = []mod.ID{"smapi:spacechase0.GenericModConfigMenu"}
	got := classifyHistory(before, after)
	if got.Kind != historyDisabled || got.Change != ChangeDisabled || got.Name != "Generic Mod Config Menu" {
		t.Fatalf("got %+v", got)
	}
	got = classifyHistory(after, before)
	if got.Kind != historyEnabled || got.Change != ChangeEnabled || got.Name != "Generic Mod Config Menu" {
		t.Fatalf("re-enable got %+v", got)
	}
}

func TestApplyBundledDoesNotRecordHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.item(t, "smapi-1.0.0", bundle())
	p := mustCreate(t, e, "Farm")
	if err := e.ApplyBundled("stardew", smapiBundle("smapi-1.0.0")); err != nil {
		t.Fatal(err)
	}
	events, err := e.History("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("bundled bookkeeping recorded history: %+v", events)
	}
}

func TestHistoryQuietIsPerProfile(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	a := mustCreate(t, e, "A")
	b := mustCreate(t, e, "B")
	e.setHistoryQuiet(a.ID, true)
	if _, err := e.AddEntry("stardew", a.ID, "local-a", Source{Kind: KindLocal, Name: "a.zip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddEntry("stardew", b.ID, "local-a", Source{Kind: KindLocal, Name: "a.zip"}); err != nil {
		t.Fatal(err)
	}
	ha, err := e.History("stardew", a.ID)
	if err != nil || len(ha) != 0 {
		t.Fatalf("quiet profile history = %+v, %v", ha, err)
	}
	hb, err := e.History("stardew", b.ID)
	if err != nil || len(hb) == 0 {
		t.Fatalf("other profile history = %+v, %v", hb, err)
	}
}

func TestStoreKeysIncludesHistorySnapshots(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	if _, err := e.RemoveEntry("stardew", p.ID, "local-a"); err != nil {
		t.Fatal(err)
	}
	keys, err := e.StoreKeys(true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(keys["stardew"], "local-a") {
		t.Fatalf("history key missing from StoreKeys: %v", keys["stardew"])
	}
	dir, err := e.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, snapshotsDir)); err != nil {
		t.Fatal(err)
	}
	cached, err := e.StoreKeys(true)
	if err != nil || !slices.Contains(cached["stardew"], "local-a") {
		t.Fatalf("cached history keys = %v, %v", cached["stardew"], err)
	}
	live, err := e.StoreKeys(false)
	if err != nil || slices.Contains(live["stardew"], "local-a") {
		t.Fatalf("live keys = %v, %v", live["stardew"], err)
	}
}

func TestApplyEntrySnapshotKeepsModsWhenPlaceFails(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	dir, err := e.profileDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	mods := filepath.Join(dir, "mods", "local-a")
	if _, err := os.Stat(mods); err != nil {
		t.Fatal(err)
	}
	cur, err := e.read("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.applyEntrySnapshot("stardew", &cur, dir, []Entry{{Key: "missing-key", Mods: []Component{{ID: "smapi:x"}}}}); err == nil {
		t.Fatal("expected place to fail")
	}
	if _, err := os.Stat(mods); err != nil {
		t.Fatal("mods/ was wiped after a failed snapshot apply")
	}
}

func TestRevertRestoresLiveModsWhenProfileJSONFails(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	mods, err := e.ModsDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var cfg string
	err = filepath.WalkDir(mods, func(fp string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		if d.Name() == "manifest.json" {
			cfg = filepath.Join(filepath.Dir(fp), "config.json")
			return os.WriteFile(cfg, []byte(`{"keep":true}`), 0o600)
		}
		return nil
	})
	if err != nil || cfg == "" {
		t.Fatalf("seed config.json: %v", err)
	}
	_, err = e.updateLocked("stardew", p.ID, func(p *Profile, dir string) error {
		if err := e.applyEntrySnapshot("stardew", p, dir, nil); err != nil {
			return err
		}
		path := filepath.Join(dir, fileName)
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Mkdir(path, 0o700)
	})
	if err == nil {
		t.Fatal("expected profile.json write to fail")
	}
	if b, readErr := os.ReadFile(filepath.Clean(cfg)); readErr != nil || string(b) != `{"keep":true}` {
		t.Fatalf("live config lost: %q, %v", b, readErr)
	}
}

func seedHistory(t *testing.T, e env, id string, events []HistoryEvent) {
	t.Helper()
	dir, err := e.profileDir("stardew", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeHistory(dir, historyFileData{Events: events, Snapshots: map[string][]Entry{}}, 0); err != nil {
		t.Fatal(err)
	}
}

func TestRecentHistoryOrdersAndSkipsDamaged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alpha := mustCreate(t, e, "Alpha")
	beta := mustCreate(t, e, "Beta")
	badDir := writeDamaged(t, e.root)
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	seedHistory(t, e, alpha.ID, []HistoryEvent{
		{ID: "a-old", At: t1, Kind: historyAdded, Change: ChangeAdded, Name: "old"},
		{ID: "a-new", At: t3, Kind: historyAdded, Change: ChangeAdded, Name: "new"},
	})
	seedHistory(t, e, beta.ID, []HistoryEvent{
		{ID: "b-mid", At: t2, Kind: historyAdded, Change: ChangeAdded, Name: "mid"},
	})
	if err := writeHistory(badDir, historyFileData{
		Events:    []HistoryEvent{{ID: "d-skip", At: t3.Add(2 * time.Hour), Kind: historyAdded, Change: ChangeAdded, Name: "damaged"}},
		Snapshots: map[string][]Entry{},
	}, 0); err != nil {
		t.Fatal(err)
	}

	got, err := e.RecentHistory("stardew")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a-new", "b-mid", "a-old"}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(got), len(want), got)
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("event %d = %q (%s), want %q", i, got[i].ID, got[i].ProfileName, id)
		}
	}
	if got[0].ProfileName != "Alpha" || got[1].ProfileName != "Beta" {
		t.Fatalf("profile names = %q %q", got[0].ProfileName, got[1].ProfileName)
	}

	many := make([]HistoryEvent, recentHistoryCap+1)
	for i := range many {
		many[i] = HistoryEvent{
			ID: fmt.Sprintf("c%02d", i), At: t1.Add(time.Duration(i) * time.Minute),
			Kind: historyAdded, Change: ChangeAdded,
		}
	}
	seedHistory(t, e, alpha.ID, many)
	seedHistory(t, e, beta.ID, nil)
	capped, err := e.RecentHistory("stardew")
	if err != nil {
		t.Fatal(err)
	}
	if len(capped) != recentHistoryCap {
		t.Fatalf("capped = %d, want %d", len(capped), recentHistoryCap)
	}
	if capped[0].ID != fmt.Sprintf("c%02d", recentHistoryCap) {
		t.Fatalf("newest after cap = %q", capped[0].ID)
	}
}

func TestChangesSinceCachedUntilProfileUpdated(t *testing.T) {
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	entry := Entry{Key: "k", Mods: []Component{{ID: "smapi:x", Name: "X", Version: "1", Folder: "."}}}
	if _, err := s.update("stardew", p.ID, func(p *Profile, _ string) error {
		p.Entries = []Entry{entry}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	since := time.Now().UTC().Add(-time.Hour)
	decodes := 0
	onHistoryDecode = func() { decodes++ }
	t.Cleanup(func() { onHistoryDecode = nil })
	if _, err := s.ChangesSince("stardew", p.ID, since); err != nil {
		t.Fatal(err)
	}
	if decodes == 0 {
		t.Fatal("first ChangesSince did not decode history")
	}
	decodes = 0
	if _, err := s.ChangesSince("stardew", p.ID, since); err != nil {
		t.Fatal(err)
	}
	if decodes != 0 {
		t.Fatalf("cached ChangesSince decoded %d times", decodes)
	}
	if _, err := s.update("stardew", p.ID, func(p *Profile, _ string) error {
		p.Entries[0].Mods[0].Version = "2"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	decodes = 0
	if _, err := s.ChangesSince("stardew", p.ID, since); err != nil {
		t.Fatal(err)
	}
	if decodes == 0 {
		t.Fatal("ChangesSince after update used stale cache")
	}
}

func TestAppendedEventsCarryTheirCounts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	one := []Entry{{Key: "a", Mods: []Component{{ID: "smapi:A.Mod", Version: "1.0"}}}}
	two := append(cloneEntries(one), Entry{Key: "b", Mods: []Component{{ID: "smapi:B.Mod", Version: "1.0"}}})
	for _, after := range [][]Entry{one, two} {
		if _, err := appendHistory(dir, HistoryEvent{Kind: historyPinned, Change: ChangePinned}, after, 0); err != nil {
			t.Fatal(err)
		}
	}
	data, err := readHistory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !data.Counted || len(data.Events) != 2 {
		t.Fatalf("counted=%v events=%d", data.Counted, len(data.Events))
	}
	if ev := data.Events[1]; ev.Added != 1 || ev.Removed != 0 || ev.Updated != 0 {
		t.Fatalf("second event counts = %+v", ev)
	}
}

func TestPlainSnapshotIsReadAndGzipped(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, snapshotsDir), 0o700); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, snapshotsDir, "abcd.json")
	if err := os.WriteFile(plain, []byte(`[{"key":"a"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, ok := readSnapshotFile(dir, "abcd")
	if !ok || len(entries) != 1 || entries[0].Key != "a" {
		t.Fatalf("entries = %v, %v", entries, ok)
	}
	if _, err := os.Stat(plain); !os.IsNotExist(err) {
		t.Fatalf("plain snapshot still there: %v", err)
	}
	again, ok := readSnapshotFile(dir, "abcd")
	if !ok || len(again) != 1 || again[0].Key != "a" {
		t.Fatalf("gzipped read = %v, %v", again, ok)
	}
}

func TestBeginUpdateBatchIsTheBaselineWithAFreshBatch(t *testing.T) {
	s := newStore(t)
	p := mustCreate(t, s, "Farm")
	svc := &Service{store: s}
	a, err := svc.BeginUpdateBatch("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.BeginUpdateBatch("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Baseline("stardew", p.ID)
	if err != nil || a.Before != before || b.Before != before || a.Batch == "" || a.Batch == b.Batch {
		t.Fatalf("batches %+v %+v, baseline %q: %v", a, b, before, err)
	}
}

func TestAChangeReturnsTheIDOfItsHistoryEventWithoutWritingIt(t *testing.T) {
	t.Parallel()
	e := envWithAB(t)
	p := addFarmMod(t, e)
	changed, err := e.SetModEnabled("stardew", p.ID, "local-a", "smapi:Me.A", false)
	if err != nil {
		t.Fatal(err)
	}
	events := e.mustHistory(t, p.ID)
	if changed.LastChange == "" || changed.LastChange != events[0].ID {
		t.Fatalf("LastChange %q, newest event %q", changed.LastChange, events[0].ID)
	}
	_, dir, err := e.readDir("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	onDisk, err := readAt(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.LastChange != "" {
		t.Fatal("profile.json holds lastChange")
	}
}

// A mod in development gets a new build, at the same version, every time it's built; that's no change to undo.
func TestHistorySkipsSameVersionFolderRebuilds(t *testing.T) {
	t.Parallel()
	dev := func(key, version string) Entry {
		return Entry{Key: key, Source: Source{Kind: KindLocal, Folder: "/dev/ConfigSync/out"}, Mods: []Component{{ID: "bepinex:cs", Name: "ConfigSync", Version: version, Folder: "."}}}
	}
	if !rebuildsOnly([]Entry{dev("k1", "0.1.0")}, []Entry{dev("k2", "0.1.0")}) {
		t.Fatal("a same-version rebuild was recorded")
	}
	if rebuildsOnly([]Entry{dev("k1", "0.1.0")}, []Entry{dev("k2", "0.2.0")}) {
		t.Fatal("a new version from the folder was skipped")
	}
	off := dev("k2", "0.1.0")
	off.Disabled = []mod.ID{"bepinex:cs"}
	if rebuildsOnly([]Entry{dev("k1", "0.1.0")}, []Entry{off}) {
		t.Fatal("a rebuild that also turned the mod off was skipped")
	}
	store := dev("k2", "0.1.0")
	store.Source = Source{Kind: KindThunderstore}
	if rebuildsOnly([]Entry{{Key: "k1", Source: Source{Kind: KindThunderstore}, Mods: store.Mods}}, []Entry{store}) {
		t.Fatal("a store mod's new key was skipped")
	}
	moved := []Entry{dev("k1", "0.1.0"), {Key: "k3", Mods: []Component{{ID: "bepinex:other", Name: "Other", Version: "1", Folder: "."}}}}
	if rebuildsOnly(moved, []Entry{moved[1], moved[0]}) {
		t.Fatal("a load-order change was skipped")
	}
	if id, err := recordHistory(t.TempDir(), []Entry{dev("k1", "0.1.0")}, []Entry{dev("k2", "0.1.0")}, "", "", HistoryEvent{}, nil, 10); err != nil || id != "" {
		t.Fatalf("a rebuild recorded event %q, %v", id, err)
	}
}

func TestLabelFallsBackForUnnamedMod(t *testing.T) {
	t.Parallel()
	e := Entry{
		Key:  "store-key",
		Mods: []Component{{ID: mod.SMAPI("Pathoschild.ContentPatcher")}},
	}
	if got := e.Label(); got != "Pathoschild.ContentPatcher" {
		t.Fatalf("Label() = %q, want the local id", got)
	}
	got := namesForStoreKeys([]Entry{e}, []string{"store-key"})
	if !reflect.DeepEqual(got, []string{"Pathoschild.ContentPatcher"}) {
		t.Fatalf("namesForStoreKeys = %v, want the local id", got)
	}
}

func TestNamesForStoreKeysUsesItemAndReplaced(t *testing.T) {
	t.Parallel()
	e := Entry{
		Key:      "current#file",
		Item:     "current-item",
		Mods:     []Component{{Name: "Current Mod"}},
		Replaced: `[{"key":"old-item","mods":[{"name":"Replaced Mod"}]}]`,
	}
	if !entryUsesKey(e, map[string]struct{}{"current-item": {}}) {
		t.Fatal("entryUsesKey missed the item store key")
	}
	if !entryUsesKey(e, map[string]struct{}{"old-item": {}}) {
		t.Fatal("entryUsesKey missed the replaced store key")
	}
	if got := namesForStoreKeys([]Entry{e}, []string{"current-item"}); !reflect.DeepEqual(got, []string{"Current Mod"}) {
		t.Fatalf("item names = %v, want [Current Mod]", got)
	}
	if got := namesForStoreKeys([]Entry{e}, []string{"old-item"}); !reflect.DeepEqual(got, []string{"Current Mod"}) {
		t.Fatalf("replaced names = %v, want [Current Mod]", got)
	}
}

// A batched change keeps as many events as the player asked for, not the default cap.
func TestHistoryBatchHonoursKeptEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	set, err := settings.OpenIn(e.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.Update(func(s *settings.Settings) { s.HistoryEventsKept = 500 }); err != nil {
		t.Fatal(err)
	}
	e.settings = set
	e.item(t, "a", map[string]string{"manifest.json": manifestJSON("a")})
	p := mustCreate(t, e, "Farm")
	data, err := e.loadHistory("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	data.Events = slices.Repeat([]HistoryEvent{{ID: "seed", SnapshotID: "seed"}}, 300)
	if err := writeHistory(data.dir, data, 500); err != nil {
		t.Fatal(err)
	}
	if err := e.OpenHistoryBatch("stardew", p.ID, "batch-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddEntry("stardew", p.ID, "a", Source{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RecordHistoryBatch("stardew", p.ID, "batch-1"); err != nil {
		t.Fatal(err)
	}
	data, err = e.loadHistory("stardew", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Events) <= 300 {
		t.Fatalf("kept %d events, want the 300 seeded plus the batch", len(data.Events))
	}
}
