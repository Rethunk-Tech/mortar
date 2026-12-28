package packsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tstore "github.com/Rethunk-Tech/go-thunderstore"
	"github.com/Rethunk-Tech/mortar/internal/datadir/datadirtest"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
	"github.com/zalando/go-keyring"
)

func TestExportModpackReimportsAsTheSamePackages(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "BepInEx", "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BepInEx", "config", "ainavt.lc.lethalconfig.cfg"), []byte("[General]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := func(name, version string) profile.Entry {
		return profile.Entry{
			Source: profile.Source{Kind: profile.KindThunderstore, Name: name, Version: version},
			Mods:   []profile.Component{{ID: mod.NewID(mod.FormatThunderstore, name)}},
		}
	}
	off := ts("Alice-Quiet", "0.1.0")
	off.Disabled = []mod.ID{off.Mods[0].ID}
	ps := &fakeProfiles{dir: dir, list: []profile.Profile{{ID: "p1", Name: "Friday Night!", Entries: []profile.Entry{
		ts("AinaVT-LethalConfig", "1.4.6"),
		ts("notnotnotswipez-MoreCompany", "1.14.0"),
		off,
		{Source: profile.Source{Kind: profile.KindNexus, ModID: 7}, Mods: []profile.Component{{Name: "Nexus Thing"}}},
		{Source: profile.Source{Kind: profile.SourceMortar, Name: "Mortar"}},
	}}}}
	s := &Service{Profiles: ps}
	dest := filepath.Join(t.TempDir(), "pack.zip")
	res, err := s.ExportModpack("lethal-company", "p1", dest, ModpackOptions{Name: "Friday_Night", Version: "1.0.0", Configs: []string{"ainavt.lc.lethalconfig.cfg"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.LeftOut, []string{"Nexus Thing"}) || !slices.Equal(res.Disabled, []string{"Alice-Quiet"}) || res.Configs != 1 {
		t.Fatalf("result %+v", res)
	}

	pv, err := s.read(t.Context(), dest)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range pv.Packages {
		got = append(got, p.Native+"-"+p.Version)
	}
	if pv.Name != "Friday_Night" || !slices.Equal(got, res.Dependencies) || len(got) != 2 || len(pv.Configs) != 1 {
		t.Fatalf("re-imported %+v, want %v", pv, res.Dependencies)
	}
}

func TestExportR2zReimportsAsTheSameModList(t *testing.T) {
	off := profile.Entry{
		Source: profile.Source{Kind: profile.KindThunderstore, Name: "Alice-Quiet", Version: "0.1.0"},
		Mods:   []profile.Component{{ID: mod.NewID(mod.FormatThunderstore, "Alice-Quiet")}},
	}
	off.Disabled = []mod.ID{off.Mods[0].ID}
	ps := &fakeProfiles{list: []profile.Profile{{ID: "p1", Name: "Friends", Entries: []profile.Entry{
		{Source: profile.Source{Kind: profile.KindThunderstore, Name: "AinaVT-LethalConfig", Version: "1.4.6"}},
		off,
	}}}}
	s := &Service{Profiles: ps}
	dest := filepath.Join(t.TempDir(), "friends.r2z")
	if _, err := s.ExportR2z("lethal-company", "p1", dest); err != nil {
		t.Fatal(err)
	}
	pv, err := s.read(t.Context(), dest)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(pv.Packages))
	for _, p := range pv.Packages {
		mark := ""
		if p.Disabled {
			mark = " off"
		}
		got = append(got, p.Native+"-"+p.Version+mark)
	}
	want := []string{"AinaVT-LethalConfig-1.4.6", "Alice-Quiet-0.1.0 off"}
	if pv.Name != "Friends" || !slices.Equal(got, want) {
		t.Fatalf("re-imported %+v", pv)
	}
}

