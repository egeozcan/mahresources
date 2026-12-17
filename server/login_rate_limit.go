package server

import (
	"container/list"
	"crypto/sha256"
	"strings"
	"sync"
	"time"
)

// loginRateLimiter throttles failed login attempts per client IP and target
// username using a sliding window. It is in-memory and per-process (sufficient
// for the single-binary deployment model); counters reset on restart. A nil
// limiter or a non-positive limit disables throttling entirely.
//
// The key table is bounded per kind (loginRateLimiterMaxKeys each for IP keys
// and for username keys) so it cannot grow without limit, and a table full of
// completed attempts never refuses a client it has no record of (#173):
//   - IP keys are evicted least recently used first. An attacker who controls
//     many addresses can flush IP state, but cannot lock anyone out. A key
//     with a reservation in flight is pinned and cannot be evicted, so when
//     every tracked IP key is pinned (25,000 attempts in flight at once) a new
//     address is refused with 429 until one of them completes.
//   - Live username keys are never evicted, so an account under attack keeps
//     its limit. Only an expired one makes room; when none has expired a new
//     username is admitted untracked and is limited by its IP key alone.
const loginRateLimiterMaxKeys = 25000

// loginRateLimiterSweepInterval bounds how often a full username table is
// swept for expired keys behind a live front entry.
const loginRateLimiterSweepInterval = time.Second

const (
	loginKeyOther byte = iota
	loginKeyIP
	loginKeyUsername
)

// loginRateLimitKey retains only a key kind and a fixed-size digest. In
// particular, attacker-controlled X-Forwarded-For values and usernames cannot
// make the bounded key map retain unbounded string memory.
type loginRateLimitKey [1 + sha256.Size]byte

type loginAttemptRecord struct {
	at            time.Time
	reservationID uint64 // zero once the reservation has completed as a failure
}

// loginKeyState is one tracked key: its attempts and its place in the recency
// list of its kind (front = least recently charged). A key with a reservation
// in flight (pending > 0) is pinned: it is not in the list (elem is nil) until
// its last pending record resolves, so the front of the list is always
// eviction-eligible and eviction never walks past pinned keys.
type loginKeyState struct {
	records []loginAttemptRecord
	pending int
	elem    *list.Element
}

type loginRateLimiter struct {
	limit   int
	window  time.Duration
	maxKeys int // per key kind
	now     func() time.Time

	mu                sync.Mutex
	fails             map[loginRateLimitKey]*loginKeyState
	ipOrder           *list.List // unpinned IP (and unprefixed) keys, least recently charged first
	userOrder         *list.List // unpinned username keys, least recently charged first
	ipKeys            int        // tracked IP keys, pinned or not
	userKeys          int        // tracked username keys, pinned or not
	nextUserSweepAt   time.Time
	nextReservationID uint64
	onEvictVisit      func() // test hook: called once for each key an eviction looks at
	onSweepVisit      func() // test hook: called once for each key a username sweep looks at
}

type loginReservation struct {
	limiter *loginRateLimiter
	id      uint64
	keys    []loginRateLimitKey
	once    sync.Once
}

func newLoginRateLimiter(limit int, window time.Duration) *loginRateLimiter {
	return &loginRateLimiter{
		limit:     limit,
		window:    window,
		maxKeys:   loginRateLimiterMaxKeys,
		now:       time.Now,
		fails:     make(map[loginRateLimitKey]*loginKeyState),
		ipOrder:   list.New(),
		userOrder: list.New(),
	}
}

