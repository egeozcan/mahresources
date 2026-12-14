package plugin_system

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// vmMutex is a plugin VM's exclusive lock.
//
// A channel rather than a sync.Mutex, because acquiring one has to be
// abandonable. sync.Mutex.Lock takes no context and cannot be interrupted, and
// building a cancellable wait out of TryLock in a poll loop is worse than it
// looks. A waiter that has been queued longer than a millisecond flips the
// mutex into starvation mode — not on a timer, but when it is next woken and
// finds the lock taken again — and in that mode ownership is handed off
// directly to the head of the wait queue while arriving goroutines are made to
// queue rather than barge (internal/sync/mutex.go: starvationThresholdNs, and
// the "new arriving goroutines must queue" branch). A poller never joins that
// queue, so no handoff can ever reach it, and
// TryLock refuses outright while the starving bit is set — so for as long as
// the mutex stays in that mode it cannot acquire at all. Light contention never
// reaches it and a poller does fine there; sustained contention is the case
// that starves it, and it is the same case under which giving up matters.
//
// A buffered channel of capacity one is instead a lock whose acquisition is an
// ordinary channel send: selectable against a context. Blocked senders are also
// woken in arrival order, since the runtime's sendq is a FIFO list — an
// implementation property of the gc runtime rather than a language guarantee,
// so nothing here is built on it.
//
// It also answers one question for whoever holds it: is anybody waiting for
// this VM? (Contended.) A plugin can only ever hold its own VM, so this is the
// one piece of another surface's state it can usefully see — and the only way
// a long job loop can learn that a page render is queued behind it, short of
// the render timing out.
type vmMutex struct {
	ch chan struct{}

	// epoch counts acquisitions: every path that takes the lock increments it
	// once the lock is held, so a value names one holding. It starts at zero and
	// is at least one whenever the lock is held, which is what lets zero mean
	// "nobody has waited yet" in waitedEpoch.
	epoch atomic.Uint64
	// waitedEpoch is the holding during which a caller last started waiting on
	// a slow path, or gave up waiting. Only ever raised (raiseWaitedEpoch), so a
	// waiter that read a stale epoch cannot erase a newer mark.
	waitedEpoch atomic.Uint64
	// blocked counts callers parked on a slow path right now.
	blocked atomic.Int64
}

func newVMMutex() *vmMutex { return &vmMutex{ch: make(chan struct{}, 1)} }

// Lock waits indefinitely, as sync.Mutex.Lock does.
//
// Split into a fast and a slow path like LockWithin, and for the same reason
// LockWithin has one: only the slow path is a wait, and only a wait is
// contention the holder should hear about.
func (m *vmMutex) Lock() {
	if m.TryLock() {
		return
	}
	m.startWaiting()
	m.ch <- struct{}{}
	m.acquired()
	m.blocked.Add(-1)
}

// TryLock acquires the lock if it is free, reporting whether it did.
//
// A failed TryLock is not a wait and is not recorded as one: a caller that
// asked not to block (a job lane's non-waiting attempt, a probe in a test) is
// not queued behind the holder, so there is nothing for the holder to yield to.
func (m *vmMutex) TryLock() bool {
	select {
	case m.ch <- struct{}{}:
		m.acquired()
		return true
	default:
		return false
	}
}

// LockWithin waits for the lock until ctx ends or wait elapses, whichever comes
// first, reporting whether it was acquired. A zero wait means "no deadline of
// its own", so only ctx can stop it; a nil or never-cancelled ctx with a zero
// wait is Lock.
func (m *vmMutex) LockWithin(ctx context.Context, wait time.Duration) bool {
	// Fast path, and also the one that keeps an already-cancelled caller
	// working when the lock happens to be free. Refusing on ctx.Err() first
	// would fail a call that had nothing to wait for.
	if m.TryLock() {
		return true
	}

	var timeout <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		timeout = t.C
	}
	var abandoned <-chan struct{}
	if ctx != nil {
		abandoned = ctx.Done()
	}

	m.startWaiting()
	select {
	case m.ch <- struct{}{}:
		m.acquired()
		m.blocked.Add(-1)
		return true
	case <-abandoned:
	case <-timeout:
	}
	m.gaveUp()
	return false
}

// acquired records a new holding. Called by every acquiring path once the lock
// is held, so the holder's own earlier wait (recorded against the previous
// holding) no longer counts against it.
func (m *vmMutex) acquired() { m.epoch.Add(1) }

