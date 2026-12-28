package profile

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/ids"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/store"
)

const (
	historyFile      = "history.json"
	snapshotsDir     = "snapshots"
	maxHistory       = 200
	recentHistoryCap = 50
	historyAdded     = "added"
	historyRemoved   = "removed"
	historyUpdated   = "updated"
	historyEnabled   = "enabled"
	historyDisabled  = "disabled"
	historyPinned    = "pinned"
	historyImported  = "imported"
	historyRestored  = "restored"
	historyReverted  = "reverted"
	historyBulk      = "bulk"
)

// HistoryChange is what a history event did. The window and the CLI word it, with the event's Name, Detail, Count,
// From, To and Target, in the reader's language.
type HistoryChange string

const (
	ChangeAdded    HistoryChange = "added"    // Name
	ChangeRemoved  HistoryChange = "removed"  // Name
	ChangeUpdated  HistoryChange = "updated"  // Name, From, To
	ChangeEnabled  HistoryChange = "enabled"  // Name: a mod or a group
	ChangeDisabled HistoryChange = "disabled" // Name: a mod or a group
	ChangePinned   HistoryChange = "pinned"   // Name
	ChangeUnpinned HistoryChange = "unpinned" // Name
	// ChangeMarkedExplicit and ChangeMarkedImplicit are mods the player marked: Name for one, else Count.
	ChangeMarkedExplicit HistoryChange = "markedExplicit"
	ChangeMarkedImplicit HistoryChange = "markedImplicit"
	ChangeTagged         HistoryChange = "tagged"   // Name, Detail: the tag added
	ChangeUntagged       HistoryChange = "untagged" // Name, Detail: the tag removed
	// ChangeTags is any other edit of one mod's tags: Name.
	ChangeTags HistoryChange = "tags"
	// ChangeNote is one mod's note written, changed or cleared: Name.
	ChangeNote HistoryChange = "note"
	// ChangeMods is several mods changed at once: Count when it is more than one.
	ChangeMods     HistoryChange = "mods"
	ChangeImported HistoryChange = "imported" // Count
	// ChangeSourced is mods given the page they come from: Name for one the player named, none for a lookup.
	ChangeSourced HistoryChange = "sourced"
	// ChangeMoved is mods moved in from the game's own Mods folder: Count.
	ChangeMoved HistoryChange = "moved"
	// ChangeMerged is mods merged in from another profile: Name is that profile, Count the mods added or updated.
	ChangeMerged HistoryChange = "merged"
	// ChangeRestored is mods restored from a profile backup: Count.
	ChangeRestored HistoryChange = "restored"
	// ChangeRestoredFromStore is changed or deleted mods put back from Mortar's store: Name for one, else Count.
	ChangeRestoredFromStore HistoryChange = "restored-from-store"
	// ChangeBeforeEdit is the profile as it was before a config edit.
	ChangeBeforeEdit HistoryChange = "before-edit"
	// ChangeReverted is the profile put back as it was at Target.
	ChangeReverted HistoryChange = "reverted"
	// ChangeRestoredFile is one mod's file put back: Name the mod, Detail the file.
	ChangeRestoredFile  HistoryChange = "restored-file"
	ChangeConfigEdited  HistoryChange = "config-edited"  // Name: the mod
	ChangeConfigReset   HistoryChange = "config-reset"   // Name: the mod
	ChangePresetApplied HistoryChange = "preset-applied" // Name: the mod, Detail: the preset
	// ChangeOptionSet is a mod option set for the next start: Name the mod, Detail the option.
	ChangeOptionSet          HistoryChange = "option-set"
	ChangeCategoryRemoved    HistoryChange = "category-removed"
	ChangeChannel            HistoryChange = "channel"             // Name: the mod, Detail: the update channel
	ChangeCollectionUnlinked HistoryChange = "collection-unlinked" // Name: the collection, when it had one
	ChangeTrimmed            HistoryChange = "trimmed"             // Count: the older changes dropped
	ChangeKnownGood          HistoryChange = "known-good"
	ChangeGroups             HistoryChange = "groups"
	ChangeLoader             HistoryChange = "loader"
	ChangeInstall            HistoryChange = "install"
	ChangeSaves              HistoryChange = "saves"
	ChangeLaunch             HistoryChange = "launch"
	ChangeSettings           HistoryChange = "settings"
	// ChangeUnscanned is a mod installed although the antivirus flagged it, at the player's say: Name, Detail: what it flagged.
	ChangeUnscanned HistoryChange = "unscanned"
)

// HistoryEvent is metadata for one change to a profile's mod set.
type HistoryEvent struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// Change, Name, Detail and Target say what the event did, for the reader to word; Kind is what history acts on.
	Change     HistoryChange `json:"change"`
	Name       string        `json:"name,omitempty"`
	Detail     string        `json:"detail,omitempty"`
	Target     time.Time     `json:"target,omitzero"`
	Count      int           `json:"count,omitempty"`
	Added      int           `json:"added,omitempty"`
	Removed    int           `json:"removed,omitempty"`
	Updated    int           `json:"updated,omitempty"`
	From       string        `json:"from,omitempty"`
	To         string        `json:"to,omitempty"`
	SnapshotID string        `json:"snapshotId"`
	// Configs are the entries whose config.json a revert put back, which makes it Mortar's own config edit.
	Configs []string `json:"configs,omitempty"`
	// State is the profile's settings after this event; nil on an event recorded before settings were history.
	State *ProfileState `json:"state,omitempty"`
}

