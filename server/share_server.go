package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/flosch/pongo2/v8"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"gorm.io/gorm"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/server/api_handlers"
	"mahresources/server/template_handlers/loaders"
	"mahresources/server/template_handlers/template_context_providers"
	template_filters "mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

// templateBlock represents a block with decoded Content and State for template rendering
type templateBlock struct {
	ID        uint
	Type      string
	Content   map[string]interface{}
	State     map[string]interface{}
	QueryData map[string]interface{} // For query-based tables: contains "columns" and "rows"
	// QueryUnavailable is set when a query-based table's saved SQL was refused or
	// failed, so the page says so instead of rendering what looks like an empty
	// result. A query that ran and returned no rows leaves it false.
	QueryUnavailable bool
	// ContentJSON is the stored content as it is, for blocks the browser renders from
	// it (a spreadsheet's workbook, ADR 0013). The template escapes it into an attribute.
	ContentJSON string
	// TablesJSON is a spreadsheet's linked tables of the same Note (ADR 0014),
	// escaped into an attribute like ContentJSON.
	TablesJSON string
	// App is set for an app block: what the share page needs to wrap its frame.
	// It never carries the app's HTML.
	App *templateApp
}

// groupInfo holds group data for template rendering in shared views
type groupInfo struct {
	Name         string
	Description  string
	CategoryName string
}

// ShareServer is a separate HTTP server for serving shared notes publicly.
// It runs on a different port from the main server and only exposes
// shared content through cryptographically secure tokens.
type ShareServer struct {
	// mu serialises Start and Stop. Round 3, finding 3: neither took a lock, so
	// two of them racing wrote and read s.server concurrently (the detector flags
	// it) and could leave the context's listening flag disagreeing with what is
	// actually bound.
	mu     sync.Mutex
	server *http.Server
	// listener is held so Stop can release the port itself. srv.Shutdown does not
	// close a listener that srv.Serve has not registered yet, and Serve runs on the
	// goroutine Start spawned — so Stop used to return while the port was still
	// bound for as long as that goroutine went unscheduled. The next Start then hit
	// EADDRINUSE and reported sharing as failed. Closing it here makes "Stop has
	// returned" mean "the port is free", which is the only useful contract for a
	// restartable server.
	listener    net.Listener
	appContext  *application_context.MahresourcesContext
	templateSet *pongo2.TemplateSet
}

// NewShareServer creates a new ShareServer instance
func NewShareServer(appContext *application_context.MahresourcesContext) *ShareServer {
	// Initialize template set for shared templates
	templateSet := template_filters.NewSet("", loaders.MustNewLocalFileSystemLoader("./templates", make(map[string]string)))
	return &ShareServer{
		appContext:  appContext,
		templateSet: templateSet,
	}
}

// withSecurityHeaders wraps an http.Handler with the baseline security
// headers the share server needs on every response (success and error
// paths alike):
//
//   - X-Frame-Options: DENY — block clickjacking by refusing to render
//     shared notes inside a third-party iframe.
//   - X-Content-Type-Options: nosniff — MIME type sniffing off, so a
//     text/html response can never be interpreted as a script.
//   - Referrer-Policy: no-referrer — the share token lives in the URL path,
//     so any Referer leak when a shared note embeds an external-hosted image
//     or font would expose the token to that third party. Suppress entirely.
//   - Content-Security-Policy: default-src 'self' with 'unsafe-inline' for
//     script/style (Alpine.js uses inline x-data/x-show expressions and our
//     pongo2 templates ship inline <style> blocks). img-src includes data:
//     and blob: so base64-encoded previews and blob: lightbox URLs work.
//     frame-ancestors 'none' is the modern equivalent of X-Frame-Options.
//   - Strict-Transport-Security: max-age=180 days — a hint for browsers to
//     pin HTTPS when the share server sits behind a TLS-terminating proxy.
//     No-op over plain HTTP; not harmful.
//
// BH-032.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self' 'unsafe-inline'; "+
				"style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data: blob:; "+
				"font-src 'self'; "+
				"connect-src 'self'; "+
				"frame-ancestors 'none'")
		h.Set("Strict-Transport-Security", "max-age=15552000")
		next.ServeHTTP(w, r)
	})
}

