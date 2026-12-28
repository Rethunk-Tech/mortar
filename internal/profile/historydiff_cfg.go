package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/Rethunk-Tech/mortar/internal/datadir"
	"github.com/Rethunk-Tech/mortar/internal/gmcm"
)

const (
	historyFilesDir      = "history-files"
	historyBlobsDir      = "blobs"
	historySnapshotIndex = "index.json"
)

// historyConfigIndex hashes each entry's live config files: key to file to sha256, with the bodies by hash.
func historyConfigIndex(dir string, entries []Entry) (map[string]map[string]string, map[string][]byte) {
	idx := map[string]map[string]string{}
	bodies := map[string][]byte{}
	mods := datadir.ModsDirOf(dir)
	for _, e := range entries {
		files := configFilesIn(liveEntryDir(mods, e.Key))
		if len(files) == 0 {
			continue
		}
		paths := make(map[string]string, len(files))
		for rel, body := range files {
			sum := sha256.Sum256(body)
			hash := hex.EncodeToString(sum[:])
			bodies[hash] = body
			paths[rel] = hash
		}
		idx[e.Key] = paths
	}
	if files := gmcmPendingFiles(dir); len(files) > 0 {
		paths := make(map[string]string, len(files))
		for name, body := range files {
			sum := sha256.Sum256(body)
			hash := hex.EncodeToString(sum[:])
			bodies[hash] = body
			paths[name] = hash
		}
		idx[gmcmPendingKey] = paths
	}
	return idx, bodies
}

// gmcmPendingKey files the profile's pending in-game menu edits in a config capture beside the entries; an entry key
// never starts with a colon.
const gmcmPendingKey = ":gmcm-pending"

// gmcmPendingFiles are the pending edit files of the profile's in-game menus, by file name; the bridge's result files
// are its own record and stay out.
func gmcmPendingFiles(dir string) map[string][]byte {
	files := map[string][]byte{}
	matches, _ := filepath.Glob(filepath.Join(gmcm.PendingFolder(dir), "*.json"))
	for _, path := range matches {
		name := filepath.Base(path)
		if strings.HasSuffix(name, ".result.json") {
			continue
		}
		if body, err := safefs.ReadFile(path); err == nil {
			files[name] = body
		}
	}
	return files
}

// restoreGmcmPending puts the pending in-game menu edits back as targetID captured them, when they still are what
// headID captured; it reports whether it changed any.
func restoreGmcmPending(dir, targetID, headID string) bool {
	head, errHead := readSnapshotIndex(dir, headID)
	target, errTarget := readSnapshotIndex(dir, targetID)
	if errHead != nil || errTarget != nil {
		return false
	}
	live, _ := historyConfigIndex(dir, nil)
	if !maps.Equal(live[gmcmPendingKey], head[gmcmPendingKey]) || maps.Equal(live[gmcmPendingKey], target[gmcmPendingKey]) {
		return false
	}
	pendingDir := gmcm.PendingFolder(dir)
	for name := range live[gmcmPendingKey] {
		if _, keep := target[gmcmPendingKey][name]; !keep {
			_ = safefs.Remove(filepath.Join(pendingDir, name))
		}
	}
	for name, hash := range target[gmcmPendingKey] {
		body, err := safefs.ReadFile(filepath.Join(dir, historyFilesDir, historyBlobsDir, hash))
		if err != nil {
			continue
		}
		if err := os.MkdirAll(pendingDir, 0o700); err != nil {
			return false
		}
		_ = safefs.WriteFileAtomic(filepath.Join(pendingDir, name), body, 0o600)
	}
	return true
}

func storeHistoryConfigs(dir, snapshotID string, idx map[string]map[string]string, bodies map[string][]byte) {
	if snapshotID == "" {
		return
	}
	for hash, body := range bodies {
		blob := filepath.Join(dir, historyFilesDir, historyBlobsDir, hash)
		if _, err := os.Stat(blob); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(filepath.Dir(blob), 0o700); err != nil {
				return
			}
			if err := safefs.WriteFileAtomic(blob, body, 0o600); err != nil {
				return
			}
		} else if err != nil {
			return
		}
	}
	snapDir := filepath.Join(dir, historyFilesDir, snapshotID)
	_ = safefs.RemoveAll(snapDir)
	if err := os.MkdirAll(snapDir, 0o700); err != nil {
		return
	}
	_ = datadir.WriteJSON(filepath.Join(snapDir, historySnapshotIndex), idx)
}

func loadHistoryConfigs(dir, snapshotID string, entries []Entry) map[string]map[string][]byte {
	out := emptyConfigs()
	if snapshotID == "" {
		return out
	}
	idx, err := readSnapshotIndex(dir, snapshotID)
	if err != nil {
		return out
	}
	for _, e := range entries {
		files := idx[e.Key]
		if len(files) == 0 {
			continue
		}
		loaded := make(map[string][]byte, len(files))
		for rel, hash := range files {
			body, err := safefs.ReadFile(filepath.Join(dir, historyFilesDir, historyBlobsDir, hash))
			if err != nil {
				continue
			}
			loaded[rel] = body
		}
		if len(loaded) > 0 {
			out[entryIdentity(e)] = loaded
		}
	}
	return out
}

