package profile

import (
	"sync/atomic"
	"testing"
)

// A request during a run asks for exactly one more run, and wait returns only after the last one.
func TestBackgroundSyncCoalescesAndWaits(t *testing.T) {
	t.Parallel()
	var b bgSync
	var runs atomic.Int32
	release := make(chan struct{})
	run := func() {
		if runs.Add(1) == 1 {
			<-release
		}
	}
	b.request("g/p", run)
	for range 3 {
		b.request("g/p", run)
	}
	var released atomic.Bool
	waited := make(chan struct{})
	go func() {
		b.wait("g/p")
		if !released.Load() {
			t.Error("wait returned while a run was under way")
		}
		close(waited)
	}()
	released.Store(true)
	close(release)
	<-waited
	if n := runs.Load(); n != 2 {
		t.Fatalf("runs = %d, want 2", n)
	}
}

// Delete waits for a layout that holds the profile's layout lock, so the layout cannot recreate the folder after.
func TestDeleteWaitsForLayout(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	p := mustCreate(t, s, "Busy")
	l := s.bg.lock(syncKey("stardew", p.ID))
	l.Lock()
	var unlocked atomic.Bool
	done := make(chan error, 1)
	go func() {
		err := s.Delete("stardew", p.ID)
		if !unlocked.Load() {
			t.Errorf("Delete returned while a layout was under way: %v", err)
		}
		done <- err
	}()
	unlocked.Store(true)
	l.Unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
