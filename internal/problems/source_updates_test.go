package problems

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/framework"
	"github.com/Rethunk-Tech/mortar/internal/github"
	"github.com/Rethunk-Tech/mortar/internal/meta"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/modrinth"
	nexussource "github.com/Rethunk-Tech/mortar/internal/source/nexus"
	"github.com/Rethunk-Tech/mortar/internal/source/thunderstore"
)

type fakeThunderstore struct {
	id    string
	items []source.Item
}

func (f fakeThunderstore) ID() string { return f.id }
func (f fakeThunderstore) Name() string {
	return map[string]string{"thunderstore": "Thunderstore"}[f.id]
}
func (fakeThunderstore) Modes() []source.Acquire { return nil }
func (f fakeThunderstore) Search(context.Context, source.Query) (source.Page, error) {
	return source.Page{Items: f.items}, nil
}

func TestSameModMatchesANexusInstallByIDThenRepoThenName(t *testing.T) {
	nexus := func(key, repo, name, author string) framework.Mod {
		m := framework.Mod{Key: key, SourceKind: profile.KindNexus, SourceRepo: repo}
		m.Name, m.Author = name, author
		return m
	}
	cases := []struct {
		name string
		mod  framework.Mod
		item source.Item
		want bool
	}{
		{"page id", nexus("nexus-12-1", "elsewhere/repo", "Other", "Someone"), source.Item{ID: "12", Name: "Other", Author: "Someone"}, true},
		{"repo", nexus("nexus-12-1", "Alice/Cool", "Other", "Someone"), source.Item{ID: "Alice-Cool", Repo: "alice/cool"}, true},
		{"name and author", nexus("nexus-12-1", "", "Cool", "Alice"), source.Item{ID: "Alice-Cool", Name: "cool", Author: "ALICE"}, true},
		{"repo wins over another name", nexus("nexus-12-1", "Alice/Cool", "Other", "Someone"), source.Item{ID: "Zed-Else", Name: "Other", Author: "Someone", Repo: "bob/other"}, false},
		{"no id, repo or name", nexus("nexus-12-1", "", "Cool", "Alice"), source.Item{ID: "Zed-Else", Name: "Else", Author: "Bob"}, false},
	}
	for _, c := range cases {
		if got := sameMod(c.mod, c.item); got != c.want {
			t.Errorf("%s: sameMod = %v, want %v", c.name, got, c.want)
		}
	}
	// Paradox lists no name or author, and a Mod DB author line may differ from the installed one: the id decides.
	for _, kind := range []string{profile.KindParadox, profile.KindVSModDB} {
		m := framework.Mod{SourceKind: kind, SourceName: "890-4405"}
		m.Name, m.Author = "Cool", "x"
		if !sameMod(m, source.Item{Source: kind, ID: "890-4405"}) {
			t.Errorf("%s install did not match its own id", kind)
		}
	}
}

type fakeLister struct{}

func (fakeLister) Items(_ context.Context, _, _ string, ids []string) (map[string]source.Item, error) {
	return map[string]source.Item{ids[0]: {ID: ids[0]}}, nil
}

func TestThrottledItemsTakesOneSlotPerModOnAPerModSite(t *testing.T) {
	turns := 0
	s := &Service{Throttle: func(context.Context, string) (func(), error) { turns++; return func() {}, nil }}
	got, err := s.throttledItems(t.Context(), fakeLister{}, components.GameSource{ID: profile.KindParadox}, []string{"1", "2", "3"})
	if err != nil || len(got) != 3 || turns != 3 {
		t.Fatalf("got %v, turns %d, err %v", got, turns, err)
	}
}

type archivedAll struct{ asked *int }

func (a archivedAll) Standings(_ context.Context, _ string, ids []string) (map[string]source.Standing, error) {
	*a.asked += len(ids)
	return map[string]source.Standing{ids[0]: {State: "archived"}}, nil
}

