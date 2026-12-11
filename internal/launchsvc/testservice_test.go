package launchsvc

import (
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/settings"
)

// newTestService is NewService over an empty process folder: almost no test starts a real game, and every status
// read would otherwise scan the host's /proc. A test that runs the stand-in game calls NewService itself.
func newTestService(t testing.TB, home string, s *settings.Store, profiles *profile.Store) *Service {
	t.Helper()
	svc := NewService(home, s, profiles)
	svc.procDir = t.TempDir()
	return svc
}
