package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/gorilla/mux"

	"mahresources/application_context"
	"mahresources/constants"
)

// The owner routes of note apps. Each handler runs against the request-scoped
// context (the caller's principal and request), decodes its body with exact keys
// so an unknown or mis-cased key is refused, and answers with
// application_context.NoteAppOwnerError's body on a refusal.

func registerNoteAppOwnerRoutes(router *mux.Router, appContext *application_context.MahresourcesContext) {
	h := func(f func(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			// A cross-site form or text/plain fetch needs no CORS preflight, so
			// with sign-in off a non-JSON body is how a hostile page would
			// reach a mutation. Every non-GET owner route takes JSON only.
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !ownerIsJSON(r) {
				writeOwnerJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "this route accepts application/json only"})
				return
			}
			ctx, ok := appContext.WithRequest(r).(*application_context.MahresourcesContext)
			if !ok {
				writeOwnerJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal scoping error"})
				return
			}
			f(ctx, w, r)
		}
	}
	router.Methods(http.MethodPost).Path("/v1/note/app").HandlerFunc(h(handleNoteAppCreate))
	router.Methods(http.MethodGet).Path("/v1/note/app").HandlerFunc(h(handleNoteAppGet))
	router.Methods(http.MethodPut).Path("/v1/note/app/content").HandlerFunc(h(handleNoteAppContent))
	router.Methods(http.MethodPut).Path("/v1/note/app/grants").HandlerFunc(h(handleNoteAppGrants))
	router.Methods(http.MethodPost).Path("/v1/note/app/grant/enable").HandlerFunc(h(handleNoteAppEnable))
	router.Methods(http.MethodPost).Path("/v1/note/app/grant/disable").HandlerFunc(h(handleNoteAppDisable))
	router.Methods(http.MethodPost).Path("/v1/note/app/pause").HandlerFunc(h(handleNoteAppPause))
	router.Methods(http.MethodPost).Path("/v1/note/app/resume").HandlerFunc(h(handleNoteAppResume))
	router.Methods(http.MethodGet).Path("/v1/note/app/entries").HandlerFunc(h(handleNoteAppEntries))
	router.Methods(http.MethodGet).Path("/v1/note/app/frame").HandlerFunc(h(handleNoteAppOwnerFrame))
	router.Methods(http.MethodPost).Path("/v1/note/app/call").HandlerFunc(h(handleNoteAppOwnerCall))
	router.Methods(http.MethodPost).Path("/v1/note/app/check").HandlerFunc(h(handleNoteAppCheck))
	router.Methods(http.MethodPost).Path("/v1/note/share/rotate").HandlerFunc(h(handleNoteShareRotate))
}

func ownerIsJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func writeOwnerJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", constants.JSON)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOwnerError(w http.ResponseWriter, e *application_context.NoteAppOwnerError) {
	writeOwnerJSON(w, e.Status, e.Body())
}

func ownerBad(w http.ResponseWriter, msg string) {
	writeOwnerError(w, &application_context.NoteAppOwnerError{Status: http.StatusBadRequest, Err: msg})
}

// ownerBody reads a JSON object body and checks its keys against allowed,
// exactly (no case folding). A body over the route's limit is a 413.
func ownerBody(w http.ResponseWriter, r *http.Request, allowed ...string) (map[string]json.RawMessage, bool) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeOwnerJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "the request body is too large"})
		} else {
			ownerBad(w, "the request body could not be read")
		}
		return nil, false
	}
	var obj map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&obj); err != nil || obj == nil {
		ownerBad(w, "the body must be a JSON object")
		return nil, false
	}
	if dec.More() {
		ownerBad(w, "the body must be a single JSON object")
		return nil, false
	}
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	for k := range obj {
		if !ok[k] {
			ownerBad(w, fmt.Sprintf("unknown key %q", k))
			return nil, false
		}
	}
	return obj, true
}

func ownerUint(w http.ResponseWriter, obj map[string]json.RawMessage, key string, required bool) (uint, bool) {
	raw, present := obj[key]
	if !present || string(raw) == "null" {
		if required {
			ownerBad(w, key+" is required")
			return 0, false
		}
		return 0, true
	}
	var n uint
	if err := json.Unmarshal(raw, &n); err != nil {
		ownerBad(w, key+" must be a non-negative integer")
		return 0, false
	}
	return n, true
}

func ownerString(w http.ResponseWriter, obj map[string]json.RawMessage, key string) (*string, bool) {
	raw, present := obj[key]
	if !present || string(raw) == "null" {
		return nil, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		ownerBad(w, key+" must be a string")
		return nil, false
	}
	return &s, true
}

func ownerBool(w http.ResponseWriter, obj map[string]json.RawMessage, key string) (bool, bool) {
	raw, present := obj[key]
	if !present || string(raw) == "null" {
		return false, true
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		ownerBad(w, key+" must be true or false")
		return false, false
	}
	return b, true
}

