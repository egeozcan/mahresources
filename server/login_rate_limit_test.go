package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mahresources/application_context"
)

// Per-account throttling: the same username brute-forced from rotating IPs is
// still blocked once the per-user key hits the limit.
func TestLoginRateLimiter_PerUsernameAcrossIPs(t *testing.T) {
	l := newLoginRateLimiter(3, time.Hour)
	for i, ip := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		attempt, ok := l.reserve(loginKeys(ip, "victim"))
		if !ok {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
		attempt.complete(false)
	}
	// A 4th attempt from a brand-new IP is blocked by the per-username key.
	if _, ok := l.reserve(loginKeys("4.4.4.4", "victim")); ok {
		t.Fatalf("per-username limit should block across rotating IPs")
	}
	// A different account from a fresh IP is unaffected.
	attempt, ok := l.reserve(loginKeys("9.9.9.9", "other"))
	if !ok {
		t.Fatalf("a different account from a fresh IP should be allowed")
	}
	attempt.complete(true)
}

func TestLoginRateLimiter_ConcurrentReservations(t *testing.T) {
	l := newLoginRateLimiter(3, time.Hour)
	const competitors = 20

	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(competitors)
	var checked sync.WaitGroup
	checked.Add(competitors)
	var done sync.WaitGroup
	done.Add(competitors)
	var granted atomic.Int32

	for i := 0; i < competitors; i++ {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			attempt, ok := l.reserve([]string{"ip:shared", "user:victim"})
			if ok {
				granted.Add(1)
			}
			checked.Done()
			checked.Wait()
			if ok {
				attempt.complete(false)
			}
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()

	if got := granted.Load(); got > 3 {
		t.Fatalf("granted %d concurrent reservations with limit 3", got)
	}
}

func TestLoginRateLimiter_SuccessfulOtherAccountPreservesIPFailures(t *testing.T) {
	l := newLoginRateLimiter(4, time.Hour)
	for i := 0; i < 3; i++ {
		attempt, ok := l.reserve(loginKeys("1.2.3.4", "victim"))
		if !ok {
			t.Fatalf("victim failure %d should be reserved", i+1)
		}
		attempt.complete(false)
	}

	attacker, ok := l.reserve(loginKeys("1.2.3.4", "attacker"))
	if !ok {
		t.Fatal("attacker's valid login should be allowed before the limit")
	}
	attacker.complete(true)

	lastFailure, ok := l.reserve(loginKeys("1.2.3.4", "another-victim"))
	if !ok {
		t.Fatal("fourth failed attempt should be reserved")
	}
	lastFailure.complete(false)
	if _, ok := l.reserve(loginKeys("1.2.3.4", "different-victim")); ok {
		t.Fatal("successful login to another account must not clear the IP's failures")
	}
}

func TestLoginRateLimiter_BoundsKeys(t *testing.T) {
	l := newLoginRateLimiter(100, time.Hour)
	l.maxKeys = 10
	base := time.Unix(1_700_000_000, 0)
	now := base
	l.now = func() time.Time { return now }

	for i := 0; i < 100; i++ {
		attempt, ok := l.reserve([]string{fmt.Sprintf("ip:%d", i)})
		if !ok {
			t.Fatalf("untracked key %d refused at capacity; the least recently used key should make room", i)
		}
		attempt.complete(false)
	}

	l.mu.Lock()
	got := len(l.fails)
	l.mu.Unlock()
	if got != l.maxKeys {
		t.Fatalf("tracked %d keys, want the configured bound %d", got, l.maxKeys)
	}
	// The newest keys are the ones kept: the last one is still charged.
	for i := 1; i < 100; i++ {
		attempt, ok := l.reserve([]string{"ip:99"})
		if !ok {
			t.Fatalf("ip:99 refused after %d attempts with limit 100", i)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve([]string{"ip:99"}); ok {
		t.Fatal("a tracked key must still be throttled at its limit")
	}
}

func TestLoginRateLimiter_BoundsKeysRetainsPendingReservations(t *testing.T) {
	l := newLoginRateLimiter(2, time.Hour)
	l.maxKeys = 1
	base := time.Unix(1_700_000_000, 0)
	now := base
	l.now = func() time.Time { return now }

	pending, ok := l.reserve([]string{"ip:pending"})
	if !ok {
		t.Fatal("initial reservation should be admitted")
	}
	now = base.Add(2 * time.Hour)
	if _, ok := l.reserve([]string{"ip:fresh"}); ok {
		t.Fatal("capacity sweep must not evict an active reservation")
	}
	pending.complete(true)
	fresh, ok := l.reserve([]string{"ip:fresh"})
	if !ok {
		t.Fatal("fresh key should be admitted after the active reservation completes")
	}
	fresh.complete(true)
}

// Database contention is not a wrong password. Charging it to the limiter would
// let a stall lock out an account nobody attacked; clearing prior failures would
// let an attacker wipe their own record by inducing one.
func TestLoginRateLimiter_UnavailableAttemptIsNeitherFailureNorSuccess(t *testing.T) {
	l := newLoginRateLimiter(2, time.Hour)
	keys := []string{"ip:1.2.3.4", "user:victim"}

	if _, _, err := runLoginAttempt(l, keys, func() error {
		return application_context.ErrInvalidCredentials
	}); err == nil {
		t.Fatal("a credential failure should surface as an error")
	}
	if _, _, err := runLoginAttempt(l, keys, func() error {
		return application_context.ErrLoginUnavailable
	}); !errors.Is(err, application_context.ErrLoginUnavailable) {
		t.Fatalf("unavailable attempt err=%v, want ErrLoginUnavailable", err)
	}

	// One real failure was recorded, so with a limit of two there is still room.
	// Had the stall counted, this reservation would be refused.
	attempt, ok := l.reserve(keys)
	if !ok {
		t.Fatal("a database stall must not consume the account's login attempts")
	}
	attempt.complete(false)
	if _, ok := l.reserve(keys); ok {
		t.Fatal("two recorded failures should exhaust the limit")
	}

	// And it must not have erased the failure that came before it.
	fresh := newLoginRateLimiter(1, time.Hour)
	if _, _, err := runLoginAttempt(fresh, keys, func() error {
		return application_context.ErrInvalidCredentials
	}); err == nil {
		t.Fatal("a credential failure should surface as an error")
	}
	runLoginAttempt(fresh, keys, func() error { return application_context.ErrLoginUnavailable })
	if _, ok := fresh.reserve(keys); ok {
		t.Fatal("a database stall must not clear an attacker's accumulated failures")
	}
}

// Contention is only the reachable half. Every other way authentication can fail
// without reaching a verdict — a dropped connection, an exhausted pool, a failed
// random read — is equally not a wrong password, and the classifier must default
// that way for failure modes that do not exist yet.
func TestLoginRateLimiter_OnlyCredentialVerdictsAreCharged(t *testing.T) {
	keys := []string{"ip:1.2.3.4", "user:victim"}

	for _, verdict := range []error{application_context.ErrInvalidCredentials, application_context.ErrUserDisabled} {
		l := newLoginRateLimiter(1, time.Hour)
		if _, _, err := runLoginAttempt(l, keys, func() error { return verdict }); !errors.Is(err, verdict) {
			t.Fatalf("verdict err=%v, want %v", err, verdict)
		}
		if _, ok := l.reserve(keys); ok {
			t.Fatalf("%v is a decision about the credential and must be charged", verdict)
		}
	}

	l := newLoginRateLimiter(1, time.Hour)
	outcome, _, err := runLoginAttempt(l, keys, func() error { return errors.New("connection reset by peer") })
	if err == nil {
		t.Fatal("an infrastructure failure should still surface as an error")
	}
	if outcome != loginBroken {
		t.Fatalf("unrecognized failure outcome=%v, want loginBroken", outcome)
	}
	if _, ok := l.reserve(keys); !ok {
		t.Fatal("an infrastructure failure must not consume the account's login attempts")
	}
}

func TestLoginRateLimiter_PanicCompletesReservationAsFailure(t *testing.T) {
	l := newLoginRateLimiter(1, time.Hour)
	l.maxKeys = 1
	base := time.Unix(1_700_000_000, 0)
	now := base
	l.now = func() time.Time { return now }

	panicValue := &struct{ message string }{"authentication panic"}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		runLoginAttempt(l, []string{"ip:panic"}, func() error {
			panic(panicValue)
		})
	}()
	if recovered != panicValue {
		t.Fatalf("panic did not propagate unchanged: got %#v, want %#v", recovered, panicValue)
	}

	if _, ok := l.reserve([]string{"ip:panic"}); ok {
		t.Fatal("a panicked authentication must convert its reservation to a failure")
	}
	now = base.Add(2 * time.Hour)
	fresh, ok := l.reserve([]string{"ip:fresh"})
	if !ok {
		t.Fatal("the converted failure should expire and release bounded key capacity")
	}
	fresh.complete(true)
}

func TestLoginRateLimiter_VeryLongUsernameUsesFixedSizeKeys(t *testing.T) {
	l := newLoginRateLimiter(2, time.Hour)
	username := strings.Repeat("Ab", 128*1024)

	first, ok := l.reserve(loginKeys("1.1.1.1", "  "+username+"  "))
	if !ok {
		t.Fatal("first long-username attempt should be admitted")
	}
	first.complete(false)
	second, ok := l.reserve(loginKeys("2.2.2.2", strings.ToLower(username)))
	if !ok {
		t.Fatal("normalized long-username attempt should share the account key")
	}
	second.complete(false)
	if _, ok := l.reserve(loginKeys("3.3.3.3", username)); ok {
		t.Fatal("ordinary per-account throttling must apply to a very long username")
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	for key := range l.fails {
		if got := len(key); got != 33 {
			t.Fatalf("retained login key is %d bytes, want fixed 33-byte kind+SHA-256 key", got)
		}
	}
}

// Making room at capacity must not scan the whole key table: each admission
// evicts from the front of a recency list.
func TestLoginRateLimiter_CapacityEvictionDoesNotScanTheTable(t *testing.T) {
	l := newLoginRateLimiter(100, time.Hour)
	l.maxKeys = 64
	base := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return base }
	var visits int
	l.onEvictVisit = func() { visits++ }

	for i := 0; i < l.maxKeys; i++ {
		attempt, ok := l.reserve([]string{fmt.Sprintf("ip:full-%d", i)})
		if !ok {
			t.Fatalf("key %d should fill available capacity", i)
		}
		attempt.complete(false)
	}
	for i := 0; i < 20; i++ {
		attempt, ok := l.reserve([]string{fmt.Sprintf("ip:new-%d", i)})
		if !ok {
			t.Fatalf("new key %d refused at capacity", i)
		}
		attempt.complete(false)
	}
	if visits > 20 {
		t.Fatalf("20 admissions at capacity visited %d entries, want at most one each", visits)
	}
}

// Keys with an authentication in flight are pinned outside the recency list, so
// a pending prefix at the front of the old order cannot make each admission
// walk past it.
func TestLoginRateLimiter_PendingPrefixDoesNotSlowEviction(t *testing.T) {
	l := newLoginRateLimiter(100, time.Hour)
	l.maxKeys = 64
	base := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return base }
	var visits int
	l.onEvictVisit = func() { visits++ }

	var pending []*loginReservation
	for i := 0; i < l.maxKeys; i++ {
		attempt, ok := l.reserve([]string{fmt.Sprintf("ip:full-%d", i)})
		if !ok {
			t.Fatalf("key %d should fill available capacity", i)
		}
		if i < l.maxKeys/2 {
			pending = append(pending, attempt) // oldest half stays in flight
		} else {
			attempt.complete(false)
		}
	}
	for i := 0; i < 20; i++ {
		before := visits
		attempt, ok := l.reserve([]string{fmt.Sprintf("ip:new-%d", i)})
		if !ok {
			t.Fatalf("new key %d refused at capacity with evictable keys available", i)
		}
		attempt.complete(false)
		if got := visits - before; got > 1 {
			t.Fatalf("admission %d visited %d entries, want at most 1", i, got)
		}
	}
	for _, p := range pending {
		p.complete(false)
	}
}

// When every IP key is in flight there is nothing to evict: the new client is
// refused, and the refusal costs O(1), not a walk of the whole table.
func TestLoginRateLimiter_AllPendingRefusesNewIPKeyInConstantTime(t *testing.T) {
	l := newLoginRateLimiter(100, time.Hour)
	l.maxKeys = 64
	base := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return base }
	var visits int
	l.onEvictVisit = func() { visits++ }

	var pending []*loginReservation
	for i := 0; i < l.maxKeys; i++ {
		attempt, ok := l.reserve([]string{fmt.Sprintf("ip:full-%d", i)})
		if !ok {
			t.Fatalf("key %d should fill available capacity", i)
		}
		pending = append(pending, attempt)
	}
	if _, ok := l.reserve([]string{"ip:newcomer"}); ok {
		t.Fatal("a new IP key was admitted although every tracked key is in flight")
	}
	if visits > 1 {
		t.Fatalf("refusal visited %d entries, want at most 1", visits)
	}
	pending[0].complete(false)
	if attempt, ok := l.reserve([]string{"ip:newcomer"}); !ok {
		t.Fatal("a resolved key should be evictable again")
	} else {
		attempt.complete(false)
	}
	for _, p := range pending[1:] {
		p.complete(false)
	}
}

