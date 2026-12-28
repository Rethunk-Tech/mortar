package queue

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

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
	f.s.d.InstallPackage = f.s.d.Install
	f.start()
	it := Item{Game: "vintage-story", Profile: "p1", Source: "vsmoddb"}
	f.s.queueRequired(t.Context(), it, p)
	// The known one goes on to its download; the unknown one fails alone.
	f.wait("both looked up", func(st State) bool {
		return len(st.Items) == 2 && st.Items[0].State == StateFailed && st.Items[1].URL != ""
	})
	p.Entries[0].Mods[0].Requires = []string{"gone"}
	f.s.queueRequired(t.Context(), it, p)
	if got := unknownAsked.Load(); got != 1 || len(f.s.State().Items) != 2 {
		t.Fatalf("unknown mod asked %d times, %d items", got, len(f.s.State().Items))
	}
}
