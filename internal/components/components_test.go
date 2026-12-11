package components

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Rethunk-Tech/go-safefs/diskcache"
	"github.com/Rethunk-Tech/go-semverish"
	"github.com/Rethunk-Tech/mortar/internal/appversion"
	"github.com/Rethunk-Tech/mortar/internal/meta"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

func signedManifest(t *testing.T, serial uint64, public ed25519.PrivateKey) ([]byte, []byte) {
	t.Helper()
	m := Manifest{
		Serial: serial,
		Games:  []GameInfo{{ID: "stardew", Name: "Stardew Valley", Marker: "m", Deploy: DeployProfile, Loaders: []GameLoader{{ID: "smapi"}}}},
		Components: []Component{{
			Game: "stardew", Name: "bridge", Kind: "bridge",
			Source: Source{Host: "github.com", Owner: "Rethunk-Tech", Repo: "mortar-smapi-bridge"},
			Tag:    "v1.1.0", Asset: "bridge.zip", Version: "1.1.0",
			SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		}},
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return body, ed25519.Sign(public, body)
}

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return public, private
}

// signedServer serves body and its signature where Load looks for them and returns a client pointed at it.
func signedServer(t *testing.T, body, signature []byte) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCatalogFiles(w, r, body, signature)
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.Client())
	client.ManifestURL = server.URL + "/components.json"
	return client
}

func writeCatalogFiles(w http.ResponseWriter, r *http.Request, body, signature []byte) {
	switch r.URL.Path {
	case "/components.json.sig":
		_, _ = w.Write(signature)
	case "/components.json":
		_, _ = w.Write(body)
	default:
		http.NotFound(w, r)
	}
}

func TestVerifySignature(t *testing.T) {
	public, private := newKey(t)
	body, signature := signedManifest(t, 1, private)
	if err := Verify(body, signature, public); err != nil {
		t.Fatalf("valid signature: %v", err)
	}
	tampered := append([]byte(nil), body...)
	tampered[0] ^= 1
	if err := Verify(tampered, signature, public); err == nil {
		t.Fatal("tampered manifest was accepted")
	}
	wrong, _ := newKey(t)
	if err := Verify(body, signature, wrong); err == nil {
		t.Fatal("signature verified with the wrong key")
	}
}

func TestManifestRejectsUntrustedHost(t *testing.T) {
	m := Manifest{
		Serial: 1,
		Components: []Component{{
			Game: "stardew", Name: "bridge", Kind: "bridge",
			Source: Source{Host: "example.com", Owner: "a", Repo: "b"},
			Tag:    "v1", Asset: "bridge.zip", Version: "1", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		}},
	}
	if err := m.Validate(); err == nil {
		t.Fatal("manifest accepted a source outside the allowlist")
	}
}

func TestLoadRefusesSerialRollbackAndKeepsCachedManifest(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	body, signature := signedManifest(t, base+2, private)
	rollback, rollbackSignature := signedManifest(t, base+1, private)
	serveRollback := false
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			// Newest first, as GitHub lists them: an app release, a draft and an older schema's components-<serial> release
			// come before the newest manifest.
			_, _ = fmt.Fprintf(w, `[{"tag_name":"v9.9.9","assets":[{"name":"components.json","browser_download_url":"%[1]s/wrong"}]},
				{"tag_name":"components-v2-9","draft":true,"assets":[{"name":"components.json","browser_download_url":"%[1]s/wrong"}]},
				{"tag_name":"components-8","assets":[{"name":"components.json","browser_download_url":"%[1]s/wrong"}]},
				{"tag_name":"components-v2-2","assets":[{"name":"components.json","browser_download_url":"%[1]s/components.json"}]}]`, server.URL)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/wrong") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/components.json.sig" {
			if serveRollback {
				_, _ = w.Write(rollbackSignature)
			} else {
				_, _ = w.Write(signature)
			}
			return
		}
		if r.URL.Path != "/components.json" {
			http.NotFound(w, r)
			return
		}
		if serveRollback {
			_, _ = w.Write(rollback)
		} else {
			_, _ = w.Write(body)
		}
	}))
	t.Cleanup(server.Close)
	now := time.Now()
	cache := &meta.Client{CacheDir: t.TempDir(), Now: func() time.Time { return now }}
	client := NewClient(server.Client())
	client.ReleasesURL = server.URL + "/releases"
	if manifest, err := client.Load(t.Context(), cache, public); err != nil || manifest.Serial != base+2 {
		t.Fatalf("initial manifest = %#v, %v", manifest, err)
	}
	now = now.Add(25 * time.Hour)
	serveRollback = true
	manifest, err := client.Load(t.Context(), cache, public)
	if manifest.Serial != base+2 {
		t.Fatalf("rollback replaced cached serial: %d", manifest.Serial)
	}
	if !errors.Is(err, ErrRollback) || errors.Is(err, ErrBadSignature) {
		t.Fatalf("serial rollback reported as %v, want ErrRollback", err)
	}
	// The same serial again is a routine refresh, not a rollback.
	now = now.Add(25 * time.Hour)
	serveRollback = false
	if manifest, err := client.Load(t.Context(), cache, public); err != nil || manifest.Serial != base+2 {
		t.Fatalf("same-serial refresh = %d, %v", manifest.Serial, err)
	}
}

