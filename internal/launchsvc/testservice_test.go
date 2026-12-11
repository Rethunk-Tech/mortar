package launchsvc

import (
	"sync"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/settings"
)

// polls maps a test service to a channel holding one token per process scan or live round it has done.
var polls sync.Map

// newTestService is NewService over an empty process folder: almost no test starts a real game, and every status
// read would otherwise scan the host's /proc. A test that runs the stand-in game calls NewService itself.
func newTestService(t testing.TB, home string, s *settings.Store, profiles *profile.Store) *Service {
	t.Helper()
	svc := NewService(home, s, profiles)
	svc.procDir = t.TempDir()
	ch := make(chan struct{}, 4096)
	polls.Store(svc, ch)
	t.Cleanup(func() { polls.Delete(svc) })
	svc.polled = func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return svc
}

// waitPolls blocks until a service from newTestService has done n more scans or live rounds, so a test that expects
// nothing to happen waits on the loop's own progress instead of a duration.
func waitPolls(t testing.TB, svc *Service, n int) {
	t.Helper()
	ch, _ := polls.Load(svc)
	for range n {
		select {
		case <-ch.(chan struct{}):
		case <-time.After(time.Minute):
			t.Fatal("the service never polled")
		}
	}
}
