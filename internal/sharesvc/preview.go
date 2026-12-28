package sharesvc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Rethunk-Tech/go-itchio"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/go-smapiweb"

	"github.com/Rethunk-Tech/go-httpkit"

	gh "github.com/Rethunk-Tech/go-github"
	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/framework"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/nexus"

	"github.com/Rethunk-Tech/mortar/internal/loader/smapi/smapimanifest"
	"github.com/Rethunk-Tech/mortar/internal/problems"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/queue"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/source/paradox"
	"github.com/Rethunk-Tech/mortar/internal/source/patreon"
	"github.com/Rethunk-Tech/mortar/internal/source/thunderstore"
	"github.com/Rethunk-Tech/mortar/internal/source/vsmoddb"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

// Where a previewed mod stands. Installed means the target profile already has that file; Download and Dependency
// will be downloaded (a dependency being one the shared mods need and the link did not carry); Later is a file the
// mod dataset lacks, so its mod id and needs are known only after download; Unavailable cannot be installed.
const (
	StateInstalled   = "installed"
	StateDownload    = "download"
	StateDependency  = "dependency"
	StateLater       = "later"
	StateUnavailable = "unavailable"
)

// Why a mod is unavailable.
const (
	ReasonRemoved = "removed"
	ReasonNoFile  = "no-file"
	// ReasonPatreon is a mod from a Patreon post: open the post and save the file there.
	ReasonPatreon = "patreon"
	// ReasonItch is a mod from an itch.io page: open the page and save the file there.
	ReasonItch = "itch"
	// ReasonNoSource is a file from a site the game's own catalog does not list, whatever the link says.
	ReasonNoSource = "no-source"
	// ReasonCurseForgeKey is a CurseForge file Mortar cannot fetch until the receiver has a CurseForge key; the page link
	// is the way to fetch it by hand.
	ReasonCurseForgeKey = "curseforge-key"
	// ReasonNotInIndex is a Thunderstore package the community's index cannot resolve; Detail says why.
	ReasonNotInIndex = "not-in-index"
	// ReasonModioToken is a mod.io file Mortar cannot fetch until the receiver signs in to mod.io.
	ReasonModioToken = "modio-token"
)

// Kinds of Problem.
const (
	// ProblemRemoved is a page the site took down; ProblemNotOnSource is a package the site's index does not list at
	// all, such as a mod the other manager added from disk.
	ProblemRemoved     = "removed"
	ProblemNotOnSource = "not-on-source"
	ProblemNoFile      = "no-file"
	ProblemBroken      = "broken"
	ProblemMissing     = "missing"
	ProblemFree        = "free"
	ProblemUnconfirmed = "unconfirmed"
)

// Mod is one file the import would bring. Key names it for Import's exclusions. A GitHub mod is Unverified: its
// trust check can only run after the download. Different marks a Nexus file replaced by another one of the mod.
type Mod struct {
	Key string `json:"key"`
	// extras are the further Nexus file ids the entry holds.
	extras  []int
	Site    string `json:"site"`
	Name    string `json:"name"`
	Author  string `json:"author"`
	Version string `json:"version"`
	State   string `json:"state"`
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason"`
	// Detail is the specific cause of an unavailable mod, when Reason alone does not say.
	Detail string `json:"detail,omitempty"`
	// Icon is the address of the mod's picture, when its source gave one.
	Icon   string `json:"icon,omitempty"`
	ModID  int    `json:"modId"`
	FileID int    `json:"fileId"`
	Repo   string `json:"repo"`
	Tag    string `json:"tag"`
	Asset  string `json:"asset"`
	// missing lines the import leaves out because a dependency is gone from the index (see unavailableNote).
	missing []string
	// fileName is the Nexus archive's name, which its entry records as the source name.
	fileName string
	// Package is a Thunderstore "Namespace-Name"; Version then names the version, or the newest when empty.
	Package    string                         `json:"package,omitempty"`
	PageURL    string                         `json:"pageUrl"`
	SizeKB     int64                          `json:"sizeKb"`
	Different  bool                           `json:"different"`
	Unverified bool                           `json:"unverified"`
	IDs        []mod.ID                       `json:"ids"`
	Disabled   []mod.ID                       `json:"disabled,omitempty"`
	Fomod      map[string]map[string][]string `json:"fomod,omitempty"`
	// Overlay is set on an optional file: where it goes in its main file, and whether it starts off.
	Overlay *share.Overlay `json:"overlay,omitempty"`
	// Implicit is the install reason the share recorded, or the one inferred from the list when it recorded none.
	Implicit bool `json:"implicit,omitempty"`
	// FilesFrom is set on a mod the other manager added from disk, whose files the import itself carries and installs
	// as a local mod: FilesFromCode when a profile code or file brought them, FilesFromComputer when they are copied
	// from a profile folder on this computer.
	FilesFrom string `json:"filesFrom,omitempty"`
}

// Where a carried local mod's files come from.
const (
	FilesFromCode     = "code"
	FilesFromComputer = "computer"
)

