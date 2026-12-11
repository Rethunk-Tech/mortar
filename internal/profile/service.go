package profile

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/ids"
	"github.com/Rethunk-Tech/mortar/internal/mod"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

// Service exposes the store to the frontend.
type Service struct {
	store    *Store
	home     string
	settings *settings.Store
	// Version is Mortar's version written into exported zips.
	Version              string
	QueueProfileDeleted  func(game, id string)
	QueueProfileRestored func(game, id string)
	// HealthKeep is the store keep set the cleanup flow uses, so a health check calls unused exactly what it would.
	HealthKeep func() (map[string][]string, error)
	// HealthJournals lists the game's launch journals a crash left behind, and HealthRecover finishes them.
	HealthJournals func(game string) []string
	HealthRecover  func(game string) error
	// HealthShared lists the files a launch left in the game's shared folder that the player should hear about.
	HealthShared func(game string) []SharedFile
	// Emit sends HealthEvent after each check and GameModsProgressEvent while mods are copied in.
	Emit      func(name string, data any)
	healthMu  sync.Mutex
	healthDue map[string]bool
}

// ShareFacts is Store.ShareFacts.
func (s *Service) ShareFacts(game string, p Profile) ShareFacts { return s.store.ShareFacts(game, p) }

func NewService(store *Store, home string, settings *settings.Store) *Service {
	// Without settings NewModsEnabled stays nil, which starts new mods enabled.
	if settings != nil {
		store.NewModsEnabled = func() bool { return settings.Get().NewModsEnabled() }
		store.OldFilesMode = func(game string) string { return settings.Get().GamePrefs(game).OldFilesOnUpdate }
		store.UnknownLayoutMode = func(game string) string { return settings.Get().GamePrefs(game).UnknownLayout }
		store.TrayFolder = func(id, role string) (string, error) { return game.PathFor(home, settings.Get(), id, "", role) }
	}
	store.home, store.settings = home, settings
	svc := &Service{store: store, home: home, settings: settings}
	store.GameModsProgress = func(p GameModsProgress) {
		if svc.Emit != nil {
			svc.Emit(GameModsProgressEvent, p)
		}
	}
	return svc
}

// errNoManifestMods is the refusal for a game whose loader reads no manifest mods from a folder of the install, so
// the install has no Mods folder to import from, compare with a profile or watch.
var errNoManifestMods = errors.New("this game's loader reads no mods from a Mods folder in the game folder")

// gameModsDir is the install folder the game's loader reads manifest mods from (SMAPI's Mods).
func (s *Service) gameModsDir(id string) (string, error) {
	rel, ok := game.ManifestModsFolder(id)
	if !ok {
		return "", errNoManifestMods
	}
	dir, err := game.InstallDir(s.home, s.settings.Get(), id)
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", fmt.Errorf("%s is not installed", id)
	}
	return filepath.Join(dir, rel), nil
}

// errModsFolderIsInstall is the refusal for a folder game whose mods are laid out as packed from the install folder
// itself (The Witcher 3's `mods`, `dlc` and `bin` sit beside the game's own files): the install is no Mods folder to
// import from or to move out of.
var errModsFolderIsInstall = errors.New("this game's mods share the game folder with its own files, so there is no mods folder to import from")

// importModsDir is the folder the game reads mods from, which Import from the game's Mods folder copies: the
// install's Mods, or for a game that names one (a folder game) its own mods folder, which may be outside the install.
func (s *Service) importModsDir(id string) (string, error) {
	if _, loose := looseModKinds(id); loose {
		dir, err := game.PathFor(s.home, s.settings.Get(), id, "", "mods")
		if err != nil {
			return "", err
		}
		if install, err := game.InstallDir(s.home, s.settings.Get(), id); err == nil && install != "" && safefs.SamePath(dir, install) {
			return "", errModsFolderIsInstall
		}
		return dir, nil
	}
	return s.gameModsDir(id)
}

