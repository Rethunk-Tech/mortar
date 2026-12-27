package curseforge

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/source"
)

func countingDriver(t *testing.T, classes []string, rows int, requests *atomic.Int64) Driver {
	t.Helper()
	return pagedDriver(t, classes,
		func(http.ResponseWriter, *http.Request) bool { requests.Add(1); return false },
		func(url.Values) int { return rows },
		func(q url.Values, i int) string {
			return `{"id":` + classNumber(q) + strconv.Itoa(i) + `,"name":"m","downloadCount":` + strconv.Itoa(100000-i) + `}`
		})
}

func TestNextMergedPageCostsAtMostOneRequestPerClass(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	classes := []string{"1", "2", "3"}
	d := countingDriver(t, classes, 900, &requests)
	q := source.Query{Game: "g", Key: "1", Sort: source.SortDownloads, Page: source.FirstPage}
	if _, err := d.Search(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	first := requests.Load()
	q.Page++
	page2, err := d.Search(t.Context(), q)
	if err != nil || len(page2.Items) != source.PageSize {
		t.Fatalf("%+v %v", page2, err)
	}
	if next := requests.Load() - first; next > int64(len(classes)) {
		t.Fatalf("the next page took %d requests, want at most %d", next, len(classes))
	}
	q.Page--
	before := requests.Load()
	if _, err := d.Search(t.Context(), q); err != nil || requests.Load() != before {
		t.Fatalf("a page already held cost %d requests: %v", requests.Load()-before, err)
	}
}

func TestMergedSearchStopsAtTheDepthCap(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	d := countingDriver(t, []string{"1", "2"}, 9000, &requests)
	last := mergedCap/source.PageSize - 1
	page, err := d.Search(t.Context(), source.Query{Game: "g", Key: "1", Sort: source.SortDownloads, Page: source.FirstPage + last})
	if err != nil || len(page.Items) != source.PageSize || page.Total != mergedCap {
		t.Fatalf("last page: %d items, total %d, %v", len(page.Items), page.Total, err)
	}
	before := requests.Load()
	past, err := d.Search(t.Context(), source.Query{Game: "g", Key: "1", Sort: source.SortDownloads, Page: source.FirstPage + last + 1})
	if err != nil || len(past.Items) != 0 || past.Total != mergedCap || requests.Load() != before {
		t.Fatalf("past the cap: %+v, %d requests, %v", past, requests.Load()-before, err)
	}
}

func TestProjectNameIsReadOnceAndKept(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/mods" || r.Header.Get("X-Api-Key") != "k" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":309243,"name":"Content Patcher"},{"id":7,"name":"Seven"}]}`))
	}))
	t.Cleanup(srv.Close)
	d := Driver{URL: srv.URL, Key: func() string { return "k" }}
	for range 2 {
		names, err := d.ProjectNames(t.Context(), []string{"309243", "7"})
		if err != nil || names["309243"] != "Content Patcher" || names["7"] != "Seven" {
			t.Fatalf("%v %v", names, err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("%d requests for two projects asked twice", requests.Load())
	}
}

func TestMergedSearchAnswersWithTheClassesThatAnswered(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/categories" {
			if q.Get("classesOnly") != "true" {
				t.Errorf("categories params %v", q)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"Mods"},{"id":2,"name":"Create a Sim"}]}`))
			return
		}
		if q.Get("classId") == "2" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":` + classNumber(q) + `1,"name":"m","downloadCount":5}],"pagination":{"totalCount":1}}`))
	}))
	t.Cleanup(srv.Close)
	gs := components.GameSource{ID: "curseforge", Key: "1", GameID: 7, Classes: []string{"1", "2", "3"}}
	d := Driver{URL: srv.URL, Key: func() string { return "k" }, GameSource: func(string) (components.GameSource, bool) { return gs, true }}
	page, err := d.Search(t.Context(), source.Query{Game: "g", Key: "1", Sort: source.SortDownloads})
	if err != nil || len(page.Items) != 2 || page.Total != 2 || len(page.Failed) != 1 || page.Failed[0] != "CurseForge (Create a Sim)" {
		t.Fatalf("%+v %v", page, err)
	}
	gs.Classes = []string{"2", "2"}
	if _, err := d.Search(t.Context(), source.Query{Game: "g", Key: "1"}); err == nil {
		t.Fatal("every class failing must fail the search")
	}
}
