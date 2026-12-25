package application_context

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/image/webp"

	"mahresources/models"
)

// buildVP8XWithVP8LWebP constructs a RIFF WEBP container whose VP8X header
// declares containerW x containerH while its embedded VP8L lossless bitstream
// declares frameW x frameH (both 1..16384). The VP8L payload after the 5-byte
// header is a genuine minimal lossless bitstream (no transforms, no color
// cache, no meta-Huffman, five 1-symbol Huffman trees for symbol 0) that
// decodes cleanly when container and frame dimensions match and would allocate
// 4*frameW*frameH bytes if the decoder failed to validate consistency first.
func buildVP8XWithVP8LWebP(containerW, containerH, frameW, frameH uint32) []byte {
	cw := containerW - 1
	ch := containerH - 1
	vp8xPayload := []byte{
		0, 0, 0, 0, // flags + reserved
		byte(cw), byte(cw >> 8), byte(cw >> 16),
		byte(ch), byte(ch >> 8), byte(ch >> 16),
	}

	fw := frameW - 1
	fh := frameH - 1
	packedDims := fw | (fh << 14) // alphaIsUsed=0, version=0
	vp8lPayload := []byte{
		0x2f, // VP8L signature
		byte(packedDims),
		byte(packedDims >> 8),
		byte(packedDims >> 16),
		byte(packedDims >> 24),
		// LSB-first bits: more=0, useColorCache=0, useMeta=0 (3 bits),
		// followed by 5 simple 1-symbol Huffman trees (each 4 bits: 1,0,0,0).
		0x88, 0x88, 0x08,
	}

	var body bytes.Buffer
	body.WriteString("WEBP")

	writeChunk := func(fourCC string, payload []byte) {
		body.WriteString(fourCC)
		var sz [4]byte
		binary.LittleEndian.PutUint32(sz[:], uint32(len(payload)))
		body.Write(sz[:])
		body.Write(payload)
		if len(payload)%2 == 1 {
			body.WriteByte(0)
		}
	}
	writeChunk("VP8X", vp8xPayload)
	writeChunk("VP8L", vp8lPayload)

	var out bytes.Buffer
	out.WriteString("RIFF")
	var riffSize [4]byte
	binary.LittleEndian.PutUint32(riffSize[:], uint32(body.Len()))
	out.Write(riffSize[:])
	out.Write(body.Bytes())
	return out.Bytes()
}

func measureTotalAlloc(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	if after.TotalAlloc < before.TotalAlloc {
		return 0
	}
	return after.TotalAlloc - before.TotalAlloc
}