func TestRepoStandingsReachesEveryRepositoryOverSeveralPasses(t *testing.T) {
	var ids []string
	for i := range repoBudget + 5 {
		ids = append(ids, fmt.Sprintf("owner/repo%02d", i))
	}
	asked := 0
	cl := &meta.Client{CacheDir: t.TempDir()}
	s := &Service{}
	first, failed := s.repoStandings(t.Context(), cl, archivedAll{&asked}, ids)
	if len(first) != repoBudget || failed {
		t.Fatalf("first pass: %d flags, failed %v", len(first), failed)
	}
	if again, _ := s.repoStandings(t.Context(), cl, archivedAll{&asked}, ids); len(again) != repoBudget || asked != repoBudget {
		t.Fatalf("same hour: %d flags, asked %d", len(again), asked)
	}
	s.repoSince = time.Now().Add(-time.Hour)
	second, failed := s.repoStandings(t.Context(), cl, archivedAll{&asked}, ids)
	if len(second) != len(ids) || failed || asked != len(ids) {
		t.Fatalf("second pass: %d flags, failed %v, asked %d", len(second), failed, asked)
	}
}

func TestNexusInstalledModsMatchAThunderstoreTwinByRepoOrName(t *testing.T) {
	source.Register(fakeThunderstore{id: "nexus"})
	source.Register(fakeThunderstore{id: "thunderstore", items: []source.Item{
		{ID: "Alice-Cool", Name: "Cool", Author: "Alice", Version: "2.0.0", Repo: "Alice/Cool", URL: "https://t/cool"},
		{ID: "Bob-Widget", Name: "Widget", Author: "Bob", Version: "3.0.0", URL: "https://t/widget"},
	}})
	t.Cleanup(func() {
		source.Register(thunderstore.Driver{})
		source.Register(nexussource.Driver{})
	})
	byRepo := framework.Mod{Key: "nexus-10-1", SourceKind: profile.KindNexus, SourceRepo: "alice/cool"}
	byRepo.Name, byRepo.Version = "Nexus Name", "1.0.0"
	byName := framework.Mod{Key: "nexus-11-1", SourceKind: profile.KindNexus}
	byName.Name, byName.Author, byName.Version = "widget", "bob", "1.0.0"
	got, _ := (&Service{}).sourceUpdates(t.Context(), "lethal-company", []framework.Mod{byRepo, byName}, nil)
	if len(got) != 2 {
		t.Fatalf("updates = %+v", got)
	}
	if got[0].Key != byRepo.Key || got[0].Version != "2.0.0" || got[0].Package != "Alice-Cool" || !got[0].Switch {
		t.Errorf("update by repo = %+v", got[0])
	}
	if got[1].Key != byName.Key || got[1].Version != "3.0.0" || got[1].Package != "Bob-Widget" || !got[1].Switch {
		t.Errorf("update by name and author = %+v", got[1])
	}
}

