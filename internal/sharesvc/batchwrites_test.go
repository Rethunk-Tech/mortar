package sharesvc

import (
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/profile"
)

func TestStoredModsAndTheirMarksAreEachOneProfileWrite(t *testing.T) {
	s, _ := newService(t, true)
	store := s.d.Profiles
	from, err := store.Create("stardew", "From")
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"A.One", "A.Two"} {
		if _, err := store.InstallSource(t.Context(), "stardew", from.ID, modZip(t, id), profile.Source{Kind: profile.KindNexus, ModID: i + 1, FileID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	from, err = store.Get("stardew", from.ID)
	if err != nil {
		t.Fatal(err)
	}
	to, err := store.Create("stardew", "To")
	if err != nil {
		t.Fatal(err)
	}
	var items []profile.NewEntry
	marks := map[string]profile.EntryMarks{}
	for _, e := range from.Entries {
		items = append(items, profile.NewEntry{Key: e.Key, Source: e.Source})
		marks[e.Key] = profile.EntryMarks{Pin: true, SetNote: true, Note: "keep"}
	}
	events := func() int {
		h, err := store.History("stardew", to.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(h)
	}
	before := events()
	got, err := store.AddEntries("stardew", to.ID, items)
	if err != nil || len(got.Entries) != 2 || events() != before+1 {
		t.Fatalf("add: %d entries, %d events, %v", len(got.Entries), events()-before, err)
	}
	before = events()
	got, err = store.SetEntryMarks("stardew", to.ID, marks)
	if err != nil || !got.Entries[0].Pinned || got.Entries[1].Note != "keep" || events() > before+1 {
		t.Fatalf("marks: %+v, %d events, %v", got.Entries, events()-before, err)
	}
}
