package sharesvc

import (
	"context"
	"slices"
	"testing"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/queue"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/source"
)

func TestSubstituteMatchesVersionsAsNexusChooseFileDoes(t *testing.T) {
	files := []nexusmods.File{nf(1, "1.0", categoryMain, false), nf(2, "2.0", categoryMain, true)}
	if f := substitute(files, "1.0.0"); f == nil || f.FileID != 1 {
		t.Fatalf("same version written longer = %+v", f)
	}
	files[1].IsPrimary = false
	if f := substitute(files, "3.0"); f == nil || f.FileID != 2 {
		t.Fatalf("with no primary file, the newest main = %+v", f)
	}
}

func TestOtherSitesAreAskedInOneBatchAndCounted(t *testing.T) {
	var asked [][]string
	r := &resolver{
		storedKeys: map[string]bool{},
		modioMods: func(_ context.Context, ids []string) map[string]source.Item {
			asked = append(asked, ids)
			return map[string]source.Item{"5": {Name: "Five", Picture: "p.png"}, "6": {Name: "Six"}}
		},
		curseforgeNames: func(context.Context, []string) map[string]string {
			t.Fatal("a mod the profile holds is not asked about")
			return nil
		},
		target:    []profile.Entry{{Key: "k", Source: profile.Source{Kind: profile.KindCurseForge, Name: "7", FileID: 9}}},
		installed: []profile.Installed{{Key: "k", Name: "Held"}},
	}
	var done, total int
	r.progress = func(d, n int) { done, total = d, n }
	refs := []share.Ref{{Modio: 5, FileID: 1}, {Modio: 6, FileID: 2}, {CurseForge: 7, FileID: 9}}
	r.planNames(refs)(t.Context())
	if len(asked) != 1 || !slices.Equal(asked[0], []string{"5", "6"}) {
		t.Fatalf("asked %v", asked)
	}
	if m := r.modio(refs[0]); m.Name != "Five" || m.Icon != "p.png" {
		t.Fatalf("mod.io row = %+v", m)
	}
	if m := r.curseforge(refs[2]); m.Name != "Held" {
		t.Fatalf("installed row = %+v", m)
	}
	if done != 2 || total != 2 {
		t.Fatalf("progress %d of %d", done, total)
	}
}

func TestPreviewRowsTakeSavedSizes(t *testing.T) {
	r := testResolver(map[int][]nexusmods.File{5: {{FileID: 1, Version: "1.0", Category: categoryMain}}}, nil)
	r.sizes = func([]int) map[int]int64 { return map[int]int64{1: 77} }
	mods, _ := r.resolve(t.Context(), []share.Ref{{ModID: 5, FileID: 1}})
	if mods[0].SizeKB != 77 {
		t.Fatalf("size = %d", mods[0].SizeKB)
	}
}

func countFiles(s *Service) *int {
	n := new(int)
	files := s.d.Files
	s.d.Files = func(ctx context.Context, t nexusmods.Title, id int) ([]nexusmods.File, error) {
		*n++
		return files(ctx, t, id)
	}
	return n
}

func TestAPastedModLinkListsItsFilesOnce(t *testing.T) {
	s, _ := newService(t, true)
	n := countFiles(s)
	if _, err := s.previewModPage(t.Context(), "stardew", "stardewvalley", 600, ""); err != nil {
		t.Fatal(err)
	}
	if *n != 1 {
		t.Fatalf("listed %d times", *n)
	}
}

func TestSyncLeavesTheDialogPreviewAndANewProfileReusesItsLookups(t *testing.T) {
	s, _ := newService(t, true)
	mine := mineProfile(t, s)
	n := countFiles(s)
	shown, err := s.PreviewLink(t.Context(), "stardew", link(t, "Shown", share.Ref{ModID: 600, FileID: 6}), mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	payload, _, err := s.ExportBytes("stardew", mine.ID, share.OwnInclude())
	if err != nil {
		t.Fatal(err)
	}
	synced, err := s.PreviewPayload(t.Context(), "stardew", mine.ID, payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(t.Context(), "stardew", synced.Session, mine.ID, nil, false, false); err != nil {
		t.Fatal(err)
	}
	before := *n
	if _, err := s.Import(t.Context(), "stardew", shown.Session, "", nil, false, false); err != nil {
		t.Fatalf("the shown preview after a sync: %v", err)
	}
	if *n != before {
		t.Fatalf("a new profile listed %d files again", *n-before)
	}
}

func TestPendingMatchingThroughTheIndex(t *testing.T) {
	wanted := []wantedFile{{Package: "A-B"}, {Repo: "o/r", Tag: "v1"}, {ModID: 1, FileID: 2}}
	entries := []profile.Entry{
		{Source: profile.Source{Kind: profile.KindThunderstore, Name: "a-b"}},
		{Source: profile.Source{Kind: profile.KindGitHub, Repo: "O/R", Tag: "v1", Asset: "x.zip"}},
		{Source: profile.Source{Kind: profile.KindNexus, ModID: 1, FileID: 2}},
	}
	if !allOn(wanted, entries) || allOn(wanted, entries[:2]) {
		t.Fatal("allOn")
	}
	idx := indexWanted(wanted)
	if !idx.wantsItem(queue.Item{Repo: "O/r", Tag: "v1"}) || idx.wantsItem(queue.Item{Repo: "o/r", Tag: "v2"}) {
		t.Fatal("wantsItem")
	}
	site := wantedOf(Mod{Site: SiteCurseForge, Package: "309243", FileID: 5})
	got := profile.Entry{Source: profile.Source{Kind: SiteCurseForge, Name: "309243", FileID: 5}}
	old := wantedFile{Package: "309243", FileID: 5}
	if !site.entry(got) || !old.entry(got) {
		t.Fatal("a site mod's installed entry is not recognised")
	}
	if got.Source.FileID = 6; site.entry(got) {
		t.Fatal("another file of the mod counts")
	}
}
