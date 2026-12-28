// Package profile stores each profile as <datadir>/profiles/<game>/<id>/profile.json beside its mods/ folder.
package profile

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Rethunk-Tech/mortar/internal/ids"

	"github.com/Rethunk-Tech/go-safefs"

	"github.com/Rethunk-Tech/mortar/internal/components"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/thunderstore"
	"github.com/Rethunk-Tech/mortar/internal/store"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

const (
	fileName = "profile.json"
	maxName  = 60
)

var idPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// What a Source's Kind can be, besides SourceSMAPI and SourceMortar for the bundled entries.
const (
	KindLocal  = "local"
	KindNexus  = "nexus"
	KindGitHub = "github"
	// KindThunderstore is a Thunderstore package: Name is "Namespace-Name" and Version the package version.
	KindThunderstore = "thunderstore"
	// KindModrinth, KindCurseForge and KindItch are projects from those sites: Name is the project or game id.
	KindModrinth   = "modrinth"
	KindCurseForge = "curseforge"
	KindItch       = "itch"
	// KindModio is a mod.io mod: Name is the mod id, FileID the file id and Digest "md5:<hex>".
	KindModio = "modio"
	// KindVSModDB is a Vintage Story Mod DB mod: Name is "<modid>-<assetid>" and FileID the release id.
	KindVSModDB = "vsmoddb"
	// KindParadox is a Paradox Mods mod: Name is its mod id and Version its version label.
	KindParadox = "paradox"
	// KindPatreon is a file the player saved from a Patreon post: Name is the post id. Nothing fetches or updates it.
	KindPatreon = "patreon"
)

// Source says where an entry came from. Kind is KindLocal for an archive the user picked, Name its file name;
// KindNexus for a Nexus file, which also names the mod, the file and its version, and holds the mod's picture and
// endorsement count as fetched at install; KindGitHub for a release asset, named by Repo ("owner/repo"), Tag
// and Asset; or KindThunderstore for a package, named Namespace-Name, with its icon as Picture.
type Source struct {
	Kind             string `json:"kind"`
	Name             string `json:"name"`
	ModID            int    `json:"modId,omitempty"`
	FileID           int    `json:"fileId,omitempty"`
	Version          string `json:"version,omitempty"`
	Picture          string `json:"picture,omitempty"`
	EndorsementCount int    `json:"endorsementCount,omitempty"`
	Repo             string `json:"repo,omitempty"`
	Tag              string `json:"tag,omitempty"`
	Asset            string `json:"asset,omitempty"`
	// ModName is the mod's name on its page (Nexus, CurseForge, Modrinth, ...), and Category the Nexus file's category on
	// that page (MAIN, OPTIONAL, ...) or a Thunderstore package's site category (thunderstore.Category).
	ModName  string `json:"modName,omitempty"`
	Category string `json:"category,omitempty"`
	// Digest is the downloaded file's "sha512:<hex>" where the site published one (Modrinth, CurseForge as "sha1:<hex>"), which its update
	// check is keyed by.
	Digest string `json:"digest,omitempty"`
	// Folder is the extra mods folder a local mod was installed from, so the next install from it replaces this entry
	// even when the mod's id changed.
	Folder string `json:"folder,omitempty"`
	// Component names which of Mortar's own bundles a source kind mortar entry holds (BundleBridge, BundleOverlay),
	// since several can sit in one profile; empty reads as the bridge, which is all a build before the split wrote.
	Component string `json:"component,omitempty"`
	fomod     *fomodChoices
	disabled  *disabledMods
	overlay   *overlayPlace
	// replacing is the Nexus file id of the file this one is a newer version of.
	replacing int
	// intent is why a new entry is being created, read only when it is.
	intent intent
}

type fomodChoices struct {
	m map[string]map[string][]string
}

type disabledMods struct {
	ids []mod.ID
}

// WithFomod returns a copy that carries FOMOD plugin choices into InstallStaged.
func (s Source) WithFomod(choices map[string]map[string][]string) Source {
	s.fomod = &fomodChoices{m: choices}
	return s
}

// WithDisabled returns a copy that switches the named mods off when installed.
func (s Source) WithDisabled(ids []mod.ID) Source {
	s.disabled = &disabledMods{ids: slices.Clone(ids)}
	return s
}

func (s Source) fomodMap() map[string]map[string][]string {
	if s.fomod == nil {
		return nil
	}
	return s.fomod.m
}

// Component is one mod inside a package. Folder holds its manifest.json, relative to mods/<key>/, in its
// enabled (not dot-prefixed) form; "." is the package's own folder.
type Component struct {
	ID      mod.ID   `json:"id"`
	Version string   `json:"version"`
	Name    string   `json:"name"`
	Author  string   `json:"author"`
	Folder  string   `json:"folder"`
	Needs   []mod.ID `json:"needs,omitempty"`
	// Optional is the ids in Needs whose manifest listed IsRequired as false.
	Optional []mod.ID `json:"optional,omitempty"`
	// ContentPackFor is the id of the framework when the mod is a content pack.
	ContentPackFor mod.ID `json:"contentPackFor,omitempty"`
	// LoadAfter is ids this pack should load after, recorded when the user makes it win an edit conflict.
	LoadAfter []mod.ID `json:"loadAfter,omitempty"`
	// ModID and Requires are the mod's own id and the ids it requires where its files name them (Vintage Story's
	// modinfo.json), so a download can fetch what it needs.
	ModID    string   `json:"modId,omitempty"`
	Requires []string `json:"requires,omitempty"`
	// MinGame is the game version the mod requires where its files name one (modinfo.json's "game" dependency).
	MinGame string `json:"minGame,omitempty"`
}

