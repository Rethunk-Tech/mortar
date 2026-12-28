package sharesvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/migrate"
	"github.com/Rethunk-Tech/mortar/internal/pack"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/mortar/internal/mod"

	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/problems"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/queue"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/testenv"
)

type recorder struct {
	reqs []queue.Request
	err  error
}

func (r *recorder) Add(_ context.Context, reqs []queue.Request) ([]queue.Item, error) {
	r.reqs = append(r.reqs, reqs...)
	return nil, r.err
}

func (r *recorder) AddPartial(ctx context.Context, reqs []queue.Request, failed func(queue.Request, error)) ([]queue.Item, error) {
	items, err := r.Add(ctx, reqs)
	if err != nil {
		for _, req := range reqs {
			failed(req, err)
		}
	}
	return items, nil
}

func newService(t *testing.T, signedIn bool) (*Service, *recorder) {
	t.Helper()
	testfs.DataHome(t)
	_, profiles := testenv.Stores(t)
	r := testResolver(map[int][]nexusmods.File{
		100: {nf(1, "1.0", "MAIN", true)},
		600: {nf(6, "1.0", "MAIN", true)},
		900: {nf(9, "1.2", "MAIN", true)},
	}, nil)
	rec := &recorder{}
	s := NewService(Deps{
		Profiles: profiles, Meta: r.meta, Files: r.files, SignedIn: func() bool { return signedIn }, Premium: func() bool { return true },
		Env: func(string) problems.Environment { return stardewEnv }, Queue: rec,
	})
	// The retry timer and the profile's background layouts write into the data folder, so they stop before it is removed.
	t.Cleanup(s.Close)
	return s, rec
}

func link(t *testing.T, name string, refs ...share.Ref) string {
	t.Helper()
	p := profile.Profile{Name: name}
	for i, r := range refs {
		e := profile.Entry{Key: "k" + string(rune('a'+i))}
		if r.GitHub != "" {
			repo, tag, asset := r.GitHubParts()
			e.Source = profile.Source{Kind: profile.KindGitHub, Repo: repo, Tag: tag, Asset: asset}
		} else {
			e.Source = profile.Source{Kind: profile.KindNexus, ModID: r.ModID, FileID: r.FileID}
		}
		for _, file := range r.Extras {
			e.ExtraStoreKeys = append(e.ExtraStoreKeys, store.NexusKey(r.ModID, file))
		}
		p.Entries = append(p.Entries, e)
	}
	res, err := share.Encode("stardew", p, profile.ShareFacts{})
	if err != nil {
		t.Fatal(err)
	}
	return res.App
}

func TestImportCreatesNothingBeforeConfirmAndQueuesAvailable(t *testing.T) {
	s, rec := newService(t, true)
	text := link(t, "Cozy co-op", share.Ref{ModID: 100, FileID: 1}, share.Ref{ModID: 500, FileID: 5}, share.Ref{ModID: 700, FileID: 7}, share.Ref{GitHub: "o/r@v1/a.zip"})
	pv, err := s.PreviewLink(t.Context(), "stardew", text, "")
	if err != nil || pv.Name != "Cozy co-op" {
		t.Fatalf("preview = %+v, %v", pv, err)
	}
	if all, _ := s.d.Profiles.List("stardew"); len(all) != 0 || len(rec.reqs) != 0 {
		t.Fatalf("preview changed something: %d profiles, %d requests", len(all), len(rec.reqs))
	}
	skip := byKey(pv.Mods, Mod{ModID: 700}).Key
	res, err := s.Import(t.Context(), "stardew", sessionOf(s), "", []string{skip}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	// 100 and the GitHub asset are wanted, 700 is excluded, 500 is unavailable, and 900 comes in as 100's dependency.
	var got []string
	for _, r := range rec.reqs {
		if r.Profile != res.Profile.ID || r.Game != "stardew" {
			t.Errorf("request for the wrong profile: %+v", r)
		}
		got = append(got, fmt.Sprintf("%s:%s:%d", r.Kind, r.Repo, r.ModID/100))
	}
	slices.Sort(got)
	want := []string{"dependency::9", "install:o/r:0", "install::1"}
	slices.Sort(want)
	if !slices.Equal(got, want) || res.Queued != 3 {
		t.Errorf("requests = %v, queued %d", got, res.Queued)
	}
	if !strings.Contains(res.Profile.Notes, "Nexus mod 500") || !strings.Contains(res.Profile.Notes, "/mods/500") {
		t.Errorf("notes = %q", res.Profile.Notes)
	}
	if _, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false); !errors.Is(err, ErrNoPreview) {
		t.Errorf("second import = %v", err)
	}
}