// withPrimarySecurityHeaders wraps the primary server's router with the
// CSP-free subset of the share server's security headers (BH-032). The
// primary server's templates include remote-served images (resource
// thumbnails through alternative filesystems, plugin-provided previews)
// and inline scripts the strict share-server CSP rejects at parse time;
// shipping that CSP to the primary would break admin templates. The
// clickjacking / MIME / Referer / HSTS set is still applied because those
// protect against misconfiguration (accidental public exposure, partner
// iframe embedding) without depending on the page's resource graph.
//
// A tighter primary-server CSP is a follow-up once the template set is
// audited; tracked separately from BH-032 so it can ship independently.
func withPrimarySecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Strict-Transport-Security", "max-age=15552000")
		next.ServeHTTP(w, r)
	})
}

// Handler returns an http.Handler for the share server's routes (useful for testing).
func (s *ShareServer) Handler() http.Handler {
	return withSecurityHeaders(s.Router())
}

// Router returns the share server's routes, so a test can walk them: a route
// under /s/{token}/ that forgot the app-only guard fails the walk.
func (s *ShareServer) Router() *mux.Router {
	router := mux.NewRouter()
	s.registerShareRoutes(router)
	return router
}

// Start begins the share server on the specified address and port.
// If port is empty, the server is not started (share feature disabled).
//
// The listener is opened **synchronously** and a bind failure is returned to the
// caller. Finding 51: this used to call ListenAndServe inside a goroutine and
// return nil unconditionally, so `bind: address already in use` was written to
// stderr and thrown away — main.go's log.Fatalf could never fire, the very next
// line printed "Share server available at http://…", /admin/settings went on
// advertising the port, and the note sidebar went on handing out /s/<token> URLs
// that nothing in the process would ever answer. Measured on the unfixed code, in
// this order:
//
//	Share server starting on 127.0.0.1:8384
//	Share server available at http://127.0.0.1:8384
//	Share server error: listen tcp 127.0.0.1:8384: bind: address already in use
//
// Serving still happens in a goroutine — that is what "start" means — but if Serve
// ever returns unexpectedly the context is marked so the UI and the share endpoint
// stop offering a feature that is not working.
func (s *ShareServer) Start(bindAddress string, port string) error {
	if port == "" {
		return nil // Share server disabled
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	router := s.Router()

	addr := fmt.Sprintf("%s:%s", bindAddress, port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      withSecurityHeaders(router), // BH-032
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		s.appContext.MarkShareServerFailed()
		return fmt.Errorf("share server could not bind %s: %w", addr, err)
	}

	s.server = srv
	s.listener = listener
	s.appContext.MarkShareServerListening()
	log.Printf("Share server listening on %s", addr)
	// srv, not s.server: the goroutine outlives the field. Round 3, finding 3 —
	// after a Stop and a restart, s.server is a *different* server, so the old
	// goroutine was serving its listener through whatever handler had replaced it
	// and reporting its exit against the wrong one. isCurrentServer keeps a dying
	// old attempt from marking a healthy new one as broken.
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Share server error: %v", err)
			if !s.isCurrentServer(srv) {
				return
			}
			s.appContext.MarkShareServerFailed()
			s.appContext.Logger().Warning(
				models.LogActionUpdate, "share", nil, addr,
				"Share server stopped serving: "+err.Error(), nil,
			)
		}
	}()

	return nil
}

// isCurrentServer reports whether srv is still the server this ShareServer is
// running, so a goroutine belonging to a superseded attempt stays quiet.
func (s *ShareServer) isCurrentServer(srv *http.Server) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.server == srv
}

