package application_context

import (
	"container/list"
	"sync"
	"time"
)

// The share server's rate limiter for note apps (docs/plans/2026-12-14-note-apps.md,
// "Limits"). It is in memory and per process: a deployment running several
// share-server processes gets that many times the budget.
//
// Only requests for a token and block that resolved are counted, because the
// caller consults it after resolving them. Unknown tokens therefore never create
// a key, and the map is bounded by real shared apps times visitor addresses; the
// hard cap (10 000 keys, least recently used evicted) is the backstop.

// NoteAppCallClass is what a request costs.
type NoteAppCallClass int

const (
	// NoteAppCallRead is info and list.
	NoteAppCallRead NoteAppCallClass = iota
	// NoteAppCallWrite is create, update and delete. A write is also a call.
	NoteAppCallWrite
	// NoteAppCallQuery is a query grant's run. A query is also a call.
	NoteAppCallQuery
	// NoteAppCallFrame is a frame load; it costs one call.
	NoteAppCallFrame
	// NoteAppCallHealth is a host health report. It has its own budget.
	NoteAppCallHealth
)

// Budgets per minute.
const (
	noteAppIPWrites     = 20
	noteAppIPCalls      = 120
	noteAppTokenWrites  = 300
	noteAppTokenCalls   = 600
	noteAppTokenQueries = 120
	noteAppTokenHealth  = 30

	noteAppLimiterWindow   = time.Minute
	noteAppLimiterIdle     = 10 * time.Minute
	noteAppLimiterMaxKeys  = 10000
	noteAppQueriesInFlight = 4
)

type noteAppBucket struct {
	key         string
	windowStart time.Time
	last        time.Time
	writes      int
	calls       int
	queries     int
	health      int
	elem        *list.Element
}

// roll starts a new window when the current one has ended.
func (b *noteAppBucket) roll(now time.Time) {
	if now.Sub(b.windowStart) >= noteAppLimiterWindow {
		b.windowStart = now
		b.writes, b.calls, b.queries, b.health = 0, 0, 0, 0
	}
}

// NoteAppLimiter holds the per-token and per-(token, address) buckets.
type NoteAppLimiter struct {
	now     func() time.Time
	maxKeys int

	mu      sync.Mutex
	buckets map[string]*noteAppBucket
	lru     *list.List // front is the most recently used
}

// NewNoteAppLimiter returns a limiter reading time from now (time.Now in
// production, a fake in tests).
func NewNoteAppLimiter(now func() time.Time) *NoteAppLimiter {
	if now == nil {
		now = time.Now
	}
	return &NoteAppLimiter{now: now, maxKeys: noteAppLimiterMaxKeys, buckets: map[string]*noteAppBucket{}, lru: list.New()}
}

func (l *NoteAppLimiter) keyCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// bucket returns the key's bucket, creating it (and evicting the least recently
// used key when full). Callers hold l.mu.
func (l *NoteAppLimiter) bucket(key string, now time.Time) *noteAppBucket {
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
		l.drop(oldest.Value.(*noteAppBucket))
	}
	b := &noteAppBucket{key: key, windowStart: now, last: now}
	b.elem = l.lru.PushFront(b)
	l.buckets[key] = b
	return b
}

func (l *NoteAppLimiter) drop(b *noteAppBucket) {
	l.lru.Remove(b.elem)
	delete(l.buckets, b.key)
}

// sweep drops keys idle for ten minutes. The least recently used key is at the
// back, so the walk stops at the first key that is still fresh.
func (l *NoteAppLimiter) sweep(now time.Time) {
	for e := l.lru.Back(); e != nil; e = l.lru.Back() {
		b := e.Value.(*noteAppBucket)
		if now.Sub(b.last) < noteAppLimiterIdle {
			return
		}
		l.drop(b)
	}
}

// Allow reports whether a request of the class from ip on token fits the
// budgets and, when it does, counts it. When it does not, nothing is counted
// and retryAfter is how long until the refusing window ends.
func (l *NoteAppLimiter) Allow(token, ip string, class NoteAppCallClass) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)

	tb := l.bucket("t\x00"+token, now)
	if class == NoteAppCallHealth {
		if tb.health >= noteAppTokenHealth {
			return false, tb.windowStart.Add(noteAppLimiterWindow).Sub(now)
		}
		tb.health++
		return true, 0
	}
	ib := l.bucket("i\x00"+token+"\x00"+RateLimitAddress(ip), now)

	isWrite := class == NoteAppCallWrite
	isQuery := class == NoteAppCallQuery
	refuse := func(b *noteAppBucket) (bool, time.Duration) {
		return false, b.windowStart.Add(noteAppLimiterWindow).Sub(now)
	}
	switch {
	case ib.calls >= noteAppIPCalls:
		return refuse(ib)
	case isWrite && ib.writes >= noteAppIPWrites:
		return refuse(ib)
	case tb.calls >= noteAppTokenCalls:
		return refuse(tb)
	case isWrite && tb.writes >= noteAppTokenWrites:
		return refuse(tb)
	case isQuery && tb.queries >= noteAppTokenQueries:
		return refuse(tb)
	}
	ib.calls++
	tb.calls++
	if isWrite {
		ib.writes++
		tb.writes++
	}
	if isQuery {
		tb.queries++
	}
	return true, 0
}

// AllowOp counts what a call's class costs beyond the call itself: a write's
// write budgets, a query's query budget. The call was already counted by an
// earlier Allow (before the body was read), so a read costs nothing more here
// and nothing is counted twice. When it refuses, nothing is counted.
func (l *NoteAppLimiter) AllowOp(token, ip string, class NoteAppCallClass) (ok bool, retryAfter time.Duration) {
	if class != NoteAppCallWrite && class != NoteAppCallQuery {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	tb := l.bucket("t\x00"+token, now)
	ib := l.bucket("i\x00"+token+"\x00"+RateLimitAddress(ip), now)
	refuse := func(b *noteAppBucket) (bool, time.Duration) {
		return false, b.windowStart.Add(noteAppLimiterWindow).Sub(now)
	}
	if class == NoteAppCallWrite {
		switch {
		case ib.writes >= noteAppIPWrites:
			return refuse(ib)
		case tb.writes >= noteAppTokenWrites:
			return refuse(tb)
		}
		ib.writes++
		tb.writes++
		return true, 0
	}
	if tb.queries >= noteAppTokenQueries {
		return refuse(tb)
	}
	tb.queries++
	return true, 0
}

// noteAppQuerySlots bounds the query calls running at once per token.
type noteAppQuerySlots struct {
	mu     sync.Mutex
	active map[string]int
}

func newNoteAppQuerySlots() *noteAppQuerySlots {
	return &noteAppQuerySlots{active: map[string]int{}}
}

func (s *noteAppQuerySlots) tokenCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.active)
}

// acquire takes a slot for key, or reports that all four are busy. The release
// func is idempotent.
func (s *noteAppQuerySlots) acquire(key string) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[key] >= noteAppQueriesInFlight {
		return nil, false
	}
	s.active[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.active[key] <= 1 {
				delete(s.active, key)
			} else {
				s.active[key]--
			}
		})
	}, true
}

// noteAppQuerySlotsDefault is shared by every dispatcher in the process.
var noteAppQuerySlotsDefault = newNoteAppQuerySlots()