func TestImportNamesAClashingProfileWithANumber(t *testing.T) {
	s, _ := newService(t, true)
	if _, err := s.d.Profiles.Create("stardew", "Cozy co-op"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewLink(t.Context(), "stardew", link(t, "Cozy co-op", share.Ref{ModID: 100, FileID: 1}), ""); err != nil {
		t.Fatal(err)
	}
	res, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false)
	if err != nil || res.Profile.Name != "Cozy co-op (2)" {
		t.Fatalf("import = %q, %v", res.Profile.Name, err)
	}
}

func TestImportNeedsSignInForNexusAndCreatesNothing(t *testing.T) {
	s, rec := newService(t, false)
	text := link(t, "Cozy", share.Ref{ModID: 100, FileID: 1})
	if _, err := s.PreviewLink(t.Context(), "stardew", text, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("err = %v", err)
	}
	if all, _ := s.d.Profiles.List("stardew"); len(all) != 0 || len(rec.reqs) != 0 {
		t.Errorf("a refused import left %d profiles, %d requests", len(all), len(rec.reqs))
	}
}

func TestImportGitHubOnlyNeedsNoSignIn(t *testing.T) {
	s, rec := newService(t, false)
	text := link(t, "Gh", share.Ref{GitHub: "o/r@v1/a.zip"})
	if _, err := s.PreviewLink(t.Context(), "stardew", text, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false); err != nil || len(rec.reqs) != 1 || rec.reqs[0].Tag != "v1" {
		t.Errorf("reqs = %+v, %v", rec.reqs, err)
	}
	all, err := s.d.Profiles.List("stardew")
	if err != nil || len(all) != 1 || all[0].Origin != profile.OriginLink {
		t.Errorf("origin = %+v, %v", all, err)
	}
}

func TestImportFromMortarFileRecordsOrigin(t *testing.T) {
	s, rec := newService(t, false)
	src := profile.Profile{
		Name: "From file",
		Entries: []profile.Entry{
			{
				Key: "gh", Source: profile.Source{Kind: profile.KindGitHub, Repo: "o/r", Tag: "v1", Asset: "a.zip"},
				Mods: []profile.Component{{ID: "smapi:G.Mod", Name: "Gee", Folder: "."}},
			},
		},
	}
	file := filepath.Join(t.TempDir(), "from.mortar")
	f, err := safefs.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := share.Write(f, "stardew", src, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewFile(t.Context(), "stardew", file, ""); err != nil {
		t.Fatal(err)
	}
	res, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false)
	if err != nil || res.Profile.Origin != profile.OriginMortar || len(rec.reqs) != 1 {
		t.Fatalf("import = %+v queued %d: %v", res.Profile, len(rec.reqs), err)
	}
}

func TestImportKeepsTheProfileWhenADownloadCannotBeQueued(t *testing.T) {
	s, rec := newService(t, true)
	rec.err = errors.New("nope")
	text := link(t, "Cozy", share.Ref{ModID: 100, FileID: 1})
	if _, err := s.PreviewLink(t.Context(), "stardew", text, ""); err != nil {
		t.Fatal(err)
	}
	res, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Queued != 0 || len(res.Skipped) == 0 || res.Skipped[0].Name == "" || res.Skipped[0].Reason != "nope" {
		t.Errorf("result = %+v", res)
	}
	if all, _ := s.d.Profiles.List("stardew"); len(all) != 1 {
		t.Errorf("%d profiles, want 1", len(all))
	}
}

