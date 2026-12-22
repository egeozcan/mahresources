package application_context

import (
	"time"

	lru "github.com/hashicorp/golang-lru/v2"

	"mahresources/mrql"
)

const (
	mrqlCompletionCacheTTL = time.Minute
	// mrqlCompletionCacheMax bounds the entries. Each holds at most
	// mrqlSampleMaxValues short strings, so the cache stays in the megabytes
	// however many scope roots are in use.
	mrqlCompletionCacheMax = 64
)

type mrqlCompletionKind int

const (
	mrqlCompletionContentTypes mrqlCompletionKind = iota
	mrqlCompletionSample
	mrqlCompletionSchema
)

// mrqlCompletionKey says whose rows an entry was read from. root is the
// caller's scope root, 0 for a caller who sees everything, so a confined
// caller is never served what another scope read. A caller who may see nothing
// has no key: it reads neither rows nor cache. Schemas are global and use 0.
type mrqlCompletionKey struct {
	kind   mrqlCompletionKind
	root   uint
	entity mrql.EntityType
}

type mrqlCompletionEntry struct {
	value   any
	expires time.Time
}

// mrqlCompletionCache holds what value completion reads by sampling or by a
// skip scan. Name lookups are index seeks and are not cached. A row that moves
// out of a subtree can keep its Meta values here until the entry expires.
type mrqlCompletionCache struct {
	now     func() time.Time
	entries *lru.Cache[mrqlCompletionKey, mrqlCompletionEntry]
}

func newMRQLCompletionCache(max int) *mrqlCompletionCache {
	entries, _ := lru.New[mrqlCompletionKey, mrqlCompletionEntry](max) // errors only for max <= 0
	return &mrqlCompletionCache{now: time.Now, entries: entries}
}

// cachedCompletion returns the entry for key, or loads and stores it. A failed
// load is not stored. Callers must not write to the value.
func cachedCompletion[T any](c *mrqlCompletionCache, key mrqlCompletionKey, load func() (T, error)) (T, error) {
	if e, ok := c.entries.Get(key); ok && c.now().Before(e.expires) {
		return e.value.(T), nil
	}
	value, err := load()
	if err == nil {
		c.entries.Add(key, mrqlCompletionEntry{value: value, expires: c.now().Add(mrqlCompletionCacheTTL)})
	}
	return value, err
}
