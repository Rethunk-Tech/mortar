package syncsvc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/share"
)

// machine is one machine's profiles: id to content.
type machine struct {
	profiles map[string]string
	updated  map[string]time.Time
	names    map[string]string
	clock    *time.Time
	applyErr error
	// during runs inside Apply.
	during func(id string)
}

func (m *machine) set(id, content string) {
	*m.clock = m.clock.Add(time.Minute)
	m.profiles[id], m.updated[id], m.names[id] = content, *m.clock, "Main"
}

func (m *machine) Games() []string { return []string{"stardew"} }
func (m *machine) Profiles(string) ([]Ref, error) {
	var out []Ref
	for id := range m.profiles {
		out = append(out, Ref{Game: "stardew", ID: id, Name: m.names[id], Updated: m.updated[id]})
	}
	return out, nil
}
func (m *machine) Export(_, id string) ([]byte, error) { return []byte(m.profiles[id]), nil }
func (m *machine) Create(_, name string) (string, error) {
	id := "local-" + name
	m.set(id, "")
	return id, nil
}

func (m *machine) Preview(_ context.Context, _, id string, payload []byte) (Diff, error) {
	return Diff{Add: []string{string(payload)}, Remove: []string{m.profiles[id]}}, nil
}

func (m *machine) Delete(_, id string) error {
	delete(m.profiles, id)
	delete(m.updated, id)
	delete(m.names, id)
	return nil
}

func (m *machine) Apply(_ context.Context, _, id string, payload []byte) error {
	if m.applyErr != nil {
		return m.applyErr
	}
	if m.during != nil {
		m.during(id)
	}
	m.set(id, string(payload))
	return nil
}

func TestAScanDuringAnApplyNeitherBlocksNorExportsTheHalfAppliedProfile(t *testing.T) {
	t.Parallel()
	folder, a, ma, b, mb := twoMachines(t)
	ma.set("p1", "one")
	scan(t, a)
	o := scan(t, b)[0]
	before := read(t, b.sharedPath(folder, o.Game, o.Remote))
	mb.during = func(id string) {
		mb.set(id, "half")
		done := make(chan []Offer)
		go func() {
			offers, err := b.Scan(t.Context())
			if err != nil {
				t.Error(err)
			}
			done <- offers
		}()
		select {
		case offers := <-done:
			if len(offers) != 1 {
				t.Errorf("offers during the apply = %v, want the one being applied", offers)
			}
		case <-time.After(5 * time.Second):
			t.Error("a scan waited for the apply")
		}
		if got := read(t, b.sharedPath(folder, o.Game, o.Remote)); got != before {
			t.Errorf("the half-applied profile was written out: %s", got)
		}
	}
	if err := b.Resolve(t.Context(), o.Game, o.Remote, o.Revision, Theirs); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
	}
	return string(b)
}

func newMachine(t *testing.T, folder, name string, clock *time.Time) (*Service, *machine) {
	t.Helper()
	m := &machine{profiles: map[string]string{}, updated: map[string]time.Time{}, names: map[string]string{}, clock: clock}
	s, err := New(Deps{Source: m, Folder: func(string) string { return folder }, Dir: t.TempDir(), Machine: name})
	if err != nil {
		t.Fatal(err)
	}
	return s, m
}

// twoMachines is a Desktop and a Laptop sharing one sync folder and a fixed clock, with each one's profile source.
func twoMachines(t *testing.T) (folder string, a *Service, ma *machine, b *Service, mb *machine) {
	t.Helper()
	folder = t.TempDir()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a, ma = newMachine(t, folder, "Desktop", &clock)
	b, mb = newMachine(t, folder, "Laptop", &clock)
	return folder, a, ma, b, mb
}

func scan(t *testing.T, s *Service) []Offer {
	t.Helper()
	offers, err := s.Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return offers
}