func TestThunderstoreUpdatesOfferNewerVersionsAndMarkSourceSwitches(t *testing.T) {
	// The game's other sources answer nothing, so the test never reaches the network.
	source.Register(fakeThunderstore{id: "nexus"})
	source.Register(fakeThunderstore{id: "thunderstore", items: []source.Item{
		{ID: "Alice-Cool", Name: "Cool", Author: "Alice", Version: "2.0.0", Repo: "alice/cool", URL: "https://t/cool"},
	}})
	t.Cleanup(func() {
		source.Register(thunderstore.Driver{})
		source.Register(nexussource.Driver{})
	})
	turns, nexusTurns := 0, 0
	s := &Service{Throttle: func(_ context.Context, src string) (func(), error) {
		turns++
		if src == profile.KindNexus {
			nexusTurns++
		}
		return func() {}, nil
	}}
	same := framework.Mod{Key: "a", SourceKind: profile.KindThunderstore, SourceName: "Alice-Cool", SourceVersion: "1.0.0"}
	same.Name, same.Version = "Cool", "1.0.0"
	viaRepo := framework.Mod{Key: "b", SourceKind: profile.KindGitHub, SourceRepo: "Alice/Cool"}
	viaRepo.Name, viaRepo.Version = "Other", "1.0.0"
	current := framework.Mod{Key: "c", SourceKind: profile.KindThunderstore, SourceName: "Alice-Cool", SourceVersion: "2.0.0"}
	current.Name, current.Version = "Cool", "2.0.0"
	fromNexus := framework.Mod{Key: "d", SourceKind: profile.KindNexus}
	fromNexus.Name, fromNexus.Version = "Nexus Mod", "1.0.0"
	// The package's own version, not a manifest that lags it, says whether a same-source mod is current.
	staleManifest := framework.Mod{Key: "e", SourceKind: profile.KindThunderstore, SourceName: "Alice-Cool", SourceVersion: "2.0.0"}
	staleManifest.Name, staleManifest.Version = "Cool", "1.9.0"
	got, _ := s.sourceUpdates(t.Context(), "lethal-company", []framework.Mod{same, viaRepo, current, fromNexus, staleManifest}, nil)
	if len(got) != 2 {
		t.Fatalf("updates = %+v", got)
	}
	if got[0].Key != "a" || got[0].Switch || got[0].Package != "Alice-Cool" || got[0].Source != "Thunderstore" {
		t.Errorf("same-source update = %+v", got[0])
	}
	if got[1].Key != "b" || !got[1].Switch {
		t.Errorf("cross-source update = %+v", got[1])
	}
	if turns == 0 {
		t.Error("searches did not wait for their source's turn")
	}
	if nexusTurns != 0 {
		t.Errorf("Nexus was searched %d times; its updates come from update keys", nexusTurns)
	}
	covered, _ := s.sourceUpdates(t.Context(), "lethal-company", []framework.Mod{viaRepo}, []Update{{Key: "b", Version: "2.0.0"}})
	if len(covered) != 0 {
		t.Errorf("an update already offered was offered again: %+v", covered)
	}
}

func TestNexusPageVersionDoesNotOutrankTheFiles(t *testing.T) {
	s := &Service{
		NexusPages: func(context.Context, string, []int) (map[int]nexusmods.Page, error) {
			return map[int]nexusmods.Page{10: {Version: "1.5", Available: true}, 11: {Version: "2.0", Available: true}}, nil
		},
		NexusFiles: func(context.Context, nexusmods.Title, []int) (map[int][]nexusmods.BatchFile, error) {
			return map[int][]nexusmods.BatchFile{
				10: {{FileID: 1, Name: "A", Version: "1.5", Category: "MAIN"}},
				11: {{FileID: 2, Name: "B", Version: "1.0", Category: "OLD_VERSION"}, {FileID: 3, Name: "B", Version: "2.0", Category: "MAIN"}},
			}, nil
		},
	}
	mk := func(key string, id int) framework.Mod {
		m := framework.Mod{Key: key, SourceKind: profile.KindNexus, SourceModID: id, SourceVersion: "1.0"}
		m.Name, m.Version = key, "1.0"
		return m
	}
	// The newest file is installed; the older copy's successor is installed beside it.
	got, _ := s.nexusPageUpdates(t.Context(), "stardew", []framework.Mod{mk("nexus-10-1", 10), mk("nexus-11-2", 11), mk("nexus-11-3", 11)}, nil)
	if len(got) != 0 {
		t.Fatalf("updates = %+v", got)
	}
	got, _ = s.nexusPageUpdates(t.Context(), "stardew", []framework.Mod{mk("nexus-11-2", 11)}, nil)
	if len(got) != 1 || got[0].FileID != 3 {
		t.Fatalf("updates = %+v", got)
	}
}

