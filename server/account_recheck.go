package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
)

// AccountRecheckInterval is how long a streamed upload body may go between
// account re-checks. Parking a request means delaying its bytes, so the read
// that delivers the delayed bytes arrives late and triggers a check; a large
// upload that streams continuously costs about one account lookup per
// interval. It is a variable so tests can shorten it.
var AccountRecheckInterval = time.Second

// streamingRecheckRoutes are the routes whose body is streamed to the handler
// instead of being read ahead: the large-upload routes, where buffering a
// whole upload before the handler starts would double its disk or memory cost.
// Every handler here parses its multipart body first thing and answers a body
// read error cleanly (writeAccountError turns a refusal into 401 or 403), and
// none of them writes anything before that parse finishes. The key is
// "METHOD path".
var streamingRecheckRoutes = map[string]bool{
	http.MethodPost + " /v1/resource":            true, // GetResourceUploadHandler
	http.MethodPost + " /v1/resource/versions":   true, // GetUploadVersionHandler
	http.MethodPost + " /v1/groups/import/parse": true, // GetImportParseHandler
	http.MethodPost + " /v1/resources/frame":     true, // GetSaveVideoFrameHandler
}

type authenticatedAtKey struct{}

// withAuthenticatedAt records when the request was authenticated. It is
// installed directly after withAuthentication, before CSRF protection (which
// may wait for the first bytes of a multipart body to find its token), so the
// time a streamed body is allowed before its first account re-check starts at
// authentication and not at whatever later point the body wrapper is built.
func withAuthenticatedAt(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authenticatedAtKey{}, time.Now())))
	})
}

func authenticatedAt(r *http.Request) time.Time {
	if t, ok := r.Context().Value(authenticatedAtKey{}).(time.Time); ok {
		return t
	}
	return time.Now()
}

// recheckRetryDelay is the pause before the one retry of a recheck whose read
// failed.
var recheckRetryDelay = 50 * time.Millisecond

// recheckAccount re-resolves r's credential and reports whether it is still the
// account p was built from: auth.ErrUnauthenticated when it no longer
// resolves, application_context.ErrAccountChanged when the role or scope group
// differ, and auth.ErrAccountRecheckUnavailable when the account could not be
// read (tried twice), so a database hiccup is not answered as a sign-out.
func recheckAccount(appCtx *application_context.MahresourcesContext, r *http.Request, p *auth.Principal) error {
	user, err := recheckCredential(appCtx, r)
	if err != nil && !errors.Is(err, application_context.ErrCredentialRevoked) {
		time.Sleep(recheckRetryDelay)
		user, err = recheckCredential(appCtx, r)
	}
	switch {
	case errors.Is(err, application_context.ErrCredentialRevoked):
		return auth.ErrUnauthenticated
	case err != nil:
		return fmt.Errorf("%w: %v", auth.ErrAccountRecheckUnavailable, err)
	case !acceptAccountRole(user):
		return auth.ErrUnauthenticated
	case !samePrincipalAccount(p, auth.FromUser(user)):
		return application_context.ErrAccountChanged
	}
	return nil
}

// recheckCredential reads the account r's credential resolves to, choosing the
// credential the way resolvePrincipal does: a bearer token when an
// Authorization header carries one, else the session cookie.
func recheckCredential(appCtx *application_context.MahresourcesContext, r *http.Request) (*models.User, error) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return appCtx.RecheckCredential(true, strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	}
	if c, err := r.Cookie(appCtx.SessionCookieName()); err == nil {
		return appCtx.RecheckCredential(false, c.Value)
	}
	return nil, application_context.ErrCredentialRevoked
}

