// Package nexussvc exposes the Nexus Mods account to the frontend: the key goes to the OS keyring, and only the
// account's display fields go to settings.
package nexussvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/Rethunk-Tech/go-nexusmods"

	gh "github.com/Rethunk-Tech/go-github"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/github"
	"github.com/Rethunk-Tech/mortar/internal/winhost"

	"github.com/Rethunk-Tech/go-nexusmods/sso"
	"github.com/Rethunk-Tech/mortar/internal/meta"
	"github.com/Rethunk-Tech/mortar/internal/nexus"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/secret"
	"github.com/Rethunk-Tech/mortar/internal/settings"
)

// ChangedEvent is emitted with the new Account after a sign-in or sign-out.
const ChangedEvent = "nexus:changed"

// Account is the signed-in Nexus account and the rate-limit budget last seen.
type Account struct {
	SignedIn bool             `json:"signedIn"`
	Name     string           `json:"name"`
	Premium  bool             `json:"premium"`
	Limits   nexusmods.Limits `json:"limits"`
}

// UntrackAllResult reports the progress of a bulk untrack operation.
type UntrackAllResult struct {
	Untracked       int  `json:"untracked"`
	Remaining       int  `json:"remaining"`
	StoppedForLimit bool `json:"stoppedForLimit"`
}

// Service signs in and out of Nexus Mods.
type Service struct {
	store   *settings.Store
	client  *nexusmods.Client
	meta    *meta.Client
	seen    *nexus.SeenStore
	prompts *promptStore
	// trackedPath is where the signed-in user's tracked list is kept between runs; empty keeps it in memory only.
	trackedPath string
	refreshing  atomic.Bool
	// App is set after application.New so sign-in and sign-out can emit events.
	App winhost.Host
	// Profiles is the app's profile store, read when untracking only the mods no profile uses.
	Profiles *profile.Store
	// GitHub serves release notes for updates that come from GitHub.
	GitHub *github.Client
	// Throttle waits for a turn on a source's limit; nil asks at once.
	Throttle func(ctx context.Context, source string) (func(), error)

	oauth sso.OAuth
	run   ssoRun
}

// NewService keeps mod page details in m's cache.
func NewService(store *settings.Store, client *nexusmods.Client, m *meta.Client) *Service {
	s := &Service{store: store, client: client, meta: m, oauth: oauthConfig()}
	client.SetLimitsHook(func(lim nexusmods.Limits) {
		if s.App != nil {
			a := s.Account()
			a.Limits = lim
			s.App.Emit(ChangedEvent, a)
		}
	})
	return s
}

// Limits is the budget from the last Nexus response; it does not call the API.
func (s *Service) Limits() nexusmods.Limits {
	return s.client.Limits()
}

// Account describes the current sign-in.
func (s *Service) Account() Account {
	cur := s.store.Get()
	// An account whose grant is gone from the keyring gets only "sign in" refusals, so it reads as signed out. A keyring
	// that cannot be read is no proof the grant is gone, and keeps the account.
	_, err := tokenStore.Load()
	signedIn := cur.NexusUserID != 0 && !errors.Is(err, sso.ErrNoTokens)
	return Account{SignedIn: signedIn, Name: cur.NexusName, Premium: cur.NexusPremium, Limits: s.client.Limits()}
}

// GitHubLoggedIn reports whether the user's `gh` login is in use for GitHub requests. It is read-only: Mortar has no
// GitHub sign-in of its own.
func (s *Service) GitHubLoggedIn(ctx context.Context) bool {
	return github.DefaultAuth.LoggedIn(ctx)
}

// KeysUnencrypted reports whether account keys sit in a plain file because no keyring is reachable.
func (s *Service) KeysUnencrypted() bool {
	return secret.Plaintext()
}

// GitHubRate is the quota GitHub last reported; Known is false until a request has been made.
func (s *Service) GitHubRate() github.Rate {
	return gh.CurrentRate()
}

// SignOut deletes the grant and forgets the account.
func (s *Service) SignOut() (Account, error) {
	if err := forgetOAuth(); err != nil {
		return Account{}, err
	}
	s.forgetTracked()
	s.client.ForgetTracked()
	return s.update(func(v *settings.Settings) { v.NexusUserID, v.NexusName, v.NexusPremium = 0, "", false })
}

func (s *Service) update(fn func(*settings.Settings)) (Account, error) {
	if _, err := s.store.Update(fn); err != nil {
		return Account{}, err
	}
	acct := s.Account()
	if s.App != nil {
		s.App.Emit(ChangedEvent, acct)
	}
	return acct, nil
}

// ModName is the title of a game's mod page on Nexus, for showing what a download link is for.
func (s *Service) ModName(ctx context.Context, gameID string, modID int) (string, error) {
	t, c, err := s.titled(gameID)
	if err != nil {
		return "", err
	}
	m, err := nexus.CachedMod(ctx, c, s.meta.Cache(), t, modID)
	return m.Name, nexus.Worded(err)
}

func (s *Service) keyed() (*nexusmods.Client, error) {
	return Authed(s.store, s.client)
}

// titled resolves the game's Nexus title and the signed-in client together.
func (s *Service) titled(gameID string) (nexusmods.Title, *nexusmods.Client, error) {
	t, err := game.NexusTitle(gameID)
	if err != nil {
		return nexusmods.Title{}, nil, err
	}
	c, err := s.keyed()
	return t, c, err
}

