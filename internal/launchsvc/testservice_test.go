package launchsvc

import (
	"sync"
	"testing"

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
