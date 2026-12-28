package settings

import (
	"fmt"
	"slices"
	"strings"
)

var knownTips = []string{"mods", "saves", "console", "share", "tour"}

// The sites with no review of uploads, each warned about once before its first download.
var warnedSources = []string{"github", "itch"}

func knownTip(id string) bool {
	if source, ok := strings.CutPrefix(id, "source-warning:"); ok {
		return slices.Contains(warnedSources, source)
	}
	return slices.Contains(knownTips, id)
}

func sanitizeTips(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if !knownTip(id) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func validateTips(s Settings) error {
	for _, id := range s.TipsSeen {
		if !knownTip(id) {
			return fmt.Errorf("unknown tip %q", id)
		}
	}
	return nil
}

func normalizeTips(s *Settings) {
	s.TipsSeen = sanitizeTips(s.TipsSeen)
}