// reserve atomically checks and occupies capacity for every key. Holding the
// reservation while authentication runs prevents concurrent requests from all
// passing a separate check before any of them records its failure.
func (l *loginRateLimiter) reserve(rawKeys []string) (*loginReservation, bool) {
	if l == nil || l.limit <= 0 {
		return &loginReservation{}, true
	}

	keys := fixedLoginKeys(rawKeys)
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	for _, key := range keys {
		if l.countLockedAt(key, now) >= l.limit {
			return nil, false
		}
	}

	tracked := make([]loginRateLimitKey, 0, len(keys))
	for _, key := range keys {
		if _, exists := l.fails[key]; exists {
			tracked = append(tracked, key)
			continue
		}
		if key[0] == loginKeyUsername {
			if l.userKeys < l.maxKeys || l.evictExpiredUserLocked(now) {
				tracked = append(tracked, key)
			}
			continue
		}
		if l.ipKeys < l.maxKeys || l.evictLeastRecentLocked(l.ipOrder, keys) {
			tracked = append(tracked, key)
			continue
		}
		// Overload: every tracked IP key has an authentication in flight (none
		// is eviction-eligible), so there is no room to track this client.
		return nil, false
	}

	l.nextReservationID++
	if l.nextReservationID == 0 {
		l.nextReservationID++
	}
	id := l.nextReservationID
	for _, key := range tracked {
		l.appendLocked(key, loginAttemptRecord{at: now, reservationID: id})
	}
	return &loginReservation{limiter: l, id: id, keys: tracked}, true
}

// appendLocked charges a pending reservation record to key, creating the key if
// needed, and pins it (takes it out of the recency list) until the reservation
// resolves. Caller must hold l.mu.
func (l *loginRateLimiter) appendLocked(key loginRateLimitKey, record loginAttemptRecord) {
	state := l.fails[key]
	if state == nil {
		state = &loginKeyState{}
		l.fails[key] = state
		if key[0] == loginKeyUsername {
			l.userKeys++
		} else {
			l.ipKeys++
		}
	}
	if state.elem != nil {
		l.orderFor(key).Remove(state.elem)
		state.elem = nil
	}
	state.pending++
	state.records = append(state.records, record)
}

func (l *loginRateLimiter) orderFor(key loginRateLimitKey) *list.List {
	if key[0] == loginKeyUsername {
		return l.userOrder
	}
	return l.ipOrder
}

// setRecordsLocked stores a key's remaining records, dropping the key when
// none are left. A key whose last pending record is gone re-enters the recency
// list as most recently charged. Caller must hold l.mu.
func (l *loginRateLimiter) setRecordsLocked(key loginRateLimitKey, records []loginAttemptRecord) {
	state := l.fails[key]
	if state == nil {
		return
	}
	if len(records) == 0 {
		if state.elem != nil {
			l.orderFor(key).Remove(state.elem)
		}
		delete(l.fails, key)
		if key[0] == loginKeyUsername {
			l.userKeys--
		} else {
			l.ipKeys--
		}
		return
	}
	state.records = records
	state.pending = pendingRecords(records)
	if state.pending == 0 && state.elem == nil {
		state.elem = l.orderFor(key).PushBack(key)
	}
}

// evictLeastRecentLocked drops the least recently charged key of order, skipping
// the keys of the current request (protect, at most a couple). Keys with an
// authentication in flight are not in the list, so this is O(1). It returns
// false when the list is empty or holds only protected keys, i.e. every tracked
// key is pinned.
func (l *loginRateLimiter) evictLeastRecentLocked(order *list.List, protect []loginRateLimitKey) bool {
	for e := order.Front(); e != nil; e = e.Next() {
		if l.onEvictVisit != nil {
			l.onEvictVisit()
		}
		key := e.Value.(loginRateLimitKey)
		if containsLoginKey(protect, key) {
			continue
		}
		l.setRecordsLocked(key, nil)
		return true
	}
	return false
}

// evictExpiredUserLocked frees a username key whose failures have all left the
// window. Live username keys are never evicted. The front (least recently
// charged) key is checked first; recency is not expiry order (an abandoned
// reservation restores no earlier position), so when the front is live the
// whole list is swept for expired keys, at most once per
// loginRateLimiterSweepInterval.
func (l *loginRateLimiter) evictExpiredUserLocked(now time.Time) bool {
	front := l.userOrder.Front()
	if front == nil {
		return false
	}
	if l.onEvictVisit != nil {
		l.onEvictVisit()
	}
	if l.countLockedAt(front.Value.(loginRateLimitKey), now) == 0 {
		return true
	}
	if now.Before(l.nextUserSweepAt) {
		return false
	}
	l.nextUserSweepAt = now.Add(loginRateLimiterSweepInterval)
	for e := l.userOrder.Front(); e != nil; {
		next := e.Next()
		if l.onSweepVisit != nil {
			l.onSweepVisit()
		}
		l.countLockedAt(e.Value.(loginRateLimitKey), now)
		e = next
	}
	return l.userKeys < l.maxKeys
}

