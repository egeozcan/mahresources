package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"mahresources/application_context"
	"mahresources/auth"
)

// capability is the access level a request requires. Levels are not a strict
// hierarchy across roles (taxonomy and system are both admin-only); the mapping
// from level to role lives in principalSatisfies.
type capability int

const (
	// capRead — any authenticated principal, including guests. Group-subtree
	// data scoping for users/guests is enforced separately at the data layer.
	capRead capability = iota
	// capWrite — base entity writes: resources, notes, groups, tags.
	// Granted to admin, editor, and user (not guest).
	capWrite
	// capEditor — editor-level writes: relations, relation/note types, series,
	// saved queries, and the admin shares dashboard. Granted to admin and editor
	// (not user). Note sharing, group import/export, and plugin-action execution
	// are intentionally user-level (capWrite), not editor — see isEditorPath.
	capEditor
	// capTaxonomy — create/edit Categories and Resource Categories. Admin only;
	// editors are explicitly excluded per the role spec.
	capTaxonomy
	// capSystem — system settings, plugin management, user administration.
	// Admin only.
	capSystem
)

// principalSatisfies reports whether p is allowed the given capability.
func principalSatisfies(p *auth.Principal, c capability) bool {
	if p == nil {
		return false
	}
	if p.IsAdmin() { // admin or super-user (auth disabled) — full access
		return true
	}
	switch c {
	case capRead:
		return true
	case capWrite:
		return p.CanWrite()
	case capEditor:
		return p.CanEditorWrite()
	default: // capTaxonomy, capSystem — admin-only, already returned above
		return false
	}
}

// requiredCapability classifies a request into the capability it requires.
//
// The classification is deliberately centralized and documented here so the
// policy is auditable in one place. The enforcement that matters most is on the
// /v1/ API routes (the real mutation surface). Template form pages are largely
// left readable; their submit endpoints under /v1/ are what gate the action, so
// a non-privileged user may load a form but cannot complete the write.
func requiredCapability(method, rawPath string) capability {
	// Normalize the dual-response suffixes used by template routes.
	path := strings.TrimSuffix(strings.TrimSuffix(rawPath, ".json"), ".body")

	// Template Revisions: history is as sensitive as the editor, and the edit
	// pages are deliberately readable by lower roles, so the generic branches
	// below (which give taxonomy and editor GETs capRead) must not see these.
	// Reads and writes alike need the carrier's edit capability.
	if c, ok := templateRevisionCapability(path); ok {
		return c
	}

	safe := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions || isReadViaPost(path)

	switch {
	// Session/account endpoints: any authenticated principal (so guests can log
	// out and manage their own password / API tokens).
	case path == "/login" || path == "/logout" || path == "/account" ||
		strings.HasPrefix(path, "/v1/auth/") || strings.HasPrefix(path, "/v1/account/"):
		return capRead

	// The MCP endpoint admits any signed-in role, guests included. Each tool
	// call is dispatched back through this policy as its own request, so the
	// operation it runs is authorized on its own. Deliberately not in
	// isReadViaPost: csrfExempt reuses that list, and /mcp needs no exemption
	// because it accepts only Bearer requests when auth is enabled.
	case path == "/mcp":
		return capRead

	// The assistant's chats are for those who may write, its reads too: a guest
	// has none. What a chat may do is decided per card, by the account's role.
	case path == assistantPath || strings.HasPrefix(path, assistantPath+"/"):
		return capWrite

	// Note apps' owner routes: reads need capRead and everything else capWrite,
	// the level of sharing a note. capRead alone is not enough for the GETs (the
	// entries view shows private fields, the frame carries draft code), so the
	// application layer's RequireNoteEditable carries the weight there.
	case isNoteAppOwnerPath(path):
		if safe {
			return capRead
		}
		return capWrite

	// System administration — restricted for reads and writes alike.
	case isSystemPath(path):
		return capSystem

	// Group import/export UI pages are write-oriented: viewable only by principals
	// who may actually import/export (users and up), not guests.
	case path == "/admin/export" || path == "/admin/import":
		return capWrite

	// The shares dashboard lists every shared note with its public token and is
	// an editor surface for reads and writes alike; a GET must not reach
	// isEditorPath's safe downgrade below, which made this page capRead (#120).
	case path == "/admin/shares":
		return capEditor

	// Category / Resource Category management — admin-only writes, open reads.
	case isTaxonomyPath(path):
		if safe {
			return capRead
		}
		return capTaxonomy

	// Editor-level operations — admin/editor writes, open reads.
	case isEditorPath(path):
		if safe {
			return capRead
		}
		return capEditor

	// Plugin block and display renders are reads, like GET block render, so a
	// guest reaches them on a plugin an operator opened. Deliberately not in
	// isReadViaPost: csrfExempt reuses that list, and render Lua can still
	// reach mah.db writers.
	case method == http.MethodPost && isPluginRenderPost(rawPath):
		return capRead

	// Everything else: reads open to all; writes need base write access.
	default:
		if safe {
			return capRead
		}
		return capWrite
	}
}

