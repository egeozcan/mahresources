package application_context

import (
	"container/list"
	"sync"
	"time"
)

// Why a cover lookup came back empty decides how long the answer is trusted.
const (
	// audioCoverNoneTTL: ffmpeg ran and the file has no embedded picture.
	audioCoverNoneTTL = 24 * time.Hour
	// audioCoverUnavailableTTL: ffmpeg is missing, timed out or failed, so the
	// file may well have a cover that a later attempt can extract.
	audioCoverUnavailableTTL = 10 * time.Minute
	// audioCoverMissMax bounds the cache (about 5 MB at ~80 bytes an entry).
	audioCoverMissMax = 65536
)

type audioCoverKey struct {
	id   uint
	hash string
}

type audioCoverMiss struct {
	key     audioCoverKey
	expires time.Time
}

// audioCoverMissCache remembers, in memory only, which audio files produced no
// cover. It is deliberately not a Preview row: the (0,0) row is a custom
// thumbnail's canonical row, an empty one is treated as poisoned and deleted, and
// group export copies it. The cost of keeping it in memory is one more ffmpeg
// run per coverless file after a restart or an eviction, and the answer is
// cached again right after.
type audioCoverMissCache struct {
	mu      sync.Mutex
	max     int
	now     func() time.Time
	order   *list.List // oldest at the front; values are *audioCoverMiss
	entries map[audioCoverKey]*list.Element
}

func newAudioCoverMissCache(max int) *audioCoverMissCache {
	return &audioCoverMissCache{
		max:     max,
		now:     time.Now,
		order:   list.New(),
		entries: make(map[audioCoverKey]*list.Element),
	}
}

// has reports whether the file is a remembered miss that has not expired. A nil
// cache (a context built without NewMahresourcesContext) remembers nothing.
func (c *audioCoverMissCache) has(id uint, hash string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[audioCoverKey{id, hash}]
	if !ok {
		return false
	}
	if !c.now().Before(el.Value.(*audioCoverMiss).expires) {
		c.order.Remove(el)
		delete(c.entries, audioCoverKey{id, hash})
		return false
	}
	return true
}

// add records a miss for ttl, evicting the oldest entries beyond the bound.
func (c *audioCoverMissCache) add(id uint, hash string, ttl time.Duration) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := audioCoverKey{id, hash}
	expires := c.now().Add(ttl)
	if el, ok := c.entries[key]; ok {
		el.Value.(*audioCoverMiss).expires = expires
		c.order.MoveToBack(el)
		return
	}
	c.entries[key] = c.order.PushBack(&audioCoverMiss{key: key, expires: expires})
	for c.order.Len() > c.max {
		oldest := c.order.Front()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*audioCoverMiss).key)
	}
}

func (c *audioCoverMissCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