// Endorse records the signed-in user's endorsement of modID at version.
func (s *Service) Endorse(ctx context.Context, gameID string, modID int, version string) (string, error) {
	return s.setEndorsement(ctx, gameID, modID, version, (*nexusmods.Client).Endorse)
}

// setEndorsement runs one of the client's endorse-status calls for the signed-in user.
func (s *Service) setEndorsement(ctx context.Context, gameID string, modID int, version string, call func(*nexusmods.Client, context.Context, nexusmods.Title, int, string) (nexusmods.EndorseStatus, error)) (string, error) {
	t, c, err := s.titled(gameID)
	if err != nil {
		return "", err
	}
	status, err := call(c, ctx, t, modID, version)
	return string(status), nexus.Worded(err)
}

// EndorsementOf is the signed-in user's current endorse_status for modID, read live because the mod page the window
// holds is cached; empty when Nexus omits it.
func (s *Service) EndorsementOf(ctx context.Context, gameID string, modID int) (string, error) {
	t, c, err := s.titled(gameID)
	if err != nil {
		return "", err
	}
	p, err := c.Page(ctx, t, modID)
	return p.Endorsement, nexus.Worded(err)
}

// Abstain withdraws the signed-in user's endorsement of modID at version.
func (s *Service) Abstain(ctx context.Context, gameID string, modID int, version string) (string, error) {
	return s.setEndorsement(ctx, gameID, modID, version, (*nexusmods.Client).Abstain)
}

// TrackedMods is the signed-in user's tracked list (briefly cached in the Nexus client).
func (s *Service) TrackedMods(ctx context.Context) ([]nexusmods.TrackedMod, error) {
	c, err := s.keyed()
	if err != nil {
		return nil, err
	}
	mods, err := c.TrackedMods(ctx)
	return mods, nexus.Worded(err)
}

// trackedFor returns the signed-in user's tracked Nexus mod ids for a Mortar game.
func (s *Service) trackedFor(ctx context.Context, gameID string) ([]int, error) {
	t, err := game.NexusTitle(gameID)
	if err != nil {
		return nil, err
	}
	mods, err := s.TrackedMods(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, mod := range mods {
		if strings.EqualFold(mod.DomainName, t.Domain) {
			ids = append(ids, mod.ModID)
		}
	}
	return ids, nil
}

// TrackedCount returns how many of a Mortar game's mods the user tracks on Nexus; signed out, that is none.
func (s *Service) TrackedCount(ctx context.Context, gameID string) (int, error) {
	ids, err := s.trackedFor(ctx, gameID)
	if errors.Is(err, ErrSignedOut) {
		return 0, nil
	}
	return len(ids), err
}

// UntrackAll removes a game's tracked mods, optionally retaining mods used by any profile.
func (s *Service) UntrackAll(ctx context.Context, gameID string, onlyNotInProfiles bool) (UntrackAllResult, error) {
	targets, err := s.trackedFor(ctx, gameID)
	if err != nil {
		return UntrackAllResult{}, err
	}
	if onlyNotInProfiles {
		used, err := s.profileModIDs(gameID)
		if err != nil {
			return UntrackAllResult{}, err
		}
		filtered := targets[:0]
		for _, modID := range targets {
			if !used[modID] {
				filtered = append(filtered, modID)
			}
		}
		targets = filtered
	}
	result := UntrackAllResult{Remaining: len(targets)}
	for i, modID := range targets {
		limits := s.client.Limits()
		if limits.Known && (limits.Daily.Remaining <= nexusmods.LimitFloor || limits.Hourly.Remaining <= nexusmods.LimitFloor) {
			result.StoppedForLimit = true
			break
		}
		if err := s.Untrack(ctx, gameID, modID); err != nil {
			if _, ok := errors.AsType[*nexus.RateLimitError](err); ok {
				result.StoppedForLimit = true
				break
			}
			return result, err
		}
		result.Untracked++
		result.Remaining = len(targets) - i - 1
	}
	return result, nil
}

func (s *Service) profileModIDs(gameID string) (map[int]bool, error) {
	// Without the store every tracked mod would look unused; refuse rather than untrack mods profiles hold.
	if s.Profiles == nil {
		return nil, errors.New("profiles are unavailable")
	}
	profiles, err := s.Profiles.List(gameID)
	if err != nil {
		return nil, err
	}
	used := map[int]bool{}
	for _, p := range profiles {
		if p.Error != "" {
			return nil, fmt.Errorf("profile %q could not be read, so its mods may be in use: %s", p.ID, p.Error)
		}
		for _, entry := range p.Entries {
			if entry.Source.ModID > 0 {
				used[entry.Source.ModID] = true
			}
		}
	}
	return used, nil
}

// Track starts tracking modID for the signed-in user.
func (s *Service) Track(ctx context.Context, gameID string, modID int) error {
	t, c, err := s.titled(gameID)
	if err != nil {
		return err
	}
	s.forgetTracked()
	return nexus.Worded(c.Track(ctx, t, modID))
}

// Untrack stops tracking modID for the signed-in user.
func (s *Service) Untrack(ctx context.Context, gameID string, modID int) error {
	t, c, err := s.titled(gameID)
	if err != nil {
		return err
	}
	s.forgetTracked()
	return nexus.Worded(c.Untrack(ctx, t, modID))
}