// ImportsModsFolder is whether Import from the game's Mods folder applies to the game: its loader reads manifest mods
// from a folder of the install, or it is a folder game with a mods folder of its own.
func (s *Service) ImportsModsFolder(gameID string) bool {
	_, loose := looseModKinds(gameID)
	_, manifest := game.ManifestModsFolder(gameID)
	return loose || manifest
}

// PreviewGameMods lists mods in the game's Mods folder that ImportGameMods would copy.
func (s *Service) PreviewGameMods(ctx context.Context, gameID string) (GameModsPreview, error) {
	return withKnownBroken(ctx, gameID)(s.previewGameMods(gameID))
}

func (s *Service) previewGameMods(gameID string) (GameModsPreview, error) {
	dir, err := s.importModsDir(gameID)
	if errors.Is(err, errModsFolderIsInstall) || errors.Is(err, errNoManifestMods) {
		return GameModsPreview{Mods: []GameModPreview{}}, nil
	}
	if err != nil {
		return GameModsPreview{}, err
	}
	return s.store.PreviewGameMods(gameID, dir)
}

// ImportGameMods copies the game's Mods folder into a new profile; move also takes the mods out of that folder,
// for a game whose preview says it can.
func (s *Service) ImportGameMods(ctx context.Context, gameID string, move bool) (GameModsResult, error) {
	dir, err := s.importModsDir(gameID)
	if err != nil {
		return GameModsResult{}, err
	}
	return s.store.ImportGameMods(ctx, gameID, dir, move)
}

func (s *Service) List(game string) ([]Profile, error) { return s.store.List(game) }

// Get returns one profile; see Store.Get.
//
//wails:ignore
func (s *Service) Get(game, id string) (Profile, error) { return s.store.Get(game, id) }

// ProfileCounts is how many profiles each game has.
func (s *Service) ProfileCounts() (map[string]int, error) { return s.store.ProfileCounts() }

func (s *Service) ListDamaged(game string) ([]Profile, error) { return s.store.ListDamaged(game) }

// Repair rebuilds a damaged profile.json from its latest history snapshot.
func (s *Service) Repair(game, id string) (Profile, error) { return s.store.Repair(game, id) }

// UndoRepair restores the aside damaged profile.json.
func (s *Service) UndoRepair(game, id string) error { return s.store.UndoRepair(game, id) }

// OpenFolder shows the profile's folder in the system file manager.
func (s *Service) OpenFolder(game, id string) error {
	dir, err := s.store.profileDir(game, id)
	if err != nil {
		return err
	}
	return datadir.Open(dir)
}

// History lists this profile's mod-set changes, newest first.
func (s *Service) History(game, id string) ([]HistoryEvent, error) {
	return s.store.History(game, id)
}

// Baseline returns the history event for the profile as it stands, recording one when there is none to revert to.
func (s *Service) Baseline(game, id string) (string, error) {
	return s.store.Baseline(game, id)
}

// UpdateBatch is the restore point taken before a batch of updates and the history batch id they share, so the batch
// lands as one history event and Undo all reverts to Before.
type UpdateBatch struct {
	Before string `json:"before"`
	Batch  string `json:"batch"`
}

// BeginUpdateBatch takes the restore point Update all reverts to and names the batch its queue items carry.
func (s *Service) BeginUpdateBatch(game, id string) (UpdateBatch, error) {
	before, err := s.store.Baseline(game, id)
	return UpdateBatch{Before: before, Batch: ids.New()}, err
}

// HealthHistory lists problem-check snapshots for this profile, oldest first.
func (s *Service) HealthHistory(game, id string) ([]HealthPoint, error) {
	return s.store.HealthHistory(game, id)
}

// RecentHistory lists the newest change events across this game's usable, non-hidden profiles.
func (s *Service) RecentHistory(game string) ([]RecentEvent, error) {
	return s.store.RecentHistory(game)
}

// Snapshot returns the entries for a history snapshot or event.
func (s *Service) Snapshot(game, id, snapshotID string) ([]Entry, error) {
	return s.store.Snapshot(game, id, snapshotID)
}

