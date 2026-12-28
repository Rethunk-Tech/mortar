package nativehost

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/source/modrinth"
	"github.com/Rethunk-Tech/mortar/internal/source/vsmoddb"
)

// The browser pages name a mod by slug (CurseForge) or alias (Mod DB), which a profile entry does not keep, so the
// site is asked once per project and the answer is cached on disk. A lookup runs in the background: the reply that
// triggers it lacks the slug and a later page load has it.
const pageLookupTimeout = 2 * time.Minute

var (
	pagesMu       sync.Mutex
	pagesFilling  = map[string]bool{}
	pagesCacheRel = filepath.Join("cache", "extension-project-pages.json")
	// modDB is replaced in tests.
	modDB vsmoddb.Driver
)

func readPages(dir string) map[string]string {
	pages := map[string]string{}
	_, _ = datadir.ReadJSON(filepath.Join(dir, pagesCacheRel), &pages)
	return pages
}

// slugOf is the page address's last segment, or "" for a Mod DB mod that has no alias (its page is /show/mod/<id>).
func slugOf(src, page string) string {
	u, err := url.Parse(page)
	if err != nil || (src == "vsmoddb" && strings.HasPrefix(u.Path, "/show/mod/")) {
		return ""
	}
	return path.Base(strings.TrimRight(u.Path, "/"))
}

// fetchPages asks the site for the projects' page addresses by id, in one batch where the site has one; ids are what
// the site's driver takes. The answer may be partial beside an error.
func fetchPages(ctx context.Context, src string, ids []string) (map[string]string, error) {
	switch src {
	case "curseforge":
		return curseforge.Driver{}.PageURLs(ctx, ids)
	case "modrinth":
		return modrinth.Driver{}.PageURLs(ctx, ids)
	}
	out := map[string]string{}
	var failed error
	for _, id := range ids {
		// The Mod DB has no batch read. A busy answer ends the pass; any other failure is that mod's own.
		items, err := modDB.Items(ctx, "", "", []string{id})
		if _, busy := errors.AsType[*source.BusyError](err); busy {
			return out, err
		}
		failed = cmp.Or(failed, err)
		for _, it := range items {
			out[id] = it.URL
		}
	}
	return out, failed
}

// withSlugs fills in the cached slug of each project and starts a background lookup for the rest. ids are the
// site-driver ids, parallel to projects.
func withSlugs(src string, projects []hostProject, ids []string) {
	dir, err := datadir.Dir()
	if err != nil {
		return
	}
	pages := readPages(dir)
	var missing []string
	for i := range projects {
		if page, ok := pages[src+":"+ids[i]]; ok {
			projects[i].Slug = slugOf(src, page)
		} else {
			missing = append(missing, ids[i])
		}
	}
	pagesMu.Lock()
	defer pagesMu.Unlock()
	var todo []string
	for _, id := range missing {
		if !pagesFilling[src+":"+id] {
			pagesFilling[src+":"+id] = true
			todo = append(todo, id)
		}
	}
	if len(todo) > 0 {
		go fillPages(dir, src, todo)
	}
}

func fillPages(dir, src string, ids []string) {
	ctx, cancel := context.WithTimeout(context.Background(), pageLookupTimeout)
	defer cancel()
	found, err := fetchPages(ctx, src, ids)
	if err != nil {
		slog.Warn("extension: project pages", "source", src, "asked", len(ids), "found", len(found), "err", err)
	}
	pagesMu.Lock()
	defer pagesMu.Unlock()
	pages := readPages(dir)
	for _, id := range ids {
		if page := found[id]; page != "" {
			pages[src+":"+id] = page
		}
		delete(pagesFilling, src+":"+id)
	}
	_ = datadir.WriteJSONCompact(filepath.Join(dir, pagesCacheRel), pages)
}
