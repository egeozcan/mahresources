package application_context

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"mahresources/models/query_models"
)

// golang.org/x/image/webp refuses animated files (VP8X with the animation flag), but they are
// valid images: an upload must be accepted with the canvas size from the VP8X header, while a
// WebP that is broken for any other reason keeps being rejected (BH-011).

func animFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "e2e", "test-assets", "anim", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func TestWebpAnimatedDimensions(t *testing.T) {
	w, h, ok := webpAnimatedDimensions(animFixture(t, "w.webp"))
	if !ok || w != 320 || h != 240 {
		t.Fatalf("w.webp: got %dx%d ok=%v, want 320x240 true", w, h, ok)
	}
	w, h, ok = webpAnimatedDimensions(animFixture(t, "tw.webp"))
	if !ok || w != 160 || h != 90 {
		t.Fatalf("tw.webp: got %dx%d ok=%v, want 160x90 true", w, h, ok)
	}

	still := animFixture(t, "w.webp")
	still[20] &^= 0x02 // clear the animation flag of the VP8X chunk
	if _, _, ok := webpAnimatedDimensions(still); ok {
		t.Fatal("a VP8X without the animation flag must not be accepted")
	}
	if _, _, ok := webpAnimatedDimensions([]byte("RIFF\x00\x00\x00\x00WEBPVP8X")); ok {
		t.Fatal("a truncated header must not be accepted")
	}
	if _, _, ok := webpAnimatedDimensions([]byte("not a webp at all, but long enough to read")); ok {
		t.Fatal("a non-WebP must not be accepted")
	}
}

func TestAddResource_AnimatedWebP(t *testing.T) {
	ctx := createTestContext(t)
	data := animFixture(t, "w.webp")

	created, err := ctx.AddResource(io.NopCloser(bytes.NewReader(data)), "anim.webp", &query_models.ResourceCreator{})
	if err != nil {
		t.Fatalf("an animated WebP upload must be accepted: %v", err)
	}
	if created.Width != 320 || created.Height != 240 {
		t.Fatalf("stored size %dx%d, want 320x240", created.Width, created.Height)
	}

	// A WebP that is broken and not animated is still rejected.
	broken := append([]byte(nil), data[:40]...)
	broken[20] &^= 0x02
	if _, err := ctx.AddResource(io.NopCloser(bytes.NewReader(broken)), "broken.webp", &query_models.ResourceCreator{}); err == nil {
		t.Fatal("a truncated non-animated WebP must be rejected")
	}
}