func containsLoginKey(keys []loginRateLimitKey, key loginRateLimitKey) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

func pendingRecords(records []loginAttemptRecord) int {
	n := 0
	for _, record := range records {
		if record.reservationID != 0 {
			n++
		}
	}
	return n
}

// complete resolves a reservation exactly once. A failure becomes an in-window
// attempt on every key. A success releases the pending reservation and clears
// historical failures only for the successfully authenticated username; IP
// failures remain so logging into another account cannot reset an attacker's IP.
func (r *loginReservation) complete(success bool) {
	if r == nil {
		return
	}
	r.once.Do(func() {
		if r.limiter != nil {
			r.limiter.complete(r.id, r.keys, success)
		}
	})
}

// abandon resolves a reservation as "never judged". The pending record is
// dropped without becoming an in-window failure and without clearing prior
// failures. Used when authentication could not be completed for an
// infrastructure reason, so database contention neither locks out an account
// whose password was never mistyped nor resets an attacker's accumulated
// attempts.
func (r *loginReservation) abandon() {
	if r == nil {
		return
	}
	r.once.Do(func() {
		if r.limiter != nil {
			r.limiter.abandon(r.id, r.keys)
		}
	})
}

func (l *loginRateLimiter) abandon(id uint64, keys []loginRateLimitKey) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, key := range keys {
		state := l.fails[key]
		if state == nil {
			continue
		}
		kept := state.records[:0]
		for _, record := range state.records {
			if record.reservationID == id {
				continue
			}
			kept = append(kept, record)
		}
		l.setRecordsLocked(key, kept)
	}
}

func (l *loginRateLimiter) complete(id uint64, keys []loginRateLimitKey, success bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	for _, key := range keys {
		state := l.fails[key]
		if state == nil {
			continue
		}
		kept := state.records[:0]
		for _, record := range state.records {
			if record.reservationID == id {
				if success {
					continue
				}
				record.at = now
				record.reservationID = 0
			}
			if success && key[0] == loginKeyUsername && record.reservationID == 0 {
				continue
			}
			kept = append(kept, record)
		}
		l.setRecordsLocked(key, kept)
	}
}

func fixedLoginKeys(rawKeys []string) []loginRateLimitKey {
	unique := make([]loginRateLimitKey, 0, len(rawKeys))
	seen := make(map[loginRateLimitKey]struct{}, len(rawKeys))
	for _, rawKey := range rawKeys {
		if rawKey == "" {
			continue
		}
		kind := loginKeyOther
		material := rawKey
		switch {
		case strings.HasPrefix(rawKey, "ip:"):
			kind = loginKeyIP
			material = strings.TrimPrefix(rawKey, "ip:")
		case strings.HasPrefix(rawKey, "user:"):
			kind = loginKeyUsername
			material = strings.TrimPrefix(rawKey, "user:")
		}
		digest := sha256.Sum256([]byte(material))
		var key loginRateLimitKey
		key[0] = kind
		copy(key[1:], digest[:])
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, key)
	}
	return unique
}

// countLockedAt prunes completed failures outside the window and returns the
// live attempt count. Pending reservations never expire before completion.
// Caller must hold l.mu.
func (l *loginRateLimiter) countLockedAt(key loginRateLimitKey, now time.Time) int {
	state := l.fails[key]
	if state == nil {
		return 0
	}
	cutoff := now.Add(-l.window)
	kept := state.records[:0]
	for _, record := range state.records {
		if record.reservationID != 0 || record.at.After(cutoff) {
			kept = append(kept, record)
		}
	}
	l.setRecordsLocked(key, kept)
	return len(kept)
}