type historyFileData struct {
	FormatVersion int            `json:"formatVersion"`
	Events        []HistoryEvent `json:"events"`
	// Counted marks a history whose events all carry their added, removed and updated counts.
	Counted   bool               `json:"counted,omitempty"`
	Snapshots map[string][]Entry `json:"-"`
	dir       string             `json:"-"`
}

// History returns this profile's change events, newest first.
func (s *Store) History(game, id string) ([]HistoryEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.loadHistory(game, id)
	if err != nil {
		return nil, err
	}
	if !data.Counted {
		countAllEvents(&data)
		if err := writeHistory(data.dir, data, 0); err != nil {
			return nil, err
		}
	}
	p, err := s.read(game, id)
	if err != nil {
		return nil, err
	}
	data.Events = collapseHistory(data.Events)
	out := make([]HistoryEvent, len(data.Events))
	for i, e := range data.Events {
		if modNamed(e.Change) {
			e.Name = modDisplayName(p.Entries, e.Name)
		}
		out[len(data.Events)-1-i] = e
	}
	return out, nil
}

// modNamed reports whether a change's Name is a mod's id as the config code recorded it, which reads better as the
// mod's name.
func modNamed(c HistoryChange) bool {
	return c == ChangeConfigEdited || c == ChangeConfigReset || c == ChangePresetApplied || c == ChangeOptionSet
}

// modDisplayName is the name of the mod whose unique id is local, or local itself when the profile no longer holds it.
func modDisplayName(entries []Entry, local string) string {
	for _, e := range entries {
		for _, m := range e.Mods {
			if m.ID.Local() == local && m.Name != "" {
				return m.Name
			}
		}
	}
	return local
}

// countEvent stores how event i changed the mods from the event before it, whose snapshot after is.
func countEvent(data *historyFileData, i int, after []Entry) {
	var before []Entry
	if i > 0 {
		before, _ = snapshotEntries(data, data.Events[i-1].SnapshotID)
	}
	ev := &data.Events[i]
	ev.Added, ev.Removed, ev.Updated = ModDiffCounts(before, after)
}

// countAllEvents fills in every event's counts from the snapshots, once for a history written before events carried
// them; later events are counted as they are recorded.
func countAllEvents(data *historyFileData) {
	for i := range data.Events {
		if after, ok := snapshotEntries(data, data.Events[i].SnapshotID); ok {
			countEvent(data, i, after)
		}
	}
	data.Counted = true
}

// RecentEvent is one history event tagged with the profile it belongs to.
type RecentEvent struct {
	ProfileID   string `json:"profileId"`
	ProfileName string `json:"profileName"`
	HistoryEvent
}

// RecentHistory lists the newest change events across this game's usable profiles.
func (s *Store) RecentHistory(game string) ([]RecentEvent, error) {
	return s.recentHistory(game, recentHistoryCap)
}