// templateRevisionCapability classifies the revision routes and History pages
// of the three Template Carriers: /v1/<carrier>/revisions[/...] and
// /<carrier>/revisions. The page path is reserved here so the History page
// cannot ship readable by every role.
func templateRevisionCapability(path string) (capability, bool) {
	for _, c := range templateRevisionCarriers {
		for _, base := range []string{c.apiPrefix + "/revisions", c.pagePrefix + "/revisions"} {
			if path == base || strings.HasPrefix(path, base+"/") {
				return c.edit, true
			}
		}
	}
	return 0, false
}

// isReadViaPost lists POST endpoints that are semantically reads (query
// execution), so read-only principals may use them.
func isReadViaPost(path string) bool {
	switch path {
	case "/v1/mrql", "/v1/mrql/validate", "/v1/mrql/complete",
		"/v1/mrql/explain", "/v1/mrql/export",
		"/v1/query/run", "/v1/mrql/saved/run", "/v1/search",
		"/v1/groups/export/estimate", "/v1/shortcodes/lint",
		"/v1/shortcodes/deferred":
		return true
	default:
		return false
	}
}

// pluginBlockBatchPath is the one plugin-code route that spans plugins: each
// block names its own plugin in its type, so the path names none.
const pluginBlockBatchPath = "/v1/plugins/block/render-batch"

// isPluginRenderPost matches the POST render routes exactly as the router
// registers them. It takes the raw path, not the .json/.body-normalized one:
// a suffixed variant matches no render route and falls through to the plugin
// JSON API catch-all, where a POST is a write.
func isPluginRenderPost(rawPath string) bool {
	if rawPath == pluginBlockBatchPath {
		return true
	}
	rest, ok := strings.CutPrefix(rawPath, "/v1/plugins/")
	if !ok {
		return false
	}
	for _, suffix := range []string{"/display/render", "/meta-editor/render"} {
		if name, matched := strings.CutSuffix(rest, suffix); matched {
			return name != "" && !strings.Contains(name, "/")
		}
	}
	return false
}

