// Package queue downloads Nexus files and GitHub release assets one at a time and installs each into its profile.
// A premium account downloads straight away; a free one is walked through Nexus's own download page, one click per
// file, and the nxm:// link that click produces supplies the download key. GitHub needs no account.
package queue

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Rethunk-Tech/go-safefs/diskcache"

	"github.com/Rethunk-Tech/go-nexusmods"

	"github.com/Rethunk-Tech/go-httpkit"

	"github.com/Rethunk-Tech/go-httpkit/download"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/github"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/nexus"
	"github.com/Rethunk-Tech/mortar/internal/source"

	"github.com/Rethunk-Tech/mortar/internal/ids"

	gh "github.com/Rethunk-Tech/go-github"
	"github.com/Rethunk-Tech/go-safefs"
	tstore "github.com/Rethunk-Tech/go-thunderstore"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/desktopnotify"
	"github.com/Rethunk-Tech/mortar/internal/i18n"
	"github.com/Rethunk-Tech/mortar/internal/nxmsvc"
	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source/thunderstore"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

// ChangedEvent is emitted with the new State after every change except a progress tick, which sends ProgressEvent.
const ChangedEvent = "queue:changed"

// ProgressEvent carries one download's transfer figures between full states, so a tick does not resend the queue.
const ProgressEvent = "queue:progress"

// EverywhereFailedEvent is emitted with an EverywhereFailed when a finished update could not reach some other profiles.
const EverywhereFailedEvent = "queue:everywhereFailed"

// EverywhereFailure is a profile an Everywhere update did not reach; Profile is empty when the whole attempt failed.
type EverywhereFailure struct {
	Profile string `json:"profile"`
	Reason  string `json:"reason"`
}

// EverywhereFailed names the mod and the profiles its update did not reach.
type EverywhereFailed struct {
	Mod    string              `json:"mod"`
	Failed []EverywhereFailure `json:"failed"`
}

// Progress is the part of an Item that changes on a progress tick.
type Progress struct {
	ID       string  `json:"id"`
	Progress float64 `json:"progress"`
	Speed    int64   `json:"speed"`
	SizeKB   int64   `json:"sizeKb"`
}

// What an item is for.
const (
	KindInstall    = "install"
	KindUpdate     = "update"
	KindDependency = "dependency"
)

// Where an item stands. Done, Skipped and Cancelled are final; Failed waits for Retry or Skip; NeedsChoice waits
// for Choose (a release with several archives), NeedsConfirm for Confirm or Skip (a download SMAPI's update API
// does not tie to its repository), NeedsFomod for AnswerFomod (a store item with a FOMOD installer), and
// NeedsRoot for AnswerRoot (an extracted archive with no SMAPI manifest until the user picks a folder), and
// ConfirmLarge for ConfirmLarge or Cancel (a download over LargeDownloadBytes, held before any bytes are fetched).
// Paused keeps the partial file for ResumeItem; with AutoResume it was paused to free a slot for an item moved to
// the top, and starts again by itself when a slot is free.
const (
	StateNeedsChoice  = "needs-choice"
	StateNeedsConfirm = "needs-confirm"
	StateNeedsFomod   = "needs-fomod"
	StateNeedsRoot    = "needs-root"
	StateNeedsMerge   = "needs-merge"
	StateConfirmLarge = "confirm-large"
	StateWaitingClick = "waiting-click"
	StateQueued       = "queued"
	StatePaused       = "paused"
	StateDownloading  = "downloading"
	StateInstalling   = "installing"
	StateDone         = "done"
	StateFailed       = "failed"
	StateSkipped      = "skipped"
	StateCancelled    = "cancelled"
)

// AlreadyNewest is the reason of an update skipped because the profile already holds that file or a newer one.
const AlreadyNewest = "Already the newest file"

// packagePattern is a Thunderstore "Namespace-Name"; neither part holds a dash.
var packagePattern = regexp.MustCompile(`^[A-Za-z0-9_]+-[A-Za-z0-9_]+$`)

// directIDPattern is a Modrinth project id, a CurseForge or mod.io mod id or an itch.io game id.
var directIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func (r Request) valid() bool {
	pkg := packagePattern.MatchString(r.Package)
	if r.Source != "" {
		pkg = directIDPattern.MatchString(r.Package)
	}
	return r.Game != "" && r.Profile != "" && (r.ModID > 0 || gh.ValidRepo(r.Repo) || pkg)
}

const (
	fileName       = "queue.json"
	downloadsDir   = "downloads"
	keptFinished   = 100
	progressEvery  = 250 * time.Millisecond
	defaultBackoff = time.Minute
	maxWait        = 24 * time.Hour
	keyValidMargin = 5 * time.Second
)

