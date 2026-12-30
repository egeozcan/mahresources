package server

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/spf13/afero"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/server/http_utils"
	"mahresources/server/mcpserver"
	"mahresources/server/openapi"
	"mahresources/server/template_handlers"

	"github.com/flosch/pongo2/v8"
)

// BuildPrimaryRouter assembles the primary mux.Router with every route, the
// 404 handler, and the file-system PathPrefix handlers registered. It is the
// shared router-construction path used by both CreateServer (which wraps it
// with security-headers middleware and embeds it in an http.Server) and the
// OpenAPI drift test (which walks the routes directly to detect missing spec
// entries). Exposing the router separately keeps the middleware wrapper
// BH-032 introduced from hiding the routes behind a http.HandlerFunc the
// drift test can't traverse.
func BuildPrimaryRouter(appContext *application_context.MahresourcesContext, fs afero.Fs, altFs map[string]string) *mux.Router {
	router := mux.NewRouter()

	// Give http_utils.HandleError the app's own error page. Installed here rather
	// than imported because template_context_providers imports http_utils, so the
	// direct dependency would be an import cycle. The same plugin enricher the
	// 404 and 403 pages use goes with it, so an API rejection a browser displays
	// renders identical chrome to every other page.
	http_utils.SetHTMLErrorRenderer(func(w http.ResponseWriter, r *http.Request, statusCode int, message string) {
		template_handlers.RenderHTMLError(w, r, statusCode, message, errorPageEnricher(appContext, r))
	})

	registerRoutes(router, appContext)

	// Build a context enricher that adds plugin info to error pages (404/403),
	// mirroring what wrapContextWithPlugins does for normal routes.
	router.NotFoundHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		template_handlers.RenderNotFound(w, r, errorPageEnricher(appContext, r))
	})

	filePathPrefix := "/files/"
	mainStorageRoot := ""
	if appContext != nil && appContext.Config != nil {
		mainStorageRoot = appContext.Config.FileSavePath
	}
	// Guard the raw file server: a group-limited principal may only download files
	// belonging to resources inside its subtree. Private application storage is
	// denied for every principal, including administrators.
	router.PathPrefix(filePathPrefix).Handler(cacheStoredFiles(filePathPrefix, appContext.AuthEnabled(),
		guardedFileServer(appContext, filePathPrefix, "", mainStorageRoot,
			protectStoredFiles(http.StripPrefix(filePathPrefix, http.FileServer(afero.NewHttpFs(fs).Dir("/")))))))
	// /public/ assets are served with a wildcard CORS header: the template
	// live-preview pane loads the app bundle as a module script from a
	// sandboxed (opaque-origin) iframe, and module fetches are CORS-gated.
	// These assets are auth-exempt static files, so the wildcard exposes
	// nothing that was not already world-readable.
	router.PathPrefix("/public/").Handler(compressStatic(corsStaticAssets(cacheHashedBuildAssets(
		http.StripPrefix("/public/", mimeTypeHandler(publicAssetFileServer("./public")))))))

	for key, systemName := range altFs {
		system := createCachedStorage(systemName)
		pathKey := fmt.Sprintf("/%v/", key)
		router.PathPrefix(pathKey).Handler(cacheStoredFiles(pathKey, appContext.AuthEnabled(),
			guardedFileServer(appContext, pathKey, key, systemName,
				protectStoredFiles(http.StripPrefix(pathKey, http.FileServer(afero.NewHttpFs(system).Dir("/")))))))
	}

	return router
}

// BuildRequestChain wraps router in the primary server's request middleware:
// body limits, authentication, CSRF, authorization. CreateServer and the MCP
// dispatcher both use it, and tests that need the real chain around their own
// routes call it too.
func BuildRequestChain(appContext *application_context.MahresourcesContext, router http.Handler) http.Handler {
	return withRouteBodyLimit(withAuthentication(appContext, withAuthenticatedAt(withCSRFProtection(appContext, withAuthorization(appContext, withPluginAgentApproval(appContext, withJSONBodyLimit(appContext, withAccountRecheckAfterBody(appContext, router))))))))
}