func TestModpackFormSuggestsABumpAndChangelogAgainstTheLastExport(t *testing.T) {
	ts := func(name, version string) profile.Entry {
		return profile.Entry{
			Source: profile.Source{Kind: profile.KindThunderstore, Name: name, Version: version},
			Mods:   []profile.Component{{ID: mod.NewID(mod.FormatThunderstore, name)}},
		}
	}
	off := ts("Alice-Quiet", "0.1.0")
	off.Disabled = []mod.ID{off.Mods[0].ID}
	ps := &fakeProfiles{dir: t.TempDir(), list: []profile.Profile{{ID: "p1", Name: "Friends", Entries: []profile.Entry{ts("A-One", "1.0.0"), ts("B-Two", "1.0.0"), off}}}}
	s := &Service{Profiles: ps}
	first, err := s.ModpackForm("lethal-company", "p1")
	if err != nil || first.Options.Version != "1.0.0" || first.Options.Changelog != "" || !slices.Equal(first.Disabled, []string{"Alice-Quiet"}) {
		t.Fatalf("first form %+v, %v", first, err)
	}
	if _, err := s.ExportModpack("lethal-company", "p1", filepath.Join(t.TempDir(), "a.zip"), ModpackOptions{Name: "Friends", Version: "1.0.0", Author: "Me"}); err != nil {
		t.Fatal(err)
	}
	ps.list[0].Entries = []profile.Entry{ts("A-One", "1.1.0"), ts("C-Three", "2.0.0"), off}
	next, err := s.ModpackForm("lethal-company", "p1")
	if err != nil || next.Options.Version != "1.0.1" || next.Options.Author != "Me" || next.LastVersion != "1.0.0" {
		t.Fatalf("next form %+v, %v", next, err)
	}
	for _, want := range []string{"## 1.0.1", "- Updated A-One from 1.0.0 to 1.1.0", "- Added C-Three 2.0.0", "- Removed B-Two"} {
		if !strings.Contains(next.Options.Changelog, want) {
			t.Errorf("changelog lacks %q:\n%s", want, next.Options.Changelog)
		}
	}
	withOff, err := s.ModpackChangelog("lethal-company", "p1", "1.0.1", true)
	if err != nil || !strings.Contains(withOff, "- Added Alice-Quiet 0.1.0") {
		t.Errorf("switched-off package missing from %q, %v", withOff, err)
	}
	bad := filepath.Join(t.TempDir(), "icon.png")
	if err := os.WriteFile(bad, []byte("not a png"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, o := range []ModpackOptions{{Name: "x y", Version: "1.0.0"}, {Name: "x", Version: "1.0"}, {Name: "x", Version: "1.0.0", IconPath: bad}, {Name: "x", Version: "1.0.0", Configs: []string{"../x"}}} {
		if _, err := s.ExportModpack("lethal-company", "p1", filepath.Join(t.TempDir(), "b.zip"), o); err == nil {
			t.Errorf("exported with %+v", o)
		}
	}
}

func TestModpackLeavesDevHelpersOut(t *testing.T) {
	ts := func(name string, dev bool) profile.Entry {
		return profile.Entry{Source: profile.Source{Kind: profile.KindThunderstore, Name: name, Version: "1.0.0"}, DevOnly: dev}
	}
	res := modpackPackages(profile.Profile{Entries: []profile.Entry{ts("A-Real", false), ts("A-Helper", true)}}, false)
	if len(res.Dependencies) != 1 || res.Dependencies[0] != "A-Real-1.0.0" {
		t.Fatalf("dependencies = %v", res.Dependencies)
	}
}

func TestUploadModpackExportsThenSendsAndSubmits(t *testing.T) {
	datadirtest.Use(t, t.TempDir())
	keyring.MockInit()
	var calls []string
	var zipped int
	var fail bool
	var submitted map[string]any
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/initiate-upload/"):
			var started struct {
				Size int `json:"file_size_bytes"`
			}
			_ = json.Unmarshal(body, &started)
			_, _ = fmt.Fprintf(w, `{"user_media":{"uuid":"0f8fad5b-d9cb-469f-a165-70867728950e"},"upload_urls":[{"part_number":1,"url":"%s/part/1","offset":0,"length":%d}]}`, srv.URL, started.Size)
		case r.URL.Path == "/part/1":
			zipped = len(body)
			w.Header().Set("ETag", `"e1"`)
		case strings.HasSuffix(r.URL.Path, "/submission/submit/"):
			if fail {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.Unmarshal(body, &submitted)
			_, _ = w.Write([]byte(`{"available_communities":[{"url":"https://thunderstore.io/c/lethal-company/p/Ab/Friday_Night/"}]}`))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	ps := &fakeProfiles{dir: dir, list: []profile.Profile{{ID: "p1", Name: "Friday", Entries: []profile.Entry{{
		Source: profile.Source{Kind: profile.KindThunderstore, Name: "AinaVT-LethalConfig", Version: "1.4.6"},
		Mods:   []profile.Component{{ID: mod.NewID(mod.FormatThunderstore, "AinaVT-LethalConfig")}},
	}}}}}
	s := &Service{Profiles: ps, HTTP: srv.Client(), ThunderstoreURL: srv.URL + "/"}
	o := ModpackOptions{Name: "Friday_Night", Author: "Me", Version: "1.0.0"}

	_, err := s.UploadModpack(t.Context(), "lethal-company", "p1", o, "Ab", []string{"modpacks"})
	if usererr.KindOf(err) != usererr.Permission || len(calls) != 0 {
		t.Fatalf("without a token: err = %v, calls = %v", err, calls)
	}
	if err := s.SetThunderstoreToken("Ab", "tok"); err != nil {
		t.Fatal(err)
	}
	fail = true
	if _, err := s.UploadModpack(t.Context(), "lethal-company", "p1", o, "Ab", []string{"modpacks"}); err == nil || len(ps.drafts) != 0 {
		t.Fatalf("a failed upload: err = %v, drafts %d", err, len(ps.drafts))
	}
	fail, calls = false, nil
	page, err := s.UploadModpack(t.Context(), "lethal-company", "p1", o, "Ab", []string{"modpacks"})
	if err != nil || page != "https://thunderstore.io/c/lethal-company/p/Ab/Friday_Night/" {
		t.Fatalf("page = %q, %v", page, err)
	}
	if zipped == 0 || len(ps.drafts) != 1 || submitted["author_name"] != "Ab" || ps.drafts[0].Author != "Me" || ps.drafts[0].Team != "Ab" || fmt.Sprint(submitted["community_categories"]) != "map[lethal-company:[modpacks]]" {
		t.Errorf("zipped %d, drafts %d, submitted %v", zipped, len(ps.drafts), submitted)
	}
	if want := []string{"/api/experimental/usermedia/initiate-upload/", "/part/1", "/api/experimental/usermedia/0f8fad5b-d9cb-469f-a165-70867728950e/finish-upload/", "/api/experimental/submission/submit/"}; !slices.Equal(calls, want) {
		t.Errorf("calls = %v", calls)
	}
	ps.draftErr = errors.New("disk full")
	if page, err := s.UploadModpack(t.Context(), "lethal-company", "p1", o, "Ab", nil); err != nil || page == "" {
		t.Errorf("an unsaved draft lost the page: %q, %v", page, err)
	}
}

func TestUploadModpackRefusesBeforeSendingAnything(t *testing.T) {
	keyring.MockInit()
	s := &Service{}
	o := ModpackOptions{Name: "Pack", Version: "1.0.0"}
	for _, c := range []struct {
		game, team string
		want       usererr.Kind
	}{
		{"no-such-game", "Ab", usererr.Invalid},
		{"lethal-company", "", usererr.Invalid},
		{"lethal-company", "Ab", usererr.Permission},
	} {
		if _, err := s.UploadModpack(t.Context(), c.game, "p1", o, c.team, nil); usererr.KindOf(err) != c.want {
			t.Errorf("%s/%q: err = %v", c.game, c.team, err)
		}
	}
	if s.HasThunderstoreToken("Ab") {
		t.Fatal("token before it was set")
	}
	if err := s.SetThunderstoreToken("Ab", "tok"); err != nil || !s.HasThunderstoreToken("Ab") {
		t.Fatalf("set: %v", err)
	}
	if err := s.ForgetThunderstoreToken("Ab"); err != nil || s.HasThunderstoreToken("Ab") {
		t.Fatalf("forget: %v", err)
	}
}

func TestThunderstoreCategoriesAreAskedOncePerCommunityUntilTheyExpire(t *testing.T) {
	var asked int
	s := &Service{Categories: func(context.Context, string) ([]tstore.Category, error) {
		asked++
		return []tstore.Category{{Slug: "mods", Name: "Mods"}}, nil
	}}
	if _, err := s.ThunderstoreCategories(t.Context(), "no-such-game"); usererr.KindOf(err) != usererr.Invalid {
		t.Errorf("a game with no community: %v", err)
	}
	for range 2 {
		got, err := s.ThunderstoreCategories(t.Context(), "lethal-company")
		if err != nil || len(got) != 1 || got[0].Slug != "mods" {
			t.Fatalf("categories = %v, %v", got, err)
		}
	}
	if asked != 1 {
		t.Fatalf("asked %d times, want 1", asked)
	}
	for k, e := range s.catList {
		e.until = time.Now().Add(-time.Second)
		s.catList[k] = e
	}
	_, _ = s.ThunderstoreCategories(t.Context(), "lethal-company")
	if asked != 2 {
		t.Fatalf("an expired list was reused: asked %d", asked)
	}
}
