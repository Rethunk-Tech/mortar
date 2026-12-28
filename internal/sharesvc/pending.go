package sharesvc

import (
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
)

const pendingFile = "pending-configs.json"

// loadPending reads the imports whose config files were still waiting when Mortar last quit. A missing or
// unreadable file means none: the config files are a convenience and the mods themselves are already queued.
func loadPending(dir string) []*pending {
	if dir == "" {
		return nil
	}
	var saved []*pending
	if _, err := datadir.ReadJSON(filepath.Join(dir, pendingFile), &saved); err != nil {
		slog.Warn("share: waiting settings files not read", "err", err)
		return nil
	}
	return saved
}

// savePending writes the pending imports, or removes the file when none are left, so a restart resumes them.
func (s *Service) savePending() {
	if s.d.Dir == "" {
		return
	}
	s.mu.Lock()
	list := slices.Clone(s.pending)
	s.mu.Unlock()
	path := filepath.Join(s.d.Dir, pendingFile)
	if len(list) == 0 {
		if err := safefs.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("share: finished settings list not removed", "err", err)
		}
		return
	}
	// A pending list that cannot be saved still works this session; it only starts over after a restart.
	if err := datadir.WriteJSON(path, list); err != nil {
		slog.Warn("share: waiting settings files not saved", "err", err)
	}
}
