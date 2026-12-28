package queue

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/github"
)

// sourceLimit is a source's politeness: at most cap checks and cap downloads at once, so a long transfer never keeps
// a check waiting, and the starts of both paced by one token bucket. Nexus has
// its own headers (the queue's rate-limit pause), so it has none.
type sourceLimit struct {
	checks    chan struct{}
	downloads chan struct{}
	mu        sync.Mutex
	tokens    float64
	burst     float64
	perSec    float64
	last      time.Time
}

func newSourceLimit(concurrent int, burst, perSec float64, now time.Time) *sourceLimit {
	return &sourceLimit{checks: make(chan struct{}, concurrent), downloads: make(chan struct{}, concurrent), tokens: burst, burst: burst, perSec: perSec, last: now}
}

// take reports how long to wait before a start may happen; zero means a token was taken.
func (l *sourceLimit) take(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tokens = min(l.burst, l.tokens+now.Sub(l.last).Seconds()*l.perSec)
	l.last = now
	if l.tokens >= 1 {
		l.tokens--
		return 0
	}
	return time.Duration((1 - l.tokens) / l.perSec * float64(time.Second))
}

func (l *sourceLimit) acquire(ctx context.Context, sem chan struct{}, now func() time.Time) (func(), error) {
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-sem }
	for {
		wait := l.take(now())
		if wait == 0 {
			return release, nil
		}
		select {
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// limitFor creates a source's limit on first use. GitHub allows far more to a logged-in gh user than to an
// anonymous address, so its limit is sized by the login seen then.
func (s *Service) limitFor(ctx context.Context, source string) *sourceLimit {
	s.mu.Lock()
	l := s.limits[source]
	s.mu.Unlock()
	if l != nil {
		return l
	}
	loggedIn := source == "github" && github.DefaultAuth.LoggedIn(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.limits[source]; l != nil {
		return l
	}
	now := s.d.Now()
	switch {
	case source == "modrinth":
		// Modrinth allows 300 requests a minute per address.
		l = newSourceLimit(4, 10, 5, now)
	case source == "curseforge":
		// CurseForge publishes no request quota for its API key; this keeps one Mortar to a few calls a second.
		l = newSourceLimit(3, 5, 3, now)
	case source == "modio":
		// mod.io allows a signed-in player 120 requests a minute.
		l = newSourceLimit(3, 5, 1.5, now)
	case source == "vsmoddb":
		// The Vintage Story Mod DB publishes no quota; an update check asks it once per installed mod.
		l = newSourceLimit(3, 5, 3, now)
	case source == "paradox":
		// Paradox Mods publishes no quota; an update check asks it once per installed mod.
		l = newSourceLimit(3, 5, 3, now)
	case source == "thunderstore":
		// Package downloads redirect to Thunderstore's CDN, which mod managers fetch in parallel; the anonymous-GitHub
		// pace below (one start a second) would leave a batch waiting on the pacer rather than the network.
		l = newSourceLimit(4, 10, 5, now)
	case loggedIn:
		l = newSourceLimit(6, 10, 5, now)
	default:
		l = newSourceLimit(2, 2, 1, now)
	}
	if s.limits == nil {
		s.limits = map[string]*sourceLimit{}
	}
	s.limits[source] = l
	return l
}

// SourceSlot waits for a turn to ask the source something; the returned func ends it.
func (s *Service) SourceSlot(ctx context.Context, source string) (func(), error) {
	l := s.limitFor(ctx, source)
	return l.acquire(ctx, l.checks, s.d.Now)
}

// sourceSlot holds a fetch to its source's limit; the returned func frees it.
func (s *Service) sourceSlot(ctx context.Context, it Item) (func(), error) {
	var source string
	switch {
	case it.Package != "":
		source = cmp.Or(it.Source, "thunderstore")
	case it.Repo != "":
		source = "github"
	default:
		return func() {}, nil
	}
	l := s.limitFor(ctx, source)
	return l.acquire(ctx, l.downloads, s.d.Now)
}