// Entry is one package in a profile: a download unit with its source, holding one or more components. Disabled
// lists the component ids switched off.
type Entry struct {
	IgnoreUpdates bool   `json:"ignoreUpdates,omitempty"`
	Key           string `json:"key"`
	// Item is the store item an entry of one file of an archive is cut from, and File that file's slash path in the
	// profile's mods target; Key is then Item + "#" + File so each file is its own entry. Both are empty for an
	// entry that holds its whole store item.
	Item string `json:"item,omitempty"`
	File string `json:"file,omitempty"`
	// Tray marks the entry that holds an archive's files in the game's shared Tray folder; it lays nothing out in the
	// profile.
	Tray bool `json:"tray,omitempty"`
	// TrayFiles are the files this entry placed in, or shares in, the game's shared Tray folder, by slash path with the
	// SHA-256 of the content placed. Removing the entry removes only these, and only while no other entry holds them.
	TrayFiles []TrayFile `json:"trayFiles,omitempty"`
	// Replaced holds, on the first entry of an archive an update installed, the entries of the archive it
	// superseded as they were (switches included), so RollBack restores them all.
	// It is the JSON of an []Entry, since an Entry cannot hold itself.
	Replaced    string `json:"replaced,omitempty"`
	PreviousKey string `json:"previousKey"`
	Source      Source `json:"source"`
	// Package marks an entry that has no folder in the profile's mods folder: its files are laid out and deployed
	// into the game when it launches (a Thunderstore package).
	Package bool `json:"package,omitempty"`
	// PreviousSource is where the PreviousKey version came from, so a roll back restores it with the files.
	PreviousSource *Source     `json:"previousSource,omitempty"`
	Mods           []Component `json:"mods"`
	Disabled       []mod.ID    `json:"disabled"`
	// Added is when this entry was put in the profile; zero for entries written before the field existed.
	Added time.Time `json:"added,omitzero"`
	// SwitchedOff is when each of the entry's mods was last switched off by the player; a mod switched on has none.
	SwitchedOff map[mod.ID]time.Time `json:"switchedOff,omitempty"`
	// Implicit marks an entry Mortar brought in to satisfy another mod rather than one the player asked for. It is
	// decided when the entry is created and changed afterwards only by the player.
	Implicit bool `json:"implicit,omitempty"`
	// DevOnly marks a dev helper Develop's Test added: a launch lays it out only for test copies.
	DevOnly bool `json:"devOnly,omitempty"`
	// Pinned keeps this entry on its current version; Mortar offers no update while it is true.
	Pinned bool `json:"pinned,omitempty"`
	// PinReason is an optional note for why this version is pinned.
	PinReason string `json:"pinReason,omitempty"`
	// SkipVersion is one newer version to hide; a later version is offered again.
	SkipVersion string `json:"skipVersion,omitempty"`
	// SkipSources hides updates reported by these sources.
	SkipSources []string `json:"skipSources,omitempty"`
	// UpdateChannel is main (empty), optional, or beta: which Nexus files count as updates.
	UpdateChannel string `json:"updateChannel,omitempty"`
	// Note is a per-entry remark in this profile, at most MaxEntryNote characters.
	Note string `json:"note,omitempty"`
	// Tags are per-entry labels in this profile, at most MaxEntryTags of MaxEntryTag characters each.
	Tags []string `json:"tags,omitempty"`
	// DisplayName, DisplayAuthor and DisplayVersion replace the mod's own name, author and version in this profile; the
	// mod's files and manifest are never touched. Only an entry holding one mod has them.
	DisplayName    string `json:"displayName,omitempty"`
	DisplayAuthor  string `json:"displayAuthor,omitempty"`
	DisplayVersion string `json:"displayVersion,omitempty"`
	// CategoryOverride is the primary category for grouping: a custom category id or a Nexus category name.
	CategoryOverride string `json:"categoryOverride,omitempty"`
	// REDmod is the module folder name a Cyberpunk 2077 archive mod was converted to a REDmod under; empty for a mod
	// that was not converted.
	REDmod string `json:"redmod,omitempty"`
	// Fomod is the chosen plugin names per install step and group, replayed on update and roll back.
	Fomod map[string]map[string][]string `json:"fomod,omitempty"`
	// ExtraStoreKeys are further store items from the same Nexus page, each copied to mods/<key>/<extra>/.
	ExtraStoreKeys []string `json:"extraStoreKeys,omitempty"`
	// PreviousExtraStoreKeys parallels ExtraStoreKeys after an update or roll back, for restoring each extra file.
	PreviousExtraStoreKeys []string `json:"previousExtraStoreKeys,omitempty"`
	// OverlayOf is the key of the entry whose folder this optional file overlays; such an entry has no mods and no
	// folder of its own. OverlayFrom is the folder of its store item that is laid over, OverlayTo where inside the
	// base entry's folder it goes, and OverlayOff switches it off.
	OverlayOf   string `json:"overlayOf,omitempty"`
	OverlayFrom string `json:"overlayFrom,omitempty"`
	OverlayTo   string `json:"overlayTo,omitempty"`
	OverlayOff  bool   `json:"overlayOff,omitempty"`
}

