package savessvc

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Rethunk-Tech/mortar/internal/backup"
)

// SaveUsage is the backup footprint of one save folder. One zip can hold several saves, so it counts toward each
// of them and the per-save bytes can add up to more than the total.
type SaveUsage struct {
	Save  string `json:"save"`
	Bytes int64  `json:"bytes"`
	Count int    `json:"count"`
}

// BackupsUsage is how much disk the save backups take.
type BackupsUsage struct {
	TotalBytes int64       `json:"totalBytes"`
	PerSave    []SaveUsage `json:"perSave"`
}

// TrimResult is what TrimBackups deleted.
type TrimResult struct {
	Removed    int   `json:"removed"`
	FreedBytes int64 `json:"freedBytes"`
}

// BackupsUsage sums backup sizes in total and per save of one game.
func (s *Service) BackupsUsage(game string) (BackupsUsage, error) {
	list, err := s.ListBackups(game, "")
	if err != nil {
		return BackupsUsage{}, err
	}
	out := BackupsUsage{PerSave: []SaveUsage{}}
	at := map[string]int{}
	for _, b := range list {
		out.TotalBytes += b.Size
		for _, sv := range b.Saves {
			i, ok := at[sv.Folder]
			if !ok {
				i = len(out.PerSave)
				at[sv.Folder] = i
				out.PerSave = append(out.PerSave, SaveUsage{Save: sv.Folder})
			}
			out.PerSave[i].Bytes += b.Size
			out.PerSave[i].Count++
		}
	}
	slices.SortFunc(out.PerSave, func(a, b SaveUsage) int { return int(b.Bytes - a.Bytes) })
	return out, nil
}

// TrimBackups deletes backups that are not among the newest keepPerSave of any save they hold. Pinned backups are
// never deleted and do not count toward the limit; a backup whose saves cannot be read is kept.
func (s *Service) TrimBackups(game string, keepPerSave int) (TrimResult, error) {
	if keepPerSave < 1 {
		return TrimResult{}, fmt.Errorf("keep at least 1 backup per save, got %d", keepPerSave)
	}
	id, err := s.saveGame(game)
	if err != nil {
		return TrimResult{}, err
	}
	if s.gameBusy(id) {
		return TrimResult{}, ErrBusy
	}
	reads, err := s.backupReads(id)
	if err != nil {
		return TrimResult{}, err
	}
	list, err := s.ListBackups(game, "")
	if err != nil {
		return TrimResult{}, err
	}
	kept := map[string]bool{}
	seen := map[string]int{}
	for _, b := range list { // newest first
		if b.Pinned || len(b.Saves) == 0 {
			kept[b.Name] = true
			continue
		}
		for _, sv := range b.Saves {
			// Two profiles can hold a folder of the same name; each keeps its own newest backups.
			k := b.Profile + "\x00" + sv.Folder
			if seen[k] < keepPerSave {
				kept[b.Name] = true
			}
			seen[k]++
		}
	}
	var out TrimResult
	for _, b := range list {
		if kept[b.Name] {
			continue
		}
		if err := backupNameOK(b.Name); err != nil {
			return out, err
		}
		if err := deleteBackup(findBackup(reads, b.Name)); err != nil {
			return out, err
		}
		out.Removed++
		out.FreedBytes += b.Size
	}
	return out, nil
}

// deleteBackup takes the cause file with the zip, and refuses one pinned since the list was read.
func deleteBackup(path string) error {
	return backup.Delete(filepath.Dir(path), filepath.Base(path))
}
