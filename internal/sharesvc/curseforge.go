package sharesvc

import (
	"context"
	"log/slog"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/source/modio"
)

// curseforgeUnavailable is why CurseForge cannot be used now, or "" when the receiver has a key.
func curseforgeUnavailable() string {
	e, ok := source.Get(profile.KindCurseForge)
	if !ok {
		return "CurseForge is not available"
	}
	return source.Unavailable(e.Source)
}

// modioUnavailable is why mod.io cannot be used now, or "" when the receiver is signed in.
func modioUnavailable() string {
	e, ok := source.Get(profile.KindModio)
	if !ok {
		return "mod.io is not available"
	}
	return source.Unavailable(e.Source)
}

// curseforgeProjectNames are projects' names by id through the registered driver; none without a key or when the call
// fails.
func curseforgeProjectNames(ctx context.Context, projects []string) map[string]string {
	e, ok := source.Get(profile.KindCurseForge)
	d, isDriver := e.Source.(curseforge.Driver)
	if !ok || !isDriver || source.Unavailable(e.Source) != "" {
		return nil
	}
	names, err := d.ProjectNames(ctx, projects)
	if err != nil {
		slog.Warn("share: could not read the projects' names", "err", err)
	}
	return names
}

// modioMods reads game's mod.io mods by id through the registered driver; none when the catalog lists no mod.io for
// the game or the call fails.
func modioMods(game string) func(context.Context, []string) map[string]source.Item {
	return func(ctx context.Context, ids []string) map[string]source.Item {
		e, ok := source.Get(profile.KindModio)
		d, isDriver := e.Source.(modio.Driver)
		key := share.SourceKeys(game)["modio"]
		if !ok || !isDriver || key == "" {
			return nil
		}
		found, err := d.Mods(ctx, key, ids)
		if err != nil {
			slog.Warn("share: could not read the mod.io mods", "err", err)
		}
		return found
	}
}
