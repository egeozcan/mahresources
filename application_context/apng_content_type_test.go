package application_context

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahresources/hash_worker"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/storedfile"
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

// pngWithChunks builds a PNG signature plus the given chunks (CRCs are not checked by the sniffer).
func pngWithChunks(chunks ...[2]string) []byte {
	out := []byte("\x89PNG\r\n\x1a\n")
	for _, c := range chunks {
		n := len(c[1])
		out = append(out, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
		out = append(out, c[0]...)
		out = append(out, c[1]...)
		out = append(out, 0, 0, 0, 0)
	}
	return out
}

func TestAPNGContentTypeFromReader(t *testing.T) {
	ihdr := [2]string{"IHDR", strings.Repeat("\x00", 13)}
	// An acTL behind a chunk bigger than the old flat 64 KB prefix is still found.
	big := pngWithChunks(ihdr, [2]string{"iCCP", strings.Repeat("x", 200<<10)}, [2]string{"acTL", "12345678"}, [2]string{"IDAT", ""})
	if got := apngContentTypeFromReader("image/png", bytes.NewReader(big)); got != "image/vnd.mozilla.apng" {
		t.Errorf("APNG behind a 200 KB chunk: got %q", got)
	}
	if got := apngContentType("image/png", big); got != "image/vnd.mozilla.apng" {
		t.Errorf("buffered form disagrees: got %q", got)
	}
	plain := pngWithChunks(ihdr, [2]string{"iCCP", strings.Repeat("x", 200<<10)}, [2]string{"IDAT", ""}, [2]string{"acTL", "12345678"})
	if got := apngContentTypeFromReader("image/png", bytes.NewReader(plain)); got != "image/png" {
		t.Errorf("acTL after IDAT is not an APNG: got %q", got)
	}
	if got := apngContentTypeFromReader("image/gif", bytes.NewReader(big)); got != "image/gif" {
		t.Errorf("non-PNG: got %q", got)
	}
	if got := apngContentTypeFromReader("image/png", bytes.NewReader(big[:30])); got != "image/png" {
		t.Errorf("truncated: got %q", got)
	}
}

func TestAddResource_APNGIsStoredAsAnimatedAndTreatedLikeAPNGEverywhere(t *testing.T) {
	ctx := newThumbnailTestContext(t, "apng_upload")
	data, err := os.ReadFile(filepath.Join("..", "e2e", "test-assets", "anim", "a4.png"))
	if err != nil {
		t.Fatal(err)
	}
	owner := &models.Group{Name: "apng-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatal(err)
	}
	res, err := ctx.AddResource(newBytesFile(data), "a4.png", &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: "apng", OwnerId: owner.ID},
	})
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	if res.ContentType != "image/vnd.mozilla.apng" {
		t.Fatalf("content type = %q", res.ContentType)
	}
	if !res.IsRasterImage() || !storedfile.InlineSafeStoredContentType(res.ContentType) || !hash_worker.IsHashable(res.ContentType) {
		t.Fatal("an APNG must be raster, inline-safe and hashable like a PNG")
	}
	if res.Width == 0 || res.Height == 0 {
		t.Fatalf("dimensions not read: %dx%d", res.Width, res.Height)
	}
	if p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 32, 0, context.Background()); err != nil || p == nil {
		t.Fatalf("thumbnail: %v, %v", p, err)
	}
}

func TestRotateResource_APNGKeepsFirstFrameAsStillPNG(t *testing.T) {
	ctx := newThumbnailTestContext(t, "apng_rotate")
	data, err := os.ReadFile(filepath.Join("..", "e2e", "test-assets", "anim", "a4.png"))
	if err != nil {
		t.Fatal(err)
	}
	owner := &models.Group{Name: "apng-rot-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatal(err)
	}
	res, err := ctx.AddResource(newBytesFile(data), "a4.png", &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: "apng-rot", OwnerId: owner.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctx.RotateResource(context.Background(), res.ID, 90); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	var got models.Resource
	if err := ctx.db.First(&got, res.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.ContentType != "image/png" {
		t.Fatalf("rotated APNG is a still: content type = %q", got.ContentType)
	}
	if got.Width != res.Height || got.Height != res.Width {
		t.Fatalf("dimensions %dx%d, want swapped from %dx%d", got.Width, got.Height, res.Width, res.Height)
	}
}
