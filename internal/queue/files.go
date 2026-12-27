package queue

import (
	"context"
	"slices"
	"time"

	"github.com/Rethunk-Tech/go-nexusmods"
)

// filesFor is how long one mod's file list answers the steps of its downloads, which would otherwise ask Nexus for
// it several times each, a request apiece against the player's quota.
const filesFor = 5 * time.Minute

type fileList struct {
	at    time.Time
	files []nexusmods.File
}

type fileKey struct {
	domain string
	modID  int
}

// listedFiles is c answering a mod's file list from the queue's recent copy.
type listedFiles struct {
	s *Service
	c nexusFiles
}

// files is c.Files through the queue's recent copy; the answer is the caller's to change.
func (s *Service) files(c nexusFiles) listedFiles { return listedFiles{s: s, c: c} }

func (l listedFiles) Files(ctx context.Context, t nexusmods.Title, modID int) ([]nexusmods.File, error) {
	k := fileKey{t.Domain, modID}
	l.s.mu.Lock()
	got, ok := l.s.lists[k]
	l.s.mu.Unlock()
	if ok && l.s.d.Now().Sub(got.at) < filesFor {
		return slices.Clone(got.files), nil
	}
	files, err := l.c.Files(ctx, t, modID)
	if err != nil {
		return nil, err
	}
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if l.s.lists == nil {
		l.s.lists = map[fileKey]fileList{}
	}
	l.s.lists[k] = fileList{at: l.s.d.Now(), files: slices.Clone(files)}
	return files, nil
}
