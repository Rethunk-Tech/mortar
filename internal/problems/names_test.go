package problems

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-smapiweb"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/testenv"
	"github.com/Rethunk-Tech/mortar/internal/testenv/modfixture"
	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"
)

func TestDependencyNamesUseTheNexusPage(t *testing.T) {
	m := fakeMeta{
		refs:  map[string][]smapiweb.Ref{"Pathoschild.ContentPatcher": {{Site: "GitHub", ID: 1}, {Site: "Nexus", ID: 1915}}},
		pages: map[int]smapiweb.Page{1915: {Name: "Content Patcher"}},
	}
	got := DependencyNames(t.Context(), m, []string{"smapi:Pathoschild.ContentPatcher", "No.Such"})
	if len(got) != 1 || got["smapi:Pathoschild.ContentPatcher"] != "Content Patcher" {
		t.Fatalf("names = %v", got)
	}
}

func BenchmarkDependencyNames(b *testing.B) {
	m := fakeMeta{refs: map[string][]smapiweb.Ref{}, pages: map[int]smapiweb.Page{}}
	ids := make([]string, 800)
	for i := range ids {
		local := fmt.Sprintf("Mod.N%d", i)
		ids[i] = "smapi:" + local
		m.refs[local] = []smapiweb.Ref{{Site: "Nexus", ID: i}}
		m.pages[i] = smapiweb.Page{Name: local}
	}
	b.ResetTimer()
	for b.Loop() {
		DependencyNames(b.Context(), m, ids)
	}
}

func benchmarkProfile(b *testing.B) (*Service, string) {
	b.Helper()
	testfs.DataHome(b)
	set, err := settings.Open()
	if err != nil {
		b.Fatal(err)
	}
	_, profiles := testenv.Stores(b)
	shape := modfixture.Real
	shape.FilesMedian, shape.FilesSpread = 1, 0
	shape.PatchesMedian, shape.PatchesSpread = 1, 0
	id := modfixture.Profile(b, profiles, shape)
	s := NewService(b.TempDir(), set, profiles, nil)
	s.meta = fakeMeta{}
	return s, id
}

func BenchmarkUpdates(b *testing.B) {
	s, id := benchmarkProfile(b)
	b.ResetTimer()
	for b.Loop() {
		if _, err := s.Updates(b.Context(), "stardew", id); err != nil {
			b.Fatal(err)
		}
	}
}

type slowMeta struct {
	fakeMeta
	inFlight, peak atomic.Int32
}

func (s *slowMeta) Page(ctx context.Context, id int) (smapiweb.Page, error) {
	n := s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	for p := s.peak.Load(); n > p && !s.peak.CompareAndSwap(p, n); p = s.peak.Load() {
	}
	time.Sleep(20 * time.Millisecond)
	return s.fakeMeta.Page(ctx, id)
}

func TestDependencyNamesLookUpInParallelWithinTheBound(t *testing.T) {
	m := &slowMeta{}
	m.refs, m.pages = map[string][]smapiweb.Ref{}, map[int]smapiweb.Page{}
	var ids []string
	for i := 1; i <= 24; i++ {
		id := fmt.Sprintf("smapi:Mod.N%d", i)
		ids = append(ids, id)
		m.refs[fmt.Sprintf("Mod.N%d", i)] = []smapiweb.Ref{{Site: "Nexus", ID: i}}
		m.pages[i] = smapiweb.Page{Name: fmt.Sprintf("Name %d", i)}
	}
	start := time.Now()
	got := DependencyNames(t.Context(), m, ids)
	if len(got) != 24 || got[ids[3]] != "Name 4" {
		t.Fatalf("names = %v", got)
	}
	if peak := m.peak.Load(); peak < 2 || peak > nameLookups {
		t.Fatalf("peak concurrency %d, want 2..%d", peak, nameLookups)
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("took %v: serial would be 480ms", d)
	}
}
