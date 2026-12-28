package storecheck

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/queue"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"
)

func zipFile(t *testing.T, dir, name string, files map[string]string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	f, err := safefs.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for n, body := range files {
		w, _ := zw.Create(n)
		_, _ = w.Write([]byte(body))
	}
	if err := errors.Join(zw.Close(), f.Close()); err != nil {
		t.Fatal(err)
	}
	return p
}

func newService(t *testing.T) (*Service, string, *[]queue.Request) {
	t.Helper()
	testfs.DataHome(t)
	items, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	downloads := t.TempDir()
	var added []queue.Request
	return New(Deps{
		Items:  items,
		Source: func(string, string) profile.Source { return profile.Source{Name: "Pack.zip"} },
		Add: func(_ context.Context, r []queue.Request) ([]queue.Item, error) {
			added = append(added, r...)
			return nil, nil
		},
		ArchiveDir: func() string { return downloads },
	}), downloads, &added
}

func TestCheckFindsDamageAndRepairReextractsFromTheArchive(t *testing.T) {
	s, downloads, _ := newService(t)
	archive := zipFile(t, downloads, "Pack.zip", map[string]string{"Mod/a.txt": "aaa"})
	key, err := s.d.Items.AddArchive(t.Context(), "stardew", archive)
	if err != nil {
		t.Fatal(err)
	}
	if sum, err := s.Check(t.Context()); err != nil || sum.Checked != 1 || len(sum.Damaged) != 0 {
		t.Fatalf("clean check = %+v, %v", sum, err)
	}
	dir, _ := s.d.Items.Path("stardew", key)
	if err := os.Remove(filepath.Join(dir, "Mod", "a.txt")); err != nil {
		t.Fatal(err)
	}
	sum, err := s.Check(t.Context())
	if err != nil || len(sum.Damaged) != 1 || sum.Damaged[0].Missing != 1 || sum.Damaged[0].Name != "Pack.zip" {
		t.Fatalf("damaged check = %+v, %v", sum, err)
	}
	if got, err := s.Repair(t.Context(), "stardew", "p1", key); err != nil || got.Status != "restored" {
		t.Fatalf("repair = %+v, %v", got, err)
	}
	if sum, _ := s.Check(t.Context()); len(sum.Damaged) != 0 {
		t.Fatalf("still damaged after repair: %+v", sum)
	}
}

func TestRepairSaysWhenTheArchiveIsGoneAndKeepsTheItem(t *testing.T) {
	s, downloads, _ := newService(t)
	archive := zipFile(t, downloads, "Pack.zip", map[string]string{"Mod/a.txt": "aaa"})
	key, _ := s.d.Items.AddArchive(t.Context(), "stardew", archive)
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Repair(t.Context(), "stardew", "p1", key); err == nil {
		t.Fatal("repair without an archive succeeded")
	}
	if _, err := s.d.Items.Path("stardew", key); err != nil {
		t.Fatalf("item lost: %v", err)
	}
}