// Item is one file to download and install. FileID is 0 until the file is chosen from the mod's files (an update
// wants the file at a version; Current is the file the profile has now). A GitHub item has Repo ("owner/repo")
// instead of ModID; its Tag and Asset are filled in from the release, and Assets lists the choices while it
// waits in StateNeedsChoice. Unverified marks an installed asset whose source SMAPI's API could not check.
// Progress is a percentage and Speed bytes per second.
type Item struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	BatchID string `json:"batchId,omitempty"`
	Game    string `json:"game"`
	Profile string `json:"profileId"`
	ModID   int    `json:"modId"`
	FileID  int    `json:"fileId"`
	Current int    `json:"currentFileId"`
	// CurrentKey is the profile entry an update replaces.
	CurrentKey string `json:"currentKey,omitempty"`
	Name       string `json:"name"`
	FileName   string `json:"fileName"`
	Version    string `json:"version"`
	SizeKB     int64  `json:"sizeKb"`
	// Picture is the mod page's picture URL, known once the download starts, or a Thunderstore package's icon; empty for GitHub items.
	Picture  string  `json:"picture,omitempty"`
	State    string  `json:"state"`
	Progress float64 `json:"progress"`
	// Latest carries Request.Latest so a restart still resolves to the newest file.
	Latest bool `json:"latest,omitempty"`
	// Exact carries Request.Exact: the file stays queued even when the profile holds a newer one.
	Exact bool `json:"exact,omitempty"`
	// Separate keeps a second file of a page the profile holds as an entry of its own, without asking.
	Separate bool                           `json:"separate,omitempty"`
	Disabled []mod.ID                       `json:"disabled,omitempty"`
	Fomod    map[string]map[string][]string `json:"fomod,omitempty"`
	// Overlay is where an optional file without a manifest goes in its main file, from a share; nil asks the user.
	Overlay *OverlayPlace `json:"overlay,omitempty"`
	// Implicit creates the entry as one brought in for another mod; FromLink marks a download the player started
	// from a Nexus link, whose entry is implicit when it supplies a mod the profile lacks.
	Implicit bool   `json:"implicit,omitempty"`
	FromLink bool   `json:"fromLink,omitempty"`
	Speed    int64  `json:"speed"`
	Error    string `json:"error"`
	// ErrorKind classes a failed item's Error: network, blocked, auth, disk, malware, layout, md5list or other.
	ErrorKind string `json:"errorKind,omitempty"`
	// Detection is what the antivirus flagged when the item failed on it; InstallAnyway answers it, and also a
	// named file whose Nexus file list could not be fetched (ErrorKind md5list).
	Detection *Detection `json:"detection,omitempty"`
	// UnknownLayout is what the install stopped on when the game's installer had no layout for the download
	// (ErrorKind layout); InstallAnyway answers it where Ask is set.
	UnknownLayout *UnknownLayout `json:"unknownLayout,omitempty"`
	// AutoResume marks a paused item that goes on by itself when a download slot frees (see Top).
	AutoResume bool `json:"autoResume,omitempty"`
	// Partial is the bytes already on disk of a paused or failed download that Download can continue.
	Partial int64 `json:"partial,omitempty"`
	// Needs lists the lowercase package ids this package requires; moving it to the top moves the pending ones too.
	Needs []string `json:"needs,omitempty"`
	// Resolving marks a queued package whose download is being looked up.
	Resolving bool `json:"resolving,omitempty"`
	// Resolved marks a package whose dependencies were already queued, so asking again for its address adds none.
	Resolved bool `json:"resolved,omitempty"`
	// RootOnly and AsIs carry Request's; Chain is the lowercase ids of the projects that brought this one in.
	RootOnly bool     `json:"rootOnly,omitempty"`
	AsIs     bool     `json:"asIs,omitempty"`
	Chain    []string `json:"chain,omitempty"`
	// LargeOK is the player's go-ahead for a download over LargeDownloadBytes.
	LargeOK bool `json:"largeOk,omitempty"`
	// ScanOverride is the detection the player chose to install despite, kept for the download history.
	ScanOverride string `json:"scanOverride,omitempty"`

	// Package is "Namespace-Name" of a Thunderstore package, downloaded from URL at Version; ModID and Repo stay empty.
	Package string `json:"package,omitempty"`
	// Source is "modrinth", "curseforge", "itch", "vsmoddb" or "paradox" for a package that site serves: Package is then its project or game id and Digest
	// the file's "sha512:<hex>". Empty means Thunderstore.
	Source       string            `json:"source,omitempty"`
	PackageFile  int               `json:"packageFile,omitempty"`
	Digest       string            `json:"digest,omitempty"`
	URL          string            `json:"url,omitempty"`
	Repo         string            `json:"repo"`
	Tag          string            `json:"tag"`
	Asset        string            `json:"asset"`
	Assets       []string          `json:"assets"`
	FallbackRepo string            `json:"fallbackRepo,omitempty"`
	FallbackID   mod.ID            `json:"fallbackId,omitempty"`
	Unverified   bool              `json:"unverified"`
	FomodKey     string            `json:"fomodKey,omitempty"`
	Remap        *profile.RemapAsk `json:"remap,omitempty"`
	Category     string            `json:"category,omitempty"`
	Merge        *profile.MergeAsk `json:"merge,omitempty"`
	MergeAdd     bool              `json:"mergeAdd,omitempty"`
	// Change is the profile history event a finished install recorded, or the bulk event of its batch.
	Change string `json:"change,omitempty"`
	// Everywhere is the entry key whose mod the other profiles take the finished update for (Request.Everywhere).
	Everywhere string `json:"everywhere,omitempty"`
	// Replaces is the entry key removed from the profile once the item has installed (Request.Replaces).
	Replaces string `json:"replaces,omitempty"`

	// fallbackTried stops a Nexus item from asking GitHub again once its fallback was looked up.
	fallbackTried bool
	// nexusFileName is the Nexus file name a GitHub fallback replaced, restored when the release is not this mod.
	nexusFileName string
	// The key and expiry of an nxm:// link supply a free account's download; they are never written to disk.
	key     string
	expires int64
	// staged is the store key of a downloaded GitHub asset that waits for Confirm, or that Confirm released,
	// or of a Nexus install waiting for FOMOD choices, or of a download waiting for a content root.
	staged string
	// readyZip means the Nexus archive is already on disk and the next step is install (or the merge choice).
	readyZip bool
	// fromStoreRefused means the stored copy cannot be used, because the profile asks to merge with an entry from
	// the same mod page, so a free account's item waits for its click; it is not persisted.
	fromStoreRefused bool
	endorsed         int
	fomod            map[string]map[string][]string
	// chosenRoot is the folder AnswerRoot picked for a staged item; it is not persisted. AnswerOverlay sets
	// chosenOverlay, and chosenRoot and chosenTo are then the optional file's folder and where it goes in its main file.
	chosenRoot    string
	chosenTo      string
	chosenOverlay bool
	// overlay marks a file found to have no manifest, which waits for an earlier file of its mod; not persisted.
	overlay bool
	// started is when this attempt left the queue for a fetch; it is not persisted.
	started time.Time
	fileMD5 string
	// skipMD5 is the player's InstallAnyway for a named file whose Nexus file list could not be fetched; that one
	// item installs without looking the md5 up again.
	skipMD5 bool
	// relinked stops a refused address being looked up again more than once; noBatch is a mod the batch lookup left
	// out; noOpen keeps a mod added with others from opening its page.
	relinked, noBatch, noOpen bool
	// busy counts the source's busy answers in a row; Retry starts it over.
	busy int
}

// saved is queue.json: the state, and the staged key of each item that has one, so a restart still asks for
// Confirm instead of downloading again. Staged keys stay out of State, which the window receives.
type saved struct {
	FormatVersion int `json:"formatVersion"`
	State
	Staged map[string]string `json:"staged,omitempty"`
}

// State is the whole queue. LimitedUntil is the Unix time the last source limit lifts, 0 when none is limiting.
type State struct {
	Items        []Item `json:"items"`
	Paused       bool   `json:"paused"`
	LimitedUntil int64  `json:"limitedUntil"`
	Changed      int    `json:"changed,omitempty"`
}