func TestUseCachedSelectsAVerifiedCacheNoOlderThanTheBundledManifest(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	cache := &meta.Client{CacheDir: t.TempDir()}
	if NewClient(nil).UseCached(cache, public) {
		t.Fatal("an empty cache was selected")
	}
	body, signature := signedManifest(t, base+1, private)
	if _, err := signedServer(t, body, signature).Load(t.Context(), cache, public); err != nil {
		t.Fatal(err)
	}
	client := NewClient(nil)
	if !client.UseCached(cache, public) || client.Manifest().Serial != base+1 {
		t.Fatalf("cached manifest not selected: serial %d", client.Manifest().Serial)
	}
	wrong, _ := newKey(t)
	if NewClient(nil).UseCached(cache, wrong) {
		t.Fatal("a cache signed by another key was selected")
	}
	old := &meta.Client{CacheDir: t.TempDir()}
	body, signature = signedManifest(t, base-1, private)
	// Load refuses an older serial, so the stale entry is written as an earlier build would have left it.
	if _, err := diskcache.CachedStamped(old.Cache(), cacheName, appversion.Build(), day, func() (cachedManifest, error) {
		return cachedManifest{Manifest: body, Signature: signature}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if NewClient(nil).UseCached(old, public) {
		t.Fatal("a cache older than the bundled manifest was selected")
	}
}

func TestLoadTellsABadSignatureFromAnUnavailableManifest(t *testing.T) {
	public, private := newKey(t)
	body, signature := signedManifest(t, bundledSerial(t)+1, private)
	signature[0] ^= 0xff
	missing := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case missing:
			http.NotFound(w, r)
		case r.URL.Path == "/components.json.sig":
			_, _ = w.Write(signature)
		case r.URL.Path == "/components.json":
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.Client())
	client.ManifestURL = server.URL + "/components.json"
	if _, err := client.Load(t.Context(), nil, public); !errors.Is(err, ErrBadSignature) || errors.Is(err, ErrRollback) {
		t.Fatalf("tampered signature reported as %v, want ErrBadSignature", err)
	}
	missing = true
	if _, err := client.Load(t.Context(), nil, public); err == nil || errors.Is(err, ErrBadSignature) || errors.Is(err, ErrRollback) {
		t.Fatalf("missing manifest reported as %v, want a plain failure", err)
	}
}

func TestDownloadHashMismatchKeepsCurrentVersion(t *testing.T) {
	body := []byte("new but wrong")
	sum := sha256.Sum256([]byte("expected"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.Client())
	client.GitHubBaseURL = server.URL
	dest := filepath.Join(t.TempDir(), "bridge.zip")
	if err := os.WriteFile(dest, []byte("current"), 0o600); err != nil {
		t.Fatal(err)
	}
	component := Component{
		Game: "stardew", Name: "bridge", Kind: "bridge",
		Source: Source{Host: "github.com", Owner: "a", Repo: "b"},
		Tag:    "v1", Asset: "bridge.zip", Version: "1",
		SHA256: fmtSHA(sum),
	}
	if err := client.Download(t.Context(), component, dest); err == nil {
		t.Fatal("accepted a mismatched component")
	}
	got, err := os.ReadFile(filepath.Clean(dest))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "current" {
		t.Fatalf("current component changed to %q", got)
	}
}

func TestOfflineFirstRunUsesBundledManifest(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client := NewClient(http.DefaultClient)
	client.ManifestURL = server.URL + "/components.json"
	manifest, err := client.Load(t.Context(), &meta.Client{CacheDir: t.TempDir()}, []byte("not a key"))
	if manifest.Serial == 0 {
		t.Fatal("offline load returned no bundled manifest")
	}
	if err == nil {
		t.Fatal("offline load unexpectedly fetched a manifest")
	}
}

func fmtSHA(sum [sha256.Size]byte) string {
	const hex = "0123456789abcdef"
	out := make([]byte, len(sum)*2)
	for i, b := range sum {
		out[i*2] = hex[b>>4]
		out[i*2+1] = hex[b&15]
	}
	return string(out)
}

func bundledSerial(t *testing.T) uint64 {
	t.Helper()
	bundled, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	return bundled.Serial
}

func TestLoadRefusesManifestOlderThanBundled(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	body, signature := signedManifest(t, base-1, private)
	client := signedServer(t, body, signature)
	manifest, err := client.Load(t.Context(), nil, public)
	if err == nil || manifest.Serial != base {
		t.Fatalf("older signed manifest = serial %d, %v; want the bundled serial %d and an error", manifest.Serial, err, base)
	}
}

// When the fetch fails, the cache hands back its last copy however old; one older than this build's bundled catalog
// must not replace it, or blocking the download would pin an older signed catalog.
func TestLoadRefusesACachedManifestOlderThanBundledWhenTheFetchFails(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	now := time.Now()
	cache := &meta.Client{CacheDir: t.TempDir(), Now: func() time.Time { return now }}
	body, signature := signedManifest(t, base-1, private)
	if _, err := diskcache.CachedStamped(cache.Cache(), cacheName, appversion.Build(), day, func() (cachedManifest, error) {
		return cachedManifest{Manifest: body, Signature: signature}, nil
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(25 * time.Hour)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.Client())
	client.ReleasesURL = server.URL + "/releases"
	manifest, err := client.Load(t.Context(), cache, public)
	if manifest.Serial != base || client.Manifest().Serial != base || !errors.Is(err, ErrRollback) {
		t.Fatalf("stale cache = serial %d (client %d), %v; want the bundled serial %d and ErrRollback", manifest.Serial, client.Manifest().Serial, err, base)
	}
}

func TestBundledGamesNameTheirExtraStores(t *testing.T) {
	c := NewClient(nil)
	c.SetManifest(Manifest{Serial: 1})
	for id, want := range map[string]string{"witcher3": "1207664663", "cyberpunk-2077": "1423049311"} {
		if g, ok := c.Game(id); !ok || g.Stores.GOG == nil || g.Stores.GOG.ProductID != want {
			t.Errorf("%s GOG store = %+v, want product %s", id, g.Stores.GOG, want)
		}
	}
	if g, ok := c.Game("titanfall-2"); !ok || g.Stores.EA == nil || g.Stores.EA.Folder != "Titanfall2" {
		t.Errorf("titanfall-2 EA store = %+v", g.Stores.EA)
	}
}

// Sources: Gloss Mod Manager (GlossMod/gmm-expands PlanetZoo.ts:15-34: Steam 703080, PlanetZoo.exe, mods in win64/ovldata
// as folders holding manifest.xml); a Graveyard Keeper plugin (SonOfTheRocks/GraveyardKeepelago Plugin.cs,
// BepInProcess("Graveyard Keeper.exe")); Steam app 599140; GOG 1780408621 (api.gog.com/products/1780408621); Vortex's
// game-hogwartslegacy src/common.ts:5 (Epic id).
func TestBundledFolderAndBepInExGamesFromCitedSources(t *testing.T) {
	c := NewClient(nil)
	c.SetManifest(Manifest{Serial: 1})
	pz, ok := c.Game("planet-zoo")
	if !ok || pz.Marker != "PlanetZoo.exe" || pz.Stores.Steam == nil || pz.Stores.Steam.AppID != "703080" ||
		pz.Paths["mods"].Windows != "{install}/win64/ovldata" || pz.Targets[0].ModRoot != "manifest.xml" {
		t.Errorf("planet-zoo = %+v", pz)
	}
	gk, ok := c.Game("graveyard-keeper")
	if !ok || gk.Marker != "Graveyard Keeper.exe" || gk.Stores.Steam == nil || gk.Stores.Steam.AppID != "599140" ||
		gk.Stores.GOG == nil || gk.Stores.GOG.ProductID != "1780408621" || gk.Stores.GOG.Folder != "Graveyard Keeper" ||
		gk.Loaders[0].ID != "bepinex5" {
		t.Errorf("graveyard-keeper = %+v", gk)
	}
	hl, ok := c.Game("hogwarts-legacy")
	if !ok || hl.Stores.Epic == nil || len(hl.Stores.Epic.AppNames) != 1 || hl.Stores.Epic.AppNames[0] != "fa4240e57a3c46b39f169041b7811293" {
		t.Errorf("hogwarts-legacy Epic store = %+v", hl.Stores.Epic)
	}
}

func TestGameFallsBackToBundledAndRejectsUnsafeNames(t *testing.T) {
	c := NewClient(nil)
	c.SetManifest(Manifest{Serial: 1})
	g, ok := c.Game("stardew")
	if !ok || g.Name != "Stardew Valley" || g.Marker == "" || g.Stores.GOG == nil || g.Stores.GOG.ProductID == "" || len(g.Loaders) == 0 {
		t.Fatalf("a manifest without games must fall back to the bundled identity: %+v %v", g, ok)
	}
	bad := Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "../escape.dll", Loaders: []GameLoader{{ID: "l"}}}}}
	if err := bad.Validate(); err == nil {
		t.Fatal("a marker that leaves the game folder must be refused")
	}
	unsafeEA := Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l"}}, Stores: GameStores{EA: &EAStore{Folder: "../escape"}}}}}
	if err := unsafeEA.Validate(); err == nil {
		t.Fatal("an EA folder that leaves the library must be refused")
	}
	badSetting := Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l"}}, RequiredSettings: []RequiredSetting{{Path: "options", Key: "k", Value: "1", Message: "m"}}}}}
	if err := badSetting.Validate(); err == nil {
		t.Fatal("a required setting must name one of the game's paths")
	}
	unsafeProcess := Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l"}}, Processes: []string{"../evil.exe"}}}}
	if err := unsafeProcess.Validate(); err == nil {
		t.Fatal("a process name with a path must be refused")
	}
	dup := Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l"}}}, {ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l"}}}}}
	if err := dup.Validate(); err == nil {
		t.Fatal("a game listed twice must be refused")
	}
	for _, tpl := range []DevTemplate{{Repo: "owner/name", Ref: "--upload-pack=x"}, {Repo: "../x", Ref: "v1"}, {Repo: "--x/y", Ref: "v1"}, {Repo: "o/n", Ref: "v1/../.."}} {
		withTemplate := Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l", DevTemplate: &tpl}}}}}
		if err := withTemplate.Validate(); err == nil {
			t.Errorf("mod template %+v must be refused", tpl)
		}
	}
	recommends := DevTemplate{Repo: "o/n", Ref: "v1", Recommends: []DevRecommend{{Package: "--flag"}}}
	if err := (Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Loaders: []GameLoader{{ID: "l", DevTemplate: &recommends}}}}}).Validate(); err == nil {
		t.Error("a recommended package that is not Team-Name must be refused")
	}
}