func (s *Store) recentHistory(game string, limit int) ([]RecentEvent, error) {
	list, err := s.List(game)
	if err != nil {
		return nil, err
	}
	var out []RecentEvent
	for _, p := range list {
		if p.Error != "" {
			continue
		}
		events, err := s.History(game, p.ID)
		if err != nil {
			return nil, err
		}
		for _, ev := range events {
			out = append(out, RecentEvent{ProfileID: p.ID, ProfileName: p.Name, HistoryEvent: ev})
		}
	}
	slices.SortFunc(out, func(a, b RecentEvent) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		if a.ProfileName != b.ProfileName {
			if a.ProfileName < b.ProfileName {
				return -1
			}
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []RecentEvent{}
	}
	return out, nil
}

// Snapshot returns the entries held by a snapshot hash or history event ID.
func (s *Store) Snapshot(game, id, snapshotID string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.loadHistory(game, id)
	if err != nil {
		return nil, err
	}
	entries, ok := snapshotEntries(&data, snapshotID)
	if !ok {
		return nil, fmt.Errorf("history snapshot %s not found", snapshotID)
	}
	return cloneEntries(entries), nil
}

// MissingKeys are store keys a revert needs that are not in the store.
type MissingKeys struct {
	Keys  []string
	Names []string
}

func (e *MissingKeys) Error() string {
	who := e.Names
	if len(who) == 0 {
		who = e.Keys
	}
	return "missing from the store: " + strings.Join(who, ", ")
}

// UnplacedEvent carries the name of a mod a revert could not rebuild.
const UnplacedEvent = "profile:unplaced"

// Revert restores the profile's entries to the snapshot stored with eventID.
func (s *Store) Revert(game, id, eventID string) (Profile, error) {
	if err := s.lockUnlocked(game, id); err != nil {
		return Profile{}, err
	}
	defer s.mu.Unlock()
	dir, err := s.profileDir(game, id)
	if err != nil {
		return Profile{}, err
	}
	data, err := readHistory(dir)
	if err != nil {
		return Profile{}, err
	}
	var target *HistoryEvent
	for i := range data.Events {
		if data.Events[i].ID == eventID {
			target = &data.Events[i]
			break
		}
	}
	if target == nil {
		return Profile{}, fmt.Errorf("history event %s not found", eventID)
	}
	snap, ok := snapshotEntries(&data, target.SnapshotID)
	if !ok {
		return Profile{}, fmt.Errorf("history snapshot %s not found", target.SnapshotID)
	}
	missing, err := s.missingStoreKeys(game, snap)
	if err != nil {
		return Profile{}, err
	}
	if len(missing) > 0 {
		return Profile{}, &MissingKeys{Keys: missing, Names: namesForStoreKeys(snap, missing)}
	}
	note := HistoryEvent{Change: ChangeReverted, Target: target.At}
	snap = cloneEntries(snap)
	headID := data.Events[len(data.Events)-1].SnapshotID
	// Config files are rolled back only to undo Mortar's own config edits, a revert that put configs back among them;
	// a revert across other changes leaves the configs as they are, since people and the game edit them between events.
	configsToo := true
	for i := len(data.Events) - 1; i >= 0 && data.Events[i].ID != eventID; i-- {
		ev := data.Events[i]
		configsToo = configsToo && (ev.Kind == historyConfigEdit || len(ev.Configs) > 0)
	}
	state := target.State
	return s.updateLockedAs(game, id, historyReverted, note, func(p *Profile, profDir string) error {
		if err := s.applyEntrySnapshot(game, p, profDir, snap); err != nil {
			return err
		}
		if state != nil {
			state.applyTo(p)
		}
		if configsToo {
			s.historyConfigs = restoreConfigsTo(profDir, p.Entries, target.SnapshotID, headID)
		}
		return nil
	})
}

// stageEntries lays entries out in staging, carrying over the live files of those already there, and sets p.Entries to
// them. It returns the store keys to touch and removes staging on failure.
func (s *Store) stageEntries(game string, p *Profile, modsDir, staging string, entries []Entry) ([]string, error) {
	prev := p.Entries
	p.Entries = []Entry{}
	keys := make([]string, 0, len(entries)*2)
	unplaced := map[string]bool{}
	for _, e := range entries {
		if e.IsOverlay() {
			p.Entries = append(p.Entries, e)
			keys = append(keys, e.Key)
			continue
		}
		live := liveEntryDir(modsDir, e.Key)
		if err := s.place(game, staging, e); err != nil {
			if err := s.keepUnplaced(game, e, live, staging, err); err != nil {
				_ = safefs.RemoveAll(staging)
				return nil, err
			}
			unplaced[e.Key] = true
		} else if datadir.Exists(live) {
			old, tmp, err := s.layoutItem(game, p.ID, e.Key, e.Fomod)
			if tmp != "" {
				defer func() { _ = safefs.RemoveAll(tmp) }()
			}
			if err != nil {
				_ = safefs.RemoveAll(staging)
				return nil, err
			}
			if err := carryOverWalk(live, old, liveEntryDir(staging, e.Key), false, nil); err != nil {
				_ = safefs.RemoveAll(staging)
				return nil, err
			}
		}
		p.Entries = append(p.Entries, e)
		keys = append(keys, e.Key)
		if e.PreviousKey != "" {
			keys = append(keys, e.PreviousKey)
		}
	}
	for _, e := range p.Entries {
		was := append(overlaysOf(prev, e.Key), overlaysOf(p.Entries, e.Key)...)
		if e.IsOverlay() || unplaced[e.Key] || len(was) == 0 {
			continue
		}
		if err := s.layOverlays(game, p.ID, e, liveEntryDir(staging, e.Key), was, overlaysOn(p.Entries, e.Key)); err != nil {
			_ = safefs.RemoveAll(staging)
			return nil, err
		}
	}
	return keys, nil
}

// keepUnplaced handles an entry whose folder could not be laid out: it stays in the profile with whatever folder it has
// now, carried into staging since staging replaces mods/. A full disk or a gone store item still fails with cause.
func (s *Store) keepUnplaced(game string, e Entry, live, staging string, cause error) error {
	if safefs.IsDiskFull(cause) || errors.Is(cause, store.ErrNotFound) {
		return cause
	}
	slog.Warn("history: mod not placed", "game", game, "key", e.Key, "err", cause)
	if datadir.Exists(live) {
		if err := datadir.CopyTree(live, filepath.Join(staging, filepath.Base(live))); err != nil {
			return err
		}
	}
	if s.Unplaced != nil {
		s.Unplaced(entryLabel(e))
	}
	return nil
}

func (s *Store) applyEntrySnapshot(game string, p *Profile, dir string, entries []Entry) error {
	modsDir := datadir.ModsDirOf(dir)
	staging := modsDir + ".new"
	_ = safefs.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return err
	}
	keys, err := s.stageEntries(game, p, modsDir, staging, entries)
	if err != nil {
		return err
	}
	old := modsDir + ".old"
	_ = safefs.RemoveAll(old)
	if _, err := os.Stat(modsDir); err == nil {
		if err := safefs.Rename(modsDir, old); err != nil {
			_ = safefs.RemoveAll(staging)
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = safefs.RemoveAll(staging)
		return err
	}
	if err := safefs.Rename(staging, modsDir); err != nil {
		if _, statErr := os.Stat(old); statErr == nil {
			_ = safefs.Rename(old, modsDir)
		}
		_ = safefs.RemoveAll(staging)
		return err
	}
	if s.items != nil && len(keys) > 0 {
		if err := s.items.Touch(game, keys...); err != nil {
			restoreModsOld(dir)
			return err
		}
	}
	return nil
}

func restoreModsOld(dir string) {
	modsDir := datadir.ModsDirOf(dir)
	old := modsDir + ".old"
	if !datadir.Present(old) {
		return
	}
	_ = safefs.RemoveAll(modsDir)
	_ = safefs.Rename(old, modsDir)
}

func entryUsesKey(e Entry, want map[string]struct{}) bool {
	return slices.ContainsFunc(entryStoreKeys(e), func(k string) bool {
		_, ok := want[k]
		return ok
	})
}

func namesForStoreKeys(entries []Entry, keys []string) []string {
	want := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		want[key] = struct{}{}
	}
	var names []string
	seen := map[string]struct{}{}
	add := func(label string) {
		if label == "" {
			return
		}
		if _, ok := seen[label]; ok {
			return
		}
		seen[label] = struct{}{}
		names = append(names, label)
	}
	used := map[string]struct{}{}
	for _, e := range entries {
		if !entryUsesKey(e, want) {
			continue
		}
		add(entryLabel(e))
		for _, key := range entryStoreKeys(e) {
			used[key] = struct{}{}
		}
	}
	for _, key := range keys {
		if _, ok := used[key]; !ok {
			add(key)
		}
	}
	return names
}