func TestImportAddsWhatItCanAndNamesTheRest(t *testing.T) {
	s, _ := newService(t, true)
	items, _ := testenv.Stores(t)
	p := mineProfile(t, s)
	held, good := storeMod(t, items, "Me.Held"), storeMod(t, items, "Me.Good")
	if _, err := s.d.Profiles.AddEntry("stardew", p.ID, held, profile.Source{Kind: profile.KindLocal, Name: "Held"}); err != nil {
		t.Fatal(err)
	}
	broken := t.TempDir()
	testfs.WriteFile(t, broken, "manifest.json", "{")
	run := &importRun{s: s, game: "stardew", profileID: p.ID}
	_, err := s.addLocalMods(t.Context(), "stardew", p.ID, importPlan{
		fromStore: []storedEntry{
			{key: held, source: profile.Source{Kind: profile.KindLocal, Name: "Held"}},
			{key: "nexus-1-1", source: profile.Source{Kind: profile.KindLocal, Name: "Gone"}},
			{key: good, source: profile.Source{Kind: profile.KindLocal, Name: "Good"}},
		},
		local:   []migrate.ModPreview{{SourcePath: broken}},
		carried: []pack.LocalMod{{Name: "Carried", Dir: filepath.Join(broken, "missing")}},
	}, run.skip)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, sk := range run.res.Skipped {
		names = append(names, sk.Name)
	}
	if want := []string{"Gone", filepath.Base(broken), "Carried"}; !slices.Equal(names, want) {
		t.Errorf("skipped %+v, want %v", run.res.Skipped, want)
	}
	if got, err := s.d.Profiles.Get("stardew", p.ID); err != nil || len(got.Entries) != 2 {
		t.Errorf("entries = %+v, %v", got.Entries, err)
	}

	// The share's notes, groups and choices are reported too, never an error.
	gone := &importRun{s: s, cur: &session{}, game: "stardew", profileID: "gone"}
	gone.finish()
	if len(gone.res.Skipped) == 0 || gone.res.Skipped[0].Part != PartNotes {
		t.Errorf("finish skipped %+v", gone.res.Skipped)
	}
}

func TestAFailedReplaceLeavesNoHistoryBatchOpen(t *testing.T) {
	s, _ := newService(t, false)
	items, _ := testenv.Stores(t)
	p := mineProfile(t, s)
	if _, err := s.PreviewLink(t.Context(), "stardew", link(t, "Cozy", share.Ref{ModID: 100, FileID: 1}), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(t.Context(), "stardew", sessionOf(s), p.ID, nil, false, false); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("replace = %v, want signed out", err)
	}
	if _, err := s.d.Profiles.AddEntry("stardew", p.ID, storeMod(t, items, "Me.A"), profile.Source{Kind: profile.KindLocal, Name: "A"}); err != nil {
		t.Fatal(err)
	}
	events, err := s.d.Profiles.History("stardew", p.ID)
	if err != nil || len(events) == 0 || events[0].Kind == "bulk" {
		t.Fatalf("a later add was folded into the failed replace's batch: %+v, %v", events, err)
	}
}

func TestDiscardLeavesNothingToImport(t *testing.T) {
	s, _ := newService(t, true)
	text := link(t, "Cozy", share.Ref{ModID: 100, FileID: 1})
	if _, err := s.PreviewLink(t.Context(), "stardew", text, ""); err != nil {
		t.Fatal(err)
	}
	s.Discard()
	if _, err := s.Import(t.Context(), "stardew", sessionOf(s), "", nil, false, false); !errors.Is(err, ErrNoPreview) {
		t.Errorf("err = %v", err)
	}
}

func TestParseErrorsSurface(t *testing.T) {
	s, _ := newService(t, true)
	if _, err := s.PreviewLink(t.Context(), "stardew", "hello", ""); !errors.Is(err, share.ErrNotLink) {
		t.Errorf("err = %v", err)
	}
}

func TestReceiveRoutesLinksAndFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "Cozy farm.mortar")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var events []Arrival
	s := NewService(Deps{Emit: func(name string, data any) {
		if a, ok := data.(Arrival); ok && name == ArrivedEvent {
			events = append(events, a)
		}
	}})
	args := []string{
		"/usr/bin/mortar", "mortar://stardew/p/abc", "https://mortar.rethunk.tech/stardew/p#abc", "nxm://stardewvalley/mods/1/files/2",
		file, "file://" + path.Join("/", filepath.ToSlash(file)), filepath.Join(dir, "missing.mortar"), "notes.txt", "https://evil.example/stardew/p#abc",
	}
	if !s.Receive(args) {
		t.Fatal("Receive found nothing")
	}
	want := []Arrival{
		{ID: 1, Kind: ArrivalLink, Value: "mortar://stardew/p/abc"},
		{ID: 2, Kind: ArrivalLink, Value: "https://mortar.rethunk.tech/stardew/p#abc"},
		{ID: 3, Kind: ArrivalFile, Value: file},
		{ID: 4, Kind: ArrivalFile, Value: file},
	}
	if !slices.Equal(events, want) {
		t.Errorf("events = %+v", events)
	}
	if got := s.Inbox(); !slices.Equal(got, want) {
		t.Errorf("inbox = %+v", got)
	}
	if got := s.Inbox(); len(got) != 0 {
		t.Errorf("inbox is handed over once, got %+v", got)
	}
	if s.Receive([]string{"/usr/bin/mortar"}) {
		t.Error("plain launch counted as a link")
	}
}

