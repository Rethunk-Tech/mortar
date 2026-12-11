package problems

import (
	"sync/atomic"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/testenv"

	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"

	"github.com/Rethunk-Tech/mortar/internal/settings"
)

func TestDriftChecksOffSkipsScan(t *testing.T) {
	testfs.DataHome(t)
	set, err := settings.Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.Update(func(s *settings.Settings) { v := false; s.DriftChecks = &v }); err != nil {
		t.Fatal(err)
	}
	s := &Service{settings: set}
	got, err := s.withDrift("stardew", "p", "", true, nil, Result{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Drift == nil || len(got.Drift) != 0 {
		t.Fatalf("drift = %+v", got.Drift)
	}
}

func TestNoWaitDriftAnswersWithTheLastRowsAndAnnouncesTheNewOnes(t *testing.T) {
	testfs.DataHome(t)
	_, profiles := testenv.Stores(t)
	p := testenv.Profile(t, profiles, "stardew", "P")
	rows := []profile.Drift{{Kind: profile.DriftDeleted, Folder: "A", Key: "a-1"}}
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	var scans atomic.Int32
	announced := make(chan Changed, 4)
	s := NewService(t.TempDir(), nil, profiles, nil)
	s.Emit = func(name string, data any) {
		if c, ok := data.(Changed); ok && name == ChangedEvent {
			announced <- c
		}
	}
	s.driftScanner = func(string, string) ([]profile.Drift, error) {
		if scans.Add(1) > 1 {
			started <- struct{}{}
			<-release
			return rows, nil
		}
		return nil, nil
	}
	// First scan: nothing earlier to answer with, so it is waited for.
	if r, err := s.withDrift("stardew", p.ID, "fp1", false, nil, Result{}); err != nil || len(r.Drift) != 0 {
		t.Fatalf("first = %+v, %v", r.Drift, err)
	}
	// The mods changed: the last rows answer at once while the scan is still blocked.
	r, err := s.withDrift("stardew", p.ID, "fp2", false, nil, Result{})
	if err != nil || len(r.Drift) != 0 {
		t.Fatalf("second = %+v, %v", r.Drift, err)
	}
	<-started
	select {
	case <-announced:
		t.Fatal("announced before the scan ended")
	default:
	}
	close(release)
	if c := <-announced; c.Game != "stardew" || c.Profile != p.ID {
		t.Fatalf("announced %+v", c)
	}
	// A waiting caller scans for itself.
	if r, err := s.withDrift("stardew", p.ID, "fp3", true, nil, Result{}); err != nil || len(r.Drift) != 1 {
		t.Fatalf("waited = %+v, %v", r.Drift, err)
	}
}
