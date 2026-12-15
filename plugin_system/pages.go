package plugin_system

import (
	"context"
	"errors"
	"fmt"
	"log"

	lua "github.com/yuin/gopher-lua"
)

// PageContext holds the request data passed to a plugin page handler.
type PageContext struct {
	Path    string
	Method  string
	Query   map[string]any
	Params  map[string]any
	Headers map[string]any
	Body    string
	// Principal describes the authenticated caller (userId, username, role,
	// isAdmin, scopeGroupId, superUser), or nil when auth is disabled. Plugins
	// receive it as ctx.principal so they can authorize their own endpoints —
	// the core only applies coarse read/write capability, and plugin DB access is
	// not group-subtree scoped.
	Principal map[string]any
}

// ErrPageGone is returned by HandlePage when the page, or the plugin that
// registered it, disappeared between the caller resolving the page and running
// it (a disable or reload in that window). Callers answer it as a missing page.
var ErrPageGone = errors.New("plugin page is no longer available")

// HandlePage executes the Lua page handler for the given plugin and path,
// passing the request context, and returns the rendered HTML string.
func (pm *PluginManager) HandlePage(reqCtx context.Context, pluginName, path string, ctx PageContext) (string, error) {
	if pm.closed.Load() {
		return "", fmt.Errorf("plugin manager is closed")
	}

	pm.mu.RLock()
	pages := pm.pages[pluginName]
	var entry pageEntry
	var found bool
	if pages != nil {
		entry, found = pages[path]
	}
	pm.mu.RUnlock()

	// Fall through to auto-generated docs pages.
	if !found {
		html, err := pm.HandleDocsPage(reqCtx, pluginName, path)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrPageGone, err)
		}
		return html, nil
	}

	L := entry.state
	mu, err := pm.lockVMForRequest(reqCtx, L, pluginName)
	if err != nil {
		if !pm.stillRegistered(L) {
			return "", fmt.Errorf("%w: %v", ErrPageGone, err)
		}
		return "", err
	}
	defer mu.Unlock()

	// Build context table
	ctxData := map[string]any{
		"path":   ctx.Path,
		"method": ctx.Method,
	}
	if ctx.Query != nil {
		ctxData["query"] = ctx.Query
	} else {
		ctxData["query"] = map[string]any{}
	}
	if ctx.Params != nil {
		ctxData["params"] = ctx.Params
	} else {
		ctxData["params"] = map[string]any{}
	}
	if ctx.Headers != nil {
		ctxData["headers"] = ctx.Headers
	} else {
		ctxData["headers"] = map[string]any{}
	}
	if ctx.Body != "" {
		ctxData["body"] = ctx.Body
	}
	if ctx.Principal != nil {
		ctxData["principal"] = ctx.Principal
	}

	tbl := goToLuaTable(L, ctxData)

	timeoutCtx, cancel := context.WithTimeout(vmParentContext(reqCtx), luaPageTimeout)
	L.SetContext(timeoutCtx)

	err = L.CallByParam(lua.P{
		Fn:      entry.fn,
		NRet:    1,
		Protect: true,
	}, tbl)

	L.RemoveContext()
	cancel()

	if err != nil {
		err = pm.pluginCallError(pluginName, "page handler error", err)
		log.Printf("[plugin] warning: page handler %q/%q returned error: %v", pluginName, path, err)
		return "", err
	}

	ret := L.Get(-1)
	L.Pop(1)

	if str, ok := ret.(lua.LString); ok {
		return string(str), nil
	}

	return "", nil
}
