package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRouteBodyLimit_NoteBlock(t *testing.T) {
	const want = 8 << 20
	for _, path := range []string{"/v1/note/block", "/v1/note/block.json"} {
		if got := routeBodyLimit(path); got != want {
			t.Errorf("routeBodyLimit(%q) = %d, want %d", path, got, want)
		}
	}
	// The limit is for the single-block route only: its neighbours keep theirs.
	for _, path := range []string{"/v1/note/blocks", "/v1/note/block/state", "/v1/note/block/types", "/v1/note/blocks/reorder"} {
		if got := routeBodyLimit(path); got != 0 {
			t.Errorf("routeBodyLimit(%q) = %d, want 0", path, got)
		}
	}
}

func TestWithRouteBodyLimit_NoteBlockBody(t *testing.T) {
	read := func(method string, size int) error {
		var readErr error
		h := withRouteBodyLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, readErr = io.Copy(io.Discard, r.Body)
		}))
		req := httptest.NewRequest(method, "/v1/note/block", strings.NewReader(strings.Repeat("x", size)))
		h.ServeHTTP(httptest.NewRecorder(), req)
		return readErr
	}
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		if err := read(method, 8<<20); err != nil {
			t.Errorf("%s with exactly 8 MiB: %v", method, err)
		}
		if err := read(method, 8<<20+1); err == nil {
			t.Errorf("%s with 8 MiB + 1 byte: want a MaxBytesError", method)
		}
	}
}