// Recency is not expiry order: an abandoned reservation moves a username to the
// back without restoring its earlier failures' position, so an expired key can
// sit behind a live front entry. The full-table admission still reclaims it,
// but sweeps at most once per interval.
func TestLoginRateLimiter_ExpiredUsernameBehindLiveFrontIsReclaimed(t *testing.T) {
	l := newLoginRateLimiter(5, 10*time.Second)
	l.maxKeys = 2
	base := time.Unix(1_700_000_000, 0)
	now := base
	l.now = func() time.Time { return now }
	var sweepVisits int
	l.onSweepVisit = func() { sweepVisits++ }

	fail := func(ip, user string) {
		t.Helper()
		attempt, ok := l.reserve([]string{"ip:" + ip, "user:" + user})
		if !ok {
			t.Fatalf("attempt for %s refused", user)
		}
		attempt.complete(false)
	}
	fail("1", "old") // fails at t=0, expires at t=10
	now = base.Add(5 * time.Second)
	fail("2", "live") // fails at t=5, expires at t=15
	// Reserving then abandoning "old" moves it behind "live" without
	// refreshing its t=0 failure.
	attempt, ok := l.reserve([]string{"ip:3", "user:old"})
	if !ok {
		t.Fatal("reserve for old refused")
	}
	attempt.abandon()

	tracked := func(user string) bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		_, ok := l.fails[fixedLoginKeys([]string{"user:" + user})[0]]
		return ok
	}

	now = base.Add(11 * time.Second) // "old" expired, "live" (front) still live
	fail("4", "fresh1")
	if !tracked("fresh1") {
		t.Fatal("an expired username behind a live front key was not reclaimed for a new username")
	}
	if tracked("old") {
		t.Fatal("the expired username should have been dropped")
	}
	if !tracked("live") {
		t.Fatal("a live username must never be evicted")
	}
	if sweepVisits == 0 {
		t.Fatal("expected the reclaim to sweep the username list")
	}

	// Table is full of live keys again; a second admission in the same second
	// must not sweep again and admits the new username untracked.
	swept := sweepVisits
	fail("5", "fresh2")
	if sweepVisits != swept {
		t.Fatalf("second full-table admission within the interval swept %d more entries", sweepVisits-swept)
	}
	if tracked("fresh2") {
		t.Fatal("no slot was reclaimable, so the new username should be admitted untracked")
	}

	now = now.Add(2 * loginRateLimiterSweepInterval)
	fail("6", "fresh3")
	if sweepVisits == swept {
		t.Fatal("a later admission after the interval should sweep again")
	}
}

