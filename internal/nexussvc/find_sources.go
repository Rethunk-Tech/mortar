package nexussvc

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/go-smapiweb"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/usererr"

	"github.com/Rethunk-Tech/go-semverish"
)

// pageFetches bounds the dataset pages read at once while telling candidate pages apart.
const pageFetches = 8

// FoundSources is the profile after FindSources, with how many entries got a Nexus page or file and how many
// source-less ones were left as they were.
type FoundSources struct {
	Profile profile.Profile `json:"profile"`
	Found   int             `json:"found"`
	Left    int             `json:"left"`
}

// FindSources gives each entry of the profile that has no source the page that publishes its mods on a site the game
// has a matcher for (game.FindSourceSites), so mods copied in from a folder or another manager get their page and
// update checks back.
func (s *Service) FindSources(ctx context.Context, gameID, profileID string) (FoundSources, error) {
	if s.Profiles == nil {
		return FoundSources{}, errors.New("profiles are unavailable")
	}
	p, err := s.Profiles.Get(gameID, profileID)
	if err != nil {
		return FoundSources{}, err
	}
	info, _ := components.Game(gameID)
	sites := game.FindSourceSites(info)
	out := FoundSources{Profile: p}
	if slices.Contains(sites, "nexus") {
		if out, err = s.findNexus(ctx, gameID, profileID, p); err != nil {
			return FoundSources{}, err
		}
	}
	more, err := s.findOnSites(ctx, gameID, profileID, out.Profile, sites)
	if err != nil {
		return FoundSources{}, err
	}
	out.Profile, out.Found, out.Left = more.Profile, out.Found+more.Found, more.Left+out.Left
	return out, nil
}

// findNexus gives each source-less entry the Nexus page that publishes its mods, and each entry on a Nexus page with
// no file recorded the file it was installed from, which a share needs. Where the mod dataset lists several pages for
// an entry (reuploads, translations), the page is taken only when the installed version and the author single one out.
func (s *Service) findNexus(ctx context.Context, gameID, profileID string, p profile.Profile) (FoundSources, error) {
	index, err := s.meta.Index(ctx)
	if err != nil {
		return FoundSources{}, err
	}
	candidates := map[string][]int{}
	var unsure []int
	left := 0
	for _, e := range p.Entries {
		if !e.Source.Unsourced() && !e.Source.NoRelease() {
			continue
		}
		ids := candidatePages(e.Mods, index)
		if len(ids) == 0 {
			left++
			continue
		}
		candidates[e.Key] = ids
		if len(ids) > 1 {
			unsure = append(unsure, ids...)
		}
	}
	listed := s.datasetPages(ctx, unsure)
	pages := map[string]int{}
	for _, e := range p.Entries {
		ids := candidates[e.Key]
		if len(ids) > 1 {
			ids = narrowPages(e.Mods, ids, listed)
		}
		switch {
		case len(ids) == 1:
			pages[e.Key] = ids[0]
		case len(ids) > 1:
			left++
		case e.Source.Kind == profile.KindNexus && e.Source.ModID > 0 && e.Source.FileID == 0 && !e.IsOverlay():
			pages[e.Key] = e.Source.ModID
		}
	}
	files := s.installedFiles(ctx, gameID, p.Entries, pages)
	found := map[string]profile.NexusFile{}
	for _, e := range p.Entries {
		id, ok := pages[e.Key]
		if !ok {
			continue
		}
		f := profile.NexusFile{ModID: id, FileID: files[e.Key]}
		if e.Source.Unsourced() || f.FileID > 0 {
			found[e.Key] = f
		}
	}
	if len(found) > 0 {
		if p, err = s.Profiles.SetNexusFiles(gameID, profileID, found); err != nil {
			return FoundSources{}, err
		}
	}
	return FoundSources{Profile: p, Found: len(found), Left: left}, nil
}