// startWaiting records a caller entering a slow path: it is counted as blocked
// for as long as it waits, and marks the holding it is waiting behind. The mark
// is what keeps the signal set once a waiter gives up — a render that waited
// out its max_wait and skipped is gone, but the holder still kept somebody
// waiting.
//
// The epoch read here can belong to a holding that ended between the failed
// TryLock and this line. That is harmless either way: if the lock was taken
// again, the mark lands on the holding this caller is now waiting behind; if it
// was not, it lands on a holding that is already over, and the next acquisition
// (this caller's own, in all likelihood) moves the epoch past it.
func (m *vmMutex) startWaiting() {
	m.blocked.Add(1)
	m.raiseWaitedEpoch()
}

// gaveUp records a waiter leaving without the lock. The mark is taken again
// rather than left at startWaiting's, because a waiter that started behind one
// holder and gave up behind the next kept the *second* one's caller waiting
// too, and that is the holder still running to hear it. Marked before the count
// drops, so there is no instant at which neither shows.
func (m *vmMutex) gaveUp() {
	m.raiseWaitedEpoch()
	m.blocked.Add(-1)
}

// raiseWaitedEpoch sets waitedEpoch to the current epoch unless it already
// names that holding or a later one. A plain Store would let a waiter that read
// the epoch before a hand-off overwrite the mark a newer waiter had just made.
func (m *vmMutex) raiseWaitedEpoch() {
	current := m.epoch.Load()
	for {
		marked := m.waitedEpoch.Load()
		if marked >= current || m.waitedEpoch.CompareAndSwap(marked, current) {
			return
		}
	}
}

// Contended reports whether anybody has waited for the lock during the current
// holding: a caller blocked on it right now, or one that waited and gave up
// since the holder took it. Sticky for the rest of the holding, deliberately:
// a render that gave up after its max_wait is already gone, and a signal that
// cleared with it would tell a job loop that checked a moment too late that
// nobody minds it running on — which is the very thing that made the render
// give up.
//
// Meaningful only to the holder; anyone else reads a holding they are not
// part of. It is advisory, never a reason to skip work that must happen: it
// can lag a waiter by the instant between its failed fast path and its mark,
// and that is fine for a signal whose only use is "yield early".
func (m *vmMutex) Contended() bool {
	if m.blocked.Load() > 0 {
		return true
	}
	marked := m.waitedEpoch.Load()
	return marked != 0 && marked == m.epoch.Load()
}

// Unlock releases the lock, panicking on an unlocked one.
//
// Deliberately a panic and not sync.Mutex's answer, which is fatal("sync:
// unlock of unlocked mutex") — an abort no recover can catch. Taking the whole
// process down over one plugin's bookkeeping is the wrong trade in a host whose
// entire job is running untrusted code, so this stays recoverable. The cost is
// that a recover somewhere up the stack can swallow it, which is why the
// message names the package: a swallowed one still has to be findable in a log.
//
// The guard is not decoration. Draining an empty channel blocks forever, so a
// bare receive would turn a double unlock from a loud crash into a silent wedge
// of the whole plugin — the failure this package has the most history with.
//
// It cannot fire spuriously. Only the holder unlocks, and nothing else removes
// the buffered value, so the buffer is non-empty for as long as this caller
// holds the lock. A sender blocked at the same instant does not open a window
// either: on a full buffer the runtime hands the head slot to the receiver and
// refills that same slot from the sender in one step under the channel's lock
// (runtime/chan.go, recv), so the count never transiently reads zero.
func (m *vmMutex) Unlock() {
	select {
	case <-m.ch:
	default:
		panic("plugin_system: Unlock of an unlocked VM lock")
	}
}

// errVMWaitAbandoned is what a caller gets when its own context ended while it
// was queued behind another call into the same plugin.
//
// It is deliberately distinct from the "plugin is no longer available" answer a
// disabled plugin produces. Those are different events with different
// remedies, and only one of them is about the plugin at all.
var errVMWaitAbandoned = errors.New("plugin was busy and the request was abandoned before its VM became free")

// lockVMForRequest is how every request-serving surface acquires a plugin's VM.
//
// One helper rather than the same six lines at each site, because the two
// failures have to stay distinguishable and a site that collapses them reads
// perfectly well: "plugin is no longer available" is a plausible-looking answer
// for an abandoned request, and wrong.
func (pm *PluginManager) lockVMForRequest(ctx context.Context, L *lua.LState, pluginName string) (*vmMutex, error) {
	mu, err := pm.LockVMWithContext(ctx, L)
	if err != nil {
		return nil, fmt.Errorf("plugin %q: %w", pluginName, err)
	}
	if mu == nil {
		// Disabled between the registry lookup and here, so its state is
		// closing and must not be touched.
		return nil, fmt.Errorf("plugin %q is no longer available", pluginName)
	}
	return mu, nil
}