// entryStoreKeys are the store items an entry, its previous version and its rollback record hold.
func entryStoreKeys(e Entry) []string {
	keys := []string{e.StoreKey(), e.PreviousKey}
	keys = append(keys, e.ExtraStoreKeys...)
	keys = append(keys, e.PreviousExtraStoreKeys...)
	for _, r := range e.replacedEntries() {
		keys = append(keys, r.StoreKey())
	}
	return keys
}

func (s *Store) missingStoreKeys(game string, entries []Entry) ([]string, error) {
	seen := map[string]struct{}{}
	var missing []string
	add := func(key string) error {
		if key == "" {
			return nil
		}
		if _, ok := seen[key]; ok {
			return nil
		}
		seen[key] = struct{}{}
		if s.items == nil {
			missing = append(missing, key)
			return nil
		}
		if _, err := s.items.Path(game, key); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				missing = append(missing, key)
				return nil
			}
			return err
		}
		return nil
	}
	for _, e := range entries {
		for _, k := range entryStoreKeys(e) {
			if err := add(k); err != nil {
				return nil, err
			}
		}
	}
	return missing, nil
}

func (s *Store) updateLockedAs(game, id, kind string, note HistoryEvent, fn func(p *Profile, dir string) error) (Profile, error) {
	s.historyKind = kind
	s.historyNote = note
	return s.updateLocked(game, id, fn)
}

func (s *Store) setHistoryQuiet(id string, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.historyQuietIDs == nil {
		s.historyQuietIDs = map[string]int{}
	}
	if on {
		s.historyQuietIDs[id]++
		return
	}
	s.historyQuietIDs[id]--
	if s.historyQuietIDs[id] <= 0 {
		delete(s.historyQuietIDs, id)
	}
}

type historyBatch struct {
	ID      string
	EventID string
	Before  []Entry
	after   []Entry // the state the event was last recorded for
}

func historyBatchKey(game, id string) string {
	return game + "\x00" + id
}