func TestLoadRefusesManifestWithoutCatalogShape(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	body := []byte(`{"serial":` + strconv.FormatUint(base+1, 10) + `,"components":[],"games":[{"id":"stardew","name":"Stardew Valley","steamAppId":"413150","marker":"Stardew Valley.dll","loader":"SMAPI"}]}`)
	signature := ed25519.Sign(private, body)
	client := signedServer(t, body, signature)
	manifest, err := client.Load(t.Context(), nil, public)
	if err == nil || manifest.Serial != base {
		t.Fatalf("old-shape manifest = serial %d, %v; want the bundled serial %d and an error", manifest.Serial, err, base)
	}
}

func TestComponentFallsBackToTheBundledManifestBeforeLoad(t *testing.T) {
	c := NewClient(nil)
	got, ok := c.Component("stardew", "bridge")
	if !ok || got.Kind != "bridge" || got.Version == "" {
		t.Fatalf("component %+v ok %v", got, ok)
	}
}

func TestBundledGamesCarryPathTemplates(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range m.Games {
		if err := g.Validate(); err != nil {
			t.Fatal(err)
		}
		switch g.ID {
		case "stardew":
			if got := g.Paths["saves"].Linux; got != "{xdgConfig}/StardewValley/Saves" {
				t.Fatalf("stardew linux saves = %q", got)
			}
			if got := g.Paths["startupPreferences"].Windows; got != "{appData}/StardewValley/startup_preferences" {
				t.Fatalf("stardew windows startup preferences = %q", got)
			}
		case "lethal-company":
			if got := g.Paths["saves"].Windows; got != "{localLow}/ZeekerssRBLX/Lethal Company" {
				t.Fatalf("lc windows saves = %q", got)
			}
		}
	}
	bad := GameInfo{ID: "x", Name: "x", Marker: "x", Loaders: []GameLoader{{ID: "l"}}, Paths: map[string]PathTemplate{"saves": {Linux: "/etc"}}}
	if bad.Validate() == nil {
		t.Fatal("a path without a token validated")
	}
}

