package profile

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/go-safefs"

	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/scratch"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

// PrepareSend gives every Nexus file the profile holds a store item under its Nexus key, which is what a share names:
// an entry kept under a local key, and an extra file folder the entry lost its record of, which is recorded again.
func (s *Store) PrepareSend(ctx context.Context, game, id string) error {
	p, err := s.Get(game, id)
	if err != nil {
		return err
	}
	modsDir, err := s.ModsDir(game, id)
	if err != nil {
		return err
	}
	lost := map[string][]string{}
	for _, e := range p.Entries {
		if e.Source.Kind != KindNexus || e.Source.ModID <= 0 || e.Source.FileID <= 0 || e.IsOverlay() {
			continue
		}
		if key := store.NexusKey(e.Source.ModID, e.Source.FileID); strings.HasPrefix(e.StoreKey(), "local-") {
			if dir, err := s.items.Dir(game, e.StoreKey()); err == nil {
				if err := s.ensureItem(ctx, game, key, dir, nil); err != nil {
					return err
				}
			}
		}
		keys, err := s.adoptLostExtras(ctx, game, e, liveEntryDir(modsDir, e.Key))
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			lost[e.Key] = keys
		}
	}
	if len(lost) == 0 {
		return nil
	}
	_, err = s.updateModsRecorded(game, id, func(p *Profile, _ string) error {
		for entry, keys := range lost {
			i, err := requireEntry(p.Entries, entry)
			if err != nil {
				return err
			}
			p.Entries[i].ExtraStoreKeys = append(slices.Clone(p.Entries[i].ExtraStoreKeys), keys...)
		}
		return nil
	})
	return err
}

// adoptLostExtras returns the extra file folders under entryDir that e no longer records, each kept as a store item.
func (s *Store) adoptLostExtras(ctx context.Context, game string, e Entry, entryDir string) (keys []string, err error) {
	found, err := os.ReadDir(entryDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, d := range found {
		key := d.Name()
		modID, _, ok := store.NexusFile(key)
		if !ok || !d.IsDir() || modID != e.Source.ModID || key == e.Key || slices.Contains(e.ExtraStoreKeys, key) {
			continue
		}
		var folders []string
		for _, m := range e.Mods {
			if rel, ok := strings.CutPrefix(filepath.ToSlash(m.Folder), key+"/"); ok {
				folders = append(folders, rel)
			}
		}
		if len(folders) == 0 {
			continue
		}
		if err := s.ensureItem(ctx, game, key, filepath.Join(entryDir, key), folders); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// ensureItem keeps a copy of dir as the unverified item key, unless the store holds key already. The folders of
// switched-off mods, dotted in a profile, get their archive names back in the copy.
func (s *Store) ensureItem(ctx context.Context, game, key, dir string, folders []string) error {
	if _, err := s.items.Path(game, key); err == nil || !datadir.Exists(dir) {
		return nil
	}
	tmp, err := scratch.Dir("mortar-send-")
	if err != nil {
		return err
	}
	defer func() { _ = safefs.RemoveAll(tmp) }()
	if err := datadir.MaterializeTree(dir, tmp); err != nil {
		return err
	}
	for _, folder := range folders {
		at := tmp
		for part := range strings.SplitSeq(folder, "/") {
			next := filepath.Join(at, part)
			if dotted := filepath.Join(at, "."+part); !datadir.Exists(next) && datadir.Exists(dotted) {
				if err := safefs.Rename(dotted, next); err != nil {
					return err
				}
			}
			at = next
		}
	}
	return s.items.AddBackupDir(ctx, game, key, tmp)
}
