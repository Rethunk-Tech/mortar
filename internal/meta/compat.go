package meta

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/Rethunk-Tech/go-safefs/diskcache"
	"github.com/Rethunk-Tech/go-smapiweb"
	"github.com/Rethunk-Tech/mortar/internal/appversion"
)

const (
	compatTTL       = 24 * time.Hour
	compatRetry     = 5 * time.Minute
	CompatCacheFile = "smapi-compat.json"
)

// compatMemo keeps the parsed cache file, so asking again does not re-parse megabytes of JSON while the file on
// disk is unchanged.
type compatMemo struct {
	mu    sync.Mutex
	stamp os.FileInfo
	index smapiweb.CompatIndex
	// retryAt holds off the fetch while an expired file is served stale after a failed one.
	retryAt time.Time
}

// CompatList returns the SMAPI compatibility list, cached a day.
func (c *Client) CompatList(ctx context.Context) (smapiweb.CompatIndex, error) {
	path := c.Cache().Path(CompatCacheFile)
	stamp := func() os.FileInfo {
		if path == "" {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil
		}
		return info
	}
	before := stamp()
	if before != nil {
		c.compat.mu.Lock()
		memo, index, retryAt := c.compat.stamp, c.compat.index, c.compat.retryAt
		c.compat.mu.Unlock()
		if memo != nil && memo.Size() == before.Size() && memo.ModTime().Equal(before.ModTime()) &&
			(c.young(before.ModTime(), compatTTL) || c.now().Before(retryAt)) {
			return index, nil
		}
	}
	index, err := diskcache.CachedStamped(c.Cache(), CompatCacheFile, appversion.Build(), compatTTL, func() (smapiweb.CompatIndex, error) {
		return c.web().CompatList(ctx)
	})
	if err == nil {
		c.compat.mu.Lock()
		c.compat.stamp, c.compat.index = stamp(), index
		c.compat.retryAt = time.Time{}
		// An untouched expired file means the fetch failed and the stale list was served.
		if before != nil && c.compat.stamp != nil && c.compat.stamp.ModTime().Equal(before.ModTime()) && !c.young(before.ModTime(), compatTTL) {
			c.compat.retryAt = c.now().Add(compatRetry)
		}
		c.compat.mu.Unlock()
	}
	return index, err
}