// withAccountRecheckAfterBody closes the window between authorization and the
// write for every request that carries a body.
//
// The principal, and the route's role gate, are decided from the account as it
// is when the request starts, before its body is read, and the server allows the
// body up to ReadTimeout to arrive. A request parked before its body therefore
// outlived a demotion, a disable or a delete of its account: a demoted admin's
// parked POST /v1/users still created an admin.
//
// It applies to a request of any method (a plugin endpoint may read a GET body)
// that has a body (ContentLength other than 0, which includes chunked), an
// account principal, authentication on and a non-public path.
//
//   - A route in streamingRecheckRoutes gets its body wrapped in recheckingBody,
//     which re-resolves the account on a read that returns AccountRecheckInterval
//     or more after the previous check, the first interval counted from the
//     moment the request was authenticated (withAuthenticatedAt).
//   - Every other route has the whole body read before its handler starts,
//     within the budgets in body_spool.go: in memory up to 8 MiB per body and
//     64 MiB for all bodies held at once, in a temporary file beyond that
//     (removed when the request ends) up to 1 GiB for all spilled bodies (503
//     past it). A route's own limit (routeBodyLimit, MaxBytesReader) still
//     applies while reading and answers 413; a route without one is capped at
//     64 MiB. The account is then re-resolved
//     once, 401 if it no longer resolves and 403 if its role or scope group
//     changed, and the handler receives the replayable body with the right
//     ContentLength. The handler only starts after the body arrived and was
//     checked, so no streaming recheck is needed.
//
// It also installs auth.WithAccountRecheck, which handlers call right before
// mutations that do not go through a request-bound handle, and which marks the
// context as an HTTP request for the user-management lock recheck.
func withAccountRecheckAfterBody(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.PrincipalFromContext(r.Context())
		if !appCtx.AuthEnabled() || p == nil || p.SuperUser || p.UserID == 0 || isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(auth.WithAccountRecheck(r.Context(), func() error { return recheckAccount(appCtx, r, p) }))
		if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
			// No body to wait for; the handler-level checks stay available.
			next.ServeHTTP(w, r)
			return
		}
		if streamingRecheckRoutes[r.Method+" "+r.URL.Path] {
			r.Body = &recheckingBody{appCtx: appCtx, req: r, p: p, inner: r.Body, checked: authenticatedAt(r)}
			next.ServeHTTP(w, r)
			return
		}
		// A route with a limit of its own has its body capped already
		// (withRouteBodyLimit); every other one is capped here.
		var requestMax int64
		if routeBodyLimit(r.URL.Path) == 0 {
			requestMax = spoolRequestMax
		}
		// The CSRF check may already hold an urlencoded body in full, counted
		// against the same budget (takeURLEncodedCSRFToken); it is used as is
		// rather than copied, and the CSRF check gives its budget back.
		if held, ok := requestBodySpooler.heldInMemory(r.Body); ok {
			if requestMax > 0 && held.size > requestMax {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			if !recheckSpooledAccount(appCtx, w, r, p) {
				return
			}
			r.ContentLength = held.size
			next.ServeHTTP(w, r)
			return
		}
		spooled, err := requestBodySpooler.spool(r.Body, requestMax)
		if err != nil {
			_ = r.Body.Close()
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
			return
		}
		defer spooled.Close()
		_ = r.Body.Close()
		if !recheckSpooledAccount(appCtx, w, r, p) {
			return
		}
		r.Body = spooled
		r.ContentLength = spooled.size
		next.ServeHTTP(w, r)
	})
}

// recheckingBody re-resolves the request's account when a read returns later
// than AccountRecheckInterval after the previous check, and replaces the data
// with an error if the account is gone (wrapping auth.ErrUnauthenticated) or
// changed (wrapping application_context.ErrAccountChanged). The error is
// sticky.
type recheckingBody struct {
	appCtx  *application_context.MahresourcesContext
	req     *http.Request
	p       *auth.Principal
	inner   io.ReadCloser
	checked time.Time
	err     error
}

func (b *recheckingBody) Read(buf []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	n, err := b.inner.Read(buf)
	if time.Since(b.checked) >= AccountRecheckInterval {
		b.checked = time.Now()
		if rerr := recheckAccount(b.appCtx, b.req, b.p); rerr != nil {
			b.err = fmt.Errorf("request body refused: %w", rerr)
			return 0, b.err
		}
	}
	return n, err
}

func (b *recheckingBody) Close() error { return b.inner.Close() }

// samePrincipalAccount reports whether fresh is the account p was built from,
// still with p's role and scope group.
func samePrincipalAccount(p, fresh *auth.Principal) bool {
	if p.UserID != fresh.UserID || p.Role != fresh.Role {
		return false
	}
	if (p.ScopeGroupID == nil) != (fresh.ScopeGroupID == nil) {
		return false
	}
	return p.ScopeGroupID == nil || *p.ScopeGroupID == *fresh.ScopeGroupID
}

// recheckSpooledAccount re-resolves the account once its request's body has
// been read, answering 401, 503 or 403 and reporting false when the request
// must not go on.
func recheckSpooledAccount(appCtx *application_context.MahresourcesContext, w http.ResponseWriter, r *http.Request, p *auth.Principal) bool {
	switch err := recheckAccount(appCtx, r, p); {
	case errors.Is(err, auth.ErrUnauthenticated):
		writeJSONError(w, http.StatusUnauthorized, "authentication required")
		return false
	case errors.Is(err, auth.ErrAccountRecheckUnavailable):
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusServiceUnavailable, auth.ErrAccountRecheckUnavailable.Error())
		return false
	case err != nil:
		writeJSONError(w, http.StatusForbidden, application_context.ErrAccountChanged.Error())
		return false
	}
	return true
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
