package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"mahresources/application_context"
	"mahresources/auth"
)

// accountRecheckBodyCap is the largest body withAccountRecheckAfterBody reads
// ahead. A larger body is passed through unchecked here; the write callback
// (application_context's revalidateAccountCallback) still re-reads the account
// on every request-bound write.
const accountRecheckBodyCap = 8 << 20

// withAccountRecheckAfterBody closes the window between authorization and the
// write for state-changing JSON and urlencoded requests.
//
// The principal, and the route's role gate, are decided from the account as it
// is when the request starts, before its body is read, and the server allows the
// body up to ReadTimeout to arrive. A request parked before its body therefore
// outlived a demotion, a disable or a delete of its account: a demoted admin's
// parked POST /v1/users still created an admin. This middleware reads the body
// first, then resolves the credential again, and refuses the request unless it
// still resolves to the same account with the same role and scope group. The
// handler then gets the buffered body.
//
// Multipart and other bodies stream as before (uploads are large and their
// handlers read them incrementally); writes on request-bound handles are still
// re-checked by the write callback. Safe methods carry no body to wait for.
func withAccountRecheckAfterBody(appCtx *application_context.MahresourcesContext, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.PrincipalFromContext(r.Context())
		if !appCtx.AuthEnabled() || p == nil || p.SuperUser || p.UserID == 0 || isSafeMethod(r.Method) || r.Body == nil || r.Body == http.NoBody || !recheckableBody(r) {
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
		if len(buf) > accountRecheckBodyCap {
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(buf), r.Body), r.Body}
			next.ServeHTTP(w, r)
			return
		}
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(buf))

		fresh, _, _ := resolvePrincipal(appCtx, r)
		switch {
		case fresh == nil:
			writeJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		case !samePrincipalAccount(p, fresh):
			writeJSONError(w, http.StatusForbidden, application_context.ErrAccountChanged.Error())
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// recheckableBody reports a JSON or urlencoded body, or one with no declared
// type: the small request bodies every non-upload write uses.
func recheckableBody(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		return true
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return mt == "application/json" || mt == "application/x-www-form-urlencoded"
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
