package plugin_system

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"mahresources/hostfetch"
)

const (
	defaultHttpTimeout = 10 * time.Second
	maxHttpTimeout     = 120 * time.Second
	// syncHttpBudgetHeadroom is how far short of its caller's deadline a
	// synchronous request stops, so the plugin has a moment to see the failure
	// and render something instead of being killed mid-call.
	//
	// It is a real trade, not a free one: a request that would have answered in
	// the last 250ms of a budget now fails instead. That is the price of the
	// fallback being reachable at all, and it is the right way round -- a
	// response arriving with no time left to use it renders nothing either way.
	syncHttpBudgetHeadroom = 250 * time.Millisecond
	maxHttpResponseBody    = 5 * 1024 * 1024 // 5MB
	maxHttpRedirects       = 10
	maxConcurrentHttpReqs  = 16
	httpUserAgent          = "mahresources-plugin/1.0"
)

// httpCallback holds a pending callback to be executed on the Lua VM thread.
//
// actor is the user that registered the callback, captured then rather than read
// when it runs: the callback executes on the drain goroutine long after the
// registering call's context is gone, so a mah.db write from inside it would
// otherwise be attributed to nobody.
type httpCallback struct {
	vm       *lua.LState
	fn       *lua.LFunction
	actor    uint
	response map[string]any
}

// registerHttpModule registers the mah.http sub-table in the Lua VM.
// egress is the plugin's own network policy, captured here rather than looked
// up per request: the plugin's name is not in scope at the point the request is
// made, and a lookup keyed on the LState would have to re-derive the main state
// on a path where the sync entry points pass a possibly-coroutine L.
func (pm *PluginManager) registerHttpModule(L *lua.LState, mahMod *lua.LTable, egress NetworkPolicy) {
	httpMod := L.NewTable()

	// mah.http.get(url, [options,] callback)
	httpMod.RawSetString("get", L.NewFunction(func(L *lua.LState) int {
		if pm.refuseDocsPreview(L, "mah.http.get") {
			return 0
		}
		url := L.CheckString(1)
		headers, timeout, callback := parseOptionsAndCallback(L, 2)
		if callback == nil {
			L.ArgError(2, "callback function required")
			return 0
		}

		if pm.inTransaction(L) {
			return raiseAsyncHttpRefusal(L, "mah.http.get")
		}
		if err := validateScheme(url); err != nil {
			pm.queueErrorCallback(mainState(L), callback, "GET", url, err.Error())
			return 0
		}
		if err := checkEgressHost(egress, url); err != nil {
			pm.queueErrorCallback(mainState(L), callback, "GET", url, err.Error())
			return 0
		}
		if !pm.beginHTTP(L) {
			pm.queueErrorCallback(mainState(L), callback, "GET", url, errShuttingDown)
			return 0
		}
		go pm.executeHttpRequest(egress, "GET", url, "", headers, timeout, mainState(L), callback, pm.actorFor(L))
		return 0
	}))

	// mah.http.post(url, body, [options,] callback)
	httpMod.RawSetString("post", L.NewFunction(func(L *lua.LState) int {
		if pm.refuseDocsPreview(L, "mah.http.post") {
			return 0
		}
		url := L.CheckString(1)
		body := L.CheckString(2)
		headers, timeout, callback := parseOptionsAndCallback(L, 3)
		if callback == nil {
			L.ArgError(3, "callback function required")
			return 0
		}

		if pm.inTransaction(L) {
			return raiseAsyncHttpRefusal(L, "mah.http.post")
		}
		if err := validateScheme(url); err != nil {
			pm.queueErrorCallback(mainState(L), callback, "POST", url, err.Error())
			return 0
		}
		if err := checkEgressHost(egress, url); err != nil {
			pm.queueErrorCallback(mainState(L), callback, "POST", url, err.Error())
			return 0
		}
		if !pm.beginHTTP(L) {
			pm.queueErrorCallback(mainState(L), callback, "POST", url, errShuttingDown)
			return 0
		}
		go pm.executeHttpRequest(egress, "POST", url, body, headers, timeout, mainState(L), callback, pm.actorFor(L))
		return 0
	}))

	// mah.http.request(method, url, options, callback)
	httpMod.RawSetString("request", L.NewFunction(func(L *lua.LState) int {
		if pm.refuseDocsPreview(L, "mah.http.request") {
			return 0
		}
		method := strings.ToUpper(L.CheckString(1))
		url := L.CheckString(2)
		optsTbl := L.CheckTable(3)
		callback := L.CheckFunction(4)

		headers, timeout, body := extractRequestOptions(L, optsTbl)

		if pm.inTransaction(L) {
			return raiseAsyncHttpRefusal(L, "mah.http.request")
		}
		if err := validateScheme(url); err != nil {
			pm.queueErrorCallback(mainState(L), callback, method, url, err.Error())
			return 0
		}
		if err := checkEgressHost(egress, url); err != nil {
			pm.queueErrorCallback(mainState(L), callback, method, url, err.Error())
			return 0
		}
		if !pm.beginHTTP(L) {
			pm.queueErrorCallback(mainState(L), callback, method, url, errShuttingDown)
			return 0
		}
		go pm.executeHttpRequest(egress, method, url, body, headers, timeout, mainState(L), callback, pm.actorFor(L))
		return 0
	}))

	// mah.http.get_sync(url, [options]) -> response table
	// Synchronous HTTP GET — blocks until response. Use inside action handlers
	// where async callbacks can't fire due to the VM lock being held.
	httpMod.RawSetString("get_sync", L.NewFunction(func(L *lua.LState) int {
		url := L.CheckString(1)
		var headers map[string]string
		timeout := defaultHttpTimeout
		if optTbl := L.OptTable(2, nil); optTbl != nil {
			headers, timeout, _ = extractRequestOptions(L, optTbl)
		}
		if pm.inTransaction(L) {
			L.Push(buildSyncErrorResponse(L, "GET", url, refusedInTransaction("mah.http.get_sync", whyItWaits)))
			return 1
		}
		if err := validateScheme(url); err != nil {
			L.Push(buildSyncErrorResponse(L, "GET", url, err.Error()))
			return 1
		}
		if err := checkEgressHost(egress, url); err != nil {
			L.Push(buildSyncErrorResponse(L, "GET", url, err.Error()))
			return 1
		}
		L.Push(pm.executeSyncHttpRequest(egress, "GET", url, "", headers, timeout, L))
		return 1
	}))

	// mah.http.post_sync(url, body, [options]) -> response table
	// Synchronous HTTP POST — blocks until response.
	httpMod.RawSetString("post_sync", L.NewFunction(func(L *lua.LState) int {
		url := L.CheckString(1)
		body := L.CheckString(2)
		var headers map[string]string
		timeout := defaultHttpTimeout
		if optTbl := L.OptTable(3, nil); optTbl != nil {
			headers, timeout, _ = extractRequestOptions(L, optTbl)
		}
		if pm.inTransaction(L) {
			L.Push(buildSyncErrorResponse(L, "POST", url, refusedInTransaction("mah.http.post_sync", whyItWaits)))
			return 1
		}
		if err := validateScheme(url); err != nil {
			L.Push(buildSyncErrorResponse(L, "POST", url, err.Error()))
			return 1
		}
		if err := checkEgressHost(egress, url); err != nil {
			L.Push(buildSyncErrorResponse(L, "POST", url, err.Error()))
			return 1
		}
		L.Push(pm.executeSyncHttpRequest(egress, "POST", url, body, headers, timeout, L))
		return 1
	}))

	mahMod.RawSetString("http", httpMod)
}