func TestDescribeGroupsAndLeftOut(t *testing.T) {
	nx := func(key string, im int, name string, disabled ...mod.ID) profile.Entry {
		return profile.Entry{
			Key: key, Source: profile.Source{Kind: profile.KindNexus, ModID: im, FileID: 1},
			Mods: []profile.Component{{ID: mod.SMAPI("U." + key), Name: name}}, Disabled: disabled,
		}
	}
	p := profile.Profile{Name: "Farm", Entries: []profile.Entry{
		{Key: "smapi-4", Source: profile.Source{Kind: profile.SourceSMAPI}},
		nx("a", 1, "Alpha"), nx("b", 2, "Beta", "smapi:U.b"),
		{Key: "loc", Source: profile.Source{Kind: profile.KindLocal, Name: "mine.zip"}},
		{Key: "gh", Source: profile.Source{Kind: profile.KindGitHub, Repo: "o/r", Tag: "v1", Asset: "a.zip"}, Mods: []profile.Component{{ID: "smapi:G", Name: "Gee"}}},
	}}
	info, err := describe("stardew", p, profile.ShareFacts{})
	if err != nil || info.TooLarge || info.Count != 2 || info.Length != len(info.Web) || info.Limit != DiscordLimit {
		t.Fatalf("info = %+v, %v", info, err)
	}
	wantGroups := []Group{{Source: "nexus", Mods: []string{"Alpha"}}, {Source: "github", Mods: []string{"Gee"}}}
	if !slices.EqualFunc(info.Groups, wantGroups, func(a, b Group) bool { return a.Source == b.Source && slices.Equal(a.Mods, b.Mods) }) {
		t.Errorf("groups = %+v", info.Groups)
	}
	wantLeft := []Omitted{{Key: "loc", Name: "mine.zip", Reason: "local", Count: 0}, {Name: "Beta", Reason: "off", Count: 1}}
	if !slices.Equal(info.LeftOut, wantLeft) {
		t.Errorf("left out = %+v", info.LeftOut)
	}
	if info.Paired != 2 {
		t.Errorf("paired = %d", info.Paired)
	}
	if info.Mods != 2 {
		t.Errorf("mods carried = %d, want 2", info.Mods)
	}
	subset, err := describe("stardew", withEntryKeys(p, []string{"a"}), profile.ShareFacts{})
	if err != nil || subset.Count != 1 {
		t.Fatalf("subset = %+v, %v", subset, err)
	}
	if len(subset.Groups) != 1 || !slices.Equal(subset.Groups[0].Mods, []string{"Alpha"}) {
		t.Errorf("subset groups = %+v", subset.Groups)
	}
}

