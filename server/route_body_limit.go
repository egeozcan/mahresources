package server

import (
	"net/http"
	"strings"

	"mahresources/server/api_handlers"
)

// Route-specific request body limits (design D14b). They are applied before any
// middleware reads the body, in particular before the CSRF check parses a form
// (csrfTokenFromRequest), so a cookie-authenticated form cannot make the server
// buffer more than the route's limit just to find the token is missing. The global
// JSON limit is off by default (MaxJSONBodySize), and these do not depend on it.
const (
	// reductionBodyLimit covers every /v1/reduction* route: ids and keys, capped
	// elementwise (500, 10,000) after a bounded decode.
	reductionBodyLimit = 1 << 20
	// bulkResourceDeleteBodyLimit covers /v1/resources/delete: at most 10,000 ids.
	bulkResourceDeleteBodyLimit = 1 << 20
	// resourceMergeBodyLimit covers /v1/resources/merge: a Winner and at most 199 Losers.
	resourceMergeBodyLimit = 256 << 10
	// noteBlockBodyLimit covers /v1/note/block (create and update). A spreadsheet
	// block's content is capped at 1 MiB measured without HTML escaping, but the
	// mr client sends json.Marshal output, which writes each <, > and & as six
	// bytes, so a valid workbook can be six times larger on the wire.
	noteBlockBodyLimit = 8 << 20
	// noteAppBodyLimit covers /v1/note/app (create) and /v1/note/app/content: an
	// app's html is capped at 512 KiB, and json.Marshal writes <, > and & as six
	// bytes each, so a valid app can be several times larger on the wire.
	noteAppBodyLimit = 4 << 20
	// noteAppGrantsBodyLimit covers /v1/note/app/grants: at most a few dozen
	// grants of a few KiB each.
	noteAppGrantsBodyLimit = 256 << 10
	// noteAppCallBodyLimit covers /v1/note/app/call, the same cap as the share
	// server's call route.
	noteAppCallBodyLimit = 64 << 10
	// noteAppSmallBodyLimit covers the owner routes whose body is a few ids or
	// names: grant/enable, grant/disable, pause, resume, check and share/rotate.
	noteAppSmallBodyLimit = 16 << 10
	// pluginBodyLimit covers the /v1/plugins/ endpoints except the batch block
	// render: a plugin API endpoint reads at most 1 MiB of body
	// (pluginAPIMaxBodySize) and the display render 64 KiB. It is one byte over,
	// so the plugin API handler's own read of max+1 bytes still sees an
	// oversized body and answers 413 rather than a read error.
	pluginBodyLimit = 1<<20 + 1
)

// routeBodyLimit is the byte limit for a request path, or 0 for none.
func routeBodyLimit(path string) int64 {
	path = strings.TrimSuffix(strings.TrimSuffix(path, ".json"), ".body")
	switch {
	case strings.HasPrefix(path, "/v1/reduction"):
		return reductionBodyLimit
	case path == "/v1/resources/delete":
		return bulkResourceDeleteBodyLimit
	case path == "/v1/resources/merge":
		return resourceMergeBodyLimit
	case path == "/v1/note/block":
		return noteBlockBodyLimit
	case path == "/v1/note/app" || path == "/v1/note/app/content":
		return noteAppBodyLimit
	case path == "/v1/note/app/grants":
		return noteAppGrantsBodyLimit
	case path == "/v1/note/app/call":
		return noteAppCallBodyLimit
	case path == "/v1/note/app/grant/enable", path == "/v1/note/app/grant/disable",
		path == "/v1/note/app/pause", path == "/v1/note/app/resume",
		path == "/v1/note/app/check", path == "/v1/note/share/rotate":
		return noteAppSmallBodyLimit
	case path == assistantPath+"/files":
		return assistantFileBodyLimit
	case strings.HasPrefix(path, assistantPath+"/"):
		return assistantBodyLimit
	case isPluginAgentPrepare(path):
		return pluginAgentPrepareBodyLimit
	case strings.HasPrefix(path, "/v1/plugins/") && path != "/v1/plugins/block/render-batch":
		return pluginBodyLimit
	}
	return 0
}

// withRouteBodyLimit wraps the body of the routes that have a limit. It is the
// outermost handler, so nothing reads the body first.
func withRouteBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limit := routeBodyLimit(r.URL.Path); limit > 0 && r.Body != nil && r.Method != http.MethodGet {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			r = api_handlers.MarkBodyBounded(r)
		}
		next.ServeHTTP(w, r)
	})
}