// isSystemPath matches admin-only system surfaces: settings, server/data stats,
// plugin management, and user administration (the latter added in a later phase).
//
// The template paths are matched exactly, so every new admin page has to be added
// here by hand. That is a real hazard and worth naming: a page omitted from this
// list falls through to the default branch below, where a GET is `safe` and returns
// capRead — so it works perfectly for the admin who built it and is *also* readable
// by editors, users and guests, with nothing failing. `/admin/users/edit` renders
// one account's username, role, scope group and disabled state, so it is listed
// here alongside the list page it edits. The /v1 side is already covered by the
// `/v1/user` prefix case below.
func isSystemPath(path string) bool {
	switch path {
	case "/admin/overview", "/admin/settings", "/plugins/manage", "/admin/plugin-command-runs",
		"/admin/users", "/admin/users/edit", "/logs", "/log":
		return true
	// Exact matches, deliberately not a "/v1/plugin/" prefix rule: /v1/plugin/actions
	// and /v1/plugin/displayTypes live under the same prefix and are meant to stay
	// capRead. What that means differs between the two, and neither is a
	// containment boundary: /v1/plugin/actions filters per plugin through
	// auth.PluginActionAccessFor, so a caller is not offered a button whose only
	// outcome is a 403, while /v1/plugin/displayTypes filters nothing — it reads no
	// principal at all, because every role's edit UI needs the display-type
	// registry. The cost of matching exactly is that a new management endpoint must
	// be added here by hand, which /v1/plugin/schedules was not — see
	// TestPluginManagementEndpoints_AreAdminOnly.
	case "/v1/plugin/enable", "/v1/plugin/disable", "/v1/plugin/scopedAccess", "/v1/plugin/settings", "/v1/plugin/purge-data", "/v1/plugin/install", "/v1/plugin/check-updates", "/v1/plugin/update", "/v1/plugin/uninstall", "/v1/plugin/schedules", "/v1/plugin/schedule/run", "/v1/plugin/scheduled-downloads", "/v1/plugin/scheduled-downloads/cancel", "/v1/plugin/command-runs", "/v1/plugin/command-run", "/v1/plugin/command-run/cancel", "/v1/plugins/manage":
		return true
	// Registering a file already on the server's disk reads any path under the
	// storage root, outside every subtree. AddLocalResource refuses it below
	// admin as well, for callers that never pass through this rule.
	case "/v1/resource/local":
		return true
	}
	switch {
	case strings.HasPrefix(path, "/v1/admin/server-stats"),
		path == "/v1/admin/jobs/migration-readiness",
		strings.HasPrefix(path, "/v1/admin/data-stats"),
		strings.HasPrefix(path, "/v1/admin/settings"),
		strings.HasPrefix(path, "/v1/admin/similarity"):
		return true
	case strings.HasPrefix(path, "/v1/user"): // /v1/user, /v1/users, /v1/user/delete (admin user management)
		return true
	case strings.HasPrefix(path, "/v1/log"): // /v1/logs, /v1/log, /v1/logs/entity — global audit log (admin only)
		return true
	}
	return false
}

// isTaxonomyPath matches Category, Resource Category, and Template Partial
// endpoints. Template partials expand inside every carrier's templates
// (including admin-managed Category surfaces), so their write gate matches the
// most privileged consumer — admin-only. Reads stay open.
func isTaxonomyPath(path string) bool {
	return strings.HasPrefix(path, "/v1/category") ||
		strings.HasPrefix(path, "/v1/resourceCategory") ||
		strings.HasPrefix(path, "/v1/templatePartial")
}

// isEditorPath matches editor-level operations. Reads of these surfaces remain
// open (handled by the caller's `safe` check); only writes require capEditor.
//
// Note sharing, group import/export, and plugin-action execution are
// deliberately NOT here: per product decision, plain users may also perform them
// (subject to group-subtree scoping), so they fall through to capWrite.
func isEditorPath(path string) bool {
	switch {
	// Bulk revoke from the admin shares dashboard, distinct from per-note sharing.
	// The dashboard page itself is gated in requiredCapability, because a GET page
	// listed here would be downgraded to capRead.
	case path == "/v1/admin/shares/bulk-revoke":
		return true
	// Relations and relation types.
	case strings.HasPrefix(path, "/v1/relation"):
		return true
	// Note types.
	case strings.HasPrefix(path, "/v1/noteType"), strings.HasPrefix(path, "/v1/note/noteType"):
		return true
	// Series.
	case strings.HasPrefix(path, "/v1/series"), path == "/v1/seriesList", path == "/v1/resource/removeSeries":
		return true
	// Saved queries (creating/editing/deleting). Running is read-via-POST above.
	case strings.HasPrefix(path, "/v1/query"), strings.HasPrefix(path, "/v1/mrql/saved"):
		return true
	default:
		return false
	}
}