func ownerQueryUint(w http.ResponseWriter, r *http.Request, key string) (uint, bool) {
	v := r.URL.Query().Get(key)
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil || n == 0 {
		ownerBad(w, key+" is required")
		return 0, false
	}
	return uint(n), true
}

func handleNoteAppCreate(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "noteId", "name", "ownerId", "title", "html", "lang", "grants")
	if !ok {
		return
	}
	in := application_context.CreateNoteAppInput{Grants: obj["grants"]}
	var title, html, name *string
	if in.NoteID, ok = ownerUint(w, obj, "noteId", false); !ok {
		return
	}
	if in.OwnerID, ok = ownerUint(w, obj, "ownerId", false); !ok {
		return
	}
	if name, ok = ownerString(w, obj, "name"); !ok {
		return
	}
	if title, ok = ownerString(w, obj, "title"); !ok {
		return
	}
	if html, ok = ownerString(w, obj, "html"); !ok {
		return
	}
	if in.Lang, ok = ownerString(w, obj, "lang"); !ok {
		return
	}
	if title == nil || html == nil {
		ownerBad(w, "title and html are required")
		return
	}
	in.Title, in.HTML = *title, *html
	if name != nil {
		in.Name = *name
	}
	res, e := ctx.CreateNoteApp(in)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusCreated, res)
}

func handleNoteAppGet(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	id, ok := ownerQueryUint(w, r, "blockId")
	if !ok {
		return
	}
	v, e := ctx.GetNoteApp(id, r.URL.Query().Get("include") == "diff")
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, v)
}

func handleNoteAppContent(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId", "title", "html", "lang", "baseHash")
	if !ok {
		return
	}
	in := application_context.UpdateNoteAppContentInput{}
	if in.BlockID, ok = ownerUint(w, obj, "blockId", true); !ok {
		return
	}
	if in.Title, ok = ownerString(w, obj, "title"); !ok {
		return
	}
	if in.HTML, ok = ownerString(w, obj, "html"); !ok {
		return
	}
	if in.Lang, ok = ownerString(w, obj, "lang"); !ok {
		return
	}
	if in.BaseHash, ok = ownerString(w, obj, "baseHash"); !ok {
		return
	}
	res, e := ctx.UpdateNoteAppContent(in)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, res)
}

func handleNoteAppGrants(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId", "grants", "expectedVersions", "dryRun", "stripPrivateFields", "dropEntries")
	if !ok {
		return
	}
	in := application_context.PutNoteAppGrantsInput{Grants: obj["grants"], ExpectedVersions: map[string]uint{}}
	if in.BlockID, ok = ownerUint(w, obj, "blockId", true); !ok {
		return
	}
	if in.DryRun, ok = ownerBool(w, obj, "dryRun"); !ok {
		return
	}
	if in.StripPrivateFields, ok = ownerBool(w, obj, "stripPrivateFields"); !ok {
		return
	}
	if in.DropEntries, ok = ownerBool(w, obj, "dropEntries"); !ok {
		return
	}
	if raw, present := obj["expectedVersions"]; present && string(raw) != "null" {
		if err := json.Unmarshal(raw, &in.ExpectedVersions); err != nil {
			ownerBad(w, "expectedVersions must map each grant name to its version")
			return
		}
	}
	res, e := ctx.PutNoteAppGrants(in)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, res)
}

func handleNoteAppEnable(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId", "contentHash", "grants", "acknowledgeCheck", "share")
	if !ok {
		return
	}
	in := application_context.ApproveNoteAppInput{}
	if in.BlockID, ok = ownerUint(w, obj, "blockId", true); !ok {
		return
	}
	hash, ok := ownerString(w, obj, "contentHash")
	if !ok {
		return
	}
	if hash != nil {
		in.ContentHash = *hash
	}
	ack, ok := ownerString(w, obj, "acknowledgeCheck")
	if !ok {
		return
	}
	if ack != nil {
		in.AcknowledgeCheck = *ack
	}
	if in.Share, ok = ownerBool(w, obj, "share"); !ok {
		return
	}
	if raw, present := obj["grants"]; present {
		var refs []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &refs); err != nil {
			ownerBad(w, "grants must be a list of {id, version}")
			return
		}
		for _, ref := range refs {
			for k := range ref {
				if k != "id" && k != "version" {
					ownerBad(w, fmt.Sprintf("unknown key %q in a grant reference", k))
					return
				}
			}
			var g application_context.NoteAppGrantRef
			id, iok := ownerUint(w, ref, "id", true)
			if !iok {
				return
			}
			ver, vok := ownerUint(w, ref, "version", true)
			if !vok {
				return
			}
			g.ID, g.Version = id, ver
			in.Grants = append(in.Grants, g)
		}
	}
	res, e := ctx.ApproveNoteApp(r.Context(), in)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, res)
}

func handleNoteAppDisable(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId", "names")
	if !ok {
		return
	}
	id, ok := ownerUint(w, obj, "blockId", true)
	if !ok {
		return
	}
	var names []string
	if raw, present := obj["names"]; present {
		if err := json.Unmarshal(raw, &names); err != nil {
			ownerBad(w, "names must be a list of grant names")
			return
		}
	}
	done, e := ctx.DisableNoteAppGrantsByName(id, names)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, map[string]any{"blockId": id, "disabled": done})
}

