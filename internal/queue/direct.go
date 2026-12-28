package queue

import (
	"context"
	"fmt"
	"strconv"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/source/itch"
	"github.com/Rethunk-Tech/mortar/internal/source/modio"
	"github.com/Rethunk-Tech/mortar/internal/source/modrinth"
	"github.com/Rethunk-Tech/mortar/internal/source/paradox"
	"github.com/Rethunk-Tech/mortar/internal/source/vsmoddb"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// DirectFile is what a Modrinth, CurseForge, itch.io, Vintage Story Mod DB, Paradox Mods or mod.io download needs: the file's address, size and digest, and the projects the
// version requires.
type DirectFile struct {
	ID, Name, Version, FileName, URL string
	SizeKB                           int64
	// FileID is the site's exact file id where it has one (CurseForge, mod.io), 0 otherwise.
	FileID int
	// Digest is "sha512:<hex>" or mod.io's "md5:<hex>", or empty when the site published none.
	Digest       string
	Dependencies []DirectRef
}

// DirectRef names a required project; an empty Version means its newest.
type DirectRef struct{ ID, Version string }

// handOff reports a mod whose author forbids downloads outside CurseForge, opening its page when open is set, the way
// a Nexus file Mortar may not fetch is left to the site.
func (s *Service) handOff(e *curseforge.NotDistributableError, open bool) error {
	msg := e.Error() + ": download the file from its CurseForge page and add it from your computer"
	if !open || s.d.OpenURL == nil {
		return usererr.New(usererr.External, msg)
	}
	if err := s.d.OpenURL(e.PageURL); err != nil {
		return err
	}
	return usererr.New(usererr.External, msg+" (the page is open)")
}

// gameSource is the game's catalog entry for the source: its key at the site, and the loaders that narrow the versions
// a dependency may take.
func gameSource(gameID, sourceID string) components.GameSource {
	if g, ok := components.Game(gameID); ok {
		if src, ok := g.Source(sourceID); ok {
			return src
		}
	}
	return components.GameSource{ID: sourceID}
}

// ResolveDirect is Deps.Direct for the real sites.
func ResolveDirect(ctx context.Context, src, id, version string, gs components.GameSource) (DirectFile, error) {
	switch src {
	case "modrinth":
		r, err := modrinth.Driver{}.Resolve(ctx, id, version, "", gs.Loaders)
		if err != nil {
			return DirectFile{}, err
		}
		f := DirectFile{ID: id, Version: r.Version, FileName: r.FileName, URL: r.URL, SizeKB: r.Size >> 10, Digest: r.Digest}
		for _, d := range r.Dependencies {
			f.Dependencies = append(f.Dependencies, DirectRef{ID: d.ProjectID, Version: d.VersionID})
		}
		return f, nil
	case "curseforge":
		r, err := curseforge.Driver{}.Resolve(ctx, id, version)
		if err != nil {
			return DirectFile{}, err
		}
		return curseforgeFile(id, r), nil
	case "itch":
		r, err := itch.Driver{}.Resolve(ctx, id, version)
		if err != nil {
			return DirectFile{}, err
		}
		return DirectFile{ID: id, Version: r.UploadID, FileName: r.FileName, URL: r.URL, SizeKB: r.Size >> 10}, nil
	case "modio":
		r, err := modio.Driver{}.Resolve(ctx, gs.Key, id, version)
		if err != nil {
			return DirectFile{}, err
		}
		return modioFile(id, r), nil
	case "vsmoddb":
		r, err := vsmoddb.Driver{}.Resolve(ctx, id, version)
		if err != nil {
			return DirectFile{}, err
		}
		return DirectFile{ID: r.ID, Name: r.Name, Version: r.Version, FileID: r.ReleaseID, FileName: r.FileName, URL: r.URL}, nil
	case "paradox":
		r, err := paradox.Driver{}.Resolve(ctx, id, version)
		if err != nil {
			return DirectFile{}, err
		}
		f := DirectFile{ID: r.ID, Name: r.Name, Version: r.Version, FileID: r.VersionID, FileName: r.FileName, URL: r.URL, SizeKB: r.Size >> 10}
		for _, d := range r.Dependencies {
			f.Dependencies = append(f.Dependencies, DirectRef{ID: d})
		}
		return f, nil
	}
	return DirectFile{}, fmt.Errorf("unknown source %q", src)
}

// ResolveDirectBatch is Deps.DirectBatch for the real sites: the refs one request answers, keyed by ref ID. A ref it
// leaves out is resolved on its own.
func ResolveDirectBatch(ctx context.Context, src string, refs []DirectRef, gs components.GameSource) (map[string]DirectFile, error) {
	wanted := map[string]string{}
	for _, r := range refs {
		wanted[r.ID] = r.Version
	}
	out := map[string]DirectFile{}
	switch src {
	case "curseforge":
		got, err := curseforge.Driver{}.ResolveListed(ctx, wanted)
		if err != nil {
			return nil, err
		}
		for id, r := range got {
			out[id] = curseforgeFile(id, r)
		}
	case "modio":
		got, err := modio.Driver{}.ResolveCurrent(ctx, gs.Key, wanted)
		if err != nil {
			return nil, err
		}
		for id, r := range got {
			out[id] = modioFile(id, r)
		}
	}
	return out, nil
}

func curseforgeFile(id string, r curseforge.Resolved) DirectFile {
	fileID, _ := strconv.Atoi(r.VersionID)
	f := DirectFile{ID: id, Name: r.Name, Version: r.Version, FileID: fileID, FileName: r.FileName, URL: r.URL, SizeKB: r.Size >> 10, Digest: r.Digest}
	for _, d := range r.Dependencies {
		f.Dependencies = append(f.Dependencies, DirectRef{ID: d})
	}
	return f
}

// modioFile leaves dependencies to the player: mod.io's include credit links that are not needed to run the mod.
func modioFile(id string, r modio.Resolved) DirectFile {
	f := DirectFile{ID: id, Name: r.Name, Version: r.Version, FileID: r.FileID, FileName: r.FileName, URL: r.URL, SizeKB: r.Size >> 10}
	if r.MD5 != "" {
		f.Digest = "md5:" + r.MD5
	}
	return f
}
