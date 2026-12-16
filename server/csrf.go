package server

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/plugin_system"
)

// withCSRFProtection enforces a synchronizer-token check on state-changing,
// cookie-authenticated requests. It is defense-in-depth atop the SameSite=Lax
// session cookie: even a browser that ignores SameSite cannot read the
// per-session token, so it cannot forge a matching request.
//
// The check is skipped for:
//   - auth disabled (no sessions exist),
//   - safe methods (GET/HEAD/OPTIONS/TRACE) and read-via-POST endpoints,
//   - login (there is no session yet to carry a token),
//   - Bearer-authenticated requests (no ambient cookie → not CSRF-exposed).
//
// It runs after withAuthentication (so the session CSRF token is on the context)
// and before withAuthorization.
func withCSRFProtection(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !appCtx.AuthEnabled() || csrfExempt(r) {
			next.ServeHTTP(w, r)
			return
		}
		// Bearer tokens are sent explicitly by non-browser clients and carry no
		// ambient cookie, so they cannot be driven cross-site.
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			next.ServeHTTP(w, r)
			return
		}

		// A request with no session can never match, so it is refused before
		// its body is read: an anonymous POST to a public path (/favicon.ico,
		// /public/*) must not make the server buffer a form for nothing.
		expected := auth.CSRFTokenFromContext(r.Context())
		if expected == "" {
			denyCSRF(appCtx, w, r)
			return
		}
		provided, err := csrfTokenFromRequest(r)
		// An urlencoded body read for its token is held against the request
		// body budget until the request ends; the account recheck replays it
		// rather than reading it again.
		if held, ok := requestBodySpooler.heldInMemory(r.Body); ok {
			defer held.Close()
		}
		if err != nil {
			writeCSRFBodyError(w, err)
			return
		}
		if provided == "" ||
			subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) != 1 {
			denyCSRF(appCtx, w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfExempt reports whether a request bypasses the CSRF check entirely.
func csrfExempt(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	}
	switch r.URL.Path {
	// Login has no session yet to carry a token. Logout is checked like every
	// other state change: a forged one signs a person out of every tab at once.
	case "/login", "/v1/auth/login":
		return true
	}
	// Read-via-POST endpoints (MRQL, search, …) do not change state, so a forged
	// request achieves nothing the attacker could read back.
	path := strings.TrimSuffix(strings.TrimSuffix(r.URL.Path, ".json"), ".body")
	return isReadViaPost(path)
}

// csrfTokenFromRequest extracts the submitted CSRF token without ever reading a
// full multipart or JSON body (which would defeat the per-upload size limits applied
// downstream via http.MaxBytesReader). Resolution order:
//  1. X-CSRF-Token header — sent by the JS fetch layer for all AJAX requests.
//  2. csrf_token field of an urlencoded body (plugin_system.CSRFTokenBodyKind)
//     of a POST, PUT or PATCH — native non-upload forms. The body is buffered
//     and put back unchanged, so a handler that reads r.Body itself (plugin
//     pages and plugin API routes) still gets the form; those handlers drop
//     the token before a plugin sees it (plugin_system.RedactCredentialBody).
//  3. csrf_token field in a multipart/form-data body. This requires the frontend
//     to send it as the first part. We peek at the body stream to read it safely.
//
// The error is a failure to read an urlencoded body (writeCSRFBodyError).
func csrfTokenFromRequest(r *http.Request) (string, error) {
	if v := r.Header.Get("X-CSRF-Token"); v != "" {
		return v, nil
	}

	// The same classification the plugin body redactor uses, so a body this
	// reads a token from is a body the redactor strips it from (#118).
	switch kind, _ := plugin_system.CSRFTokenBodyKind(r.Header.Get("Content-Type")); kind {
	case plugin_system.CSRFBodyURLEncoded:
		// Only the methods ParseForm reads a body for, as master's
		// PostFormValue: a DELETE's form body was never read for a token.
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			return takeURLEncodedCSRFToken(r)
		}
		return "", nil
	case plugin_system.CSRFBodyMultipart:
		return peekMultipartCSRFToken(r), nil
	}
	return "", nil
}

// maxURLEncodedCSRFBody is the largest urlencoded body the token is looked for
// in. It is net/http's own ParseForm limit, so no form a handler could parse
// is refused here.
const maxURLEncodedCSRFBody = 10 << 20