// SetNexusPage records the Nexus page the player pasted the address of as the source of one entry, with the file
// the address names (file_id) or, failing that, the one the mod dataset matches to what is installed.
func (s *Service) SetNexusPage(ctx context.Context, gameID, profileID, key, link string) (profile.Profile, error) {
	if s.Profiles == nil {
		return profile.Profile{}, errors.New("profiles are unavailable")
	}
	domain, modID, ok := nexusmods.ParseModURL(link)
	if !ok {
		return profile.Profile{}, usererr.Wrap(usererr.Invalid, errors.New("that is not the address of a Nexus mod page"))
	}
	info, _ := components.Game(gameID)
	if !strings.EqualFold(info.NexusDomain(), domain) {
		return profile.Profile{}, usererr.Wrap(usererr.OtherGame, errors.New("that Nexus page is for another game"))
	}
	fileID := 0
	if u, err := url.Parse(strings.TrimSpace(link)); err == nil {
		fileID, _ = strconv.Atoi(u.Query().Get("file_id"))
	}
	if fileID <= 0 {
		fileID = 0
	}
	if fileID == 0 && info.HasMetadata(components.MetaStardewDataset) {
		p, err := s.Profiles.Get(gameID, profileID)
		if err != nil {
			return profile.Profile{}, err
		}
		if i := profile.EntryIndex(p.Entries, key); i >= 0 {
			// A page the dataset does not list leaves the file unknown.
			if page, err := s.meta.Page(ctx, modID); err == nil {
				fileID = installedFile(p.Entries[i].Mods, page)
			}
		}
	}
	return s.Profiles.SetNexusFile(gameID, profileID, key, profile.NexusFile{ModID: modID, FileID: fileID})
}

// installedFile is the page's file whose mods are the listed ones at their installed versions, or 0 when no file
// or several fit equally. A file that holds a listed mod at another version is not it; of the rest, the one holding
// the most listed mods wins, then the one holding the fewest others.
func installedFile(mods []profile.Component, p smapiweb.Page) int {
	best, bestHeld, bestOthers, tied := 0, 0, 0, false
	for _, f := range p.Downloads {
		held, differs := 0, false
		for _, published := range f.Mods {
			i := slices.IndexFunc(mods, func(m profile.Component) bool {
				return mod.Equal(m.ID, mod.SMAPI(published.UniqueID))
			})
			if i < 0 {
				continue
			}
			if !semverish.Equal(mods[i].Version, published.Version) {
				differs = true
				break
			}
			held++
		}
		if differs || held == 0 {
			continue
		}
		others := len(f.Mods) - held
		switch {
		case held > bestHeld || (held == bestHeld && others < bestOthers):
			best, bestHeld, bestOthers, tied = int(f.ID), held, others, false
		case held == bestHeld && others == bestOthers:
			tied = true
		}
	}
	if tied {
		return 0
	}
	return best
}

// installedFiles is the file each entry was installed from on its page, 0 when it cannot be told: the dataset's, which
// knows the mods inside each file, else the one Nexus lists at the installed version.
func (s *Service) installedFiles(ctx context.Context, gameID string, entries []profile.Entry, pages map[string]int) map[string]int {
	listed := s.datasetPages(ctx, slices.Collect(maps.Values(pages)))
	files := map[string]int{}
	var unlisted []int
	for _, e := range entries {
		id, ok := pages[e.Key]
		if !ok {
			continue
		}
		if files[e.Key] = installedFile(e.Mods, listed[id]); files[e.Key] == 0 {
			unlisted = append(unlisted, id)
		}
	}
	published := s.publishedFiles(ctx, gameID, unlisted)
	for _, e := range entries {
		if id, ok := pages[e.Key]; ok && files[e.Key] == 0 {
			files[e.Key] = versionFile(e.Mods, published[id])
		}
	}
	return files
}

// publishedFiles is Nexus's own file list of each page, which has the uploads the dataset has not read yet and needs no
// sign-in. Pages it cannot read are left out.
func (s *Service) publishedFiles(ctx context.Context, gameID string, ids []int) map[int][]nexusmods.BatchFile {
	title, err := game.NexusTitle(gameID)
	if err != nil || len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	files, err := s.client.FilesOf(ctx, title, slices.Compact(ids))
	if err != nil {
		slog.Warn("find sources: Nexus file lists", "err", err)
	}
	return files
}

