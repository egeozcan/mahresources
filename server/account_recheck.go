package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
)

// accountRecheckBodyCap is the largest body withAccountRecheckAfterBody reads
// ahead. The rest of a larger body, and every multipart body, is streamed
// through a reader that re-resolves the account as the bytes arrive.
const accountRecheckBodyCap = 8 << 20

// AccountRecheckInterval is how long a streamed body may go between account
// re-checks. Parking a request means delaying its bytes, so the read that
// delivers the delayed bytes arrives late and triggers a check; a large upload
// that streams continuously costs about one account lookup per interval. It is
// a variable so tests can shorten it.
var AccountRecheckInterval = time.Second

// withAccountRecheckAfterBody closes the window between authorization and the
// write for state-changing requests.
//
// The principal, and the route's role gate, are decided from the account as it
// is when the request starts, before its body is read, and the server allows the
// body up to ReadTimeout to arrive. A request parked before its body therefore
// outlived a demotion, a disable or a delete of its account: a demoted admin's
// parked POST /v1/users still created an admin.
//
// Every non-multipart body is read ahead, up to the cap, whatever its declared
// Content-Type (a handler may decode a body the media type does not announce),
// and the credential is resolved again: the request is refused with 401 if it no
// longer resolves, and 403 unless it is still the same account with the same
// role and scope group. The handler then gets the buffered body.
//
// A multipart body, and what follows the cap of a larger one, streams to the
// handler through a reader that re-resolves the account whenever a read returns
// more than AccountRecheckInterval after the previous check, and fails the read
// with application_context.ErrAccountChanged instead of delivering the bytes.
// Writes on request-bound handles are additionally re-checked by the write
// callback. Safe methods carry no body to wait for, and public paths no account.
func withAccountRecheckAfterBody(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.PrincipalFromContext(r.Context())
		if !appCtx.AuthEnabled() || p == nil || p.SuperUser || p.UserID == 0 || isSafeMethod(r.Method) || r.Body == nil || r.Body == http.NoBody || isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(auth.WithAccountRecheck(r.Context(), func() error {
			fresh, _, _ := resolvePrincipal(appCtx, r)
			switch {
			case fresh == nil:
				return auth.ErrUnauthenticated
			case !samePrincipalAccount(p, fresh):
				return application_context.ErrAccountChanged
			}
			return nil
		}))
		if isMultipartBody(r) {
			r.Body = newRecheckingBody(appCtx, r, p, r.Body)
			next.ServeHTTP(w, r)
			return
		}
		buf, err := io.ReadAll(io.LimitReader(r.Body, accountRecheckBodyCap+1))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeJSONError(w, http.StatusBadRequest, "could not read the request body")
			return
		}
		fresh, _, _ := resolvePrincipal(appCtx, r)
		switch {
		case fresh == nil:
			_ = r.Body.Close()
			writeJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		case !samePrincipalAccount(p, fresh):
			_ = r.Body.Close()
			writeJSONError(w, http.StatusForbidden, application_context.ErrAccountChanged.Error())
			return
		}
		if len(buf) > accountRecheckBodyCap {
			rest := newRecheckingBody(appCtx, r, p, r.Body)
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(buf), rest), rest}
			next.ServeHTTP(w, r)
			return
		}
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(buf))
		next.ServeHTTP(w, r)
	})
}

// recheckingBody re-resolves the request's account when a read returns later
// than AccountRecheckInterval after the previous check, and replaces the data
// with an error wrapping application_context.ErrAccountChanged if the account
// is gone or changed. The error is sticky.
type recheckingBody struct {
	appCtx  *application_context.MahresourcesContext
	req     *http.Request
	p       *auth.Principal
	inner   io.ReadCloser
	checked time.Time
	err     error
}

func newRecheckingBody(appCtx *application_context.MahresourcesContext, r *http.Request, p *auth.Principal, inner io.ReadCloser) *recheckingBody {
	// The request-start authentication counts as the first check.
	return &recheckingBody{appCtx: appCtx, req: r, p: p, inner: inner, checked: time.Now()}
}

func (b *recheckingBody) Read(buf []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	n, err := b.inner.Read(buf)
	if time.Since(b.checked) >= AccountRecheckInterval {
		b.checked = time.Now()
		fresh, _, _ := resolvePrincipal(b.appCtx, b.req)
		if fresh == nil || !samePrincipalAccount(b.p, fresh) {
			b.err = fmt.Errorf("request body refused: %w", application_context.ErrAccountChanged)
			return 0, b.err
		}
	}
	return n, err
}

func (b *recheckingBody) Close() error { return b.inner.Close() }

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// isMultipartBody reports a multipart/* Content-Type, the one body kind that is
// streamed rather than read ahead.
func isMultipartBody(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && strings.HasPrefix(mt, "multipart/")
}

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