// effectiveSyncTimeout decides how long a synchronous plugin request may run:
// the timeout the plugin asked for, lowered to what remains of its caller's
// budget less the headroom, when the caller has a budget at all.
//
// A pure function taking the numbers rather than a context, because the policy
// is easy to get subtly wrong in ways no timing test would notice. Every
// end-to-end test of this can be satisfied by an implementation that returns a
// millisecond for anything with a deadline, or one that caps at a constant that
// happens to sit under the assertion's slack. The boundaries are where the
// meaning lives, so they are asserted directly.
// requested is positive by construction: extractRequestOptions keeps its
// default unless the plugin's value is greater than zero, so a plugin cannot ask
// for a negative timeout and get one back.
func effectiveSyncTimeout(requested, remaining time.Duration, hasBudget bool) time.Duration {
	if !hasBudget {
		return requested
	}
	// Compared before subtracting, not after. time.Until saturates at
	// time.Duration's minimum for an absurdly old deadline, and subtracting the
	// headroom from that wraps around to a huge positive -- which would read as
	// an enormous budget and hand back the full requested timeout, the exact
	// opposite of what an expired deadline should produce.
	if remaining <= syncHttpBudgetHeadroom {
		// Nothing usable left. Zero, not negative: the call must fail
		// immediately rather than be handed a duration that reads as "no
		// timeout" somewhere downstream.
		return 0
	}
	if usable := remaining - syncHttpBudgetHeadroom; usable < requested {
		return usable
	}
	return requested
}