func CreateServer(appContext *application_context.MahresourcesContext, fs afero.Fs, altFs map[string]string) *http.Server {
	router := BuildPrimaryRouter(appContext, fs, altFs)

	// BH-032: wrap the primary router with a CSP-free subset of the share
	// server's security headers (clickjacking, MIME sniffing, Referer,
	// HSTS). The strict default-src 'self' CSP the share server ships blocks
	// enough primary-server template behaviour (inline scripts emitted by
	// shortcodes, plugin-provided <script>/<style> blocks, the a11y test
	// suite detected Alpine initialization timing regressions) that applying
	// it unmodified here would be net-negative for admin UX. A tighter
	// primary-server CSP is tracked as a separate follow-up so it can be
	// audited and rolled out on its own cadence, without reverting the
	// share-server hardening BH-032 shipped.
	// Wrap order (outermost first): security headers, then authentication, then
	// CSRF, then authorization. The auth middleware resolves the request
	// principal (or rejects unauthenticated access when auth is enabled); when
	// auth is disabled it injects an implicit administrator so behaviour matches
	// the historical no-auth deployment. CSRF runs after auth (so the session
	// token is on the context) and before authz; it is a no-op when auth is off.
	chain := BuildRequestChain(appContext, router)

	// The MCP endpoint dispatches every tool call back through chain as the
	// caller, so it sees exactly the authentication, roles, scope and limits
	// the REST API applies. Admission sits outside CSRF so a cookie-only
	// request is refused as unauthenticated rather than as a CSRF failure.
	handler := chain
	if appContext.Config.MCPEnabled {
		registry := openapi.NewRegistry()
		RegisterAPIRoutesWithOpenAPI(registry)
		mcpHandler, err := mcpserver.New(mcpserver.Options{
			Dispatch:            chain,
			Spec:                registry.GenerateSpec(),
			SigningKey:          appContext.DeferredSigningKey(),
			MaxRequestBody:      appContext.Config.MaxJSONBodySize,
			BrowserApprovalOnly: appContext.NoteAppsBrowserApproval,
			Share: func() mcpserver.ShareFacts {
				return mcpserver.ShareFacts{
					PublicURL: appContext.Settings().SharePublicURL(),
					Port:      appContext.Config.SharePort,
					Running:   appContext.ShareEnabled(),
				}
			},
			MRQL: func() mcpserver.MRQLFacts {
				env := appContext.MRQLStaticEnv()
				return mcpserver.MRQLFacts{
					Postgres:     env.Postgres,
					FullText:     env.FTS,
					DefaultLimit: appContext.MRQLDefaultLimit(),
					Rules:        application_context.MRQLLanguageReference(env.Postgres),
				}
			},
		})
		if err != nil {
			panic(fmt.Sprintf("mcp: %v", err))
		}
		router.Methods(http.MethodPost).Path(mcpserver.Path).Handler(mcpHandler)
		handler = mcpserver.Admission(appContext.AuthEnabled(), appContext.Config.MCPAllowedOrigins, chain)
	}

	return &http.Server{
		Addr:         appContext.Config.BindAddress,
		Handler:      withPrimarySecurityHeaders(handler),
		WriteTimeout: 45 * time.Minute,
		ReadTimeout:  45 * time.Minute,
	}
}

// errorPageEnricher returns the context enricher for the error pages (404, 403,
// and HandleError's HTML renderer). It always publishes the principal fields, so
// the menu's role guards and the account block match normal routes. The plugin
// surface (menu items, manager handle) is published only when a plugin manager is
// configured AND the request carries a principal: a public path such as
// /favicon.ico reaches here with none, and must not list plugin labels.
// It takes the request because the plugin render tags need the principal: the
// error pages extend the same base layout, whose six {% plugin_slot %} tags would
// otherwise run plugin Lua on the very 403 page a group-confined principal is
// sent to. _pluginManager, _requestContext and _pluginAccess are published
// together or not at all, so that tag's fail-closed check keeps working here.
func errorPageEnricher(appContext *application_context.MahresourcesContext, r *http.Request) func(ctx pongo2.Context) pongo2.Context {
	pm := appContext.PluginManager()
	return func(ctx pongo2.Context) pongo2.Context {
		setPrincipalTemplateFields(appContext, r, ctx)
		if pm == nil || auth.PrincipalFromContext(r.Context()) == nil {
			return ctx
		}
		ctx["_pluginManager"] = pm
		ctx["_requestContext"] = r.Context()
		access := auth.PluginAccessFor(r.Context(), appContext.PluginAllowsScopedPrincipals)
		ctx["_pluginAccess"] = access
		setPluginNavMenu(ctx, r, access, pm)
		ctx["hasPluginManager"] = true
		return ctx
	}
}

// renderForbiddenPage renders the styled 403 page for browser navigations,
// enriched with plugin nav so it matches the rest of the app.
func renderForbiddenPage(appContext *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request, message string) {
	template_handlers.RenderForbidden(w, r, message, errorPageEnricher(appContext, r))
}

func createCachedStorage(path string) afero.Fs {
	base := afero.NewBasePathFs(afero.NewOsFs(), path)
	layer := afero.NewMemMapFs()
	return afero.NewCacheOnReadFs(base, layer, 10*time.Minute)
}

// corsStaticAssets allows any origin to read the wrapped static responses.
// Needed by the template live-preview iframe (sandboxed, opaque origin) to
// load the app bundle: module scripts are always fetched in CORS mode.
func corsStaticAssets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next.ServeHTTP(w, r)
	})
}

// mimeTypeHandler wraps a handler to set correct Content-Type headers
func mimeTypeHandler(next http.Handler) http.Handler {
	mimeTypes := map[string]string{
		".css":   "text/css; charset=utf-8",
		".js":    "application/javascript; charset=utf-8",
		".mjs":   "application/javascript; charset=utf-8",
		".json":  "application/json; charset=utf-8",
		".svg":   "image/svg+xml",
		".png":   "image/png",
		".jpg":   "image/jpeg",
		".jpeg":  "image/jpeg",
		".gif":   "image/gif",
		".ico":   "image/x-icon",
		".woff":  "font/woff",
		".woff2": "font/woff2",
		".ttf":   "font/ttf",
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ext := strings.ToLower(filepath.Ext(r.URL.Path))
		if mimeType, ok := mimeTypes[ext]; ok {
			next.ServeHTTP(&mimeTypeResponseWriter{ResponseWriter: w, mimeType: mimeType}, r)
		} else {
			next.ServeHTTP(w, r)
		}
	})
}

// mimeTypeResponseWriter wraps ResponseWriter to force a specific Content-Type
type mimeTypeResponseWriter struct {
	http.ResponseWriter
	mimeType    string
	wroteHeader bool
}

func (w *mimeTypeResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.ResponseWriter.Header().Set("Content-Type", w.mimeType)
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *mimeTypeResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}