// Shown is the component as this profile displays it: the entry's own name, author and version where it overrides them.
func (e Entry) Shown(c Component) Component {
	if len(e.Mods) != 1 {
		return c
	}
	c.Name = cmp.Or(e.DisplayName, c.Name)
	c.Author = cmp.Or(e.DisplayAuthor, c.Author)
	c.Version = cmp.Or(e.DisplayVersion, c.Version)
	return c
}

// CollectionRef is the Nexus collection a profile was imported from.
type CollectionRef struct {
	Domain   string `json:"domain"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Revision int    `json:"revision"`
}

// Profile is the on-disk shape of profile.json.
type Profile struct {
	FormatVersion int       `json:"formatVersion,omitempty"`
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Notes         string    `json:"notes"`
	Cover         string    `json:"cover"`
	Order         int       `json:"order"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	Entries       []Entry   `json:"entries"`
	// IntentSince is when Mortar began keeping install reasons for the profile: its creation, or the first change to
	// a profile made before then. Entries added earlier have no reason of their own.
	IntentSince time.Time `json:"intentSince,omitzero"`
	// IntentOffered records that the player answered the one-time offer to mark those entries' libraries implicit.
	IntentOffered bool `json:"intentOffered,omitempty"`
	// LastChange is the id of the history event the change that returned this profile recorded, so a notification
	// about that change can stand in for the event. Only set on a returned value; never written to disk.
	LastChange string `json:"lastChange,omitempty"`
	// Groups are named sets of entry keys that toggle together.
	Groups []Group `json:"groups,omitempty"`
	// Origin is how the profile was created when that is known: OriginLink, OriginMortar,
	// OriginGameMods, OriginCopy, or OriginCollection. Empty for a profile made with New profile.
	Origin string `json:"origin,omitempty"`
	// ImportedFrom is the other mod manager's profile folder this one was imported from, so it is not imported twice.
	ImportedFrom string `json:"importedFrom,omitempty"`
	// Collection is the Nexus collection this profile was imported from, when Origin is OriginCollection.
	Collection *CollectionRef `json:"collection,omitempty"`
	// CopyOf is the source profile's name when Origin is OriginCopy.
	CopyOf string `json:"copyOf,omitempty"`
	// Color is a palette token from ProfileColors, or empty for the default sidebar mark.
	Color string `json:"color,omitempty"`
	// Icon is a Lucide name from ProfileIcons, or empty for the default profile mark.
	Icon string `json:"icon,omitempty"`
	// Favourite lists the profile first in the profile menu. It travels in a .mortar file, not in a share link.
	Favourite bool `json:"favourite,omitempty"`
	// LaunchOptions is extra SMAPI arguments for this profile, as the user typed them.
	LaunchOptions string `json:"launchOptions,omitempty"`
	// LaunchPrefix is a shell-style command prefix for direct launches.
	LaunchPrefix string `json:"launchPrefix,omitempty"`
	// LaunchEnv contains one NAME=value environment variable per line for direct launches.
	LaunchEnv string `json:"launchEnv,omitempty"`
	// LaunchPresets are named launch configurations beside the profile's own settings above.
	LaunchPresets []LaunchPreset `json:"launchPresets,omitempty"`
	// DefaultLaunchPreset is the id of the preset Play uses; empty means the profile's own settings.
	DefaultLaunchPreset string `json:"defaultLaunchPreset,omitempty"`
	// Install is the id of the game install this profile launches and reads saves from; empty means the game's
	// selected install.
	Install string `json:"install,omitempty"`
	// ModsUpTo is a YYYY-MM-DD date: installs and updates pick the newest mod version released on or before it. Empty
	// means no limit.
	ModsUpTo string `json:"modsUpTo,omitempty"`
	// SeparateSaves gives the profile its own saves folder, which replaces the game's shared one while it runs.
	SeparateSaves bool `json:"separateSaves,omitempty"`
	// Server makes the profile run the game's dedicated server instead of the client (components.GameInfo.ProfileServer),
	// with the profile's mods and mod config and a data folder of its own. A profile written without it is a client.
	Server bool `json:"server,omitempty"`
	// TestCopies is how many copies the Develop tab's Test starts, as last picked from its menu; 0 lets the tab choose
	// from the mods in development.
	TestCopies int `json:"testCopies,omitempty"`
	// ModOrder is the entry keys in the order the player dragged them into for the Mods tab's Manual sort. It is only
	// how the list is shown, not the package order; entries missing from it show after the listed ones.
	ModOrder []string `json:"modOrder,omitempty"`
	// CacheSet is ModSetHash as it was when the game's caches were last cleared for this profile.
	CacheSet string `json:"cacheSet,omitempty"`
	// Loader is the id of the game loader this profile runs; empty means the game's primary loader.
	Loader string `json:"loader,omitempty"`
	// Overrides are profile values for settings.ProfileOverridable keys.
	Overrides map[string]string `json:"overrides,omitempty"`
	// Modpack is what the last Thunderstore modpack export of this profile used.
	Modpack *ModpackDraft `json:"modpack,omitempty"`
	// Folder is where the profile lives when that is not under the data folder (a profile moved to another drive). Set
	// on a listed value from the link at the profile's usual place; never written to disk.
	Folder string `json:"folder,omitempty"`
	// Missing is set on a list item whose folder, kept elsewhere behind a link, is not there; MissingReason says why.
	// Nothing else about the profile is known then: Locate or Forget is the way on.
	Missing       bool   `json:"missing,omitempty"`
	MissingReason string `json:"missingReason,omitempty"`
	// Error is set on a list item whose profile.json could not be read.
	Error string `json:"error,omitempty"`
	// RepairError is why Repair is unavailable on a damaged list item.
	RepairError string `json:"repairError,omitempty"`
}

