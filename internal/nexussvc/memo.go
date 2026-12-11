package nexussvc

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Rethunk-Tech/go-safefs/diskcache"
)

// A problems check reads every mod's cached details several times; decoding each file's JSON each time dominated it.
// The decoded entry is kept per cache file and trusted while the file's size and mtime are unchanged.
type memoed struct {
	size  int64
	mtime time.Time
	entry diskcache.Entry[Details]
}

var (
	memoMu      sync.Mutex
	memo        = map[string]memoed{}
	memoDecodes atomic.Int64
)

// ForgetDecoded drops every decoded entry, after the cache folder is cleared.
func ForgetDecoded() {
	memoMu.Lock()
	clear(memo)
	memoMu.Unlock()
}

// peekDetails is diskcache.Peek[Details] answered from the memo while the file is unchanged. The file is statted
// before it is read, so a rewrite in between leaves a stamp older than the content and the next call reads again.
func peekDetails(cache *diskcache.Cache, name string) (diskcache.Entry[Details], bool) {
	path := cache.Path(name)
	if path == "" {
		return diskcache.Entry[Details]{}, false
	}
	fi, err := os.Stat(path)
	if err != nil {
		memoMu.Lock()
		delete(memo, path)
		memoMu.Unlock()
		return diskcache.Entry[Details]{}, false
	}
	memoMu.Lock()
	m, ok := memo[path]
	memoMu.Unlock()
	if ok && m.size == fi.Size() && m.mtime.Equal(fi.ModTime()) {
		return m.entry, true
	}
	memoDecodes.Add(1)
	e, ok := diskcache.Peek[Details](cache, name)
	if !ok {
		return e, false
	}
	memoMu.Lock()
	memo[path] = memoed{size: fi.Size(), mtime: fi.ModTime(), entry: e}
	memoMu.Unlock()
	return e, true
}

// freshDetails is diskcache.Fresh[Details] through the memo.
func freshDetails(cache *diskcache.Cache, name string, ttl time.Duration) bool {
	e, ok := peekDetails(cache, name)
	if !ok {
		return false
	}
	now := time.Now().UTC()
	if cache.Now != nil {
		now = cache.Now()
	}
	age := now.Sub(e.Fetched)
	return age >= 0 && age < ttl
}

// PeekFullDetails is the full details cached for a mod, never fetching.
func PeekFullDetails(cache *diskcache.Cache, domain string, id int) (Details, bool) {
	e, ok := peekDetails(cache, DetailsName(domain, id))
	return e.Value, ok
}
