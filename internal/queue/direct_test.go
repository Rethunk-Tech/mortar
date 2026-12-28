package queue

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/go-vintagestory/moddb"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

func TestVerifyDigestSHA512(t *testing.T) {
	t.Parallel()
	sum := sha512.Sum512([]byte("abc"))
	p := writeFile(t, "abc")
	if err := verifyDigest(p, "SHA512:"+hex.EncodeToString(sum[:])); err != nil {
		t.Errorf("matching digest: %v", err)
	}
	if err := verifyDigest(p, "sha512:00"); err == nil {
		t.Error("a wrong digest passed")
	}
	if err := verifyDigest(p, "md5:900150983cd24fb0d6963f7d28e17f72"); err != nil {
		t.Errorf("matching MD5: %v", err)
	}
	if err := verifyDigest(p, "md5:00"); err == nil {
		t.Error("a wrong MD5 passed")
	}
}

// resolveAll adds reqs and looks every queued package up, as the workers do.
func resolveAll(t *testing.T, s *Service, reqs ...Request) {
	t.Helper()
	if _, err := s.add(t.Context(), reqs, nil); err != nil {
		t.Fatal(err)
	}
	for {
		i := slices.IndexFunc(s.items, func(it *Item) bool { return it.State == StateQueued && unresolved(it) })
		if i < 0 {
			return
		}
		it := *s.items[i]
		s.settle(it.ID, s.resolvePackage(t.Context(), it))
	}
}

func direct(t *testing.T, d Deps) *Service {
	t.Helper()
	d.Dir = t.TempDir()
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.FlushHistory(); s.flushQueue() })
	return s
}

func TestABadDirectModFailsAloneAndDependenciesQueueOnce(t *testing.T) {
	t.Parallel()
	files := map[string]DirectFile{
		"root": {Version: "2", URL: "u/root", Digest: "sha512:aa", Dependencies: []DirectRef{{ID: "a", Version: "1"}, {ID: "b"}}},
		"a":    {Version: "1", URL: "u/a", Dependencies: []DirectRef{{ID: "b"}, {ID: "root"}}},
		"b":    {Version: "5", URL: "u/b"},
	}
	s := direct(t, Deps{Direct: func(_ context.Context, _, id, _ string, _ components.GameSource) (DirectFile, error) {
		f, ok := files[id]
		if !ok {
			return DirectFile{}, usererr.New(usererr.NotFound, "gone")
		}
		return f, nil
	}})
	req := Request{Kind: KindInstall, Game: "g", Profile: "p", Source: "modrinth"}
	root, gone := req, req
	root.Package, root.Name, gone.Package = "root", "Root", "gone"
	resolveAll(t, s, root, gone)
	var got []string
	for _, it := range s.State().Items {
		got = append(got, it.Package+" "+it.State+" "+it.URL)
	}
	want := []string{"a queued u/a", "b queued u/b", "root queued u/root", "gone failed "}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestRetryLooksTheAddressUpAgain(t *testing.T) {
	t.Parallel()
	var asked []string
	s := direct(t, Deps{Direct: func(_ context.Context, _, _, version string, _ components.GameSource) (DirectFile, error) {
		asked = append(asked, version)
		return DirectFile{Version: "Content Patcher 2.9.1", FileID: 777, URL: "u", Dependencies: []DirectRef{{ID: "dep"}}}, nil
	}})
	resolveAll(t, s, Request{Kind: KindInstall, Game: "g", Profile: "p", Source: "curseforge", Package: "309243", PackageFile: 555, RootOnly: true})
	id := s.items[0].ID
	s.endWith(id, StateFailed, "", StateQueued)
	s.Retry(id)
	if it := s.items[0]; it.URL != "" || !unresolved(it) {
		t.Fatalf("retry kept %q", it.URL)
	}
	if err := s.resolvePackage(t.Context(), *s.items[0]); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"555", "777"}) || len(s.items) != 1 {
		t.Fatalf("asked %v, %d items", asked, len(s.items))
	}
}

func TestOneBatchAnswersEveryWaitingModItCan(t *testing.T) {
	t.Parallel()
	var batches, singles int
	var opened string
	s := direct(t, Deps{
		OpenURL: func(u string) error { opened = u; return nil },
		DirectBatch: func(_ context.Context, _ string, refs []DirectRef, _ components.GameSource) (map[string]DirectFile, error) {
			batches++
			return map[string]DirectFile{refs[0].ID: {URL: "u"}, refs[1].ID: {URL: "u"}}, nil
		},
		Direct: func(context.Context, string, string, string, components.GameSource) (DirectFile, error) {
			singles++
			return DirectFile{}, &curseforge.NotDistributableError{Mod: "Shut", PageURL: "https://www.curseforge.com/projects/20"}
		},
	})
	req := Request{Kind: KindInstall, Game: "g", Profile: "p", Source: "curseforge"}
	a, b, c := req, req, req
	a.Package, b.Package, c.Package = "1", "2", "20"
	resolveAll(t, s, a, b, c)
	last := s.State().Items[2]
	if batches != 1 || singles != 1 || opened != "" || last.State != StateFailed || !strings.Contains(last.Error, "Shut") {
		t.Fatalf("batches %d, singles %d, opened %q, %+v", batches, singles, opened, last)
	}
}

func TestAModDBIDIsAValidDirectPackage(t *testing.T) {
	t.Parallel()
	r := Request{Game: "vintage-story", Profile: "p", Source: "vsmoddb", Package: moddb.ID(890, 4405)}
	if !r.valid() {
		t.Fatalf("%q was refused", r.Package)
	}
}
