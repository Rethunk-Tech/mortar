package queue

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

func TestMissingRequiredSkipsTheGameAndModsAlreadyThere(t *testing.T) {
	t.Parallel()
	p := profile.Profile{Entries: []profile.Entry{
		{Mods: []profile.Component{{ModID: "carryon", Requires: []string{"game", "vsimgui", "configlib"}}}},
		{Mods: []profile.Component{{ModID: "configlib", Requires: []string{"vsimgui"}}}},
	}}
	if got := missingRequired(p); !slices.Equal(got, []string{"vsimgui"}) {
		t.Fatalf("missing = %v", got)
	}
}

func TestAnUnknownRequiredModLeavesTheOthersQueued(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var unknownAsked atomic.Int32
	f.s.d.Direct = func(_ context.Context, _, id, _ string, _ components.GameSource) (DirectFile, error) {
		if id == "gone" {
			unknownAsked.Add(1)
			return DirectFile{}, usererr.New(usererr.NotFound, "no such mod")
		}
		return DirectFile{ID: id, Version: "1.0.0", URL: "https://cdn/x.zip", FileName: "x.zip"}, nil
	}
	p := profile.Profile{Entries: []profile.Entry{{Mods: []profile.Component{{ModID: "a", Requires: []string{"gone", "lib"}}}}}}
	it := Item{Game: "vintage-story", Profile: "p1", Source: "vsmoddb"}
	f.s.queueRequired(t.Context(), it, p)
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.s.mu.Lock()
		n := len(f.s.items)
		f.s.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the known required mod was not queued")
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.Entries[0].Mods[0].Requires = []string{"gone"}
	f.s.queueRequired(t.Context(), it, p)
	time.Sleep(20 * time.Millisecond)
	if got := unknownAsked.Load(); got != 1 {
		t.Fatalf("unknown mod asked %d times", got)
	}
}