// errShuttingDown is what a plugin sees when it asks for network work the
// manager will not be around to finish.
//
// Close waits for in-flight HTTP and then closes the drain goroutine, but
// init() is deliberately unbounded — so a load still running can reach mah.http
// afterwards. Starting work then adds to a WaitGroup somebody is already
// waiting on, and queues a callback holding a VM that is about to close.
const errShuttingDown = "plugin manager is shutting down"

// errRevoked is what a plugin sees once it has been disabled.
const errRevoked = "this plugin has been disabled"

// beginHTTP admits a request to the in-flight set, or refuses it because the
// manager is closing.
//
// The check and the Add have to be one critical section against Close's flag
// and its Wait. Separately, a call can read closed=false, be descheduled, and
// Add after Close has already seen an empty WaitGroup — which both violates the
// Add-after-Wait rule and leaves a callback queued against a VM about to close,
// with the drain goroutine already gone.
func (pm *PluginManager) beginHTTP(L *lua.LState) bool {
	if pm.isDocsPreview(L) {
		return false
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	if pm.closed.Load() {
		return false
	}
	// Revoked as well as closed. The DB and KV accessors refuse a revoked VM,
	// and egress was the one channel that did not — so a plugin an operator had
	// just disabled kept making arbitrary outbound requests for the rest of its
	// async allowance, carrying whatever it already held in Lua locals,
	// including a key it read from mah.get_setting before the disable. That is
	// the channel a plugin gets disabled *for*.
	if _, live := pm.vmLocks[mainState(L)]; !live {
		return false
	}
	pm.httpWg.Add(1)
	return true
}

// executeSyncHttpRequest performs a blocking HTTP request and returns the response as a Lua table.
func (pm *PluginManager) executeSyncHttpRequest(egress NetworkPolicy, method, url, body string, headers map[string]string, timeout time.Duration, L *lua.LState) *lua.LTable {
	if pm.markDocsPreviewHostData(L) {
		return buildSyncErrorResponse(L, method, url, "mah.http is unavailable in documentation previews")
	}
	if pm.closed.Load() {
		return buildSyncErrorResponse(L, method, url, errShuttingDown)
	}
	if !pm.stateIsLive(L) {
		return buildSyncErrorResponse(L, method, url, errRevoked)
	}
	// Remove Lua context during blocking HTTP call to avoid premature timeout.
	// The saved context is restored afterward so subsequent Lua code retains
	// its original deadline/cancellation behavior.
	savedCtx := L.Context()
	L.RemoveContext()
	defer func() {
		if savedCtx != nil {
			L.SetContext(savedCtx)
		}
	}()

	// The caller's cancellation is kept -- hung against Background this held the
	// plugin's exclusive VM lock for the full timeout after the client had gone
	// away -- and the caller's *budget* is now kept too, as a ceiling on the
	// timeout the plugin asked for.
	//
	// This reverses what this comment used to say: "a 5s render timeout must not
	// cap a 120s call". On its own that is a fair reading -- an author who asks
	// for 120 seconds means it -- but it leaves out what the call holds while it
	// waits. The VM lock is exclusive across every one of that plugin's
	// surfaces, so a render blocking for two minutes takes the plugin's pages,
	// shortcodes, blocks, display types, API endpoints and hooks with it, for
	// every user, to produce a fragment whose own deadline passed 115 seconds
	// earlier and whose output is discarded. The plugin's timeout is what it may
	// ask for, not a promise the caller will wait that long.
	//
	// Every caller that has a budget imposes it, and in practice they all have
	// one: 30s for a page, 5s for a hook, an injection or a drained callback,
	// 5m for an async job. So this is not a render-only rule, and should not be
	// read as one -- a get_sync that defaults to 10s inside a hook now ends at
	// about 4.75s. That is the intended reading: a hook blocks the user's write
	// that fired it, and a drained callback still holds the lock every other
	// surface of that plugin needs. An async job's 5 minutes leaves the full
	// 120s untouched, which is the case worth protecting and the one that
	// survives.
	//
	// The requested timeout still wins wherever it is smaller than what the
	// budget leaves -- which is the remainder minus the headroom, not the
	// remainder itself -- and a context with no deadline leaves it untouched.
	// The cap stops slightly short of the budget rather than exactly on it, and
	// that margin is the difference between a feature and a technicality. These
	// calls hand the plugin back a table with an error field precisely so it can
	// degrade -- fall back to cached text, render a placeholder, say the service
	// is slow. Cutting the request off at the same instant the Lua deadline
	// fires means that branch never runs: the plugin is killed mid-call and the
	// surface renders nothing at all. Ending a little early is what turns "your
	// render was truncated" into something the author can actually handle.
	//
	// A budget already spent yields a zero timeout and the request fails at
	// once, which is the honest answer: there is no time left to make it in.
	// Whether the plugin gets to *act* on that is a different question and the
	// answer is often no -- restoring an expired context kills the Lua call --
	// so the fallback path is reachable in proportion to how much budget was
	// left, not guaranteed.
	remaining, hasBudget := time.Duration(0), false
	if savedCtx != nil {
		if deadline, ok := savedCtx.Deadline(); ok {
			remaining, hasBudget = time.Until(deadline), true
		}
	}
	effective := effectiveSyncTimeout(timeout, remaining, hasBudget)

	// vmRequestContext yields Background when there is no request, which is the
	// hook and async-job case.
	ctx, cancel := context.WithTimeout(vmRequestContext(savedCtx), effective)
	defer cancel()

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return buildSyncErrorResponse(L, method, url, err.Error())
	}

	req.Header.Set("User-Agent", httpUserAgent)
	setPluginHeaders(req, headers)

	resp, err := pm.httpClientFor(egress).Do(req)
	if err != nil {
		pm.logEgressRefusal(err, pm.pluginNameFor(L), method, url)
		return buildSyncErrorResponse(L, method, url, egressErrorForPlugin(err))
	}
	defer resp.Body.Close()

	bodyStr, truncated, err := readCappedBody(resp.Body, method, url, pm.redactorFor(L))
	if err != nil {
		return buildSyncErrorResponse(L, method, url, fmt.Sprintf("reading response body: %v", err))
	}

	respHeaders := make(map[string]any)
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			respHeaders[strings.ToLower(k)] = strings.Join(vals, ", ")
		}
	}

	return goToLuaTable(L, map[string]any{
		"status_code": float64(resp.StatusCode),
		"status":      resp.Status,
		"body":        bodyStr,
		"truncated":   truncated,
		"headers":     respHeaders,
		"url":         url,
		"method":      method,
	})
}

