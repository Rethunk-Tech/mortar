// Package sharesvc is the window's side of sharing: it builds the links and .mortar files of a profile, turns a
// link or file into a preview that resolves every mod before anything downloads, and on the user's word creates
// the profile and fills the download queue.
package sharesvc

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Rethunk-Tech/go-nexusmods"

	gh "github.com/Rethunk-Tech/go-github"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/hostedlink"
	"github.com/Rethunk-Tech/mortar/internal/i18n"
	"github.com/Rethunk-Tech/mortar/internal/ids"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/winhost"

	"github.com/Rethunk-Tech/go-safefs"
	gamepkg "github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/migrate"
	"github.com/Rethunk-Tech/mortar/internal/pack"
	"github.com/Rethunk-Tech/mortar/internal/problems"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/queue"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/paradox"
	"github.com/Rethunk-Tech/mortar/internal/source/vsmoddb"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// ArrivedEvent carries an Arrival to the window.
const ArrivedEvent = "share:arrived"

// DiscordLimit is the length of a message Discord accepts, which the link's meter is drawn against.
const DiscordLimit = share.DiscordLimit

// Kinds of Arrival.
const (
	ArrivalLink = "link"
	ArrivalFile = "file"
	ArrivalMod  = "mod"
)

const filePerm = 0o644

func historyBatchID() string {
	return "share-" + ids.New()
}

var (
	// ErrNoPreview means Import was asked for without a preview to act on.
	ErrNoPreview = usererr.Wrap(usererr.Invalid, errors.New("there is nothing to import: open a link or file first"))
	// ErrStalePreview means Import named a preview other than the one the service holds.
	ErrStalePreview = usererr.Wrap(usererr.Invalid, errors.New("the preview changed: check it again before importing"))
	// ErrSignedOut means the import has Nexus downloads and no account is signed in.
	ErrSignedOut = usererr.Wrap(usererr.Permission, errors.New("sign in to Nexus Mods before importing mods from Nexus"))
)

// Arrival is a link, a .mortar file, or a mod route that reached the app from outside. It is only ever shown in the
// import dialog or used to select a mod; nothing is imported by arriving.
type Arrival struct {
	ID    int    `json:"id"`
	Kind  string `json:"kind"`
	Value string `json:"value"`
	Game  string `json:"game,omitempty"`
	ModID int    `json:"modId,omitempty"`
}

// Queue is the download queue's part in an import.
type Queue interface {
	Add(ctx context.Context, reqs []queue.Request) ([]queue.Item, error)
	AddPartial(ctx context.Context, reqs []queue.Request, failed func(queue.Request, error)) ([]queue.Item, error)
}

// PreviewProgressEvent counts the mod pages a preview has looked up, which takes minutes for a big profile.
const PreviewProgressEvent = "share:preview-progress"

const progressEvery = 200 * time.Millisecond

// PreviewProgress is the count PreviewProgressEvent carries.
type PreviewProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// Deps is what the service needs from the rest of the app.
type Deps struct {
	Profiles *profile.Store
	Meta     problems.Meta
	// Files lists a Nexus mod's files; it is only called while SignedIn.
	Files func(ctx context.Context, t nexusmods.Title, modID int) ([]nexusmods.File, error)
	// FilesOf is Files for many mods, batched; nil asks Files for each.
	FilesOf  func(ctx context.Context, t nexusmods.Title, modIDs []int) (map[int][]nexusmods.BatchFile, error)
	SignedIn func() bool
	Premium  func() bool
	// Imported runs after an import has added its entries, to record what they arrived without; nil does nothing.
	Imported func()
	// CollectionArchive downloads a collection's curator archive by the API path Nexus reports; nil disables it.
	CollectionArchive func(ctx context.Context, downloadLink string) ([]byte, error)
	Env               func(game string) problems.Environment
	// NexusPages gives many Nexus pages' data in a few batched requests, for the requirements they list; nil skips them.
	NexusPages problems.NexusPagesOf
	// FileSizes gives the sizes in KB, by file id, already saved for these Nexus mods; nil knows none.
	FileSizes func(game string, modIDs []int) map[int]int64
	Queue     Queue
	// Unresolvable maps each Thunderstore package of reqs the community's index cannot resolve to why, so the preview
	// shows it as unavailable instead of the import failing; nil checks nothing.
	Unresolvable func(ctx context.Context, game, profileID string, reqs []queue.Request) (unavailable map[string]string, missing map[string][]string)
	// PackageIcons gives the icon address of each Thunderstore package (Namespace-Name) the game's cached index holds,
	// keyed by lower-case name; nil leaves previewed packages without icons.
	PackageIcons func(game string, names []string) map[string]string
	// PackCode reads r2modman codes; the zero value talks to the real Thunderstore.
	PackCode pack.Code
	// PackFolder is the player's own r2modman or Gale data folder, for managers kept outside their default places.
	PackFolder func() string
	// Stored reports whether a source key is already available in Mortar's store.
	// Shipped tells which of a store item's files are still as installed.
	Shipped func(game, key string) func(rel string, data []byte) bool
	Stored  func(game, key string) bool
	// Dismissals keeps the dismissed problems of each profile; nil means a share neither carries nor adopts them.
	Dismissals Dismissals
	// Dir is the data folder holding pending-configs.json; empty keeps pending imports in memory only.
	Dir string
	// Emit is nil in tests that do not watch events.
	Emit func(name string, data any)
}

// Service is the sharing service.
type Service struct {
	d    Deps
	host hostedlink.Client
	// App is set after application.New, for dialogs and the clipboard.
	App winhost.Host
	// QueueChanged writes a pending import's config files as its mods finish installing, and forgets the import
	// once its downloads are settled. It is a field so the window cannot call it; wire it to queue.Deps.Changed.
	QueueChanged func(queue.State)

	// applyMu serialises queueChanged, which edits the pending imports and saves them.
	applyMu sync.Mutex
	mu      sync.Mutex
	nextID  int
	inbox   []Arrival
	current *session
	// synced is the preview sync made for itself, apart from the one the import dialog is showing.
	synced *session
	// gen counts previews started and discards, so a preview that finishes after a newer one does not replace it.
	gen     int
	pending []*pending
	retry   *time.Timer
	// closed stops armPendingRetry from starting a retry after Close, which no longer waits on one.
	closed bool
	// lastExport is the file SaveFile or ExportCollection last wrote.
	lastExport string
	lastQ      queue.State
	recheck    time.Duration
}

// NewService returns the service.
func NewService(d Deps) *Service {
	s := &Service{d: d, recheck: 5 * time.Second}
	s.pending = loadPending(d.Dir)
	s.QueueChanged = s.queueChanged
	return s
}

// Close stops the pending-import retry and waits for the applies and profile layouts it can have started, so no write
// outlives the call.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	if s.retry != nil {
		s.retry.Stop()
		s.retry = nil
	}
	s.mu.Unlock()
	// applyMu is held for a whole apply, so taking it waits out one already under way, and holding it through the
	// layout wait keeps a new apply from starting meanwhile.
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	if s.d.Profiles != nil {
		s.d.Profiles.WaitSyncs()
	}
}

// session is the preview the dialog is showing, kept so Import acts on exactly what was shown.
type session struct {
	id   string
	game string
	// detached marks sync's preview, which is kept in synced.
	detached bool
	// infos and names are what the preview looked up, which resolving again against another profile reuses.
	infos     map[int]*modInfo
	names     map[string]source.Item
	preview   Preview
	notes     string
	favourite bool
	configs   []share.Config
	// loaderConfigs are the loader's own config files, written into the profile as soon as it exists.
	loaderConfigs []share.LoaderConfig
	// changedFiles are the sender's changed copies of mod files, written into the profile like the loader's configs.
	changedFiles []share.ChangedFile
	// packFiles are an imported pack's config and loose files by profile path; importedFrom is the local profile
	// folder it was read from.
	packFiles    map[string][]byte
	importedFrom string
	// carried are the pack's local mods, whose rows are keyed by their index (carriedKey).
	carried    []pack.LocalMod
	origin     string
	collection *profile.CollectionRef
	// archiveLink is the collection's archive path; archiveTried marks that Import already fetched it.
	archiveLink  string
	archiveTried bool
	// target is the profile the preview was resolved against; refs are what it resolved.
	target   string
	refs     []share.Ref
	stored   map[string]bool
	external []migrate.ModPreview
	groups   []share.FileGroup
	choices  share.ProblemChoices
}

func (s *Service) emit(name string, data any) {
	if s.d.Emit != nil {
		s.d.Emit(name, data)
	}
}

// --- Share ---