// Store reads and writes profiles under one root folder.
type Store struct {
	root  string
	trash string
	// dataDir is Mortar's data folder: custom categories, config presets and the default save backups live in it.
	dataDir string
	// coverAfterWrite runs after SetCover wrote the image, before the profile is saved; tests use it to break the save.
	coverAfterWrite func(dir string)
	items           *store.Store
	home            string
	settings        *settings.Store
	mu              sync.Mutex
	bg              bgSync
	// scans are the plugin scans of store items, which never change under their keys.
	scans scanCache
	// seeded is each profile's seedSignature as of its last config seed.
	// needs caches packageNeeds by store folder.
	needs sync.Map
	// removed are the entry folders the pending change moved aside; guarded by mu.
	removed []swapped
	// layouts caches itemLayout.
	layouts  sync.Map
	seededMu sync.Mutex
	seeded   map[string]string
	// readableSnapshots are the history snapshot files a health check already decoded; a snapshot never changes
	// under its hash, so a file with the same size and time need not be decoded again. Guarded by mu.
	readableSnapshots map[readableSnapshot]struct{}
	// Bundled returns the store items every profile of a game holds: the loader's own mods and the console
	// bridge, whichever are installed.
	Bundled func(game string) []Bundle
	// Created is called after Create has added a profile; nil means nothing.
	Created func(game string)
	// ListChanged is called after a profile is added, renamed, deleted or restored; it may run under the store's lock.
	ListChanged func(game string)
	// TrayFolder is the game's shared folder for tray content (the catalog's tray path role), or of another shared path role; nil means the game has none.
	TrayFolder func(game, role string) (string, error)
	// Tidied is told about each repair rebuild makes to a profile's mods folder (a code for what was done and its
	// English line, the profile's name, the folder); nil means nothing.
	Tidied func(code, what, profileName, folder string)
	// Unplaced is told the name of each mod a history revert kept without rebuilding its folder.
	Unplaced func(name string)
	// Publisher is the Thunderstore namespace of the one package in the game's community index with this name and
	// version; ok is false when none or several match. Nil means no index.
	Publisher func(game, name, version string) (namespace string, ok bool)
	// PackageLooks is the icon and category of each named Thunderstore package (Namespace-Name) the game's cached
	// index holds, keyed by the lower-case name, read without the network. Nil means no index.
	PackageLooks func(game string, names []string) map[string]thunderstore.Look
	// NexusLooks asks Nexus for the pictures of many mod pages in one batch.
	NexusLooks func(game string, ids []int) map[int]NexusLook
	// DevCategories is the site categories (names, in the project's order) of the Develop project that builds into
	// folder; nil when no project does or the hook is unset.
	DevCategories func(game, folder string) []string
	// SourceFacts is the cached facts of one source kind on each of its installed packages (their refs, see factRef, to
	// the installed version), read without the network. Nil means no caches.
	SourceFacts func(game, kind string, installed map[string]string) map[string]source.Facts
	// ShortcutRenamed updates an existing launcher after a profile is renamed; nil means nothing.
	ShortcutRenamed func(game, id, profileName, gameName string) error
	// ShortcutRemoved removes launchers after a profile is deleted; nil means nothing.
	ShortcutRemoved func(game, id string) error
	// Running reports whether the game is running this profile; nil means never.
	Running func(game, id string) bool
	// GameRunning reports whether the game process is up at all, however it was started; nil means never.
	GameRunning func(game string) bool
	// GameModsProgress is told before each folder an import or move copies; nil means nobody listens.
	GameModsProgress func(GameModsProgress)
	// NewModsEnabled reports whether newly installed entries start enabled; nil means enabled.
	NewModsEnabled func() bool
	// OldFilesMode returns the game's oldFilesOnUpdate setting; nil means ask.
	OldFilesMode func(game string) string
	// UnknownLayoutMode returns the game's unknownLayout setting; nil means place as packed.
	UnknownLayoutMode func(game string) string
	// REDmodReady reports whether the profile's game install has the REDmod DLC; nil means it does.
	REDmodReady func(game, id string) bool
	layoutOK    layoutAllowed
	historyKind string
	// historyNote words the pending event when the change itself does not say what it was.
	historyNote HistoryEvent
	// historyConfigs are the entries whose config.json the pending event's change rewrote.
	historyConfigs  []string
	historyQuietIDs map[string]int
	historyBatches  map[string]historyBatch
	changesCache    map[string]changesSinceCache
}

