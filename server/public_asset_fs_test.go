package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A directory with an index.html still serves it (explicit or by directory
// URL), as http.FileServer does; a directory without one answers 404 instead of
// a listing.
func TestPublicAssetFileServerServesIndexButNoListing(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "site"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "bare"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "site", "index.html"), []byte("<p>site index</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bare", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := http.StripPrefix("/public/", publicAssetFileServer(root))
	get := func(path string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		return rr
	}

	if rr := get("/public/site/"); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "site index") {
		t.Errorf("GET /public/site/: want the index, got %d %q", rr.Code, rr.Body.String())
	}
	// FileServer redirects an explicit index.html to its directory URL.
	rr := get("/public/site/index.html")
	if rr.Code != http.StatusMovedPermanently || rr.Header().Get("Location") != "./" {
		t.Errorf("GET /public/site/index.html: want 301 to ./, got %d %q", rr.Code, rr.Header().Get("Location"))
	}
	for _, path := range []string{"/public/bare/", "/public/bare", "/public/"} {
		rr := get(path)
		if rr.Code != http.StatusNotFound || strings.Contains(rr.Body.String(), "a.txt") {
			t.Errorf("GET %s: want 404 without a listing, got %d %q", path, rr.Code, rr.Body.String())
		}
	}
	if rr := get("/public/bare/a.txt"); rr.Code != http.StatusOK {
		t.Errorf("GET /public/bare/a.txt: want 200, got %d", rr.Code)
	}
}

// If index.html disappears between the wrapper's check and http.FileServer's
// own open, the directory still is not listed.
func TestPublicAssetFileServerIndexRaceDoesNotList(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "site")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"index.html", "secret.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fsys := &indexOpenCounter{FileSystem: http.Dir(root)}
	h := http.StripPrefix("/public/", http.FileServer(noDirectoryFS{fsys}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/public/site/", nil))
	if strings.Contains(rr.Body.String(), "secret.txt") {
		t.Fatalf("directory listed after the index vanished: %d %q", rr.Code, rr.Body.String())
	}
	if rr.Code == http.StatusOK {
		t.Fatalf("want an error status, got 200 %q", rr.Body.String())
	}
}

// indexOpenCounter lets the first index.html open succeed and fails later ones.
type indexOpenCounter struct {
	http.FileSystem
	indexOpens int
}

func (c *indexOpenCounter) Open(name string) (http.File, error) {
	if filepath.Base(name) == "index.html" {
		c.indexOpens++
		if c.indexOpens > 1 {
			return nil, os.ErrNotExist
		}
	}
	return c.FileSystem.Open(name)
}