// versionFile is the one file published at an installed mod's version, or 0. Of several, the only main file is it;
// names do not settle it, since a page's variants often share the mod's name.
func versionFile(mods []profile.Component, files []nexusmods.BatchFile) int {
	var same []nexusmods.BatchFile
	for _, f := range files {
		if f.Category != "REMOVED" && slices.ContainsFunc(mods, func(m profile.Component) bool { return sameVersion(m.Version, f.Version) }) {
			same = append(same, f)
		}
	}
	for _, fits := range []func(nexusmods.BatchFile) bool{
		func(nexusmods.BatchFile) bool { return true },
		func(f nexusmods.BatchFile) bool { return f.Category == "MAIN" },
	} {
		only := slices.DeleteFunc(slices.Clone(same), func(f nexusmods.BatchFile) bool { return !fits(f) })
		if len(only) == 1 {
			return only[0].FileID
		}
	}
	return 0
}

// sameVersion also takes a Nexus file's "1" for a manifest's "1.0.0".
func sameVersion(installed, published string) bool {
	short := func(v string) string {
		v = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "v")
		for strings.HasSuffix(v, ".0") {
			v = strings.TrimSuffix(v, ".0")
		}
		return v
	}
	return semverish.Equal(installed, published) || (short(installed) != "" && short(installed) == short(published))
}

// datasetPages reads the dataset's record of each page; one that cannot be read is left out.
func (s *Service) datasetPages(ctx context.Context, ids []int) map[int]smapiweb.Page {
	slices.Sort(ids)
	ids = slices.Compact(ids)
	out := make(map[int]smapiweb.Page, len(ids))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, pageFetches)
	for _, id := range ids {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			page, err := s.meta.Page(ctx, id)
			if err != nil {
				return
			}
			mu.Lock()
			out[id] = page
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// candidatePages are the Nexus pages that publish every listed mod the index knows, lowest id first.
func candidatePages(mods []profile.Component, index map[string][]smapiweb.Ref) []int {
	var pages []int
	known := false
	for _, m := range mods {
		if m.ID.Format() != mod.FormatSMAPI {
			continue
		}
		var own []int
		for _, r := range index[strings.ToLower(m.ID.Local())] {
			if strings.EqualFold(r.Site, "nexus") {
				own = append(own, r.ID)
			}
		}
		if len(own) == 0 {
			continue
		}
		if !known {
			pages, known = own, true
			continue
		}
		pages = slices.DeleteFunc(pages, func(id int) bool { return !slices.Contains(own, id) })
	}
	slices.Sort(pages)
	return pages
}

// narrowPages keeps the candidates that publish one of the mods at its installed version, then those by an author
// of one; a test no candidate passes is skipped. It returns ids unchanged when a candidate's page was not read,
// since the page left out could be the right one.
func narrowPages(mods []profile.Component, ids []int, listed map[int]smapiweb.Page) []int {
	for _, id := range ids {
		if _, ok := listed[id]; !ok {
			return ids
		}
	}
	for _, passes := range []func(smapiweb.Page) bool{
		func(p smapiweb.Page) bool { return publishesInstalled(p, mods) },
		func(p smapiweb.Page) bool { return writtenBy(p, mods) },
	} {
		var kept []int
		for _, id := range ids {
			if passes(listed[id]) {
				kept = append(kept, id)
			}
		}
		if len(kept) > 0 {
			ids = kept
		}
	}
	return ids
}

func publishesInstalled(p smapiweb.Page, mods []profile.Component) bool {
	for _, f := range p.Downloads {
		for _, published := range f.Mods {
			if slices.ContainsFunc(mods, func(m profile.Component) bool {
				return mod.Equal(m.ID, mod.SMAPI(published.UniqueID)) && semverish.Equal(m.Version, published.Version)
			}) {
				return true
			}
		}
	}
	return false
}

// writtenBy matches names loosely, since a manifest's author is free text ("A, B (original author)") and a page's
// is an account name.
func writtenBy(p smapiweb.Page, mods []profile.Component) bool {
	page := mod.LooseName(p.Author)
	if page == "" {
		return false
	}
	return slices.ContainsFunc(mods, func(m profile.Component) bool {
		author := mod.LooseName(m.Author)
		return author != "" && (strings.Contains(author, page) || strings.Contains(page, author))
	})
}