func TestDescribeAccountsForEveryMod(t *testing.T) {
	t.Parallel()
	// A bundled entry, a local archive holding two mods, an off mod, an implicit library the options leave out and a
	// mod whose source is not known: included plus left out must still be the profile's own mod count.
	p := profile.Profile{Name: "Farm", Entries: []profile.Entry{
		{Key: "smapi-4", Source: profile.Source{Kind: profile.SourceSMAPI}, Mods: []profile.Component{{ID: "smapi:SMAPI", Name: "SMAPI"}}},
		{Key: "a", Source: profile.Source{Kind: profile.KindNexus, ModID: 1, FileID: 1}, Mods: []profile.Component{{ID: "smapi:A", Name: "Alpha"}}},
		{Key: "mine", Source: profile.Source{Kind: profile.KindLocal, Name: "mine.zip"}, Mods: []profile.Component{{ID: "smapi:Mine", Name: "Mine"}, {ID: "smapi:MineX", Name: "Mine Extra"}}},
		{Key: "b", Source: profile.Source{Kind: profile.KindNexus, ModID: 2, FileID: 2}, Mods: []profile.Component{{ID: "smapi:B", Name: "Beta"}}, Disabled: []mod.ID{"smapi:B"}},
		{Key: "lib", Implicit: true, Source: profile.Source{Kind: profile.KindNexus, ModID: 3, FileID: 3}, Mods: []profile.Component{{ID: "smapi:Lib", Name: "Lib"}}},
		{Key: "ghost", Mods: []profile.Component{{ID: "smapi:Ghost", Name: "Ghost"}}},
	}}
	info, err := describe("stardew", p, profile.ShareFacts{}, share.Include{})
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, e := range p.Entries {
		if !e.Source.Bundled() {
			total += len(e.Mods)
		}
	}
	left := 0
	for _, o := range info.LeftOut {
		left += o.Count
	}
	if info.Mods+left != total {
		t.Fatalf("included %d + left out %d = %d, want the profile's %d mods (%+v)", info.Mods, left, info.Mods+left, total, info.LeftOut)
	}
	reasons := map[string]bool{}
	for _, o := range info.LeftOut {
		reasons[o.Reason] = true
	}
	for _, want := range []string{"local", "off", "option", "unknown"} {
		if !reasons[want] {
			t.Errorf("left out = %+v, want a %q entry", info.LeftOut, want)
		}
	}
}

func TestDescribeKeepsEveryModOfAGroupOpenedBeforeAnother(t *testing.T) {
	nx := func(key, name string) profile.Entry {
		return profile.Entry{
			Key: key, Source: profile.Source{Kind: profile.KindNexus, ModID: 1, FileID: 1},
			Mods: []profile.Component{{ID: mod.SMAPI("U." + key), Name: name}},
		}
	}
	p := profile.Profile{Name: "Farm", Entries: []profile.Entry{
		nx("a", "Alpha"),
		{Key: "gh", Source: profile.Source{Kind: profile.KindGitHub, Repo: "o/r", Tag: "v1", Asset: "a.zip"}, Mods: []profile.Component{{ID: "smapi:G", Name: "Gee"}}},
		nx("b", "Beta"),
	}}
	info, err := describe("stardew", p, profile.ShareFacts{})
	if err != nil || len(info.Groups) != 2 || info.Groups[0].Count != 2 || !slices.Equal(info.Groups[0].Mods, []string{"Alpha", "Beta"}) {
		t.Errorf("groups = %+v, %v", info.Groups, err)
	}
}

func TestDescribeCountsThunderstorePackages(t *testing.T) {
	p := profile.Profile{Name: "Lobby", Entries: []profile.Entry{
		{Key: "ts", Source: profile.Source{Kind: profile.KindThunderstore, Name: "x753-More_Suits", Version: "1.5.4"}, Mods: []profile.Component{{ID: "thunderstore:x753-More_Suits", Name: "More_Suits"}}},
	}}
	info, err := describe("lethal-company", p, profile.ShareFacts{})
	if err != nil || info.Count != 1 || len(info.Groups) != 1 || info.Groups[0].Source != profile.KindThunderstore {
		t.Fatalf("a Thunderstore package is counted and grouped: %+v, %v", info, err)
	}
	got, err := share.Parse(info.App)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Package != "x753-More_Suits" || got.Entries[0].Version != "1.5.4" {
		t.Fatalf("the link carries the package: %+v, %v", got, err)
	}
}

func sessionOf(s *Service) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return ""
	}
	return s.current.id
}

func TestImportActsOnlyOnTheShownPreviewAndOnlyOnce(t *testing.T) {
	s, rec := newService(t, true)
	first, err := s.PreviewLink(t.Context(), "stardew", link(t, "First", share.Ref{ModID: 100, FileID: 1}), "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.PreviewLink(t.Context(), "stardew", link(t, "Second", share.Ref{ModID: 600, FileID: 6}), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(t.Context(), "stardew", first.Session, "", nil, false, false); !errors.Is(err, ErrStalePreview) {
		t.Fatalf("import of a replaced preview = %v", err)
	}
	res, err := s.Import(t.Context(), "stardew", second.Session, "", nil, false, false)
	if err != nil || res.Profile.Name != "Second" {
		t.Fatalf("import = %+v, %v", res, err)
	}
	if _, err := s.Import(t.Context(), "stardew", second.Session, "", nil, false, false); !errors.Is(err, ErrNoPreview) {
		t.Fatalf("second submit = %v", err)
	}
	if all, _ := s.d.Profiles.List("stardew"); len(all) != 1 || len(rec.reqs) != 1 {
		t.Fatalf("%d profiles, %d requests", len(all), len(rec.reqs))
	}
}

