package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
)

// accountRecheckBodyCap is the largest body the account recheck holds in
// memory. A larger body spills to a temporary file.
const accountRecheckBodyCap = 8 << 20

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

// recheckAccount re-resolves r's credential and reports whether it is still the
// account p was built from: auth.ErrUnauthenticated when it no longer
// resolves, application_context.ErrAccountChanged when the role or scope group
// differ.
func recheckAccount(appCtx *application_context.MahresourcesContext, r *http.Request, p *auth.Principal) error {
	fresh, _, _ := resolvePrincipal(appCtx, r)
	switch {
	case fresh == nil:
		return auth.ErrUnauthenticated
	case !samePrincipalAccount(p, fresh):
		return application_context.ErrAccountChanged
	}
	return nil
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
//   - Every other route has the whole body read before its handler starts: in
//     memory up to accountRecheckBodyCap, in a temporary file beyond it, removed
//     when the request ends. Limits outer middleware installed (MaxBytesReader)
//     still apply while reading and answer 413. The account is then re-resolved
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
		spooled, err := spoolBody(r.Body)
		if err != nil {
			_ = r.Body.Close()
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeJSONError(w, http.StatusBadRequest, "could not read the request body")
			return
		}
		defer spooled.Close()
		_ = r.Body.Close()
		switch err := recheckAccount(appCtx, r, p); {
		case errors.Is(err, auth.ErrUnauthenticated):
			writeJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		case err != nil:
			writeJSONError(w, http.StatusForbidden, application_context.ErrAccountChanged.Error())
			return
		}
		r.Body = spooled
		r.ContentLength = spooled.size
		next.ServeHTTP(w, r)
	})
}

// spooledBody is a fully read request body: in memory when it fits
// accountRecheckBodyCap, else in a temporary file that Close removes.
type spooledBody struct {
	io.Reader
	size int64
	file *os.File
}

func (s *spooledBody) Close() error {
	if s.file == nil {
		return nil
	}
	f := s.file
	s.file = nil
	_ = f.Close()
	return os.Remove(f.Name())
}

// spoolBody reads all of src.
func spoolBody(src io.Reader) (*spooledBody, error) {
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(src, accountRecheckBodyCap+1))
	if err != nil {
		return nil, err
	}
	if n <= accountRecheckBodyCap {
		return &spooledBody{Reader: bytes.NewReader(buf.Bytes()), size: n}, nil
	}
	f, err := os.CreateTemp("", "mahresources-body-*")
	if err != nil {
		return nil, err
	}
	s := &spooledBody{file: f}
	fail := func(err error) (*spooledBody, error) {
		_ = s.Close()
		return nil, err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		return fail(err)
	}
	if _, err := io.Copy(f, src); err != nil {
		return fail(err)
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return fail(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fail(err)
	}
	s.Reader, s.size = f, size
	return s, nil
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

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
