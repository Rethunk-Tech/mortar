package profile

import (
	"errors"
	"path/filepath"
	"slices"

	tstore "github.com/Rethunk-Tech/go-thunderstore"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/loader/bepinex5"
	"github.com/Rethunk-Tech/mortar/internal/loader/smapi/smapimanifest"
	"github.com/Rethunk-Tech/mortar/internal/mod"
)

// Installed is one mod of a profile with its manifest as it stands in mods/.
type Installed struct {
	Key           string
	Folder        string
	Source        Source
	Enabled       bool
	Pinned        bool
	Implicit      bool
	SkipVersion   string
	SkipSources   []string
	IgnoreUpdates bool
	UpdateChannel string
	LoadAfter     []mod.ID
	smapimanifest.Manifest
}

// UnreadableManifest is a mod of the profile whose manifest is gone (Missing) or no longer parses.
type UnreadableManifest struct {
	Key     string
	Folder  string
	Missing bool
}

// Installed reads the manifest of every mod in the profile. A mod whose manifest is gone or no longer parses is left
// out, since nothing can be said about it; UnreadableManifests names those. A package has no SMAPI manifest, so its
// components stand as recorded at install, with the store item as their folder and the needs its Thunderstore
// manifest lists.
func (s *Store) Installed(game, id string) ([]Installed, error) {
	out, _, err := s.installed(game, id)
	return out, err
}

// InstalledWithUnreadable is Installed and UnreadableManifests from one pass over the manifests.
func (s *Store) InstalledWithUnreadable(game, id string) ([]Installed, []UnreadableManifest, error) {
	return s.installed(game, id)
}

// UnreadableManifests lists the profile's mods that Installed leaves out for their manifest.
func (s *Store) UnreadableManifests(game, id string) ([]UnreadableManifest, error) {
	_, bad, err := s.installed(game, id)
	return bad, err
}

func (s *Store) installed(game, id string) ([]Installed, []UnreadableManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, dir, err := s.readDir(game, id)
	if err != nil {
		return nil, nil, err
	}
	var out []Installed
	var bad []UnreadableManifest
	seen := map[string]bool{}
	for _, e := range p.Entries {
		if !e.hasFolder() {
			out = append(out, s.packageInstalled(game, e)...)
			continue
		}
		for _, m := range e.Mods {
			plain, dotted, err := ModPaths(datadir.ModsDirOf(dir), e.Key, m.Folder)
			if err != nil {
				return nil, nil, err
			}
			enabled := e.Enabled(m.ID)
			folder := plain
			if !enabled {
				folder = dotted
			}
			path := filepath.Join(folder, smapimanifest.FileName)
			seen[path] = true
			mf, err := smapimanifest.ReadCached(path)
			if err != nil {
				if _, ok := errors.AsType[smapimanifest.ParseError](err); ok {
					bad = append(bad, UnreadableManifest{Key: e.Key, Folder: folder})
					continue
				}
				// A folder that is gone altogether is drift, which offers Restore.
				if _, statErr := safefs.Stat(folder); statErr == nil {
					bad = append(bad, UnreadableManifest{Key: e.Key, Folder: folder, Missing: true})
				}
				continue
			}
			out = append(out, Installed{
				Key: e.Key, Folder: folder, Source: e.Source, Enabled: enabled,
				Pinned: e.Pinned, Implicit: e.Implicit, SkipVersion: e.SkipVersion, SkipSources: e.SkipSources, IgnoreUpdates: e.IgnoreUpdates,
				UpdateChannel: e.UpdateChannel,
				LoadAfter:     m.LoadAfter, Manifest: mf,
			})
		}
	}
	smapimanifest.ForgetFilesUnder(datadir.ModsDirOf(dir)+string(filepath.Separator), seen)
	return out, bad, nil
}

func (s *Store) packageInstalled(game string, e Entry) []Installed {
	var dir string
	if s.items != nil {
		dir, _ = s.items.Path(game, e.StoreKey())
	}
	needs := s.packageNeeds(dir)
	out := make([]Installed, 0, len(e.Mods))
	for _, raw := range e.Mods {
		c := e.Shown(raw)
		mf := smapimanifest.Manifest{Name: c.Name, Author: c.Author, Version: c.Version, MinimumGameVersion: c.MinGame}.WithModID(c.ID)
		mf.Dependencies = needs
		out = append(out, Installed{
			Key: e.Key, Folder: dir, Source: e.Source, Enabled: e.Enabled(c.ID),
			Pinned: e.Pinned, Implicit: e.Implicit, SkipVersion: e.SkipVersion, SkipSources: e.SkipSources, IgnoreUpdates: e.IgnoreUpdates,
			UpdateChannel: e.UpdateChannel, LoadAfter: c.LoadAfter,
			Manifest: mf,
		})
	}
	return out
}

// packageNeeds is what the manifest of the package stored in dir depends on, read once: an item never changes, and its
// folder is named by its content.
func (s *Store) packageNeeds(dir string) []mod.Dependency {
	if dir == "" {
		return nil
	}
	if v, ok := s.needs.Load(dir); ok {
		needs, _ := v.([]mod.Dependency)
		return slices.Clone(needs)
	}
	b, err := safefs.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil
	}
	m, err := tstore.ParseManifest(b)
	if err != nil {
		return nil
	}
	needs := bepinex5.Needs(m)
	s.needs.Store(dir, needs)
	return slices.Clone(needs)
}