func (s *Store) historyKeep() int {
	if s.settings != nil {
		if n := s.settings.Get().HistoryEventsKept; n > 0 {
			return n
		}
	}
	return maxHistory
}

// RunningError is returned by operations that would change the mods/ folder of a profile its game is running.
type RunningError struct{ Game string }

func (e *RunningError) Error() string {
	name := e.Game
	if g := game.Find(e.Game); g != nil {
		name = g.Name()
	}
	return name + " is running this profile: stop the game first"
}

// unlocked returns a *RunningError while the game is running the profile.
func (s *Store) unlocked(game, id string) error {
	if s.Running != nil && s.Running(game, id) {
		return &RunningError{Game: game}
	}
	return nil
}

// lockUnlocked takes s.mu and refuses a profile the game is running; on success the caller unlocks s.mu.
func (s *Store) lockUnlocked(game, id string) error {
	s.mu.Lock()
	if err := s.unlocked(game, id); err != nil {
		s.mu.Unlock()
		return err
	}
	return nil
}

// AnyRunning reports whether the game is running any of its profiles.
func (s *Store) AnyRunning(game string) bool {
	all, err := s.listOK(game)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(all, func(p Profile) bool { return s.unlocked(game, p.ID) != nil })
}

// HasStoreItem reports whether the mod store holds key for the game, as a source delivered it: bytes only a backup
// vouched for do not count.
func (s *Store) HasStoreItem(game, key string) bool {
	_, err := s.items.Path(game, key)
	return err == nil && !s.items.Unverified(game, key)
}

// ModsDir returns the absolute path of the profile's mods/ folder, the one passed to the game as its mods path.
func (s *Store) ModsDir(game, id string) (string, error) {
	dir, err := s.profileDir(game, id)
	if err != nil {
		return "", err
	}
	return filepath.Abs(datadir.ModsDirOf(dir))
}

// InMods runs fn on the profile and its absolute mods/ folder under the store's lock, so files fn writes there cannot
// race a mod being switched on or off, updated or removed.
func (s *Store) InMods(game, id string, fn func(p Profile, modsDir string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.read(game, id)
	if err != nil {
		return err
	}
	modsDir, err := s.ModsDir(game, id)
	if err != nil {
		return err
	}
	return fn(p, modsDir)
}

// Open returns a store rooted at <datadir>/profiles, with deleted profiles in <datadir>/trash.
func Open(items *store.Store) (*Store, error) {
	dir, err := datadir.Dir()
	if err != nil {
		return nil, err
	}
	return OpenIn(dir, items), nil
}

// OpenIn is Open for the data folder dir.
func OpenIn(dir string, items *store.Store) *Store {
	return &Store{
		root: filepath.Join(dir, "profiles"), trash: filepath.Join(dir, "trash"), dataDir: dir, items: items,
		historyQuietIDs: map[string]int{}, historyBatches: map[string]historyBatch{},
	}
}

// CleanName trims the name of a profile or template (what), refusing an empty or overlong one, or one with a control
// character: the name becomes a Steam shortcut title, and Steam's binary shortcut file ends a string at a NUL.
func CleanName(what, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New(what + " name is empty")
	}
	if utf8.RuneCountInString(name) > maxName {
		return "", fmt.Errorf("%s name is longer than %d characters", what, maxName)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New(what + " name has a control character")
	}
	return name, nil
}

// Names lists the profiles' names, for UniqueName.
func Names(all []Profile) []string {
	out := make([]string, 0, len(all))
	for _, p := range all {
		out = append(out, p.Name)
	}
	return out
}

// UniqueName returns name when no taken name equals it (ignoring case), else "name (2)", "name (3)" and so on with the
// first number that is free. A long name is cut so the result still fits maxName.
func UniqueName(taken []string, name string) string {
	name = strings.TrimSpace(name)
	used := func(n string) bool {
		return slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(strings.TrimSpace(t), n) })
	}
	if !used(name) {
		return name
	}
	for n := 2; ; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		runes := []rune(name)
		candidate := string(runes[:min(len(runes), maxName-len(suffix))]) + suffix
		if !used(candidate) {
			return candidate
		}
	}
}

func (s *Store) gameDir(id string) (string, error) {
	if !game.Valid(id) {
		return "", fmt.Errorf("unknown game %q", id)
	}
	return filepath.Join(s.root, id), nil
}

