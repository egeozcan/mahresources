package api_handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"mahresources/application_context"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/server/http_utils"
)

type ShareResponse struct {
	ShareToken string `json:"shareToken"`
	ShareUrl   string `json:"shareUrl"`
}

func GetShareNoteHandler(ctx contracts.NoteSharer) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteSharer)

		// Finding 7: minting a share token when nothing serves /s/<token> hands the
		// user a dead link and marks the note "Shared" in /admin/shares. The note
		// sidebar has been gated on ShareEnabled() for a while; this endpoint was
		// not, so the API said 200 and GET /s/<token> said 404 on the only server
		// running. 503 rather than 400: the request is fine, the feature is not
		// available in this deployment.
		if !effectiveCtx.ShareEnabled() {
			http_utils.HandleError(
				errors.New("note sharing is not available: no share server is running "+
					"(set -share-port / SHARE_PORT to enable it)"),
				writer,
				request,
				http.StatusServiceUnavailable,
			)
			return
		}

		noteId := http_utils.GetUIntFormValue(request, "noteId", 0)
		if noteId == 0 {
			http_utils.HandleError(
				errors.New("noteId is required"),
				writer,
				request,
				http.StatusBadRequest,
			)
			return
		}

		if err := effectiveCtx.RequireHumanToShareNote(request.Context(), noteId); err != nil {
			var owner *application_context.NoteAppOwnerError
			if errors.As(err, &owner) {
				writer.Header().Set("Content-Type", constants.JSON)
				writer.WriteHeader(owner.Status)
				_ = json.NewEncoder(writer).Encode(owner.Body())
				return
			}
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		token, err := effectiveCtx.ShareNote(noteId)
		if err != nil {
			if err.Error() == "record not found" {
				http_utils.HandleError(err, writer, request, http.StatusNotFound)
				return
			}
			if errors.Is(err, application_context.ErrBlockReferenceOutOfScope) || errors.Is(err, application_context.ErrShareTokenWithheld) {
				http_utils.HandleError(err, writer, request, http.StatusForbidden)
				return
			}
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		shareUrl := "/s/" + token
		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(ShareResponse{
			ShareToken: token,
			ShareUrl:   shareUrl,
		})
	}
}

// GetBulkUnshareNotesHandler powers POST /v1/admin/shares/bulk-revoke. BH-035.
// Accepts a form-encoded body with repeated ids=<noteId> fields (and, for the
// HTML-form fallback, an optional Accept: application/json header to switch
// the response to a JSON summary). Non-numeric IDs and missing notes are
// silently skipped so a partial form submission still makes progress. On
// success, the browser-form path (HTML Accept) redirects back to
// /admin/shares (303 See Other); API consumers get JSON with the revoke
// count.
func GetBulkUnshareNotesHandler(ctx contracts.NoteSharer) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteSharer)

		if err := request.ParseForm(); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		raw := request.Form["ids"]
		ids := make([]uint, 0, len(raw))
		for _, s := range raw {
			if s == "" {
				continue
			}
			v, err := parseUintStrict(s)
			if err != nil || v == 0 {
				// BH-035: non-numeric or zero IDs are noise in a bulk form
				// submit (e.g. an unchecked "select all" checkbox with no
				// value). Skip rather than 400 — the admin still wants the
				// valid ones revoked.
				continue
			}
			ids = append(ids, v)
		}

		revoked, err := effectiveCtx.BulkUnshareNotes(ids)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		accept := request.Header.Get("Accept")
		if accept == constants.JSON {
			writer.Header().Set("Content-Type", constants.JSON)
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"success":  true,
				"revoked":  revoked,
				"attempts": len(ids),
			})
			return
		}
		// Default to the browser-form flow: redirect back to the dashboard.
		http.Redirect(writer, request, "/admin/shares", http.StatusSeeOther)
	}
}

// parseUintStrict parses a base-10 uint with no sign and no leading/trailing
// whitespace. strconv.ParseUint rejects signs, whitespace, non-digits, the
// empty string, and — crucially — values past the platform uint range, instead
// of the previous hand-rolled loop that wrapped silently on overflow (e.g.
// 2^64+1 parsed to 1, which could target the wrong note ID). bitSize 0 pins the
// result to the native uint width.
func parseUintStrict(s string) (uint, error) {
	n, err := strconv.ParseUint(s, 10, 0)
	if err != nil {
		return 0, err
	}
	return uint(n), nil
}

// noteIdFromJSONBody reads "noteId" (or "id") from a small JSON object body.
// It returns 0 for anything that is not a whole positive number, so a value
// like 1.5, -1 or 1e30 is refused instead of being truncated or wrapped onto
// another note.
func noteIdFromJSONBody(request *http.Request) uint {
	if request.Body == nil {
		return 0
	}
	var body map[string]json.Number
	dec := json.NewDecoder(io.LimitReader(request.Body, 4096))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return 0
	}
	raw, ok := body["noteId"]
	if !ok {
		raw = body["id"]
	}
	id, err := parseUintStrict(raw.String())
	if err != nil {
		return 0
	}
	return id
}

func GetUnshareNoteHandler(ctx contracts.NoteSharer) func(writer http.ResponseWriter, request *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		// Enable request-aware logging if the context supports it
		effectiveCtx := withRequestContext(ctx, request).(contracts.NoteSharer)

		noteId := http_utils.GetUIntFormValue(request, "noteId", 0)
		if noteId == 0 && strings.HasPrefix(request.Header.Get("Content-Type"), constants.JSON) {
			noteId = noteIdFromJSONBody(request)
		}
		if noteId == 0 {
			http_utils.HandleError(
				errors.New("noteId is required"),
				writer,
				request,
				http.StatusBadRequest,
			)
			return
		}

		err := effectiveCtx.UnshareNote(noteId)
		if err != nil {
			if err.Error() == "record not found" {
				http_utils.HandleError(err, writer, request, http.StatusNotFound)
				return
			}
			http_utils.HandleError(err, writer, request, http.StatusInternalServerError)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(map[string]bool{"success": true})
	}
}
