package api_tests

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahresources/server"
)

// /public/ is auth-exempt static content. Its files are served to anyone, but a
// directory URL must 404 instead of listing the asset tree (#175), on both the
// primary server and the share server.
func TestPublicAssets_DirectoriesAreNotListed(t *testing.T) {
	tc := setupAuthEnv(t)
	// The mounts serve ./public relative to the working directory, as the
	// binary does; run them from the repository root.
	t.Chdir("../..")

	share := server.NewShareServer(tc.AppCtx).Handler()
	handlers := map[string]http.Handler{"primary": tc.Router, "share": share}

	for name, h := range handlers {
		get := func(path string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			return rr
		}
		for _, path := range []string{"/public/", "/public/favicon/", "/public/favicon"} {
			rr := get(path)
			if rr.Code != http.StatusNotFound {
				t.Errorf("%s GET %s: want 404, got %d (Location %q)", name, path, rr.Code, rr.Header().Get("Location"))
			}
			if strings.Contains(rr.Body.String(), "<a href=") {
				t.Errorf("%s GET %s: body lists the directory: %s", name, path, rr.Body.String())
			}
		}
		for _, path := range []string{"/public/index.css", "/public/favicon/favicon-32x32.png"} {
			if rr := get(path); rr.Code != http.StatusOK {
				t.Errorf("%s GET %s: want 200, got %d", name, path, rr.Code)
			}
		}
	}
}
