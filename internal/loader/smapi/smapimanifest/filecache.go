package smapimanifest

import (
	"strings"
	"sync"
	"time"

	"github.com/Rethunk-Tech/go-safefs"
)

// files holds each manifest file parsed, by path, while its size and modification time are the ones it was parsed at,
// so a call that asks again costs a stat instead of a read and a parse.
var files struct {
	sync.Mutex
	m map[string]fileEntry
}

type fileEntry struct {
	size  int64
	mtime time.Time
	mf    Manifest
}

// ParseError is a manifest that was read but does not parse, as opposed to one that could not be read.
type ParseError struct{ Err error }

func (e ParseError) Error() string { return e.Err.Error() }
func (e ParseError) Unwrap() error { return e.Err }

// ReadCached reads and parses the manifest at path, from memory while the file is unchanged. A file that cannot be
// read or parsed is never remembered.
func ReadCached(path string) (Manifest, error) {
	fi, err := safefs.Stat(path)
	if err != nil {
		return Manifest{}, err
	}
	files.Lock()
	e, ok := files.m[path]
	files.Unlock()
	if ok && e.size == fi.Size() && e.mtime.Equal(fi.ModTime()) {
		return e.mf, nil
	}
	b, err := safefs.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	mf, err := Parse(b)
	if err != nil {
		return Manifest{}, ParseError{err}
	}
	files.Lock()
	if files.m == nil {
		files.m = map[string]fileEntry{}
	}
	files.m[path] = fileEntry{fi.Size(), fi.ModTime(), mf}
	files.Unlock()
	return mf, nil
}

// ForgetFilesUnder drops the remembered manifests under prefix whose path is not in keep, so the memory follows the
// mods still installed.
func ForgetFilesUnder(prefix string, keep map[string]bool) {
	files.Lock()
	defer files.Unlock()
	for p := range files.m {
		if strings.HasPrefix(p, prefix) && !keep[p] {
			delete(files.m, p)
		}
	}
}

// FilesRemembered is how many manifests ReadCached holds, for tests.
func FilesRemembered() int {
	files.Lock()
	defer files.Unlock()
	return len(files.m)
}