// Request asks for one file. FileID may be 0 to have Mortar choose by Version. CurrentKey is the store key of the
// entry an update replaces. A GitHub request names Repo instead of ModID, and Tag or Version selects the release
// (the newest stable one when both are empty); Asset may be empty when the release has just one archive.
type Request struct {
	Kind       string `json:"kind"`
	BatchID    string `json:"batchId,omitempty"`
	Game       string `json:"game"`
	Profile    string `json:"profileId"`
	ModID      int    `json:"modId"`
	FileID     int    `json:"fileId"`
	Name       string `json:"name"`
	FileName   string `json:"fileName"`
	Version    string `json:"version"`
	CurrentKey string `json:"currentKey"`
	Repo       string `json:"repo"`
	Tag        string `json:"tag"`
	Asset      string `json:"asset"`
	// Package is a Thunderstore "Namespace-Name"; Add queues it with everything it depends on, at Version or the newest.
	Package string `json:"package,omitempty"`
	// Source names the site of a Package other than Thunderstore ("modrinth", "curseforge", "itch", "vsmoddb" or "paradox"); the queue resolves its file and
	// required dependencies.
	Source string `json:"source,omitempty"`
	// PackageFile is the exact site file id of a Package; it wins over Version, which a site's authors may reuse across files.
	PackageFile int `json:"packageFile,omitempty"`
	// Picture is the picture URL the browse card showed for a Package, kept as the entry's picture; the sites' resolve
	// calls do not return one.
	Picture string `json:"picture,omitempty"`
	// FallbackRepo is the mod's GitHub repo (owner/name) for a Nexus update: when the account would have to click
	// Mod Manager Download, the same version's GitHub release is used instead, if there is exactly one archive.
	FallbackRepo string `json:"fallbackRepo,omitempty"`
	// FallbackID is the mod id the GitHub release must contain: a repo SMAPI's metadata names may publish
	// several mods, so a release at the same version is used only when it holds the mod being updated.
	FallbackID mod.ID `json:"fallbackId,omitempty"`
	// Latest asks for the newest file that updates FileID: a file found in the mod dataset, or that a save
	// recorded, may have been superseded since. Share imports leave it off to reproduce the shared files.
	Latest bool `json:"latest"`
	// Exact is a file the player picked by hand, so an update of an older file than the profile holds is not skipped
	// as already newest.
	Exact bool `json:"exact,omitempty"`
	// Separate keeps a second file of a page the profile holds as an entry of its own, without asking.
	Separate bool                           `json:"separate,omitempty"`
	Disabled []mod.ID                       `json:"disabled,omitempty"`
	Fomod    map[string]map[string][]string `json:"fomod,omitempty"`
	Overlay  *OverlayPlace                  `json:"overlay,omitempty"`
	// AsIs installs a Thunderstore package at exactly its Version and without its dependencies, as an imported list
	// shared it; a dependency the list left out stays out.
	AsIs bool `json:"asIs,omitempty"`
	// RootOnly queues a Source package without its dependencies, as a repair of an installed mod does.
	RootOnly bool `json:"-"`
	// Replaces is the key of the profile entry removed once this install lands, in the install's own history event so
	// one Undo restores both.
	Replaces string `json:"replaces,omitempty"`
	// Everywhere makes an update, once installed, also update every other profile holding CurrentKey's mod.
	Everywhere bool `json:"everywhere,omitempty"`
	// Implicit creates the entry as one brought in for another mod, for a request that copies an entry's flag
	// (undo, a template, a share); a dependency request is implicit by its kind.
	Implicit bool `json:"implicit,omitempty"`
	// InferReason marks a request from an imported list that records no install reasons: a listed package another
	// listed package depends on is created implicit.
	InferReason bool `json:"-"`

	key     string
	expires int64
	needs   []string
	chain   []string
	// fromLink is a download the player started from a Nexus link.
	fromLink bool
	// url and sizeKB are a resolved package's download, and picture and category its icon and site category, set by
	// the closure expansion.
	url      string
	sizeKB   int64
	digest   string
	picture  string
	category string
}

// OverlayPlace is the placement of an optional file inside its main file's folder: the folder of the file laid
// over it, where it goes, and whether it starts switched off.
type OverlayPlace struct {
	From string `json:"from"`
	To   string `json:"to"`
	Off  bool   `json:"off,omitempty"`
}

// Deps is what the queue needs from the rest of the app.
type Deps struct {
	// Client returns a client that carries the signed-in account's key, or an error when signed out.
	Client func() (*nexusmods.Client, error)
	// ModCache keeps mod page data; nil fetches every time.
	ModCache *diskcache.Cache
	// NexusServers orders the mirrors a download link offers by the player's choice.
	NexusServers nexus.DownloadServers
	Premium      func() bool
	Install      func(ctx context.Context, game, profileID, path string, source profile.Source) (profile.InstallResult, error)
	// Stored reports whether the game's store already holds key, as a Nexus file installed into another profile
	// does. Such a file installs from the store without downloading or a click.
	Stored func(game, key string) bool
	// SourcesOf maps the store keys the game's profiles hold to the source recorded for each; it spares the Nexus
	// lookups of a file the store already holds.
	SourcesOf func(game string) map[string]profile.Source
	// Stage unpacks a downloaded GitHub asset into the store and returns the mod ids of its mods; InstallStaged
	// then adds it to the profile. Between the two, Verify checks the source.
	Stage         func(ctx context.Context, game string, source profile.Source, path string) (key string, uniqueIDs []mod.ID, err error)
	InstallStaged func(game, profileID, key string, source profile.Source) (profile.InstallResult, error)
	InstallRemap  func(game, profileID, key, root string, source profile.Source) (profile.InstallResult, error)
	// StoredOverlay reports a stored Nexus file that installs as an optional file over its mod's main file; nil
	// means never.
	StoredOverlay func(game, key string) bool
	// Newest is the highest Nexus file id the profile holds from modID's page, or current when that is an optional
	// file it holds; 0 when none; nil means never.
	Newest func(game, profileID string, modID, current int) int
	// SamePage reports an existing profile entry from this Nexus mod page when the incoming file is another file on
	// it, or the installed file id it updates (profile.SamePageAsk).
	SamePage func(game, profileID string, in profile.IncomingFile) (ask profile.MergeAsk, updates int, ok bool)
	// InstallExtra adds a downloaded Nexus file to an existing same-page entry.
	InstallExtra func(ctx context.Context, game, profileID, entryKey, path string, source profile.Source) (profile.InstallResult, error)
	Verify       func(ctx context.Context, id mod.ID, owner, repo string) (bool, error)
	// Closure resolves Thunderstore packages and their dependencies for a game, dependencies first; nil refuses packages.
	Closure func(ctx context.Context, gameID string, roots []tstore.Ref, deps thunderstore.Deps) ([]thunderstore.Resolved, error)
	// ExactDependencies reports whether the profile installs a package's dependencies at the versions it pins; nil
	// means the newest.
	ExactDependencies func(gameID, profileID string) bool
	// ModsUpTo is the date after which the profile picks no newer mod version; zero or nil means none.
	ModsUpTo func(gameID, profileID string) time.Time
	// CDNs are Thunderstore's download hosts as base addresses, tried in order; nil means tstore.CDNs.
	CDNs []string
	// ThunderstoreHost is the base address of the one CDN the player pinned, or empty for automatic; nil means automatic.
	ThunderstoreHost func() string
	// Held is the version of a Thunderstore package ("Namespace-Name") the profile holds, or empty; nil means none.
	Held func(game, profileID, pkg string) string
	// InstallPackage adds a downloaded Thunderstore package archive to the profile; nil refuses packages.
	InstallPackage func(ctx context.Context, game, profileID, path string, source profile.Source) (profile.InstallResult, error)
	// AllowUnscanned records the player's choice to install key although the antivirus flagged it (the profile's
	// history says so) and lets the next install of it skip the scan; nil means the choice is not offered.
	AllowUnscanned func(game, profileID, key, name, detection string) error
	// AllowUnknownLayout lets the next install of key place an archive the game has no layout for as packed; nil means
	// the choice is not offered.
	AllowUnknownLayout func(game, profileID, key string)
	// Direct resolves a Modrinth project or itch.io game to its file and required dependencies; nil refuses them.
	Direct func(ctx context.Context, source, id, version string, gs components.GameSource) (DirectFile, error)
	// DirectBatch resolves several projects of one site in one request (see ResolveDirectBatch); nil resolves each.
	DirectBatch func(ctx context.Context, source string, refs []DirectRef, gs components.GameSource) (map[string]DirectFile, error)
	GitHub      *github.Client
	OpenURL     func(url string) error
	// Running reports whether the game runs the profile; its items wait until it stops. Nil means never.
	Running func(game, profileID string) bool
	// Emit is nil in tests that do not watch events.
	Emit func(name string, data any)
	// Changed is called with the state after every change, from the goroutine that made it; nil means nothing.
	Changed func(State)
	// HistoryBatch records a completed install in the profile's bulk history event and returns that event's id; an
	// empty batch closes it.
	HistoryBatch func(game, profileID, batchID string) (string, error)
	// Everywhere updates the other profiles holding modKey's mod to the newest version in the store and returns the
	// ones it could not change; nil means none.
	Everywhere func(game, modKey string) []EverywhereFailure
	// Remove drops an entry from a profile, for a request that replaces it; nil means the entry stays.
	Remove func(game, profileID, key string) error
	HTTP   *http.Client
	// Dir is the data folder holding queue.json and the downloads folder; it must be on the store's volume.
	Dir string
	Now func() time.Time
	// Parallel is the Premium/GitHub fetch pool size; nil means 3.
	Parallel func() int
	// KeepArchives leaves downloaded zips after they are extracted; nil means delete.
	KeepArchives func() bool
	// DownloadDir is an absolute folder for archives; empty or nil uses <data>/downloads.
	DownloadDir func() string
	// Track records a Nexus mod as tracked after a successful install; nil means never.
	Track func(ctx context.Context, gameID string, modID int)
	// RetryFetches is extra fetch attempts after a failed download; nil or 0 is off.
	RetryFetches func() int
	// VerifyNexusMD5 compares a finished Nexus download with the file's API md5 when set.
	VerifyNexusMD5 func() bool
	// FreeBytes is the free space on a path's volume; nil means safefs.FreeBytes.
	FreeBytes func(path string) (int64, error)
}