// buildSyncErrorResponse builds a Lua table for a sync HTTP error.
//
// No "truncated": an error table carries no body either, so a field claiming a
// body arrived whole would be describing something that does not exist. Lua nil
// is falsy, so `if resp.truncated` still reads correctly on this shape.
func buildSyncErrorResponse(L *lua.LState, method, url, errMsg string) *lua.LTable {
	return goToLuaTable(L, map[string]any{
		"error":  errMsg,
		"url":    url,
		"method": method,
	})
}

// readCappedBody reads at most maxHttpResponseBody bytes and reports whether
// there was more. The sync and async paths share it so the reader's size and
// the comparison against it cannot drift apart: the reader is deliberately one
// byte over the cap, because that byte is the only evidence a response ran
// long. Sized at the cap exactly, a complete body and a cut one are the same
// read, and nothing would ever be reported cut. The extra byte never reaches
// the plugin.
func readCappedBody(body io.Reader, method, url string, redact func(string) string) (string, bool, error) {
	bodyBytes, err := io.ReadAll(io.LimitReader(body, maxHttpResponseBody+1))
	if err != nil {
		return "", false, err
	}

	if len(bodyBytes) <= maxHttpResponseBody {
		return string(bodyBytes), false, nil
	}

	log.Printf("[plugin] warning: HTTP response body truncated at %d bytes for %s %s", maxHttpResponseBody, method, redact(url))
	return string(bodyBytes[:maxHttpResponseBody]), true, nil
}

// parseOptionsAndCallback extracts optional options table and required callback
// from Lua arguments starting at the given index.
// Patterns: (callback) or (options, callback)
func parseOptionsAndCallback(L *lua.LState, startIdx int) (map[string]string, time.Duration, *lua.LFunction) {
	arg := L.Get(startIdx)

	// If the first arg is a function, no options table
	if fn, ok := arg.(*lua.LFunction); ok {
		return nil, defaultHttpTimeout, fn
	}

	// Otherwise expect options table + callback
	if tbl, ok := arg.(*lua.LTable); ok {
		callback := L.CheckFunction(startIdx + 1)
		headers, timeout, _ := extractRequestOptions(L, tbl)
		return headers, timeout, callback
	}

	return nil, defaultHttpTimeout, nil
}