// A full key table must not lock fresh clients out of login (#173), and the
// per-account key of an account under attack survives the churn of IP keys.
func TestLoginRateLimiter_FullTableAdmitsFreshClientsAndKeepsAccountLimits(t *testing.T) {
	l := newLoginRateLimiter(3, time.Hour)
	l.maxKeys = 12
	base := time.Unix(1_700_000_000, 0)
	l.now = func() time.Time { return base }

	for i := 1; i <= 3; i++ {
		attempt, ok := l.reserve(loginKeys(fmt.Sprintf("198.51.100.%d", i), "victim"))
		if !ok {
			t.Fatalf("victim attempt %d refused", i)
		}
		attempt.complete(false)
	}
	// Fill the table with failures from distinct /64s and made-up usernames.
	for i := 0; i < 200; i++ {
		ip := fmt.Sprintf("2001:db8:%x::1", i)
		attempt, ok := l.reserve(loginKeys(ip, fmt.Sprintf("fake-%d", i)))
		if !ok {
			t.Fatalf("attacker attempt %d refused; the table should evict rather than fail closed", i)
		}
		attempt.complete(false)
	}

	attempt, ok := l.reserve(loginKeys("203.0.113.50", "admin"))
	if !ok {
		t.Fatal("a fresh client with the correct password was locked out by a full key table")
	}
	attempt.complete(true)
	if _, ok := l.reserve(loginKeys("203.0.113.51", "victim")); ok {
		t.Fatal("an account at its limit must stay throttled while the table is full")
	}
}

