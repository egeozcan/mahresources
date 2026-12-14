package plugin_system

import (
	"context"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// Contended is the holder's view of the queue behind it: true while somebody
// is blocked on the lock, and true for the rest of the holding once somebody
// has waited, even if they have since given up. These tests drive the vmMutex
// directly, so each interleaving is the one named rather than whatever a
// plugin call happened to produce.

// waitForBlocked polls until n callers are parked on a slow path of m. Polling
// the counter rather than sleeping a guess: the goroutine has to get past its
// failed fast path before the contention under test exists.
func waitForBlocked(t *testing.T, m *vmMutex, n int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for m.blocked.Load() != n {
		if time.Now().After(deadline) {
			t.Fatalf("expected %d blocked waiters, have %d", n, m.blocked.Load())
		}
		time.Sleep(time.Millisecond)
	}
}

func TestVMMutexContended_FalseWithoutContention(t *testing.T) {
	m := newVMMutex()
	if m.Contended() {
		t.Fatal("a lock nobody has taken reports contention")
	}
	m.Lock()
	if m.Contended() {
		t.Fatal("an uncontended Lock reports contention")
	}
	m.Unlock()
	if !m.LockWithin(context.Background(), time.Second) {
		t.Fatal("LockWithin failed on a free lock")
	}
	if m.Contended() {
		t.Fatal("an uncontended LockWithin reports contention")
	}
	// A failed TryLock is not a wait: a caller that asked not to block is not
	// queued behind the holder.
	if m.TryLock() {
		t.Fatal("TryLock acquired a held lock")
	}
	if m.Contended() {
		t.Fatal("a failed TryLock was counted as contention")
	}
	m.Unlock()
}

// A waiter that gives up when its context ends leaves the signal set for the
// holder it waited behind, and only for that holder.
func TestVMMutexContended_StickyAfterCancelledWaiter(t *testing.T) {
	m := newVMMutex()
	m.Lock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- m.LockWithin(ctx, 0) }()
	waitForBlocked(t, m, 1)
	if !m.Contended() {
		t.Fatal("a blocked LockWithin is not reported as contention")
	}

	cancel()
	if <-done {
		t.Fatal("a cancelled LockWithin acquired a held lock")
	}
	if !m.Contended() {
		t.Fatal("contention cleared when the waiter gave up; it must last for the rest of the holding")
	}

	m.Unlock()
	if !m.TryLock() {
		t.Fatal("could not take the free lock")
	}
	defer m.Unlock()
	if m.Contended() {
		t.Fatal("the next holder inherited contention nobody caused during its holding")
	}
}

// The same for a waiter whose own deadline runs out, which is what a max_wait
// injection does.
func TestVMMutexContended_StickyAfterTimedOutWaiter(t *testing.T) {
	m := newVMMutex()
	m.Lock()
	if m.LockWithin(context.Background(), 20*time.Millisecond) {
		t.Fatal("LockWithin acquired a held lock")
	}
	if !m.Contended() {
		t.Fatal("contention cleared when the waiter timed out; it must last for the rest of the holding")
	}
	m.Unlock()
	m.Lock()
	defer m.Unlock()
	if m.Contended() {
		t.Fatal("the next holder inherited contention nobody caused during its holding")
	}
}

// Lock's slow path counts as waiting too, and a caller's own wait does not
// count against it once it holds the lock.
func TestVMMutexContended_LockSlowPath(t *testing.T) {
	m := newVMMutex()
	m.Lock()

	acquired := make(chan struct{})
	release := make(chan struct{})
	go func() {
		m.Lock()
		close(acquired)
		<-release
		m.Unlock()
	}()
	waitForBlocked(t, m, 1)
	if !m.Contended() {
		t.Fatal("a caller blocked in Lock is not reported as contention")
	}

	m.Unlock()
	<-acquired
	if m.Contended() {
		t.Fatal("the waiter's own wait counted as contention against its own holding")
	}
	close(release)
}