// Revert restores the profile's entries to the snapshot stored with eventID.
func (s *Service) Revert(game, id, eventID string) (Profile, error) {
	return s.synced(game, id)(s.store.Revert(game, id, eventID))
}

// synced wraps a change's result: when it succeeded, the profile's files are laid out again in the background.
func (s *Service) synced(game, id string) func(Profile, error) (Profile, error) {
	return func(p Profile, err error) (Profile, error) {
		if err == nil {
			s.store.syncDropped(game, id)
		}
		return p, err
	}
}

// ProfilesWithMod lists the profiles of game whose profile.json names uniqueID.
func (s *Service) ProfilesWithMod(game string, uniqueID mod.ID) ([]ModInProfile, error) {
	return s.store.ProfilesWithMod(game, uniqueID)
}

// ModsByAuthor lists mods whose manifest Author field includes author in any profile of game.
//
//wails:ignore
func (s *Service) ModsByAuthor(game, author string) ([]AuthorMod, error) {
	return s.store.ModsByAuthor(game, author)
}

// ModFacts is Store.ModFacts: the ids, kind and source figures of each mod of a profile, keyed by the mod's id.
func (s *Service) ModFacts(game, id string) (map[string]ModFact, error) {
	return s.store.ModFacts(game, id)
}

func (s *Service) Create(game, name string) (Profile, error) { return s.store.Create(game, name) }

// CreateIn is Create for a profile kept in a folder of its own under parent.
func (s *Service) CreateIn(game, name, parent string) (Profile, error) {
	return s.store.CreateIn(game, name, parent)
}

// LocateFolder repoints a missing profile at folder, which must hold that profile's own profile.json.
func (s *Service) LocateFolder(game, id, folder string) (Profile, error) {
	return s.store.LocateFolder(game, id, folder)
}

// ForgetFolder drops a missing profile; the folder it pointed to is left alone.
func (s *Service) ForgetFolder(game, id string) error { return s.store.ForgetFolder(game, id) }

func (s *Service) Rename(game, id, name string) (Profile, error) {
	return s.store.Rename(game, id, name)
}

func (s *Service) SetNotes(game, id, notes string) (Profile, error) {
	return s.store.SetNotes(game, id, notes)
}

// SetOverride sets one profile override of a game setting; "default" removes it so the game value applies.
//
//wails:ignore
func (s *Service) SetOverride(game, id, key, value string) (Profile, error) {
	return s.store.SetOverride(game, id, key, value)
}

func (s *Service) SetOverrides(game, id string, overrides map[string]string) (Profile, error) {
	return s.store.SetOverrides(game, id, overrides)
}

func (s *Service) SetSkipPlayCheck(game, id string, on bool) (Profile, error) {
	return s.store.SetSkipPlayCheck(game, id, on)
}

// SetAppearance replaces a profile's colour and icon.
func (s *Service) SetAppearance(game, id, color, icon string) (Profile, error) {
	return s.store.SetAppearance(game, id, color, icon)
}

// SetInstall pins a profile to one of the game's installs; an empty id unpins it.
func (s *Service) SetInstall(game, id, install string) (Profile, error) {
	return s.store.SetInstall(game, id, install)
}

// SetSeparateSaves makes the profile keep its own saves (copying the shared ones in when copyCurrent) or go back to
// the game's shared saves.
func (s *Service) SetSeparateSaves(game, id string, on, copyCurrent bool) (Profile, error) {
	return s.store.SetSeparateSaves(game, id, on, copyCurrent)
}

// HasServer reports whether the game's profiles can run its dedicated server.
func (s *Service) HasServer(game string) bool { return HasServer(game) }

// SetServerMode makes the profile run the game's dedicated server instead of the client, or the client again.
func (s *Service) SetServerMode(game, id string, on bool) (Profile, error) {
	if on && !HasServer(game) {
		return Profile{}, usererr.Wrap(usererr.Invalid, fmt.Errorf("%s has no dedicated server", game))
	}
	return s.store.SetServerMode(game, id, on)
}

