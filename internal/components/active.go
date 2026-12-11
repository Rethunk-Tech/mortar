package components

import (
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Rethunk-Tech/go-semverish"
)

// active is the client whose verified manifest the whole process reads the game catalog from; every service that
// loads one selects it, possibly at the same time.
var active atomic.Pointer[Client]

// Use selects the client whose manifest answers Active, Games, Game and GameByNexusDomain. Until one is selected, and while its
// manifest lists no games, the manifest compiled into Mortar answers.
func Use(c *Client) { active.Store(c) }

// Active is the selected client, or nil.
func Active() *Client { return active.Load() }

// Games is the game catalog in use: the selected manifest's, else the bundled one's. A game the selected manifest left
// out for a newer Mortar keeps its bundled entry, so it does not vanish (NeedsNewerMortar).
func Games() []GameInfo {
	if c := active.Load(); c != nil {
		if m := c.Manifest(); len(m.Games) > 0 {
			g := m.Games
			for _, id := range m.NeedsNewer {
				if b, ok := bundledGame(id); ok && !slices.ContainsFunc(g, func(x GameInfo) bool { return x.ID == id }) {
					g = append(slices.Clone(g), b)
				}
			}
			return withUserGames(g)
		}
	}
	m, err := BundledManifest()
	if err != nil {
		return withUserGames(nil)
	}
	return withUserGames(m.Games)
}

// NeedsNewerMortar reports whether the selected manifest has an entry for the game that only a newer Mortar can read.
func NeedsNewerMortar(id string) bool {
	c := active.Load()
	return c != nil && slices.Contains(c.Manifest().NeedsNewer, id)
}

// Authors are the author aliases in use: the selected manifest's, else the bundled one's.
func Authors() []AuthorAliases {
	if c := active.Load(); c != nil {
		if a := c.Manifest().Authors; len(a) > 0 {
			return a
		}
	}
	m, err := BundledManifest()
	if err != nil {
		return nil
	}
	return m.Authors
}

// GameBySource is the catalog game whose source has the given id and key.
func GameBySource(source, key string) (GameInfo, bool) {
	if key == "" {
		return GameInfo{}, false
	}
	all := Games()
	for i := range all {
		g := &all[i]
		if s, ok := g.Source(source); ok && s.Key == key {
			return *g, true
		}
	}
	return GameInfo{}, false
}

// Game is the catalog entry with id, from the selected manifest when it lists the game, else the bundled one for a
// game the manifest left out for a newer Mortar. A game the selected manifest dropped is not found.
func Game(id string) (GameInfo, bool) {
	var g GameInfo
	var ok bool
	if c := active.Load(); c != nil && len(c.Manifest().Games) > 0 {
		m := c.Manifest()
		if g, ok = m.game(id); !ok && slices.Contains(m.NeedsNewer, id) {
			g, ok = bundledGame(id)
		}
	} else {
		g, ok = bundledGame(id)
	}
	if !ok {
		return userGame(id)
	}
	return g, true
}

// HasComponent reports whether the catalog in use (else the bundled one) has the game's component of that name, which
// is what Mortar installs for a loader's companion.
func HasComponent(game, name string) bool {
	_, ok := ActiveComponent(game, name)
	return ok
}

// ActiveComponent returns the game's component by name from the active catalog, or from the bundled one before Load.
func ActiveComponent(game, name string) (Component, bool) {
	if c := active.Load(); c != nil {
		return c.Component(game, name)
	}
	m, err := BundledManifest()
	if err != nil {
		return Component{}, false
	}
	return findComponent(m.Components, game, name)
}

// splitCompanions names, per companion repo, its first release without the stream overlay, which moved into a mod of
// its own.
var splitCompanions = map[string]string{"mortar-bepinex-bridge": "0.7.0", "mortar-smapi-bridge": "0.3.0"}

// ServesOverlay reports a companion build from before that split: it binds the overlay port itself, so the overlay
// setting still applies to it and the overlay mod must never load beside it.
func ServesOverlay(c Component) bool {
	first, ok := splitCompanions[c.Source.Repo]
	if !ok {
		return false
	}
	order, ok := semverish.Compare(c.Version, first)
	return ok && order < 0
}

// GameByNexusDomain is the catalog game whose Nexus source key (the v1 URL segment) is domain; the browser extension
// names games by that domain.
func GameByNexusDomain(domain string) (GameInfo, bool) {
	all := Games()
	for i := range all {
		g := &all[i]
		if key := g.NexusDomain(); key != "" && strings.EqualFold(key, domain) {
			return *g, true
		}
	}
	return GameInfo{}, false
}
