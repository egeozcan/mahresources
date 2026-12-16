package api_handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"mahresources/auth"
)

// accountStillValid answers every refusal, including one it has no special
// status for, so a handler never returns an empty 200 after refusing.
func TestAccountStillValidAnswersEveryRefusal(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{auth.ErrUnauthenticated, http.StatusUnauthorized},
		{fmt.Errorf("%w: database is locked", auth.ErrAccountRecheckUnavailable), http.StatusServiceUnavailable},
		{errors.New("something else"), http.StatusInternalServerError},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/v1/x", nil)
		r.Header.Set("Accept", "application/json")
		err := c.err
		r = r.WithContext(auth.WithAccountRecheck(r.Context(), func() error { return err }))
		w := httptest.NewRecorder()
		if accountStillValid(w, r) {
			t.Fatalf("%v: reported valid", c.err)
		}
		if w.Code != c.want {
			t.Fatalf("%v: status %d, want %d", c.err, w.Code, c.want)
		}
	}
}