// Service is the download queue.
type Service struct {
	d Deps
	// Landed is told which game a profile-tied item finished installing for; set once at startup, nil means nothing.
	Landed func(game string)
	kick   chan struct{}
	// changed is closed and replaced (under mu) on every publish, so a waiter wakes on any queue change.
	changed chan struct{}
	// pub orders publishes, so queue.json and the window always end on the latest state.
	pub sync.Mutex
	// Guarded by pub.
	unsaved   bool
	savedAt   time.Time
	saveTimer *time.Timer
	// lists holds recent Nexus file lists, guarded by mu.
	lists map[fileKey]fileList
	// hist guards history, the download history kept in memory and written after a short delay (FlushHistory) or at once on clear.
	hist       sync.Mutex
	history    []HistoryEntry
	histLoaded bool
	// histDirty is a recorded entry not yet on disk; histTimer flushes it after histDelay (zero: historyFlushDelay).
	histDirty bool
	histTimer *time.Timer
	histDelay time.Duration
	mu        sync.Mutex
	items     []*Item
	// paused stops new downloads from starting; one under way finishes.
	paused bool
	// playHold holds every fetch while a game that asks for it runs (HoldForPlay).
	playHold bool
	// until is when each limiting source (sourceKey) may be asked again.
	until     map[string]time.Time
	cancels   map[string]context.CancelFunc
	installMu sync.Mutex
	hashMu    sync.Mutex
	hashes    map[string]string // package-hashes.json, read on first use; guarded by hashMu
	choiceMu  sync.Mutex
	limits    map[string]*sourceLimit
	// unknownRequired holds the "source:id" of each required mod its site does not list, not asked for again.
	unknownRequired map[string]bool
	premiumFetch    chan struct{}
	freeFetch       chan struct{}
	premiumInUse    int
	// cdnGood is the Thunderstore CDN that last served a download, kept for the session.
	cdnGood string
	// stallTimer starts the clock that abandons a download receiving nothing for d; nil means time.AfterFunc.
	stallTimer func(d time.Duration, f func()) *time.Timer
}

// downloadTransport clones base's transport for the queue's downloads, keeping the User-Agent wrap main puts on
// http.DefaultTransport around the clone.
func downloadTransport(base http.RoundTripper) http.RoundTripper {
	outer, wrapped := base.(*httpkit.Transport)
	if wrapped {
		base = outer.Base
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 10 * time.Second}
	if dt, ok := base.(*http.Transport); ok {
		tr = dt.Clone()
		tr.ResponseHeaderTimeout = 20 * time.Second
	}
	// A CDN can stall one HTTP/2 connection that every download shares; pinging it lets the transport drop a dead
	// one so the retry opens a fresh connection instead of timing out on the same one.
	tr.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second}
	if wrapped {
		clone := *outer
		clone.Base = tr
		return &clone
	}
	return tr
}

// errInsecureRedirect refuses a redirect off TLS: SecureDownload checks only the address a download starts at.
var errInsecureRedirect = errors.New("the download redirected to an address that is not https, so Mortar will not follow it")

// secureClient copies the download client (or builds the default) with a redirect policy that refuses non-https hops.
func secureClient(base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{Transport: downloadTransport(http.DefaultTransport), Timeout: 30 * time.Minute}
	}
	hc := *base
	next := hc.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !source.SecureDownload(req.URL.String()) {
			return errInsecureRedirect
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &hc
}

// New reads the saved queue: what was under way is queued again so a partial file can resume, and a file
// waiting for a click is clicked again once the user resumes a queue that holds Nexus files.
func New(d Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Premium == nil {
		d.Premium = func() bool { return false }
	}
	d.HTTP = secureClient(d.HTTP)
	s := &Service{
		d: d, kick: make(chan struct{}, 1), changed: make(chan struct{}), cancels: map[string]context.CancelFunc{},
		premiumFetch: make(chan struct{}, 3), freeFetch: make(chan struct{}, 1),
	}
	b, found, err := safefs.ReadFileIfExists(filepath.Join(d.Dir, fileName))
	if err != nil {
		return nil, err
	}
	if !found {
		return s, nil
	}
	var file saved
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("read the download queue: %w", err)
	}
	s.paused = file.Paused
	for _, it := range file.Items {
		it.Resolving = false
		if it.staged = file.Staged[it.ID]; it.State == StateNeedsConfirm && it.staged == "" {
			it.State = StateQueued
		}
		if it.State == StateNeedsFomod {
			if it.staged == "" {
				it.State = StateQueued
			} else {
				it.FomodKey = it.staged
			}
		}
		if it.State == StateNeedsRoot && it.staged == "" {
			it.State = StateQueued
		}
		if it.State == StateNeedsMerge {
			it.readyZip = true
		}
		if slices.Contains([]string{StateDownloading, StateInstalling, StateWaitingClick}, it.State) {
			it.State, it.Progress, it.Speed = StateQueued, 0, 0
		}
		s.items = append(s.items, &it)
	}
	// A Nexus file restored from the last session is not fetched, nor its page opened, until the user resumes the
	// queue: nothing unattended starts a Nexus download.
	if slices.ContainsFunc(s.items, func(it *Item) bool {
		return (it.State == StateQueued || it.State == StatePaused && it.AutoResume) && it.Repo == "" && it.Package == ""
	}) {
		s.paused = true
	}
	return s, nil
}