func handleNoteAppPause(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId")
	if !ok {
		return
	}
	id, ok := ownerUint(w, obj, "blockId", true)
	if !ok {
		return
	}
	if e := ctx.PauseNoteApp(id); e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, map[string]any{"blockId": id, "paused": true})
}

func handleNoteAppResume(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId")
	if !ok {
		return
	}
	id, ok := ownerUint(w, obj, "blockId", true)
	if !ok {
		return
	}
	if e := ctx.ResumeNoteApp(r.Context(), id); e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, map[string]any{"blockId": id, "paused": false})
}

func handleNoteAppEntries(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	id, ok := ownerQueryUint(w, r, "blockId")
	if !ok {
		return
	}
	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			ownerBad(w, "page must be a positive integer")
			return
		}
		page = n
	}
	idsOnly := false
	if raw := r.URL.Query().Get("idsOnly"); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			ownerBad(w, "idsOnly must be true or false")
			return
		}
		idsOnly = b
	}
	v, e := ctx.ListNoteAppEntries(application_context.NoteAppEntriesQuery{BlockID: id, Grant: r.URL.Query().Get("grant"), Page: page,
		Source: r.URL.Query().Get("source"), IDsOnly: idsOnly})
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, v)
}

func handleNoteAppCheck(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId", "contentHash", "findings")
	if !ok {
		return
	}
	id, ok := ownerUint(w, obj, "blockId", true)
	if !ok {
		return
	}
	hash, ok := ownerString(w, obj, "contentHash")
	if !ok {
		return
	}
	var findings []application_context.NoteAppCheckFinding
	if raw, present := obj["findings"]; present && string(raw) != "null" {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&findings); err != nil {
			ownerBad(w, "findings must be a list of {rule, kind, message?, line?, count?}")
			return
		}
	}
	h := ""
	if hash != nil {
		h = *hash
	}
	if e := ctx.RecordNoteAppCheck(r.Context(), id, h, findings); e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, map[string]any{"blockId": id, "recorded": true})
}

func handleNoteShareRotate(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "noteId")
	if !ok {
		return
	}
	id, ok := ownerUint(w, obj, "noteId", true)
	if !ok {
		return
	}
	res, e := ctx.RotateNoteShare(r.Context(), id)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	writeOwnerJSON(w, http.StatusOK, res)
}

// handleNoteAppOwnerCall is the owner's call route: the dispatcher, run as the
// caller. Draft mode is the sample-data dispatcher; published mode is the live
// preview, limited to enabled grants.
func handleNoteAppOwnerCall(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	obj, ok := ownerBody(w, r, "blockId", "mode", "grant", "op", "args")
	if !ok {
		return
	}
	blockID, ok := ownerUint(w, obj, "blockId", true)
	if !ok {
		return
	}
	mode, ok := ownerString(w, obj, "mode")
	if !ok {
		return
	}
	m := "published"
	if mode != nil {
		m = *mode
	}
	inner := map[string]json.RawMessage{}
	for _, k := range []string{"grant", "op", "args"} {
		if v, present := obj[k]; present {
			inner[k] = v
		}
	}
	innerRaw, _ := json.Marshal(inner)
	grant, op, args, nerr := application_context.DecodeNoteAppCallBody(innerRaw)
	if nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}
	noteID, dispatchMode, e := ctx.OwnerNoteAppCall(blockID, m, op)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	res, nerr := ctx.DispatchNoteAppCall(r.Context(), application_context.NoteAppCallInput{
		NoteID: noteID, BlockID: blockID, Mode: dispatchMode, Grant: grant, Op: op, Args: args,
		ClientIP: ctx.ClientIP(r),
	})
	if nerr != nil {
		writeNoteAppError(w, nerr)
		return
	}
	writeOwnerJSON(w, http.StatusOK, res.Body)
}

// handleNoteAppOwnerFrame serves the sandboxed frame to the owner. It carries
// draft code behind a login, so no cache may hand it to another account.
func handleNoteAppOwnerFrame(ctx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	id, ok := ownerQueryUint(w, r, "blockId")
	if !ok {
		return
	}
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "published"
	}
	app, e := ctx.OwnerFrame(id, mode)
	if e != nil {
		writeOwnerError(w, e)
		return
	}
	// The draft and the live frame sit on one page, so their landmark names differ.
	label := app.Label
	if mode == "draft" {
		label = "Draft of " + app.Label
	}
	var doc string
	if !app.Published {
		doc = noteAppFixedPage(label, "This app hasn't been published yet.")
	} else {
		doc = noteAppFrameDocument(app.Title, label, app.Lang, app.HTML, true)
	}
	setNoteAppFrameHeaders(w.Header(), "")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Del("ETag")
	_, _ = io.WriteString(w, doc)
}