func TestBundledGamesCarryTargetsAndCompanions(t *testing.T) {
	s, _ := bundledGame("stardew")
	if tgt, ok := s.Target("mods"); !ok || tgt.Root != "{profileMods}" {
		t.Fatalf("stardew mods target = %+v", tgt)
	}
	if s.Loaders[0].Companion != "companion" {
		t.Fatalf("smapi companion = %q", s.Loaders[0].Companion)
	}
	lc, _ := bundledGame("lethal-company")
	if tgt, ok := lc.Target("profile"); !ok || tgt.Root != "{profile}" {
		t.Fatalf("lethal-company profile target = %+v", tgt)
	}
	if s.Deploy != DeployRedirect || lc.Deploy != DeployProfile {
		t.Fatalf("deploy = %q, %q", s.Deploy, lc.Deploy)
	}
	bad := s
	bad.Targets = []TargetDef{{ID: "mods", Root: "mods"}}
	if bad.Validate() == nil {
		t.Fatal("a target root without a token validated")
	}
}

func TestSandboxCanEnableAGameThatHasNotShipped(t *testing.T) {
	t.Setenv(enableGamesEnv, "later,other")
	games := []GameInfo{{ID: "later"}, {ID: "unlisted"}, {ID: "other"}}
	enableForSandbox(games)
	for _, g := range games {
		if g.Enabled != (g.ID != "unlisted") {
			t.Errorf("%s enabled = %v", g.ID, g.Enabled)
		}
	}
}

func TestBundledStardewShipsTheQualityOfLifeTemplate(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range m.Games {
		if err := g.Validate(); err != nil {
			t.Fatalf("%s: %v", g.ID, err)
		}
		if g.ID != "stardew" {
			continue
		}
		if len(g.Templates) != 1 || g.Templates[0].Name != "Vanilla+ quality of life" {
			t.Fatalf("templates = %+v", g.Templates)
		}
		if n := len(g.Templates[0].Packages); n < 4 || n > 6 {
			t.Fatalf("%d packages, want 4 to 6", n)
		}
		return
	}
	t.Fatal("no stardew in the bundled catalog")
}