func TestRepairQueuesANexusFileAndRestoresOnQueueFailure(t *testing.T) {
	s, downloads, added := newService(t)
	key := store.NexusKey(12, 34)
	if err := s.d.Items.AddArchiveKey(t.Context(), "stardew", key, zipFile(t, downloads, "n.zip", map[string]string{"Mod/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Repair(t.Context(), "stardew", "p1", key); err != nil || got.Status != "queued" {
		t.Fatalf("repair = %+v, %v", got, err)
	}
	if len(*added) != 1 || (*added)[0].ModID != 12 || (*added)[0].FileID != 34 || (*added)[0].Profile != "p1" {
		t.Fatalf("queued = %+v", *added)
	}
	s2, d2, _ := newService(t)
	s2.d.Add = func(context.Context, []queue.Request) ([]queue.Item, error) { return nil, errors.New("signed out") }
	if err := s2.d.Items.AddArchiveKey(t.Context(), "stardew", key, zipFile(t, d2, "n.zip", map[string]string{"Mod/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Repair(t.Context(), "stardew", "p1", key); err == nil {
		t.Fatal("queue failure not reported")
	}
	if _, err := s2.d.Items.Path("stardew", key); err != nil {
		t.Fatalf("damaged copy not put back: %v", err)
	}
}

func TestPassWaitsWhileBusyThenVerifies(t *testing.T) {
	s, downloads, _ := newService(t)
	key, _ := s.d.Items.AddArchive(t.Context(), "stardew", zipFile(t, downloads, "Pack.zip", map[string]string{"a": "a"}))
	s.d.Busy = func() bool { return true }
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	s.pass(ctx)
	if due, _ := s.d.Items.Refs(true, time.Now()); len(due) != 1 || due[0].Key != key {
		t.Fatalf("busy pass verified: %v", due)
	}
}

func TestCheckBaselinesANexusItemFromItsArchiveWhenTheMD5Matches(t *testing.T) {
	s, downloads, _ := newService(t)
	archive := zipFile(t, downloads, "Pack-5-1-0-1700000000.zip", map[string]string{"Mod/a.txt": "aaa"})
	md5, err := datadir.MD5(archive)
	if err != nil {
		t.Fatal(err)
	}
	key := store.NexusKey(5, 9)
	if err := s.d.Items.AddArchiveKey(t.Context(), "stardew", key, archive); err != nil {
		t.Fatal(err)
	}
	dir, _ := s.d.Items.Path("stardew", key)
	if err := os.Remove(filepath.Join(dir, "..", "..", ".manifests", "stardew", key+".json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Mod", "a.txt"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.d.NexusMD5 = func(context.Context, string, int, int) (string, error) { return "0000", nil }
	if sum, _ := s.Check(t.Context()); len(sum.Damaged) != 0 {
		t.Fatalf("a different MD5 must fall back to the current files: %+v", sum)
	}
	if err := os.Remove(filepath.Join(dir, "..", "..", ".manifests", "stardew", key+".json")); err != nil {
		t.Fatal(err)
	}
	s.d.NexusMD5 = func(context.Context, string, int, int) (string, error) { return md5, nil }
	sum, err := s.Check(t.Context())
	if err != nil || len(sum.Damaged) != 1 || sum.Damaged[0].Changed != 1 {
		t.Fatalf("baseline from the archive = %+v, %v", sum, err)
	}
}

func TestBaselineAsksNexusOnlyWhenAnArchiveOfTheModIsThere(t *testing.T) {
	s, downloads, _ := newService(t)
	key := store.NexusKey(5, 9)
	if err := s.d.Items.AddArchiveKey(t.Context(), "stardew", key, zipFile(t, downloads, "n.zip", map[string]string{"Mod/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	dir, _ := s.d.Items.Path("stardew", key)
	if err := os.Remove(filepath.Join(dir, "..", "..", ".manifests", "stardew", key+".json")); err != nil {
		t.Fatal(err)
	}
	asked := 0
	s.d.NexusMD5 = func(context.Context, string, int, int) (string, error) { asked++; return "", nil }
	if _, err := s.Check(t.Context()); err != nil || asked != 0 {
		t.Fatalf("asked %d, err %v", asked, err)
	}
}

func TestRepairPutsTheDamagedCopyBackWhenItsDownloadFails(t *testing.T) {
	s, downloads, _ := newService(t)
	key := store.NexusKey(12, 34)
	if err := s.d.Items.AddArchiveKey(t.Context(), "stardew", key, zipFile(t, downloads, "n.zip", map[string]string{"Mod/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	state := queue.StateDownloading
	changed := make(chan struct{})
	s.d.Add = func(context.Context, []queue.Request) ([]queue.Item, error) { return []queue.Item{{ID: "q1"}}, nil }
	s.d.State = func() queue.State {
		mu.Lock()
		defer mu.Unlock()
		return queue.State{Items: []queue.Item{{ID: "q1", State: state}}}
	}
	s.d.Changes = func() <-chan struct{} {
		mu.Lock()
		defer mu.Unlock()
		return changed
	}
	if _, err := s.Repair(t.Context(), "stardew", "p1", key); err != nil {
		t.Fatal(err)
	}
	if _, err := s.d.Items.Path("stardew", key); err == nil {
		t.Fatal("item not set aside while the download runs")
	}
	mu.Lock()
	state = queue.StateFailed
	close(changed)
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := s.d.Items.Path("stardew", key); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("damaged copy not put back after the download failed")
}

func TestRepairWaiterStopsAndRestoresWhenItsContextEnds(t *testing.T) {
	s, _, _ := newService(t)
	s.d.State = func() queue.State { return queue.State{Items: []queue.Item{{ID: "q1", State: queue.StateDownloading}}} }
	s.d.Changes = func() <-chan struct{} { return make(chan struct{}) }
	ctx, cancel := context.WithCancel(t.Context())
	restored := make(chan struct{})
	go func() {
		s.restoreUnlessInstalled(ctx.Done(), []queue.Item{{ID: "q1"}}, func() error { close(restored); return nil })
	}()
	cancel()
	<-restored
}

func TestBusyAnswerIsReusedUntilALaunchForgetsIt(t *testing.T) {
	s, _, _ := newService(t)
	calls := 0
	s.d.Busy = func() bool { calls++; return false }
	s.busyCached()
	s.busyCached()
	if calls != 1 {
		t.Fatalf("Busy asked %d times for two checks, want 1", calls)
	}
	s.ForgetBusy()
	s.busyCached()
	if calls != 2 {
		t.Fatalf("Busy asked %d times after ForgetBusy, want 2", calls)
	}
}

func TestRepairQueuesAPackageAgain(t *testing.T) {
	s, downloads, added := newService(t)
	key := store.PackageKey("Me-Mod", "1.2.0")
	if err := s.d.Items.AddArchiveKey(t.Context(), "stardew", key, zipFile(t, downloads, "p.zip", map[string]string{"Mod/a.txt": "a"})); err != nil {
		t.Fatal(err)
	}
	s.d.Source = func(string, string) profile.Source {
		return profile.Source{Kind: profile.KindThunderstore, Name: "Me-Mod", Version: "1.2.0"}
	}
	got, err := s.Repair(t.Context(), "stardew", "p1", key)
	if err != nil || got.Status != "queued" {
		t.Fatalf("repair = %+v, %v", got, err)
	}
	if r := (*added)[0]; r.Package != "Me-Mod" || r.Source != "" || r.Version != "1.2.0" || !r.AsIs {
		t.Fatalf("queued = %+v", r)
	}
}