func (s *Store) profileDir(game, id string) (string, error) {
	dir, err := s.gameDir(game)
	if err != nil {
		return "", err
	}
	if !idPattern.MatchString(id) && !scratchPattern.MatchString(id) {
		return "", usererr.Wrap(usererr.Invalid, fmt.Errorf("invalid profile id %q", id))
	}
	return filepath.Join(dir, id), nil
}

// List returns the game's profiles ordered by their order field.
func (s *Store) List(game string) ([]Profile, error) {
	dir, err := s.gameDir(game)
	if err != nil {
		return nil, err
	}
	dirs, found, err := safefs.ReadDirIfExists(dir)
	if err != nil {
		return nil, err
	}
	if !found {
		return []Profile{}, nil
	}
	out := []Profile{}
	for _, d := range dirs {
		if isNameSidecar(d.Name()) {
			continue
		}
		if idPattern.MatchString(d.Name()) && isBrokenLink(filepath.Join(dir, d.Name()), d) {
			out = append(out, s.missingRow(game, d.Name()))
			continue
		}
		if !idPattern.MatchString(d.Name()) || !isProfileDir(filepath.Join(dir, d.Name()), d) {
			continue
		}
		p, err := s.read(game, d.Name())
		if err != nil {
			row := Profile{ID: d.Name(), Error: usererr.Wrap(usererr.Damaged, err).Error()}
			if _, ok := latestSnapshotAt(filepath.Join(dir, d.Name())); !ok {
				row.RepairError = errNoSnapshot.Error()
			}
			out = append(out, row)
			continue
		}
		if p.Folder != "" {
			keepNameSidecar(filepath.Join(dir, d.Name()), d.Name(), p.Name)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Profile) int {
		if a.Order != b.Order {
			return a.Order - b.Order
		}
		return a.Created.Compare(b.Created)
	})
	return out, nil
}

// ProfileCounts is how many profiles each game has, from the folders alone: no profile.json is read, and a damaged
// profile counts as the one it is.
func (s *Store) ProfileCounts() (map[string]int, error) {
	games, found, err := safefs.ReadDirIfExists(s.root)
	if err != nil {
		return nil, err
	}
	if !found {
		return map[string]int{}, nil
	}
	out := map[string]int{}
	for _, g := range games {
		dir, err := s.gameDir(g.Name())
		if err != nil {
			continue
		}
		dirs, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, d := range dirs {
			if isNameSidecar(d.Name()) {
				continue
			}
			if idPattern.MatchString(d.Name()) && (isProfileDir(filepath.Join(dir, d.Name()), d) || isBrokenLink(filepath.Join(dir, d.Name()), d)) {
				out[g.Name()]++
			}
		}
	}
	return out, nil
}

func usable(p Profile) bool { return p.Error == "" && !p.Missing }

func skipDamaged(all []Profile) []Profile {
	out := make([]Profile, 0, len(all))
	for _, p := range all {
		if usable(p) {
			out = append(out, p)
		}
	}
	return out
}

func (s *Store) listOK(game string) ([]Profile, error) {
	all, err := s.List(game)
	if err != nil {
		return nil, err
	}
	return skipDamaged(all), nil
}

// ListDamaged returns profiles that need the player: profile.json could not be read, or the folder is missing.
func (s *Store) ListDamaged(game string) ([]Profile, error) {
	all, err := s.List(game)
	if err != nil {
		return nil, err
	}
	out := []Profile{}
	for _, p := range all {
		if !usable(p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// Get returns one profile, read without listing the game's others: a missing one is a usererr NotFound and an
// unreadable one a usererr Damaged.
func (s *Store) Get(game, id string) (Profile, error) {
	p, err := s.read(game, id)
	if errors.Is(err, os.ErrNotExist) {
		return Profile{}, usererr.Wrap(usererr.NotFound, fmt.Errorf("profile %q not found", id))
	}
	return p, err
}

func (s *Store) read(game, id string) (Profile, error) {
	p, _, err := s.readDir(game, id)
	return p, err
}

// readDir is read that also returns the profile's folder.
func (s *Store) readDir(game, id string) (Profile, string, error) {
	dir, err := s.profileDir(game, id)
	if err != nil {
		return Profile{}, "", err
	}
	if err := s.refuseMissing(game, id, dir); err != nil {
		return Profile{}, "", err
	}
	p, err := readAt(dir, id)
	p.Folder = folderOf(dir)
	return p, dir, err
}

// oneLine strips line breaks from a value that came from outside, so a log line cannot be forged from it.
func oneLine(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}

func readAt(dir, id string) (Profile, error) {
	path := filepath.Join(dir, fileName)
	fi, statErr := safefs.Stat(path)
	if statErr == nil {
		if p, ok := cachedProfile(path, fi); ok {
			return p, nil
		}
	}
	b, err := safefs.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Profile{}, usererr.Wrap(usererr.NotFound, err)
		}
		return Profile{}, err
	}
	var p Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return Profile{}, usererr.Wrap(usererr.Damaged, fmt.Errorf("read profile %s: %w", id, err))
	}
	if p.Entries == nil {
		p.Entries = []Entry{}
	}
	p.Entries = slices.DeleteFunc(p.Entries, func(e Entry) bool {
		if !e.namesLocal() {
			slog.Info("profile: dropped entry, whose key or item leaves the mods folder", "profile", oneLine(id), "entry", strconv.Quote(e.Key))
			return true
		}
		return false
	})
	for i := range p.Entries {
		if p.Entries[i].Mods == nil {
			p.Entries[i].Mods = []Component{}
		}
		if p.Entries[i].Disabled == nil {
			p.Entries[i].Disabled = []mod.ID{}
		}
	}
	sanitizeAppearance(&p)
	foldDescription(b, &p)
	adoptProfileLoadAfter(b, &p, datadir.ModsDirOf(dir))
	if statErr == nil {
		rememberProfile(path, fi, p)
	}
	return p, nil
}

