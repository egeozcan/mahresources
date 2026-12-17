package plugin_system

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A before-hook dispatched by an invocation bound to an open transaction must not
// wait on a busy VM without bound, even when its VM chain is empty.
//
// That is the shape of a note app's creation: an HTTP request's invocation (no
// plugin on the chain) bound to the transaction it opened, which on PostgreSQL
// already holds the user-management and group tree advisory locks. The goroutine
// holding the hook's VM may be waiting for one of those, so an unbounded wait
// here is half of a cycle PostgreSQL cannot see. The unbound top-level dispatch
// is the control: it holds nothing, so it keeps waiting until the VM is free.
func TestRunBeforeHooks_TransactionBoundDispatchIsBoundedWithAnEmptyChain(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "guard", `
plugin = { name = "guard", version = "1.0", description = "watches note creation" }
function init()
    mah.on("before_note_create", function(data) return data end)
end
`)
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	if err := pm.EnablePlugin("guard"); err != nil {
		t.Fatalf("EnablePlugin: %v", err)
	}
	hooks := pm.GetHooks("before_note_create")
	if len(hooks) != 1 {
		t.Fatalf("expected 1 hook, got %d", len(hooks))
	}

	// Another goroutine is inside the plugin.
	held := pm.LockVM(hooks[0].state)
	if held == nil {
		t.Fatal("could not hold the plugin VM")
	}
	released := false
	defer func() {
		if !released {
			held.Unlock()
		}
	}()

	dispatch := func(inv *Invocation) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := pm.RunBeforeHooks(context.Background(), inv, "before_note_create", map[string]any{"name": "n"})
			done <- err
		}()
		return done
	}
	bound := NewInvocation(0).BoundToTransaction(&transactionMarker{})
	if len(bound.states) != 0 {
		t.Fatal("the bound invocation must have an empty VM chain for this test to mean anything")
	}
	start := time.Now()
	boundDone := dispatch(bound)
	unboundDone := dispatch(NewInvocation(0))

	select {
	case err := <-boundDone:
		if !errors.Is(err, ErrHookVMBusy) {
			t.Fatalf("bound dispatch error = %v, want ErrHookVMBusy (fail closed, retryable)", err)
		}
		if elapsed := time.Since(start); elapsed < hookLockWait/2 {
			t.Errorf("bound dispatch gave up after %s, well before hookLockWait (%s)", elapsed, hookLockWait)
		}
	case <-time.After(hookLockWait + 15*time.Second):
		t.Fatal("a transaction-bound before-hook dispatch with an empty chain waited on a busy VM without bound")
	}

	// The unbound top-level dispatch is still waiting, past the bound.
	select {
	case err := <-unboundDone:
		t.Fatalf("an unbound top-level dispatch gave up on a busy VM (err = %v); it must keep waiting", err)
	case <-time.After(time.Second):
	}
	held.Unlock()
	released = true
	select {
	case err := <-unboundDone:
		if err != nil {
			t.Fatalf("unbound dispatch error = %v, want nil once the VM is free", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the unbound dispatch did not run after the VM was released")
	}
}
