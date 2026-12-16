package api_handlers

import (
	"errors"
	"net/http"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/server/http_utils"
)

// accountStillValid re-resolves the request's credential immediately before a
// mutation that does not go through a request-bound database handle (the admin
// handlers that write through the unbound context). It answers 401 or 403 and
// returns false when the account no longer exists, is disabled, or has a
// different role or scope than the request was authorized with. With
// authentication off no recheck is installed and it returns true.
func accountStillValid(w http.ResponseWriter, r *http.Request) bool {
	err := auth.RecheckAccount(r.Context())
	if err == nil {
		return true
	}
	if !writeAccountError(w, r, err) {
		http_utils.HandleError(err, w, r, http.StatusInternalServerError)
	}
	return false
}

// writeAccountError maps a body-read or recheck failure caused by the account
// changing to 401 or 403, and one where the account could not be read to 503;
// it reports whether err was one of those.
func writeAccountError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, auth.ErrAccountRecheckUnavailable):
		w.Header().Set("Retry-After", "1")
		http_utils.HandleError(err, w, r, http.StatusServiceUnavailable)
	case errors.Is(err, auth.ErrUnauthenticated):
		http_utils.HandleError(err, w, r, http.StatusUnauthorized)
	case errors.Is(err, application_context.ErrAccountChanged):
		http_utils.HandleError(err, w, r, http.StatusForbidden)
	default:
		return false
	}
	return true
}

// parseRequestForm parses the request's form and multipart body and, unlike
// FormValue, does not swallow the error: a body that failed mid-read (an
// account change, a truncated upload) is refused instead of falling back to
// whatever the query string says. It answers the error and returns false.
func parseRequestForm(w http.ResponseWriter, r *http.Request) bool {
	err := r.ParseMultipartForm(32 << 20)
	if err == nil || errors.Is(err, http.ErrNotMultipart) {
		return true
	}
	if !writeAccountError(w, r, err) {
		http_utils.HandleError(err, w, r, http.StatusBadRequest)
	}
	return false
}