func shared1(t *testing.T, folder string) string {
	t.Helper()
	b, err := safefs.ReadFile(filepath.Join(folder, "stardew", "main.mortar"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTwoMachinesOfferApplyAndConflict(t *testing.T) {
	ctx := t.Context()
	folder, a, ma, b, mb := twoMachines(t)

	ma.set("main", "v1")
	if offers := scan(t, a); len(offers) != 0 || shared1(t, folder) != "v1" {
		t.Fatalf("first write: offers %v, payload %q", offers, shared1(t, folder))
	}
	offers := scan(t, b)
	if len(offers) != 1 || !offers[0].New || offers[0].Machine != "Desktop" {
		t.Fatalf("new profile offer = %+v", offers)
	}
	if err := b.Resolve(ctx, "stardew", "main", offers[0].Revision, Theirs); err != nil {
		t.Fatal(err)
	}
	if mb.profiles["local-Main"] != "v1" || len(scan(t, b)) != 0 {
		t.Fatalf("after apply: %v", mb.profiles)
	}

	ma.set("main", "v2")
	scan(t, a)
	offers = scan(t, b)
	if len(offers) != 1 || offers[0].Conflict || offers[0].Profile != "local-Main" {
		t.Fatalf("newer revision offer = %+v", offers)
	}
	if d, err := b.Diff(ctx, "stardew", "main"); err != nil || d.Add[0] != "v2" || d.Remove[0] != "v1" {
		t.Fatalf("diff = %+v, %v", d, err)
	}
	if err := b.Resolve(ctx, "stardew", "main", offers[0].Revision, Theirs); err != nil || mb.profiles["local-Main"] != "v2" {
		t.Fatalf("apply v2: %v %v", mb.profiles, err)
	}

	ma.set("main", "v3")
	mb.set("local-Main", "v3b")
	scan(t, a)
	offers = scan(t, b)
	if len(offers) != 1 || !offers[0].Conflict {
		t.Fatalf("both changed must conflict: %+v", offers)
	}
	if mb.profiles["local-Main"] != "v3b" || shared1(t, folder) != "v3" {
		t.Fatal("a conflict must not merge or overwrite")
	}
	if err := b.Resolve(ctx, "stardew", "main", offers[0].Revision, Mine); err != nil {
		t.Fatal(err)
	}
	if shared1(t, folder) != "v3b" {
		t.Fatalf("keep mine must write it out, got %q", shared1(t, folder))
	}
	offers = scan(t, a)
	if len(offers) != 1 || offers[0].Conflict || !strings.Contains(offers[0].Machine, "Laptop") {
		t.Fatalf("the other side now sees a plain offer: %+v", offers)
	}
}

func TestSyncIsOffWithoutAFolder(t *testing.T) {
	clock := time.Now()
	s, m := newMachine(t, "", "Desktop", &clock)
	m.set("main", "v1")
	if offers := scan(t, s); len(offers) != 0 {
		t.Fatalf("offers = %v", offers)
	}
}

func TestResolveRefusesARevisionOtherThanTheOneShown(t *testing.T) {
	ctx := t.Context()
	_, a, ma, b, mb := twoMachines(t)
	ma.set("main", "v1")
	scan(t, a)
	shown := scan(t, b)[0].Revision
	ma.set("main", "v2")
	scan(t, a)
	if err := b.Resolve(ctx, "stardew", "main", shown, Theirs); err == nil {
		t.Fatal("a stale revision must not apply")
	}
	if len(mb.profiles) != 0 {
		t.Fatalf("nothing may be applied: %v", mb.profiles)
	}
	if err := b.Resolve(ctx, "stardew", "main", scan(t, b)[0].Revision, Theirs); err != nil {
		t.Fatal(err)
	}
}

// A sync tool may deliver the version file before the payload: nothing is offered or applied until they match.
func TestVersionFileAheadOfPayloadIsNotOfferedUntilItArrives(t *testing.T) {
	folder, a, ma, b, mb := twoMachines(t)
	ma.set("main", "v1")
	scan(t, a)
	scan(t, b)
	offers0 := scan(t, b)
	_ = b.Resolve(t.Context(), "stardew", "main", offers0[0].Revision, Theirs)
	// A writes v2; the sync tool delivers the version file to B before the payload.
	old, _ := safefs.ReadFile(filepath.Join(folder, "stardew", "main.mortar"))
	ma.set("main", "v2")
	scan(t, a)
	_ = safefs.WriteFile(filepath.Join(folder, "stardew", "main.mortar"), old, 0o600)
	if offers := scan(t, b); len(offers) != 0 {
		t.Fatalf("offered before the payload arrived: %+v", offers)
	}
	if err := b.Resolve(t.Context(), "stardew", "main", "", Theirs); err == nil {
		t.Fatal("Resolve must wait for the payload")
	}
	// Payload v2 now arrives.
	_ = safefs.WriteFile(filepath.Join(folder, "stardew", "main.mortar"), []byte("v2"), 0o600)
	offers := scan(t, b)
	if len(offers) != 1 {
		t.Fatalf("want the real v2 offered, got %d", len(offers))
	}
	if err := b.Resolve(t.Context(), "stardew", "main", offers[0].Revision, Theirs); err != nil || mb.profiles["local-Main"] != "v2" {
		t.Fatalf("B has %q, err %v", mb.profiles["local-Main"], err)
	}
}

// A new profile whose apply fails is taken away again, so the next scan does not write it out to every machine.
func TestFailedApplyOfANewProfileLeavesNothingBehind(t *testing.T) {
	folder, a, ma, b, mb := twoMachines(t)
	ma.set("main", "v1")
	scan(t, a)
	offers := scan(t, b)
	mb.applyErr = errors.New("offline")
	if err := b.Resolve(t.Context(), "stardew", "main", offers[0].Revision, Theirs); err == nil {
		t.Fatal("want the apply error")
	}
	if len(mb.profiles) != 0 {
		t.Fatalf("profiles left behind: %v", mb.profiles)
	}
	if offers := scan(t, b); len(offers) != 1 || !offers[0].New {
		t.Fatalf("the offer must still wait: %+v", offers)
	}
	if entries, _ := os.ReadDir(filepath.Join(folder, "stardew")); len(entries) != 2 {
		t.Fatalf("sync folder holds %d files, want only main's two", len(entries))
	}
}

// Both machines wrote at once and the sync tool kept the desktop's version file with the laptop's payload: the
// laptop waits, and says what for, instead of going quiet.
func TestAVersionFileAheadOfItsPayloadShowsAsStalled(t *testing.T) {
	fa, fb := t.TempDir(), t.TempDir()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a, ma := newMachine(t, fa, "Desktop", &clock)
	b, mb := newMachine(t, fb, "Laptop", &clock)
	copyFile := func(from, to, name string) {
		t.Helper()
		raw, err := safefs.ReadFile(filepath.Join(from, "stardew", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(to, "stardew"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := safefs.WriteFile(filepath.Join(to, "stardew", name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ma.set("main", "v1")
	scan(t, a)
	copyFile(fa, fb, "main.mortar")
	copyFile(fa, fb, "main.sync.json")
	offers := scan(t, b)
	if err := b.Resolve(t.Context(), "stardew", "main", offers[0].Revision, Theirs); err != nil {
		t.Fatal(err)
	}
	ma.set("main", "a2")
	mb.set("local-Main", "b2")
	scan(t, a)
	scan(t, b)
	copyFile(fa, fb, "main.sync.json")
	mb.set("local-Main", "b-later")
	if offers := scan(t, b); len(offers) != 0 {
		t.Fatalf("offered a revision whose payload has not arrived: %+v", offers)
	}
	if got := shared1(t, fb); got != "b2" {
		t.Fatalf("the laptop wrote over a revision it has not seen: %q", got)
	}
	if st := b.Stalled(); len(st) != 1 || st[0].Machine != "Desktop" || st[0].Profile != "local-Main" {
		t.Fatalf("stalled = %+v, want the profile waiting on the desktop", st)
	}
	copyFile(fa, fb, "main.mortar")
	if offers := scan(t, b); len(offers) != 1 || len(b.Stalled()) != 0 {
		t.Fatalf("once the payload arrives: offers %+v, stalled %+v", offers, b.Stalled())
	}
}

func TestGameWithoutFolderIsNotSynced(t *testing.T) {
	folder := t.TempDir()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := &machine{profiles: map[string]string{}, updated: map[string]time.Time{}, names: map[string]string{}, clock: &clock}
	s, err := New(Deps{Source: m, Folder: func(string) string { return "" }, Dir: t.TempDir(), Machine: "Desktop"})
	if err != nil {
		t.Fatal(err)
	}
	m.set("main", "v1")
	scan(t, s)
	if _, err := os.Stat(filepath.Join(folder, "stardew")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat = %v", err)
	}
}

func TestADeletedSyncedProfileIsNotOfferedBack(t *testing.T) {
	folder := t.TempDir()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a, ma := newMachine(t, folder, "Desktop", &clock)
	ma.set("main", "v1")
	scan(t, a)
	if err := ma.Delete("stardew", "main"); err != nil {
		t.Fatal(err)
	}
	if offers := scan(t, a); len(offers) != 0 {
		t.Fatalf("offers after deleting here: %+v", offers)
	}
}

func TestAnOversizedPayloadInTheSyncFolderIsNeverRead(t *testing.T) {
	folder := t.TempDir()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a, _ := newMachine(t, folder, "Desktop", &clock)
	dir := filepath.Join(folder, "stardew")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Create("huge.mortar")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(share.MaxFileBytes + 1); err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	meta := shared{Name: "Huge", Machine: "m", MachineName: "Other", Vector: Vector{"m": 1}, Payload: hex.EncodeToString(h.Sum(nil))}
	if err := datadir.WriteJSONCompact(filepath.Join(dir, "huge.sync.json"), meta); err != nil {
		t.Fatal(err)
	}
	if offers := scan(t, a); len(offers) != 0 {
		t.Fatalf("an oversized payload was offered: %+v", offers)
	}
}

type unlistable struct{ *machine }

func (unlistable) Profiles(string) ([]Ref, error) { return nil, errors.New("disk unplugged") }

func TestRunLogsAFailedScan(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	s, m := newMachine(t, t.TempDir(), "Desktop", new(time.Time))
	s.d.Source = unlistable{m}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.Run(ctx, time.Hour)
	if !strings.Contains(log.String(), "disk unplugged") {
		t.Fatalf("log %q", log.String())
	}
}

func TestAnUnreadableVersionFileIsNotOverwritten(t *testing.T) {
	folder, a, ma, b, mb := twoMachines(t)
	ma.set("main", "v1")
	scan(t, a)
	offers := scan(t, b)
	if err := b.Resolve(t.Context(), "stardew", "main", offers[0].Revision, Theirs); err != nil {
		t.Fatal(err)
	}
	ma.set("main", "v2")
	scan(t, a)
	if err := os.Truncate(filepath.Join(folder, "stardew", "main.sync.json"), 20); err != nil {
		t.Fatal(err)
	}
	mb.set("local-Main", "laptop-change")
	if _, err := b.Scan(t.Context()); err == nil || shared1(t, folder) != "v2" {
		t.Fatalf("err %v, payload %q", err, shared1(t, folder))
	}
}

func TestAChangeMadeWhileTheFolderIsMissingIsSentWhenItReturns(t *testing.T) {
	folder, a, ma, _, _ := twoMachines(t)
	ma.set("main", "v1")
	scan(t, a)
	away := folder + "-unmounted"
	if err := os.Rename(folder, away); err != nil {
		t.Fatal(err)
	}
	ma.set("main", "v2")
	if _, err := a.Scan(t.Context()); err == nil {
		t.Fatal("scan of a missing folder succeeded")
	}
	if err := os.Rename(away, folder); err != nil {
		t.Fatal(err)
	}
	scan(t, a)
	if got := shared1(t, folder); got != "v2" {
		t.Fatalf("payload %q", got)
	}
}

func TestAFailingSyncIsAnnouncedOnceAndClearedByASuccess(t *testing.T) {
	folder, a, ma, _, _ := twoMachines(t)
	var events [][]Failure
	a.d.Emit = func(name string, data any) {
		if f, ok := data.([]Failure); ok && name == FailedEvent {
			events = append(events, f)
		}
	}
	ma.set("main", "v1")
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := a.Scan(t.Context()); err == nil {
			t.Fatal("a missing folder must fail the scan")
		}
	}
	if len(events) != 1 || len(a.Failures()) != 1 || a.Failures()[0].Game != "stardew" {
		t.Fatalf("events %+v, failures %+v", events, a.Failures())
	}
	if err := os.Mkdir(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	scan(t, a)
	if len(events) != 2 || len(a.Failures()) != 0 {
		t.Fatalf("after recovery: events %+v, failures %+v", events, a.Failures())
	}
}