func readLiveConfigs(mods string, entries []Entry) map[string]map[string][]byte {
	out := emptyConfigs()
	for _, e := range entries {
		files := configFilesIn(liveEntryDir(mods, e.Key))
		if len(files) > 0 {
			out[entryIdentity(e)] = files
		}
	}
	return out
}

func configFilesIn(root string) map[string][]byte {
	files := map[string][]byte{}
	addConfigFile(files, root, filepath.Join(root, "config.json"))
	return files
}

func addConfigFile(files map[string][]byte, root, path string) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return
	}
	slash := filepath.ToSlash(rel)
	if !datadir.WritableRel(slash) {
		return
	}
	if body, err := safefs.ReadFile(path); err == nil {
		files[slash] = body
	}
}

func restoreHistoryConfig(dir, snapshotID, key, file string) error {
	idx, err := readSnapshotIndex(dir, snapshotID)
	if err != nil {
		return err
	}
	hash, ok := idx[key][file]
	if !ok || hash == "" {
		return fmt.Errorf("history config %s/%s not found", key, file)
	}
	body, err := safefs.ReadFile(filepath.Join(dir, historyFilesDir, historyBlobsDir, hash))
	if err != nil {
		return err
	}
	dst := filepath.Join(liveEntryDir(datadir.ModsDirOf(dir), key), filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return safefs.WriteFileAtomic(dst, body, 0o600)
}

func readSnapshotIndex(dir, snapshotID string) (map[string]map[string]string, error) {
	raw, err := safefs.ReadFile(filepath.Join(dir, historyFilesDir, snapshotID, historySnapshotIndex))
	if err != nil {
		return nil, err
	}
	var idx map[string]map[string]string
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, err
	}
	if idx == nil {
		idx = map[string]map[string]string{}
	}
	return idx, nil
}

// sweptHistory holds the profile folders whose blobs this process has checked for orphans.
var sweptHistory sync.Map

// pruneHistoryFiles removes the captures no event names, then the config blobs only they held. It runs on every
// recorded event, so it reads kept captures only while a dropped one's blob is still unaccounted for; neighbours
// share nearly every blob, which keeps that to one or two.
// The first call for a profile also checks every blob, for those a crash left that no capture names.
func pruneHistoryFiles(dir string, referenced map[string]struct{}) {
	root := filepath.Join(dir, historyFilesDir)
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	orphans := map[string]struct{}{}
	each := func(name string, fn func(hash string)) error {
		idx, err := readSnapshotIndex(dir, name)
		if err != nil {
			return err
		}
		for _, files := range idx {
			for _, hash := range files {
				if hash != "" {
					fn(hash)
				}
			}
		}
		return nil
	}
	if _, swept := sweptHistory.LoadOrStore(dir, true); !swept {
		blobs, _ := os.ReadDir(filepath.Join(root, historyBlobsDir))
		for _, blob := range blobs {
			orphans[blob.Name()] = struct{}{}
		}
	}
	var kept []string
	for _, ent := range ents {
		name := ent.Name()
		if name == historyBlobsDir {
			continue
		}
		if _, ok := referenced[name]; ok {
			kept = append(kept, name)
			continue
		}
		_ = each(name, func(hash string) { orphans[hash] = struct{}{} })
		_ = safefs.RemoveAll(filepath.Join(root, name))
	}
	for _, name := range kept {
		if len(orphans) == 0 {
			return
		}
		if each(name, func(hash string) { delete(orphans, hash) }) != nil {
			_ = safefs.RemoveAll(filepath.Join(root, name))
		}
	}
	for hash := range orphans {
		_ = safefs.RemoveAll(filepath.Join(root, historyBlobsDir, hash))
	}
}

func predecessorOf(data historyFileData, eventID string) (before []Entry, beforeID string, event HistoryEvent, ok bool) {
	for i, ev := range data.Events {
		if ev.ID != eventID {
			continue
		}
		if i > 0 {
			prev := data.Events[i-1]
			before, ok = snapshotEntries(&data, prev.SnapshotID)
			beforeID = prev.SnapshotID
			if !ok {
				before = nil
				beforeID = ""
			}
		}
		return before, beforeID, ev, true
	}
	return nil, "", HistoryEvent{}, false
}

func itemMatches(it HistoryItem, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	if strings.EqualFold(string(it.Mod), want) || strings.EqualFold(it.Mod.Local(), want) || strings.EqualFold(it.Name, want) || strings.EqualFold(it.Key, want) {
		return true
	}
	if it.File != "" && (strings.EqualFold(it.Mod.Local()+"/"+it.File, want) || strings.EqualFold(it.File, want)) {
		return true
	}
	return false
}
