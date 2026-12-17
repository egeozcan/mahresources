package application_context

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAPNGContentType(t *testing.T) {
	// The fixture has a pHYs chunk before acTL, which the mimetype package's fixed-offset check misses.
	apng, err := os.ReadFile(filepath.Join("..", "e2e", "test-assets", "anim", "a4.png"))
	if err != nil {
		t.Fatal(err)
	}
	if got := apngContentType("image/png", apng); got != "image/vnd.mozilla.apng" {
		t.Errorf("APNG with a leading chunk: got %q", got)
	}
	// A plain PNG (no acTL before IDAT) is left alone, as is any other type.
	plain := append([]byte("\x89PNG\r\n\x1a\n"), 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 'I', 'D', 'A', 'T', 0, 0, 0, 0)
	if got := apngContentType("image/png", plain); got != "image/png" {
		t.Errorf("plain PNG: got %q", got)
	}
	if got := apngContentType("image/gif", apng); got != "image/gif" {
		t.Errorf("non-PNG: got %q", got)
	}
	if got := apngContentType("image/png", apng[:20]); got != "image/png" {
		t.Errorf("truncated: got %q", got)
	}
}
