package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/v8"
	"github.com/gorilla/mux"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/server/template_handlers/template_context_providers"
)

// The share server's three app routes
// (docs/plans/2026-12-14-note-apps.md, "Visitor surface"):
//
//	GET  /s/{token}/app/{blockId}/frame   the sandboxed app document
//	POST /s/{token}/app/{blockId}/call    one bridge call
//	POST /s/{token}/app/{blockId}/health  the host bridge's health report
//
// Every one resolves the token and block first, through the light resolver that
// reads ids only, and only then touches a limiter, so a garbage token costs a
// lookup and creates no bucket.

const (
	maxNoteAppCallBodyBytes   = 64 << 10
	maxNoteAppHealthBodyBytes = 4 << 10
)

func (s *ShareServer) registerNoteAppRoutes(router *mux.Router) {
	router.Methods(http.MethodGet).Path("/s/{token}/app/{blockId}/frame").HandlerFunc(s.handleNoteAppFrame)
	router.Methods(http.MethodPost).Path("/s/{token}/app/{blockId}/call").HandlerFunc(s.handleNoteAppCall)
	router.Methods(http.MethodPost).Path("/s/{token}/app/{blockId}/health").HandlerFunc(s.handleNoteAppHealth)
}

// appOnly reports whether a note's share page shows only its apps. Every legacy
// token route calls it first and answers 404 when it is true: a block added after
// approval, an attached HTML file or a description with markup must never meet
// the share origin next to the app's call route. A route walk test fails when a
// new /s/{token}/ route forgets it.
func (s *ShareServer) appOnly(note *models.Note) bool {
	return application_context.NoteHasAppBlock(note)
}

func writeNoteAppJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeNoteAppError(w http.ResponseWriter, e *application_context.NoteAppError) {
	body := map[string]any{"code": e.Code, "message": e.Message}
	if len(e.FieldErrors) > 0 {
		body["fieldErrors"] = e.FieldErrors
	}
	if e.RetryAfter > 0 {
		body["retryAfter"] = e.RetryAfter
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	writeNoteAppJSON(w, e.HTTPStatus(), map[string]any{"error": body})
}

// resolveNoteAppRoute parses the block id and resolves the share. It writes the
// 404 (or 429 when the per-IP/64 invalid-token probe budget is exhausted) and
// returns nil when there is nothing to serve.
func (s *ShareServer) resolveNoteAppRoute(w http.ResponseWriter, r *http.Request) (*application_context.AppShareRef, string) {
	vars := mux.Vars(r)
	token := vars["token"]
	ip := s.appContext.ClientIP(r)
	if ok, retry := s.limiter.CheckMissAllowed(ip); !ok {
		secs := int((retry + 999_999_999) / 1_000_000_000)
		if secs < 1 {
			secs = 1
		}
		writeNoteAppError(w, &application_context.NoteAppError{
			Code:       application_context.NoteAppRateLimited,
			Message:    "Too many requests from your connection.",
			RetryAfter: secs,
		})
		return nil, token
	}
	blockID, err := strconv.ParseUint(vars["blockId"], 10, 64)
	if err == nil {
		var ref *application_context.AppShareRef
		if ref, err = s.appContext.ResolveAppShare(token, uint(blockID)); err == nil {
			return ref, token
		}
	}
	s.limiter.RecordMiss(ip)
	writeNoteAppError(w, &application_context.NoteAppError{Code: application_context.NoteAppNotFound, Message: "Not found."})
	return nil, token
}

// ---- frame -----------------------------------------------------------------

func (s *ShareServer) handleNoteAppFrame(w http.ResponseWriter, r *http.Request) {
	ref, token := s.resolveNoteAppRoute(w, r)
	if ref == nil {
		return
	}
	if ok, retry := s.appContext.NoteAppLimiter().Allow(token, s.appContext.ClientIP(r), application_context.NoteAppCallFrame); !ok {
		secs := int((retry + 999_999_999) / 1_000_000_000)
		if secs < 1 {
			secs = 1
		}
		setNoteAppFrameHeaders(w.Header(), "")
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, noteAppFixedPage("App", noteAppRetrySentence(secs)))
		return
	}

	apps, err := s.appContext.SharedApps(ref.NoteID)
	var app *application_context.SharedApp
	for i := range apps {
		if apps[i].BlockID == ref.BlockID {
			app = &apps[i]
		}
	}
	if err != nil || app == nil {
		writeNoteAppError(w, &application_context.NoteAppError{Code: application_context.NoteAppUnavailable, Message: "This app is temporarily unavailable."})
		return
	}

	var doc, etag string
	if app.Published == nil {
		etag = noteAppFrameETag("unpublished", app.Title, app.Label)
		doc = noteAppFixedPage(app.Label, "This app hasn't been published yet.")
	} else {
		etag = noteAppFrameETag(app.ContentHash, app.Title, app.Label)
		doc = noteAppFrameDocument(app.Title, app.Label, app.Published.Lang, app.Published.HTML, true)
	}
	setNoteAppFrameHeaders(w.Header(), etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = io.WriteString(w, doc)
}

func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" || p == etag || strings.TrimPrefix(p, "W/") == etag {
			return true
		}
	}
	return false
}

// ---- call ------------------------------------------------------------------

// requireJSON answers 415 unless the request is application/json, so a
// cross-site HTML form (which can only send a simple content type) cannot post
// to a call route.
func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeNoteAppJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": map[string]any{
			"code": application_context.NoteAppInvalid, "message": "This route accepts application/json only."}})
		return false
	}
	return true
}

func readCappedBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeNoteAppError(w, &application_context.NoteAppError{Code: application_context.NoteAppTooLarge, Message: "That's more data than this app accepts."})
		} else {
			writeNoteAppError(w, &application_context.NoteAppError{Code: application_context.NoteAppInvalid, Message: "Some fields need attention."})
		}
		return nil, false
	}
	return body, true
}

func (s *ShareServer) noteAppCookieSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if s.appContext.Config != nil && s.appContext.Config.TrustProxyHeaders && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(s.appContext.Settings().SharePublicURL()), "https://")
}

func (s *ShareServer) handleNoteAppCall(w http.ResponseWriter, r *http.Request) {
	ref, token := s.resolveNoteAppRoute(w, r)
	if ref == nil {
		return
	}
	// The token and block resolved, so this request counts. It is counted here,
	// as the frame and health routes do, before the body is read or decoded and
	// before anything about the app is read: a malformed or oversized body costs
	// what a good one does. What the op's class adds (a write's budgets, a query's)
	// is spent once the op is known, without counting the call a second time, and
	// the dispatcher is told not to count it at all.
	clientIP := s.appContext.ClientIP(r)
	if nerr := s.appContext.SpendNoteAppRequest(token, clientIP); nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}
	if !requireJSON(w, r) {
		return
	}
	body, ok := readCappedBody(w, r, maxNoteAppCallBodyBytes)
	if !ok {
		return
	}
	grant, op, args, nerr := application_context.DecodeNoteAppCallBody(body)
	if nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}
	if nerr := s.appContext.SpendNoteAppCallClass(token, clientIP, op); nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}

	// The visitor cookie: the value is read only if it has exactly the shape the
	// server mints; anything else is ignored and a fresh one is issued, on this
	// response, so a first create already owns its entry.
	var visitorHash string
	known := false
	if c, err := r.Cookie(application_context.NoteAppVisitorCookieName); err == nil && application_context.ValidNoteAppVisitorValue(c.Value) {
		visitorHash, known = application_context.HashNoteAppVisitorValue(c.Value), true
	} else if value, err := application_context.NewNoteAppVisitorValue(); err == nil {
		visitorHash = application_context.HashNoteAppVisitorValue(value)
		http.SetCookie(w, &http.Cookie{
			Name: application_context.NoteAppVisitorCookieName, Value: value,
			Path: "/s/" + token + "/", MaxAge: 31536000, HttpOnly: true,
			SameSite: http.SameSiteStrictMode, Secure: s.noteAppCookieSecure(r),
		})
	}

	res, nerr := s.appContext.DispatchNoteAppCall(r.Context(), application_context.NoteAppCallInput{
		NoteID: ref.NoteID, BlockID: ref.BlockID, Mode: application_context.NoteAppModePublished,
		ShareToken: token, Grant: grant, Op: op, Args: args,
		VisitorHash: visitorHash, VisitorKnown: known, ClientIP: clientIP, RateLimited: true,
	})
	if nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}
	writeNoteAppJSON(w, http.StatusOK, res.Body)
}

// ---- health ----------------------------------------------------------------

func (s *ShareServer) handleNoteAppHealth(w http.ResponseWriter, r *http.Request) {
	ref, token := s.resolveNoteAppRoute(w, r)
	if ref == nil {
		return
	}
	// Count before checking Content-Type or reading the body, matching
	// handleNoteAppCall, so malformed requests still spend the health budget.
	if ok, retry := s.appContext.NoteAppLimiter().Allow(token, s.appContext.ClientIP(r), application_context.NoteAppCallHealth); !ok {
		secs := int((retry + 999_999_999) / 1_000_000_000)
		if secs < 1 {
			secs = 1
		}
		writeNoteAppError(w, &application_context.NoteAppError{Code: application_context.NoteAppRateLimited,
			Message: "Too many requests from your connection.", RetryAfter: secs})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	body, ok := readCappedBody(w, r, maxNoteAppHealthBodyBytes)
	if !ok {
		return
	}
	rep, nerr := application_context.DecodeNoteAppHealthReport(body)
	if nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}
	// A paused or never-published app answers 204 with nothing stored. A storage
	// failure is not the reporter's problem either.
	_, _ = s.appContext.RecordNoteAppHealth(ref, rep)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// templateApp is an app block as the share template wraps it.
type templateApp struct {
	Title string
	Label string
	// Status is "live", "paused" or "unpublished".
	Status string
}

// renderSharedAppNote renders a note that holds an app block: its name and its
// app blocks in block order, and nothing else. No description, no other block of
// any type, no attached file and no type template reach this page, and no app
// HTML either: each app is an iframe that points at the frame route.
func (s *ShareServer) renderSharedAppNote(w http.ResponseWriter, template *pongo2.Template, note *models.Note, shareToken string, exposure application_context.NoteExposure) {
	apps, err := s.appContext.SharedApps(note.ID)
	if err != nil {
		log.Printf("Shared app note %d: could not read its apps: %v", note.ID, err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	byBlock := make(map[uint]application_context.SharedApp, len(apps))
	for _, a := range apps {
		byBlock[a.BlockID] = a
	}
	blocks := make([]templateBlock, 0, len(apps))
	for _, b := range note.Blocks {
		if b == nil || b.Type != "app" {
			continue
		}
		a := byBlock[b.ID]
		blocks = append(blocks, templateBlock{
			ID: b.ID, Type: "app",
			App: &templateApp{Title: a.Title, Label: a.Label, Status: a.State},
		})
	}
	ctx := pongo2.Context{
		"note":         note,
		"blocks":       blocks,
		"pageTitle":    note.Name,
		"shareToken":   shareToken,
		"assetVersion": template_context_providers.AssetVersion,
		"exposure":     exposure,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := template.ExecuteWriter(ctx, w); err != nil {
		log.Printf("Error rendering shared app note template: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}
