package store

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/modname"
)

// Item is one store folder in a cleanup report.
type Item struct {
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	Version  string    `json:"version"`
	LastUsed time.Time `json:"lastUsed"`
	Size     int64     `json:"size"`
	// InUse is true when a profile entry, a profile's loader, a history entry or a snapshot names the key; Remove refuses it.
	InUse bool `json:"inUse"`
}

// GameReport is unused items and duplicate groups for one game.
type GameReport struct {
	Unused     []Item   `json:"unused"`
	Duplicates [][]Item `json:"duplicates"`
}

// Report is a cleanup view of the store, keyed by game id.
type Report map[string]GameReport

type tagged struct {
	item Item
	id   mod.ID
}

// Report lists items no profile names, and groups whose mod id (read as the game's loader names it) and Version match.
func (s *Store) Report(referenced map[string][]string) (Report, error) {
	s.mu.Lock()
	idx, err := s.loadIndex()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := Report{}
	for _, game := range slices.Sorted(maps.Keys(idx)) {
		rep := s.gameReport(game, idx[game], keepSet(referenced[game]))
		if len(rep.Unused) == 0 && len(rep.Duplicates) == 0 {
			continue
		}
		out[game] = rep
	}
	return out, nil
}

func (s *Store) gameReport(game string, keys map[string]record, keep map[string]bool) GameReport {
	var unused []Item
	var taggedItems []tagged
	for key, r := range keys {
		dir, ok := s.listed(game, key, r)
		if !ok {
			continue
		}
		// A loader's item holds its installer or its bundled mods, whose first manifest would misname the item.
		var name, version string
		var id mod.ID
		if _, _, isLoader := LoaderOf(key); !isLoader {
			info := modname.Of(game, dir)
			name, id, version = info.Name, info.ID, info.Version
		}
		// An item never changes after it is stored, so the size the index recorded stands; an older record has none.
		size := r.Size
		if size == 0 {
			size, _ = safefs.Size(dir)
		}
		entry := Item{Key: key, Name: name, Version: version, LastUsed: r.Used, Size: size, InUse: keep[key]}
		if !keep[key] {
			unused = append(unused, entry)
		}
		taggedItems = append(taggedItems, tagged{item: entry, id: id})
	}
	slices.SortFunc(unused, func(a, b Item) int { return strings.Compare(a.Key, b.Key) })
	return GameReport{Unused: unused, Duplicates: duplicateGroups(taggedItems)}
}

func duplicateGroups(items []tagged) [][]Item {
	byID := map[string][]Item{}
	for _, it := range items {
		if it.id == "" || it.item.Version == "" {
			continue
		}
		id := string(it.id) + "\x00" + it.item.Version
		if slices.ContainsFunc(byID[id], func(x Item) bool { return x.Key == it.item.Key }) {
			continue
		}
		byID[id] = append(byID[id], it.item)
	}
	var groups [][]Item
	for _, group := range byID {
		if len(group) >= 2 {
			slices.SortFunc(group, func(a, b Item) int { return strings.Compare(a.Key, b.Key) })
			groups = append(groups, group)
		}
	}
	slices.SortFunc(groups, func(a, b []Item) int { return strings.Compare(a[0].Key, b[0].Key) })
	return groups
}