func TestImportLeavesTheConfigOfModsTheProfileHas(t *testing.T) {
	s, _ := newService(t, true)
	prof := mineProfile(t, s)
	if _, err := s.d.Profiles.InstallSource(t.Context(), "stardew", prof.ID, modZip(t, "A.Mod"), profile.Source{Kind: profile.KindNexus, ModID: 100, FileID: 1}); err != nil {
		t.Fatal(err)
	}
	s.current = &session{
		id: "s", game: "stardew", target: prof.ID,
		preview: Preview{Mods: []Mod{{Key: "a", ModID: 100, FileID: 2}, {Key: "b", ModID: 600, FileID: 6}}},
		configs: []share.Config{{ID: "smapi:a.mod", Path: "config.json"}, {ID: "smapi:B.Mod", Path: "config.json"}},
	}
	if _, err := s.Import(t.Context(), "stardew", "s", prof.ID, nil, false, false); err != nil {
		t.Fatal(err)
	}
	if len(s.pending) != 1 || len(s.pending[0].Configs) != 1 || s.pending[0].Configs[0].ID != "smapi:B.Mod" {
		t.Fatalf("pending = %+v", s.pending)
	}
}

// slowFirst makes the first Files call wait until release is closed, reporting on entered once it is waiting.
func slowFirst(s *Service) (entered, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	files := s.d.Files
	var first atomic.Bool
	s.d.Files = func(ctx context.Context, t nexusmods.Title, modID int) ([]nexusmods.File, error) {
		if first.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return files(ctx, t, modID)
	}
	return entered, release
}

func TestAnOvertakenPreviewDoesNotReplaceTheNewer(t *testing.T) {
	for _, discard := range []bool{false, true} {
		s, _ := newService(t, true)
		entered, release := slowFirst(s)
		done := make(chan error)
		go func() {
			_, err := s.PreviewLink(t.Context(), "stardew", link(t, "Old", share.Ref{ModID: 100, FileID: 1}), "")
			done <- err
		}()
		<-entered
		want := ""
		if discard {
			s.Discard()
		} else {
			pv, err := s.PreviewLink(t.Context(), "stardew", link(t, "New", share.Ref{ModID: 100, FileID: 1}), "")
			if err != nil {
				t.Fatal(err)
			}
			want = pv.Session
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := sessionOf(s); got != want {
			t.Errorf("discard %v: current = %q, want %q", discard, got, want)
		}
	}
}

func TestANewProfileFromAPreviewOfTheOpenOneGetsItsMods(t *testing.T) {
	s, rec := newService(t, true)
	prof := mineProfile(t, s)
	if _, err := s.d.Profiles.InstallSource(t.Context(), "stardew", prof.ID, modZip(t, "A.Mod"), profile.Source{Kind: profile.KindNexus, ModID: 100, FileID: 1}); err != nil {
		t.Fatal(err)
	}
	pv, err := s.PreviewLink(t.Context(), "stardew", link(t, "Cozy", share.Ref{ModID: 100, FileID: 1}), prof.ID)
	if err != nil || len(pv.Mods) != 1 || pv.Mods[0].State != StateInstalled {
		t.Fatalf("preview against the open profile = %+v, %v", pv.Mods, err)
	}
	if _, err := s.Import(t.Context(), "stardew", pv.Session, "", nil, false, false); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rec.reqs, func(r queue.Request) bool { return r.ModID == 100 }) {
		t.Fatalf("queued %+v", rec.reqs)
	}
}