// R2-2: Upgrading golang.org/x/image to v0.45.0 ensures WebP VP8X+VP8L frames
// with mismatched dimensions are rejected before vp8l.Decode allocates the
// 4*W*H pixel buffer (~1 GiB for 16000x16000).
func TestWebP_VP8XVP8LDimensionMismatchRejectedWithoutLargeAlloc(t *testing.T) {
	// 1. Sanity check: the exact same builder with matching 16x16 dimensions
	// produces a genuinely decodable WebP image, proving the mismatched payload
	// is structurally valid and would allocate ~1 GiB without the v0.45.0 check.
	valid := buildVP8XWithVP8LWebP(16, 16, 16, 16)
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(valid))
	if err != nil || fmtName != "webp" || cfg.Width != 16 || cfg.Height != 16 {
		t.Fatalf("sanity DecodeConfig(16x16): cfg=%+v fmt=%q err=%v", cfg, fmtName, err)
	}
	img, err := webp.Decode(bytes.NewReader(valid))
	if err != nil {
		t.Fatalf("sanity webp.Decode(16x16): %v", err)
	}
	if b := img.Bounds(); b.Dx() != 16 || b.Dy() != 16 {
		t.Fatalf("sanity decoded bounds = %v, want 16x16", b)
	}

	// 2. Direct decode of 16x16 VP8X + 16000x16000 VP8L (~1.024 GiB frame):
	// DecodeConfig sees the 16x16 container header, while webp.Decode and
	// image.Decode must reject the mismatch without allocating the huge buffer.
	const maxAllowedAlloc = 32 << 20 // 32 MiB (far below 16000*16000*4 = 1024 MiB)
	mismatchedSmall := buildVP8XWithVP8LWebP(16, 16, 16000, 16000)

	cfg, fmtName, err = image.DecodeConfig(bytes.NewReader(mismatchedSmall))
	if err != nil || fmtName != "webp" || cfg.Width != 16 || cfg.Height != 16 {
		t.Fatalf("expected DecodeConfig to see 16x16 VP8X header, got cfg=%+v fmt=%q err=%v", cfg, fmtName, err)
	}

	var webpErr, stdErr error
	allocDirect := measureTotalAlloc(func() {
		_, webpErr = webp.Decode(bytes.NewReader(mismatchedSmall))
		_, _, stdErr = image.Decode(bytes.NewReader(mismatchedSmall))
	})
	if webpErr == nil {
		t.Fatal("expected webp.Decode to reject VP8X/VP8L dimension mismatch")
	}
	if !strings.Contains(webpErr.Error(), "invalid format") {
		t.Errorf("webp.Decode error = %q, want invalid format", webpErr)
	}
	if stdErr == nil {
		t.Fatal("expected image.Decode to reject VP8X/VP8L dimension mismatch")
	}
	if allocDirect > maxAllowedAlloc {
		t.Fatalf("direct WebP mismatch rejection allocated %d bytes (> %d)", allocDirect, maxAllowedAlloc)
	}

	// 3. Through MahresourcesContext thumbnail paths:
	//    - generateImageThumbnail
	//    - SetCustomThumbnail
	//    - LoadOrCreateThumbnailForResource with mismatched canonical (0,0) preview
	//    - LoadOrCreateThumbnailForResource with mismatched cached larger preview
	ctx := newThumbnailTestContext(t, "webp_vp8x_vp8l_bounds")
	red := color.RGBA{R: 255, A: 255}
	owner := &models.Group{Name: "webp-bounds-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(
		newBytesFile(makeColorJPEG(t, 400, 400, red)),
		"square.jpg",
		makeCreator(owner.ID, "square"),
	)
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}

	var genErr, customErr error
	allocHelpers := measureTotalAlloc(func() {
		_, genErr = ctx.generateImageThumbnail(mismatchedSmall, 100, 0)
		customErr = ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(mismatchedSmall))
	})
	if genErr == nil {
		t.Fatal("expected generateImageThumbnail to reject mismatched WebP")
	}
	var invalidErr *InvalidThumbnailError
	if !errors.As(customErr, &invalidErr) {
		t.Fatalf("expected *InvalidThumbnailError from SetCustomThumbnail, got %v", customErr)
	}
	if allocHelpers > maxAllowedAlloc {
		t.Fatalf("helper rejection allocated %d bytes (> %d)", allocHelpers, maxAllowedAlloc)
	}

	// 3a. Stored as a canonical (0,0) preview (e.g. from group import):
	// lookupCanonicalNullPreview passes DecodeConfig (16x16), then canonical
	// decode rejects the VP8X/VP8L mismatch without allocating gigabytes,
	// repairs (deletes) the corrupt canonical row (R2-9), and regenerates a
	// valid 100x100 thumbnail from the original JPEG.
	canonicalRow := &models.Preview{
		Data:        mismatchedSmall,
		Width:       0,
		Height:      0,
		ContentType: "image/webp",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(canonicalRow).Error; err != nil {
		t.Fatalf("insert canonical webp preview: %v", err)
	}
	ctx.nullPreviewDims.invalidateResource(res.ID)

	var canonicalThumb *models.Preview
	var canonicalLoadErr error
	allocCanonical := measureTotalAlloc(func() {
		canonicalThumb, canonicalLoadErr = ctx.LoadOrCreateThumbnailForResource(res.ID, 100, 0, context.Background())
	})
	if canonicalLoadErr != nil || canonicalThumb == nil {
		t.Fatalf("expected corrupt canonical WebP to be repaired and regenerated from original, got preview=%v err=%v", canonicalThumb, canonicalLoadErr)
	}
	if canonicalThumb.Width != 100 || canonicalThumb.Height != 100 {
		t.Fatalf("repaired thumbnail dims = %dx%d, want 100x100", canonicalThumb.Width, canonicalThumb.Height)
	}
	var remainingNull int64
	if err := ctx.db.Model(&models.Preview{}).Where("id = ?", canonicalRow.ID).Count(&remainingNull).Error; err != nil {
		t.Fatalf("count repaired canonical row: %v", err)
	}
	if remainingNull != 0 {
		t.Fatalf("expected corrupt canonical WebP row %d to be deleted during repair", canonicalRow.ID)
	}
	if allocCanonical > maxAllowedAlloc {
		t.Fatalf("canonical WebP rejection/repair allocated %d bytes (> %d)", allocCanonical, maxAllowedAlloc)
	}

	// 3b. Stored as a cached larger preview (400x400 VP8X + 16000x16000 VP8L):
	// tryGenerateFromLargerCachedPreview passes validatePreviewImageBounds
	// (400x400 >= 200x200, aspect matches 400x400), attempts decode, rejects
	// without allocating gigabytes, and falls back to the red original JPEG.
	if err := ctx.db.Where("resource_id = ?", res.ID).Delete(&models.Preview{}).Error; err != nil {
		t.Fatalf("clear previews: %v", err)
	}
	ctx.nullPreviewDims.invalidateResource(res.ID)

	mismatchedCached := buildVP8XWithVP8LWebP(400, 400, 16000, 16000)
	cachedRow := &models.Preview{
		Data:        mismatchedCached,
		Width:       400,
		Height:      400,
		ContentType: "image/webp",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(cachedRow).Error; err != nil {
		t.Fatalf("insert cached webp preview: %v", err)
	}

	var fallbackThumb *models.Preview
	var fallbackErr error
	allocFallback := measureTotalAlloc(func() {
		fallbackThumb, fallbackErr = ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	})
	if fallbackErr != nil || fallbackThumb == nil {
		t.Fatalf("expected fallback to original JPEG after skipping mismatched cached WebP: %v", fallbackErr)
	}
	if allocFallback > maxAllowedAlloc {
		t.Fatalf("cached WebP fallback allocated %d bytes (> %d)", allocFallback, maxAllowedAlloc)
	}
	if w, h := decodeJPEGOrFail(t, fallbackThumb.Data); w != 200 || h != 200 {
		t.Errorf("fallback thumbnail dims = %dx%d, want 200x200", w, h)
	}
	if c := sampleCenterColor(t, fallbackThumb.Data); !colorClose(c, red, 25) {
		t.Errorf("expected fallback thumbnail from red original, got %v", c)
	}
}