func TestValidateRejectsABadTemplatePackage(t *testing.T) {
	g := GameInfo{
		ID: "g", Name: "G", Marker: "g.dll", Deploy: DeployRedirect, Enabled: false,
		Loaders: []GameLoader{{ID: "smapi"}},
		Sources: []GameSource{{ID: "nexus"}},
	}
	bad := []TemplatePackage{{Source: "nexus", Ref: "abc", Name: "x"}, {Source: "github", Ref: "o/r", Name: "x"}, {Source: "nexus", Ref: "0", Name: "x"}}
	for _, p := range bad {
		g.Templates = []StarterTemplate{{ID: "t", Name: "T", Packages: []TemplatePackage{p}}}
		if g.Validate() == nil {
			t.Fatalf("package %+v passed", p)
		}
	}
	g.Templates = []StarterTemplate{{ID: "t", Name: "T", Packages: []TemplatePackage{{Source: "nexus", Ref: "541", Name: "x"}}}}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveFilePatternsStayInTheSavesFolder(t *testing.T) {
	g := GameInfo{
		ID: "g", Name: "G", Marker: "g.dll", Deploy: DeployRedirect,
		Loaders: []GameLoader{{ID: "smapi"}},
		Sources: []GameSource{{ID: "nexus"}},
	}
	for _, p := range []string{"", "../LCSaveFile*", "a/b/c", "/a", "*/a", "!a/b", `a\b`, "["} {
		g.SaveFiles = []string{p}
		if g.Validate() == nil {
			t.Errorf("pattern %q passed", p)
		}
	}
	for _, p := range []string{"worlds_local/*.fwl", "!*_backup_*"} {
		g.SaveFiles = []string{p}
		if err := g.Validate(); err != nil {
			t.Errorf("pattern %q: %v", p, err)
		}
	}
	g.SaveFiles, g.SaveCompanions = nil, []string{"db"}
	if g.Validate() == nil {
		t.Error("companion without a dot passed")
	}
	g.SaveCompanions = nil
	for _, p := range []string{"CatLibSaves", "../{stem}", "/{stem}", `a\{stem}`} {
		if g.SaveCompanionPaths = []string{p}; g.Validate() == nil {
			t.Errorf("companion path %q passed", p)
		}
	}
	g.SaveCompanionPaths = []string{"CatLibSaves/{stem}"}
	if err := g.Validate(); err != nil {
		t.Errorf("companion path: %v", err)
	}
	g.SaveCompanionPaths, g.SaveUserFolders = nil, true
	for _, files := range [][]string{nil, {"worlds_local/*.fwl"}} {
		if g.SaveFiles = files; g.Validate() == nil {
			t.Errorf("user folders with save files %q passed", files)
		}
	}
	g.SaveFiles, g.SaveUserFolders = nil, false
	lc, ok := bundledGame("lethal-company")
	if !ok || !slices.Equal(lc.SaveFiles, []string{"LCSaveFile*", "LCChallengeFile", "!*.bac", "!*.tmp", "!*.bak", "!*.moddata"}) {
		t.Fatalf("bundled Lethal Company save files = %v", lc.SaveFiles)
	}
	if err := lc.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestACommunityBepInExPackIsTheLoaderPackage(t *testing.T) {
	vh, ok := Game("valheim")
	if !ok || vh.LoaderPackage() != "denikson-BepInExPack_Valheim" {
		t.Fatalf("valheim pack = %q", vh.LoaderPackage())
	}
	if lc, _ := Game("lethal-company"); lc.LoaderPackage() != DefaultLoaderPackage {
		t.Fatalf("lethal-company pack = %q", lc.LoaderPackage())
	}
	if ror2, _ := Game("riskofrain2"); ror2.LoaderPackage() != "bbepis-BepInExPack" {
		t.Fatalf("riskofrain2 pack = %q", ror2.LoaderPackage())
	}
	if peak, _ := Game("peak"); peak.LoaderPackage() != "BepInEx-BepInExPack_PEAK" {
		t.Fatalf("peak pack = %q", peak.LoaderPackage())
	}
	for id, want := range map[string]bool{"denikson-BepInExPack_Valheim": true, "bbepis-BepInExPack": true, "bepinex-bepinexpack_peak": true, "bepinex-bepinexpack": true, "lavagang-melonloader": true, "denikson-Other": false} {
		if IsLoaderPackage(id) != want {
			t.Errorf("IsLoaderPackage(%q) = %v", id, !want)
		}
	}
}

// Core Keeper takes Thunderstore's BepInEx 6 IL2CPP plugins through the loader and mod.io's SDK mods whole in the game's
// own Mods folder, with the IL2CPP bridge build as the loader's companion.
func TestCoreKeeperTakesBothChannels(t *testing.T) {
	g, ok := Game("core-keeper")
	modio, hasModio := g.Source("modio")
	_, hasThunder := g.Source("thunderstore")
	if !ok || g.SteamAppID() != "1621690" || !hasModio || modio.Key != "5289" || !hasThunder || g.MinVersion != "0.5.0" {
		t.Fatalf("core-keeper = %+v", g)
	}
	if len(g.Loaders) != 1 || g.Loaders[0].ID != "bepinex5" || g.Loaders[0].Major != 2 || g.LoaderPackage() != "BepInEx-BepInExPack_Core_Keeper" || g.Loaders[0].Companion != "companion" {
		t.Fatalf("loaders = %+v", g.Loaders)
	}
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := findComponent(m.Components, "core-keeper", "companion")
	if !ok || c.Asset != "MortarBepInExBridge_IL2CPP-"+c.Version+".zip" {
		t.Fatalf("companion component = %+v", c)
	}
}

// The catalog's serial is not bumped with every change to it, so a manifest cached by another build, or by one that did
// not stamp its cache, is fetched again instead of shadowing what this build ships.
func TestLoadFetchesAgainAManifestCachedWithoutThisBuildsStamp(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	oldBody, oldSignature := signedManifest(t, base+1, private)
	body, signature := signedManifest(t, base+2, private)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCatalogFiles(w, r, body, signature)
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	seeded, err := json.Marshal(map[string]any{"fetched": time.Now(), "value": cachedManifest{Manifest: oldBody, Signature: oldSignature}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, cacheName), seeded, 0o600); err != nil {
		t.Fatal(err)
	}
	client := NewClient(server.Client())
	client.ManifestURL = server.URL + "/components.json"

	manifest, err := client.Load(t.Context(), &meta.Client{CacheDir: dir}, public)

	if err != nil || manifest.Serial != base+2 {
		t.Fatalf("manifest = serial %d, %v; want the fetched %d, not the unstamped cache's %d", manifest.Serial, err, base+2, base+1)
	}
}

func TestCheckCachedReusesAMatchingParse(t *testing.T) {
	public, private := newKey(t)
	base := bundledSerial(t)
	body, signature := signedManifest(t, base+1, private)
	entry := cachedManifest{Manifest: body, Signature: signature}
	bundled, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	// A sentinel serial no decode of body could give proves the parse was taken, not redone.
	got, err := checkCached(entry, bundled, 0, public, parsedManifest{raw: body, m: Manifest{Serial: base + 9}})
	if err != nil || got.Serial != base+9 {
		t.Fatalf("matching known parse: serial %d, %v; want it reused", got.Serial, err)
	}
	got, err = checkCached(entry, bundled, 0, public, parsedManifest{raw: []byte("other"), m: Manifest{Serial: base + 9}})
	if err != nil || got.Serial != base+1 {
		t.Fatalf("different bytes: serial %d, %v; want a fresh decode", got.Serial, err)
	}
}

func TestEveryBundledGameValidates(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range m.Games {
		if err := g.Validate(); err != nil {
			t.Errorf("%s: %v", g.ID, err)
		}
	}
}

func TestGraphicsIsValidatedAndPeakOffersIt(t *testing.T) {
	good := Graphics{
		Explanation: "e", Reason: "r", Source: "s", Recommended: "a",
		Choices: []GraphicsChoice{{ID: "a", Label: "A", Args: []string{"-a"}}, {ID: "b", Label: "B"}},
	}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Graphics){
		"recommends a stranger": func(g *Graphics) { g.Recommended = "z" },
		"one choice":            func(g *Graphics) { g.Choices = g.Choices[:1] },
		"repeated id":           func(g *Graphics) { g.Choices[1].ID = "a" },
		"no source":             func(g *Graphics) { g.Source = "" },
	} {
		bad := good
		bad.Choices = append([]GraphicsChoice(nil), good.Choices...)
		mutate(&bad)
		if bad.Validate() == nil {
			t.Errorf("%s passed", name)
		}
	}
	peak, ok := Game("peak")
	if !ok || peak.Graphics == nil {
		t.Fatal("PEAK offers no graphics choices")
	}
	dx12, ok := peak.Graphics.Choice("dx12")
	if peak.Graphics.Recommended != "dx12" || !ok || len(dx12.Args) != 1 || dx12.Args[0] != "-dx12" {
		t.Errorf("PEAK graphics = %+v", peak.Graphics)
	}
	if vk, ok := peak.Graphics.Choice("vulkan"); !ok || len(vk.Args) != 0 {
		t.Errorf("Vulkan = %+v, want the game's default with no arguments", vk)
	}
}

func TestKeepWholeValidation(t *testing.T) {
	g := func(ext string) GameInfo {
		return GameInfo{
			ID: "x", Name: "x", Marker: "x", Loaders: []GameLoader{{ID: "l"}}, Deploy: DeployProfile,
			Targets: []TargetDef{{ID: "mods", Root: "{profile}/Mods", KeepWhole: []string{ext}}},
		}
	}
	if err := g("ts4script").Validate(); err != nil {
		t.Fatalf("valid keepWhole rejected: %v", err)
	}
	for _, bad := range []string{"", ".ts4script", "TS4Script", "a/b"} {
		if g(bad).Validate() == nil {
			t.Fatalf("keepWhole %q validated", bad)
		}
	}
}

func TestMarkerDirValidation(t *testing.T) {
	g := func(dir string) GameInfo {
		return GameInfo{ID: "x", Name: "x", Marker: "x.exe", MarkerDir: dir, Loaders: []GameLoader{{ID: "l"}}, Deploy: DeployProfile}
	}
	if err := g("Game/Bin").Validate(); err != nil {
		t.Fatalf("valid markerDir rejected: %v", err)
	}
	if got := g("Game/Bin").MarkerPath(); got != "Game/Bin/x.exe" {
		t.Fatalf("MarkerPath = %q", got)
	}
	for _, bad := range []string{"..", "a/../b", "/abs", "a\\b", "a//b", "a/", "."} {
		if g(bad).Validate() == nil {
			t.Fatalf("markerDir %q validated", bad)
		}
	}
}

func TestSourceClassesValidation(t *testing.T) {
	g := func(classes ...string) GameInfo {
		return GameInfo{
			ID: "x", Name: "x", Marker: "x", Loaders: []GameLoader{{ID: "l"}}, Deploy: DeployProfile,
			Sources: []GameSource{{ID: "curseforge", Key: "1", GameID: 2, Classes: classes}},
		}
	}
	if err := g("1", "2").Validate(); err != nil {
		t.Fatalf("valid classes rejected: %v", err)
	}
	if g("2", "3").Validate() == nil {
		t.Fatal("classes without the key validated")
	}
	if g("1", "x").Validate() == nil {
		t.Fatal("a non-numeric class validated")
	}
}

func TestSourceUploadSubdomainValidation(t *testing.T) {
	g := func(sub string) GameInfo {
		return GameInfo{
			ID: "x", Name: "x", Marker: "x", Loaders: []GameLoader{{ID: "l"}}, Deploy: DeployProfile,
			Sources: []GameSource{{ID: "curseforge", Key: "1", GameID: 2, UploadSubdomain: sub}},
		}
	}
	for _, ok := range []string{"", "lethal-company"} {
		if err := g(ok).Validate(); err != nil {
			t.Errorf("%q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"evil.example/", "a.b", "-a", "A", "a@b"} {
		if g(bad).Validate() == nil {
			t.Errorf("%q validated", bad)
		}
	}
	lc, _ := Game("lethal-company")
	if src, _ := lc.Source("curseforge"); src.UploadSubdomain != "lethal-company" {
		t.Errorf("bundled lethal-company upload subdomain = %q", src.UploadSubdomain)
	}
}

func TestValidateChecksCachePaths(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(m.Games, func(g GameInfo) bool { return g.ID == "sims4" })
	if i < 0 || len(m.Games[i].Caches) != 2 {
		t.Fatalf("sims4 caches missing")
	}
	g := m.Games[i]
	if len(g.Caches) != 2 {
		t.Fatalf("sims4 caches = %+v", g.Caches)
	}
	for _, bad := range []CachePath{{"nope", "a.package"}, {"userData", "../a"}, {"userData", "/a"}, {"userData", ""}, {"userData", `a\b`}} {
		c := g
		c.Caches = []CachePath{bad}
		if c.Validate() == nil {
			t.Fatalf("cache %+v accepted", bad)
		}
	}
}

// A catalog published with a game this build cannot read (a value a later Mortar added) still delivers the rest.
// A game this build cannot read, or one that names a newer Mortar than this one, is left out; the rest load.
func TestDecodeSkipsAGameThisBuildCannotRead(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal(bundledJSON, &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("bundled manifest fails strict validation: %v", err)
	}
	SetRunning("0.3.5")
	t.Cleanup(func() { SetRunning("") })
	want := len(m.Games) - 3
	for _, g := range m.Games[4:] {
		if c, ok := semverish.Compare("0.3.5", g.MinVersion); g.MinVersion != "" && ok && c < 0 {
			want--
		}
	}
	m.Games[0].Marker = ""
	m.Games[1].MinVersion = "0.4.0"
	m.Games[2].MinVersion = "soon"
	m.Games[3].MinVersion = "0.3.5"
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(b)
	if err != nil || len(got.Games) != want {
		t.Fatalf("decode = %d games, %v; want %d", len(got.Games), err, want)
	}
}

// The bundled catalog is generated from components.source.json, which is also what the signed catalog is published
// from, so a game field edited into the bundled copy alone would ship to nobody who has the published catalog.
func TestBundledGamesAreTheSourcesGames(t *testing.T) {
	raw, err := os.ReadFile("../../components.source.json")
	if err != nil {
		t.Fatal(err)
	}
	var src struct {
		Games   []GameInfo      `json:"games"`
		Authors []AuthorAliases `json:"authors"`
	}
	if err := json.Unmarshal(raw, &src); err != nil {
		t.Fatal(err)
	}
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Games, src.Games) || !reflect.DeepEqual(m.Authors, src.Authors) {
		t.Fatal("internal/components/components.json's games or authors differ from components.source.json's: edit the source and run wails3 task components:refresh")
	}
}

// Nexus hosts these games for their loader; components:audit fails when the catalog has no nexus source for them.
func TestNexusHostedLoaderGamesListANexusSource(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		key    string
		gameID int
	}{
		"meccha-chameleon": {"mecchachameleon", 9505},
		"return-from-core": {"returnfromcore", 7998},
		"disco-elysium":    {"discoelysium", 3027},
	}
	for id, src := range want {
		i := slices.IndexFunc(m.Games, func(g GameInfo) bool { return g.ID == id })
		if i < 0 {
			t.Errorf("bundled catalog lacks %s", id)
			continue
		}
		got, has := m.Games[i].Source("nexus")
		if !has || got.Key != src.key || got.GameID != src.gameID {
			t.Errorf("%s nexus = %+v has %v", id, got, has)
		}
	}
}

func TestDedicatedServersShareTheirClientsSources(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct{ clients, app string }{
		"valheim-server":     {"valheim", "896660"},
		"riskofrain2-server": {"riskofrain2", "1180760"},
	} {
		i := slices.IndexFunc(m.Games, func(g GameInfo) bool { return g.ID == id })
		if i < 0 {
			t.Fatalf("%s missing from the catalog", id)
		}
		g := m.Games[i]
		client, _ := Game(want.clients)
		src, _ := g.Source("thunderstore")
		clientSrc, _ := client.Source("thunderstore")
		if g.Server == nil || g.Server.Clients != want.clients || g.SteamAppID() != want.app || g.MinVersion == "" ||
			src.Key != clientSrc.Key || g.LoaderPackage() != client.LoaderPackage() {
			t.Fatalf("%s = %+v", id, g)
		}
		if !slices.ContainsFunc(g.Server.Args, func(a ServerArg) bool { return a.Flag != "" && a.Secret || a.ID == "port" }) {
			t.Fatalf("%s has no port or secret argument: %+v", id, g.Server.Args)
		}
	}
}

func TestServerSpecsAreChecked(t *testing.T) {
	g, _ := Game("valheim-server")
	g.Server = &ServerSpec{Clients: "valheim", Args: []ServerArg{{ID: "p", Flag: "-p", Pattern: "[", Default: ""}}}
	if g.Validate() == nil {
		t.Fatal("a bad pattern was accepted")
	}
	g.Server = &ServerSpec{Clients: "valheim", Args: []ServerArg{{ID: "p", Flag: "-p", Pattern: "[0-9]+", Default: "x"}}}
	if g.Validate() == nil {
		t.Fatal("a default its pattern refuses was accepted")
	}
	g.Server = &ServerSpec{Args: []ServerArg{{ID: "p", Flag: "-p"}}}
	if g.Validate() == nil {
		t.Fatal("a server with no clients game was accepted")
	}
	for _, bad := range []string{"../x.cfg", "/etc/x.cfg", "a/../../x", "a\\b.cfg", "."} {
		g.Server = &ServerSpec{Clients: "valheim", ConfigFile: bad}
		if g.Validate() == nil {
			t.Fatalf("config file %q was accepted", bad)
		}
	}
	g.Server = &ServerSpec{Clients: "valheim", ConfigFile: "cfg/server.cfg"}
	if err := g.Validate(); err != nil {
		t.Fatalf("a local config file was refused: %v", err)
	}
}

// A build past its release reads entries for the next release (appversion.ForCatalog); a released one reads its own.
func TestMinVersionIsCheckedAgainstTheRunningCatalogVersion(t *testing.T) {
	t.Cleanup(func() { SetRunning("") })
	games := func(running string) int {
		SetRunning(running)
		var bundled Manifest
		if err := json.Unmarshal(bundledJSON, &bundled); err != nil {
			t.Fatal(err)
		}
		g := bundled.Games[0]
		g.MinVersion = "1.4.3"
		m, left := withoutUnreadable(Manifest{Games: []GameInfo{g}})
		return len(m.Games) + 10*left
	}
	if got := games("1.4.2"); got != 10 {
		t.Errorf("a released 1.4.2 kept an entry that needs 1.4.3 (%d)", got)
	}
	if got := games("1.5.0"); got != 1 {
		t.Errorf("a 1.4.2 build past its release dropped an entry that needs 1.4.3 (%d)", got)
	}
}

// The content pack is left out of a build older than its minVersion.
func TestTheContentPackNeedsItsMinVersion(t *testing.T) {
	t.Cleanup(func() { SetRunning("") })
	content := func(running string) bool {
		SetRunning(running)
		g, ok := bundledGame("lethal-company")
		if !ok {
			t.Fatal("no bundled lethal-company")
		}
		m, _ := withoutUnreadable(Manifest{Games: []GameInfo{g}})
		t := m.Games[0].Loaders[0].DevTemplate
		return t != nil && t.Content != nil
	}
	if content("0.3.16") {
		t.Error("0.3.16 offered the content pack")
	}
	if !content("0.4.0") {
		t.Error("0.4.0 left out the content pack")
	}
}

// A minVersion is ordered as a Mortar version is, so a four-part one is a version, met by a newer build.
func TestAFourPartMinVersionIsAVersion(t *testing.T) {
	t.Cleanup(func() { SetRunning("") })
	SetRunning("1.5.0")
	g, ok := bundledGame("stardew")
	if !ok {
		t.Fatal("no bundled stardew")
	}
	g.MinVersion = "1.4.2.1"
	if m, left := withoutUnreadable(Manifest{Games: []GameInfo{g}}); len(m.Games) != 1 || left != 0 {
		t.Fatalf("a 1.5.0 build left out a game that needs 1.4.2.1 (kept %d)", len(m.Games))
	}
}

func TestAStorelessGameNeedsManualFolder(t *testing.T) {
	g, ok := bundledGame("voices-of-the-void")
	if !ok || !g.ManualFolder || g.Stores != (GameStores{}) {
		t.Fatalf("bundled Voices of the Void = %+v, %v", g, ok)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("a manual-folder game is refused: %v", err)
	}
	g.ManualFolder = false
	if err := g.Validate(); err == nil {
		t.Fatal("an enabled game with no store and no manualFolder passed")
	}
}

func TestGetKindsAStatusAnswer(t *testing.T) {
	for status, want := range map[int]usererr.Kind{http.StatusNotFound: usererr.NotFound, http.StatusServiceUnavailable: usererr.Network} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		_, err := NewClient(server.Client()).get(t.Context(), server.URL, 1<<10)
		server.Close()
		if got := usererr.KindOf(err); got != want {
			t.Errorf("HTTP %d: kind %v, want %v (%v)", status, got, want, err)
		}
	}
}

