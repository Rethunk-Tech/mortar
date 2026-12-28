package problems

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/go-safefs/diskcache"
	"github.com/Rethunk-Tech/mortar/internal/framework"
	"github.com/Rethunk-Tech/mortar/internal/meta"
	"github.com/Rethunk-Tech/mortar/internal/nexussvc"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source"
)

const nexusSiteName = "Nexus Mods"

// sourceFlagged turns the sites' own flags on installed mods into Broken rows that name the site: Nexus's page status
// from the pages Mortar already holds, the archived, abandoned or deleted flags Modrinth, CurseForge and GitHub
// publish, and the Thunderstore packages the community's index no longer lists, asked for in one cached batch per site.
//
// failed reports a site that could not answer, so the result is retried soon.
func (s *Service) sourceFlagged(ctx context.Context, gameID, domain string, enabled []framework.Mod) (out []Broken, failed bool) {
	cl := &meta.Client{CacheDir: filepath.Join(s.home, "cache")}
	out = nexusFlagged(cl, domain, enabled)
	for _, kind := range []string{profile.KindModrinth, profile.KindCurseForge, profile.KindGitHub, profile.KindThunderstore} {
		entry, ok := source.Get(kind)
		checker, can := entry.Source.(source.StandingChecker)
		if ok && can && source.Unavailable(entry.Source) == "" {
			rows, bad := s.siteFlagged(ctx, cl, gameID, kind, entry.Source.Name(), checker, enabled)
			out, failed = append(out, rows...), failed || bad
		}
	}
	return out, failed
}

// nexusFlagged reads the status of each Nexus mod's page from the cache, never fetching: a page that is not published
// has no download to offer.
func nexusFlagged(cl *meta.Client, domain string, enabled []framework.Mod) []Broken {
	var out []Broken
	for _, im := range enabled {
		pageID, _, ok := nexusFile(im.Key)
		if !ok {
			continue
		}
		d, ok := nexussvc.PeekDetails(cl, domain, pageID)
		if !ok {
			continue
		}
		if state := nexusState(d.Page.Status, d.Page.Available); state != "" {
			out = append(out, flagRow(im, nexusSiteName, source.Standing{State: state}))
		}
	}
	return out
}

// nexusState words a Nexus page status other than published; a page with no status counts as published unless it
// says it is unavailable.
func nexusState(status string, available bool) string {
	switch status {
	case "published":
		return ""
	case "removed", "wastebinned":
		return "removed"
	case "hidden":
		return "hidden"
	case "under_moderation":
		return "moderated"
	case "not_published":
		return "unpublished"
	case "":
		if !available {
			return "unpublished"
		}
	}
	return ""
}

func (s *Service) siteFlagged(ctx context.Context, cl *meta.Client, gameID, kind, site string, checker source.StandingChecker, enabled []framework.Mod) (out []Broken, failed bool) {
	byID := map[string][]framework.Mod{}
	for _, im := range enabled {
		if im.SourceKind != kind {
			continue
		}
		id := im.SourceName
		switch kind {
		case profile.KindGitHub:
			id = im.SourceRepo
		case profile.KindThunderstore:
			// The index is per community, so the checker is told which one.
			if key := thunderstoreKey(gameID); key != "" && id != "" {
				id = key + "/" + id
			} else {
				id = ""
			}
		}
		if id != "" {
			byID[id] = append(byID[id], im)
		}
	}
	if len(byID) == 0 {
		return nil, false
	}
	ids := slices.Sorted(maps.Keys(byID))
	var flags map[string]source.Standing
	if kind == profile.KindGitHub {
		flags, failed = s.repoStandings(ctx, cl, checker, ids)
	} else {
		var err error
		if flags, err = s.cachedStandings(ctx, cl, kind, checker, ids); err != nil {
			slog.Warn("problems: site flags", "source", kind, "err", err)
			return nil, true
		}
	}
	for _, id := range ids {
		if st, hit := flags[id]; hit {
			for _, im := range byID[id] {
				out = append(out, flagRow(im, site, st))
			}
		}
	}
	return out, failed
}

// cachedStandings is the checker's answer for the set of ids, kept on disk.
func (s *Service) cachedStandings(ctx context.Context, cl *meta.Client, kind string, checker source.StandingChecker, ids []string) (map[string]source.Standing, error) {
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return diskcache.Cached(cl.Cache(), meta.StandingPrefix+kind+"-"+hex.EncodeToString(sum[:8])+".json", standingTTL, func() (map[string]source.Standing, error) {
		if s.Throttle != nil {
			release, err := s.Throttle(ctx, kind)
			if err != nil {
				return nil, err
			}
			defer release()
		}
		return checker.Standings(ctx, "", ids)
	})
}

// repoBudget is how many GitHub repositories are asked after in an hour: GitHub has no batch read and allows sixty
// anonymous calls an hour, which updates and installs share.
const repoBudget = 20

var errRepoLater = errors.New("left for a later hour")

// takeRepoAsk spends one of the hour's repository lookups, and reports false when none is left.
func (s *Service) takeRepoAsk() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.repoSince) >= time.Hour {
		s.repoSince, s.repoAsked = time.Now(), 0
	}
	if s.repoAsked >= repoBudget {
		return false
	}
	s.repoAsked++
	return true
}

// repoStandings keeps each repository's answer on its own, so each hour asks about the next repoBudget not yet
// known. failed reports a lookup that did not answer; a repository only left for later is not one.
func (s *Service) repoStandings(ctx context.Context, cl *meta.Client, checker source.StandingChecker, ids []string) (map[string]source.Standing, bool) {
	out := map[string]source.Standing{}
	stop, failed := false, false
	for _, id := range ids {
		got, err := diskcache.Cached(cl.Cache(), meta.StandingPrefix+"repo-"+repoHash(id), standingTTL, func() (map[string]source.Standing, error) {
			if stop || !s.takeRepoAsk() {
				return nil, errRepoLater
			}
			if s.Throttle != nil {
				release, err := s.Throttle(ctx, profile.KindGitHub)
				if err != nil {
					return nil, err
				}
				defer release()
			}
			got, err := checker.Standings(ctx, "", []string{id})
			if err != nil {
				slog.Warn("problems: site flags", "source", profile.KindGitHub, "repo", id, "err", err)
				stop = true
			}
			return got, err
		})
		failed = failed || (err != nil && !errors.Is(err, errRepoLater))
		maps.Copy(out, got)
	}
	return out, failed
}

func repoHash(repo string) string {
	sum := sha256.Sum256([]byte(repo))
	return hex.EncodeToString(sum[:8]) + ".json"
}

func flagRow(im framework.Mod, site string, st source.Standing) Broken {
	return Broken{
		Key: im.Key, ID: im.ModID(), Name: im.Name, Status: st.State, Source: site,
		Summary: standingSummary(site, st),
	}
}

// standingSummary is the sentence a flag reads as, naming the site that raised it.
func standingSummary(site string, st source.Standing) string {
	if st.Reason != "" {
		return fmt.Sprintf("%s: %s", site, st.Reason)
	}
	switch st.State {
	case "archived":
		return site + " marks this project archived, so it is no longer updated."
	case "abandoned":
		return site + " marks this mod abandoned."
	case "inactive":
		return site + " marks this mod inactive."
	case "removed":
		return site + " has removed this mod."
	case "hidden":
		return site + " has hidden this mod's page."
	case "moderated":
		return site + " has this mod under moderation."
	case "unpublished":
		return site + " no longer publishes this mod."
	default:
		return site + " says this mod is no longer available."
	}
}