// Run works the queue until ctx ends, and feeds it the links the user assigned to a profile. The returned wait
// blocks until both workers have stopped after ctx ends, so nothing writes the queue's files after it returns.
func Run(ctx context.Context, s *Service, assigned <-chan nxmsvc.Assignment) (wait func()) {
	s.sweepDownloads()
	var wg sync.WaitGroup
	wg.Go(func() { s.run(ctx) })
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case a := <-assigned:
				r := Request{
					Kind: KindInstall, Game: a.Game, Profile: a.Profile, ModID: a.Link.ModID, FileID: a.Link.FileID,
					key: a.Link.Key, expires: a.Link.Expires, Package: a.Package, Version: a.Version,
					Source: a.Source, PackageFile: a.File, fromLink: true,
				}
				items, err := s.add(ctx, []Request{r}, nil)
				if err != nil {
					s.reject(r, err)
				}
				for _, it := range items {
					if it.Name == "" {
						// In wait too: describe publishes, which writes queue.json, and wait promises no write after it.
						wg.Go(func() { s.describe(ctx, it.ID, it.Game, it.ModID) })
					}
				}
			}
		}
	})
	return func() {
		wg.Wait()
		// recordHistory waits out historyFlushDelay before writing, so its own timer would write after wait returns.
		s.FlushHistory()
		s.flushQueue()
	}
}

// reject shows a link that could not be queued as a failed entry, since there is no item to blame. It keeps the
// request so that Retry can download it once the cause is fixed.
func (s *Service) reject(r Request, err error) {
	slog.Warn("queue: mod file could not be queued", "mod", r.ModID, "file", r.FileID, "err", err)
	it := &Item{
		ID: ids.New(), Kind: r.Kind, Game: r.Game, Profile: r.Profile, ModID: r.ModID, FileID: r.FileID,
		Package: r.Package, Source: r.Source, PackageFile: r.PackageFile, Version: r.Version, State: StateFailed, Error: err.Error(), key: r.key, expires: r.expires,
	}
	s.mu.Lock()
	s.items = append(s.items, it)
	name, game, profile := it.Name, it.Game, it.Profile
	s.mu.Unlock()
	s.publish(true)
	notifyDesktopDownload(name, game, profile, false)
}

// describe fills a queued Nexus item's name and picture from its mod page, so it shows them while it waits.
func (s *Service) describe(ctx context.Context, id, gameID string, modID int) {
	c, err := s.d.Client()
	if err != nil {
		return
	}
	t, err := game.NexusTitle(gameID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	m, err := nexus.CachedMod(ctx, c, s.d.ModCache, t, modID)
	if err != nil {
		slog.Warn("queue: could not read the mod's page", "mod", modID, "err", err)
		return
	}
	s.mu.Lock()
	cur := s.find(id)
	if cur != nil {
		cur.Name = cmp.Or(cur.Name, m.Name)
		cur.Picture, cur.endorsed = m.PictureURL, m.EndorsementCount
	}
	s.mu.Unlock()
	if cur != nil {
		s.publish(true)
	}
}

// stored reports whether the item's Nexus file is already in the store.
func (s *Service) stored(it *Item) bool {
	return it.Repo == "" && it.FileID != 0 && !it.fromStoreRefused && s.d.Stored != nil && s.d.Stored(it.Game, store.NexusKey(it.ModID, it.FileID))
}

func (s *Service) poke() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Service) snapshot() State {
	st := State{Items: make([]Item, len(s.items)), Paused: s.paused}
	for i, it := range s.items {
		st.Items[i] = *it
		if it.State == StatePaused || it.State == StateFailed {
			st.Items[i].Partial = download.Partial(s.dest(it.ID, it.FileName))
		}
	}
	for _, u := range s.until {
		if u.After(s.d.Now()) {
			st.LimitedUntil = max(st.LimitedUntil, u.Unix())
		}
	}
	return st
}

// State returns the queue as it stands.
func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot()
}

// Busy reports whether the queue still has work or an open user decision.
//
//wails:ignore
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.items, func(it *Item) bool { return !finished(it.State) })
}

// Left is how many items are still unfinished.
//
//wails:ignore
func (s *Service) Left() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, it := range s.items {
		if !finished(it.State) {
			n++
		}
	}
	return n
}

// InstallingInto reports whether the queue still has work, or waits on a decision, for the profile.
//
//wails:ignore
func (s *Service) InstallingInto(game, profileID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.items, func(it *Item) bool {
		return it.Game == game && it.Profile == profileID && !finished(it.State)
	})
}

func finished(state string) bool {
	return state == StateDone || state == StateSkipped || state == StateCancelled
}

// NeedsPlayer reports a state that is waiting on the player.
func NeedsPlayer(state string) bool {
	switch state {
	case StateWaitingClick, StateNeedsChoice, StateNeedsConfirm, StateNeedsFomod, StateNeedsRoot, StateNeedsMerge, StateConfirmLarge:
		return true
	}
	return false
}

// Startable reports a state that has not started transferring.
func Startable(state string) bool {
	return state == StateQueued || state == StatePaused || NeedsPlayer(state)
}

// sameDownload is an in-flight queue item for the same file. GitHub items match on repo, tag and asset; an
// unresolved empty asset is not the same as a chosen one.
func sameDownload(it *Item, r Request) bool {
	if finished(it.State) || it.Game != r.Game || it.Profile != r.Profile {
		return false
	}
	if it.Package != "" || r.Package != "" {
		// A direct request that names no file takes whichever one the waiting item resolved to.
		anyFile := r.Source != "" && r.Version == "" && r.PackageFile == 0
		return it.Source == r.Source && strings.EqualFold(it.Package, r.Package) && (anyFile || it.Version == r.Version)
	}
	if it.Repo != "" || r.Repo != "" {
		return it.Repo == r.Repo && it.Tag == r.Tag && it.Asset == r.Asset
	}
	return it.ModID == r.ModID && it.FileID == r.FileID
}

// NotifyUnlocked republishes the queue after a profile is no longer running, so downloads and pending share
// configs that were waiting can continue.
func NotifyUnlocked(s *Service) {
	s.publish(false)
	s.poke()
}

// publishProgress tells the window about one item's transfer without the rest of the queue. It takes the publish
// lock so a delta never overtakes a full state emitted before it.
func (s *Service) publishProgress(p Progress) {
	s.pub.Lock()
	defer s.pub.Unlock()
	if s.d.Emit != nil {
		s.d.Emit(ProgressEvent, p)
	}
}

// saveEvery is the most often queue.json is rewritten: a long queue changes state several times per download.
const saveEvery = time.Second

// publish tells the window; persist also has queue.json written, which progress ticks skip.
func (s *Service) publish(persist bool) { s.publishState(persist, false) }