// A game the live catalog says needs a newer Mortar keeps this build's bundled entry, flagged for the notice.
func TestAGameThatNeedsANewerMortarKeepsItsBundledEntry(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal(bundledJSON, &m); err != nil {
		t.Fatal(err)
	}
	SetRunning("1.4.2")
	t.Cleanup(func() { SetRunning(""); Use(nil) })
	id := m.Games[0].ID
	m.Games[0].MinVersion = "1.4.3"
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	live, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(nil)
	c.SetManifest(live)
	Use(c)
	if !slices.ContainsFunc(Games(), func(g GameInfo) bool { return g.ID == id }) {
		t.Fatalf("%s vanished from the game list", id)
	}
	if !NeedsNewerMortar(id) || NeedsNewerMortar(m.Games[1].ID) {
		t.Errorf("NeedsNewerMortar flags %s %v, %s %v", id, NeedsNewerMortar(id), m.Games[1].ID, NeedsNewerMortar(m.Games[1].ID))
	}
}

// A game the signed catalog dropped is not a catalog game, though this build's bundled manifest still lists it.
func TestAGameTheCatalogDroppedIsNotFound(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal(bundledJSON, &m); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Use(nil) })
	id := m.Games[0].ID
	m.Games = m.Games[1:]
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	live, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(nil)
	c.SetManifest(live)
	Use(c)
	if _, ok := Game(id); ok {
		t.Fatalf("%s found though the catalog dropped it", id)
	}
	if _, ok := Game(m.Games[0].ID); !ok {
		t.Fatal("a listed game was not found")
	}
}

