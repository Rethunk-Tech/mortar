package problems

import (
	"context"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Rethunk-Tech/go-smapi"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/framework"
	"github.com/Rethunk-Tech/mortar/internal/meta"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
)

// cfResolver is the CurseForge driver's file lookup, which also refuses a project that forbids outside downloads.
type cfResolver interface {
	Unavailable() string
	Newest(ctx context.Context, ids []string) (map[string]curseforge.Resolved, error)
}

var versionToken = regexp.MustCompile(`\d+(?:\.\d+)+`)

// cfProject is the CurseForge project of the update keys, "" when none names one.
func cfProject(keys []string) string {
	for _, k := range keys {
		if id, ok := smapi.CurseForgeUpdateKey(k); ok {
			return id
		}
	}
	return ""
}

// cfFileIsNewer decides whether the CurseForge file named name is newer than installed. A name that carries a version
// number is compared by it; one that does not is taken as newer only when SMAPI already reported suggested above installed.
func cfFileIsNewer(name, installed, suggested string) bool {
	if v := versionToken.FindString(name); v != "" {
		return meta.Newer(v, installed)
	}
	return meta.Newer(suggested, installed)
}

// curseforgeSwitches turns the updates SMAPI suggests from a mod's CurseForge update key, which name no file, into
// updates of the newest stable CurseForge file. An update whose file is not newer than the installed one is dropped, and
// one the project forbids outside CurseForge is kept for the review as NotDistributable. A mod installed from another
// site is marked Switch. When CurseForge cannot be asked the updates stay as they were.
func (s *Service) curseforgeSwitches(ctx context.Context, gameID string, mods []framework.Mod, updates []Update) []Update {
	entry, ok := source.Get(profile.KindCurseForge)
	driver, canResolve := entry.Source.(cfResolver)
	if !ok || !canResolve || driver.Unavailable() != "" {
		return updates
	}
	if searcher, ok := entry.Source.(source.Searcher); ok {
		g, _ := components.Game(gameID)
		if i := slices.IndexFunc(g.Sources, func(src components.GameSource) bool { return src.ID == profile.KindCurseForge }); i >= 0 {
			mods = s.withCurseForgeProjects(ctx, searcher, gameID, g.Sources[i], mods, updates)
		}
	}
	return s.switchUpdates(ctx, driver, mods, updates)
}

// withCurseForgeProjects adds a CurseForge update key to each mod SMAPI sends to a CurseForge page its manifest does
// not name, found by the page's slug. Without the project the update names no file and could never be applied.
func (s *Service) withCurseForgeProjects(ctx context.Context, searcher source.Searcher, gameID string, src components.GameSource, mods []framework.Mod, updates []Update) []framework.Mod {
	out := slices.Clone(mods)
	for _, u := range updates {
		if u.Source != "CurseForge" || u.NexusID != 0 || u.GitHubRepo != "" || !strings.Contains(u.URL, "curseforge.com/") {
			continue
		}
		i := slices.IndexFunc(out, func(x framework.Mod) bool { return x.Key == u.Key && x.ModID() == u.ID })
		if i < 0 || cfProject(out[i].UpdateKeys) != "" {
			continue
		}
		slug := path.Base(u.URL)
		page, err := s.throttledSearch(ctx, searcher, gameID, src, strings.ReplaceAll(slug, "-", " "))
		if err != nil {
			slog.Warn("updates: CurseForge project", "page", u.URL, "err", err)
			continue
		}
		if j := slices.IndexFunc(page.Items, func(it source.Item) bool { return path.Base(it.URL) == slug }); j >= 0 {
			out[i].UpdateKeys = append(slices.Clone(out[i].UpdateKeys), "CurseForge:"+page.Items[j].ID)
		}
	}
	return out
}

func (s *Service) switchUpdates(ctx context.Context, driver cfResolver, mods []framework.Mod, updates []Update) []Update {
	byKey := make(map[string]framework.Mod, len(mods))
	for _, m := range mods {
		byKey[m.Key+"\x00"+string(m.ModID())] = m
	}
	// projectOf is the CurseForge project an update is to be resolved from, "" when it is not one.
	projectOf := func(u Update) string {
		x, found := byKey[u.Key+"\x00"+string(u.ID)]
		if !found || u.Source != "CurseForge" || u.Package != "" || u.GitHubRepo != "" || u.NexusID != 0 {
			return ""
		}
		return cfProject(x.UpdateKeys)
	}
	var ids []string
	for _, u := range updates {
		if p := projectOf(u); p != "" {
			ids = append(ids, p)
		}
	}
	if len(ids) == 0 {
		return updates
	}
	if s.Throttle != nil {
		release, err := s.Throttle(ctx, profile.KindCurseForge)
		if err != nil {
			return updates
		}
		defer release()
	}
	newest, err := driver.Newest(ctx, ids)
	if err != nil {
		slog.Warn("updates: CurseForge files", "projects", len(ids), "err", err)
		return updates
	}
	out := make([]Update, 0, len(updates))
	for _, u := range updates {
		x := byKey[u.Key+"\x00"+string(u.ID)]
		project := projectOf(u)
		res, ok := newest[project]
		switch {
		case !ok:
			out = append(out, u)
			continue
		case res.Restricted:
			u.NotDistributable = true
		case !cfFileIsNewer(res.Version, u.Installed, u.Version):
			continue
		default:
			u.Package, u.PackageSource, u.PackageVersion = project, profile.KindCurseForge, res.VersionID
			if v := versionToken.FindString(res.Version); v != "" {
				u.Version = v
			}
		}
		if x.SourceKind != profile.KindCurseForge {
			u.Switch, u.FromSource = true, sourceLabel(x.SourceKind)
		}
		out = append(out, u)
	}
	return out
}

// sourceLabel is the site's name for a source id.
func sourceLabel(kind string) string {
	if e, ok := source.Get(kind); ok {
		return e.Source.Name()
	}
	return kind
}
