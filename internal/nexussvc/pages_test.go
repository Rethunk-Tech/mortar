package nexussvc

import (
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-safefs/diskcache"
	"github.com/Rethunk-Tech/mortar/internal/meta"
)

func TestPeekDetailsDecodesAFileOnceWhileUnchanged(t *testing.T) {
	c := &meta.Client{CacheDir: t.TempDir()}
	ForgetDecoded()
	_ = diskcache.Put(c.Cache(), DetailsName("g", 7), Details{Category: "one"})
	before := memoDecodes.Load()
	for range 3 {
		if d, ok := PeekDetails(c, "g", 7); !ok || d.Category != "one" {
			t.Fatalf("got %+v ok=%v", d, ok)
		}
	}
	if n := memoDecodes.Load() - before; n != 1 {
		t.Fatalf("decoded %d times, want 1", n)
	}
	_ = diskcache.Put(c.Cache(), DetailsName("g", 7), Details{Category: "two, longer"})
	if d, _ := PeekDetails(c, "g", 7); d.Category != "two, longer" {
		t.Fatalf("a rewritten file served stale: %+v", d)
	}
}

func TestPeekDetailsPrefersTheNewerFetch(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	c := &meta.Client{CacheDir: t.TempDir(), Now: func() time.Time { return now }}
	_ = diskcache.Put(c.Cache(), DetailsName("g", 1), Details{Category: "old"})
	now = now.Add(time.Hour)
	_ = diskcache.Put(c.Cache(), PageName("g", 1), Details{Category: "new", Partial: true})
	if d, ok := PeekDetails(c, "g", 1); !ok || d.Category != "new" {
		t.Fatalf("got %+v ok=%v", d, ok)
	}
}