// MakeServer copies the profile, mods and mod config included, into a new profile that runs the dedicated server.
func (s *Service) MakeServer(game, id string) (Profile, error) { return s.store.MakeServer(game, id) }

// SetLoader makes the profile run the game's loader with this id; "" is the primary loader.
func (s *Service) SetLoader(game, id, loaderID string) (Profile, error) {
	return s.store.SetLoader(game, id, loaderID)
}

// SetTestCopies remembers how many copies the profile's Test starts; 0 forgets the choice.
func (s *Service) SetTestCopies(game, id string, n int) (Profile, error) {
	return s.store.SetTestCopies(game, id, n)
}

// SetModOrder remembers the order the Mods tab shows entries in under its Manual sort.
func (s *Service) SetModOrder(game, id string, keys []string) (Profile, error) {
	return s.store.SetModOrder(game, id, keys)
}

// SetLaunchOptions replaces a profile's extra SMAPI arguments.
func (s *Service) SetLaunchOptions(game, id, options string) (Profile, error) {
	return s.store.SetLaunchOptions(game, id, options)
}

// SetLaunchSettings replaces a profile's direct-launch prefix and environment.
func (s *Service) SetLaunchSettings(game, id, prefix, env string) (Profile, error) {
	return s.store.SetLaunchSettings(game, id, prefix, env)
}

// SetLaunchPresets replaces a profile's named launch presets and its default.
func (s *Service) SetLaunchPresets(game, id string, presets []LaunchPreset, defaultID string) (Profile, error) {
	return s.store.SetLaunchPresets(game, id, presets, defaultID)
}

// AddLaunchPreset appends a copy of preset to the profile's launch presets.
func (s *Service) AddLaunchPreset(game, id string, preset LaunchPreset) (Profile, error) {
	return s.store.AddLaunchPreset(game, id, preset)
}

// SetDefaultLaunchPreset marks the preset Play uses; empty selects the profile's own settings.
func (s *Service) SetDefaultLaunchPreset(game, id, presetID string) (Profile, error) {
	return s.store.SetDefaultLaunchPreset(game, id, presetID)
}

// AddEntry copies the store item key into the profile.
//
//wails:ignore
func (s *Service) AddEntry(game, id, key string, source Source) (Profile, error) {
	return s.store.AddEntry(game, id, key, source)
}

// FomodPreview is the FOMOD wizard for a store item, given the choices so far.
func (s *Service) FomodPreview(game, id, key string, choices map[string]map[string][]string) (FomodAsk, error) {
	return s.store.FomodPreview(game, id, key, choices)
}

// FomodImage reads a file from the store item for the wizard; paths outside it are refused.
func (s *Service) FomodImage(game, key, rel string) ([]byte, error) {
	return s.store.FomodImage(game, key, rel)
}

// InstallFomod copies the store item into the profile using the chosen FOMOD plugins.
func (s *Service) InstallFomod(game, id, key string, source Source, choices map[string]map[string][]string) (InstallResult, error) {
	return s.store.InstallFomod(game, id, key, source, choices)
}

// InstallArchive unpacks the archive at path into the store and adds it to the profile.
func (s *Service) InstallArchive(ctx context.Context, game, id, path string) (InstallResult, error) {
	return s.store.InstallArchive(ctx, game, id, path)
}

func (s *Service) RemoveEntry(game, id, key string) (Profile, error) {
	return s.store.RemoveEntry(game, id, key)
}

// SplitExtra turns an extra file of an entry into its own profile entry.
func (s *Service) SplitExtra(game, id, entryKey, extraKey string) (Profile, error) {
	return s.store.SplitExtra(game, id, entryKey, extraKey)
}

// CombineEntries attaches otherKey as an extra file of targetKey when both are from the same Nexus page.
func (s *Service) CombineEntries(game, id, targetKey, otherKey string) (Profile, error) {
	return s.store.CombineEntries(game, id, targetKey, otherKey)
}

func (s *Service) RemoveEntries(game, id string, keys []string) (Profile, error) {
	return s.store.RemoveEntries(game, id, keys)
}