// isPluginCodePath matches endpoints that execute plugin (Lua) code: the plugin
// JSON API catch-all, the block/display render endpoints, and plugin-served
// pages.
//
// Plugin host functions (mah.db.*) USED TO run against the unscoped database
// handle, which was the original reason for this deny. They no longer do:
// BindInvocation resolves the acting user's real account and binds its scope,
// and mah.db.mrql_query carries the actor through its own executor (see
// application_context.principalForPluginActor). The deny stays anyway, for two
// reasons that outlive the original one. Scope is not capability — role is
// enforced nowhere below server/, so a confined caller reaching plugin code
// could still perform an admin-only taxonomy write — and a plugin's Lua is
// operator-installed code that the subtree model was never designed to sandbox.
//
// Tree-based RBAC for plugins remains the planned follow-up; until then confined
// principals are denied these endpoints outright, fail-closed, consistent with
// every other scoped surface.
// pluginCodePathName returns the plugin a plugin-code path belongs to.
//
// Both route families put the name in the first segment after the prefix:
// /plugins/<name>/<page> and /v1/plugins/<name>/... (block render, display
// render, and the JSON API catch-all). An empty or missing name is still a
// plugin-code path — /v1/plugins/manage is one — and answers "" so the caller
// refuses it rather than treating an unparseable path as some named plugin's.
//
// A route that spans plugins breaks that assumption: its first segment is a
// route word, not a plugin. pluginBlockBatchPath is the one such route, and
// withAuthorization exempts it by exact match so its handler can gate each
// block. Any future multi-plugin route under these prefixes needs the same
// treatment, and its route word belongs in plugin_system's reservedPluginNames.
func pluginCodePathName(path string) (string, bool) {
	for _, prefix := range []string{"/v1/plugins/", "/plugins/"} {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		rest := strings.TrimPrefix(path, prefix)
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[:i]
		}
		return rest, true
	}
	return "", false
}

// withAuthorization enforces role-based access using requiredCapability. It runs
// after withAuthentication, so the principal (if any) is already on the context.
// When auth is disabled it is a no-op (the super-user principal satisfies all).
func withAuthorization(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !appCtx.AuthEnabled() {
			next.ServeHTTP(w, r)
			return
		}
		// Public, unauthenticated paths need no capability.
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		p := auth.PrincipalFromContext(r.Context())
		// Fail-closed by default: a group-confined principal reaches a plugin's
		// own surfaces only where an operator has said so, plugin by plugin.
		// SuperUser and unscoped roles (admin/editor/unscoped user) are
		// unaffected. A path whose plugin name cannot be read — /v1/plugins/manage
		// is the live case, and it is admin-only through isSystemPath anyway —
		// yields "" and is refused, because "which plugin is this?" has no answer
		// that could be allowed.
		//
		// The batch block render is skipped: it renders whichever plugin each
		// block's type names, so the "block" in its path is no plugin, and
		// GetPluginBlockBatchRenderHandler gates every block with
		// auth.PluginAccessFor instead. Exact path and method only: a prefix or
		// a variant (.json, GET) reaches the plugin JSON API catch-all, which
		// this gate must still cover.
		//
		// A GET of "/plugins/" is exempt too, by exact match: it names no
		// plugin, and its only route is a GET-only 301 to the /plugins
		// directory, which filters by the plugins the caller may reach. Other
		// methods stay gated. "/plugins" itself never matched the prefixes, so it needs no
		// exemption; "/plugins/x" and "/plugins//x" are not this path and stay
		// gated.
		directoryRedirect := r.Method == http.MethodGet && r.URL.Path == "/plugins/"
		batch := (r.Method == http.MethodPost && r.URL.Path == pluginBlockBatchPath) || directoryRedirect
		if name, isPluginPath := pluginCodePathName(r.URL.Path); isPluginPath && !batch && !p.IsAdmin() && (p.IsScoped() || p.RequiresScope()) {
			if name == "" || !appCtx.PluginAllowsScopedPrincipals(name) {
				denyAccess(appCtx, w, r)
				return
			}
		}
		if principalSatisfies(p, requiredCapability(r.Method, r.URL.Path)) {
			next.ServeHTTP(w, r)
			return
		}
		denyAccess(appCtx, w, r)
	})
}

func denyAccess(appCtx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	if wantsJSONResponse(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "insufficient permissions"})
		return
	}
	renderForbiddenPage(appCtx, w, r, "Your role does not have permission to view this page.")
}

// isNoteAppOwnerPath reports the note apps' owner routes: /v1/note/app, every
// route under it, and the share-token rotation.
func isNoteAppOwnerPath(path string) bool {
	return path == "/v1/note/app" || strings.HasPrefix(path, "/v1/note/app/") || path == "/v1/note/share/rotate"
}
