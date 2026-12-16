package server

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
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
		provided := csrfTokenFromRequest(r)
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
//  2. csrf_token field of an application/x-www-form-urlencoded body — native
//     non-upload forms. The body is buffered and put back without that field,
//     so a handler that reads r.Body itself (plugin pages and plugin API
//     routes) still gets the form, and never the session's token.
//  3. csrf_token field in a multipart/form-data body. This requires the frontend
//     to send it as the first part. We peek at the body stream to read it safely.
func csrfTokenFromRequest(r *http.Request) string {
	if v := r.Header.Get("X-CSRF-Token"); v != "" {
		return v
	}

	// The same classification the plugin body redactor uses, so a body this
	// reads a token from is a body the redactor strips it from (#118).
	switch kind, _ := plugin_system.CSRFTokenBodyKind(r.Header.Get("Content-Type")); kind {
	case plugin_system.CSRFBodyURLEncoded:
		return takeURLEncodedCSRFToken(r)
	case plugin_system.CSRFBodyMultipart:
		return peekMultipartCSRFToken(r)
	}
	return ""
}

// maxURLEncodedCSRFBody is the largest urlencoded body the token is looked for
// in. It is net/http's own ParseForm limit, so no form a handler could parse
// is refused here.
const maxURLEncodedCSRFBody = 10 << 20

// takeURLEncodedCSRFToken reads the csrf_token field of an urlencoded body and
// replaces r.Body with the same bytes minus every csrf_token field. A body
// over maxURLEncodedCSRFBody, or one that fails to read, yields no token.
func takeURLEncodedCSRFToken(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxURLEncodedCSRFBody+1))
	if err != nil || len(body) > maxURLEncodedCSRFBody {
		return ""
	}
	// ParseQuery reports a malformed pair but still returns the others, as
	// ParseForm did for PostFormValue.
	values, _ := url.ParseQuery(string(body))
	token := values.Get("csrf_token")

	rest := withoutFormField(body, "csrf_token")
	r.Body = struct {
		io.Reader
		io.Closer
	}{Reader: bytes.NewReader(rest), Closer: r.Body}
	r.ContentLength = int64(len(rest))
	if r.Header.Get("Content-Length") != "" {
		r.Header.Set("Content-Length", strconv.Itoa(len(rest)))
	}
	return token
}

// withoutFormField drops every name=value pair named name from an urlencoded
// body, leaving the other pairs byte for byte and in order.
func withoutFormField(body []byte, name string) []byte {
	pairs := bytes.Split(body, []byte("&"))
	kept := pairs[:0]
	for _, pair := range pairs {
		key := pair
		if i := bytes.IndexByte(pair, '='); i >= 0 {
			key = pair[:i]
		}
		if k, err := url.QueryUnescape(string(key)); err == nil && k == name {
			continue
		}
		kept = append(kept, pair)
	}
	return bytes.Join(kept, []byte("&"))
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