// OpenHistoryBatch makes subsequent changes to this profile part of one history event.
func (s *Store) OpenHistoryBatch(game, id, batchID string) error {
	if batchID == "" {
		return errors.New("history batch id is empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.read(game, id)
	if err != nil {
		return err
	}
	key := historyBatchKey(game, id)
	if batch, ok := s.historyBatches[key]; ok && batch.ID == batchID {
		return nil
	}
	if s.historyBatches == nil {
		s.historyBatches = map[string]historyBatch{}
	}
	s.historyBatches[key] = historyBatch{ID: batchID, Before: cloneEntries(p.Entries)}
	return nil
}

// RecordHistoryBatch associates a completed queued install with its bulk event and returns that event's id; an
// empty batchID closes the batch and returns "". A batch that is no longer open records nothing: every change it
// made recorded its own event against its real before-state, and the newest event belongs to whichever change
// wrote it, not to this completion.
func (s *Store) RecordHistoryBatch(game, id, batchID string) (string, error) {
	if batchID == "" {
		return "", s.CloseHistoryBatch(game, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := historyBatchKey(game, id)
	batch, ok := s.historyBatches[key]
	if !ok || batch.ID != batchID {
		return "", nil
	}
	if batch.EventID != "" {
		// The install's own commit usually recorded this state already; skip rereading the whole history.
		if p, err := s.read(game, id); err == nil && reflect.DeepEqual(batch.after, p.Entries) {
			return batch.EventID, nil
		}
	}
	p, dir, data, err := s.historyAt(game, id)
	if err != nil {
		return "", err
	}
	if err := s.recordHistoryBatchData(dir, &data, &batch, p.Entries); err != nil {
		return "", err
	}
	if s.historyBatches == nil {
		s.historyBatches = map[string]historyBatch{}
	}
	s.historyBatches[key] = batch
	return batch.EventID, nil
}

// CloseHistoryBatch ends the current bulk event for a profile.
func (s *Store) CloseHistoryBatch(game, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.historyBatches != nil {
		delete(s.historyBatches, historyBatchKey(game, id))
	}
	return nil
}

func (s *Store) recordHistoryBatch(dir string, batch *historyBatch, after []Entry) error {
	data, err := readHistory(dir)
	if err != nil {
		return err
	}
	return s.recordHistoryBatchData(dir, &data, batch, after)
}

func (s *Store) recordHistoryBatchData(dir string, data *historyFileData, batch *historyBatch, after []Entry) error {
	if reflect.DeepEqual(batch.Before, after) {
		return nil
	}
	ev := classifyHistory(batch.Before, after)
	ev.Kind = historyBulk
	if ev.Count < 1 {
		ev.Count = 1
	}
	ev.Change, ev.Name = ChangeMods, ""
	batch.after = cloneEntries(after)
	if batch.EventID == "" {
		created, err := appendHistory(dir, ev, after, s.historyKeep())
		if err != nil {
			return err
		}
		batch.EventID = created.ID
		return nil
	}
	index := -1
	for i := range data.Events {
		if data.Events[i].ID == batch.EventID {
			index = i
			ev.ID, ev.At = data.Events[i].ID, data.Events[i].At
			break
		}
	}
	if index < 0 {
		created, err := appendHistory(dir, ev, after, s.historyKeep())
		if err != nil {
			return err
		}
		batch.EventID = created.ID
		return nil
	}
	snapshot, err := entriesSnapshotID(after)
	if err != nil {
		return err
	}
	if err := writeSnapshotFile(dir, snapshot, after); err != nil {
		return err
	}
	if data.Snapshots == nil {
		data.Snapshots = map[string][]Entry{}
	}
	data.Snapshots[snapshot] = cloneEntries(after)
	ev.SnapshotID = snapshot
	data.Events[index] = ev
	if !data.Counted {
		countAllEvents(data)
	}
	countEvent(data, index, after)
	if index+1 < len(data.Events) {
		if next, ok := snapshotEntries(data, data.Events[index+1].SnapshotID); ok {
			countEvent(data, index+1, next)
		}
	}
	return writeHistory(dir, *data, s.historyKeep())
}

// Baseline returns the history event whose snapshot is the profile as it stands, recording one when the newest
// event is not that (a profile with no history yet included), so a later Revert to it undoes everything after.
func (s *Store) Baseline(game, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, dir, data, err := s.historyAt(game, id)
	if err != nil {
		return "", err
	}
	if n := len(data.Events); n > 0 {
		last := data.Events[n-1]
		if snap, ok := snapshotEntries(&data, last.SnapshotID); ok && reflect.DeepEqual(snap, p.Entries) {
			return last.ID, nil
		}
	}
	ev, err := appendHistory(dir, HistoryEvent{Kind: historyRestored, Change: ChangeBeforeEdit, Count: 1}, p.Entries, s.historyKeep())
	return ev.ID, err
}

// recordSnapshot appends one event for a change made under quiet history and returns its id.
func (s *Store) recordSnapshot(game, id, kind string, note HistoryEvent, count int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, dir, err := s.readDir(game, id)
	if err != nil {
		return "", err
	}
	ev := note
	ev.Kind, ev.Count = kind, count
	ev, err = appendHistory(dir, ev, p.Entries, s.historyKeep())
	return ev.ID, err
}

// historyAt reads a profile with its history file; the caller holds s.mu.
func (s *Store) historyAt(game, id string) (Profile, string, historyFileData, error) {
	p, dir, err := s.readDir(game, id)
	if err != nil {
		return Profile{}, "", historyFileData{}, err
	}
	data, err := readHistory(dir)
	return p, dir, data, err
}

var onHistoryDecode func()

func peekHistory(dir string) (historyFileData, error) {
	return readHistory(dir)
}

func latestSnapshotAt(dir string) ([]Entry, bool) {
	data, err := peekHistory(dir)
	if err != nil {
		return nil, false
	}
	return latestSnapshotOf(data)
}

// loadHistory reads the history of a profile that must exist; callers hold s.mu.
func (s *Store) loadHistory(game, id string) (historyFileData, error) {
	_, _, data, err := s.historyAt(game, id)
	return data, err
}

func readHistory(dir string) (historyFileData, error) {
	var data historyFileData
	found, err := datadir.ReadJSONOrQuarantine(filepath.Join(dir, historyFile), &data)
	if err != nil {
		return historyFileData{}, fmt.Errorf("read history: %w", err)
	}
	if !found {
		return emptyHistoryAt(dir), nil
	}
	if onHistoryDecode != nil {
		onHistoryDecode()
	}
	historyDefaults(&data)
	data.dir = dir
	return data, nil
}

// historyDefaults fills the two collections a history file may leave out.
func historyDefaults(data *historyFileData) {
	if data.Events == nil {
		data.Events = []HistoryEvent{}
	}
	if data.Snapshots == nil {
		data.Snapshots = map[string][]Entry{}
	}
}

// collapseHistory drops the second of two events a bad writer recorded twice for one change, which reads as two
// identical rows. The first of the pair stands, because it is the change's own event and the profile's references
// name it.
func collapseHistory(events []HistoryEvent) []HistoryEvent {
	out := make([]HistoryEvent, 0, len(events))
	for _, ev := range events {
		if n := len(out); n > 0 && exactDuplicate(out[n-1], ev) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

// exactDuplicate reports two bulk "Changed N mods" events that say the same thing at the same time about the same
// snapshot, so one change recorded twice. Only those events are compared: a settings change and an edit of one
// mod carry their own text, and two of them in one second are two changes.
func exactDuplicate(a, b HistoryEvent) bool {
	if a.ID == b.ID || a.Kind != historyBulk || a.Change != ChangeMods {
		return false
	}
	return b.Kind == historyBulk && b.Change == ChangeMods && a.At.Equal(b.At) && a.Count == b.Count &&
		a.Added == b.Added && a.Removed == b.Removed && a.Updated == b.Updated && a.SnapshotID == b.SnapshotID
}

func emptyHistoryAt(dir string) historyFileData {
	return historyFileData{Events: []HistoryEvent{}, Snapshots: map[string][]Entry{}, dir: dir}
}

func writeHistory(dir string, data historyFileData, keep int) error {
	if keep <= 0 {
		keep = maxHistory
	}
	if len(data.Events) > keep {
		data.Events = data.Events[len(data.Events)-keep:]
	}
	referenced := make(map[string]struct{}, len(data.Events))
	for _, event := range data.Events {
		referenced[event.SnapshotID] = struct{}{}
	}
	for id := range data.Snapshots {
		if _, ok := referenced[id]; !ok {
			delete(data.Snapshots, id)
		}
	}
	if err := datadir.WriteVersioned(filepath.Join(dir, historyFile), historyFileData{FormatVersion: datadir.FormatVersion, Events: data.Events, Counted: data.Counted}); err != nil {
		return err
	}
	if err := pruneSnapshotFiles(dir, referenced); err != nil {
		return err
	}
	pruneHistoryFiles(dir, referenced)
	return nil
}

func snapshotEntries(data *historyFileData, id string) ([]Entry, bool) {
	if data == nil || id == "" {
		return nil, false
	}
	if entries, ok := data.Snapshots[id]; ok {
		return entries, true
	}
	hash := id
	for _, event := range data.Events {
		if event.ID == id {
			hash = event.SnapshotID
			if entries, ok := data.Snapshots[hash]; ok {
				return entries, true
			}
			break
		}
	}
	dir := data.dir
	entries, ok := readSnapshotFile(dir, hash)
	if !ok {
		return nil, false
	}
	if data.Snapshots == nil {
		data.Snapshots = map[string][]Entry{}
	}
	data.Snapshots[hash] = entries
	return entries, true
}

func snapshotFilePath(dir, id string) (string, bool) {
	if dir == "" || id == "" || len(id) > 64 {
		return "", false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return filepath.Join(dir, snapshotsDir, id+snapshotExt), true
}

// Snapshots are gzipped: a profile's entries compress about sevenfold, and a long history keeps hundreds of them.
const snapshotExt = ".json.gz"

func readSnapshotFile(dir, id string) ([]Entry, bool) {
	path, ok := snapshotFilePath(dir, id)
	if !ok {
		return nil, false
	}
	f, err := safefs.Open(path)
	if err != nil {
		return migratePlainSnapshot(dir, id, strings.TrimSuffix(path, ".gz"))
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, false
	}
	return decodeSnapshot(dir, raw)
}

func decodeSnapshot(dir string, raw []byte) ([]Entry, bool) {
	var entries []Entry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, false
	}
	adoptEntryLoadAfter(raw, entries, datadir.ModsDirOf(dir))
	return entries, true
}

// migratePlainSnapshot reads an uncompressed snapshot and replaces it with the gzipped form when a read or prune
// opens it. Writes are gzipped already.
func migratePlainSnapshot(dir, id, path string) ([]Entry, bool) {
	b, err := safefs.ReadFile(path)
	if err != nil {
		return nil, false
	}
	entries, ok := decodeSnapshot(dir, b)
	if !ok {
		return nil, false
	}
	if writeSnapshotFile(dir, id, entries) == nil {
		_ = safefs.Remove(path)
	}
	return entries, true
}

func writeSnapshotFile(dir, id string, entries []Entry) error {
	path, ok := snapshotFilePath(dir, id)
	if !ok {
		return fmt.Errorf("history snapshot %s not writable", id)
	}
	if datadir.Present(path) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return safefs.WriteStreamAtomic(path, 0o600, func(w io.Writer) error {
		zw := gzip.NewWriter(w)
		if err := json.NewEncoder(zw).Encode(entries); err != nil {
			return err
		}
		return zw.Close()
	})
}

func pruneSnapshotFiles(dir string, referenced map[string]struct{}) error {
	entries, found, err := safefs.ReadDirIfExists(filepath.Join(dir, snapshotsDir))
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSuffix(ent.Name(), ".gz"), ".json")
		if _, ok := referenced[name]; ok {
			if !strings.HasSuffix(ent.Name(), ".gz") {
				migratePlainSnapshot(dir, name, filepath.Join(dir, snapshotsDir, ent.Name()))
			}
			continue
		}
		if err := safefs.Remove(filepath.Join(dir, snapshotsDir, ent.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func entriesSnapshotID(entries []Entry) (string, error) {
	raw, err := json.Marshal(entries)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func cloneEntries(in []Entry) []Entry {
	out := make([]Entry, len(in))
	for i, e := range in {
		out[i] = e.Clone()
	}
	return out
}

// recordHistory appends the event for a change and returns its id, or "" when nothing changed.
func recordHistory(dir string, before, after []Entry, state HistoryChange, kind string, note HistoryEvent, configs []string, keep int) (string, error) {
	if reflect.DeepEqual(before, after) {
		if kind == "" && state == "" {
			return "", nil
		}
		if kind == "" {
			kind, note = historySettings, HistoryEvent{Change: state}
		}
		ev := HistoryEvent{Kind: kind, Change: note.Change, Name: note.Name, Detail: note.Detail, Target: note.Target, Count: 1, Configs: configs}
		ev, err := appendHistory(dir, ev, after, keep)
		return ev.ID, err
	}
	if kind == "" && state == "" && rebuildsOnly(before, after) {
		return "", nil
	}
	ev := classifyHistory(before, after)
	if kind != "" {
		ev.Kind = kind
	}
	if note.Change != "" {
		ev.Change, ev.Name, ev.Detail, ev.Target = note.Change, note.Name, note.Detail, note.Target
	}
	ev.Configs = configs
	ev, err := appendHistory(dir, ev, after, keep)
	return ev.ID, err
}

func appendHistory(dir string, ev HistoryEvent, after []Entry, keep int) (HistoryEvent, error) {
	ev.At = time.Now().UTC().Truncate(time.Second)
	ev.ID = ids.New()
	if ev.State == nil {
		if p, err := readAt(dir, ""); err == nil {
			st := stateOf(p)
			ev.State = &st
		}
	}
	entries := cloneEntries(after)
	snapshotID, err := entriesSnapshotID(entries)
	if err != nil {
		return HistoryEvent{}, err
	}
	// Two events with the same entries but different config files must not share one capture.
	cfgIdx, cfgBodies := historyConfigIndex(dir, entries)
	if len(cfgIdx) > 0 {
		raw, err := json.Marshal(cfgIdx)
		if err != nil {
			return HistoryEvent{}, err
		}
		sum := sha256.Sum256([]byte(snapshotID + "|" + string(raw)))
		snapshotID = hex.EncodeToString(sum[:])
	}
	ev.SnapshotID = snapshotID
	data, err := readHistory(dir)
	if err != nil {
		return HistoryEvent{}, err
	}
	if err := writeSnapshotFile(dir, snapshotID, entries); err != nil {
		return HistoryEvent{}, err
	}
	if data.Snapshots == nil {
		data.Snapshots = map[string][]Entry{}
	}
	if !data.Counted {
		countAllEvents(&data)
	}
	data.Snapshots[snapshotID] = entries
	data.Events = append(data.Events, ev)
	countEvent(&data, len(data.Events)-1, entries)
	ev = data.Events[len(data.Events)-1]
	storeHistoryConfigs(dir, snapshotID, cfgIdx, cfgBodies)
	if err := writeHistory(dir, data, keep); err != nil {
		return HistoryEvent{}, err
	}
	return ev, nil
}

// ModDiffCounts reports how many mods were added, removed, or updated between two snapshots.
func ModDiffCounts(before, after []Entry) (added, removed, updated int) {
	diffEntries(before, after, func(Entry) { added++ }, func(Entry) { removed++ }, func(_ string, be, ae Entry) {
		if be.Key != ae.Key || entryVersion(be) != entryVersion(ae) {
			updated++
		}
	})
	return added, removed, updated
}

// diffEntries calls added for each entry only after holds, removed for each only before holds, and both for each
// entry identity the two share, in no particular order.
func diffEntries(before, after []Entry, added, removed func(Entry), both func(id string, be, ae Entry)) {
	bMap := indexEntries(before)
	aMap := indexEntries(after)
	for id, ae := range aMap {
		if be, ok := bMap[id]; ok {
			both(id, be, ae)
		} else {
			added(ae)
		}
	}
	for id, be := range bMap {
		if _, ok := aMap[id]; !ok {
			removed(be)
		}
	}
}

func classifyHistory(before, after []Entry) HistoryEvent {
	var added, removed, updated, enabled, disabled, pinned, tagged, noted int
	var from, to, name, tag string
	pinChange, tagChange := ChangePinned, ChangeTags
	diffEntries(before, after, func(ae Entry) {
		added++
		name = ae.Label()
	}, func(be Entry) {
		removed++
		name = be.Label()
	}, func(_ string, be, ae Entry) {
		switch {
		case be.Key != ae.Key || entryVersion(be) != entryVersion(ae):
			updated++
			from = entryVersion(be)
			to = entryVersion(ae)
			name = ae.Label()
		case !sameIDs(be.Disabled, ae.Disabled):
			if len(ae.Disabled) > len(be.Disabled) {
				disabled++
			} else {
				enabled++
			}
			name = ae.Label()
		case be.OverlayOff != ae.OverlayOff:
			if ae.OverlayOff {
				disabled++
			} else {
				enabled++
			}
			name = ae.Label()
		case be.Pinned != ae.Pinned:
			pinned++
			name = ae.Label()
			if !ae.Pinned {
				pinChange = ChangeUnpinned
			}
		case !slices.Equal(be.Tags, ae.Tags):
			tagged++
			name = ae.Label()
			tagChange, tag = tagEdit(be.Tags, ae.Tags)
		case be.Note != ae.Note:
			noted++
			name = ae.Label()
		}
	})
	count := added + removed + updated + enabled + disabled + pinned + tagged + noted
	switch {
	case count > 1:
		return HistoryEvent{Kind: historyBulk, Change: ChangeMods, Count: count}
	case added == 1:
		return HistoryEvent{Kind: historyAdded, Change: ChangeAdded, Name: name, Count: 1}
	case removed == 1:
		return HistoryEvent{Kind: historyRemoved, Change: ChangeRemoved, Name: name, Count: 1}
	case updated == 1:
		return HistoryEvent{Kind: historyUpdated, Change: ChangeUpdated, Name: name, Count: 1, From: from, To: to}
	case enabled == 1:
		return HistoryEvent{Kind: historyEnabled, Change: ChangeEnabled, Name: name, Count: 1}
	case disabled == 1:
		return HistoryEvent{Kind: historyDisabled, Change: ChangeDisabled, Name: name, Count: 1}
	case pinned == 1:
		return HistoryEvent{Kind: historyPinned, Change: pinChange, Name: name, Count: 1}
	case tagged == 1:
		return HistoryEvent{Kind: historyBulk, Change: tagChange, Name: name, Detail: tag, Count: 1}
	case noted == 1:
		return HistoryEvent{Kind: historyBulk, Change: ChangeNote, Name: name, Count: 1}
	default:
		return HistoryEvent{Kind: historyBulk, Change: ChangeMods, Count: 1}
	}
}

// tagEdit is how one mod's tags changed: one tag added or removed, else ChangeTags.
func tagEdit(before, after []string) (HistoryChange, string) {
	added := slices.DeleteFunc(slices.Clone(after), func(t string) bool { return slices.Contains(before, t) })
	removed := slices.DeleteFunc(slices.Clone(before), func(t string) bool { return slices.Contains(after, t) })
	switch {
	case len(added) == 1 && len(removed) == 0:
		return ChangeTagged, added[0]
	case len(removed) == 1 && len(added) == 0:
		return ChangeUntagged, removed[0]
	}
	return ChangeTags, ""
}

// rebuildsOnly reports a change that only picked up new builds of folder mods at the same version, as a mod in
// development gets on every build: nothing the player could want to undo.
func rebuildsOnly(before, after []Entry) bool {
	if len(before) != len(after) {
		return false
	}
	rebuilt := false
	for i, ae := range after {
		be := before[i]
		switch {
		case entryIdentity(be) != entryIdentity(ae):
			return false
		case reflect.DeepEqual(be, ae):
			continue
		case ae.Source.Kind != KindLocal || ae.Source.Folder == "" || be.Source.Folder != ae.Source.Folder ||
			entryVersion(be) != entryVersion(ae) || !sameIDs(be.Disabled, ae.Disabled) ||
			be.OverlayOff != ae.OverlayOff || be.Pinned != ae.Pinned || !slices.Equal(be.Tags, ae.Tags) || be.Note != ae.Note:
			return false
		}
		rebuilt = true
	}
	return rebuilt
}

func indexEntries(es []Entry) map[string]Entry {
	m := make(map[string]Entry, len(es))
	for _, e := range es {
		m[entryIdentity(e)] = e
	}
	return m
}

func entryIdentity(e Entry) string {
	if len(e.Mods) == 0 {
		return e.Key
	}
	return e.Mods[0].ID.Fold()
}

// Label is what the player calls the entry: its first mod, else its source, else its key.
func (e Entry) Label() string {
	if len(e.Mods) > 0 && e.Mods[0].Name != "" {
		return e.Mods[0].Name
	}
	if len(e.Mods) > 0 {
		return e.Mods[0].ID.Local()
	}
	if e.Source.Name != "" {
		return e.Source.Name
	}
	return e.Key
}

func entryVersion(e Entry) string {
	if len(e.Mods) > 0 {
		return e.Mods[0].Version
	}
	return e.Key
}
