package github

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

const prMetadataCacheCap = 64

type prCacheEntry struct {
	data   *PRInfo
	access time.Time
}

type prMetadataCache struct {
	mu      sync.Mutex
	entries map[string]*prCacheEntry
	cap     int

	fetchFn func(ChangeID) (*PRInfo, error)
}

func newPRMetadataCache() *prMetadataCache {
	return &prMetadataCache{
		entries: make(map[string]*prCacheEntry),
		cap:     prMetadataCacheCap,
		fetchFn: func(id ChangeID) (*PRInfo, error) { return fetchPRFn(id) },
	}
}

// Concurrent callers requesting the same uncached PR may all call fetchFn. The
// duplicate `gh` invocation is acceptable without the complexity of a full
// singleflight.Group: focus switches are user-driven and rarely hit the same
// uncached PR from multiple goroutines.
func (c *prMetadataCache) get(id ChangeID) (*PRInfo, error) {
	key := prCacheKey(id)
	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		e.access = time.Now()
		info := e.data
		c.mu.Unlock()
		return info, nil
	}
	c.mu.Unlock()

	info, err := c.fetchFn(id)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.entries[key]; ok {
		// Prefer the existing entry so all callers converge on one pointer.
		existing.access = time.Now()
		return existing.data, nil
	}
	if c.cap > 0 && len(c.entries) >= c.cap {
		c.evictOldestLocked()
	}
	c.entries[key] = &prCacheEntry{data: info, access: time.Now()}
	return info, nil
}

func (c *prMetadataCache) evictOldestLocked() {
	var oldestKey string
	var oldestAt time.Time
	first := true
	for key, e := range c.entries {
		if first || e.access.Before(oldestAt) {
			oldestKey = key
			oldestAt = e.access
			first = false
		}
	}
	if !first {
		delete(c.entries, oldestKey)
	}
}

func (c *prMetadataCache) invalidate(id ChangeID) {
	c.mu.Lock()
	delete(c.entries, prCacheKey(id))
	c.mu.Unlock()
}

func (c *prMetadataCache) invalidateNumber(num int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, strconv.Itoa(num))
	suffix := "#" + strconv.Itoa(num)
	for key := range c.entries {
		if strings.HasSuffix(key, suffix) {
			delete(c.entries, key)
		}
	}
}

func (c *prMetadataCache) reset() {
	c.mu.Lock()
	c.entries = make(map[string]*prCacheEntry)
	c.mu.Unlock()
}

// Lives at package scope because callers (including the CLI `hunkyard pull`
// path) don't always have a Server in hand.
var prMetaCache = newPRMetadataCache()

func InvalidatePRCache(num int) {
	if num <= 0 {
		return
	}
	prMetaCache.invalidateNumber(num)
}

func InvalidatePR(id ChangeID) {
	if id.Number <= 0 {
		return
	}
	prMetaCache.invalidate(id)
}