// publishState is publish; now writes queue.json before the window is told, whatever saveEvery says.
func (s *Service) publishState(persist, now bool) {
	s.pub.Lock()
	defer s.pub.Unlock()
	s.mu.Lock()
	if n := len(s.items); n > 0 {
		var kept []*Item
		over := 0
		for _, it := range s.items {
			if finished(it.State) {
				over++
			}
		}
		over -= keptFinished
		for _, it := range s.items {
			if over > 0 && finished(it.State) {
				over--
				continue
			}
			kept = append(kept, it)
		}
		s.items = kept
	}
	st := s.snapshot()
	if s.changed != nil {
		close(s.changed)
	}
	s.changed = make(chan struct{})
	s.mu.Unlock()
	if persist {
		s.unsaved = true
		switch {
		case now || time.Since(s.savedAt) >= saveEvery:
			s.save(st)
		case s.saveTimer == nil:
			s.saveTimer = time.AfterFunc(saveEvery, s.flushQueue)
		}
	}
	if s.d.Emit != nil {
		s.d.Emit(ChangedEvent, st)
	}
	if s.d.Changed != nil {
		s.d.Changed(st)
	}
}

// save writes queue.json; the caller holds pub. A queue that cannot be saved still runs; it only starts over after
// a restart.
func (s *Service) save(st State) {
	out := saved{FormatVersion: datadir.FormatVersion, State: st, Staged: map[string]string{}}
	for _, it := range st.Items {
		if it.staged != "" {
			out.Staged[it.ID] = it.staged
		}
	}
	_ = datadir.WriteVersioned(filepath.Join(s.d.Dir, fileName), out)
	s.unsaved, s.savedAt = false, time.Now()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
}

// flushQueue writes the changes publish is still holding back.
func (s *Service) flushQueue() {
	s.pub.Lock()
	defer s.pub.Unlock()
	if !s.unsaved {
		return
	}
	s.mu.Lock()
	st := s.snapshot()
	s.mu.Unlock()
	s.save(st)
}

// Changes returns a channel closed by the next publish. Take it before reading State, so a change between the two
// is not missed.
func (s *Service) Changes() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

