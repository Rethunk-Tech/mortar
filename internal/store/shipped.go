package store

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"

	"github.com/Rethunk-Tech/mortar/internal/datadir"
)

// Shipped returns a test for whether a file of the item still holds what was installed, by its slash path in the item.
// An item only a backup or a peer vouched for matches nothing, as its record may already hold the player's edits.
func (s *Store) Shipped(game, key string) func(rel string, data []byte) bool {
	var rec hashRecord
	if !s.Unverified(game, key) {
		if _, err := datadir.ReadJSON(s.manifestPath(game, key), &rec); err != nil {
			slog.Warn("store: read the installed hashes", "game", game, "key", key, "err", err)
		}
	}
	return func(rel string, data []byte) bool {
		sum := sha256.Sum256(data)
		return rec.Files[rel].SHA256 == hex.EncodeToString(sum[:])
	}
}