// RestoreEntries puts removed store items back into the profile with their previous entry fields.
func (s *Service) RestoreEntries(game, id string, entries []Entry) (Profile, error) {
	return s.store.RestoreEntries(game, id, entries)
}

// SetModEnabled switches a mod of the entry key on or off.
func (s *Service) SetModEnabled(game, id, key string, uniqueID mod.ID, enabled bool) (EnableResult, error) {
	p, also, err := s.store.enableMod(game, id, key, uniqueID, enabled)
	if err == nil {
		s.store.syncDropped(game, id)
	}
	return EnableResult{Profile: p, AlsoEnabled: also}, err
}

func (s *Service) SetModsEnabled(game, id string, mods []EnableRef, enabled bool) (EnableResult, error) {
	p, also, err := s.store.enableMods(game, id, mods, enabled)
	if err == nil {
		s.store.syncDropped(game, id)
	}
	return EnableResult{Profile: p, AlsoEnabled: also}, err
}

// SetCover copies the image at path into the profile as its hero cover.
func (s *Service) SetCover(game, id, path string) (Profile, error) {
	return s.store.SetCover(game, id, path)
}

// ClearCover goes back to the automatic cover.
func (s *Service) ClearCover(game, id string) (Profile, error) { return s.store.ClearCover(game, id) }

// Covers lists the hero images to try, in order.
func (s *Service) Covers(game, id string) ([]string, error) { return s.store.Covers(game, id) }

func (s *Service) Duplicate(game, id string) (Profile, error) { return s.store.Duplicate(game, id) }

// CopyMods copies selected mods from one profile into another from the store, with no download.
func (s *Service) CopyMods(game, fromID, toID string, uniqueIDs []mod.ID) (Profile, error) {
	return s.store.CopyMods(game, fromID, toID, uniqueIDs)
}