func TestNexusModsWithoutUpdateKeysAreAskedInOneBatch(t *testing.T) {
	asks := 0
	s := &Service{NexusPages: func(_ context.Context, game string, ids []int) (map[int]nexusmods.Page, error) {
		asks++
		if game != "lethal-company" || len(ids) != 3 {
			t.Errorf("asked %s %v", game, ids)
		}
		return map[int]nexusmods.Page{
			10: {Version: "1.2.0", Available: true},
			11: {Version: "9.0.0", Available: false},
			13: {Version: "soon", Available: true},
		}, nil
	}}
	mk := func(key string, id int, version string) framework.Mod {
		m := framework.Mod{Key: key, SourceKind: profile.KindNexus, SourceModID: id, SourceVersion: version}
		m.Name, m.Version = key, version
		return m
	}
	keyed := mk("keyed", 12, "1.0.0")
	keyed.UpdateKeys = []string{"Nexus:12"}
	got, _ := s.nexusPageUpdates(t.Context(), "lethal-company", []framework.Mod{
		mk("old", 10, "1.0.0"), mk("gone", 11, "1.0.0"), mk("same", 10, "1.2.0"), mk("unordered", 13, "1.0.0"), keyed,
	}, nil)
	if asks != 1 || len(got) != 1 || got[0].Key != "old" || got[0].Version != "1.2.0" || got[0].NexusID != 10 || got[0].Source != "Nexus" {
		t.Fatalf("asks = %d, updates = %+v", asks, got)
	}
}

type fakeListed struct {
	fakeThunderstore
	deps map[source.VersionRef][]string
}

func (f fakeListed) Dependencies(context.Context, string, string, []source.VersionRef) (map[source.VersionRef][]string, error) {
	return f.deps, nil
}

func TestUpdatesNameTheDependenciesTheNewVersionChanges(t *testing.T) {
	old, next := source.VersionRef{ID: "Alice-Cool", Version: "1.0.0"}, source.VersionRef{ID: "Alice-Cool", Version: "2.0.0"}
	source.Register(fakeThunderstore{id: "nexus"})
	base := fakeThunderstore{id: "thunderstore", items: []source.Item{{ID: "Alice-Cool", Name: "Cool", Author: "Alice", Version: "2.0.0"}}}
	source.Register(fakeListed{
		base,
		map[source.VersionRef][]string{
			old:  {"BepInEx-BepInExPack", "Bob-Lib", "Old-Gone"},
			next: {"bepinex-bepinexpack", "Bob-Lib", "New-Dep", "Another-Dep"},
		},
	})
	t.Cleanup(func() {
		source.Register(thunderstore.Driver{})
		source.Register(nexussource.Driver{})
	})
	m := framework.Mod{Key: "a", SourceKind: profile.KindThunderstore, SourceName: "Alice-Cool", SourceVersion: "1.0.0"}
	m.Name, m.Version = "Cool", "1.0.0"
	got, _ := (&Service{}).sourceUpdates(t.Context(), "lethal-company", []framework.Mod{m}, nil)
	if len(got) != 1 {
		t.Fatalf("updates = %+v", got)
	}
	if want := []string{"Another-Dep", "New-Dep"}; !slices.Equal(got[0].AddedDeps, want) {
		t.Errorf("added = %v, want %v", got[0].AddedDeps, want)
	}
	if want := []string{"Old-Gone"}; !slices.Equal(got[0].RemovedDeps, want) {
		t.Errorf("removed = %v, want %v", got[0].RemovedDeps, want)
	}
}

type fakeChecker struct {
	asked   *[][]source.InstalledFile
	filters *components.GameSource
	latest  map[string]source.Latest
	deps    map[source.VersionRef][]string
}

func (fakeChecker) ID() string              { return profile.KindModrinth }
func (fakeChecker) Name() string            { return "Modrinth" }
func (fakeChecker) Modes() []source.Acquire { return nil }
func (f fakeChecker) Latest(_ context.Context, src components.GameSource, _ string, files []source.InstalledFile) (map[string]source.Latest, error) {
	*f.asked = append(*f.asked, files)
	*f.filters = src
	return f.latest, nil
}

func (f fakeChecker) Dependencies(context.Context, string, string, []source.VersionRef) (map[source.VersionRef][]string, error) {
	return f.deps, nil
}