// takeURLEncodedCSRFToken reads the csrf_token field of an urlencoded body and
// puts the same bytes back as r.Body, with r.ContentLength untouched, so every
// limit downstream sees the request as it was sent. It also fills r.PostForm and
// r.Form from that one parse, as master's PostFormValue left them. Handlers
// that pass the body on to a plugin remove the field themselves
// (plugin_system.RedactCredentialBody).
//
// The body is read through requestBodySpooler.holdInMemory, so it counts
// against the same memory budget as the bodies the account recheck reads, and
// the restored r.Body is that held body, which the recheck adopts instead of
// copying it again. A body over maxURLEncodedCSRFBody or over a route's own
// limit (errSpoolTooLarge, *http.MaxBytesError), one that finds the memory
// budget spent (errSpoolBusy), and one that fails to read are returned as
// errors; r.Body is then left as it was, partly read.
func takeURLEncodedCSRFToken(r *http.Request) (string, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return "", nil
	}
	held, body, err := requestBodySpooler.holdInMemory(r.Body, maxURLEncodedCSRFBody)
	if err != nil {
		return "", err
	}
	// The server closes the body it created when the request ends, so the
	// held body only has to give its budget back (withCSRFProtection).
	r.Body = held
	// The parser's own result, so the field-count limit (and any GODEBUG
	// override of it) refuses here exactly where ParseForm would: an over-limit
	// form yields an empty map and so no token. Pairs the parser skips
	// (a ';', a bad escape) are skipped here too.
	form, _ := url.ParseQuery(string(body))
	// Leave the request as master's PostFormValue did: PostForm holds the parsed
	// body and ParseForm (which skips a body once PostForm is set) merges it
	// with the query into Form. Handlers that call ParseForm or read
	// r.Form/r.PostForm directly (the thumbnail-clear alias reads Form without
	// parsing) get those values and do not parse the body a second time; the
	// restored r.Body still carries the exact bytes for readers of the raw body.
	r.PostForm = form
	_ = r.ParseForm()
	return form.Get("csrf_token"), nil
}

// writeCSRFBodyError answers a request whose urlencoded body the CSRF check
// could not read: 413 past maxURLEncodedCSRFBody or the route's limit, 503 with
// Retry-After when the request body memory budget is spent, 400 otherwise.
func writeCSRFBodyError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge), errors.Is(err, errSpoolTooLarge):
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
	case errors.Is(err, errSpoolBusy):
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusServiceUnavailable, errSpoolBusy.Error())
	default:
		writeJSONError(w, http.StatusBadRequest, "could not read the request body")
	}
}

// peekMultipartCSRFToken reads the first part of a multipart/form-data request
// body, expecting it to be the csrf_token. It reconstructs the request body
// so downstream handlers can parse the full multipart data.
func peekMultipartCSRFToken(r *http.Request) string {
	if r.Body == nil {
		return ""
	}

	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	boundary := params["boundary"]
	if boundary == "" {
		return ""
	}

	// We only read a small amount of the body to prevent loading a huge file
	// into memory just to find the token. The frontend prepends the token,
	// so it will be within the first few kilobytes.
	var buf bytes.Buffer
	const maxPeekSize = 4096
	limitedBody := io.LimitReader(r.Body, maxPeekSize)
	tee := io.TeeReader(limitedBody, &buf)

	mr := multipart.NewReader(tee, boundary)

	var token string
	part, err := mr.NextPart()
	if err == nil {
		if part.FormName() == "csrf_token" {
			if tokenBytes, err := io.ReadAll(part); err == nil {
				token = string(tokenBytes)
			}
		}
	}

	// Reconstruct the body so the downstream handler can read the whole thing.
	// We combine the bytes we buffered with the unread remainder of the body.
	r.Body = struct {
		io.Reader
		io.Closer
	}{
		Reader: io.MultiReader(&buf, r.Body),
		Closer: r.Body,
	}

	return token
}

// denyCSRF rejects a request that failed the CSRF check. API/JSON callers get a
// machine-readable 403; browser navigations get the styled forbidden page.
func denyCSRF(appCtx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request) {
	if wantsJSONResponse(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid or missing CSRF token"})
		return
	}
	renderForbiddenPage(appCtx, w, r, "Your session could not be verified. Reload the page and try again.")
}