// One IPv6 allocation (a /64) is one client for the per-IP bucket (#168).
func TestLoginRateLimiter_IPv6KeyedBySlash64(t *testing.T) {
	l := newLoginRateLimiter(3, time.Hour)
	for i := 1; i <= 3; i++ {
		attempt, ok := l.reserve(loginKeys(fmt.Sprintf("2001:db8:1:2::%d", i), fmt.Sprintf("user%d", i)))
		if !ok {
			t.Fatalf("attempt %d should be allowed", i)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve(loginKeys("2001:db8:1:2:ffff::4", "user4")); ok {
		t.Fatal("a fourth address in the same /64 must share the exhausted IP bucket")
	}
	attempt, ok := l.reserve(loginKeys("2001:db8:1:3::1", "user5"))
	if !ok {
		t.Fatal("an address in a different /64 must have its own bucket")
	}
	attempt.complete(false)

	// An IPv4 address and its IPv4-mapped form are one client.
	for i := 0; i < 3; i++ {
		attempt, ok := l.reserve(loginKeys("192.0.2.9", fmt.Sprintf("v4user%d", i)))
		if !ok {
			t.Fatalf("v4 attempt %d should be allowed", i)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve(loginKeys("::ffff:192.0.2.9", "v4user4")); ok {
		t.Fatal("the IPv4-mapped form must share the IPv4 bucket")
	}

	// The same holds for a trusted proxy's rightmost IPv6 hop.
	req := func(xff string) *http.Request {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = "127.0.0.1:1111"
		r.Header.Set("X-Forwarded-For", xff)
		return r
	}
	for i := 1; i <= 3; i++ {
		attempt, ok := l.reserve(loginKeys(clientIP(req(fmt.Sprintf("2001:db8:7::%x", i)), true), fmt.Sprintf("p%d", i)))
		if !ok {
			t.Fatalf("proxied attempt %d should be allowed", i)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve(loginKeys(clientIP(req("2001:db8:7::e"), true), "p4")); ok {
		t.Fatal("proxied addresses in one /64 must share the IP bucket")
	}
}

// clientIP ignores X-Forwarded-For unless trustProxy is set, and when it is set
// trusts only the rightmost entry (the hop the proxy itself appended), validated
// as an IP.
func TestClientIP_XFFTrust(t *testing.T) {
	cases := []struct {
		name   string
		remote string
		lines  []string
		trust  bool
		want   string
	}{
		{"untrusted ignores XFF", "10.0.0.5:1111", []string{"1.2.3.4"}, false, "10.0.0.5"},
		{"single entry", "127.0.0.1:1111", []string{"1.2.3.4"}, true, "1.2.3.4"},
		{"rightmost wins", "127.0.0.1:1111", []string{"6.6.6.6, 203.0.113.9"}, true, "203.0.113.9"},
		{"separate header lines", "127.0.0.1:1111", []string{"6.6.6.6", "203.0.113.9"}, true, "203.0.113.9"},
		{"trailing empty element", "127.0.0.1:1111", []string{"6.6.6.6, 203.0.113.9, "}, true, "203.0.113.9"},
		{"ipv6", "127.0.0.1:1111", []string{"6.6.6.6, 2001:db8::1"}, true, "2001:db8::1"},
		{"invalid only", "127.0.0.1:1111", []string{"not-an-ip"}, true, "127.0.0.1"},
		{"invalid rightmost never walks left", "127.0.0.1:1111", []string{"6.6.6.6, garbage"}, true, "127.0.0.1"},
		{"oversized garbage", "127.0.0.1:1111", []string{strings.Repeat("x", 5000)}, true, "127.0.0.1"},
		{"mapped ipv4 normalised", "127.0.0.1:1111", []string{"::ffff:203.0.113.9"}, true, "203.0.113.9"},
		// Proxies such as Azure Application Gateway append the client as ip:port.
		{"ipv4 with port", "127.0.0.1:1111", []string{"6.6.6.6, 203.0.113.7:51234"}, true, "203.0.113.7"},
		{"bracketed ipv6 with port", "127.0.0.1:1111", []string{"[2001:db8::1]:443"}, true, "2001:db8::1"},
		{"invalid host with port", "127.0.0.1:1111", []string{"6.6.6.6, evil.example:80"}, true, "127.0.0.1"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = c.remote
		for _, l := range c.lines {
			r.Header.Add("X-Forwarded-For", l)
		}
		if got := clientIP(r, c.trust); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// Behind a trusted proxy that appends ip:port, one client's failed logins must
// not fill the ip: bucket that every other client behind the proxy is charged
// to: each client keeps its own key.
func TestLoginRateLimiter_ProxyPortClientsKeepSeparateBuckets(t *testing.T) {
	l := newLoginRateLimiter(3, time.Minute)
	req := func(xff string) *http.Request {
		r := httptest.NewRequest("POST", "/login", nil)
		r.RemoteAddr = "127.0.0.1:1111"
		r.Header.Set("X-Forwarded-For", xff)
		return r
	}
	attacker := loginKeys(clientIP(req("203.0.113.7:51234"), true), "attacker")
	for i := 0; i < 3; i++ {
		attempt, ok := l.reserve(attacker)
		if !ok {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve(attacker); ok {
		t.Fatalf("the failing client itself must be throttled")
	}
	attempt, ok := l.reserve(loginKeys(clientIP(req("198.51.100.9:40000"), true), "bob"))
	if !ok {
		t.Fatalf("a different client behind the same proxy must not share the failing client's ip: bucket")
	}
	attempt.complete(true)
}

func TestLoginRateLimiter_BlocksAfterLimit(t *testing.T) {
	l := newLoginRateLimiter(3, time.Hour)

	for i := 0; i < 3; i++ {
		attempt, ok := l.reserve([]string{"ip:1.2.3.4"})
		if !ok {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve([]string{"ip:1.2.3.4"}); ok {
		t.Fatalf("4th attempt should be blocked after 3 failures")
	}
	// A different IP is unaffected.
	attempt, ok := l.reserve([]string{"ip:5.6.7.8"})
	if !ok {
		t.Fatalf("a different IP must not be throttled")
	}
	attempt.complete(true)
}

func TestLoginRateLimiter_SuccessClearsUsernameFailures(t *testing.T) {
	l := newLoginRateLimiter(3, time.Hour)
	for i := 0; i < 2; i++ {
		attempt, ok := l.reserve([]string{"user:alice"})
		if !ok {
			t.Fatalf("failure %d should be allowed", i+1)
		}
		attempt.complete(false)
	}
	attempt, ok := l.reserve([]string{"user:alice"})
	if !ok {
		t.Fatal("successful attempt under the limit should be allowed")
	}
	attempt.complete(true)

	for i := 0; i < 3; i++ {
		attempt, ok = l.reserve([]string{"user:alice"})
		if !ok {
			t.Fatalf("post-success failure %d should be allowed", i+1)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve([]string{"user:alice"}); ok {
		t.Fatal("username should be blocked after three new failures")
	}
}

func TestLoginRateLimiter_WindowExpiry(t *testing.T) {
	l := newLoginRateLimiter(2, time.Minute)
	base := time.Unix(1_700_000_000, 0)
	now := base
	l.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		attempt, ok := l.reserve([]string{"ip"})
		if !ok {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
		attempt.complete(false)
	}
	if _, ok := l.reserve([]string{"ip"}); ok {
		t.Fatalf("blocked while within window")
	}
	// Advance past the window: stale failures are pruned.
	now = base.Add(2 * time.Minute)
	attempt, ok := l.reserve([]string{"ip"})
	if !ok {
		t.Fatalf("attempts should be allowed again after the window elapses")
	}
	attempt.complete(true)
}

func TestLoginRateLimiter_DisabledWhenZero(t *testing.T) {
	l := newLoginRateLimiter(0, time.Hour)
	for i := 0; i < 100; i++ {
		attempt, ok := l.reserve([]string{"ip"})
		if !ok {
			t.Fatal("limit 0 must disable throttling")
		}
		attempt.complete(false)
	}
	// A nil limiter is also a safe no-op.
	var nilL *loginRateLimiter
	attempt, ok := nilL.reserve([]string{"ip"})
	if !ok {
		t.Fatal("nil limiter must allow")
	}
	attempt.complete(false)
}
