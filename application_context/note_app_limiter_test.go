package application_context

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type noteAppFakeClock struct{ t time.Time }

func (c *noteAppFakeClock) now() time.Time          { return c.t }
func (c *noteAppFakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestLimiter() (*NoteAppLimiter, *noteAppFakeClock) {
	c := &noteAppFakeClock{t: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	return NewNoteAppLimiter(c.now), c
}

func TestNoteAppLimiter_PerIPWriteBudget(t *testing.T) {
	l, c := newTestLimiter()
	for i := 0; i < 20; i++ {
		ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallWrite)
		require.True(t, ok, "write %d", i+1)
	}
	ok, retry := l.Allow("tok", "1.1.1.1", NoteAppCallWrite)
	require.False(t, ok, "the 21st write in a minute is refused")
	require.Greater(t, retry, time.Duration(0))
	require.LessOrEqual(t, retry, time.Minute)

	// Another address has its own budget.
	ok, _ = l.Allow("tok", "2.2.2.2", NoteAppCallWrite)
	require.True(t, ok)

	// A refusal does not consume the other buckets: reads from the refused
	// address are still counted only against their own budget.
	ok, _ = l.Allow("tok", "1.1.1.1", NoteAppCallRead)
	require.True(t, ok)

	c.advance(time.Minute + time.Second)
	ok, _ = l.Allow("tok", "1.1.1.1", NoteAppCallWrite)
	require.True(t, ok, "the window rolled")
}

func TestNoteAppLimiter_PerIPCallBudgetCountsEveryCall(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 120; i++ {
		ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallRead)
		require.True(t, ok, "call %d", i+1)
	}
	ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallRead)
	require.False(t, ok)
	// A write is also a call.
	ok, _ = l.Allow("tok", "1.1.1.1", NoteAppCallWrite)
	require.False(t, ok)
}

func TestNoteAppLimiter_PerTokenBudgetsAcrossAddresses(t *testing.T) {
	l, _ := newTestLimiter()
	// 300 writes a minute per token, spread over addresses so no address hits its own 20.
	n := 0
	for ip := 0; n < 300; ip++ {
		for i := 0; i < 20 && n < 300; i++ {
			ok, _ := l.Allow("tok", fmt.Sprintf("10.0.0.%d", ip), NoteAppCallWrite)
			require.True(t, ok, "write %d", n+1)
			n++
		}
	}
	ok, _ := l.Allow("tok", "10.9.9.9", NoteAppCallWrite)
	require.False(t, ok, "301st write on the token is refused whatever the address")

	// A different token is untouched.
	ok, _ = l.Allow("other", "10.9.9.9", NoteAppCallWrite)
	require.True(t, ok)
}

func TestNoteAppLimiter_QueryBudgetPerToken(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 120; i++ {
		ok, _ := l.Allow("tok", fmt.Sprintf("10.1.%d.1", i/100), NoteAppCallQuery)
		// 120 per address per minute is never reached; the token budget is the limit.
		require.True(t, ok, "query %d", i+1)
	}
	ok, _ := l.Allow("tok", "10.2.0.1", NoteAppCallQuery)
	require.False(t, ok, "121st query on the token")
	ok, _ = l.Allow("tok", "10.2.0.1", NoteAppCallRead)
	require.True(t, ok, "reads have their own budget")
}

func TestNoteAppLimiter_FrameAndHealthBudgets(t *testing.T) {
	l, _ := newTestLimiter()
	// A frame load costs one call.
	ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallFrame)
	require.True(t, ok)
	// Health has its own 30 a minute per token.
	for i := 0; i < 30; i++ {
		ok, _ := l.Allow("tok", fmt.Sprintf("ip-%d", i), NoteAppCallHealth)
		require.True(t, ok, "health %d", i+1)
	}
	ok, _ = l.Allow("tok", "ip-x", NoteAppCallHealth)
	require.False(t, ok)
	ok, _ = l.Allow("tok", "ip-x", NoteAppCallRead)
	require.True(t, ok, "health does not spend the call budget")
}

func TestNoteAppLimiter_KeysAreBoundedAndEvictLRU(t *testing.T) {
	l, _ := newTestLimiter()
	l.maxKeys = 50
	for i := 0; i < 500; i++ {
		l.Allow(fmt.Sprintf("tok-%d", i), "1.1.1.1", NoteAppCallRead)
		require.LessOrEqual(t, l.keyCount(), 50)
	}
	require.Equal(t, 50, l.keyCount())
}