// extractRequestOptions reads headers, timeout, and body from an options table.
func extractRequestOptions(_ *lua.LState, tbl *lua.LTable) (map[string]string, time.Duration, string) {
	headers := make(map[string]string)
	timeout := defaultHttpTimeout
	var body string

	if headersTbl, ok := tbl.RawGetString("headers").(*lua.LTable); ok {
		headersTbl.ForEach(func(key, value lua.LValue) {
			if k, ok := key.(lua.LString); ok {
				headers[string(k)] = value.String()
			}
		})
	}

	if timeoutVal, ok := tbl.RawGetString("timeout").(lua.LNumber); ok {
		t := time.Duration(float64(timeoutVal)) * time.Second
		if t > maxHttpTimeout {
			t = maxHttpTimeout
		}
		if t > 0 {
			timeout = t
		}
	}

	if bodyVal, ok := tbl.RawGetString("body").(lua.LString); ok {
		body = string(bodyVal)
	}

	return headers, timeout, body
}

// validateScheme ensures only http:// and https:// URLs are allowed.
func validateScheme(url string) error {
	lower := strings.ToLower(url)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return nil
	}
	return fmt.Errorf("unsupported URL scheme (only http and https are allowed)")
}

// executeHttpRequest performs the HTTP request in a goroutine and queues the callback.
func (pm *PluginManager) executeHttpRequest(egress NetworkPolicy, method, url, body string, headers map[string]string, timeout time.Duration, vm *lua.LState, callback *lua.LFunction, actor uint) {
	defer pm.httpWg.Done()

	// Acquire concurrency semaphore. A request still waiting for one when the
	// manager closes is dropped: its callback could never run.
	select {
	case pm.httpSem <- struct{}{}:
	case <-pm.httpCtx.Done():
		return
	}
	defer func() { <-pm.httpSem }()

	ctx, cancel := context.WithTimeout(pm.httpCtx, timeout)
	defer cancel()

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		pm.queueHttpCallback(httpCallback{
			vm:    vm,
			fn:    callback,
			actor: actor,
			response: map[string]any{
				"error":  err.Error(),
				"url":    url,
				"method": method,
			},
		})
		return
	}

	// Set default User-Agent
	req.Header.Set("User-Agent", httpUserAgent)

	// Apply custom headers (may override User-Agent)
	setPluginHeaders(req, headers)

	resp, err := pm.httpClientFor(egress).Do(req)
	if err != nil {
		// Sanitized for the plugin, logged in full for the operator: the
		// argument for telling the plugin less only holds if the detail is not
		// simply lost.
		pm.logEgressRefusal(err, pm.pluginNameFor(vm), method, url)
		pm.queueHttpCallback(httpCallback{
			vm:    vm,
			fn:    callback,
			actor: actor,
			response: map[string]any{
				"error":  egressErrorForPlugin(err),
				"url":    url,
				"method": method,
			},
		})
		return
	}
	defer resp.Body.Close()

	bodyStr, truncated, err := readCappedBody(resp.Body, method, url, pm.redactorFor(vm))
	if err != nil {
		pm.queueHttpCallback(httpCallback{
			vm:    vm,
			fn:    callback,
			actor: actor,
			response: map[string]any{
				"error":  fmt.Sprintf("reading response body: %v", err),
				"url":    url,
				"method": method,
			},
		})
		return
	}

	// Build response headers (lowercase keys, comma-joined per RFC 7230)
	respHeaders := make(map[string]any)
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			respHeaders[strings.ToLower(k)] = strings.Join(vals, ", ")
		}
	}

	pm.queueHttpCallback(httpCallback{
		vm:    vm,
		fn:    callback,
		actor: actor,
		response: map[string]any{
			"status_code": float64(resp.StatusCode),
			"status":      resp.Status,
			"body":        bodyStr,
			"truncated":   truncated,
			"headers":     respHeaders,
			"url":         url,
			"method":      method,
		},
	})
}

// queueErrorCallback is a convenience for queuing an error response.
// queueHttpCallback is non-blocking, so no goroutine is needed.
func (pm *PluginManager) queueErrorCallback(vm *lua.LState, callback *lua.LFunction, method, url, errMsg string) {
	pm.queueHttpCallback(httpCallback{
		vm:    vm,
		fn:    callback,
		actor: pm.actorFor(vm),
		response: map[string]any{
			"error":  errMsg,
			"url":    url,
			"method": method,
		},
	})
}

