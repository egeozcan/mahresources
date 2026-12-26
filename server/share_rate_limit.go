package server

import (
	"container/list"
	"net/http"
	"strconv"
	"sync"
	"time"

	"mahresources/application_context"
)

// shareRateLimiter bounds anonymous traffic on the public share server's
// non-app routes (and invalid-token probes across all share routes). Note-app
// calls, frames and health reports keep their own per-op budgets in
// application_context.NoteAppLimiter.
//
// Keys are bounded by an LRU cap with idle sweep, and IPv6 addresses are masked
// to /64 via application_context.RateLimitAddress so rotating within one
// allocation neither bypasses limits nor evicts other visitors' buckets.
type shareRateLimiter struct {
	now     func() time.Time
	maxKeys int

	mu      sync.Mutex
	buckets map[string]*shareRateBucket
	lru     *list.List
}

const (
	shareRateWindow  = time.Minute
	shareRateIdle    = 10 * time.Minute
	shareRateMaxKeys = 10000

	// Per-minute budgets on legacy share routes.
	shareIPReadsPerMin          = 300 // covers large image galleries without tripping
	shareIPMissesPerMin         = 60  // unknown-token probes per IP/64
	shareIPStateWritesPerMin    = 30  // anonymous todo writes per (token, IP/64)
	shareTokenStateWritesPerMin = 120 // anonymous todo writes per token
	shareIPCalendarPerMin       = 60  // calendar fetches per (token, IP/64)
	shareTokenCalendarPerMin    = 300 // calendar fetches per token
)

type shareRateBucket struct {
	key         string
	windowStart time.Time
	last        time.Time
	count       int
	elem        *list.Element
}

func (b *shareRateBucket) roll(now time.Time) {
	if now.Sub(b.windowStart) >= shareRateWindow {
		b.windowStart = now
		b.count = 0
	}
}

func newShareRateLimiter(now func() time.Time) *shareRateLimiter {
	if now == nil {
		now = time.Now
	}
	return &shareRateLimiter{
		now:     now,
		maxKeys: shareRateMaxKeys,
		buckets: make(map[string]*shareRateBucket),
		lru:     list.New(),
	}
}

func (l *shareRateLimiter) bucket(key string, now time.Time) *shareRateBucket {
	if b, ok := l.buckets[key]; ok {
		b.last = now
		l.lru.MoveToFront(b.elem)
		b.roll(now)
		return b
	}
	for len(l.buckets) >= l.maxKeys {
		oldest := l.lru.Back()
		if oldest == nil {
			break
		}
		l.drop(oldest.Value.(*shareRateBucket))
	}
	b := &shareRateBucket{key: key, windowStart: now, last: now}
	b.elem = l.lru.PushFront(b)
	l.buckets[key] = b
	return b
}

func (l *shareRateLimiter) drop(b *shareRateBucket) {
	l.lru.Remove(b.elem)
	delete(l.buckets, b.key)
}

func (l *shareRateLimiter) sweep(now time.Time) {
	for e := l.lru.Back(); e != nil; e = l.lru.Back() {
		b := e.Value.(*shareRateBucket)
		if now.Sub(b.last) < shareRateIdle {
			return
		}
		l.drop(b)
	}
}

func (l *shareRateLimiter) allowSingle(key string, limit int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)

	b := l.bucket(key, now)
	if b.count >= limit {
		return false, b.windowStart.Add(shareRateWindow).Sub(now)
	}
	b.count++
	return true, 0
}

func (l *shareRateLimiter) allowPair(ipKey string, ipLimit int, tokenKey string, tokenLimit int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)

	ib := l.bucket(ipKey, now)
	tb := l.bucket(tokenKey, now)
	if ib.count >= ipLimit {
		return false, ib.windowStart.Add(shareRateWindow).Sub(now)
	}
	if tb.count >= tokenLimit {
		return false, tb.windowStart.Add(shareRateWindow).Sub(now)
	}
	ib.count++
	tb.count++
	return true, 0
}

// AllowRead limits shared note page and resource reads per IP/64.
func (l *shareRateLimiter) AllowRead(ip string) (bool, time.Duration) {
	addr := application_context.RateLimitAddress(ip)
	return l.allowSingle("r\x00"+addr, shareIPReadsPerMin)
}

// AllowBlockState limits anonymous todo block state writes per (token, IP/64)
// and per token.
func (l *shareRateLimiter) AllowBlockState(token, ip string) (bool, time.Duration) {
	addr := application_context.RateLimitAddress(ip)
	return l.allowPair(
		"sw\x00"+token+"\x00"+addr, shareIPStateWritesPerMin,
		"st\x00"+token, shareTokenStateWritesPerMin,
	)
}

// AllowCalendar limits calendar event requests per (token, IP/64) and per token.
func (l *shareRateLimiter) AllowCalendar(token, ip string) (bool, time.Duration) {
	addr := application_context.RateLimitAddress(ip)
	return l.allowPair(
		"cw\x00"+token+"\x00"+addr, shareIPCalendarPerMin,
		"ct\x00"+token, shareTokenCalendarPerMin,
	)
}

// CheckMissAllowed reports whether ip is still below the invalid-token probe
// budget without consuming a slot. Callers consult this before hitting the DB,
// then call RecordMiss only if the token lookup actually missed.
func (l *shareRateLimiter) CheckMissAllowed(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)

	key := "m\x00" + application_context.RateLimitAddress(ip)
	b, ok := l.buckets[key]
	if !ok {
		return true, 0
	}
	b.last = now
	l.lru.MoveToFront(b.elem)
	b.roll(now)
	if b.count >= shareIPMissesPerMin {
		return false, b.windowStart.Add(shareRateWindow).Sub(now)
	}
	return true, 0
}

// RecordMiss records one failed share-token lookup for ip.
func (l *shareRateLimiter) RecordMiss(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)

	key := "m\x00" + application_context.RateLimitAddress(ip)
	b := l.bucket(key, now)
	b.count++
}

func writeShareRateLimited(w http.ResponseWriter, retry time.Duration) {
	secs := int((retry + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	http.Error(w, "Too many requests", http.StatusTooManyRequests)
}