func TestModrinthUpdatesAreCheckedInOneBatch(t *testing.T) {
	var asked [][]source.InstalledFile
	var filters components.GameSource
	source.Register(fakeChecker{
		asked: &asked, filters: &filters,
		latest: map[string]source.Latest{
			"sha512:aa": {ProjectID: "AANobbMI", Version: "0.6.0", VersionID: "SoD3", URL: "https://modrinth.com/project/AANobbMI/version/SoD3"},
		},
		deps: map[source.VersionRef][]string{
			{ID: "AANobbMI", Version: "0.5.0"}: {"P1", "P8"},
			{ID: "AANobbMI", Version: "0.6.0"}: {"P1", "P9"},
		},
	})
	t.Cleanup(func() { source.Register(modrinth.Driver{}) })
	mk := func(key, digest, version string) framework.Mod {
		m := framework.Mod{Key: key, SourceKind: profile.KindModrinth, SourceName: key, SourceVersion: version, SourceDigest: digest}
		m.Name, m.Version = key, version
		return m
	}
	turns := 0
	s := &Service{Throttle: func(context.Context, string) (func(), error) { turns++; return func() {}, nil }}
	// No shipped game lists Modrinth yet, so the catalog entry is the test's own.
	src := components.GameSource{ID: profile.KindModrinth, Loaders: []string{"fabric"}, GameVersions: []string{"1.21"}}
	got, err := s.searchUpdates(t.Context(), "test-game", src, []framework.Mod{
		mk("sodium", "sha512:aa", "0.5.0"), mk("lithium", "sha512:bb", "1.0"), mk("nodigest", "", "1.0"),
	}, nil, nil)
	if err != nil || len(asked) != 1 || len(asked[0]) != 2 || turns != 1 {
		t.Fatalf("err %v, asked %v, turns %d", err, asked, turns)
	}
	if !slices.Equal(filters.Loaders, []string{"fabric"}) || !slices.Equal(filters.GameVersions, []string{"1.21"}) {
		t.Errorf("filters = %+v", filters)
	}
	want := Update{
		Key: "sodium", ID: mk("sodium", "", "").ModID(), Name: "sodium", Installed: "0.5.0", Version: "0.6.0", URL: "https://modrinth.com/project/AANobbMI/version/SoD3",
		Source: "Modrinth", Package: "AANobbMI", PackageSource: profile.KindModrinth, PackageVersion: "SoD3",
		AddedDeps: []string{"P9"}, RemovedDeps: []string{"P8"},
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("updates = %+v, want %+v", got, want)
	}
}

