package application_context

import (
	"container/list"
	"sync"
	"time"
)

// coverMissKind is why a cover or poster lookup came back empty. It decides how
// long the answer is trusted and what /v1/resource/preview?fallback=none tells
// the caller.
type coverMissKind int

const (
	// coverMissNone: ffmpeg ran and the file has no picture (a coverless MP3, an
	// audio-only file labelled video/*).
	coverMissNone coverMissKind = iota
	// coverMissUnavailable: ffmpeg is missing, timed out or failed, so the file
	// may well have a picture that a later attempt can extract.
	coverMissUnavailable
)

func (k coverMissKind) ttl() time.Duration {
	if k == coverMissUnavailable {
		return audioCoverUnavailableTTL
	}
	return audioCoverNoneTTL
}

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
	kind    coverMissKind
	expires time.Time
}

// audioCoverMissCache remembers, in memory only, which audio files produced no
// cover and which video files produced no poster (an audio-only file labelled
// video/*). It is deliberately not a Preview row: the (0,0) row is a custom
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
	_, ok := c.lookup(id, hash)
	return ok
}

// lookup returns the kind of a remembered miss that has not expired.
func (c *audioCoverMissCache) lookup(id uint, hash string) (coverMissKind, bool) {
	if c == nil {
		return coverMissNone, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[audioCoverKey{id, hash}]
	if !ok {
		return coverMissNone, false
	}
	miss := el.Value.(*audioCoverMiss)
	if !c.now().Before(miss.expires) {
		c.order.Remove(el)
		delete(c.entries, audioCoverKey{id, hash})
		return coverMissNone, false
	}
	return miss.kind, true
}

// add records a miss for the kind's TTL, evicting the oldest entries beyond the
// bound.
func (c *audioCoverMissCache) add(id uint, hash string, kind coverMissKind) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := audioCoverKey{id, hash}
	expires := c.now().Add(kind.ttl())
	if el, ok := c.entries[key]; ok {
		miss := el.Value.(*audioCoverMiss)
		miss.kind, miss.expires = kind, expires
		c.order.MoveToBack(el)
		return
	}
	c.entries[key] = c.order.PushBack(&audioCoverMiss{key: key, kind: kind, expires: expires})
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