func TestGameBySourceIgnoresAnEmptyKeyAndAWrongSource(t *testing.T) {
	var s GameSource
	for _, x := range Games() {
		for _, src := range x.Sources {
			if src.Key != "" {
				s = src
			}
		}
	}
	if s.ID == "" {
		t.Skip("no keyed source")
	}
	if g, ok := GameBySource(s.ID, s.Key); !ok || g.ID == "" {
		t.Fatal("a keyed source was not found")
	}
	if _, ok := GameBySource(s.ID, ""); ok {
		t.Error("empty key matched")
	}
	if _, ok := GameBySource("no-such-source", s.Key); ok {
		t.Error("wrong source matched")
	}
}

func TestAContentFolderCategoryIsASlug(t *testing.T) {
	for cat, ok := range map[string]bool{"": true, "poster": true, "audio-2": true, "Poster": false, "a b": false, "../x": false} {
		c := ContentKind{Folders: []ContentFolder{{ID: "posters", Label: "Posters", Patterns: []string{"*.png"}, Dependency: "Mortar-Posters", Category: cat}}}
		if err := c.validate(); (err == nil) != ok {
			t.Errorf("category %q: %v", cat, err)
		}
	}
}

func TestValidateRefusesATemplateCommitThatIsNotAFullSHA(t *testing.T) {
	m := func(commit string) Manifest {
		return Manifest{Serial: 1, Games: []GameInfo{{ID: "x", Name: "X", Marker: "m", Deploy: DeployProfile, Loaders: []GameLoader{{ID: "l", DevTemplate: &DevTemplate{Repo: "o/n", Ref: "v1", Commit: commit}}}}}}
	}
	for _, bad := range []string{"v1", "A98C256A31DFF44471B905B0A4451CF836485555", "a98c256", "a98c256a31dff44471b905b0a4451cf836485555 "} {
		if err := m(bad).Validate(); err == nil {
			t.Errorf("commit %q must be refused", bad)
		}
	}
	for _, ok := range []string{"", "a98c256a31dff44471b905b0a4451cf836485555"} {
		if err := m(ok).Validate(); err != nil {
			t.Errorf("commit %q refused: %v", ok, err)
		}
	}
}

