package plugin_system

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// maxInjectWait is the most an injection may ask a render to wait for its
// plugin's VM. The option exists to make an injection give up *sooner* than the
// request would, and the Lua call that follows is allowed luaExecTimeout (5s)
// on its own; a wait longer than that is not "optional", it is the plugin
// asking for a slower page.
const maxInjectWait = 5 * time.Second

// injectionSkipLogInterval is how often RenderSlot may say, per plugin, that it
// skipped a busy plugin's injection. A plugin that is busy for a minute is
// skipped on every page in that minute, six slots per layout, and one line says
// all of it.
const injectionSkipLogInterval = time.Minute

// parseInjectOptions reads mah.inject's optional third argument. Absent (nil)
// is no options; anything present must be a table whose only key is max_wait,
// in seconds, with 0 < max_wait <= 5.
//
// An unknown key is refused rather than ignored, as job_progress and command
// input options refuse theirs: a misspelled max_wait would otherwise register
// an injection that waits without bound, which is precisely what its author
// wrote the option to prevent, and nothing would ever say so.
func parseInjectOptions(value lua.LValue) (time.Duration, error) {
	if value == lua.LNil {
		return 0, nil
	}
	opts, ok := value.(*lua.LTable)
	if !ok {
		return 0, fmt.Errorf("options must be a table (max_wait), got %s", value.Type())
	}
	for key := range luaTableKeys(opts) {
		if key != "max_wait" {
			return 0, fmt.Errorf("unknown option %v; the only option is max_wait", key)
		}
	}
	raw := opts.RawGetString("max_wait")
	if raw == lua.LNil {
		return 0, nil
	}
	seconds, ok := raw.(lua.LNumber)
	if !ok {
		return 0, fmt.Errorf("max_wait must be a number of seconds, got %s", raw.Type())
	}
	f := float64(seconds)
	// Written as the range a value must be in, so NaN fails it (every
	// comparison with NaN is false) along with both infinities.
	if !(f > 0 && f <= maxInjectWait.Seconds()) {
		return 0, fmt.Errorf("max_wait must be more than 0 and at most %g seconds, got %v", maxInjectWait.Seconds(), raw)
	}
	// A value below a nanosecond would round to a zero Duration, which RenderSlot
	// reads as "no max_wait" — an unbounded wait. Refuse it instead.
	d := time.Duration(f * float64(time.Second))
	if d <= 0 {
		return 0, fmt.Errorf("max_wait must be at least one nanosecond, got %v", raw)
	}
	return d, nil
}

// logInjectionSkipped says that a plugin's injection was left out of a render
// because the plugin's VM stayed busy past its max_wait — at most once per
// plugin per injectionSkipLogInterval.
//
// The skip itself is the plugin's own choice, so it is not a warning; the line
// exists so an operator wondering where a card went has somewhere to look.
func (pm *PluginManager) logInjectionSkipped(pluginName, slot string, wait time.Duration) {
	v, _ := pm.injectionSkipLogged.LoadOrStore(pluginName, new(atomic.Int64))
	last := v.(*atomic.Int64)
	now := time.Now().UnixNano()
	prev := last.Load()
	if prev != 0 && now-prev < int64(injectionSkipLogInterval) {
		return
	}
	// Two renders can both pass the check above; only the one that moves the
	// stamp logs.
	if !last.CompareAndSwap(prev, now) {
		return
	}
	log.Printf("[plugin] injection for slot %q from plugin %q skipped: the plugin was busy for longer than its max_wait (%s) "+
		"(further skips for this plugin are not logged for %s)", slot, pluginName, wait, injectionSkipLogInterval)
}

// RenderSlot executes all injection renderers registered for the given slot,
// concatenates their string outputs, and returns the combined HTML.
// Errors in individual renderers are logged and skipped.
//
// reqCtx is the caller's request context. Injections looked like the one render
// seam with no request to inherit — the template tag has no ctx parameter — but
// it already reads one out of the render context to decide whether plugin code
// may run at all, and simply did not pass it on. They are also the widest
// surface there is: six slots live in the base layout, so they run on every
// page. Pass nil where there genuinely is no request.
// allow decides, per plugin, whether this caller may see that plugin's
// injection. A nil filter runs every plugin's injection, which is what the
// tests in this package want; the one production caller
// (template_filters/plugin_slot.go) always passes a real one, and
// internal/arch/plugin_render_gate_test.go fails the build if it stops.
//
// An injection registered with opts.max_wait waits at most that long for its
// plugin's VM and is left out of this render if the VM is still busy; the
// others render as before. One registered without it waits for as long as the
// request does, which is what every injection did before the option existed.
func (pm *PluginManager) RenderSlot(reqCtx context.Context, slot string, ctx map[string]any, allow func(pluginName string) bool) string {
	// Registration refuses a slot outside the catalogue, so a name that reaches
	// here from outside it is a template naming a slot the host does not know.
	// Nothing can be registered for it; say so once rather than returning the
	// empty string that made a misspelled mah.inject invisible.
	if !IsInjectionSlot(slot) {
		pm.reportUnknownDispatch("injection slot", slot)
		return ""
	}
	if pm.closed.Load() {
		return ""
	}
	injections := pm.GetInjections(slot)
	if len(injections) == 0 {
		return ""
	}

	var parts []string
	for _, inj := range injections {
		if allow != nil && !allow(inj.plugin) {
			continue
		}
		L := inj.state
		var mu *vmMutex
		if inj.maxWait > 0 {
			// The plugin said this injection is optional: a page without it is
			// better than a page that waits on the plugin's background work.
			// Opt-in, and per injection, because only the plugin knows which of
			// its outputs a page can do without — a head stylesheet cannot be
			// skipped the way a sidebar card can.
			var busy bool
			mu, busy = pm.TryLockVMWithin(reqCtx, L, inj.maxWait)
			if mu == nil {
				if !busy {
					// Gone, exactly as below.
					continue
				}
				if reqCtx != nil && reqCtx.Err() != nil {
					// Gave up because the request did, not because the wait
					// ran out: stop, as the unbounded path does.
					break
				}
				pm.logInjectionSkipped(inj.plugin, slot, inj.maxWait)
				continue
			}
		} else {
			var err error
			mu, err = pm.LockVMWithContext(reqCtx, L)
			if err != nil {
				// The request went away while this slot was queued behind another
				// call into the plugin. Stop rather than skip: the remaining
				// injections would each queue behind their own plugin for a page
				// nobody is waiting for, and six slots run on every page.
				break
			}
			if mu == nil {
				// The plugin was disabled between GetInjections and here; its state is
				// being closed, so skip it rather than dereferencing a nil lock.
				continue
			}
		}

		tbl := goToLuaTable(L, ctx)

		timeoutCtx, cancel := context.WithTimeout(vmParentContext(reqCtx), luaExecTimeout)
		L.SetContext(timeoutCtx)

		err := L.CallByParam(lua.P{
			Fn:      inj.fn,
			NRet:    1,
			Protect: true,
		}, tbl)

		L.RemoveContext()
		cancel()

		if err != nil {
			mu.Unlock()
			log.Printf("[plugin] warning: injection for slot %q returned error: %s", slot, pm.RedactPluginSecrets(inj.plugin, err.Error()))
			continue
		}

		ret := L.Get(-1)
		L.Pop(1)

		if str, ok := ret.(lua.LString); ok {
			parts = append(parts, string(str))
		}

		mu.Unlock()
	}

	return strings.Join(parts, "")
}