// NeedsToCopy is what copying the mods ids from fromID would bring into any of the profiles toIDs with them: the
// mods they require that a profile lacks at an accepted version, each named once.
func (s *Service) NeedsToCopy(game, fromID string, toIDs []string, ids []mod.ID) ([]DiffSide, error) {
	out := []DiffSide{}
	for _, to := range toIDs {
		needs, err := s.store.NeedsToCopy(game, fromID, to, ids)
		if err != nil {
			return nil, err
		}
		for _, n := range needs {
			if !slices.ContainsFunc(out, func(x DiffSide) bool { return mod.Equal(x.ID, n.ID) }) {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// CopyModsWithNeeds copies the mods into toID along with what they require that toID lacks.
func (s *Service) CopyModsWithNeeds(game, fromID, toID string, ids []mod.ID) (Profile, error) {
	return s.store.CopyModsWithNeeds(game, fromID, toID, ids)
}

// MergePreview is what MergeInto(game, fromID, toID, ...) would add, update and keep.
func (s *Service) MergePreview(game, fromID, toID string) (MergePreview, error) {
	return s.store.MergePreview(game, fromID, toID)
}

// MergeInto merges fromID into toID as one undoable history event; see Store.MergeInto.
func (s *Service) MergeInto(game, fromID, toID string, newerWins bool) (Profile, error) {
	return s.store.MergeInto(game, fromID, toID, newerWins)
}

// Delete moves the profile to the trash, where it stays restorable for 30 days.
func (s *Service) Delete(game, id string) error {
	if err := s.store.Delete(game, id); err != nil {
		return err
	}
	if s.QueueProfileDeleted != nil {
		s.QueueProfileDeleted(game, id)
	}
	return nil
}

func (s *Service) ListTrash(game string) ([]TrashItem, error) { return s.store.ListTrash(game) }

func (s *Service) Restore(game, id string) (Profile, error) {
	p, err := s.store.Restore(game, id)
	if err == nil && s.QueueProfileRestored != nil {
		s.QueueProfileRestored(game, id)
	}
	return p, err
}

func (s *Service) Purge(game, id string) error { return s.store.Purge(game, id) }

func (s *Service) PurgeTrash(game string) error { return s.store.PurgeTrash(game) }

func (s *Service) Reorder(game string, ids []string) error { return s.store.Reorder(game, ids) }

// MovePackage moves a mod one place in the profile's package order, where a later package wins a file both provide.
func (s *Service) MovePackage(game, id, key string, delta int) (Profile, error) {
	return s.store.MovePackage(game, id, key, delta)
}

// MakePackageWin moves a mod to just after another in the package order, so it wins the files both provide.
func (s *Service) MakePackageWin(game, id, key, over string) (Profile, error) {
	return s.store.MakePackageWin(game, id, key, over)
}

// FileConflicts lists the files more than one enabled package ships, the entry that wins each and the ones it beats.
func (s *Service) FileConflicts(game, id string) ([]FileConflict, error) {
	return s.store.FileConflicts(game, id)
}

// PackageOverrides maps a mod's key to the number of files it wins over earlier mods.
func (s *Service) PackageOverrides(game, id string) (map[string]int, error) {
	return s.store.PackageOverrides(game, id)
}

// Mods lists the profile's mods. Missing entry folders stay missing so drift can offer Restore.
func (s *Service) Mods(game, id string) ([]Mod, error) {
	missing, err := s.store.missingEntryFolders(game, id)
	if err != nil {
		return nil, err
	}
	mods, err := s.store.UserMods(game, id)
	if err != nil {
		return nil, err
	}
	if err := s.store.unplaceKeys(game, id, missing); err != nil {
		return nil, err
	}
	return mods, nil
}

// ShowFiles opens the folder of the mod in entry key in the system file manager; for a package, the folder its files
// come from.
func (s *Service) ShowFiles(game, id, key string, uniqueID mod.ID) error {
	dir, err := s.store.ModFolder(game, id, key, uniqueID)
	if errors.Is(err, ErrNoModFolder) {
		dir, err = s.store.packageDir(game, id, key, uniqueID)
	}
	if err != nil {
		return err
	}
	return datadir.Open(dir)
}

// OpenConfig opens the mod's config.json with the default app.
func (s *Service) OpenConfig(game, id, key string, uniqueID mod.ID) error {
	path, err := s.store.ConfigPath(game, id, key, uniqueID)
	if err != nil {
		return err
	}
	return datadir.Open(path)
}

// ModState reads the mod's rollback target and the state of its config.json.
func (s *Service) ModState(game, id, key string, uniqueID mod.ID) (ModState, error) {
	return s.store.ModState(game, id, key, uniqueID)
}

// ResetConfig deletes the mod's config.json so the mod regenerates it.
func (s *Service) ResetConfig(game, id, key string, uniqueID mod.ID) error {
	return s.store.ResetConfig(game, id, key, uniqueID)
}

// ReadConfig returns the mod's config.json text.
func (s *Service) ReadConfig(game, id, key string, uniqueID mod.ID) (string, error) {
	return s.store.ReadConfig(game, id, key, uniqueID)
}

// WriteConfig replaces the mod's config.json atomically.
func (s *Service) WriteConfig(game, id, key string, uniqueID mod.ID, contents string) error {
	return s.store.WriteConfig(game, id, key, uniqueID, contents)
}

// SetPinned records whether the entry stays on its current version.
func (s *Service) SetPinned(game, id, key string, pinned bool, pinReason string) (Profile, error) {
	return s.store.SetPinned(game, id, key, pinned, pinReason)
}

// SetFavourite stars a profile, or removes its star.
func (s *Service) SetFavourite(game, id string, favourite bool) (Profile, error) {
	return s.store.SetFavourite(game, id, favourite)
}

// SetFrozen holds every mod of the profile at its current version, or lifts the holds a freeze made.
func (s *Service) SetFrozen(game, id string, frozen bool) (Profile, error) {
	return s.store.SetFrozen(game, id, frozen)
}

// MoveToFolder moves the profile into a folder of its own, such as one on another drive.
func (s *Service) MoveToFolder(game, id, parent string) (Profile, error) {
	return s.store.MoveToFolder(game, id, parent)
}

// MoveHome brings a profile kept in another folder back under the data folder.
func (s *Service) MoveHome(game, id string) (Profile, error) { return s.store.MoveHome(game, id) }

// CheckFolder says whether the folder the profile lives in is there and usable.
func (s *Service) CheckFolder(game, id string) (FolderCheck, error) {
	return s.store.CheckFolder(game, id)
}

func (s *Service) SetPinnedMany(game, id string, keys []string, pinned bool, pinReason string) (Profile, error) {
	return s.store.SetPinnedMany(game, id, keys, pinned, pinReason)
}

// SetIntentOffered records that the player answered the offer to mark the profile's older libraries implicit.
func (s *Service) SetIntentOffered(game, id string) (Profile, error) {
	return s.store.SetIntentOffered(game, id)
}

// SetImplicitMany marks each named entry implicit (brought in for another mod) or explicit (asked for).
func (s *Service) SetImplicitMany(game, id string, keys []string, implicit bool) (Profile, error) {
	return s.store.SetImplicitMany(game, id, keys, implicit)
}

// ClearCollection removes the Nexus collection link from a profile.
func (s *Service) ClearCollection(game, id string) (Profile, error) {
	return s.store.ClearCollection(game, id)
}

// SetCollection records the Nexus collection this profile was imported from.
func (s *Service) SetCollection(game, id string, ref CollectionRef) (Profile, error) {
	return s.store.SetCollection(game, id, ref)
}

// SetSkipVersion hides that exact newer version, or clears the skip when version is empty.
func (s *Service) SetSkipVersion(game, id, key, version string) (Profile, error) {
	return s.store.SetSkipVersion(game, id, key, version)
}

func (s *Service) SetSkipVersionMany(game, id string, refs []SkipVersionRef) (Profile, error) {
	return s.store.SetSkipVersionMany(game, id, refs)
}

// SetSkipSource records whether updates from source are hidden for the entry.
func (s *Service) SetSkipSource(game, id, key, source string, skip bool) (Profile, error) {
	return s.store.SetSkipSource(game, id, key, source, skip)
}

func (s *Service) SetSkipSourceMany(game, id string, keys []string, source string, skip bool) (Profile, error) {
	return s.store.SetSkipSourceMany(game, id, keys, source, skip)
}

// SetEntryNoteTags records the note and tags on one profile entry.
func (s *Service) SetEntryNoteTags(game, id, key, note string, tags []string) (Profile, error) {
	return s.store.SetEntryNoteTags(game, id, key, note, tags)
}

// SetEntryDisplay sets the name, author and version the profile shows for one mod; blank values clear them.
func (s *Service) SetEntryDisplay(game, id, key, name, author, version string) (Profile, error) {
	return s.store.SetEntryDisplay(game, id, key, name, author, version)
}

// ListCustomCategories returns custom mod categories stored for game.
func (s *Service) ListCustomCategories(game string) ([]CustomCategory, error) {
	return s.store.ListCustomCategories(game)
}

// SaveCustomCategories replaces custom mod categories for game.
func (s *Service) SaveCustomCategories(game string, categories []CustomCategory) ([]CustomCategory, error) {
	return s.store.SaveCustomCategories(game, categories)
}

// SetEntryCategory sets or clears an entry's primary category override.
func (s *Service) SetEntryCategory(game, id, key, override string) (Profile, error) {
	return s.store.SetEntryCategory(game, id, key, override)
}

func (s *Service) SetEntryCategoryMany(game, id string, keys []string, override string) (Profile, error) {
	return s.store.SetEntryCategoryMany(game, id, keys, override)
}

func (s *Service) SetEntryTagsMany(game, id string, keys []string, tag string, add bool) (Profile, error) {
	return s.store.SetEntryTagsMany(game, id, keys, tag, add)
}

// RestoreEntryFields writes each entry's previous pin, skip, tags and category in one profile write.
func (s *Service) RestoreEntryFields(game, id string, fields []EntryFields) (Profile, error) {
	return s.store.RestoreEntryFields(game, id, fields)
}