func TestGitHubInstalledModsGetTheirRepositorysNewerRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/me/broken/releases" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.URL.Path != "/repos/TheAnsuz/Lethal-Company-Configurable-Company-API/releases" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[
			{"tag_name":"3.8.0-beta","prerelease":true,"assets":[{"name":"github_release.zip"}]},
			{"tag_name":"3.7.0","html_url":"https://github.com/TheAnsuz/Lethal-Company-Configurable-Company-API/releases/tag/3.7.0","assets":[{"name":"github_release.zip"}]},
			{"tag_name":"3.6.0","assets":[{"name":"github_release.zip"}]}]`))
	}))
	t.Cleanup(srv.Close)
	turns := 0
	s := &Service{
		GitHub:   &github.Client{APIBase: srv.URL, CacheDir: t.TempDir()},
		Throttle: func(context.Context, string) (func(), error) { turns++; return func() {}, nil },
	}
	cc := framework.Mod{Key: "gh", SourceKind: profile.KindGitHub, SourceRepo: "TheAnsuz/Lethal-Company-Configurable-Company-API", SourceVersion: "3.6.0"}
	cc.Name, cc.Version = "Amrv.ConfigurableCompany", "3.6.0"
	got, _ := s.githubUpdates(t.Context(), []framework.Mod{cc}, nil)
	if len(got) != 1 || got[0].Version != "3.7.0" || got[0].URL != "https://github.com/TheAnsuz/Lethal-Company-Configurable-Company-API/releases/tag/3.7.0" || got[0].GitHubRepo != cc.SourceRepo || got[0].Source != "GitHub" || turns != 1 {
		t.Fatalf("updates = %+v, turns %d", got, turns)
	}
	if again, _ := s.githubUpdates(t.Context(), []framework.Mod{cc}, got); len(again) != 0 {
		t.Fatalf("an update already offered was offered again: %+v", again)
	}
	gone, broken := cc, cc
	gone.Key, gone.SourceRepo, broken.Key, broken.SourceRepo = "gone", "me/gone", "broken", "me/broken"
	if got, failed := s.githubUpdates(t.Context(), []framework.Mod{gone, cc}, nil); len(got) != 1 || failed {
		t.Fatalf("a deleted repository hid the rest: %+v, failed %v", got, failed)
	}
	if _, failed := s.githubUpdates(t.Context(), []framework.Mod{broken}, nil); !failed {
		t.Fatal("a failing site read as no updates")
	}
}

// blockingSource answers a search only once every stage of the update check has begun.
type blockingSource struct {
	fakeThunderstore
	arrive func()
}

func (b blockingSource) Search(ctx context.Context, q source.Query) (source.Page, error) {
	b.arrive()
	return b.fakeThunderstore.Search(ctx, q)
}

func TestSourceUpdateStagesOverlapAndMergeInTheSerialOrder(t *testing.T) {
	var arrived atomic.Int32
	all := make(chan struct{})
	arrive := func() {
		if arrived.Add(1) == 3 {
			close(all)
		}
		select {
		case <-all:
		case <-time.After(30 * time.Second):
			t.Error("a stage never overlapped the others")
		}
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		arrive()
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(api.Close)
	source.Register(fakeThunderstore{id: "nexus"})
	source.Register(blockingSource{arrive: arrive, id: "thunderstore", items: []source.Item{
		{ID: "Alice-Cool", Name: "Cool", Author: "Alice", Version: "2.0.0", URL: "https://t/cool"},
		{ID: "Bob-Widget", Name: "Widget", Author: "Bob", Version: "3.0.0", URL: "https://t/widget"},
	}})
	t.Cleanup(func() {
		source.Register(thunderstore.Driver{})
		source.Register(nexussource.Driver{})
	})
	s := &Service{
		GitHub: &github.Client{HTTP: api.Client(), APIBase: api.URL, CacheDir: t.TempDir()},
		NexusPages: func(context.Context, string, []int) (map[int]nexusmods.Page, error) {
			arrive()
			return map[int]nexusmods.Page{10: {Version: "3.0.0", Available: true}}, nil
		},
	}
	// widget is on Nexus (page 3.0.0) and also listed by Thunderstore at 3.0.0, which the Nexus update covers.
	widget := framework.Mod{Key: "nexus-10-1", SourceKind: profile.KindNexus, SourceModID: 10, SourceVersion: "1.0.0"}
	widget.Name, widget.Author, widget.Version = "Widget", "Bob", "1.0.0"
	cool := framework.Mod{Key: "a", SourceKind: profile.KindThunderstore, SourceName: "Alice-Cool", SourceVersion: "1.0.0"}
	cool.Name, cool.Version = "Cool", "1.0.0"
	repo := framework.Mod{Key: "gh-1", SourceKind: profile.KindGitHub, SourceRepo: "me/tool"}
	repo.Name, repo.Version = "Tool", "1.0.0"
	got, _ := s.sourceUpdates(t.Context(), "lethal-company", []framework.Mod{cool, widget, repo}, nil)
	if len(got) != 2 || got[0].Key != widget.Key || got[0].Source != "Nexus" || got[1].Key != "a" || got[1].Version != "2.0.0" {
		t.Fatalf("updates = %+v, want the Nexus update then Cool's", got)
	}
}