// Omitted is an enabled or switched-off mod a link cannot carry. Reason is "local", "off", "file" (its
// page is known, the file on it is not), "option" (a mod the share options leave to the receiver's resolver),
// "dev" (a test helper Develop added, which never leaves this computer) or "unknown". Count is how many of the profile's mods the entry holds, so the dialog
// can say how many it means.
type Omitted struct {
	// Key is an entry to set a page for, when the reason is one a page would settle.
	Key    string `json:"key,omitempty"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Group is the shared mods of one source: "nexus" or "github".
type Group struct {
	Source string   `json:"source"`
	Count  int      `json:"count"`
	Mods   []string `json:"mods"`
}

// Info is what the Share dialog shows. Web and App are empty when the profile is too large for a link.
type Info struct {
	Name   string `json:"name"`
	Web    string `json:"web"`
	App    string `json:"app"`
	Length int    `json:"length"`
	Limit  int    `json:"limit"`
	// Count is how many store items the share names.
	Count int `json:"count"`
	// Mods is how many of the profile's mods the share carries, counted as the profile's own mod count is; added to
	// the Count of every LeftOut entry it is that count, so the dialog never leaves a mod unexplained.
	Mods int `json:"mods"`
	// Paired is how many mods a paired computer gets: Mods, and the ones only their files can carry.
	Paired   int       `json:"paired"`
	TooLarge bool      `json:"tooLarge"`
	Groups   []Group   `json:"groups"`
	LeftOut  []Omitted `json:"leftOut"`
	// Hosted is this profile's short link when one has been created on this computer.
	Hosted *Hosted `json:"hosted,omitempty"`
}

func (s *Service) find(game, id string) (profile.Profile, error) {
	p, err := s.d.Profiles.Get(game, id)
	if err != nil {
		return profile.Profile{}, err
	}
	return s.d.Profiles.Current(game, p), nil
}

func entryNames(e profile.Entry, withDisabled bool) []string {
	var names []string
	for _, m := range e.Mods {
		if (withDisabled || e.Enabled(m.ID)) && m.Name != "" && !slices.Contains(names, m.Name) {
			names = append(names, m.Name)
		}
	}
	if len(names) == 0 {
		names = append(names, displayName(e))
	}
	return names
}

func displayName(e profile.Entry) string {
	if e.Source.Name != "" {
		return e.Source.Name
	}
	return e.Key
}

func reasonOf(e profile.Entry) string {
	if e.Source.Kind == profile.KindLocal {
		return "local"
	}
	if e.Source.Kind == profile.KindNexus && e.Source.ModID > 0 && e.Source.FileID == 0 {
		return "file"
	}
	return "unknown"
}

func withEntryKeys(p profile.Profile, keys []string) profile.Profile {
	p = p.WithoutDev()
	if len(keys) == 0 {
		return p
	}
	want := make(map[string]bool, len(keys))
	for _, k := range keys {
		want[k] = true
	}
	out := p
	entries := make([]profile.Entry, 0, len(keys))
	for _, e := range p.Entries {
		if want[e.Key] {
			entries = append(entries, e)
		}
	}
	out.Entries = entries
	return out
}

// Share builds the link of a profile, and what it holds and leaves out. keys, when set, keeps only those entries.
func (s *Service) Share(game, profileID string, keys []string, include share.Include) (Info, error) {
	p, err := s.find(game, profileID)
	if err != nil {
		return Info{}, err
	}
	dev := devLeftOut(p, keys)
	p = withEntryKeys(p, keys)
	info, err := describe(game, p, s.d.Profiles.ShareFacts(game, p), include)
	if err != nil {
		return Info{}, err
	}
	info.LeftOut = append(info.LeftOut, dev...)
	info.Hosted = s.hostedRecord(game, profileID)
	return info, nil
}

// devLeftOut names the test helpers among the shared entries (all of them when keys is empty): a share strips them,
// yet the profile's own mod count holds them, so the dialog lists them as left out.
func devLeftOut(p profile.Profile, keys []string) []Omitted {
	var out []Omitted
	for _, e := range p.Entries {
		if e.DevOnly && !e.Source.Bundled() && (len(keys) == 0 || slices.Contains(keys, e.Key)) && len(e.Mods) > 0 {
			out = append(out, Omitted{Name: strings.Join(entryNames(e, true), ", "), Reason: "dev", Count: len(e.Mods)})
		}
	}
	return out
}

func describe(game string, p profile.Profile, facts profile.ShareFacts, include ...share.Include) (Info, error) {
	inc := share.DefaultInclude()
	if len(include) > 0 {
		inc = include[0]
	}
	_, left, off := share.Collect(p, inc)
	info := Info{Name: p.Name, Limit: DiscordLimit, Groups: []Group{}, LeftOut: []Omitted{}}
	res, err := share.Encode(game, p, facts, inc)
	switch {
	case err == nil:
		info.Web, info.App, info.Length = res.Web, res.App, len(res.Web)
	case errors.Is(err, share.ErrTooLarge):
		info.TooLarge = true
	default:
		return Info{}, err
	}
	byStore := map[string][]profile.Entry{}
	for _, e := range p.Entries {
		if !e.Source.Bundled() {
			byStore[e.StoreKey()] = append(byStore[e.StoreKey()], e)
		}
	}
	leftKeys := map[string]bool{}
	for _, l := range left {
		leftKeys[l.Key] = true
		info.LeftOut = append(info.LeftOut, Omitted{Key: byStore[l.Key][0].Key, Name: storeNames(byStore[l.Key]), Reason: reasonOfKey(byStore[l.Key]), Count: modsIn(byStore[l.Key])})
	}
	offKeys := map[string]bool{}
	for _, key := range off {
		offKeys[key] = true
		info.LeftOut = append(info.LeftOut, Omitted{Name: storeNames(byStore[key]), Reason: "off", Count: modsIn(byStore[key])})
	}
	groupAt := map[string]int{}
	counted := map[string]bool{}
	optionKeys := map[string]bool{}
	for _, e := range p.Entries {
		key := e.StoreKey()
		if e.Source.Bundled() || leftKeys[key] || offKeys[key] {
			continue
		}
		// The link names the mods the player chose; a library only brought in to satisfy another travels when the
		// receiver's resolver fetches it, and the option to include libraries names it instead.
		if !inc.Libraries && !slices.ContainsFunc(byStore[key], func(o profile.Entry) bool { return !o.Implicit }) {
			optionKeys[key] = true
			continue
		}
		at, ok := groupAt[e.Source.Kind]
		if !ok {
			at = len(info.Groups)
			info.Groups = append(info.Groups, Group{Source: e.Source.Kind})
			groupAt[e.Source.Kind] = at
		}
		g := &info.Groups[at]
		if !counted[key] {
			counted[key] = true
			g.Count++
			info.Count++
			info.Mods += modsIn(byStore[key])
		}
		for _, name := range entryNames(e, false) {
			if !slices.Contains(g.Mods, name) {
				g.Mods = append(g.Mods, name)
			}
		}
	}
	// A mod left to the receiver's resolver is in no group, and a mod with no source reaches no group either: both
	// are named under Which? so included plus left out is the profile's own mod count.
	for _, e := range p.Entries {
		key := e.StoreKey()
		if e.Source.Bundled() || counted[key] || leftKeys[key] || offKeys[key] {
			continue
		}
		leftKeys[key] = true
		reason := "unknown"
		if optionKeys[key] {
			reason = "option"
		}
		info.LeftOut = append(info.LeftOut, Omitted{Name: storeNames(byStore[key]), Reason: reason, Count: modsIn(byStore[key])})
	}
	info.Paired = info.Mods + filesOnly(p, inc, left, byStore)
	return info, nil
}

// filesOnly counts the mods of the left-out items a paired computer still gets, since it copies their files.
func filesOnly(p profile.Profile, inc share.Include, left []share.LeftOut, byStore map[string][]profile.Entry) int {
	inc.LocalFiles = true
	_, still, _ := share.Collect(p, inc)
	n := 0
	for _, l := range left {
		if !slices.ContainsFunc(still, func(o share.LeftOut) bool { return o.Key == l.Key }) {
			n += modsIn(byStore[l.Key])
		}
	}
	return n
}

// modsIn counts the mods the entries cut from one store item hold, as the profile's own mod count does.
func modsIn(entries []profile.Entry) int {
	n := 0
	for _, e := range entries {
		n += len(e.Mods)
	}
	return n
}

// storeNames lists every name the entries cut from one store item hold, switched-off mods included.
func storeNames(entries []profile.Entry) string {
	var names []string
	for _, e := range entries {
		for _, name := range entryNames(e, true) {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return strings.Join(names, ", ")
}

// reasonOfKey says why the first entry cut from a store item cannot travel.
func reasonOfKey(entries []profile.Entry) string {
	if len(entries) == 0 {
		return "unknown"
	}
	return reasonOf(entries[0])
}

// Saved is the outcome of SaveFile. Path is empty when the dialog was cancelled; Skipped lists the config files
// left out for their size or name.
type Saved struct {
	Path    string   `json:"path"`
	Skipped []string `json:"skipped"`
}

var fileNameUnsafe = strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", "\"", "-", "<", "-", ">", "-", "|", "-")

// SaveFile asks where to save the profile as a .mortar file, and writes it there.
func (s *Service) SaveFile(game, profileID string, keys []string, include share.Include) (Saved, error) {
	p, err := s.find(game, profileID)
	if err != nil {
		return Saved{}, err
	}
	p = withEntryKeys(p, keys)
	modsDir, err := s.d.Profiles.ModsDir(game, profileID)
	if err != nil {
		return Saved{}, err
	}
	dest, err := s.App.SaveFile(winhost.Dialog{Filename: fileNameUnsafe.Replace(p.Name) + ".mortar", Filters: []winhost.Filter{{Name: i18n.T("Mortar profile (.mortar)"), Pattern: "*.mortar"}}})
	if err != nil || dest == "" {
		return Saved{Skipped: []string{}}, err
	}
	if !strings.EqualFold(filepath.Ext(dest), ".mortar") {
		dest += ".mortar"
	}
	var buf bytes.Buffer
	skipped, err := share.Write(&buf, game, p, modsDir, s.WithDismissed(game, profileID, include))
	if err != nil {
		return Saved{}, err
	}
	if err := safefs.WriteFileAtomic(dest, buf.Bytes(), filePerm); err != nil {
		return Saved{}, err
	}
	s.mu.Lock()
	s.lastExport = dest
	s.mu.Unlock()
	return Saved{Path: dest, Skipped: append([]string{}, skipped...)}, nil
}

// ExportBytes writes the profile's .mortar payload in memory.
//
//wails:ignore
func (s *Service) ExportBytes(game, profileID string, include share.Include) ([]byte, []string, error) {
	// A paired computer copies the files, so what only this profile folder or a local key holds is made servable.
	if include.LocalFiles {
		if err := s.d.Profiles.PrepareSend(context.Background(), game, profileID); err != nil {
			return nil, nil, err
		}
	}
	p, err := s.find(game, profileID)
	if err != nil {
		return nil, nil, err
	}
	modsDir, err := s.d.Profiles.ModsDir(game, profileID)
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	skipped, err := share.Write(&buf, game, p, modsDir, s.WithDismissed(game, profileID, include))
	if err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), skipped, nil
}

// --- Import ---

// PickFile asks for a .mortar file and returns its path, or "" when the dialog is cancelled.
func (s *Service) PickFile() (string, error) {
	return s.App.OpenFile(winhost.Dialog{Title: i18n.T("Open a profile file"), Filters: []winhost.Filter{
		{Name: i18n.T("Profile (.mortar, .r2z, .zip)"), Pattern: "*.mortar;*.r2z;*.zip"},
		{Name: i18n.T("Mortar profile (.mortar)"), Pattern: "*.mortar"},
		{Name: i18n.T("{app} profile (.r2z)", "app", "r2modman or Gale"), Pattern: "*.r2z"},
		{Name: i18n.T("{source} modpack (.zip)", "source", "Thunderstore"), Pattern: "*.zip"},
	}})
}

// ReadClipboard returns the clipboard's text. It is called only when the user presses Paste in the import dialog.
func (s *Service) ReadClipboard() string {
	text, _ := s.App.ClipboardText()
	return text
}

// IsCollectionURL reports whether text is the link of a Nexus collection page, which Mortar opens in the import
// dialog like a share link.
func IsCollectionURL(text string) bool {
	_, slug, _, ok := parseCollectionURL(text)
	return ok && slug != ""
}

// PreviewLink reads a share link, or a bare payload, and resolves what it names against the profile it would join
// (profileID may be empty).
func (s *Service) PreviewLink(ctx context.Context, game, text, profileID string) (Preview, error) {
	if domain, slug, revision, ok := parseCollectionURL(text); ok {
		return s.previewCollection(ctx, game, domain, slug, revision, profileID)
	}
	if domain, modID, ok := nexusmods.ParseModURL(text); ok {
		return s.previewModPage(ctx, game, domain, modID, profileID)
	}
	if in := (pack.Input{Text: text}); s.isPackCode(in) {
		d, err := s.readPack(ctx, in)
		if err != nil {
			return Preview{}, err
		}
		return s.previewDraft(ctx, game, d, profileID, "")
	}
	if route, ok := parseShortRoute(text); ok {
		payload, err := fetchSharePayload(ctx, route)
		if err != nil {
			return Preview{}, err
		}
		text = payload
	}
	shared, err := share.Parse(text)
	if err != nil {
		return Preview{}, unreadable(err)
	}
	if err := sameGame(shared, game); err != nil {
		return Preview{}, err
	}
	return s.preview(ctx, game, shared, "", nil, profileID, profile.OriginLink)
}

// sameGame refuses a share made for another game, whose mods the game could not load.
func sameGame(shared share.Shared, game string) error {
	if shared.Game == "" {
		return nil
	}
	if _, err := gamepkg.Require(shared.Game); err != nil {
		return err
	}
	if shared.Game != game {
		return usererr.New(usererr.OtherGame, "this share is for "+shared.Game+", not "+game)
	}
	return nil
}

// unreadable tags why a link, file or payload someone sent could not be read, so the import dialog can say so.
func unreadable(err error) error {
	switch {
	case errors.Is(err, share.ErrNewerVersion):
		return usererr.Wrap(usererr.Outdated, err)
	case errors.Is(err, share.ErrNotLink):
		return usererr.Wrap(usererr.Invalid, err)
	case errors.Is(err, share.ErrMalformed), errors.Is(err, share.ErrTooLarge), errors.Is(err, share.ErrBadFile):
		return usererr.Wrap(usererr.Damaged, err)
	}
	return err
}

// PreviewFile reads a .mortar file, or another manager's pack (an r2modman .r2z, a Thunderstore modpack zip, a profile
// folder), and resolves what it names.
func (s *Service) PreviewFile(ctx context.Context, game, file, profileID string) (Preview, error) {
	if d, err := s.readPack(ctx, pack.Input{Path: file}); err == nil {
		return s.previewDraft(ctx, game, d, profileID, "")
	} else if !errors.Is(err, pack.ErrUnknown) {
		return Preview{}, err
	}
	pv, err := share.Read(file)
	if err != nil {
		return Preview{}, unreadable(err)
	}
	return s.previewShared(ctx, game, pv, profileID)
}

// previewBytes reads a .mortar file received in memory and resolves what it names.
func (s *Service) previewBytes(ctx context.Context, game string, data []byte, profileID string) (Preview, error) {
	pv, err := share.ReadBytes(data)
	if err != nil {
		return Preview{}, unreadable(err)
	}
	return s.previewShared(ctx, game, pv, profileID)
}

// previewShared resolves a read .mortar file and keeps its groups on the session for the import.
func (s *Service) previewShared(ctx context.Context, game string, pv share.Preview, profileID string) (Preview, error) {
	if err := sameGame(pv.Shared, game); err != nil {
		return Preview{}, err
	}
	out, err := s.preview(ctx, game, pv.Shared, pv.Notes, pv.Configs, profileID, profile.OriginMortar)
	if err != nil {
		return Preview{}, err
	}
	out.Settings += len(pv.LoaderConfigs) + len(pv.ChangedFiles)
	out.ChangedFiles = changedPaths(pv.ChangedFiles)
	out.Choices = pv.Choices.Count()
	s.mu.Lock()
	if cur := s.sessionByID(out.Session); cur != nil {
		cur.favourite = pv.Favourite
		cur.groups = pv.Groups
		cur.choices = pv.Choices
		cur.loaderConfigs = pv.LoaderConfigs
		cur.changedFiles = pv.ChangedFiles
		cur.preview.Settings = out.Settings
		cur.preview.ChangedFiles = out.ChangedFiles
	}
	s.mu.Unlock()
	return out, nil
}

// changedPaths are the paths of a share's changed copies, sorted.
func changedPaths(files []share.ChangedFile) []string {
	if len(files) == 0 {
		return nil
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	slices.Sort(paths)
	return paths
}

// PreviewData reads a base64-encoded .mortar payload received from another Mortar.
func (s *Service) PreviewData(ctx context.Context, game, encoded, profileID string) (Preview, error) {
	data, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return Preview{}, unreadable(fmt.Errorf("%w: invalid payload", share.ErrBadFile))
	}
	return s.previewBytes(ctx, game, data, profileID)
}

// ImportData imports a .mortar payload received from another Mortar as the import dialog does by default: every
// mod it names, into a new profile named as the share.
//
//wails:ignore
func (s *Service) ImportData(ctx context.Context, game, encoded string) (Result, error) {
	pv, err := s.PreviewData(ctx, game, encoded, "")
	if err != nil {
		return Result{}, err
	}
	return s.Import(ctx, game, pv.Session, "", nil, false, false)
}

// ImportExternal imports another manager's profile as the import wizard does by default: every mod, into a new
// profile named as the external one.
//
//wails:ignore
func (s *Service) ImportExternal(ctx context.Context, game string, external migrate.ProfilePreview) (Result, error) {
	pv, err := s.PreviewExternal(ctx, game, external, "")
	if err != nil {
		return Result{}, err
	}
	return s.Import(ctx, game, pv.Session, "", nil, false, false)
}

// PreviewExternal resolves missing external mods through the normal import resolver and keeps staged folders local.
func (s *Service) PreviewExternal(ctx context.Context, game string, external migrate.ProfilePreview, profileID string) (Preview, error) {
	var refs []share.Ref
	for _, im := range external.Mods {
		if im.SourcePath == "" && im.NexusModID > 0 {
			refs = append(refs, share.Ref{ModID: im.NexusModID})
		}
	}
	configs, skipped := externalConfigs(external.Mods)
	out, err := s.preview(ctx, game, share.Shared{Name: external.Name, Entries: refs}, "", configs, profileID, "")
	if err != nil {
		return Preview{}, err
	}
	local := externalLocalMods(external.Mods)
	out.Mods = append(local, out.Mods...)
	out.SkippedSettings = skipped
	s.mu.Lock()
	if s.current != nil && s.current.id == out.Session {
		s.current.preview.Mods = append(local, s.current.preview.Mods...)
		s.current.preview.SkippedSettings = skipped
		s.current.external = slices.Clone(external.Mods)
	}
	s.mu.Unlock()
	return out, nil
}

// externalConfigs keeps each external mod's own config.json under the caps a .mortar file's configs have, and
// lists the ones left out.
func externalConfigs(mods []migrate.ModPreview) (configs []share.Config, skipped []string) {
	var total int64
	for _, im := range mods {
		if len(im.Config) == 0 || im.ID == "" {
			continue
		}
		total += int64(len(im.Config))
		if len(im.Config) > share.MaxConfigBytes || total > share.MaxConfigTotal || len(configs) >= share.MaxConfigFiles {
			skipped = append(skipped, im.ID.Local()+"/config.json")
			continue
		}
		configs = append(configs, share.Config{ID: im.ID, Path: "config.json", Data: im.Config})
	}
	return configs, skipped
}

func externalLocalMods(mods []migrate.ModPreview) []Mod {
	out := make([]Mod, 0, len(mods))
	for i, im := range mods {
		if im.SourcePath != "" {
			name := cmp.Or(im.Name, im.ID.Local())
			out = append(out, Mod{
				Key: externalKey(i), Site: SiteLocal, Name: name, Version: im.Version,
				State: StateDownload, Enabled: im.Enabled, IDs: []mod.ID{im.ID},
			})
			continue
		}
		if im.NexusModID == 0 {
			name := cmp.Or(im.Name, im.ID.Local())
			out = append(out, Mod{
				Key: externalKey(i), Site: SiteLocal, Name: name, Version: im.Version,
				State: StateUnavailable, Enabled: im.Enabled, Reason: ReasonNoFile, IDs: []mod.ID{im.ID},
			})
		}
	}
	return out
}

func externalKey(index int) string {
	return fmt.Sprintf("external:%d", index)
}

func (s *Service) preview(ctx context.Context, game string, shared share.Shared, notes string, configs []share.Config, profileID, origin string, opts ...func(*resolver)) (Preview, error) {
	detached := ctx.Value(detachedPreview{}) != nil
	s.mu.Lock()
	if !detached {
		s.gen++
	}
	gen := s.gen
	s.mu.Unlock()
	r, err := s.resolverFor(game, profileID)
	if err != nil {
		return Preview{}, err
	}
	if !detached {
		r.progress = func(done, total int) { s.emit(PreviewProgressEvent, PreviewProgress{Done: done, Total: total}) }
	}
	for _, opt := range opts {
		opt(r)
	}
	mods, probs := r.resolve(ctx, shared.Entries)
	pv := Preview{
		Session: ids.New(), Name: shared.Name, Notes: notes, Settings: len(configs), Mods: mods, Problems: probs,
		SignedIn: r.signedIn, Premium: r.premium,
	}
	if profileID != "" {
		if p, err := s.find(game, profileID); err == nil {
			pv.Replace = PlanReplace(p, mods)
		}
	}
	s.mu.Lock()
	if detached || s.gen == gen {
		made := &session{
			detached: detached, infos: r.infos, names: r.names,
			id: pv.Session, game: game, preview: pv, notes: notes, configs: configs, origin: origin, target: profileID, refs: shared.Entries,
			groups: share.RefGroups(shared.Entries),
			stored: maps.Clone(r.storedKeys),
		}
		if detached {
			s.synced = made
		} else {
			s.current = made
		}
	}
	s.mu.Unlock()
	return pv, nil
}

// resolverFor resolves against profileID, whose mods count as installed, or against nothing when it is empty.
func (s *Service) resolverFor(game, profileID string) (*resolver, error) {
	r := &resolver{
		meta: problems.ForGame(game, s.d.Meta), files: s.d.Files, filesOf: s.d.FilesOf, signedIn: s.d.SignedIn(), premium: s.d.Premium(), env: s.d.Env(game),
		game: game, stored: s.d.Stored, storedKeys: map[string]bool{}, requirements: s.d.NexusPages.Requirements(game),
		curseforgeUnavailable: curseforgeUnavailable, curseforgeNames: curseforgeProjectNames, modioMods: modioMods(game), modioUnavailable: modioUnavailable,
		vsmoddbRelease: vsmoddb.Driver{}.Resolve, paradoxVersion: paradox.Driver{}.Resolve,
	}
	if s.d.FileSizes != nil {
		r.sizes = func(ids []int) map[int]int64 { return s.d.FileSizes(game, ids) }
	}
	if s.d.NexusPages != nil {
		r.pages = func(ctx context.Context, ids []int) (map[int]nexusmods.Page, error) {
			return s.d.NexusPages(ctx, game, ids)
		}
	}
	if s.d.Unresolvable != nil {
		r.unresolvable = func(ctx context.Context, reqs []queue.Request) (map[string]string, map[string][]string) {
			return s.d.Unresolvable(ctx, game, profileID, reqs)
		}
	}
	if s.d.PackageIcons != nil {
		r.packageIcons = func(names []string) map[string]string { return s.d.PackageIcons(game, names) }
	}
	if profileID == "" {
		return r, nil
	}
	p, err := s.find(game, profileID)
	if err != nil {
		return nil, err
	}
	r.target = p.Entries
	if r.installed, err = s.d.Profiles.Installed(game, profileID); err != nil {
		return nil, err
	}
	return r, nil
}

// writeLoaderConfigs writes the shared loader config files that fall under the profile's own loader's config folders.
// Unless overwrite, a file the profile already has is kept, as a mod's config is for a mod it already holds.
func (s *Service) writeLoaderConfigs(game, profileID string, configs []share.LoaderConfig, overwrite bool) error {
	if len(configs) == 0 {
		return nil
	}
	loaderID := s.d.Profiles.LoaderID(game, profileID)
	roots := share.LoaderConfigRoots(game, loaderID)
	state := share.CompanionState(game, loaderID)
	dir, err := s.d.Profiles.ProfileDir(game, profileID)
	if err != nil {
		return err
	}
	files := map[string][]byte{}
	for _, c := range configs {
		if !share.UnderRoots(c.Path, roots) || (state != "" && strings.EqualFold(c.Path, state)) {
			continue
		}
		if !overwrite && datadir.Present(filepath.Join(dir, filepath.FromSlash(c.Path))) {
			continue
		}
		files[c.Path] = c.Data
	}
	if len(files) == 0 {
		return nil
	}
	return s.d.Profiles.WriteFiles(game, profileID, files)
}

// writeChangedFiles writes the sender's changed copies into the profile. Unless overwrite, a file the profile already has
// is kept, as a mod's config is for a mod it already holds.
func (s *Service) writeChangedFiles(game, profileID string, files []share.ChangedFile, overwrite bool) error {
	if len(files) == 0 {
		return nil
	}
	out := make(map[string][]byte, len(files))
	for _, c := range files {
		out[c.Path] = c.Data
	}
	return s.d.Profiles.WriteChangedFiles(game, profileID, out, overwrite)
}

// Discard forgets the preview; closing the import dialog leaves nothing behind.
func (s *Service) Discard() {
	s.mu.Lock()
	s.gen++
	s.current = nil
	s.mu.Unlock()
}

// Result is what Import did.
type Result struct {
	Profile profile.Profile `json:"profile"`
	Queued  int             `json:"queued"`
	BatchID string          `json:"batchId,omitempty"`
	// Items are the ids of the queue items the import waits on, dependencies included.
	Items []string `json:"items"`
	// Skipped is what could not be added; the import keeps the rest.
	Skipped []Skipped `json:"skipped,omitempty"`
	// Collection is set when a collection import used the curator's archive.
	Collection *CollectionApplied `json:"collection,omitempty"`
}

// storedEntry is a store item an import places directly, with the source its entry records.
type storedEntry struct {
	key    string
	source profile.Source
}

// onePerFile folds the rows of one download holding several mods into its first, so it is added or fetched once.
func onePerFile(game string, mods []Mod) []Mod {
	at := map[string]int{}
	out := make([]Mod, 0, len(mods))
	for _, m := range mods {
		r := requestFor(game, "", m)
		if m.Site == SiteLocal || m.State == StateUnavailable || r.ModID == 0 && r.Package == "" && r.Repo == "" {
			out = append(out, m)
			continue
		}
		key := fmt.Sprint(m.Site, "/", r.ModID, "/", r.FileID, "/", r.Package, "/", r.PackageFile, "/", r.Repo, "/", r.Tag, "/", r.Asset)
		i, ok := at[key]
		if !ok {
			at[key] = len(out)
			out = append(out, m)
			continue
		}
		out[i].Disabled = append(slices.Clone(out[i].Disabled), m.Disabled...)
		out[i].Implicit = out[i].Implicit && m.Implicit
	}
	return out
}

// storedEntry is the entry that places m's store item, for a source whose store key m names exactly.
func (m Mod) storedEntry() (storedEntry, bool) {
	switch m.Site {
	case SiteThunderstore, SiteCurseForge, SiteModio, SiteVSModDB, SiteParadox:
		// A site's Kind is its Site string; Thunderstore pins no file and CurseForge and mod.io no version.
		src := profile.Source{Kind: m.Site, Name: m.Package, FileID: m.FileID, Version: m.Version}
		switch m.Site {
		case SiteThunderstore:
			src.FileID = 0
		case SiteCurseForge, SiteModio:
			src.Version = ""
		}
		src = src.WithDisabled(m.Disabled)
		key, _ := profile.SourceKey(src)
		return storedEntry{key: key, source: src}, true
	case SiteGitHub:
		src := profile.Source{Kind: profile.KindGitHub, Name: m.Asset, Version: m.Tag, Repo: m.Repo, Tag: m.Tag, Asset: m.Asset}
		return storedEntry{key: gh.Key(m.Author, m.Name, m.Tag, m.Asset), source: withChoices(src, m)}, true
	case SiteNexus:
		if m.Different {
			return storedEntry{}, false
		}
		src := profile.Source{Kind: profile.KindNexus, Name: m.fileName, ModID: m.ModID, FileID: m.FileID, Version: m.Version, ModName: m.Name}
		if o := m.Overlay; o != nil {
			src = src.WithOverlay(o.From, o.To).WithOverlayOff(o.Off)
		}
		key, _ := profile.SourceKey(src)
		return storedEntry{key: key, source: withChoices(src, m)}, true
	}
	return storedEntry{}, false
}

func withChoices(src profile.Source, m Mod) profile.Source {
	if len(m.Fomod) > 0 {
		src = src.WithFomod(m.Fomod)
	}
	return src.WithDisabled(m.Disabled)
}

func requestFor(game, profileID string, m Mod) queue.Request {
	kind := queue.KindInstall
	if m.State == StateDependency {
		kind = queue.KindDependency
	}
	r := queue.Request{Kind: kind, Game: game, Profile: profileID, Name: m.Name, Version: m.Version, Implicit: m.Implicit}
	r.Disabled, r.Fomod = m.Disabled, m.Fomod
	if m.Site == SiteThunderstore {
		r.Package = m.Package
		return r
	}
	if m.Site == SiteGitHub {
		r.Repo, r.Tag, r.Asset = m.Repo, m.Tag, m.Asset
		return r
	}
	if m.Site == SiteCurseForge || m.Site == SiteVSModDB || m.Site == SiteParadox || m.Site == SiteModio {
		r.Source, r.Package, r.PackageFile = m.Site, m.Package, m.FileID
		return r
	}
	r.ModID, r.FileID = m.ModID, m.FileID
	if o := m.Overlay; o != nil {
		r.Overlay = &queue.OverlayPlace{From: o.From, To: o.To, Off: o.Off}
	}
	return r
}

// unavailableNote lists the mods an import could not bring, for the new profile's notes.
func unavailableNote(mods []Mod) string {
	var b strings.Builder
	for _, m := range mods {
		if m.State != StateUnavailable {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("Not imported, no longer available:")
		}
		fmt.Fprintf(&b, "\n- %s (%s)", m.Name, m.PageURL)
	}
	var gone strings.Builder
	for _, m := range mods {
		for _, line := range m.missing {
			if gone.Len() == 0 {
				gone.WriteString("Imported without a missing dependency, no longer on Thunderstore:")
			}
			fmt.Fprintf(&gone, "\n- %s", line)
		}
	}
	return joinNotes(b.String(), gone.String())
}

func joinNotes(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n\n")
}

// pinnedAtTheirVersions pins every versioned mod of a share installed as-is, so updating all mods keeps the versions
// it was shared with.
func pinnedAtTheirVersions(refs []share.Ref) []share.Ref {
	out := slices.Clone(refs)
	for i := range out {
		if out[i].Version != "" {
			out[i].Pinned = true
		}
	}
	return out
}

// applySharedEntryNotes gives the profile's entries the notes, tags, pins and pictures the share recorded for them.
func (s *Service) applySharedEntryNotes(game, profileID string, refs []share.Ref) error {
	if err := s.combineExtras(game, profileID, refs); err != nil {
		return err
	}
	p, err := s.find(game, profileID)
	if err != nil {
		return err
	}
	notes := share.EntryNotes(p.Entries, refs)
	marks := map[string]profile.EntryMarks{}
	for _, e := range p.Entries {
		var m profile.EntryMarks
		if i := slices.IndexFunc(refs, func(r share.Ref) bool { return r.Pinned && r.MatchesEntry(e) }); i >= 0 && !e.Pinned {
			m.Pin, m.PinReason = true, refs[i].PinReason
		}
		if n, ok := notes[e.Key]; ok && (n.Note != e.Note || !slices.Equal(n.Tags, e.Tags)) {
			m.SetNote, m.Note, m.Tags = true, n.Note, n.Tags
		}
		if i := slices.IndexFunc(refs, func(r share.Ref) bool { return r.Picture != "" && r.MatchesEntry(e) }); i >= 0 && e.Source.Picture == "" {
			m.Picture = refs[i].Picture
		}
		if m.Pin || m.SetNote || m.Picture != "" {
			marks[e.Key] = m
		}
	}
	if len(marks) == 0 {
		return nil
	}
	_, err = s.d.Profiles.SetEntryMarks(game, profileID, marks)
	return err
}

// combineExtras puts each file a ref names as an extra, installed as an entry of its own, back on the ref's entry.
func (s *Service) combineExtras(game, profileID string, refs []share.Ref) error {
	p, err := s.find(game, profileID)
	if err != nil {
		return err
	}
	var pairs [][2]string
	for _, r := range refs {
		for _, fileID := range r.Extras {
			key := store.NexusKey(r.ModID, fileID)
			main := slices.IndexFunc(p.Entries, r.MatchesEntry)
			if main >= 0 && p.Entries[main].Key != key && slices.ContainsFunc(p.Entries, func(e profile.Entry) bool { return e.Key == key }) {
				pairs = append(pairs, [2]string{p.Entries[main].Key, key})
			}
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	_, err = s.d.Profiles.CombineAll(game, profileID, pairs)
	return err
}

// Import queues everything the preview named session lists as available, except the excluded keys, into
// profileID, or into a new profile named as the share (with " (2)" and so on when that name is taken) when profileID
// is empty. Mods the preview marked unavailable are listed in the new profile's notes. A .mortar file's config files
// are written once their mods are installed, except for mods the profile already had, whose config is the user's.
// A preview resolved against another profile than profileID is resolved again, so a new profile made from a preview
// of the open one still gets the mods the open one has. Plugin DLLs a profile code or file carries install only when
// withCode is set: no mod site scanned or signed them.
func (s *Service) Import(ctx context.Context, game, session, profileID string, exclude []string, asIs, withCode bool) (Result, error) {
	return s.importWithBatch(ctx, game, session, profileID, exclude, "", false, asIs, withCode)
}

// replace makes the share's order the profile's: its mods keep the order they were shared in, wherever they land.
// asIs installs the share's Thunderstore packages at exactly their versions and without dependencies it left out.
func (s *Service) importWithBatch(ctx context.Context, game, session, profileID string, exclude []string, batchID string, replace, asIs, withCode bool) (res Result, err error) {
	cur, err := s.takePreview(game, session)
	if err != nil {
		return Result{}, err
	}
	run := &importRun{s: s, cur: cur, game: game, profileID: profileID, batchID: batchID, replace: replace, asIs: asIs, withCode: withCode, batchOpen: batchID != ""}
	defer func() {
		if err != nil {
			slog.Warn("share: import failed", "game", game, "err", err)
			err = run.undo(err)
			s.restorePreview(cur)
		} else if s.d.Imported != nil {
			go s.d.Imported()
		}
	}()
	applied := s.applyArchive(ctx, cur)
	defer func() { res.Collection = applied }()
	if err := run.prepare(ctx, exclude); err != nil {
		return Result{}, err
	}
	if err := run.install(ctx); err != nil {
		return Result{}, err
	}
	run.finish()
	return run.res, nil
}

// restorePreview gives a failed import's preview back, unless another has been made meanwhile.
func (s *Service) restorePreview(cur *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur.detached {
		s.synced = cur
	} else if s.current == nil {
		s.current = cur
	}
}

// importRun is the state of one import of the claimed preview.
type importRun struct {
	s         *Service
	cur       *session
	game      string
	profileID string
	batchID   string
	replace   bool
	asIs      bool
	withCode  bool
	// batchOpen and created are what undo reverts.
	batchOpen bool
	created   bool
	res       Result
	plan      importPlan
	configs   []share.Config
	mods      []Mod
}

// undo reverts a failed import: the history batch it holds open is closed and a profile it made is deleted.
func (r *importRun) undo(err error) error {
	if r.batchOpen {
		_ = r.s.d.Profiles.CloseHistoryBatch(r.game, r.profileID)
	}
	if r.created {
		err = errors.Join(err, r.s.d.Profiles.Delete(r.game, r.profileID))
	}
	return err
}

// prepare plans the import and readies the profile it lands in.
func (r *importRun) prepare(ctx context.Context, exclude []string) error {
	s, cur, game := r.s, r.cur, r.game
	mods, stored := cur.preview.Mods, cur.stored
	if r.profileID != cur.target {
		rs, err := s.resolverFor(game, r.profileID)
		if err != nil {
			return err
		}
		// Only Nexus's real answers carry over: a mod it was not asked about, or could not answer for, is asked now.
		rs.names = maps.Clone(cur.names)
		rs.infos = map[int]*modInfo{}
		for id, info := range cur.infos {
			if info.checked {
				rs.infos[id] = info
			}
		}
		mods, _ = rs.resolve(ctx, cur.refs)
		mods = append(append(externalLocalMods(cur.external), carriedRows(cur.carried)...), mods...)
		stored = rs.storedKeys
	}
	r.mods = mods
	have, err := r.keptEntries()
	if err != nil {
		return err
	}
	r.plan = planImport(game, cur, mods, stored, have, exclude, r.asIs, r.withCode)
	if slices.ContainsFunc(r.plan.reqs, func(q queue.Request) bool { return q.Repo == "" && q.Package == "" }) && !s.d.SignedIn() {
		return ErrSignedOut
	}
	// Entries leave only once nothing that can refuse the import is left to run.
	if r.replace {
		if err := s.removeReplaced(game, r.profileID, cur); err != nil {
			return err
		}
	}
	if err := r.openProfile(); err != nil {
		return err
	}
	fresh := r.created || r.replace
	return errors.Join(
		s.writeLoaderConfigs(game, r.profileID, cur.loaderConfigs, fresh),
		s.writeChangedFiles(game, r.profileID, cur.changedFiles, fresh),
		s.writePackFiles(game, r.profileID, cur.packFiles, fresh),
	)
}

// keptEntries are the entries the profile the import joins will still hold when the mods arrive.
func (r *importRun) keptEntries() ([]profile.Entry, error) {
	if r.profileID == "" {
		return nil, nil
	}
	p, err := r.s.find(r.game, r.profileID)
	if err != nil || !r.replace {
		return p.Entries, err
	}
	gone := PlanReplace(p, r.cur.preview.Mods).RemoveKeys
	return slices.DeleteFunc(slices.Clone(p.Entries), func(e profile.Entry) bool { return slices.Contains(gone, e.Key) }), nil
}

// holdsFile reports a Nexus file that one of entries already has, as its own file or as an extra.
func holdsFile(entries []profile.Entry, modID, fileID int) bool {
	key := store.NexusKey(modID, fileID)
	return slices.ContainsFunc(entries, func(e profile.Entry) bool {
		return e.Key == key || slices.Contains(e.ExtraStoreKeys, key) ||
			e.Source.Kind == profile.KindNexus && e.Source.ModID == modID && e.Source.FileID == fileID
	})
}

// openProfile makes the profile when the import names none, and otherwise finds it; configs of mods it already
// holds are the user's and are left out.
func (r *importRun) openProfile() error {
	r.configs = r.cur.configs
	if r.profileID == "" {
		p, made, err := r.s.createImportProfile(r.game, r.cur, r.mods)
		if made {
			r.profileID, r.created = p.ID, true
		}
		r.res.Profile = p
		return err
	}
	p, err := r.s.find(r.game, r.profileID)
	if err != nil {
		return err
	}
	if r.cur.collection != nil {
		if p, err = r.s.d.Profiles.SetCollection(r.game, r.profileID, *r.cur.collection); err != nil {
			return err
		}
	}
	r.res.Profile = p
	r.configs = slices.DeleteFunc(slices.Clone(r.configs), func(c share.Config) bool {
		_, _, held := p.FindMod("", c.ID)
		return held
	})
	return nil
}

// install adds the mods the profile can take at once and queues the downloads.
func (r *importRun) install(ctx context.Context) error {
	s, plan := r.s, r.plan
	atOnce := len(plan.local) > 0 || len(plan.carried) > 0 || len(plan.fromStore) > 0
	if atOnce || len(plan.reqs) > 0 {
		if r.batchID == "" {
			r.batchID = historyBatchID()
		}
		if err := s.d.Profiles.OpenHistoryBatch(r.game, r.profileID, r.batchID); err != nil {
			return err
		}
		r.batchOpen = true
	}
	change, err := s.addLocalMods(ctx, r.game, r.profileID, plan, r.skip)
	if err != nil {
		return err
	}
	if atOnce {
		if p, err := s.find(r.game, r.profileID); err == nil {
			r.res.Profile = p
			r.res.Profile.LastChange = change
		}
		// Copied folders and store items are on the profile now, so their configs land at once; the rest wait for
		// their downloads.
		left, err := s.applyLandedConfigs(r.game, r.profileID, r.configs)
		r.skipPart(PartConfigs, err)
		r.configs = left
	}
	for i := range plan.reqs {
		plan.reqs[i].Profile, plan.reqs[i].BatchID = r.profileID, r.batchID
	}
	r.res.Items = []string{}
	if len(plan.reqs) > 0 {
		items, err := s.d.Queue.AddPartial(ctx, slices.Clone(plan.reqs), r.skipRequest)
		if err != nil {
			return err
		}
		for _, it := range items {
			r.res.Items = append(r.res.Items, it.ID)
		}
	}
	// What was not queued is not waited on.
	plan = r.plan
	if len(plan.reqs) == 0 && r.batchID != "" {
		_ = s.d.Profiles.CloseHistoryBatch(r.game, r.profileID)
	}
	r.res.Queued = len(plan.reqs)
	r.res.BatchID = r.batchID
	return nil
}

// finish applies the share's notes, groups, choices and order, and leaves what waits on downloads pending.
func (r *importRun) finish() {
	s, cur, game, profileID := r.s, r.cur, r.game, r.profileID
	refs := cur.refs
	if r.asIs {
		refs = pinnedAtTheirVersions(refs)
	}
	r.skipPart(PartNotes, s.applySharedEntryNotes(game, profileID, refs))
	r.skipPart(PartGroups, s.applySharedGroups(game, profileID, cur.groups))
	r.skipPart(PartChoices, s.applySharedChoices(game, profileID, cur.choices))
	var placed []string
	if r.replace {
		var err error
		placed, err = s.followShareOrder(game, profileID, cur.refs)
		r.skipPart(PartOrder, err)
	}
	if len(r.plan.reqs) > 0 {
		// savePending marshals every pending import, which queueChanged edits under applyMu.
		s.applyMu.Lock()
		s.mu.Lock()
		s.pending = append(s.pending, &pending{
			Game: game, Profile: profileID, BatchID: r.batchID, Wanted: r.plan.wanted, Configs: r.configs,
			Refs: slices.Clone(refs), Groups: slices.Clone(cur.groups), Choices: cur.choices, Follow: r.replace || r.created, Placed: placed,
		})
		s.mu.Unlock()
		s.savePending()
		s.applyMu.Unlock()
	}
}

// The parts of a share other than its mods that an import can leave out.
const (
	PartConfigs = "configs"
	PartNotes   = "notes"
	PartGroups  = "groups"
	PartChoices = "choices"
	PartOrder   = "order"
)

// Skipped is one thing an import could not add: a mod by Name, or a Part of the share.
type Skipped struct {
	Name   string `json:"name,omitempty"`
	Part   string `json:"part,omitempty"`
	Reason string `json:"reason"`
}

func (r *importRun) skip(name string, err error) {
	reason := err.Error()
	if ie, ok := errors.AsType[*profile.InstallError](err); ok {
		reason = ie.Msg
	}
	slog.Warn("share: import left a mod out", "game", r.game, "profile", r.profileID, "mod", name, "err", err)
	r.res.Skipped = append(r.res.Skipped, Skipped{Name: name, Reason: reason})
}

func (r *importRun) skipPart(part string, err error) {
	if err == nil {
		return
	}
	slog.Warn("share: import left part of the share out", "game", r.game, "profile", r.profileID, "part", part, "err", err)
	r.res.Skipped = append(r.res.Skipped, Skipped{Part: part, Reason: err.Error()})
}

// skipRequest reports a download that could not be queued and stops waiting for it.
func (r *importRun) skipRequest(req queue.Request, err error) {
	i := slices.IndexFunc(r.plan.reqs, func(q queue.Request) bool {
		return q.ModID == req.ModID && q.FileID == req.FileID && q.Package == req.Package && q.Repo == req.Repo && q.Source == req.Source
	})
	if i >= 0 {
		r.plan.reqs = slices.Delete(r.plan.reqs, i, i+1)
		r.plan.wanted = slices.Delete(r.plan.wanted, i, i+1)
	}
	r.skip(cmp.Or(req.Name, req.Package, req.Repo, fmt.Sprintf("Nexus mod %d", req.ModID)), err)
}

// takePreview claims the current preview; taking it makes a second submit of it fail instead of creating a second profile.
func (s *Service) takePreview(game, session string) (*session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.shownPreview(game, session)
	if err != nil {
		return nil, err
	}
	if cur.detached {
		s.synced = nil
	} else {
		s.current = nil
	}
	return cur, nil
}

// sessionByID is the dialog's or sync's preview with that id. The caller holds mu.
func (s *Service) sessionByID(id string) *session {
	for _, cur := range []*session{s.current, s.synced} {
		if cur != nil && cur.id == id {
			return cur
		}
	}
	return nil
}

// shownPreview is the preview of game named id. The caller holds mu.
func (s *Service) shownPreview(game, id string) (*session, error) {
	if cur := s.sessionByID(id); cur != nil && cur.game == game {
		return cur, nil
	}
	if s.current == nil || s.current.game != game {
		return nil, ErrNoPreview
	}
	return nil, ErrStalePreview
}

// importPlan is what an import does with the mods of a preview.
type importPlan struct {
	reqs   []queue.Request
	wanted []wantedFile
	local  []migrate.ModPreview
	// fromStore are files already in the store, whatever their source: a paired computer's copies, placed from there
	// instead of downloaded again.
	fromStore []storedEntry
	carried   []pack.LocalMod
}

func planImport(game string, cur *session, mods []Mod, stored map[string]bool, have []profile.Entry, exclude []string, asIs, withCode bool) importPlan {
	var plan importPlan
	external := make(map[string]migrate.ModPreview, len(cur.external))
	for i, im := range cur.external {
		external[externalKey(i)] = im
	}
	carriedByKey := make(map[string]pack.LocalMod, len(cur.carried))
	for i, lm := range cur.carried {
		carriedByKey[carriedKey(i)] = lm
	}
	inferReason := !share.RecordsReasons(cur.refs)
	for _, m := range onePerFile(game, mods) {
		if slices.Contains(exclude, m.Key) || m.State == StateUnavailable {
			continue
		}
		plan.addExtras(game, m, stored, have)
		if m.State == StateInstalled && !stored[m.Key] {
			continue
		}
		if m.Site == SiteLocal {
			if im, ok := external[m.Key]; ok {
				plan.local = append(plan.local, im)
			} else if lm, ok := carriedByKey[m.Key]; ok {
				if lm.Dir == "" && !withCode {
					continue
				}
				plan.carried = append(plan.carried, lm)
			} else if stored[m.Key] {
				plan.fromStore = append(plan.fromStore, storedEntry{key: m.Key, source: profile.Source{Kind: profile.KindLocal, Name: m.Name}.WithDisabled(m.Disabled)})
			}
			continue
		}
		if e, ok := m.storedEntry(); ok && stored[m.Key] {
			e.source = e.source.WithImplicit(m.Implicit || m.State == StateDependency)
			plan.fromStore = append(plan.fromStore, e)
			continue
		}
		req := requestFor(game, "", m)
		req.InferReason = inferReason
		req.AsIs = asIs
		plan.reqs = append(plan.reqs, req)
		plan.wanted = append(plan.wanted, wantedOf(m))
	}
	return plan
}

// addExtras adds the extra files of m that have lacks: a mod the profile already has still brings them.
func (plan *importPlan) addExtras(game string, m Mod, stored map[string]bool, have []profile.Entry) {
	for _, fileID := range m.extras {
		if holdsFile(have, m.ModID, fileID) {
			continue
		}
		key := store.NexusKey(m.ModID, fileID)
		src := profile.Source{Kind: profile.KindNexus, Name: m.Name, ModID: m.ModID, FileID: fileID}.WithDisabled(m.Disabled)
		if stored[key] {
			plan.fromStore = append(plan.fromStore, storedEntry{key: key, source: src})
			continue
		}
		plan.reqs = append(plan.reqs, queue.Request{Kind: queue.KindInstall, Game: game, Name: m.Name, ModID: m.ModID, FileID: fileID, Disabled: m.Disabled, Exact: true, Separate: true})
		plan.wanted = append(plan.wanted, wantedFile{ModID: m.ModID, FileID: fileID})
	}
}

// removeReplaced drops the profile's entries that the share does not list.
func (s *Service) removeReplaced(game, profileID string, cur *session) error {
	p, err := s.find(game, profileID)
	if err != nil {
		return err
	}
	if remove := PlanReplace(p, cur.preview.Mods).RemoveKeys; len(remove) > 0 {
		if _, err := s.d.Profiles.RemoveEntries(game, profileID, remove); err != nil {
			return err
		}
	}
	return nil
}

// createImportProfile makes the profile a share is imported into and stamps it with the share's facts. made reports
// that the profile exists even when a later step failed, so the caller can delete it.
func (s *Service) createImportProfile(game string, cur *session, mods []Mod) (p profile.Profile, made bool, err error) {
	existing, err := s.d.Profiles.List(game)
	if err != nil {
		return p, false, err
	}
	p, err = s.d.Profiles.Create(game, profile.UniqueName(profile.Names(existing), cur.preview.Name))
	if err != nil {
		return p, false, err
	}
	notes := joinNotes(cur.notes, unavailableNote(mods))
	if utf8.RuneCountInString(notes) > profile.MaxNotes {
		notes = string([]rune(notes)[:profile.MaxNotes])
	}
	// Each step returns the profile as stamped; a skipped one keeps the profile before it.
	steps := []struct {
		on  bool
		run func() (profile.Profile, error)
	}{
		{cur.origin != "", func() (profile.Profile, error) { return s.d.Profiles.SetOrigin(game, p.ID, cur.origin, "") }},
		{cur.importedFrom != "", func() (profile.Profile, error) { return s.d.Profiles.SetImportedFrom(game, p.ID, cur.importedFrom) }},
		{cur.collection != nil, func() (profile.Profile, error) { return s.d.Profiles.SetCollection(game, p.ID, *cur.collection) }},
		{notes != "", func() (profile.Profile, error) { return s.d.Profiles.SetNotes(game, p.ID, notes) }},
		{cur.favourite, func() (profile.Profile, error) { return s.d.Profiles.SetFavourite(game, p.ID, true) }},
	}
	for _, st := range steps {
		if !st.on {
			continue
		}
		stamped, err := st.run()
		if err != nil {
			return p, true, err
		}
		p = stamped
	}
	return p, true, nil
}

// addLocalMods puts the plan's store, external and carried mods on the profile and returns the last change's id.
// One that cannot be added is given to skip; one the profile already holds is left as it is.
func (s *Service) addLocalMods(ctx context.Context, game, profileID string, plan importPlan, skip func(string, error)) (change string, err error) {
	if len(plan.fromStore) > 0 {
		items := make([]profile.NewEntry, len(plan.fromStore))
		for i, e := range plan.fromStore {
			items[i] = profile.NewEntry{Key: e.key, Source: e.source}
		}
		if added, err := s.d.Profiles.AddEntries(game, profileID, items); err == nil {
			change = added.LastChange
		} else {
			// One bad item fails its whole write, so they go in one at a time.
			for _, it := range items {
				added, err := s.d.Profiles.AddEntries(game, profileID, []profile.NewEntry{it})
				switch {
				case err == nil:
					change = added.LastChange
				case !errors.As(err, new(*profile.DuplicateError)):
					skip(cmp.Or(it.Source.ModName, it.Source.Name, it.Key), err)
				}
			}
		}
	}
	if len(plan.local) > 0 {
		imported, err := s.d.Profiles.ImportExternalMods(ctx, game, profileID, plan.local, skip)
		if err != nil {
			if ctx.Err() != nil {
				return "", err
			}
			skip("external mods", err)
		}
		if len(imported) > 0 {
			change = imported[len(imported)-1]
		}
	}
	for _, lm := range plan.carried {
		added, err := s.installCarried(ctx, game, profileID, lm)
		if err != nil {
			if ctx.Err() != nil {
				return "", err
			}
			skip(lm.Name, err)
			continue
		}
		change = cmp.Or(added, change)
	}
	return change, ctx.Err()
}

// applyLandedConfigs writes the configs whose mods are on the profile and returns the rest.
func (s *Service) applyLandedConfigs(game, profileID string, configs []share.Config) ([]share.Config, error) {
	if len(configs) == 0 {
		return configs, nil
	}
	var written []mod.ID
	err := s.d.Profiles.InMods(game, profileID, func(prof profile.Profile, modsDir string) error {
		var err error
		written, err = share.Apply(modsDir, prof.Entries, configs)
		return err
	})
	if err != nil {
		return configs, err
	}
	return slices.DeleteFunc(slices.Clone(configs), func(c share.Config) bool {
		return slices.ContainsFunc(written, func(id mod.ID) bool { return mod.Equal(id, c.ID) })
	}), nil
}

// followShareOrder puts the profile in the share's order and returns the keys it placed.
func (s *Service) followShareOrder(game, profileID string, refs []share.Ref) ([]string, error) {
	if err := s.d.Profiles.FollowOrder(game, profileID, refRank(refs)); err != nil {
		return nil, err
	}
	return s.d.Profiles.PlaceArrivals(game, profileID, refRank(refs), nil)
}

// Replace makes profileID match the preview: missing mods are queued as Import does, entries not in the share
// are removed, and local-only mods not in the share are kept. profileID must be the preview's target.
func (s *Service) Replace(ctx context.Context, game, session, profileID string, exclude []string, asIs, withCode bool) (Result, error) {
	if profileID == "" {
		return Result{}, usererr.Wrap(usererr.Invalid, errors.New("replace needs a profile"))
	}
	s.mu.Lock()
	_, err := s.shownPreview(game, session)
	s.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	batchID := historyBatchID()
	if err := s.d.Profiles.OpenHistoryBatch(game, profileID, batchID); err != nil {
		return Result{}, err
	}
	return s.importWithBatch(ctx, game, session, profileID, exclude, batchID, true, asIs, withCode)
}

// --- Config files ---

// wantedFile names a file an import queued, as the profile's entry for it will record its source.
type wantedFile struct {
	ModID  int    `json:"modId"`
	FileID int    `json:"fileId"`
	Repo   string `json:"repo"`
	Tag    string `json:"tag"`
	Asset  string `json:"asset"`
	// Package names the mod on a site: Thunderstore's "Namespace-Name", or the other sites' project.
	Package string `json:"package,omitempty"`
	// Site is Package's site; empty in a list saved before it was recorded.
	Site string `json:"site,omitempty"`
}

func wantedOf(m Mod) wantedFile {
	w := wantedFile{ModID: m.ModID, FileID: m.FileID, Repo: m.Repo, Tag: m.Tag, Asset: m.Asset, Package: m.Package}
	if m.Package != "" {
		w.Site = m.Site
	}
	return w
}

func (w wantedFile) entry(e profile.Entry) bool {
	if w.Package != "" {
		switch e.Source.Kind {
		case profile.KindThunderstore, SiteCurseForge, SiteModio, SiteVSModDB, SiteParadox:
		default:
			return false
		}
		// Thunderstore pins no file id.
		return (w.Site == "" || e.Source.Kind == w.Site) && strings.EqualFold(e.Source.Name, w.Package) &&
			(e.Source.Kind == profile.KindThunderstore || w.FileID == 0 || e.Source.FileID == w.FileID)
	}
	if w.Repo != "" {
		return e.Source.Kind == profile.KindGitHub && strings.EqualFold(e.Source.Repo, w.Repo) && (w.Tag == "" || e.Source.Tag == w.Tag) &&
			(w.Asset == "" || e.Source.Asset == w.Asset)
	}
	return e.Source.Kind == profile.KindNexus && e.Source.ModID == w.ModID && e.Source.FileID == w.FileID
}

func (w wantedFile) item(it queue.Item) bool {
	if w.Package != "" {
		return strings.EqualFold(it.Package, w.Package)
	}
	if w.Repo != "" {
		return strings.EqualFold(it.Repo, w.Repo) && (w.Tag == "" || it.Tag == w.Tag) &&
			(w.Asset == "" || it.Asset == w.Asset)
	}
	return it.ModID == w.ModID && it.FileID == w.FileID
}

// pending is a .mortar file's config files waiting for the mods they belong to.
type pending struct {
	Game    string       `json:"game"`
	Profile string       `json:"profile"`
	BatchID string       `json:"batchId"`
	Wanted  []wantedFile `json:"wanted"`
	failed  string
	Configs []share.Config    `json:"configs"`
	Refs    []share.Ref       `json:"refs,omitempty"`
	Groups  []share.FileGroup `json:"groups,omitempty"`
	// Choices wait for the downloads that hold the packs a win names.
	Choices share.ProblemChoices `json:"choices,omitzero"`
	// Follow puts each mod that lands at its place in Refs instead of the end.
	Follow bool `json:"follow,omitempty"`
	// Placed are the keys of entries already in their shared place; the player may have moved them since.
	Placed []string `json:"placed,omitempty"`
	// ordered is the set of finished downloads the order was last fixed for; it starts over with the process.
	ordered string
	// seen is the set of finished downloads the configs were last applied for; it starts over with the process.
	seen string
}

// refRank ranks an entry by the first of refs it matches.
func refRank(refs []share.Ref) func(profile.Entry) (int, bool) {
	return func(e profile.Entry) (int, bool) {
		i := slices.IndexFunc(refs, func(r share.Ref) bool { return r.MatchesEntry(e) })
		return i, i >= 0
	}
}

// wantedIndex finds the wanted files that could match an entry or a queue item without reading them all.
type wantedIndex map[wantedFile][]wantedFile

// bucket is the part of a wanted file that entry and item always compare.
func (w wantedFile) bucket() wantedFile {
	switch {
	case w.Package != "":
		return wantedFile{Package: strings.ToLower(w.Package)}
	case w.Repo != "":
		return wantedFile{Repo: strings.ToLower(w.Repo)}
	}
	return wantedFile{ModID: w.ModID, FileID: w.FileID}
}

func indexWanted(wanted []wantedFile) wantedIndex {
	idx := make(wantedIndex, len(wanted))
	for _, w := range wanted {
		idx[w.bucket()] = append(idx[w.bucket()], w)
	}
	return idx
}

// keys are the buckets something with these fields can fall in.
func wantedKeys(modID, fileID int, pkg, repo string) [3]wantedFile {
	return [3]wantedFile{{Package: strings.ToLower(pkg)}, {Repo: strings.ToLower(repo)}, {ModID: modID, FileID: fileID}}
}

func (idx wantedIndex) wantsItem(it queue.Item) bool {
	for _, k := range wantedKeys(it.ModID, it.FileID, it.Package, it.Repo) {
		if slices.ContainsFunc(idx[k], func(w wantedFile) bool { return w.item(it) }) {
			return true
		}
	}
	return false
}

func (p *pending) wants(e profile.Entry) bool {
	return slices.ContainsFunc(p.Wanted, func(w wantedFile) bool { return w.entry(e) })
}

// allOn reports whether every wanted file has an entry.
func allOn(wanted []wantedFile, entries []profile.Entry) bool {
	held := map[wantedFile][]profile.Entry{}
	for _, e := range entries {
		var pkg string
		if e.Source.Kind == profile.KindThunderstore {
			pkg = e.Source.Name
		}
		for _, k := range wantedKeys(e.Source.ModID, e.Source.FileID, pkg, e.Source.Repo) {
			if k != (wantedFile{}) {
				held[k] = append(held[k], e)
			}
		}
	}
	return !slices.ContainsFunc(wanted, func(w wantedFile) bool { return !slices.ContainsFunc(held[w.bucket()], w.entry) })
}

// wantedState reports whether every wanted file is already on the profile, and whether the profile is gone (listed
// without error, absent from the list), so nothing it waits on can ever land.
func (s *Service) wantedState(p *pending) (installed, gone bool) {
	// Only this import's profile is read: this runs on every queue change.
	prof, err := s.d.Profiles.Get(p.Game, p.Profile)
	if errors.Is(err, os.ErrNotExist) || usererr.KindOf(err) == usererr.NotFound {
		return false, true
	}
	if err != nil || len(p.Wanted) == 0 {
		return false, false
	}
	return allOn(p.Wanted, prof.Entries), false
}

// queueChanged runs on every full queue state, which progress ticks do not publish, and saves only when a pending import changed.
func (s *Service) queueChanged(st queue.State) {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	todo := slices.Clone(s.pending)
	s.mu.Unlock()
	changed := false
	for _, p := range todo {
		advanced := s.advancePending(p, st)
		changed = changed || advanced
	}
	if changed {
		s.savePending()
	}
	s.armPendingRetry(st)
}

// dropPending removes a pending import.
func (s *Service) dropPending(p *pending) {
	s.mu.Lock()
	s.pending = slices.DeleteFunc(s.pending, func(x *pending) bool { return x == p })
	s.mu.Unlock()
}

// pendingProgress counts the queue items of p's wanted files that finished (settled) and, of those, the ids that
// succeeded (done).
func pendingProgress(st queue.State, p *pending) (done []string, settled int) {
	wanted := indexWanted(p.Wanted)
	for _, it := range st.Items {
		if it.Game != p.Game || it.Profile != p.Profile {
			continue
		}
		if p.BatchID != "" && it.BatchID != p.BatchID {
			continue
		}
		if !wanted.wantsItem(it) {
			continue
		}
		if it.State == queue.StateDone || it.State == queue.StateFailed || it.State == queue.StateSkipped || it.State == queue.StateCancelled {
			settled++
		}
		if it.State == queue.StateDone {
			done = append(done, it.ID)
		}
	}
	return done, settled
}

// advancePending does what the queue state lets one pending import do and reports whether it changed.
func (s *Service) advancePending(p *pending, st queue.State) (changed bool) {
	done, settled := pendingProgress(st, p)
	// The queue drops old finished items, so apply also when every wanted file is already on the profile.
	slices.Sort(done)
	seen := strings.Join(done, ",")
	installed, gone := s.wantedState(p)
	if gone {
		s.dropPending(p)
		return true
	}
	if installed {
		seen = "on-profile"
	}
	landed := seen == "on-profile" || settled >= len(p.Wanted)
	ready := len(done) > 0 || landed
	if len(p.Configs) > 0 && seen != p.seen && ready {
		p.seen = seen
		before := len(p.Configs)
		s.apply(p)
		changed = len(p.Configs) != before
	}
	if p.Follow && len(p.Refs) > 0 && seen != p.ordered && ready {
		if placed, err := s.d.Profiles.PlaceArrivals(p.Game, p.Profile, refRank(p.Refs), p.Placed); err != nil {
			slog.Info("share: order the profile as shared", "game", p.Game, "profile", p.Profile, "err", err)
		} else {
			changed = changed || len(placed) != len(p.Placed)
			p.Placed, p.ordered = placed, seen
		}
	}
	if landed && s.applySharedLanded(p) {
		changed = true
	}
	// Configs stay until they land; queue eviction must not drop them.
	if len(p.Configs) == 0 && len(p.Refs) == 0 && len(p.Groups) == 0 && p.Choices.Empty() {
		s.dropPending(p)
		changed = true
	}
	return changed
}

// applySharedLanded applies the notes, groups and choices a pending import still holds and reports whether any applied.
func (s *Service) applySharedLanded(p *pending) (changed bool) {
	if len(p.Refs) > 0 && s.applySharedEntryNotes(p.Game, p.Profile, p.Refs) == nil {
		p.Refs = nil
		changed = true
	}
	if len(p.Groups) > 0 && s.applySharedGroups(p.Game, p.Profile, p.Groups) == nil {
		p.Groups = nil
		changed = true
	}
	if !p.Choices.Empty() && s.applySharedChoices(p.Game, p.Profile, p.Choices) == nil {
		p.Choices = share.ProblemChoices{}
		changed = true
	}
	return changed
}

func (s *Service) armPendingRetry(st queue.State) {
	s.mu.Lock()
	s.lastQ = st
	waiting := slices.ContainsFunc(s.pending, func(p *pending) bool { return len(p.Configs) > 0 })
	if !waiting || s.closed {
		if s.retry != nil {
			s.retry.Stop()
			s.retry = nil
		}
		s.mu.Unlock()
		return
	}
	if s.retry != nil {
		s.mu.Unlock()
		return
	}
	s.retry = time.AfterFunc(s.recheck, s.retryPending)
	s.mu.Unlock()
}

func (s *Service) retryPending() {
	s.mu.Lock()
	s.retry = nil
	st := s.lastQ
	s.mu.Unlock()
	s.queueChanged(st)
}

// errRunning stops an apply that found the game running the profile, under the lock a launch takes.
var errRunning = usererr.New(usererr.Busy, "the game is running the profile")

// apply writes the config files whose mods are installed, and keeps the rest for later. While the game runs the
// profile it waits for the next change.
func (s *Service) apply(p *pending) {
	var written []mod.ID
	var applyErr error
	err := s.d.Profiles.InMods(p.Game, p.Profile, func(prof profile.Profile, modsDir string) error {
		if r := s.d.Profiles.Running; r != nil && r(p.Game, p.Profile) {
			return errRunning
		}
		entries := slices.DeleteFunc(slices.Clone(prof.Entries), func(e profile.Entry) bool { return !p.wants(e) })
		written, applyErr = share.Apply(modsDir, entries, p.Configs)
		return applyErr
	})
	if err != nil || applyErr != nil {
		p.seen = ""
	}
	// The write is retried every few seconds, so each cause is logged once.
	if failed := errors.Join(err, applyErr); failed != nil && !errors.Is(failed, errRunning) && failed.Error() != p.failed {
		p.failed = failed.Error()
		slog.Warn("share: settings files not written", "game", p.Game, "profile", p.Profile, "err", failed)
	}
	if err != nil {
		return
	}
	p.Configs = slices.DeleteFunc(p.Configs, func(c share.Config) bool {
		return slices.ContainsFunc(written, func(id mod.ID) bool { return mod.Equal(id, c.ID) })
	})
}

// --- Links and files from outside ---

const (
	webLinkPrefix = "https://mortar.rethunk.tech/"
	appLinkPrefix = "mortar://"
	fileScheme    = "file://"
)

// fileURLPath turns a file:// URL into a filesystem path. Windows drive URLs are /C:/... after parse; a host is a UNC share.
func fileURLPath(arg string) string {
	rest, ok := strings.CutPrefix(arg, fileScheme)
	if !ok {
		return arg
	}
	u, err := url.Parse(fileScheme + rest)
	if err != nil {
		return arg
	}
	path, err := url.PathUnescape(u.Path)
	if err != nil {
		path = u.Path
	}
	if u.Host != "" {
		return filepath.FromSlash(`\\` + u.Host + path)
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

// classify says whether a launch argument is a mod route, share link, or .mortar file. It looks no further than the
// form: the import dialog parses and previews links, and refuses what is not a share.
func classify(arg string) (Arrival, bool) {
	if route, ok := parseModRoute(arg); ok {
		return Arrival{Kind: ArrivalMod, Value: arg, Game: route.game, ModID: route.modID}, true
	}
	if strings.HasPrefix(arg, appLinkPrefix) || strings.HasPrefix(arg, webLinkPrefix) {
		return Arrival{Kind: ArrivalLink, Value: arg}, true
	}
	if _, _, _, ok := parseCollectionURL(arg); ok {
		return Arrival{Kind: ArrivalLink, Value: arg}, true
	}
	arg = fileURLPath(arg)
	if !strings.EqualFold(filepath.Ext(arg), ".mortar") {
		return Arrival{}, false
	}
	if !safefs.IsFile(arg) {
		return Arrival{}, false
	}
	return Arrival{Kind: ArrivalFile, Value: arg}, true
}

// LaunchDir is the folder the user launched Mortar from when that is not this process's working folder: an AppImage's
// AppRun changes into the bundle so WebKitGTK finds its helpers, and records the user's folder in OWD.
func LaunchDir() string {
	if os.Getenv("APPDIR") == "" {
		return ""
	}
	return os.Getenv("OWD")
}

// InDir resolves the relative paths among a second launch's arguments against that launch's working folder, which
// is not this process's.
func InDir(args []string, dir string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		if dir != "" && a != "" && !strings.Contains(a, "://") && !filepath.IsAbs(a) {
			out[i] = filepath.Join(dir, a)
		}
	}
	return out
}

// Receive picks the share links and .mortar files out of launch arguments, from a cold start or a second launch,
// and hands each to the window's import dialog. It reports whether there were any.
//
//wails:ignore
func (s *Service) Receive(args []string) bool {
	found := false
	for _, arg := range args {
		a, ok := classify(arg)
		if !ok {
			continue
		}
		found = true
		s.mu.Lock()
		s.nextID++
		a.ID = s.nextID
		s.inbox = append(s.inbox, a)
		s.mu.Unlock()
		s.emit(ArrivedEvent, a)
	}
	return found
}

// Inbox returns what arrived before the window listened, once.
func (s *Service) Inbox() []Arrival {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Arrival{}, s.inbox...)
	s.inbox = nil
	return out
}