// Two waiters queue behind H1. H1 releases and one of them becomes the holder
// J2 while the other is still blocked: J2 sees contention through the blocked
// count, since the waiters' marks name H1. The other then gives up during J2's
// holding and marks J2, so the signal stays set after it leaves.
func TestVMMutexContended_WaiterQueuedBehindEarlierHolder(t *testing.T) {
	m := newVMMutex()
	m.Lock() // H1

	type waiter struct {
		ctx    context.Context
		cancel context.CancelFunc
	}
	waiters := make([]waiter, 2)
	results := make(chan int, 2) // index of the waiter, or -1-index on giving up
	for i := range waiters {
		ctx, cancel := context.WithCancel(context.Background())
		waiters[i] = waiter{ctx, cancel}
		go func(i int) {
			if m.LockWithin(ctx, 0) {
				results <- i
			} else {
				results <- -1 - i
			}
		}(i)
	}
	waitForBlocked(t, m, 2)
	heldBy := m.epoch.Load()
	// A waiter raises the blocked count before it marks the epoch, so wait for
	// the mark too: one still pending when H1 ends could land on J2's holding
	// and make this test's setup check fail by chance.
	deadline := time.Now().Add(2 * time.Second)
	for m.waitedEpoch.Load() < heldBy {
		if time.Now().After(deadline) {
			t.Fatal("the waiters never marked H1's holding")
		}
		time.Sleep(time.Millisecond)
	}

	m.Unlock() // H1 ends; one waiter becomes J2.
	holder := <-results
	if holder < 0 {
		t.Fatalf("waiter %d gave up without being cancelled", -1-holder)
	}
	if m.epoch.Load() == heldBy {
		t.Fatal("the new holding did not advance the epoch")
	}
	if m.waitedEpoch.Load() == m.epoch.Load() {
		// A waiter preempted between joining the blocked count and reading
		// the epoch marked J2's holding instead of H1's; then the mark, not
		// the blocked count, reports the contention, and this test has
		// nothing left to prove. Rare, and not a failure of the lock.
		t.Skip("a waiter marked the new holding; the blocked-count path is not exercised this run")
	}
	if !m.Contended() {
		t.Fatal("J2 does not see the waiter still queued behind it")
	}

	other := 1 - holder
	waiters[other].cancel()
	if got := <-results; got != -1-other {
		t.Fatalf("the remaining waiter returned %d, want it to give up", got)
	}
	if !m.Contended() {
		t.Fatal("a waiter that started under H1 and gave up under J2 did not mark J2")
	}
	waiters[holder].cancel()
	m.Unlock() // J2 ends.

	m.Lock()
	defer m.Unlock()
	if m.Contended() {
		t.Fatal("the holder after J2 inherited its contention")
	}
}

// mah.vm_contended() is the Lua view of the same signal, for the calling
// plugin's own VM: false while nobody waits, true while another caller is
// queued behind the call that is running.
func TestMahVMContended_SeesAWaiterFromLua(t *testing.T) {
	pm := mustEnable(t, t.TempDir(), "looper", `
plugin = { name = "looper", version = "1.0", description = "checks for waiters" }
function contended() return mah.vm_contended() end
function init() end
`)
	L := stateForPlugin(t, pm, "looper")
	release := holdVMLock(t, pm, L)
	call := func() bool {
		t.Helper()
		if err := L.CallByParam(lua.P{Fn: L.GetGlobal("contended"), NRet: 1, Protect: true}); err != nil {
			t.Fatalf("contended(): %v", err)
		}
		v := L.Get(-1)
		L.Pop(1)
		return v == lua.LTrue
	}

	if call() {
		t.Fatal("mah.vm_contended() is true with nobody waiting")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if mu, _ := pm.LockVMWithContext(ctx, L); mu != nil {
			mu.Unlock()
		}
	}()
	waitForBlocked(t, pm.VMLock(L), 1)
	if !call() {
		t.Fatal("mah.vm_contended() is false while another caller waits for the VM")
	}
	cancel()
	<-done
	if !call() {
		t.Fatal("mah.vm_contended() cleared when the waiter gave up")
	}
	release()
}

// End to end: a page handler that works until somebody wants its VM yields as
// soon as a render queues behind it, and the render then completes.
func TestMahVMContended_PageYieldsToAQueuedRender(t *testing.T) {
	pm := mustEnable(t, t.TempDir(), "looper", `
plugin = { name = "looper", version = "1.0", description = "yields" }
function init()
    mah.page("loop", function(ctx)
        for i = 1, 300 do
            if mah.vm_contended() then return "yielded" end
            mah.sleep(0.01)
        end
        return "ran out"
    end)
    mah.inject("page_bottom", function(ctx) return "<b>card</b>" end)
end
`)
	L := stateForPlugin(t, pm, "looper")
	page := make(chan string, 1)
	go func() {
		out, err := pm.HandlePage(context.Background(), "looper", "loop", PageContext{Path: "/loop"})
		if err != nil {
			out = err.Error()
		}
		page <- out
	}()
	// Wait for the page to hold the VM.
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu := pm.VMLock(L)
		if !mu.TryLock() {
			break
		}
		mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("the page never took the VM")
		}
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	out := pm.RenderSlot(context.Background(), "page_bottom", map[string]any{}, nil)
	elapsed := time.Since(start)

	if out != "<b>card</b>" {
		t.Fatalf("render got %q, want the card", out)
	}
	if got := <-page; !strings.Contains(got, "yielded") {
		t.Fatalf("page returned %q, want it to yield to the queued render", got)
	}
	if elapsed > time.Second {
		t.Fatalf("render waited %s; the page should have yielded within a loop step", elapsed)
	}
}