func TestNoteAppLimiter_IdleKeysAreDropped(t *testing.T) {
	l, c := newTestLimiter()
	l.Allow("a", "1.1.1.1", NoteAppCallRead)
	l.Allow("b", "1.1.1.1", NoteAppCallRead)
	require.Equal(t, 4, l.keyCount(), "one token key and one address key each")
	c.advance(11 * time.Minute)
	l.Allow("c", "1.1.1.1", NoteAppCallRead)
	require.Equal(t, 2, l.keyCount(), "a and b idled out")
}

func TestNoteAppLimiter_RefusalDoesNotConsume(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 20; i++ {
		l.Allow("tok", "1.1.1.1", NoteAppCallWrite)
	}
	// Refused writes must not eat the per-address call budget.
	for i := 0; i < 200; i++ {
		l.Allow("tok", "1.1.1.1", NoteAppCallWrite)
	}
	for i := 0; i < 100; i++ {
		ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallRead)
		require.True(t, ok, "read %d after 200 refused writes", i+1)
	}
}

func TestNoteAppQuerySlots_AtMostFourAtOnce(t *testing.T) {
	s := newNoteAppQuerySlots()
	var rel []func()
	for i := 0; i < 4; i++ {
		r, ok := s.acquire("tok")
		require.True(t, ok)
		rel = append(rel, r)
	}
	_, ok := s.acquire("tok")
	require.False(t, ok, "the fifth concurrent query is refused immediately")
	r, ok := s.acquire("other")
	require.True(t, ok, "another token has its own slots")
	r()
	rel[0]()
	rel[0]() // releasing twice must not free a second slot
	r2, ok := s.acquire("tok")
	require.True(t, ok)
	_, ok = s.acquire("tok")
	require.False(t, ok)
	r2()
	require.Equal(t, 1, s.tokenCount(), "the emptied token entry is dropped, tok still holds three")
}

// AllowOp adds only what a class costs on top of a call already counted.
func TestNoteAppLimiter_AllowOpDoesNotCountTheCallAgain(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 20; i++ {
		ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallRead)
		require.True(t, ok)
		ok, _ = l.AllowOp("tok", "1.1.1.1", NoteAppCallWrite)
		require.True(t, ok, "write %d", i+1)
	}
	ok, retry := l.AllowOp("tok", "1.1.1.1", NoteAppCallWrite)
	require.False(t, ok, "the 21st write is refused by the write budget")
	require.Greater(t, retry, time.Duration(0))
	// 20 calls spent so far, not 40: 100 more reads fit under the 120 an address gets.
	for i := 0; i < 100; i++ {
		ok, _ := l.Allow("tok", "1.1.1.1", NoteAppCallRead)
		require.True(t, ok, "read %d", i+1)
	}
	ok, _ = l.Allow("tok", "1.1.1.1", NoteAppCallRead)
	require.False(t, ok)
	// A read-class AllowOp is free.
	ok, _ = l.AllowOp("tok", "3.3.3.3", NoteAppCallRead)
	require.True(t, ok)
}

// Rotating host addresses within one IPv6 /64 allocation shares a single
// per-address bucket so it cannot bypass per-IP write/call budgets or evict
// other visitors from the LRU.
func TestNoteAppLimiter_IPv6SharesSlash64Bucket(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 20; i++ {
		ip := fmt.Sprintf("2001:db8:abcd:1234::%x", i+1)
		ok, _ := l.Allow("tok", ip, NoteAppCallRead)
		require.True(t, ok, "read %d", i+1)
		ok, _ = l.AllowOp("tok", ip, NoteAppCallWrite)
		require.True(t, ok, "write %d", i+1)
	}
	// A 21st write from a fresh host in the same /64 is refused.
	ok, _ := l.AllowOp("tok", "2001:db8:abcd:1234::ffff", NoteAppCallWrite)
	require.False(t, ok, "rotating within one IPv6 /64 must share the write bucket")
	// Only two keys were created (one token key + one /64 key), not 21.
	require.Equal(t, 2, l.keyCount())

	// A different /64 gets its own budget.
	ok, _ = l.AllowOp("tok", "2001:db8:abcd:9999::1", NoteAppCallWrite)
	require.True(t, ok)
}