// Problem is something found before any download. Key is the mod it is about, when one is; Detail is a version
// or a mod id depending on Kind.
type Problem struct {
	Kind   string `json:"kind"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	URL    string `json:"url"`
	// Site is the site the mod is from, which the problem names.
	Site string `json:"site"`
}

// Preview is what an import would do. Settings counts the config files a .mortar file or an external profile carries.
type Preview struct {
	// Session names this preview; Import takes it back so it acts on exactly what the dialog shows.
	Session string `json:"session"`
	Name    string `json:"name"`
	// Game is the game a pack was read for, which a pack's own game fills in when the caller named none.
	Game     string `json:"game,omitempty"`
	Notes    string `json:"notes"`
	Settings int    `json:"settings"`
	// Choices counts the dismissed problems and conflict winners the share carries.
	Choices int `json:"choices"`
	// SkippedSettings lists the external import's config files left out as too large, as mod id/path.
	SkippedSettings []string `json:"skippedSettings,omitempty"`
	// ChangedFiles lists, by path in the profile, the changed copies a .mortar file or LAN send carries (counted in
	// Settings), so the player sees what will be written beside the mods.
	ChangedFiles []string `json:"changedFiles,omitempty"`
	// SkippedPrograms lists the executable files a profile code or file carried, which Mortar never copies.
	SkippedPrograms []string `json:"skippedPrograms,omitempty"`
	// CodeFiles lists the plugin DLLs a profile code or file carries, as mod/path; Import installs them only when told to.
	CodeFiles []string    `json:"codeFiles,omitempty"`
	Mods      []Mod       `json:"mods"`
	Problems  []Problem   `json:"problems"`
	SignedIn  bool        `json:"signedIn"`
	Premium   bool        `json:"premium"`
	Replace   ReplacePlan `json:"replace"`
	// Collection is set for a Nexus collection import.
	Collection *CollectionInfo `json:"collection,omitempty"`
}

// Where a collection's installer choices and config files come from.
const (
	// DetailsArchive means Import downloads the curator's collection archive (Premium account) and applies its
	// FOMOD choices and bundled config files.
	DetailsArchive = "archive"
	// DetailsListed means only what Nexus lists without a download: the mod files, instructions and external resources.
	DetailsListed = "listed"
)

// CollectionInfo is what a collection import shows besides its mods. Instructions is the curator's text (markdown
// links and emphasis). External resources are never fetched: each is marked InstallYourself.
type CollectionInfo struct {
	Instructions string             `json:"instructions"`
	External     []ExternalResource `json:"external"`
	Details      string             `json:"details"`
}

// ExternalResource is a collection's resource that is not on Nexus. Type is "direct", "browse" or "manual".
type ExternalResource struct {
	Name            string `json:"name"`
	Type            string `json:"type"`
	URL             string `json:"url"`
	Version         string `json:"version"`
	Author          string `json:"author"`
	Optional        bool   `json:"optional"`
	InstallYourself bool   `json:"installYourself"`
}

// Site names of a Mod.
const (
	SiteNexus  = "nexus"
	SiteGitHub = "github"
	// SiteThunderstore is a Thunderstore package.
	SiteThunderstore = "thunderstore"
	SiteLocal        = "local"
	// SitePatreon is a Patreon post.
	SitePatreon = "patreon"
	// SiteItch is an itch.io game page.
	SiteItch = "itch"
	// SiteCurseForge is a CurseForge file.
	SiteCurseForge = "curseforge"
	// SiteModio is a mod.io file.
	SiteModio = "modio"
	// SiteVSModDB is a Vintage Story Mod DB release.
	SiteVSModDB = "vsmoddb"
	// SiteParadox is a Paradox Mods version.
	SiteParadox = "paradox"
)

const (
	githubBase    = "https://github.com/"
	fetchParallel = 6
	categoryMain  = "MAIN"
	categoryOld   = "ARCHIVED"
)

// resolver looks one import up. Its answers come from the mod dataset and, when signed in, Nexus's file lists;
// a lookup that fails leaves the mod as the link named it rather than failing the preview.
type resolver struct {
	// pages gives many Nexus pages in one batched lookup, for their pictures; nil asks nothing.
	pages func(ctx context.Context, modIDs []int) (map[int]nexusmods.Page, error)
	// held are the Nexus mods whose every listed file is already here, so their file lists need no asking.
	held map[int]bool
	// progress, which may be nil, hears how many of the mods being looked up are done. The total grows when the
	// dependencies add lookups of their own.
	progress   func(done, total int)
	progressMu sync.Mutex
	done       int
	total      int
	reported   time.Time
	// seeded are file lists the caller already read.
	seeded map[int][]nexusmods.File
	// sizes gives the sizes in KB, by file id, that are already saved for these mods; nil
	// knows none. fileSizes holds its answers.
	sizes     func(modIDs []int) map[int]int64
	fileSizes map[int]int64
	// names are what the sites other than Nexus said about the rows asked about, by row key.
	names map[string]source.Item
	// unresolvable names the Thunderstore packages the index cannot resolve (see Deps.Unresolvable); unresolved is its answer.
	unresolvable func(ctx context.Context, reqs []queue.Request) (map[string]string, map[string][]string)
	unresolved   map[string]string
	// missingDeps is, per package, what its closure leaves out because the index no longer lists it.
	missingDeps map[string][]string
	// packageIcons reads Thunderstore icons from the cached index in one pass; nil asks nothing. icons holds its answer.
	packageIcons func(names []string) map[string]string
	icons        map[string]string
	meta         problems.Meta
	files        func(ctx context.Context, t nexusmods.Title, modID int) ([]nexusmods.File, error)
	// filesOf lists many mods' files in one GraphQL request per 50; nil asks files once per mod.
	filesOf  func(ctx context.Context, t nexusmods.Title, modIDs []int) (map[int][]nexusmods.BatchFile, error)
	signedIn bool
	premium  bool
	env      problems.Environment
	// requirements reads what Nexus pages list as required; nil skips that check.
	requirements problems.RequirementsOf
	game         string
	stored       func(game, key string) bool
	storedKeys   map[string]bool
	// target is the profile the mods would join: what it has installed, and its entries by source.
	target    []profile.Entry
	installed []profile.Installed
	// curseforgeUnavailable says why CurseForge cannot be used now (no key), or "" when it can; nil means it can.
	curseforgeUnavailable func() string
	// curseforgeNames reads many CurseForge projects' names at once; nil asks nothing.
	curseforgeNames func(ctx context.Context, projects []string) map[string]string
	// modioMods reads many mod.io mods at once; nil asks nothing.
	modioMods func(ctx context.Context, ids []string) map[string]source.Item
	// modioUnavailable says why mod.io cannot be used now (no token), or "" when it can; nil means it can.
	modioUnavailable func() string
	// vsmoddbRelease reads a Mod DB release's mod name; nil asks nothing.
	vsmoddbRelease func(ctx context.Context, id, version string) (vsmoddb.Resolved, error)
	// paradoxVersion reads a Paradox Mods version's mod name; nil asks nothing.
	paradoxVersion func(ctx context.Context, id, version string) (paradox.Resolved, error)

	infos map[int]*modInfo
}

// modInfo is what is known about one Nexus mod page. checked means Nexus answered with the mod's files; failed
// means it could not be asked.
type modInfo struct {
	page    *smapiweb.Page
	files   []nexusmods.File
	checked bool
	gone    bool
	failed  bool
}

// listFiles asks which files Nexus offers for the mods not already here.
func (r *resolver) listFiles(ctx context.Context, ids []int) {
	if !r.signedIn {
		return
	}
	ask := slices.DeleteFunc(slices.Clone(ids), func(id int) bool {
		files, known := r.seeded[id]
		if known {
			r.listed(id, files, nil)
		}
		return known || r.held[id]
	})
	if len(ask) == 0 {
		return
	}
	if r.filesOf == nil {
		for _, id := range ask {
			files, err := r.files(ctx, r.env.Nexus, id)
			r.listed(id, files, err)
		}
		return
	}
	batched, err := r.filesOf(ctx, r.env.Nexus, ask)
	if err != nil {
		slog.Warn("share: could not list the mods' files", "mods", len(ask), "listed", len(batched), "err", err)
	}
	for _, id := range ask {
		var files []nexusmods.File
		for _, f := range batched[id] {
			files = append(files, nexusmods.File{FileID: f.FileID, Name: f.Name, Version: f.Version, Category: f.Category, SizeKB: f.SizeBytes / 1024})
		}
		if len(files) > 0 {
			r.listed(id, files, nil)
		} else {
			r.listed(id, nil, err)
		}
	}
}

// listed records what Nexus answered about one mod's files.
func (r *resolver) listed(id int, files []nexusmods.File, err error) {
	info := r.infos[id]
	var status *httpkit.StatusError
	switch {
	case err == nil:
		info.files, info.checked = files, true
		info.gone = len(files) == 0
	case errors.As(err, &status) && status.Code == 404:
		info.checked, info.gone = true, true
	default:
		info.failed = true
		slog.Warn("share: could not list a mod's files", "mod", id, "err", err)
	}
}

// load looks up the mod pages not looked up yet.
func (r *resolver) load(ctx context.Context, modIDs []int) {
	if r.infos == nil {
		r.infos = map[int]*modInfo{}
	}
	var fresh []int
	for _, id := range modIDs {
		if _, ok := r.infos[id]; !ok {
			r.infos[id] = &modInfo{}
			fresh = append(fresh, id)
		}
	}
	if len(fresh) == 0 {
		return
	}
	r.expect(len(fresh))
	r.listFiles(ctx, fresh)
	if r.sizes != nil {
		if r.fileSizes == nil {
			r.fileSizes = map[int]int64{}
		}
		maps.Copy(r.fileSizes, r.sizes(fresh))
	}
	each(fresh, func(id int) {
		info := r.infos[id]
		if page, err := r.meta.Page(ctx, id); err == nil {
			info.page = &page
		}
		r.step()
	})
}

// each runs fn over items, fetchParallel at a time.
func each[T any](items []T, fn func(T)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, fetchParallel)
	for _, item := range items {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(item)
		})
	}
	wg.Wait()
}

// expect adds n lookups to the total progress counts towards.
func (r *resolver) expect(n int) {
	r.progressMu.Lock()
	defer r.progressMu.Unlock()
	r.total += n
}

// step counts one lookup done.
func (r *resolver) step() {
	r.progressMu.Lock()
	defer r.progressMu.Unlock()
	r.done++
	if r.progress != nil && (r.done == r.total || time.Since(r.reported) >= progressEvery) {
		r.reported = time.Now()
		r.progress(r.done, r.total)
	}
}

// planNames counts the rows the sites other than Nexus must be asked about, and returns the asking. A mod the profile
// holds already has its name here.
func (r *resolver) planNames(refs []share.Ref) func(context.Context) {
	if r.names == nil {
		r.names = map[string]source.Item{}
	}
	batch := namePlan{keys: map[string][]string{}}
	for _, ref := range refs {
		r.planName(&batch, ref)
	}
	r.expect(len(batch.curseforge) + len(batch.modio) + len(batch.single))
	return func(ctx context.Context) { r.askNames(ctx, batch) }
}

// namePlan is what planNames found to ask: projects asked in one batch per site, their row keys, and the releases asked
// one by one.
type namePlan struct {
	curseforge, modio []string
	keys              map[string][]string
	single            []share.Ref
}

// nameKey is the row key of ref's release on site, and whether its name still has to be asked.
func (r *resolver) nameKey(ref share.Ref, site, pkg string) (string, bool) {
	key := r.fileRow(ref, site, pkg, "", "", ref.Version).Key
	_, known := r.names[key]
	return key, !known && r.catalogAllows(site) && !slices.ContainsFunc(r.target, ref.MatchesEntry)
}

func (r *resolver) planName(p *namePlan, ref share.Ref) {
	batched := func(ids *[]string, site string, id int, unavailable func() string) {
		pkg := strconv.Itoa(id)
		key, ask := r.nameKey(ref, site, pkg)
		if !ask || unavailable != nil && unavailable() != "" {
			return
		}
		if p.keys[site+pkg] == nil {
			*ids = append(*ids, pkg)
		}
		p.keys[site+pkg] = append(p.keys[site+pkg], key)
	}
	// A share that names the mod needs no asking; mod.io is still asked, for its page address.
	if ref.Title != "" && ref.Modio == 0 {
		return
	}
	switch {
	case ref.CurseForge != 0 && r.curseforgeNames != nil:
		batched(&p.curseforge, SiteCurseForge, ref.CurseForge, r.curseforgeUnavailable)
	case ref.Modio != 0 && r.modioMods != nil:
		batched(&p.modio, SiteModio, ref.Modio, r.modioUnavailable)
	case ref.VSModDB != "" && r.vsmoddbRelease != nil:
		if _, ask := r.nameKey(ref, SiteVSModDB, ref.VSModDB); ask {
			p.single = append(p.single, ref)
		}
	case ref.Paradox != "" && r.paradoxVersion != nil:
		if _, ask := r.nameKey(ref, SiteParadox, ref.Paradox); ask {
			p.single = append(p.single, ref)
		}
	}
}

func (r *resolver) askNames(ctx context.Context, p namePlan) {
	put := func(site, id string, item source.Item) {
		for _, key := range p.keys[site+id] {
			r.names[key] = item
		}
		r.step()
	}
	if len(p.curseforge) > 0 {
		found := r.curseforgeNames(ctx, p.curseforge)
		for _, id := range p.curseforge {
			put(SiteCurseForge, id, source.Item{Name: found[id]})
		}
	}
	if len(p.modio) > 0 {
		found := r.modioMods(ctx, p.modio)
		for _, id := range p.modio {
			put(SiteModio, id, found[id])
		}
	}
	var mu sync.Mutex
	each(p.single, func(ref share.Ref) {
		defer r.step()
		key, item := r.askRelease(ctx, ref)
		mu.Lock()
		defer mu.Unlock()
		r.names[key] = item
	})
}

// askRelease asks the Mod DB or Paradox about one release. The keys it needs are the ref's own, so it reads no shared state.
func (r *resolver) askRelease(ctx context.Context, ref share.Ref) (string, source.Item) {
	id := strconv.Itoa(ref.FileID)
	if ref.VSModDB != "" {
		key := SiteVSModDB + ":" + ref.VSModDB + ":" + id
		found, err := r.vsmoddbRelease(ctx, ref.VSModDB, id)
		if err != nil {
			slog.Warn("share: could not read a release", "source", SiteVSModDB, "mod", ref.VSModDB, "release", id, "err", err)
			return key, source.Item{}
		}
		return key, source.Item{Name: found.Name, Picture: found.Picture}
	}
	key := SiteParadox + ":" + ref.Paradox + ":" + id
	found, err := r.paradoxVersion(ctx, ref.Paradox, id)
	if err != nil {
		slog.Warn("share: could not read a release", "source", SiteParadox, "mod", ref.Paradox, "release", id, "err", err)
		return key, source.Item{}
	}
	return key, source.Item{Name: found.Name}
}

// catalogAllows is catalogHas for a resolver that may name no game.
func (r *resolver) catalogAllows(site string) bool { return r.game == "" || r.catalogHas(site) }

// named gives a row what its site said, or what the profile's own entry says.
func (r *resolver) named(ref share.Ref, m Mod) Mod {
	found := r.names[m.Key]
	m.Name, m.Icon = cmp.Or(found.Name, m.Name), cmp.Or(found.Picture, m.Icon)
	if i := slices.IndexFunc(r.target, ref.MatchesEntry); i >= 0 {
		key := r.target[i].Key
		if j := slices.IndexFunc(r.installed, func(in profile.Installed) bool { return in.Key == key }); j >= 0 {
			m.Name, m.Author = cmp.Or(r.installed[j].Name, m.Name), cmp.Or(m.Author, r.installed[j].Author)
		}
	}
	return m
}

func (r *resolver) hasNexus(modID, fileID int) bool {
	return slices.ContainsFunc(r.target, func(e profile.Entry) bool {
		return e.Source.Kind == profile.KindNexus && e.Source.ModID == modID && e.Source.FileID == fileID
	})
}

func (r *resolver) hasGitHub(repo, tag, asset string) bool {
	return slices.ContainsFunc(r.target, func(e profile.Entry) bool {
		return e.Source.Kind == profile.KindGitHub && strings.EqualFold(e.Source.Repo, repo) && e.Source.Tag == tag && e.Source.Asset == asset
	})
}

func datasetFile(p *smapiweb.Page, fileID int) *smapiweb.File {
	if p == nil {
		return nil
	}
	for i := range p.Downloads {
		if p.Downloads[i].ID == int64(fileID) {
			return &p.Downloads[i]
		}
	}
	return nil
}

// substitute picks the file that stands in for one Nexus no longer offers: the one nexus.ChooseFile picks for version,
// else, where no file is marked primary (the batched list marks none), the newest MAIN file.
func substitute(files []nexusmods.File, version string) *nexusmods.File {
	if f, ok := nexus.ChooseFile(files, version, 0); ok {
		return &f
	}
	var best *nexusmods.File
	for i := range files {
		f := &files[i]
		if f.Category == categoryMain && (best == nil || f.Uploaded.After(best.Uploaded) || f.Uploaded.Equal(best.Uploaded) && f.FileID > best.FileID) {
			best = f
		}
	}
	return best
}

func nexusMod(domain string, modID, fileID int, state string) Mod {
	return Mod{Key: store.NexusKey(modID, fileID), Site: SiteNexus, ModID: modID, FileID: fileID, PageURL: nexusmods.ModURL(domain, modID), State: state, IDs: []mod.ID{}}
}

// nexus resolves one Nexus file.
func (r *resolver) nexus(modID, fileID int, state string) Mod {
	m := nexusMod(r.env.Nexus.Domain, modID, fileID, state)
	info := r.infos[modID]
	if info.page != nil {
		m.Name, m.Author = info.page.Name, info.page.Author
	}
	fallbackName := func(fileName string) {
		m.fileName = fileName
		// Nexus may not answer (signed out, offline), but a mod already here says its own name.
		if i := slices.IndexFunc(r.installed, func(i profile.Installed) bool { return i.Key == m.Key }); i >= 0 {
			m.Name, m.Author = cmp.Or(m.Name, r.installed[i].Name), cmp.Or(m.Author, r.installed[i].Author)
		}
		m.Name = cmp.Or(m.Name, cleanFileName(fileName), fmt.Sprintf("Nexus mod %d", modID))
	}
	if r.hasNexus(modID, fileID) {
		m.State = StateInstalled
		fallbackName("")
		return m
	}
	if r.storedKey(m.Key) {
		m.State = StateInstalled
		fallbackName("")
		return m
	}
	if info.gone {
		m.State, m.Reason = StateUnavailable, ReasonRemoved
		fallbackName("")
		return m
	}
	fileName := ""
	if info.checked {
		var listed *nexusmods.File
		if i := slices.IndexFunc(info.files, func(f nexusmods.File) bool { return f.FileID == fileID }); i >= 0 {
			listed = &info.files[i]
		}
		chosen := listed
		if listed == nil || listed.Category == categoryOld {
			version := ""
			if listed != nil {
				version = listed.Version
			} else if df := datasetFile(info.page, fileID); df != nil {
				version = df.Version
			}
			chosen = substitute(info.files, version)
			if chosen == nil {
				m.State, m.Reason = StateUnavailable, ReasonNoFile
				fallbackName("")
				return m
			}
			m.Different, m.FileID = true, chosen.FileID
			if r.hasNexus(modID, chosen.FileID) {
				m.State = StateInstalled
			}
		}
		m.Version, m.SizeKB, fileName = chosen.Version, chosen.SizeKB, chosen.FileName
	}
	m.SizeKB = cmp.Or(m.SizeKB, r.fileSizes[m.FileID])
	df := datasetFile(info.page, m.FileID)
	if df != nil {
		m.Version = cmp.Or(m.Version, df.Version)
		m.SizeKB = cmp.Or(m.SizeKB, df.SizeInBytes/1024)
		for _, dm := range df.Mods {
			m.IDs = append(m.IDs, mod.SMAPI(dm.UniqueID))
		}
	} else if m.State == StateDownload {
		m.State = StateLater
	}
	fallbackName(fileName)
	return m
}

func cleanFileName(name string) string {
	return strings.TrimSuffix(name, path.Ext(name))
}

func (r *resolver) github(ref share.Ref) Mod {
	repo, tag, asset := ref.GitHubParts()
	owner, name, _ := strings.Cut(repo, "/")
	m := Mod{
		Key: "github:" + ref.GitHub, Site: SiteGitHub, Name: name, Author: owner, Version: tag, Repo: repo, Tag: tag, Asset: asset,
		PageURL: githubBase + repo, State: StateDownload, Unverified: true, IDs: []mod.ID{},
		Disabled: append([]mod.ID{}, ref.Disabled...), Fomod: ref.Fomod,
	}
	if r.hasGitHub(repo, tag, asset) {
		m.State = StateInstalled
	} else if r.storedKey(gh.Key(owner, name, tag, asset)) {
		m.State, r.storedKeys[m.Key] = StateInstalled, true
	}
	return m
}

// itch resolves a file the sender saved from an itch.io page, as patreon does for a post.
func (r *resolver) itch(ref share.Ref) Mod {
	return r.pageRow(ref, SiteItch, "itch:"+ref.Itch, "itch.io page "+ref.Itch, itchio.PageURL(ref.Itch), profile.KindItch, ref.Itch, ReasonItch)
}

// curseforge resolves a shared CurseForge file: installed when the profile or the store holds it, downloaded when the
// receiver has a CurseForge key, and otherwise listed as a file to fetch by hand from its page.
func (r *resolver) curseforge(ref share.Ref) Mod {
	project := strconv.Itoa(ref.CurseForge)
	m := r.fileRow(ref, SiteCurseForge, project, "CurseForge project "+project, curseforge.Driver{}.ModPageURL("", project), strconv.Itoa(ref.FileID))
	switch {
	case !r.catalogAllows("curseforge"):
		m.State, m.Reason = StateUnavailable, ReasonNoSource
	case m.State == StateInstalled:
	case r.curseforgeUnavailable != nil && r.curseforgeUnavailable() != "":
		m.State, m.Reason = StateUnavailable, ReasonCurseForgeKey
	}
	return r.named(ref, m)
}

// modio resolves a shared mod.io file: installed when the profile or the store holds it, downloaded when the receiver
// is signed in to mod.io, and otherwise waiting on that sign-in. A link names no page: mod.io names pages by slugs.
func (r *resolver) modio(ref share.Ref) Mod {
	id := strconv.Itoa(ref.Modio)
	m := r.fileRow(ref, SiteModio, id, "mod.io mod "+id, "", strconv.Itoa(ref.FileID))
	if m.State != StateInstalled && r.modioUnavailable != nil && r.modioUnavailable() != "" {
		m.State, m.Reason = StateUnavailable, ReasonModioToken
	}
	m.PageURL = r.names[m.Key].URL
	return r.named(ref, m)
}

// vsmoddb resolves a shared Mod DB release: installed when the profile or the store holds it, else downloaded.
func (r *resolver) vsmoddb(ref share.Ref) Mod {
	return r.named(ref, r.fileRow(ref, SiteVSModDB, ref.VSModDB, "Mod DB mod "+ref.VSModDB, vsmoddb.Driver{}.ModPageURL("", ref.VSModDB), ref.Version))
}

// paradox resolves a shared Paradox Mods version: installed when the profile or the store holds it, else downloaded.
func (r *resolver) paradox(ref share.Ref) Mod {
	return r.named(ref, r.fileRow(ref, SiteParadox, ref.Paradox, "Paradox mod "+ref.Paradox, paradox.Driver{}.ModPageURL("", ref.Paradox), ref.Version))
}

// fileRow is the row for a shared release of site's mod pkg, named by its file id: installed when the profile or the
// store holds it, else to download. The site id is also the entry's source kind; rev is the release the store keys it by.
func (r *resolver) fileRow(ref share.Ref, site, pkg, name, page, rev string) Mod {
	m := Mod{
		Key: site + ":" + pkg + ":" + strconv.Itoa(ref.FileID), Site: site, Name: name,
		Package: pkg, FileID: ref.FileID, Version: ref.Version, PageURL: page,
		State: StateDownload, IDs: []mod.ID{}, Disabled: append([]mod.ID{}, ref.Disabled...),
	}
	key, keyed := profile.SourceKey(profile.Source{Kind: site, Name: pkg, FileID: ref.FileID, Version: rev})
	switch {
	case slices.ContainsFunc(r.target, ref.MatchesEntry):
		m.State = StateInstalled
	case keyed && r.storedKey(key):
		m.State, r.storedKeys[m.Key] = StateInstalled, true
	}
	return m
}

// entryPicture is the picture the profile already shows for the mod ref names, so an installed row needs no lookup.
func (r *resolver) entryPicture(ref share.Ref) string {
	for _, e := range r.target {
		if e.Source.Picture != "" && ref.MatchesEntry(e) {
			return e.Source.Picture
		}
	}
	return ""
}

func (r *resolver) hasPackage(pkg, version string) bool {
	return slices.ContainsFunc(r.target, func(e profile.Entry) bool {
		return e.Source.Kind == profile.KindThunderstore && strings.EqualFold(e.Source.Name, pkg) && (version == "" || e.Source.Version == version)
	})
}

func (r *resolver) thunderstore(ref share.Ref) Mod {
	ns, name, _ := strings.Cut(ref.Package, "-")
	m := Mod{
		Key: "thunderstore:" + ref.Package + "@" + ref.Version, Site: SiteThunderstore, Name: name, Author: ns, Version: ref.Version,
		Package: ref.Package, PageURL: thunderstore.Driver{}.ModPageURL(share.SourceKeys(r.game)["thunderstore"], ref.Package),
		State: StateDownload, IDs: []mod.ID{}, Disabled: append([]mod.ID{}, ref.Disabled...),
	}
	m.Icon = r.icons[strings.ToLower(ref.Package)]
	if why, bad := r.unresolved[ref.Package]; bad {
		m.State, m.Reason, m.Detail = StateUnavailable, ReasonNotInIndex, why
	} else if r.hasPackage(ref.Package, ref.Version) {
		m.State = StateInstalled
	} else if ref.Version != "" {
		if key, ok := profile.SourceKey(profile.Source{Kind: profile.KindThunderstore, Name: ref.Package, Version: ref.Version}); ok && r.storedKey(key) {
			m.State, r.storedKeys[m.Key] = StateInstalled, true
		}
	}
	m.missing = r.missingDeps[ref.Package]
	return m
}

// patreon resolves a file the sender saved from a Patreon post. Only the post travels, so it is installed when the
// profile already holds an entry from that post and otherwise unavailable until the receiver saves the file there.
func (r *resolver) patreon(ref share.Ref) Mod {
	return r.pageRow(ref, SitePatreon, "patreon:"+ref.Patreon, "Patreon post "+ref.Patreon, patreon.PostURL(ref.Patreon), profile.KindPatreon, ref.Patreon, ReasonPatreon)
}

// pageRow is the row for a page the sender saved a file from: installed when the profile holds an entry of kind named
// source, otherwise unavailable for reason, since the page cannot be fetched from a link.
func (r *resolver) pageRow(ref share.Ref, site, key, name, page, kind, source, reason string) Mod {
	m := Mod{
		Key: key, Site: site, Name: name, State: StateInstalled,
		PageURL: page, IDs: []mod.ID{}, Disabled: append([]mod.ID{}, ref.Disabled...),
	}
	has := slices.ContainsFunc(r.target, func(e profile.Entry) bool {
		return e.Source.Kind == kind && e.Source.Name == source
	})
	if !has {
		m.State, m.Reason = StateUnavailable, reason
	}
	return m
}

// local resolves an archive the sender installed from disk. Only a paired computer's copy of its store item can
// install it; Name is the archive's file name, which the entry keeps as its source.
func (r *resolver) local(ref share.Ref) Mod {
	m := Mod{
		Key: ref.Local, Site: SiteLocal, Name: ref.LocalName, State: StateInstalled, IDs: []mod.ID{},
		Disabled: append([]mod.ID{}, ref.Disabled...),
	}
	has := slices.ContainsFunc(r.target, func(e profile.Entry) bool { return e.StoreKey() == ref.Local })
	if !has && !r.storedKey(ref.Local) {
		m.State, m.Reason = StateUnavailable, ReasonNoFile
	}
	return m
}

func (r *resolver) storedKey(key string) bool {
	if r.stored == nil || !r.stored(r.game, key) {
		return false
	}
	r.storedKeys[key] = true
	return true
}

func nexusIDs(refs []share.Ref) []int {
	var ids []int
	for _, ref := range refs {
		if ref.GitHub == "" && ref.Package == "" && ref.Local == "" && ref.Patreon == "" && ref.Itch == "" && ref.CurseForge == 0 && ref.VSModDB == "" && ref.Paradox == "" && ref.Modio == 0 && !slices.Contains(ids, ref.ModID) {
			ids = append(ids, ref.ModID)
		}
	}
	return ids
}

// heldMods are the Nexus mods of refs that the profile or the store has every listed file of.
func (r *resolver) heldMods(refs []share.Ref) map[int]bool {
	held := map[int]bool{}
	for _, ref := range refs {
		if ref.ModID == 0 {
			continue
		}
		has := r.hasNexus(ref.ModID, ref.FileID) || r.stored != nil && r.stored(r.game, store.NexusKey(ref.ModID, ref.FileID))
		if before, seen := held[ref.ModID]; !seen || before {
			held[ref.ModID] = has
		}
	}
	return held
}

// picture gives the Nexus rows their page's picture, and its name and author to those still without one (a game
// outside the SMAPI dataset). A failed lookup leaves the letter tiles.
func (r *resolver) picture(ctx context.Context, mods []Mod) {
	if r.pages == nil {
		return
	}
	unnamed := func(m Mod) bool { return m.Name == fmt.Sprintf("Nexus mod %d", m.ModID) }
	var ids []int
	for _, m := range mods {
		if m.Site == SiteNexus && (m.Icon == "" || unnamed(m)) {
			ids = append(ids, m.ModID)
		}
	}
	if len(ids) == 0 {
		return
	}
	pages, err := r.pages(ctx, ids)
	if err != nil {
		slog.Warn("share: could not read the mods' pages", "err", err)
	}
	for i := range mods {
		m := &mods[i]
		if m.Site != SiteNexus {
			continue
		}
		page := pages[m.ModID]
		m.Icon = cmp.Or(m.Icon, page.PictureURL)
		if unnamed(*m) && page.Name != "" {
			m.Name, m.Author = page.Name, cmp.Or(m.Author, page.Author)
		}
	}
}

// resolve looks every shared file up, then the dependencies the shared mods need.
func (r *resolver) resolve(ctx context.Context, refs []share.Ref) ([]Mod, []Problem) {
	r.held = r.heldMods(refs)
	names := r.planNames(refs)
	r.load(ctx, nexusIDs(refs))
	names(ctx)
	r.checkPackages(ctx, refs)
	mods := make([]Mod, 0, len(refs))
	// A source is the game's only by the receiver's own catalog; the link's sourceKeys never decide it.
	add := func(source string, ref share.Ref, m Mod) {
		if source != "" && r.game != "" && !r.catalogHas(source) {
			m.State, m.Reason = StateUnavailable, ReasonNoSource
		}
		if m.Icon == "" && m.State == StateInstalled {
			m.Icon = r.entryPicture(ref)
		}
		described(ref, &m)
		m.extras = ref.Extras
		for _, fileID := range ref.Extras {
			r.storedKey(store.NexusKey(ref.ModID, fileID))
		}
		mods = append(mods, m)
	}
	for _, ref := range refs {
		switch {
		case ref.Local != "":
			add("", ref, r.local(ref))
		case ref.Patreon != "":
			add("patreon", ref, r.patreon(ref))
		case ref.Itch != "":
			add("itch", ref, r.itch(ref))
		case ref.CurseForge != 0:
			add("curseforge", ref, r.curseforge(ref))
		case ref.Modio != 0:
			add("modio", ref, r.modio(ref))
		case ref.VSModDB != "":
			add("vsmoddb", ref, r.vsmoddb(ref))
		case ref.Paradox != "":
			add("paradox", ref, r.paradox(ref))
		case ref.Package != "":
			add("thunderstore", ref, r.thunderstore(ref))
		case ref.GitHub != "":
			add("github", ref, r.github(ref))
		default:
			m := r.nexus(ref.ModID, ref.FileID, StateDownload)
			m.Disabled, m.Fomod, m.Overlay = append([]mod.ID{}, ref.Disabled...), ref.Fomod, ref.Overlay
			add("nexus", ref, m)
		}
		// A mod the sender marked implicit is offered as a dependency, as one the preview adds itself is.
		if last := &mods[len(mods)-1]; ref.Implicit {
			last.Implicit = true
			if last.State == StateDownload {
				last.State = StateDependency
			}
		}
	}
	if !share.RecordsReasons(refs) {
		r.inferReasons(mods)
	}
	deps, probs := r.dependencies(ctx, mods)
	mods = append(mods, deps...)
	r.picture(ctx, mods)
	return mods, r.findings(mods, probs)
}

// described fills a row from what the share says about the mod. A GitHub row's name is its repository and a local
// row's its archive, which the import keys by, so those stay.
func described(ref share.Ref, m *Mod) {
	if m.Site != SiteGitHub && m.Site != SiteLocal {
		m.Name = cmp.Or(ref.Title, m.Name)
	}
	// A replaced file is not the version the sender had.
	if !m.Different {
		m.Version = cmp.Or(m.Version, ref.Label)
	}
	m.Icon = cmp.Or(m.Icon, ref.Picture)
}

// asInstalled presents a resolved mod to the problem checks as installed.
func asInstalled(m Mod, df *smapiweb.File) []framework.Mod {
	var out []framework.Mod
	for _, dm := range df.Mods {
		mf := smapimanifest.Manifest{Name: dm.Name, Version: dm.Version, UpdateKeys: dm.UpdateKeys}.WithModID(mod.SMAPI(dm.UniqueID))
		for _, d := range dm.Dependencies {
			mf.Dependencies = append(mf.Dependencies, mod.NewDependency(mod.SMAPI(d.UniqueID), d.MinimumVersion, d.Required))
		}
		out = append(out, framework.Mod{Key: m.Key, SourceKind: profile.KindNexus, Enabled: true, Manifest: mf})
	}
	return out
}

// inferReasons gives a share that recorded no install reasons the ones its Nexus files imply: a file another shared file
// requires is implicit. Thunderstore packages are inferred by the queue, which resolves their dependencies.
func (r *resolver) inferReasons(mods []Mod) {
	provides := map[string]string{}
	var listed []string
	needs := map[string][]string{}
	for _, m := range mods {
		if m.Site != SiteNexus {
			continue
		}
		df := datasetFile(r.infos[m.ModID].page, m.FileID)
		if df == nil {
			continue
		}
		listed = append(listed, m.Key)
		for _, i := range asInstalled(m, df) {
			provides[i.ModID().Fold()] = m.Key
			for _, d := range i.Dependencies {
				if d.Required {
					needs[m.Key] = append(needs[m.Key], d.ModID().Fold())
				}
			}
		}
	}
	requires := map[string][]string{}
	for _, key := range listed {
		for _, id := range needs[key] {
			if by, ok := provides[id]; ok {
				requires[key] = append(requires[key], by)
			}
		}
	}
	implicit := profile.InferImplicit(requires)
	for i := range mods {
		mods[i].Implicit = mods[i].Implicit || implicit[mods[i].Key]
	}
}

func (r *resolver) dependencies(ctx context.Context, mods []Mod) ([]Mod, []Problem) {
	var all []framework.Mod
	for _, i := range r.installed {
		all = append(all, framework.Mod{Key: i.Key, SourceKind: i.Source.Kind, Enabled: i.Enabled, Manifest: i.Manifest})
	}
	shared := map[string]Mod{}
	dependents := map[string]string{}
	for _, m := range mods {
		if m.Site != SiteNexus || m.State != StateDownload {
			continue
		}
		if df := datasetFile(r.infos[m.ModID].page, m.FileID); df != nil {
			shared[m.Key] = m
			for _, i := range asInstalled(m, df) {
				dependents[i.ModID().Fold()] = m.Key
				all = append(all, i)
			}
		}
	}
	found := problems.Check(ctx, r.meta, r.env, all, r.requirements)
	var deps []Mod
	var probs []Problem
	// One batched listing for every dependency's page, not one per dependency.
	var wanted []int
	for _, miss := range found.Missing {
		if _, ok := dependents[miss.DependentID.Fold()]; ok && !miss.External && miss.Where != nil && miss.Where.Site == "Nexus" && miss.Where.FileID > 0 {
			wanted = append(wanted, miss.Where.PageID)
		}
	}
	r.load(ctx, wanted)
	for _, miss := range found.Missing {
		key, ok := dependents[miss.DependentID.Fold()]
		if miss.External || !ok || r.addDependency(ctx, miss.Where, mods, &deps) {
			continue
		}
		p := Problem{Kind: ProblemMissing, Key: key, Name: miss.DependentName, Detail: miss.ID.Local()}
		if miss.Where != nil {
			p.URL = miss.Where.URL
		}
		probs = append(probs, p)
	}
	for _, b := range found.Broken {
		if _, ok := shared[b.Key]; ok {
			probs = append(probs, Problem{Kind: ProblemBroken, Key: b.Key, Name: b.Name, Detail: b.BrokeIn})
		}
	}
	known := components.KnownBrokenFor(ctx, r.game)
	for _, m := range mods {
		if e, ok := known.Find(brokenModOf(m), r.env.GameVersion); ok {
			probs = append(probs, Problem{Kind: ProblemBroken, Key: m.Key, Name: m.Name, Detail: e.Reason})
		}
	}
	return deps, probs
}

// brokenModOf is a shared mod as a known-broken list names it; a package without a version takes the newest, which
// cannot be judged before it is fetched.
func brokenModOf(m Mod) components.BrokenMod {
	b := components.BrokenMod{GitHub: m.Repo, Version: m.Version}
	switch m.Site {
	case SiteThunderstore:
		b.ID = mod.NewID(mod.FormatThunderstore, m.Package)
	case SiteNexus:
		b.NexusID = m.ModID
	}
	return b
}

// addDependency adds the file that satisfies a missing dependency to deps, unless the import already has it, and
// reports whether the dependency is dealt with; false means nothing installable is known for it.
func (r *resolver) addDependency(ctx context.Context, where *problems.Ref, mods []Mod, deps *[]Mod) bool {
	if where == nil {
		return false
	}
	var m Mod
	switch {
	case where.Site == "Nexus" && where.FileID > 0:
		r.load(ctx, []int{where.PageID})
		m = r.nexus(where.PageID, int(where.FileID), StateDependency)
	case where.Site == "GitHub" && where.GitHub != "":
		owner, name, _ := strings.Cut(where.GitHub, "/")
		m = Mod{
			Key: "dep-github:" + where.GitHub, Site: SiteGitHub, Name: name, Author: owner, Repo: where.GitHub,
			PageURL: githubBase + where.GitHub, State: StateDependency, Unverified: true, IDs: []mod.ID{},
		}
	default:
		return false
	}
	if m.State == StateInstalled || slices.ContainsFunc(mods, func(x Mod) bool { return x.Key == m.Key }) || slices.ContainsFunc(*deps, func(x Mod) bool { return x.Key == m.Key }) {
		return true
	}
	*deps = append(*deps, m)
	return true
}

// findings adds what the resolved mods say about themselves to the problems already found.
func (r *resolver) findings(mods []Mod, probs []Problem) []Problem {
	out := []Problem{}
	unconfirmed, needsNexus := false, false
	for _, m := range mods {
		if m.Site == SiteNexus {
			unconfirmed = unconfirmed || r.infos[m.ModID].failed
			needsNexus = needsNexus || m.State == StateDownload || m.State == StateDependency || m.State == StateLater
		}
		if m.State != StateUnavailable {
			continue
		}
		kind, url := ProblemRemoved, m.PageURL
		switch m.Reason {
		case ReasonNoFile:
			kind = ProblemNoFile
		case ReasonNotInIndex:
			// The index lists no page for it, so a link would only reach a missing one.
			kind, url = ProblemNotOnSource, ""
		}
		out = append(out, Problem{Kind: kind, Key: m.Key, Name: m.Name, URL: url, Site: m.Site})
	}
	out = append(out, probs...)
	if r.signedIn && !r.premium && needsNexus {
		out = append(out, Problem{Kind: ProblemFree})
	}
	if unconfirmed {
		out = append(out, Problem{Kind: ProblemUnconfirmed})
	}
	return out
}

// catalogHas reports whether the receiver's catalog lists source id for the resolver's game.
func (r *resolver) catalogHas(id string) bool {
	g, ok := components.Game(r.game)
	if !ok {
		return false
	}
	_, ok = g.Source(id)
	return ok
}

// loadIcons reads every Thunderstore ref's icon at once: decoding the cached index costs most of a CPU second.
func (r *resolver) loadIcons(refs []share.Ref) {
	if r.packageIcons == nil {
		return
	}
	var names []string
	for _, ref := range refs {
		if ref.Package != "" {
			names = append(names, ref.Package)
		}
	}
	if len(names) > 0 {
		r.icons = r.packageIcons(names)
	}
}

// checkPackages asks which of the refs' Thunderstore packages the index cannot resolve; the profile's own are not asked.
func (r *resolver) checkPackages(ctx context.Context, refs []share.Ref) {
	r.loadIcons(refs)
	if r.unresolvable == nil {
		return
	}
	var reqs []queue.Request
	for _, ref := range refs {
		if ref.Package != "" && !r.hasPackage(ref.Package, ref.Version) {
			reqs = append(reqs, queue.Request{Package: ref.Package, Version: ref.Version})
		}
	}
	if len(reqs) > 0 {
		r.unresolved, r.missingDeps = r.unresolvable(ctx, reqs)
	}
}