// Stop gracefully shuts down the share server with a 5 second timeout.
//
// Round 3, finding 3: this used to leave the context's listening flag set, so
// after a shutdown every note page went on offering /s/<token> links and
// POST /v1/note/share went on minting tokens for a port nothing was answering —
// finding 7 again, through a state that had simply gone stale. Stopping a server
// is the clearest possible evidence that it is not listening.
func (s *ShareServer) Stop() error {
	s.mu.Lock()
	srv, listener := s.server, s.listener
	s.server, s.listener = nil, nil
	// The port is released here, inside the critical section, so a Start that is
	// waiting on this lock cannot find the old listener still bound. Serve's own
	// `defer l.Close()` will close it a second time on its way out; net listeners
	// tolerate that, and Serve wraps it in onceCloseListener anyway.
	if listener != nil {
		_ = listener.Close()
	}
	s.mu.Unlock()

	if srv == nil {
		return nil
	}
	s.appContext.MarkShareServerStopped()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Shutdown reports the first error from closing the server's listeners, and we
	// closed this one ourselves a few lines up so the port would be free before
	// this function returned. "already closed" is therefore the expected outcome
	// of a clean stop, not a failure to stop, and reporting it would make every
	// successful Stop look like a broken one to its caller.
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// registerShareRoutes sets up all routes for the share server
func (s *ShareServer) registerShareRoutes(router *mux.Router) {
	// Shared note view
	router.Methods(http.MethodGet).Path("/s/{token}").HandlerFunc(s.handleSharedNote)

	// Block state update (for interactive todos)
	router.Methods(http.MethodPost).Path("/s/{token}/block/{blockId}/state").HandlerFunc(s.handleBlockStateUpdate)

	// Calendar events for calendar blocks
	router.Methods(http.MethodGet).Path("/s/{token}/block/{blockId}/calendar/events").HandlerFunc(s.handleCalendarEvents)

	// Resource serving (for gallery images)
	router.Methods(http.MethodGet).Path("/s/{token}/resource/{hash}").HandlerFunc(s.handleSharedResource)

	// Note apps: the sandboxed frame, the bridge's call route and its health report
	s.registerNoteAppRoutes(router)

	// Static assets
	router.PathPrefix("/public/").Handler(compressStatic(cacheHashedBuildAssets(http.StripPrefix("/public/", mimeTypeHandler(publicAssetFileServer("public"))))))
}

// handleSharedNote serves a shared note by its token
func (s *ShareServer) handleSharedNote(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	token := vars["token"]

	note, err := s.appContext.GetNoteByShareToken(token)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	// Render the shared note template
	s.renderSharedNote(w, note, token)
}

// maxShareBlockStateBodyBytes caps the anonymous block state write body. A todos
// state is a short list of item IDs, so 64 KiB is far above legitimate use.
const maxShareBlockStateBodyBytes = 64 << 10

// handleBlockStateUpdate updates a block's state (e.g., todo checkbox)
// It validates that the token is valid and the block belongs to the note
func (s *ShareServer) handleBlockStateUpdate(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	token := vars["token"]
	blockIdStr := vars["blockId"]

	// Verify token and get note
	note, err := s.appContext.GetNoteByShareToken(token)
	if err != nil || s.appOnly(note) {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	// Parse block ID (strict: reject partial matches like "123abc")
	blockIdParsed, err := strconv.ParseUint(blockIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid block ID", http.StatusBadRequest)
		return
	}
	blockId := uint(blockIdParsed)

	// allowedStateBlockTypes is the set of block types that permit state writes via
	// a share token. Only todos blocks are intended for share-side state writes
	// (checkbox toggling by anonymous viewers). All other types are read-only.
	// BH-031: expand this list explicitly if future block types need share-token state writes.
	var allowedStateBlockTypes = map[string]bool{
		"todos": true,
	}

	// Verify block belongs to this note and resolve its type for the allowlist check.
	var targetBlock *models.NoteBlock
	for _, block := range note.Blocks {
		if block.ID == blockId {
			targetBlock = block
			break
		}
	}
	if targetBlock == nil {
		http.Error(w, "Block not found", http.StatusNotFound)
		return
	}

	// Enforce block-type allowlist: reject non-todo blocks with 403.
	// The check runs after token→note resolution to avoid leaking block-existence
	// info on invalid tokens.
	if !allowedStateBlockTypes[targetBlock.Type] {
		http.Error(w, "Block type does not allow share-token state writes", http.StatusForbidden)
		return
	}

	// Update block state. The body is capped here, independent of the primary
	// server's JSON limit and of Content-Type, because this route is anonymous.
	r.Body = http.MaxBytesReader(w, r.Body, maxShareBlockStateBodyBytes)
	err = s.appContext.UpdateBlockStateFromRequest(blockId, r)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		// The block was deleted after the lookup above found it: the same
		// answer as a block that was never on the note.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			http.Error(w, "Block not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"success": true}`))
}

// handleCalendarEvents returns calendar events for a calendar block in a shared note
func (s *ShareServer) handleCalendarEvents(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	token := vars["token"]
	blockIdStr := vars["blockId"]

	// Verify token and get note
	note, err := s.appContext.GetNoteByShareToken(token)
	if err != nil || s.appOnly(note) {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	// Parse block ID (strict: reject partial matches like "123abc")
	blockIdParsed, err := strconv.ParseUint(blockIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid block ID", http.StatusBadRequest)
		return
	}
	blockId := uint(blockIdParsed)

	// Verify block belongs to this note and is a calendar block
	blockBelongsToNote := false
	for _, block := range note.Blocks {
		if block.ID == blockId && block.Type == "calendar" {
			blockBelongsToNote = true
			break
		}
	}
	if !blockBelongsToNote {
		http.Error(w, "Block not found", http.StatusNotFound)
		return
	}

	// Parse date range from query params
	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")
	if startStr == "" || endStr == "" {
		http.Error(w, "start and end dates required", http.StatusBadRequest)
		return
	}

	start, err := time.Parse("2006-01-02", startStr)
	if err != nil {
		http.Error(w, "invalid start date", http.StatusBadRequest)
		return
	}

	end, err := time.Parse("2006-01-02", endStr)
	if err != nil {
		http.Error(w, "invalid end date", http.StatusBadRequest)
		return
	}
	end = end.Add(24*time.Hour - time.Second)

	// Fetch calendar events, resolving resource sources as the sharer (issue #89)
	response, err := s.appContext.ShareReaderFor(note).GetCalendarEvents(blockId, start, end)
	if err != nil {
		log.Printf("Shared calendar block %d: failed to load events: %v", blockId, err)
		http.Error(w, "Failed to load calendar", http.StatusInternalServerError)
		return
	}

	// Per-calendar errors carry Go error text, which includes the private feed
	// URL and resource lookups. The operator's copy is logged by
	// GetCalendarEvents, so anonymous visitors get a fixed message instead.
	for i := range response.Errors {
		response.Errors[i].Error = "calendar unavailable"
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// handleSharedResource serves a resource (image/file) that belongs to a shared note
// It validates that the token is valid and the resource is referenced in the note
// (either in note.Resources or in a gallery block)
func (s *ShareServer) handleSharedResource(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	token := vars["token"]
	hash := vars["hash"]

	// Verify token
	note, err := s.appContext.GetNoteByShareToken(token)
	if err != nil || s.appOnly(note) {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	// Block references resolve as the account that shared the note (issue #89).
	reader := s.appContext.ShareReaderFor(note)

	// Check if resource is in note.Resources
	resourceAllowed := false
	for _, resource := range note.Resources {
		if resource.Hash == hash {
			resourceAllowed = true
			break
		}
	}

	// If not found in note.Resources, check gallery blocks
	if !resourceAllowed {
		// Collect resource IDs from gallery blocks
		resourceIdsSet := make(map[uint]bool)
		for _, block := range note.Blocks {
			if block.Type != "gallery" {
				continue
			}
			// The same reader the scope checks use (issue #89).
			if refs, err := block_types.ExtractBlockReferences(block.Type, json.RawMessage(block.Content)); err == nil {
				for _, id := range refs.ResourceIDs {
					resourceIdsSet[id] = true
				}
			}
		}

		// Load those resources and check if hash matches
		if len(resourceIdsSet) > 0 {
			resourceIds := make([]uint, 0, len(resourceIdsSet))
			for id := range resourceIdsSet {
				resourceIds = append(resourceIds, id)
			}
			if resources, err := reader.GetResourcesWithIds(&resourceIds); err == nil {
				for _, resource := range resources {
					if resource.Hash == hash {
						resourceAllowed = true
						break
					}
				}
			}
		}
	}

	if !resourceAllowed {
		http.Error(w, "Resource not found", http.StatusNotFound)
		return
	}

	// Serve the resource
	reader.ServeResourceByHash(w, r, hash)
}

// renderSharedNote renders a shared note using templates
// normalizeTableBlockContent rewrites legacy array-format manual table content
// (string columns and/or array rows) into the object form the shared template
// expects: {id,label} columns and rows keyed by column id. This mirrors
// blockTable.js _normalizeColumns/_normalizeRows. Query-mode tables (no
// "columns" key) are left untouched.
func normalizeTableBlockContent(content map[string]interface{}) {
	rawCols, ok := content["columns"].([]interface{})
	if !ok || len(rawCols) == 0 {
		return
	}

	colIDs := make([]string, len(rawCols))
	normCols := make([]interface{}, len(rawCols))
	for i, c := range rawCols {
		switch col := c.(type) {
		case string:
			id := fmt.Sprintf("col_%d", i)
			colIDs[i] = id
			normCols[i] = map[string]interface{}{"id": id, "label": col}
		case map[string]interface{}:
			id, _ := col["id"].(string)
			if id == "" {
				id = fmt.Sprintf("col_%d", i)
				col["id"] = id
			}
			if _, has := col["label"]; !has {
				col["label"] = id
			}
			colIDs[i] = id
			normCols[i] = col
		default:
			id := fmt.Sprintf("col_%d", i)
			colIDs[i] = id
			normCols[i] = map[string]interface{}{"id": id, "label": fmt.Sprintf("%v", c)}
		}
	}
	content["columns"] = normCols

	rawRows, ok := content["rows"].([]interface{})
	if !ok {
		return
	}
	normRows := make([]interface{}, len(rawRows))
	for i, r := range rawRows {
		if arr, isArr := r.([]interface{}); isArr {
			obj := make(map[string]interface{}, len(colIDs))
			for j, id := range colIDs {
				if j < len(arr) {
					obj[id] = arr[j]
				} else {
					obj[id] = ""
				}
			}
			normRows[i] = obj
		} else {
			normRows[i] = r
		}
	}
	content["rows"] = normRows
}

// processShareTemplates renders a NoteType's CustomHeader and CustomCSS for the
// public /s/<token> page, but only when the type has opted in via
// ApplyTemplatesToShares. Templates run in a deliberately restricted mode
// appropriate to an anonymous surface (Phase 6 work item 2):
//
//   - QueryExecutor is nil: [mrql] must not run queries on the unauthenticated
//     surface (it would leak beyond the shared note and add DB load). With the
//     failure markers this renders an HTML comment, not raw shortcode text.
//   - PluginRenderer is nil: plugin Lua runs against the unscoped DB handle, so
//     an anonymous surface must never trigger it. [plugin:*] renders a comment.
//   - ForceReadOnly forces every [meta] non-editable, so the page ships no edit
//     affordance that would POST to the primary server.
//
// [property]/[conditional]/[each]/[link]/[partial]/[excerpt] are pure functions
// over the already-authorized note and run normally; [partial] resolution is a
// plain DB read, so the resolver is wired. WithPublicSharePage tells [excerpt]
// to leave out its more= link, which would point at a detail page this server
// does not serve.
func (s *ShareServer) processShareTemplates(note *models.Note) (header, css string) {
	if note.NoteType == nil || !note.NoteType.ApplyTemplatesToShares {
		return "", ""
	}
	if note.NoteType.CustomHeader == "" && (note.NoteType.CustomCSS+"\n"+note.NoteType.CustomHeaderCSS) == "" {
		return "", ""
	}
	metaCtx := template_filters.BuildMetaContextForEntity(note, s.appContext)
	if metaCtx == nil {
		return "", ""
	}
	metaCtx.ForceReadOnly = true

	reqCtx := shortcodes.WithPartialResolver(context.Background(), template_filters.BuildPartialResolver(s.appContext))
	reqCtx = shortcodes.WithPublicSharePage(reqCtx)
	// The visitor reached this page with the note's share token, and nothing
	// here renders another entity, so a header that prints it discloses nothing.
	reqCtx = shortcodes.WithCredentialFieldsVisible(reqCtx, true)
	if note.NoteType.CustomHeader != "" {
		header = shortcodes.Process(reqCtx, note.NoteType.CustomHeader, *metaCtx, nil, nil)
	}
	if note.NoteType.CustomCSS != "" || note.NoteType.CustomHeaderCSS != "" {
		var parts []string
		for _, part := range []string{note.NoteType.CustomCSS, note.NoteType.CustomHeaderCSS} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		css = shortcodes.Process(shortcodes.WithinCSS(reqCtx), shortcodes.JoinCSS(parts...), *metaCtx, nil, nil)
	}
	return header, css
}

// sharedCalendarContent projects a calendar block's Content to the fields an
// anonymous visitor needs: each calendar's id, name and color. The source
// (private ICS URL or resource ID) is dropped. The typed decode means any
// field added later is dropped by default. On a decode error it returns an
// empty list, never the raw content.
func sharedCalendarContent(raw []byte) map[string]interface{} {
	out := []interface{}{}
	if len(raw) > 0 {
		var typed struct {
			Calendars []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Color string `json:"color"`
			} `json:"calendars"`
		}
		if err := json.Unmarshal(raw, &typed); err != nil {
			log.Printf("Error decoding calendar block content for share page: %v", err)
		} else {
			for _, cal := range typed.Calendars {
				out = append(out, map[string]interface{}{
					"id":    cal.ID,
					"name":  cal.Name,
					"color": cal.Color,
				})
			}
		}
	}
	return map[string]interface{}{"calendars": out}
}

// sharedTemplateNote is the note a share page's templates render against: a
// shallow copy whose calendar blocks carry sharedCalendarContent, the same
// projection the page's own calendar block publishes. [property] walks any
// field of the note, so against the stored note Blocks.N.Content printed the
// private feed URLs that projection drops (#160).
func sharedTemplateNote(note *models.Note) *models.Note {
	copied := *note
	copied.Blocks = make([]*models.NoteBlock, len(note.Blocks))
	for i, block := range note.Blocks {
		if block == nil || block.Type != "calendar" {
			copied.Blocks[i] = block
			continue
		}
		projected := *block
		raw, err := json.Marshal(sharedCalendarContent(block.Content))
		if err != nil {
			raw = []byte(`{"calendars":[]}`)
		}
		projected.Content = raw
		copied.Blocks[i] = &projected
	}
	return &copied
}

func (s *ShareServer) renderSharedNote(w http.ResponseWriter, note *models.Note, shareToken string) {
	template := pongo2.Must(s.templateSet.FromFile("/shared/displayNote.tpl"))

	// SharedNoteExposure decides what this page shows; the template renders by it.
	exposure := application_context.SharedNoteExposure(note)
	if exposure.AppOnly {
		s.renderSharedAppNote(w, template, note, shareToken, exposure)
		return
	}

	// Block references resolve as the account that shared the note (issue #89).
	reader := s.appContext.ShareReaderFor(note)

	// Collect all group IDs from references blocks and resource IDs from gallery blocks
	groupIdsSet := make(map[uint]bool)
	resourceIdsSet := make(map[uint]bool)

	// The Note's table blocks, for the spreadsheets that link them
	tableSources := make(map[uint]sharedTableSource)

	// Convert blocks to template-friendly format with decoded JSON
	blocks := make([]templateBlock, 0, len(note.Blocks))
	for _, block := range note.Blocks {
		tb := templateBlock{
			ID:      block.ID,
			Type:    block.Type,
			Content: make(map[string]interface{}),
			State:   make(map[string]interface{}),
		}

		// Decode Content JSON
		if len(block.Content) > 0 {
			if block.Type == "table" {
				tb.Content = decodeSharedTable(block.Content)
			} else if err := json.Unmarshal(block.Content, &tb.Content); err != nil {
				log.Printf("Error decoding block content: %v", err)
			}
		}

		// Decode State JSON
		if len(block.State) > 0 {
			if err := json.Unmarshal(block.State, &tb.State); err != nil {
				log.Printf("Error decoding block state: %v", err)
			}
		}

		// A calendar block's stored Content holds private ICS feed URLs and
		// resource IDs. Publish only the display fields the page reads.
		if block.Type == "calendar" {
			tb.Content = sharedCalendarContent(block.Content)
		}

		// The whole workbook is published: the grid computes it in the reader's browser
		if block.Type == "spreadsheet" {
			tb.ContentJSON = string(block.Content)
		}

		// Heading level decodes from JSON as float64, which pongo2 does not treat
		// as equal to the integer literals the template compares against
		// (`level == 1`). Coerce to int so the level-to-tag mapping works at all
		// (without this every heading falls through to the lowest-level branch).
		if block.Type == "heading" {
			if lvl, ok := tb.Content["level"].(float64); ok {
				tb.Content["level"] = int(lvl)
			}
		}

		// Block references are read with the helper the write- and share-time
		// scope checks use, so what was checked is what is resolved (issue #89).
		var refs block_types.BlockReferences
		switch block.Type {
		case "references", "gallery", "table":
			var err error
			if refs, err = block_types.ExtractBlockReferences(block.Type, json.RawMessage(block.Content)); err != nil {
				log.Printf("Error reading block references: %v", err)
			}
		}

		// Collect group IDs from references blocks
		for _, id := range refs.GroupIDs {
			groupIdsSet[id] = true
		}

		// Collect resource IDs from gallery blocks
		for _, id := range refs.ResourceIDs {
			resourceIdsSet[id] = true
		}

		// Fetch query data for table blocks with queryId
		if block.Type == "table" {
			// Normalize legacy array-format manual content (string columns /
			// array rows) into the object form the template expects. Without
			// this, pongo2 errors on `col.label` against a string and 500s the
			// whole shared note.
			normalizeTableBlockContent(tb.Content)
			if refs.QueryID != nil {
				queryId := *refs.QueryID
				params := make(map[string]any, len(refs.QueryParams))
				for k, v := range refs.QueryParams {
					params[k] = v
				}
				// Execute query
				if queryData, err := fetchTableQueryData(reader, queryId, params); err == nil {
					tb.QueryData = queryData
				} else {
					log.Printf("Error fetching table query data: %v", err)
					tb.QueryUnavailable = true
				}
			}
			tableSources[block.ID] = sharedTableSource{raw: block.Content, query: refs.QueryID != nil, queryData: tb.QueryData}
		}

		blocks = append(blocks, tb)
	}
	for i := range blocks {
		if blocks[i].Type == "spreadsheet" {
			blocks[i].TablesJSON = linkedTablesJSON(blocks[i].Content, tableSources)
		}
	}

	// Build resource hash map from gallery block resources
	// Use float64 keys since JSON numbers come as float64
	resourceHashMap := make(map[float64]string)
	resourceNameMap := make(map[float64]string)
	if len(resourceIdsSet) > 0 {
		resourceIds := make([]uint, 0, len(resourceIdsSet))
		for id := range resourceIdsSet {
			resourceIds = append(resourceIds, id)
		}
		if resources, err := reader.GetResourcesWithIds(&resourceIds); err == nil {
			for _, resource := range resources {
				resourceHashMap[float64(resource.ID)] = resource.Hash
				resourceNameMap[float64(resource.ID)] = resource.Name
			}
		}
	}

	// Build group data map with full group info for tooltips
	groupDataMap := make(map[float64]any)
	if len(groupIdsSet) > 0 {
		groupIds := make([]uint, 0, len(groupIdsSet))
		for id := range groupIdsSet {
			groupIds = append(groupIds, id)
		}
		if groups, err := reader.GetGroupsWithIds(&groupIds); err == nil {
			for _, group := range groups {
				// Use float64 key since JSON numbers come as float64
				info := groupInfo{
					Name:        group.Name,
					Description: group.Description,
				}
				if group.Category != nil {
					info.CategoryName = group.Category.Name
				}
				groupDataMap[float64(group.ID)] = info
			}
		}
	}

	// Opt-in NoteType templating for the public share page (Phase 6 item 2).
	// It reads the blocks the page publishes, not the stored ones (#160).
	shareCustomHeader, shareCustomCSS := s.processShareTemplates(sharedTemplateNote(note))

	ctx := pongo2.Context{
		"note":            note,
		"blocks":          blocks,
		"pageTitle":       note.Name,
		"shareToken":      shareToken,
		"resourceHashMap": resourceHashMap,
		"resourceNameMap": resourceNameMap,
		"groupDataMap":    groupDataMap,
		"assetVersion":    template_context_providers.AssetVersion,
		"customHeader":    shareCustomHeader,
		"customCSS":       shareCustomCSS,
		"exposure":        exposure,
		"showHeader":      exposure.Has("header"),
		"showDescription": exposure.Has("description"),
		// The share page renders the note's Description and text blocks, so
		// they are sanitized under auth as on the primary server (#92).
		"authEnabled": s.appContext.AuthEnabled(),
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := template.ExecuteWriter(ctx, w); err != nil {
		log.Printf("Error rendering shared note template: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// fetchTableQueryData executes a query and returns data formatted for table display.
//
// It goes through api_handlers.TableBlockQueryData, the same conversion
// /v1/note/block/table/query uses, rather than repeating it. Round 3, finding 5:
// this used to key each row by the raw column name — so a repeated name lost a
// value exactly as the API endpoint did — and to turn every []byte into a string,
// so a binary column rendered as mojibake in a public page while the logged-in
// view of the same query showed base64. One rule, one place.
//
// reader is the sharer-bound context (ShareReaderFor), so a scoped or deny-all
// sharer meets RunReadOnlyQuery's group-limited deny (issue #89). Rows are read
// inside RunReadOnlyQuery's callback, i.e. within its read-only transaction.
//
// The share server is anonymous whatever -auth says, so unlike the logged-in
// table endpoint it never runs saved SQL on a read-only handle that is not
// verified: on PostgreSQL, a DB_READONLY_DSN role that can still SELECT
// notes.share_token (or any table saved SQL may not read) would publish it to
// every visitor (#153). The block renders without its query data, as for any
// other query failure.
func fetchTableQueryData(reader *application_context.MahresourcesContext, queryId uint, params map[string]any) (map[string]interface{}, error) {
	if problem := reader.ReadOnlyDBProblem(); problem != "" {
		return nil, fmt.Errorf("saved SQL is not run for the share page: %s", problem)
	}
	var data map[string]interface{}
	err := reader.RunReadOnlyQuery(queryId, params, func(rows *sqlx.Rows) error {
		var readErr error
		data, readErr = api_handlers.TableBlockQueryData(rows)
		return readErr
	})
	return data, err
}