// queueHttpCallback appends a callback to its VM's queue and signals the drain
// goroutine. Appending per VM is what keeps one plugin's backlog out of every
// other plugin's way; within a VM the order queued is the order delivered.
func (pm *PluginManager) queueHttpCallback(cb httpCallback) {
	pm.httpMu.Lock()
	pm.httpPending[cb.vm] = append(pm.httpPending[cb.vm], cb)
	pm.httpMu.Unlock()

	// Non-blocking signal
	select {
	case pm.httpNotify <- struct{}{}:
	default:
	}
}

// drainHttpCallbacks runs as a background goroutine, executing pending HTTP callbacks
// on their respective Lua VMs.
func (pm *PluginManager) drainHttpCallbacks() {
	for {
		select {
		case <-pm.done:
			return
		case <-pm.httpNotify:
			pm.processPendingCallbacks()
		}
	}
}

// processPendingCallbacks gives every VM with queued callbacks a worker, and
// returns without waiting for any of them.
//
// It dispatches rather than executes, because executing here is what made one
// plugin able to stall the rest: this runs on the single drain goroutine, so a
// callback that blocks on a busy VM blocks the loop that would have delivered
// everyone else's. A VM that already has a worker is skipped rather than given
// a second one — that is what keeps a plugin's callbacks in order.
func (pm *PluginManager) processPendingCallbacks() {
	pm.httpMu.Lock()
	var starting []*lua.LState
	for vm := range pm.httpPending {
		if pm.httpDraining[vm] {
			continue
		}
		pm.httpDraining[vm] = true
		starting = append(starting, vm)
	}
	pm.httpMu.Unlock()

	for _, vm := range starting {
		go pm.drainCallbacksFor(vm)
	}
}

// drainCallbacksFor delivers one VM's queued callbacks until it runs out.
//
// It takes whole batches rather than one callback at a time so that a plugin
// receiving a burst does not re-take httpMu per callback, and it re-checks the
// queue before clearing its draining mark. That last step is what makes the
// wake-up airtight: both it and queueHttpCallback move under httpMu, so a
// callback arriving late is either seen by this worker or arrives to find no
// worker marked — in which case the notify it sends starts a fresh one. There
// is no interleaving where it is both missed and unannounced.
func (pm *PluginManager) drainCallbacksFor(vm *lua.LState) {
	for {
		pm.httpMu.Lock()
		batch := pm.httpPending[vm]
		if len(batch) == 0 || pm.closed.Load() {
			delete(pm.httpPending, vm)
			delete(pm.httpDraining, vm)
			pm.httpMu.Unlock()
			return
		}
		delete(pm.httpPending, vm)
		pm.httpMu.Unlock()

		pm.runCallbackBatch(batch)
	}
}

// runCallbackBatch executes callbacks that all belong to one VM, in order.
//
// Sequentially and on this goroutine, which is the requirement rather than an
// implementation detail: a plugin's callbacks routinely mutate the same state,
// so delivering them concurrently would apply a plugin's own responses in an
// order it never asked for.
func (pm *PluginManager) runCallbackBatch(batch []httpCallback) {
	for _, cb := range batch {
		if pm.closed.Load() {
			return
		}
		pm.runOneCallback(cb)
	}
}

// runOneCallback delivers a single response to its plugin.
func (pm *PluginManager) runOneCallback(cb httpCallback) {
	mu := pm.LockVM(cb.vm)
	if mu == nil {
		return
	}
	defer mu.Unlock()

	tbl := goToLuaTable(cb.vm, cb.response)

	// Background-parented (the registering request is long gone), carrying
	// the actor captured at registration so the callback's own mah.db calls
	// are attributed. Fresh chain: a drained callback is a new entry.
	timeoutCtx, cancel := context.WithTimeout(withInvocation(context.Background(), NewInvocation(cb.actor)), luaExecTimeout)
	cb.vm.SetContext(timeoutCtx)

	err := cb.vm.CallByParam(lua.P{
		Fn:      cb.fn,
		NRet:    0,
		Protect: true,
	}, tbl)

	cb.vm.RemoveContext()
	cancel()

	if err != nil {
		log.Printf("[plugin] warning: HTTP callback error: %v", pm.pluginCallError(pm.pluginNameFor(cb.vm), "callback", err))
	}
}

// setPluginHeaders adds the headers a plugin asked for, but for what only a browser may say.
func setPluginHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		if !hostfetch.ClaimsToBeAPage(k) {
			req.Header.Set(k, v)
		}
	}
}