func (s *Service) find(id string) *Item {
	for _, it := range s.items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

// Add queues files. It refuses a Nexus file while signed out, since nothing could be downloaded. A file already
// waiting in the same profile is not queued twice, and a failed one is retried.
func (s *Service) Add(ctx context.Context, reqs []Request) ([]Item, error) {
	for i := range reqs {
		reqs[i].key, reqs[i].expires = "", 0
	}
	return s.add(ctx, reqs, nil)
}

// AddPartial is Add that queues what it can: each request that cannot be queued is given to failed, and only a
// cancelled ctx fails the call.
func (s *Service) AddPartial(ctx context.Context, reqs []Request, failed func(Request, error)) ([]Item, error) {
	for i := range reqs {
		reqs[i].key, reqs[i].expires = "", 0
	}
	return s.add(ctx, reqs, failed)
}

var errInvalidRequest = errors.New("choose a mod and a profile for the download")

func (s *Service) add(ctx context.Context, reqs []Request, failed func(Request, error)) ([]Item, error) {
	// Counted before any is dropped: one of many never opens its download page by itself.
	many := len(reqs) > 1
	var err error
	if failed != nil {
		reqs = s.queueable(ctx, reqs, failed)
	} else {
		for _, r := range reqs {
			if !r.valid() {
				return nil, errInvalidRequest
			}
		}
		if reqs, err = s.expandPackages(ctx, reqs); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(reqs, needsNexus) {
			if _, err := s.d.Client(); err != nil {
				return nil, err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	known := s.knownSources(reqs)
	out := make([]Item, 0, len(reqs))
	s.mu.Lock()
	for i, r := range reqs {
		if i := slices.IndexFunc(s.items, func(it *Item) bool { return sameDownload(it, r) }); i >= 0 {
			it := s.items[i]
			joinExisting(it, r)
			slog.Info("queue: mod file joined an existing item", "mod", r.ModID, "file", r.FileID, "joined", r.Repo, "item", it.ID, "state", it.State)
			out = append(out, *it)
			continue
		}
		it := newItem(r, known[i])
		it.noOpen = many || len(reqs) > 1
		s.items = append(s.items, it)
		slog.Info("queue: mod file queued for a profile", "mod", r.ModID, "file", r.FileID, "queued", r.Repo, "id", it.ID, "profile", r.Profile)
		out = append(out, *it)
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
	return out, nil
}

func needsNexus(r Request) bool { return r.Repo == "" && r.Package == "" }

// queueable is add's checks one request at a time, for the requests that pass them.
func (s *Service) queueable(ctx context.Context, reqs []Request, failed func(Request, error)) []Request {
	var clientErr error
	if slices.ContainsFunc(reqs, needsNexus) {
		_, clientErr = s.d.Client()
	}
	reqs = slices.DeleteFunc(slices.Clone(reqs), func(r Request) bool {
		switch {
		case !r.valid():
			failed(r, errInvalidRequest)
		case needsNexus(r) && clientErr != nil:
			failed(r, clientErr)
		default:
			return false
		}
		return true
	})
	// Resolved together, so shared dependencies are queued once; one at a time only to find which one fails.
	if out, err := s.expandPackages(ctx, reqs); err == nil {
		return out
	}
	var out []Request
	for _, r := range reqs {
		one, err := s.expandPackages(ctx, []Request{r})
		if err != nil {
			failed(r, err)
			continue
		}
		out = append(out, one...)
	}
	return out
}

// knownSources gives, per request, the profile source of a file already in the store. Such a file takes its name,
// version and picture from the profile that installed it, so it needs no Nexus lookup; a Latest request still
// resolves, since it looks for a newer file.
func (s *Service) knownSources(reqs []Request) []profile.Source {
	known := make([]profile.Source, len(reqs))
	if s.d.Stored == nil || s.d.SourcesOf == nil {
		return known
	}
	sources := map[string]map[string]profile.Source{}
	for i, r := range reqs {
		if r.Repo != "" || r.FileID == 0 || r.Latest {
			continue
		}
		key := store.NexusKey(r.ModID, r.FileID)
		if !s.d.Stored(r.Game, key) {
			continue
		}
		if _, ok := sources[r.Game]; !ok {
			sources[r.Game] = s.d.SourcesOf(r.Game)
		}
		known[i] = sources[r.Game][key]
	}
	return known
}

// joinExisting folds a request for a file already waiting in the queue into that item.
func joinExisting(it *Item, r Request) {
	if it.State == StateFailed {
		it.State, it.Error, it.ErrorKind, it.UnknownLayout = StateQueued, "", "", nil
		relink(it)
	}
	if r.key != "" {
		it.key, it.expires = r.key, r.expires
	}
	if len(r.Disabled) > 0 {
		it.Disabled = slices.Clone(r.Disabled)
	}
	if len(r.Fomod) > 0 {
		it.Fomod, it.fomod = r.Fomod, r.Fomod
	}
	if r.Overlay != nil {
		it.Overlay = r.Overlay
	}
	// A request for the file itself makes a queued dependency an install; never the reverse.
	if !r.implicit() && !r.fromLink {
		it.Implicit = false
	}
	// The newest batch to want the file waits on it, and its install joins that batch's history.
	if r.BatchID != "" {
		it.BatchID = r.BatchID
	}
}

// newItem builds the queue entry for a request, named from src when the store already holds the file.
func newItem(r Request, src profile.Source) *Item {
	it := &Item{
		ID: ids.New(), Kind: r.Kind, BatchID: r.BatchID, Game: r.Game, Profile: r.Profile, ModID: r.ModID, FileID: r.FileID,
		Name: r.Name, FileName: r.FileName, Version: r.Version, State: StateQueued, key: r.key, expires: r.expires,
		Package: r.Package, Source: r.Source, PackageFile: r.PackageFile, Digest: r.digest, URL: r.url, SizeKB: r.sizeKB, Picture: cmp.Or(r.picture, r.Picture), Category: r.category, Needs: r.needs, Repo: r.Repo, Tag: r.Tag, Asset: r.Asset, FallbackRepo: r.FallbackRepo, FallbackID: r.FallbackID, Latest: r.Latest, Exact: r.Exact, Separate: r.Separate, Disabled: slices.Clone(r.Disabled), Fomod: r.Fomod, fomod: r.Fomod, Overlay: r.Overlay,
		Implicit: r.implicit(), FromLink: r.fromLink, RootOnly: r.RootOnly, AsIs: r.AsIs, Chain: r.chain,
	}
	if r.Replaces != "" {
		it.Replaces = r.Replaces
		it.BatchID = cmp.Or(it.BatchID, ids.New())
	}
	if r.Kind == KindUpdate {
		it.CurrentKey = r.CurrentKey
	}
	if r.Everywhere && r.Kind == KindUpdate {
		it.Everywhere = r.CurrentKey
	}
	if it.Repo != "" {
		it.Name = cmp.Or(it.Name, it.Repo)
	}
	if it.Package != "" {
		it.Name = cmp.Or(it.Name, it.Package)
	}
	if src.Name != "" {
		it.Name = cmp.Or(it.Name, src.ModName)
		it.FileName, it.Version = cmp.Or(it.FileName, src.Name), cmp.Or(it.Version, src.Version)
		it.Picture, it.endorsed = src.Picture, src.EndorsementCount
	}
	if id, file, ok := store.NexusFile(r.CurrentKey); ok && id == r.ModID {
		it.Current = file
	}
	return it
}

// implicit is whether the request creates its entry implicit.
func (r Request) implicit() bool { return r.Implicit || r.Kind == KindDependency }

// Route gives a link's download key to the waiting item for the same file. It reports whether one took it; when
// none did, the link is a download the user started on their own.
func (s *Service) Route(link nexusmods.NXMLink) bool {
	s.mu.Lock()
	// Mod ids are per game: the same number on another game's site is a different mod.
	i := slices.IndexFunc(s.items, func(it *Item) bool {
		return it.Game == link.Game && (it.State == StateWaitingClick || it.State == StateQueued) && it.ModID == link.ModID && it.FileID == link.FileID && it.FileID != 0
	})
	if i < 0 {
		// An update that has not settled on a file yet (or could not) takes the file the user clicked on its page.
		i = slices.IndexFunc(s.items, func(it *Item) bool {
			return it.Game == link.Game && (it.Kind == KindUpdate || it.Latest) && it.ModID == link.ModID && it.Repo == "" &&
				(it.State == StateWaitingClick || it.State == StateQueued || it.State == StateFailed)
		})
		if i >= 0 {
			s.items[i].FileID, s.items[i].Error, s.items[i].ErrorKind = link.FileID, "", ""
		}
	}
	if i < 0 {
		s.mu.Unlock()
		return false
	}
	it := s.items[i]
	it.key, it.expires, it.State = link.Key, link.Expires, StateQueued
	s.mu.Unlock()
	s.publish(true)
	s.poke()
	return true
}

// StagedKeys lists, per game, the store keys of downloads staged for Confirm, which the store must keep.
//
//wails:ignore
func (s *Service) StagedKeys() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]string{}
	for _, it := range s.items {
		if it.staged != "" {
			out[it.Game] = append(out[it.Game], it.staged)
		}
	}
	return out
}

// Detection is the antivirus finding on an item, with the store key it was refused under.
type Detection struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	Scanner string `json:"scanner"`
	Key     string `json:"key"`
	// Removed means Windows' real-time protection deleted the file: it names nothing and cannot be installed anyway.
	Removed bool `json:"removed"`
}

// UnknownLayout is an archive no layout of its game took, with the store key it was refused under.
type UnknownLayout struct {
	Key    string   `json:"key"`
	Reason string   `json:"reason"`
	Files  []string `json:"files"`
	// Ask is set when the player may place it as packed anyway.
	Ask bool `json:"ask"`
}

// InstallAnyway answers a detection: the player's confirmed choice to install the item although the antivirus flagged
// it, recorded in the profile's history and in the download history, and the item runs again unscanned. It also
// answers a named file whose Nexus file list could not be fetched, which then skips md5 verification for that item.
func (s *Service) InstallAnyway(id string) error {
	s.mu.Lock()
	var it *Item
	for _, cur := range s.items {
		if cur.ID == id && cur.State == StateFailed {
			it = cur
		}
	}
	if it == nil {
		s.mu.Unlock()
		return errors.New("nothing to install anyway")
	}
	if it.ErrorKind == FailMD5List {
		it.skipMD5 = true
		s.mu.Unlock()
		s.Retry(id)
		return nil
	}
	if odd := it.UnknownLayout; it.ErrorKind == FailLayout && odd != nil && odd.Ask && s.d.AllowUnknownLayout != nil {
		game, profileID, key := it.Game, it.Profile, odd.Key
		it.UnknownLayout = nil
		s.mu.Unlock()
		s.d.AllowUnknownLayout(game, profileID, key)
		s.Retry(id)
		return nil
	}
	if it.Detection == nil || it.Detection.Removed || s.d.AllowUnscanned == nil {
		s.mu.Unlock()
		return errors.New("nothing to install anyway")
	}
	det, game, profileID, name := *it.Detection, it.Game, it.Profile, cmp.Or(it.Name, it.FileName)
	s.mu.Unlock()
	if err := s.d.AllowUnscanned(game, profileID, det.Key, name, det.Name); err != nil {
		return err
	}
	s.mu.Lock()
	it.ScanOverride, it.Detection = det.Name, nil
	s.mu.Unlock()
	s.Retry(id)
	return nil
}

// Retry queues a failed item again.
func (s *Service) Retry(id string) int { return s.retry(func(it *Item) bool { return it.ID == id }) }

// RetryFailed queues every failed item again.
func (s *Service) RetryFailed() int { return s.retry(func(*Item) bool { return true }) }

func (s *Service) retry(match func(*Item) bool) int {
	n := 0
	s.mu.Lock()
	for _, it := range s.items {
		if (it.State == StateFailed || it.State == StateSkipped) && match(it) {
			relink(it)
			it.State, it.Error, it.ErrorKind, it.UnknownLayout, it.busy = StateQueued, "", "", nil, 0
			n++
		}
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
	return n
}

func dismissable(state string) bool {
	return state == StateDone || state == StateFailed || state == StateSkipped || state == StateCancelled
}

// Dismiss removes one finished item. Queued and in-progress items are left alone.
func (s *Service) Dismiss(id string) {
	s.drop(func(it *Item) bool { return it.ID == id && dismissable(it.State) })
}

// ClearFinished removes every done, failed, cancelled or skipped item.
//
//wails:ignore
func (s *Service) ClearFinished() {
	s.drop(func(it *Item) bool { return dismissable(it.State) })
}

func (s *Service) drop(match func(*Item) bool) {
	s.mu.Lock()
	s.items = slices.DeleteFunc(s.items, match)
	s.mu.Unlock()
	s.publish(true)
}

// Skip drops an item that has not started, that failed, or that waits for the user.
func (s *Service) Skip(id string) int {
	return s.endMatch(id, StateSkipped, "", func(state string) bool {
		return Startable(state) || state == StateDownloading || state == StateFailed
	})
}

// SkipAll skips every item that has not started.
func (s *Service) SkipAll() int {
	s.mu.Lock()
	var ids []string
	for _, it := range s.items {
		if Startable(it.State) {
			ids = append(ids, it.ID)
		}
	}
	s.mu.Unlock()
	n := 0
	for _, id := range ids {
		n += s.Skip(id)
	}
	return n
}

// SkipProfile skips every not-yet-started item for a profile.
func (s *Service) SkipProfile(game, profileID string) {
	s.mu.Lock()
	for _, it := range s.items {
		if it.Game == game && it.Profile == profileID && Startable(it.State) {
			it.State, it.Progress, it.Speed, it.key, it.staged, it.Error = StateSkipped, 0, 0, "", "", "profile deleted"
		}
	}
	s.mu.Unlock()
	s.publish(true)
}

// RestoreProfile requeues items held because their profile was deleted.
//
//wails:ignore
func (s *Service) RestoreProfile(game, profileID string) {
	s.mu.Lock()
	for _, it := range s.items {
		if it.Game == game && it.Profile == profileID && it.State == StateSkipped && it.Error == "profile deleted" {
			it.State, it.Error, it.ErrorKind, it.UnknownLayout, it.busy = StateQueued, "", "", nil, 0
		}
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

// Choose picks the asset of an item waiting in StateNeedsChoice and remembers it for the repo's later releases.
func (s *Service) Choose(id, asset string) {
	s.mu.Lock()
	repo := ""
	if it := s.find(id); it != nil && it.State == StateNeedsChoice && slices.Contains(it.Assets, asset) {
		it.State, it.Asset, it.Assets = StateQueued, asset, nil
		repo = it.Repo
	}
	s.mu.Unlock()
	if repo != "" {
		s.remember(repo, asset)
	}
	s.publish(true)
	s.poke()
}

// Confirm installs an item waiting in StateNeedsConfirm although its source could not be tied to its repository.
func (s *Service) Confirm(id string) {
	s.mu.Lock()
	if it := s.find(id); it != nil && it.State == StateNeedsConfirm {
		it.State = StateQueued
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

// AnswerFomod installs an item waiting in StateNeedsFomod with the chosen plugins.
func (s *Service) AnswerFomod(id string, choices map[string]map[string][]string) {
	s.mu.Lock()
	if it := s.find(id); it != nil && it.State == StateNeedsFomod && it.staged != "" {
		it.State, it.fomod, it.Fomod, it.FomodKey = StateQueued, choices, choices, it.staged
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

// AnswerRoot installs an item waiting in StateNeedsRoot with the chosen content folder.
func (s *Service) AnswerRoot(id, root string) {
	s.mu.Lock()
	if it := s.find(id); it != nil && it.State == StateNeedsRoot && it.staged != "" {
		it.State, it.chosenRoot = StateQueued, root
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

// AnswerOverlay installs an item waiting in StateNeedsRoot on an optional file's question: the folder of the file
// to lay over its main file, and where inside the main file's folder it goes.
func (s *Service) AnswerOverlay(id, from, to string) {
	s.mu.Lock()
	if it := s.find(id); it != nil && it.State == StateNeedsRoot && it.staged != "" {
		it.State, it.chosenRoot, it.chosenTo, it.chosenOverlay = StateQueued, from, to, true
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

// AnswerMerge installs an item waiting in StateNeedsMerge, either into the existing same-page entry or as its own.
func (s *Service) AnswerMerge(id string, add bool) {
	s.mu.Lock()
	if it := s.find(id); it != nil && it.State == StateNeedsMerge && it.readyZip {
		it.State, it.MergeAdd = StateQueued, add
	}
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

func notifyDesktopDownload(name, game, profile string, ok bool) {
	title, key := i18n.T("Download failed"), "desktopDownloadFailed"
	if ok {
		title, key = i18n.T("Download finished"), "desktopDownloadFinished"
	}
	desktopnotify.SendIf(desktopnotify.Pref(key), desktopnotify.KindDownload, title, name, map[string]any{"game": game, "profile": profile})
}

// Cancel stops an item, including a download under way. An install cannot be interrupted.
func (s *Service) Cancel(id string) {
	s.end(id, StateCancelled, StateQueued, StatePaused, StateWaitingClick, StateDownloading, StateConfirmLarge)
}

func (s *Service) end(id, to string, from ...string) int {
	return s.endWith(id, to, "", from...)
}

// endWith is end that also leaves msg as the item's reason when it is not empty.
func (s *Service) endWith(id, to, msg string, from ...string) int {
	return s.endMatch(id, to, msg, func(state string) bool { return slices.Contains(from, state) })
}

func (s *Service) endMatch(id, to, msg string, match func(string) bool) int {
	var rec *Item
	s.mu.Lock()
	if it := s.find(id); it != nil && match(it.State) {
		snap := *it
		rec = &snap
		it.State, it.Progress, it.Speed, it.key, it.staged = to, 0, 0, "", ""
		if msg != "" {
			it.Error = msg
		}
		if cancel := s.cancels[id]; cancel != nil {
			cancel()
		}
	}
	s.mu.Unlock()
	s.publish(true)
	n := 0
	if rec != nil {
		if to == StateCancelled || to == StateSkipped {
			download.Remove(s.dest(rec.ID, rec.FileName))
		}
		s.recordHistory(rec, to)
		n = 1
	}
	s.poke()
	return n
}

// Pause stops new downloads from starting, and Resume lets them go on.
func (s *Service) Pause() { s.setPaused(true) }

func (s *Service) Resume() { s.setPaused(false) }

func (s *Service) setPaused(p bool) {
	s.mu.Lock()
	s.paused = p
	s.mu.Unlock()
	s.publish(true)
	s.poke()
}

// OpenPage opens the Nexus download page of a waiting item again.
func (s *Service) OpenPage(id string) error {
	s.mu.Lock()
	it := s.find(id)
	var url string
	if it != nil && it.FileID != 0 {
		if t, err := game.NexusTitle(it.Game); err == nil {
			url = nexusmods.ModURL(t.Domain, it.ModID) + fmt.Sprintf("?tab=files&file_id=%d&nmm=1", it.FileID)
		}
	}
	s.mu.Unlock()
	if url == "" {
		return errors.New("this download has no page to open yet")
	}
	return s.d.OpenURL(url)
}

// cutoff is the profile's "mod versions up to" date, zero when it has none.
func (s *Service) cutoff(gameID, profileID string) time.Time {
	if s.d.ModsUpTo == nil {
		return time.Time{}
	}
	return s.d.ModsUpTo(gameID, profileID)
}