func TestACatalogSignedOverFourteenDaysAgoIsStaleButStillDecodes(t *testing.T) {
	t.Parallel()
	signed := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	m := Manifest{Serial: uint64(signed.Unix())} //nolint:gosec // G115: a fixed positive date
	if !m.IssuedAt().Equal(signed) {
		t.Fatalf("issued %v, want %v", m.IssuedAt(), signed)
	}
	for at, want := range map[time.Time]bool{
		signed.Add(StaleAfter):               false,
		signed.Add(StaleAfter + time.Second): true,
		signed.Add(-time.Hour):               false,
	} {
		if got := m.Stale(at); got != want {
			t.Errorf("stale at %v = %v, want %v", at, got, want)
		}
	}
	if (Manifest{}).Stale(signed) {
		t.Error("a manifest with no serial has no age to judge")
	}
}

func TestManifestGameUsesIndex(t *testing.T) {
	m, err := BundledManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.gameAt) != len(m.Games) {
		t.Fatalf("index has %d of %d games", len(m.gameAt), len(m.Games))
	}
	last := m.Games[len(m.Games)-1]
	if g, ok := m.game(last.ID); !ok || g.ID != last.ID {
		t.Fatalf("game(%q) = %v, %v", last.ID, g.ID, ok)
	}
	if _, ok := m.game("no-such-game"); ok {
		t.Fatal("found a game that is not listed")
	}
	hand := Manifest{Games: []GameInfo{{ID: "a"}}}
	if _, ok := hand.game("a"); !ok {
		t.Fatal("a manifest without an index must still scan")
	}
}