// Create adds a profile holding only the bundled mods, if any are installed, after the existing ones.
func (s *Store) Create(game, name string) (Profile, error) { return s.CreateIn(game, name, "") }

// CreateIn is Create that keeps the new profile in <parent>/<game>-<id> when parent is not empty.
func (s *Store) CreateIn(game, name, parent string) (Profile, error) {
	p, err := s.createBundled(game, name, parent)
	if err == nil && s.Created != nil {
		s.Created(game)
	}
	if err == nil {
		s.listChanged(game)
	}
	return p, err
}

func (s *Store) listChanged(game string) {
	if s.ListChanged != nil {
		s.ListChanged(game)
	}
}

func (s *Store) createBundled(game, name, parent string) (Profile, error) {
	p, err := s.create(game, name, parent)
	if err != nil || s.Bundled == nil {
		return p, err
	}
	for _, b := range s.Bundled(game) {
		_, err := s.AddEntry(game, p.ID, b.Key, b.Source)
		dup, isDup := errors.AsType[*DuplicateError](err)
		if errors.Is(err, store.ErrNotFound) || isDup && dup.Key == b.Key {
			// Collected while no profile used it, the next sync adds it again; or a sync running alongside added it
			// to the new profile between its creation and this.
			continue
		}
		if err != nil {
			dir, _ := s.profileDir(game, p.ID)
			return Profile{}, errors.Join(err, removeProfileDir(dir))
		}
	}
	return s.Get(game, p.ID)
}

func (s *Store) create(game, name, parent string) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, err := CleanName("profile", name)
	if err != nil {
		return Profile{}, err
	}
	existing, err := s.listOK(game)
	if err != nil {
		return Profile{}, err
	}
	id := ids.New()
	dir, err := s.profileDir(game, id)
	if err != nil {
		return Profile{}, err
	}
	if parent != "" {
		if err := s.createLinked(game, id, parent, dir); err != nil {
			return Profile{}, err
		}
	} else if err := os.MkdirAll(datadir.ModsDirOf(dir), 0o700); err != nil {
		return Profile{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	p := Profile{ID: id, Name: name, Order: len(existing), Created: now, Updated: now, Entries: []Entry{}, IntentSince: now}
	if info, ok := components.Game(game); ok {
		p.SeparateSaves = info.NewProfileSeparateSaves
	}
	if len(existing) > 0 {
		p.Order = existing[len(existing)-1].Order + 1
	}
	if err := writeProfile(dir, p); err != nil {
		return Profile{}, errors.Join(err, removeProfileDir(dir))
	}
	p.Folder = folderOf(dir)
	if p.Folder != "" {
		_ = writeNameSidecar(dir, id, p.Name)
	}
	return p, nil
}

// Rename changes a profile's name and touches its updated time.
func (s *Store) Rename(gameID, id, name string) (Profile, error) {
	name, err := CleanName("profile", name)
	if err != nil {
		return Profile{}, err
	}
	p, err := s.update(gameID, id, func(p *Profile, _ string) error {
		p.Name = name
		return nil
	})
	if err == nil {
		if p.Folder != "" {
			if home, derr := s.profileDir(gameID, id); derr == nil {
				_ = writeNameSidecar(home, id, p.Name)
			}
		}
		s.listChanged(gameID)
	}
	if err != nil || s.ShortcutRenamed == nil {
		return p, err
	}
	gameName := gameID
	if g := game.Find(gameID); g != nil {
		gameName = g.Name()
	}
	// The rename has happened; a shortcut keeping the old name is logged, not a failed rename.
	if err := s.ShortcutRenamed(gameID, id, p.Name, gameName); err != nil {
		slog.Warn("profile: rename its shortcuts", "game", gameID, "game", id, "err", err)
	}
	return p, nil
}

// MaxNotes caps a profile's notes, in characters.
const MaxNotes = 20000

// SetNotes replaces the profile's notes. Notes never touch mods/, so a running game does not block it.
func (s *Store) SetNotes(game, id, notes string) (Profile, error) {
	if n := utf8.RuneCountInString(notes); n > MaxNotes {
		return Profile{}, fmt.Errorf("notes are too long: %d characters, the limit is %d", n, MaxNotes)
	}
	return s.update(game, id, func(p *Profile, _ string) error {
		p.Notes = notes
		return nil
	})
}

// SetSkipPlayCheck records whether the pre-Play problems dialog is skipped for this profile.
func (s *Store) SetSkipPlayCheck(game, id string, on bool) (Profile, error) {
	return s.SetOverride(game, id, overrideSkipPlayCheck, strconv.FormatBool(on))
}

// update reads the profile under the lock, applies fn (given the profile folder), then writes it with a new updated time.
func (s *Store) update(game, id string, fn func(p *Profile, dir string) error) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateLocked(game, id, fn)
}

