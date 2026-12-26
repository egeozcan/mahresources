package application_context

import (
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
)

const nullPreviewDimsCacheMax = 16384

// previewCacheTimestamp normalizes a Preview.CreatedAt timestamp to UTC
// microsecond precision. PostgreSQL timestamptz stores microsecond resolution
// (truncating sub-microsecond nanoseconds on round-trip), so using UnixMicro
// ensures an entry populated from an in-memory Preview.CreatedAt matches the
// value read back from PostgreSQL on the very first warm hit.
func previewCacheTimestamp(t time.Time) int64 {
	return t.UTC().UnixMicro()
}

type nullPreviewDimsKey struct {
	resourceID uint
	previewID  uint
	createdAt  int64 // UTC microseconds via previewCacheTimestamp
}

type previewPixelDims struct {
	width  uint
	height uint
}

// nullPreviewDimsCache caches decoded pixel dimensions of canonical (0,0)
// Preview rows so thumbnail cache hits only need a metadata-only lookup (id,
// created_at) instead of reading the full (0,0) JPEG BLOB on every request.
type nullPreviewDimsCache struct {
	mu         sync.Mutex
	cache      *lru.Cache[nullPreviewDimsKey, previewPixelDims]
	byResource map[uint]nullPreviewDimsKey
}

func newNullPreviewDimsCache(max int) *nullPreviewDimsCache {
	c := &nullPreviewDimsCache{
		byResource: make(map[uint]nullPreviewDimsKey),
	}
	cache, err := lru.NewWithEvict(max, func(k nullPreviewDimsKey, _ previewPixelDims) {
		if cur, ok := c.byResource[k.resourceID]; ok && cur == k {
			delete(c.byResource, k.resourceID)
		}
	})
	if err != nil {
		return nil
	}
	c.cache = cache
	return c
}

func (c *nullPreviewDimsCache) get(resourceID, previewID uint, createdAt int64) (uint, uint, bool) {
	if c == nil || c.cache == nil {
		return 0, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	dims, ok := c.cache.Get(nullPreviewDimsKey{
		resourceID: resourceID,
		previewID:  previewID,
		createdAt:  createdAt,
	})
	if !ok {
		return 0, 0, false
	}
	return dims.width, dims.height, true
}

func (c *nullPreviewDimsCache) put(resourceID, previewID uint, createdAt int64, width, height uint) {
	if c == nil || c.cache == nil || width == 0 || height == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	k := nullPreviewDimsKey{
		resourceID: resourceID,
		previewID:  previewID,
		createdAt:  createdAt,
	}
	if prev, ok := c.byResource[resourceID]; ok && prev != k {
		c.cache.Remove(prev)
	}
	c.byResource[resourceID] = k
	c.cache.Add(k, previewPixelDims{width: width, height: height})
}

func (c *nullPreviewDimsCache) invalidateResource(resourceID uint) {
	if c == nil || c.cache == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.byResource[resourceID]; ok {
		delete(c.byResource, resourceID)
		c.cache.Remove(prev)
	}
}