func TestImportIntoAProfileWithTheMainFileAddsItsMissingExtras(t *testing.T) {
	s, rec := newService(t, true)
	prof := mineProfile(t, s)
	install := func(id, modID string, file int) {
		t.Helper()
		src := profile.Source{Kind: profile.KindNexus, ModID: 100, FileID: file}
		if _, err := s.d.Profiles.InstallSource(t.Context(), "stardew", id, modZip(t, modID), src); err != nil {
			t.Fatal(err)
		}
	}
	install(prof.ID, "A.Mod", 1)
	// File 2 is in the store, from another profile; file 3 has to be downloaded.
	install(mineProfile(t, s).ID, "A.Extra", 2)
	s.d.Stored = func(_, key string) bool { return key == store.NexusKey(100, 2) }
	if _, err := s.d.Profiles.SetModEnabled("stardew", prof.ID, store.NexusKey(100, 1), "smapi:A.Mod", false); err != nil {
		t.Fatal(err)
	}
	text := link(t, "Cozy", share.Ref{ModID: 100, FileID: 1, Extras: []int{2, 3}})
	run := func() {
		t.Helper()
		rec.reqs = nil
		pv, err := s.PreviewLink(t.Context(), "stardew", text, prof.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Import(t.Context(), "stardew", pv.Session, prof.ID, nil, false, false); err != nil {
			t.Fatal(err)
		}
		if len(rec.reqs) != 1 || rec.reqs[0].FileID != 3 {
			t.Fatalf("queued %+v", rec.reqs)
		}
		got, err := s.find("stardew", prof.ID)
		if err != nil || len(got.Entries) != 1 || !slices.Equal(got.Entries[0].ExtraStoreKeys, []string{store.NexusKey(100, 2)}) {
			t.Fatalf("entries = %+v, %v", got.Entries, err)
		}
		if got.Entries[0].Enabled("smapi:A.Mod") {
			t.Fatal("the switched-off mod came back on")
		}
	}
	run()
	// The extra it now holds is not added again.
	run()
}

func TestInDirResolvesOnlyRelativePaths(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "a.mortar")
	got := InDir([]string{"farm.mortar", abs, "mortar://stardew/p/abc", "file://" + abs}, filepath.FromSlash("/home/u"))
	want := []string{filepath.Join(filepath.FromSlash("/home/u"), "farm.mortar"), abs, "mortar://stardew/p/abc", "file://" + abs}
	if !slices.Equal(got, want) {
		t.Errorf("InDir = %q", got)
	}
}

func TestRequestForCarriesOverlay(t *testing.T) {
	r := requestFor("stardew", "p", Mod{Site: SiteNexus, ModID: 7, FileID: 2, Overlay: &share.Overlay{From: "a", To: "b", Off: true}})
	if r.Overlay == nil || *r.Overlay != (queue.OverlayPlace{From: "a", To: "b", Off: true}) {
		t.Fatalf("overlay = %+v", r.Overlay)
	}
}

// mineProfile creates the Stardew Valley profile "Mine" in the service's store.
func mineProfile(t *testing.T, s *Service) profile.Profile {
	t.Helper()
	return testenv.Profile(t, s.d.Profiles, "stardew", "Mine")
}

// A share strips Develop's test helpers, yet the profile counts them: Share lists them as left out, so a development
// profile's dialog still adds up.
func TestShareListsDevHelpersAsLeftOut(t *testing.T) {
	t.Parallel()
	p := profile.Profile{Name: "Dev", Entries: []profile.Entry{
		{Key: "a", Source: profile.Source{Kind: profile.KindThunderstore, Name: "o-a"}, Mods: []profile.Component{{ID: "bepinex:a", Name: "A"}}},
		{Key: "helper", DevOnly: true, Source: profile.Source{Kind: profile.KindLocal, Name: "helper.zip"}, Mods: []profile.Component{{ID: "bepinex:h", Name: "Helper"}}},
	}}
	info, err := describe("lethal-company", withEntryKeys(p, nil), profile.ShareFacts{}, share.Include{})
	if err != nil {
		t.Fatal(err)
	}
	info.LeftOut = append(info.LeftOut, devLeftOut(p, nil)...)
	left := 0
	for _, o := range info.LeftOut {
		left += o.Count
	}
	if info.Mods+left != 2 {
		t.Fatalf("included %d + left out %d, want the profile's 2 mods (%+v)", info.Mods, left, info.LeftOut)
	}
	if !slices.ContainsFunc(info.LeftOut, func(o Omitted) bool { return o.Reason == "dev" && o.Name == "Helper" }) {
		t.Fatalf("left out = %+v, want the helper as dev", info.LeftOut)
	}
	if got := devLeftOut(p, []string{"a"}); len(got) != 0 {
		t.Fatalf("a share of only a: %+v", got)
	}
}