func (s *Store) updateLocked(game, id string, fn func(p *Profile, dir string) error) (Profile, error) {
	return s.updateLockedCommit(game, id, fn, nil)
}

// updateLockedCommit is updateLocked that runs commit once profile.json is written: the step that makes a change fn
// staged on disk final.
func (s *Store) updateLockedCommit(game, id string, fn func(p *Profile, dir string) error, commit func()) (Profile, error) {
	p, dir, err := s.readDir(game, id)
	if err != nil {
		return Profile{}, err
	}
	before := cloneEntries(p.Entries)
	stateBefore := stateOf(p)
	if p.IntentSince.IsZero() {
		p.IntentSince = time.Now().UTC()
	}
	s.removed = nil
	if err := fn(&p, dir); err != nil {
		s.putBackRemoved()
		s.historyKind, s.historyNote, s.historyConfigs = "", HistoryEvent{}, nil
		return Profile{}, err
	}
	p.Updated = time.Now().UTC().Truncate(time.Second)
	if err := writeProfile(dir, p); err != nil {
		s.historyKind, s.historyNote, s.historyConfigs = "", HistoryEvent{}, nil
		s.putBackRemoved()
		restoreModsOld(dir)
		return Profile{}, err
	}
	if commit != nil {
		commit()
	}
	for _, w := range s.removed {
		w.commit()
	}
	s.removed = nil
	_ = safefs.RemoveAll(datadir.ModsDirOf(dir) + ".old")
	kind, note, configs := s.historyKind, s.historyNote, s.historyConfigs
	s.historyKind, s.historyNote, s.historyConfigs = "", HistoryEvent{}, nil
	if s.historyQuietIDs[id] == 0 {
		key := historyBatchKey(game, id)
		if batch, ok := s.historyBatches[key]; ok {
			if err := s.recordHistoryBatch(dir, &batch, p.Entries); err != nil {
				slog.Warn("profile: record history", "game", game, "game", id, "err", err)
			}
			s.historyBatches[key] = batch
			p.LastChange = batch.EventID
		} else if evID, err := recordHistory(dir, before, p.Entries, stateChange(stateBefore, stateOf(p)), kind, note, configs, s.historyKeep()); err != nil {
			slog.Warn("profile: record history", "game", game, "game", id, "err", err)
		} else {
			p.LastChange = evID
		}
	}
	return p, nil
}

// SourceOf is the source a profile of game recorded for store key, current or rolled-back, or zero when no profile
// holds key.
func (s *Store) SourceOf(game, key string) Source {
	return s.SourcesOf(game)[key]
}

// SourcesOf maps every store key the game's profiles hold, current or rolled-back, to the source recorded for it,
// reading each profile once. A key two profiles hold keeps the first profile's source.
func (s *Store) SourcesOf(game string) map[string]Source {
	out := map[string]Source{}
	all, err := s.listOK(game)
	if err != nil {
		return out
	}
	for _, p := range all {
		for _, e := range p.Entries {
			if _, ok := out[e.StoreKey()]; !ok {
				out[e.StoreKey()] = e.Source
			}
			if e.PreviousKey != "" && e.PreviousSource != nil {
				if _, ok := out[e.PreviousKey]; !ok {
					out[e.PreviousKey] = *e.PreviousSource
				}
			}
		}
	}
	return out
}

// WithoutDev is the profile minus its dev helpers (Entry.DevOnly): what leaves this computer in a share, an export or
// a LAN send.
func (p Profile) WithoutDev() Profile {
	if !slices.ContainsFunc(p.Entries, func(e Entry) bool { return e.DevOnly }) {
		return p
	}
	p.Entries = slices.DeleteFunc(slices.Clone(p.Entries), func(e Entry) bool { return e.DevOnly })
	return p
}

// isLocalRel reports a slash path that stays below the folder it is joined to: a clean relative path with no backslash,
// which Windows reads as a separator where filepath.IsLocal reads it as one more character of a name.
func isLocalRel(rel string) bool {
	return filepath.IsLocal(filepath.FromSlash(rel)) && !strings.Contains(rel, `\`)
}

// localName reports a name that stays below the folder it is joined to; "" is allowed for the optional fields.
func localName(name string) bool {
	return name == "" || isLocalRel(name)
}

// namesLocal reports an entry whose key and the other names Mortar joins to a folder cannot leave it. Key is also a
// folder name, so it must be set.
func (e Entry) namesLocal() bool {
	return e.Key != "" && localName(e.Key) && localName(e.Item) && localName(e.PreviousKey) && localName(e.OverlayOf)
}
