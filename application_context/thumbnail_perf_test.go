package application_context

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disintegration/imaging"
	"github.com/spf13/afero"
	"gorm.io/gorm"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"
)

func TestResizeForThumbnail_FastBoxDownscaleMatchesLanczosQuality(t *testing.T) {
	// Build a realistic 1800x1200 smooth pattern so we exercise the >=3x box path
	// when resizing to 400x267 or 300x200.
	const srcW, srcH = 1800, 1200
	rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			rgba.SetRGBA(x, y, color.RGBA{
				R: uint8(128 + 110*math.Sin(float64(x)/60.0)*math.Cos(float64(y)/60.0)),
				G: uint8(128 + 110*math.Sin(float64(x+y)/90.0)),
				B: uint8((x * 255) / srcW),
				A: 255,
			})
		}
	}

	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, rgba, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	ycbcrImg, _, err := image.Decode(bytes.NewReader(jpgBuf.Bytes()))
	if err != nil {
		t.Fatalf("decode jpeg: %v", err)
	}
	if _, ok := ycbcrImg.(*image.YCbCr); !ok {
		t.Fatalf("expected *image.YCbCr from JPEG decode, got %T", ycbcrImg)
	}

	nrgba := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
	copy(nrgba.Pix, rgba.Pix)

	for _, tc := range []struct {
		name string
		img  image.Image
		w, h uint
	}{
		{"YCbCr_400x267", ycbcrImg, 400, 267},
		{"YCbCr_heightOnly", ycbcrImg, 0, 200},
		{"YCbCr_widthOnly", ycbcrImg, 300, 0},
		{"YCbCr_dimensionless", ycbcrImg, 0, 0},
		{"RGBA_300x200", rgba, 300, 200},
		{"NRGBA_300x200", nrgba, 300, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resizeForThumbnail(tc.img, tc.w, tc.h)

			var ref image.Image
			if tc.w == 0 && tc.h == 0 {
				ref = imaging.Resize(tc.img, 600, 400, imaging.Lanczos)
			} else {
				ref = imaging.Resize(tc.img, int(tc.w), int(tc.h), imaging.Lanczos)
			}

			if got.Bounds().Dx() != ref.Bounds().Dx() || got.Bounds().Dy() != ref.Bounds().Dy() {
				t.Fatalf("dims mismatch: got %dx%d, want %dx%d",
					got.Bounds().Dx(), got.Bounds().Dy(), ref.Bounds().Dx(), ref.Bounds().Dy())
			}

			// Compute PSNR between two-stage box+Lanczos and direct Lanczos.
			w, h := got.Bounds().Dx(), got.Bounds().Dy()
			var mse float64
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					r1, g1, b1, _ := got.At(x, y).RGBA()
					r2, g2, b2, _ := ref.At(x, y).RGBA()
					dr := float64(r1>>8) - float64(r2>>8)
					dg := float64(g1>>8) - float64(g2>>8)
					db := float64(b1>>8) - float64(b2>>8)
					mse += dr*dr + dg*dg + db*db
				}
			}
			mse /= float64(w * h * 3)
			psnr := 999.0
			if mse > 0 {
				psnr = 10 * math.Log10(255*255/mse)
			}
			if psnr < 35.0 {
				t.Errorf("PSNR too low: %.2f dB (want >= 35 dB)", psnr)
			}
		})
	}
}

func TestFastBoxDownscale_OddDimensionsAndSubImage(t *testing.T) {
	// Odd-sized YCbCr (420, 422, 444, 440) and non-zero Min sub-images must not panic.
	ratios := []image.YCbCrSubsampleRatio{
		image.YCbCrSubsampleRatio444,
		image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio420,
		image.YCbCrSubsampleRatio440,
	}
	for _, ratio := range ratios {
		full := image.NewYCbCr(image.Rect(0, 0, 1001, 753), ratio)
		for i := range full.Y {
			full.Y[i] = 180
		}
		for i := range full.Cb {
			full.Cb[i] = 128
			full.Cr[i] = 128
		}
		if out := fastBoxDownscale(full, 200, 150); out == nil || out.Bounds().Dx() != 200 || out.Bounds().Dy() != 150 {
			t.Fatalf("ratio %v full failed: %v", ratio, out)
		}
		sub := full.SubImage(image.Rect(11, 13, 991, 741))
		if out := fastBoxDownscale(sub, 200, 150); out == nil || out.Bounds().Dx() != 200 || out.Bounds().Dy() != 150 {
			t.Fatalf("ratio %v sub-image failed: %v", ratio, out)
		}
	}

	// Transparent NRGBA: RGB channels of transparent pixels must not bleed into opaque regions.
	nrgba := image.NewNRGBA(image.Rect(0, 0, 600, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 600; x++ {
			if x < 300 {
				nrgba.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				// Fully transparent with black RGB.
				nrgba.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
			}
		}
	}
	out := fastBoxDownscale(nrgba, 100, 100).(*image.NRGBA)
	// Far left should stay pure red opaque; far right should stay fully transparent.
	left := out.NRGBAAt(10, 50)
	if left.R < 250 || left.A != 255 {
		t.Errorf("opaque side corrupted: %+v", left)
	}
	right := out.NRGBAAt(90, 50)
	if right.A != 0 {
		t.Errorf("transparent side corrupted: %+v", right)
	}
}

func TestThumbnail_ReusesLargerAspectMatchedPreviewWithoutReadingOriginal(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_reuse_larger")
	res := addJPEGResource(t, ctx, 1920, 1080, "reuse-src")

	// Generate height=300 (533x300, aspect-matched to 1920x1080).
	large, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
	if err != nil || large == nil {
		t.Fatalf("large thumb failed: %v", err)
	}
	if large.Width != 533 || large.Height != 300 {
		t.Fatalf("expected 533x300, got %dx%d", large.Width, large.Height)
	}

	// Remove the original file from the filesystem to prove smaller requests
	// downscale from the cached 533x300 preview instead of re-decoding the original.
	if err := ctx.fs.Remove(res.GetCleanLocation()); err != nil {
		t.Fatalf("remove original: %v", err)
	}

	small, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 120, context.Background())
	if err != nil || small == nil {
		t.Fatalf("smaller thumb should reuse cached 533x300 without reading original: %v", err)
	}
	w, h := decodeJPEGOrFail(t, small.Data)
	if w != 213 || h != 120 {
		t.Errorf("expected 213x120, got %dx%d", w, h)
	}

	// Requesting a LARGER size (height=400 -> 711x400) must NOT upscale from 533x300;
	// since the original file was removed, it must fail trying to open the original.
	if _, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 400, context.Background()); err == nil {
		t.Fatal("expected larger request (711x400) to require original file rather than upscaling 533x300")
	}
}

func TestThumbnail_DoesNotReuseWrongAspectCachedPreview(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_no_reuse_wrong_aspect")
	res := addJPEGResource(t, ctx, 1920, 1080, "wrong-aspect-src")

	// Generate a forced-square 400x400 preview (larger on both axes than 213x120,
	// but wrong aspect ratio compared to 1920x1080).
	sq, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 400, 400, context.Background())
	if err != nil || sq == nil {
		t.Fatalf("square thumb failed: %v", err)
	}

	// Remove original file: if the pipeline mistakenly reused 400x400 for
	// height=120 (213x120), this would succeed; it MUST reject 400x400 (Rule 2)
	// and attempt to read the original file.
	if err := ctx.fs.Remove(res.GetCleanLocation()); err != nil {
		t.Fatalf("remove original: %v", err)
	}
	if _, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 120, context.Background()); err == nil {
		t.Fatal("expected height=120 to reject forced-square 400x400 preview and read original")
	}
}

func TestThumbnail_CacheHitIsLockFree(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_lock_free_hit")
	res := addJPEGResource(t, ctx, 800, 600, "lockfree")

	first, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
	if err != nil || first == nil {
		t.Fatalf("prime cache: %v", err)
	}

	// Hold ThumbnailGenerationLock for this resource to prove a cache hit does
	// not block on the generation lock.
	ctx.locks.ThumbnailGenerationLock.Acquire(res.ID)
	defer ctx.locks.ThumbnailGenerationLock.Release(res.ID)

	reqCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	hit, err := ctx.LoadOrCreateThumbnailForLoadedResource(res, 0, 300, reqCtx)
	if err != nil {
		t.Fatalf("cache hit blocked or failed while lock held: %v", err)
	}
	if hit.ID != first.ID {
		t.Errorf("expected cached preview ID %d, got %d", first.ID, hit.ID)
	}
}

func TestThumbnail_NullPreviewDimsCacheInvalidatesOnCustomReplace(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_null_dims_invalidation")
	res := addJPEGResource(t, ctx, 800, 600, "dims-cache")

	// Set a 2:1 landscape custom thumbnail (600x300).
	wide := makeColorJPEG(t, 600, 300, color.RGBA{B: 255, A: 255})
	if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(wide)); err != nil {
		t.Fatalf("SetCustomThumbnail wide: %v", err)
	}
	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("first custom thumb: %v", err)
	}
	if p1.Width != 200 || p1.Height != 100 {
		t.Fatalf("expected 200x100 for 2:1 custom thumb, got %dx%d", p1.Width, p1.Height)
	}

	// Replace with a 1:2 portrait custom thumbnail (300x600).
	tall := makeColorJPEG(t, 300, 600, color.RGBA{G: 255, A: 255})
	if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(tall)); err != nil {
		t.Fatalf("SetCustomThumbnail tall: %v", err)
	}
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second custom thumb: %v", err)
	}
	if p2.Width != 50 || p2.Height != 100 {
		t.Fatalf("expected 50x100 for 1:2 custom thumb after replacement, got %dx%d", p2.Width, p2.Height)
	}
}

func TestSVGThumbnail_DirectToTargetRasterization(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_svg_direct")
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2000 1000"><rect width="2000" height="1000" fill="#2266cc"/></svg>`

	img, alreadySized, err := ctx.decodeSVGForTarget(strings.NewReader(svg), 0, 100)
	if err != nil {
		t.Fatalf("decodeSVGForTarget: %v", err)
	}
	if !alreadySized {
		t.Fatal("expected alreadySized=true for SVG with valid viewBox")
	}
	if img.Bounds().Dx() != 200 || img.Bounds().Dy() != 100 {
		t.Fatalf("expected 200x100 direct rasterization, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}

	// Dimensionless request on large viewBox must fit within MaxThumb caps.
	imgCap, alreadySizedCap, err := ctx.decodeSVGForTarget(strings.NewReader(svg), 0, 0)
	if err != nil {
		t.Fatalf("decodeSVGForTarget dimensionless: %v", err)
	}
	if !alreadySizedCap {
		t.Fatal("expected alreadySized=true for dimensionless SVG with viewBox")
	}
	if imgCap.Bounds().Dx() != 600 || imgCap.Bounds().Dy() != 300 {
		t.Fatalf("expected 600x300 capped rasterization, got %dx%d", imgCap.Bounds().Dx(), imgCap.Bounds().Dy())
	}
}

func TestPreviewIndex_ResourceIDLeadsCompositeIndex(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_preview_index")
	if err := models.EnsurePreviewIndexes(ctx.db); err != nil {
		t.Fatalf("EnsurePreviewIndexes: %v", err)
	}

	type indexCol struct {
		Seqno int    `gorm:"column:seqno"`
		Cid   int    `gorm:"column:cid"`
		Name  string `gorm:"column:name"`
	}
	var cols []indexCol
	if err := ctx.db.Raw("PRAGMA index_info('idx_preview_resource_dims')").Scan(&cols).Error; err != nil {
		t.Fatalf("PRAGMA index_info: %v", err)
	}
	if len(cols) != 3 {
		t.Fatalf("expected 3 columns in idx_preview_resource_dims, got %d (%+v)", len(cols), cols)
	}
	want := []string{"resource_id", "width", "height"}
	for i, w := range want {
		if cols[i].Name != w {
			t.Errorf("column %d: got %q, want %q (all: %+v)", i, cols[i].Name, w, cols)
		}
	}
}

func TestOfficeThumbnail_CachesCanonicalNullPreview(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_office_canonical")

	// Build a tiny valid PNG for the fake soffice script to emit.
	pngImg := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			pngImg.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	dir := t.TempDir()
	samplePNG := filepath.Join(dir, "sample.png")
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, pngImg); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(samplePNG, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write sample png: %v", err)
	}

	logPath := filepath.Join(dir, "soffice.log")
	shimPath := filepath.Join(dir, "soffice")
	script := fmt.Sprintf(`#!/bin/sh
echo run >> %q
outdir=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--outdir" ]; then
    outdir="$2"
    shift 2
  else
    shift
  fi
done
cp %q "$outdir/page.png"
`, logPath, samplePNG)
	if err := os.WriteFile(shimPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write soffice shim: %v", err)
	}
	ctx.Config.LibreOfficePath = shimPath

	owner := &models.Group{Name: "office-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	// Create a dummy docx resource in the in-memory FS.
	loc := "office-doc.docx"
	if err := ctx.fs.MkdirAll(".", 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f, err := ctx.fs.Create(loc)
	if err != nil {
		t.Fatalf("create file: %v", err)
	}
	_, _ = f.Write([]byte("PK\x03\x04fake-docx"))
	_ = f.Close()

	res := &models.Resource{
		Name:               "doc.docx",
		Location:           loc,
		Hash:               "officehash1",
		ContentType:        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		OwnerId:            &owner.ID,
		ResourceCategoryId: ctx.DefaultResourceCategoryID,
	}
	if err := ctx.db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	// First request runs soffice once and stores the canonical (0,0) row.
	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("first office thumb: %v", err)
	}
	if w, h := decodeJPEGOrFail(t, p1.Data); w != 400 || h != 300 {
		t.Errorf("first office thumb dims = %dx%d, want 400x300", w, h)
	}

	// Second request at a DIFFERENT size must resize from the canonical (0,0)
	// row without launching soffice again.
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 120, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second office thumb: %v", err)
	}
	if w, h := decodeJPEGOrFail(t, p2.Data); w != 160 || h != 120 {
		t.Errorf("second office thumb dims = %dx%d, want 160x120", w, h)
	}

	runs := ffmpegRuns(t, logPath)
	if runs != 1 {
		t.Fatalf("expected soffice to run once across two sizes, got %d runs", runs)
	}
}

func TestImageMagickThumbnailFallback_ResizesDirectlyWithLimits(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_magick_direct")

	dir := t.TempDir()
	outJPG := filepath.Join(dir, "thumb.jpg")
	if err := os.WriteFile(outJPG, makeColorJPEG(t, 200, 150, color.RGBA{R: 100, G: 200, B: 50, A: 255}), 0o644); err != nil {
		t.Fatalf("write thumb jpg: %v", err)
	}
	argvLog := filepath.Join(dir, "argv.log")
	shim := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
/bin/cat > /dev/null
/bin/cat %q
`, argvLog, outJPG)
	if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
		t.Fatalf("write magick shim: %v", err)
	}
	t.Setenv("PATH", dir)

	owner := &models.Group{Name: "avif-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	// Upload fake AVIF bytes that Go's stdlib image.Decode rejects (image.ErrFormat)
	// so the thumbnail pipeline falls back to ImageMagick.
	res, err := ctx.AddResource(newBytesFile([]byte("not-a-go-native-image-but-avif")), "pic.avif", &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: "pic", OwnerId: owner.ID},
	})
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	// Force content type to image/avif so displayCoder pins the avif coder.
	if err := ctx.db.Model(res).Update("content_type", "image/avif").Error; err != nil {
		t.Fatalf("update content_type: %v", err)
	}

	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || p == nil {
		t.Fatalf("avif thumbnail via magick shim: %v", err)
	}
	if p.Width != 200 || p.Height != 150 {
		t.Errorf("expected 200x150, got %dx%d", p.Width, p.Height)
	}

	logged, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("read argv log: %v", err)
	}
	args := string(logged)
	for _, want := range []string{"-limit memory", "avif:-[0]", "-thumbnail 200x", "jpeg:-"} {
		if !strings.Contains(args, want) {
			t.Errorf("expected magick invocation to contain %q; got %q", want, args)
		}
	}
}

// buildHeaderOnlyPNG constructs a tiny valid PNG header declaring width x height
// (e.g. 20000x20000) in ~57 bytes so image.DecodeConfig parses the huge header
// without allocating pixels, testing pre-decode bounds checks.
func buildHeaderOnlyPNG(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	writeChunk := func(typ string, data []byte) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))
		buf.Write(lenBuf[:])
		buf.WriteString(typ)
		buf.Write(data)
		h := crc32.NewIEEE()
		_, _ = h.Write([]byte(typ))
		_, _ = h.Write(data)
		var crcBuf [4]byte
		binary.BigEndian.PutUint32(crcBuf[:], h.Sum32())
		buf.Write(crcBuf[:])
	}

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB color type
	writeChunk("IHDR", ihdr[:])
	writeChunk("IEND", nil)
	return buf.Bytes()
}

// R1-1: Thumbnail reads must preserve GORM subtree confinement and never trust
// a stale preloaded resource for a group-scoped principal.
func TestThumbnail_ScopedPrincipalCannotReadMovedResourceOrBypassSubtree(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_scoped_confinement")

	inGroup := &models.Group{Name: "in-subtree"}
	outGroup := &models.Group{Name: "out-subtree"}
	if err := ctx.db.Create(inGroup).Error; err != nil {
		t.Fatalf("create inGroup: %v", err)
	}
	if err := ctx.db.Create(outGroup).Error; err != nil {
		t.Fatalf("create outGroup: %v", err)
	}

	// Add a visible resource inside inGroup and prime its cached thumbnail.
	res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 400, 300, color.RGBA{R: 220, A: 255})), "in.jpg",
		makeCreator(inGroup.ID, "in-res"))
	if err != nil {
		t.Fatalf("AddResource in: %v", err)
	}
	outRes, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 400, 300, color.RGBA{B: 220, A: 255})), "out.jpg",
		makeCreator(outGroup.ID, "out-res"))
	if err != nil {
		t.Fatalf("AddResource out: %v", err)
	}
	if _, err := ctx.LoadOrCreateThumbnailForResource(outRes.ID, 200, 0, context.Background()); err != nil {
		t.Fatalf("prime outRes thumb: %v", err)
	}

	inGroupID := inGroup.ID
	guest := &auth.Principal{
		UserID:       42,
		Username:     "guest-scoped",
		Role:         models.RoleGuest,
		ScopeGroupID: &inGroupID,
	}
	scopedCtx := ctx.WithPrincipal(guest)

	// Guest cannot read outRes directly even though a cached preview exists.
	if _, err := scopedCtx.LoadOrCreateThumbnailForResource(outRes.ID, 200, 0, context.Background()); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected ErrRecordNotFound for out-of-subtree resource, got %v", err)
	}

	// Guest loads res while it is visible in inGroup.
	preloaded, err := scopedCtx.GetResourceByID(res.ID)
	if err != nil {
		t.Fatalf("guest GetResourceByID while visible: %v", err)
	}
	if _, err := scopedCtx.LoadOrCreateThumbnailForLoadedResource(preloaded, 200, 0, context.Background()); err != nil {
		t.Fatalf("guest LoadOrCreateThumbnailForLoadedResource while visible: %v", err)
	}

	// Admin moves res outside guest's subtree and replaces its custom thumbnail.
	if err := ctx.db.Model(&models.Resource{}).Where("id = ?", res.ID).Update("owner_id", outGroup.ID).Error; err != nil {
		t.Fatalf("move resource outside subtree: %v", err)
	}
	if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 400, 300, color.RGBA{G: 220, A: 255}))); err != nil {
		t.Fatalf("SetCustomThumbnail after move: %v", err)
	}
	// Prime a cached preview for the moved resource so fast-path hit would leak if unchecked.
	movedPreview, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || movedPreview == nil {
		t.Fatalf("admin prime moved thumb: %v", err)
	}

	// Both LoadOrCreateThumbnailForLoadedResource (with stale preloaded) and
	// LoadOrCreateThumbnailForResource MUST deny access with ErrRecordNotFound.
	if p, err := scopedCtx.LoadOrCreateThumbnailForLoadedResource(preloaded, 200, 0, context.Background()); !errors.Is(err, gorm.ErrRecordNotFound) || p != nil {
		t.Fatalf("expected ErrRecordNotFound for moved resource via LoadedResource, got preview=%v err=%v", p, err)
	}
	if p, err := scopedCtx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background()); !errors.Is(err, gorm.ErrRecordNotFound) || p != nil {
		t.Fatalf("expected ErrRecordNotFound for moved resource via ForResource, got preview=%v err=%v", p, err)
	}
	if match, err := scopedCtx.RasterPreviewMatchesRequest(res.ID, movedPreview.ID, 200, 0, context.Background()); err != nil || match {
		t.Fatalf("expected RasterPreviewMatchesRequest=false for moved resource, got match=%v err=%v", match, err)
	}
}

// R1-2: Oversized preview/canonical headers (e.g. 20000x20000 PNG) must be
// rejected before image.Decode allocates pixels, falling back safely.
func TestThumbnail_RejectsOversizedPreviewBeforeDecode(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_reject_oversized_preview")
	red := color.RGBA{R: 255, A: 255}
	owner := &models.Group{Name: "bomb-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 400, 400, red)), "square.jpg", makeCreator(owner.ID, "square"))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}

	hugePNG := buildHeaderOnlyPNG(20000, 20000)

	// 1. Direct generateImageThumbnail rejects before decode.
	if _, err := ctx.generateImageThumbnail(hugePNG, 200, 0); err == nil {
		t.Fatal("expected generateImageThumbnail to reject 20000x20000 PNG")
	}

	// 2. SetCustomThumbnail rejects before decode with *InvalidThumbnailError.
	err = ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(hugePNG))
	var invalidErr *InvalidThumbnailError
	if !errors.As(err, &invalidErr) {
		t.Fatalf("expected *InvalidThumbnailError for 20000x20000 custom upload, got %v", err)
	}

	// 3. Oversized cached larger preview is skipped and falls back to original file.
	oversizedCached := &models.Preview{
		Data:        hugePNG,
		Width:       20000,
		Height:      20000,
		ContentType: "image/png",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(oversizedCached).Error; err != nil {
		t.Fatalf("insert oversized cached preview: %v", err)
	}
	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("expected fallback to original when cached preview is oversized: %v", err)
	}
	if c := sampleCenterColor(t, p1.Data); !colorClose(c, red, 25) {
		t.Errorf("expected fallback thumbnail from red original, got %v", c)
	}

	// 4. Oversized canonical (0,0) preview (e.g. from group import) is rejected
	// without decoding pixels and falls back safely to original file.
	if err := ctx.db.Where("resource_id = ?", res.ID).Delete(&models.Preview{}).Error; err != nil {
		t.Fatalf("clear previews: %v", err)
	}
	ctx.nullPreviewDims.invalidateResource(res.ID)
	oversizedNull := &models.Preview{
		Data:        hugePNG,
		Width:       0,
		Height:      0,
		ContentType: "image/png",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(oversizedNull).Error; err != nil {
		t.Fatalf("insert oversized canonical preview: %v", err)
	}
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 150, 0, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("expected fallback to original when canonical preview is oversized: %v", err)
	}
	if w, h := decodeJPEGOrFail(t, p2.Data); w != 150 || h != 150 {
		t.Errorf("expected 150x150 fallback thumbnail, got %dx%d", w, h)
	}
}

// R1-3: Poison repair must delete only the specific observed poisoned row ID
// and leave a newer custom (0,0) row intact; SetCustomThumbnail & ClearThumbnails
// serialize on ThumbnailGenerationLock.
func TestThumbnail_PoisonRepairDoesNotDeleteNewCustomThumbnail(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_poison_repair_id_scoped")
	res := addJPEGResource(t, ctx, 400, 300, "poison-repair")

	poisoned := &models.Preview{
		Data:        []byte("corrupt-degenerate"),
		Width:       0,
		Height:      0,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(poisoned).Error; err != nil {
		t.Fatalf("insert poisoned row: %v", err)
	}
	replacement := &models.Preview{
		Data:        makeColorJPEG(t, 400, 300, color.RGBA{B: 255, A: 255}),
		Width:       0,
		Height:      0,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(replacement).Error; err != nil {
		t.Fatalf("insert replacement custom row: %v", err)
	}

	ctx.discardPoisonedPreview(res.ID, poisoned.ID, context.Background())

	var poisonedCount int64
	ctx.db.Model(&models.Preview{}).Where("id = ?", poisoned.ID).Count(&poisonedCount)
	if poisonedCount != 0 {
		t.Fatalf("expected poisoned row %d to be deleted, found %d", poisoned.ID, poisonedCount)
	}
	var replacementCount int64
	ctx.db.Model(&models.Preview{}).Where("id = ?", replacement.ID).Count(&replacementCount)
	if replacementCount != 1 {
		t.Fatalf("expected newer custom row %d to remain intact, found %d", replacement.ID, replacementCount)
	}

	// Verify SetCustomThumbnail and ClearThumbnails respect ThumbnailGenerationLock.
	ctx.locks.ThumbnailGenerationLock.Acquire(res.ID)
	defer ctx.locks.ThumbnailGenerationLock.Release(res.ID)

	shortCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := ctx.SetCustomThumbnail(shortCtx, res.ID, bytes.NewReader(makeColorJPEG(t, 200, 200, color.RGBA{G: 255, A: 255}))); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected SetCustomThumbnail to block on ThumbnailGenerationLock and time out, got %v", err)
	}

	shortCtx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if err := ctx.ClearThumbnails(shortCtx2, res.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected ClearThumbnails to block on ThumbnailGenerationLock and time out, got %v", err)
	}
}

// R1-4: Stale thumbnail generation must not write invalidated previews when
// resource hash/version changes or a custom thumbnail replaces canonical state
// mid-generation; stale nullInfo.id cache misses re-resolve once.
func TestThumbnail_StaleGenerationDoesNotRepopulateInvalidatedPreviews(t *testing.T) {
	t.Run("HashOrVersionChangedMidGeneration", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "thumb_stale_hash")
		res := addJPEGResource(t, ctx, 400, 300, "stale-hash")

		snap := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
		}

		// Simulate concurrent version/hash update mid-generation.
		newVerID := uint(999)
		if err := ctx.db.Model(&models.Resource{}).Where("id = ?", res.ID).Updates(map[string]any{
			"hash":               "new-hash-after-rotate",
			"current_version_id": newVerID,
		}).Error; err != nil {
			t.Fatalf("update resource hash/version: %v", err)
		}

		staleDerived := &models.Preview{
			Data:        makeColorJPEG(t, 200, 150, color.RGBA{R: 200, A: 255}),
			Width:       200,
			Height:      150,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		persisted, gone, err := ctx.publishPreviewIfCurrent(snap, staleDerived, context.Background())
		if err != nil || persisted || gone {
			t.Fatalf("expected stale derived publish skipped (persisted=false, gone=false, err=nil), got persisted=%v gone=%v err=%v", persisted, gone, err)
		}

		staleCanonical := &models.Preview{
			Data:        makeColorJPEG(t, 400, 300, color.RGBA{R: 200, A: 255}),
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		canPersisted, err := ctx.publishCanonicalPreviewIfCurrent(&snap, staleCanonical, 400, 300, context.Background())
		if err != nil || canPersisted {
			t.Fatalf("expected stale canonical publish skipped, got persisted=%v err=%v", canPersisted, err)
		}

		var count int64
		ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
		if count != 0 {
			t.Fatalf("expected 0 persisted previews after stale publish, got %d", count)
		}
	})

	t.Run("CustomThumbnailReplacedCanonicalMidGeneration", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "thumb_stale_custom")
		res := addJPEGResource(t, ctx, 400, 300, "stale-custom")

		// Upload custom thumbnail #1 and capture snapshot against it.
		if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 400, 300, color.RGBA{R: 255, A: 255}))); err != nil {
			t.Fatalf("SetCustomThumbnail 1: %v", err)
		}
		var custom1 models.Preview
		if err := ctx.db.Where("resource_id = ? AND width = 0 AND height = 0", res.ID).First(&custom1).Error; err != nil {
			t.Fatalf("find custom1: %v", err)
		}
		snapFromCustom1 := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
			nullPreviewID:    custom1.ID,
		}
		snapAuto := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
		}

		// Replace with custom thumbnail #2.
		if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 400, 300, color.RGBA{B: 255, A: 255}))); err != nil {
			t.Fatalf("SetCustomThumbnail 2: %v", err)
		}

		// Neither a stale custom1-derived variant nor an auto-generated variant may persist.
		for _, tc := range []struct {
			name string
			snap thumbnailSnapshot
		}{
			{"custom1_variant", snapFromCustom1},
			{"auto_variant", snapAuto},
		} {
			p := &models.Preview{
				Data:        makeColorJPEG(t, 200, 150, color.RGBA{R: 255, A: 255}),
				Width:       200,
				Height:      150,
				ContentType: "image/jpeg",
				ResourceId:  &res.ID,
			}
			persisted, gone, err := ctx.publishPreviewIfCurrent(tc.snap, p, context.Background())
			if err != nil || persisted || gone {
				t.Fatalf("%s: expected skipped publish, got persisted=%v gone=%v err=%v", tc.name, persisted, gone, err)
			}
		}

		// Only the single custom #2 canonical row should exist.
		var count int64
		ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
		if count != 1 {
			t.Fatalf("expected only 1 preview (custom #2), got %d", count)
		}
	})

	t.Run("EndToEndHashChangeDuringSlowGeneration", func(t *testing.T) {
		ctx := newThumbnailTestContextOnWALFile(t)
		resetImageMagickConvertCache()
		t.Cleanup(resetImageMagickConvertCache)

		dir := t.TempDir()
		outJPG := filepath.Join(dir, "thumb.jpg")
		if err := os.WriteFile(outJPG, makeColorJPEG(t, 200, 150, color.RGBA{R: 200, A: 255}), 0o644); err != nil {
			t.Fatalf("write thumb jpg: %v", err)
		}
		startedFile := filepath.Join(dir, "started")
		proceedFile := filepath.Join(dir, "proceed")
		shim := fmt.Sprintf(`#!/bin/sh
/bin/cat > /dev/null
/usr/bin/touch %q 2>/dev/null || : > %q
while [ ! -f %q ]; do
  /bin/sleep 0.01 2>/dev/null || sleep 0.01
done
/bin/cat %q
`, startedFile, startedFile, proceedFile, outJPG)
		if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
			t.Fatalf("write magick shim: %v", err)
		}
		t.Setenv("PATH", dir)

		owner := &models.Group{Name: "slow-gen-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}
		res, err := ctx.AddResource(newBytesFile([]byte("not-native-avif-bytes")), "slow.avif", makeCreator(owner.ID, "slow"))
		if err != nil {
			t.Fatalf("AddResource: %v", err)
		}
		if err := ctx.db.Model(res).Updates(map[string]any{"content_type": "image/avif", "width": 400, "height": 300}).Error; err != nil {
			t.Fatalf("update resource: %v", err)
		}

		doneCh := make(chan struct {
			p   *models.Preview
			err error
		}, 1)
		go func() {
			p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
			doneCh <- struct {
				p   *models.Preview
				err error
			}{p, err}
		}()

		// Wait until magick shim is running mid-generation.
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(startedFile); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for magick shim to start")
			}
			time.Sleep(10 * time.Millisecond)
		}

		// Mutate resource hash while generation is in flight, then let magick finish.
		if err := ctx.db.Model(&models.Resource{}).Where("id = ?", res.ID).Update("hash", "mutated-hash-mid-gen").Error; err != nil {
			t.Fatalf("mutate hash: %v", err)
		}
		if err := os.WriteFile(proceedFile, []byte("go"), 0o644); err != nil {
			t.Fatalf("write proceed file: %v", err)
		}

		got := <-doneCh
		if got.err != nil {
			t.Fatalf("LoadOrCreateThumbnailForResource returned unexpected error: %v", got.err)
		}
		if got.p != nil && got.p.ID != 0 {
			t.Fatalf("expected stale preview NOT to be persisted (ID == 0), got ID=%d", got.p.ID)
		}
		var count int64
		ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
		if count != 0 {
			t.Fatalf("expected 0 previews in DB after mid-generation hash change, got %d", count)
		}
	})
}

// R1-5, R1-6: ImageMagick must refuse unrecognized content types (never passing
// bare -[0]) and reject invalid/non-JPEG output.
func TestImageMagick_RefusesUnrecognizedContentTypeAndValidatesOutput(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_magick_allowlist")
	resetImageMagickConvertCache()
	t.Cleanup(resetImageMagickConvertCache)

	dir := t.TempDir()
	argvLog := filepath.Join(dir, "argv.log")
	// Emit a valid PNG (NOT JPEG) to also verify generateThumbnailWithImageMagick
	// rejects non-JPEG outputs.
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 100, 100)))
	outPNG := filepath.Join(dir, "out.png")
	if err := os.WriteFile(outPNG, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write out.png: %v", err)
	}
	shim := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
/bin/cat > /dev/null
/bin/cat %q
`, argvLog, outPNG)
	if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
		t.Fatalf("write magick shim: %v", err)
	}
	t.Setenv("PATH", dir)

	for _, ct := range []string{"image/svg+xml", "text/plain", "image/x-mvg", "application/octet-stream", ""} {
		if _, err := ctx.generateThumbnailWithImageMagick(context.Background(), strings.NewReader("payload"), ct, 200, 0); err == nil {
			t.Errorf("generateThumbnailWithImageMagick should refuse %q", ct)
		}
		if _, err := ctx.decodeWithImageMagick(context.Background(), strings.NewReader("payload"), ct); err == nil {
			t.Errorf("decodeWithImageMagick should refuse %q", ct)
		}
	}
	if _, err := os.Stat(argvLog); err == nil {
		t.Fatal("ImageMagick must NOT be executed for unrecognized content types")
	}

	// For an allowed content type (image/avif), non-JPEG output from ImageMagick must be rejected.
	if _, err := ctx.generateThumbnailWithImageMagick(context.Background(), strings.NewReader("payload"), "image/avif", 200, 0); err == nil {
		t.Fatal("expected generateThumbnailWithImageMagick to reject PNG output when JPEG is required")
	}
}

// R1-17: ImageMagick normalizes CMYK to 8-bit sRGB before -strip, avoids !
// on single-axis requests so -auto-orient preserves upright orientation, and
// updates pre-rotation stored dimensions so the second request hits cache.
func TestImageMagick_CMYKAndRotatedOrientationCachesSecondRequest(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_magick_orient_cmyk")
	resetImageMagickConvertCache()
	t.Cleanup(resetImageMagickConvertCache)

	dir := t.TempDir()
	// Simulate RightTop rotated 400x200 TIFF -> upright 200x400 thumbnail at width=200.
	uprightJPG := filepath.Join(dir, "upright.jpg")
	if err := os.WriteFile(uprightJPG, makeColorJPEG(t, 200, 400, color.RGBA{R: 180, G: 90, B: 40, A: 255}), 0o644); err != nil {
		t.Fatalf("write upright jpg: %v", err)
	}
	argvLog := filepath.Join(dir, "argv.log")
	shim := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
/bin/cat > /dev/null
if [ "$1" = "identify" ]; then
  printf '400 200 RightTop\n'
  exit 0
fi
/bin/cat %q
`, argvLog, uprightJPG)
	if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
		t.Fatalf("write magick shim: %v", err)
	}
	t.Setenv("PATH", dir)

	owner := &models.Group{Name: "tiff-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(newBytesFile([]byte("not-go-decodable-cmyk-tiff")), "rotated.tif", makeCreator(owner.ID, "rotated"))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	// Stored DB dimensions are raw pre-rotation (400x200).
	if err := ctx.db.Model(res).Updates(map[string]any{
		"content_type": "image/tiff",
		"width":        400,
		"height":       200,
	}).Error; err != nil {
		t.Fatalf("update resource: %v", err)
	}

	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("first rotated tiff request: %v", err)
	}
	if p1.Width != 200 || p1.Height != 400 {
		t.Fatalf("expected upright 200x400, got %dx%d", p1.Width, p1.Height)
	}

	logged, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("read argv log: %v", err)
	}
	args := string(logged)
	// Verify sRGB normalization appears BEFORE -strip, and single-axis geom has no '!'.
	srgbIdx := strings.Index(args, "-colorspace sRGB -depth 8")
	stripIdx := strings.Index(args, "-strip")
	if srgbIdx < 0 || stripIdx < 0 || srgbIdx > stripIdx {
		t.Errorf("expected '-colorspace sRGB -depth 8' before '-strip'; got %q", args)
	}
	if !strings.Contains(args, "-thumbnail 200x8192 ") || strings.Contains(args, "200x100!") {
		t.Errorf("expected bounded single-axis '-thumbnail 200x8192' without forced '!'; got %q", args)
	}
	if !strings.Contains(args, "identify ") {
		t.Errorf("expected identify -ping verification before updating rotated resource dims; got %q", args)
	}
	runsAfterFirst := len(strings.Split(strings.TrimSpace(args), "\n"))

	// Second identical request MUST hit cache (same Preview ID, zero additional magick runs).
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second rotated tiff request: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected second request to hit cache (ID=%d), got ID=%d", p1.ID, p2.ID)
	}
	loggedAfter, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("read argv log after second request: %v", err)
	}
	runsAfterSecond := len(strings.Split(strings.TrimSpace(string(loggedAfter)), "\n"))
	if runsAfterSecond != runsAfterFirst {
		t.Fatalf("expected 0 additional magick invocations on cached second request (first=%d, afterSecond=%d): %q",
			runsAfterFirst, runsAfterSecond, string(loggedAfter))
	}
}

// R1-21 & R1-22: ImageMagick negative PATH cache TTL expiry, positive cache
// invalidation on missing binary, and error messages retaining magickErr.
func TestImageMagick_PathCacheRecoveryAndErrorRetainsMagickErr(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_magick_cache_recovery")
	resetImageMagickConvertCache()
	origNow := imageMagickNow
	t.Cleanup(func() {
		imageMagickNow = origNow
		resetImageMagickConvertCache()
	})

	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	imageMagickNow = func() time.Time { return now }

	dir := t.TempDir()
	t.Setenv("PATH", dir)

	// 1. Negative cache entry expires after TTL.
	if _, err := findImageMagickConvertPath(); err == nil {
		t.Fatal("expected error with empty PATH")
	}

	// Place a magick shim into dir while still inside the negative cache TTL.
	magickBin := filepath.Join(dir, "magick")
	if err := os.WriteFile(magickBin, []byte("#!/bin/sh\necho bad-decoder >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write magick: %v", err)
	}
	// Still cached negative within TTL.
	if _, err := findImageMagickConvertPath(); err == nil {
		t.Fatal("expected negative cache hit before TTL expires")
	}
	// Advance clock past TTL -> discovers magick.
	now = now.Add(imageMagickNegativeCacheTTL + time.Second)
	gotBin, err := findImageMagickConvertPath()
	if err != nil || gotBin != magickBin {
		t.Fatalf("expected magick after negative TTL expiry, got %q err=%v", gotBin, err)
	}

	// 2. generateImageThumbnailFromFile retains both Go decErr and magickErr.
	if err := afero.WriteFile(ctx.fs, "broken.avif", []byte("corrupt-avif"), 0o644); err != nil {
		t.Fatalf("write broken.avif: %v", err)
	}
	_, err = ctx.generateImageThumbnailFromFile(ctx.fs, "broken.avif", "image/avif", 200, 0, context.Background())
	if err == nil {
		t.Fatal("expected error on corrupt AVIF")
	}
	if !strings.Contains(err.Error(), "bad-decoder") {
		t.Errorf("expected error to retain magick stderr ('bad-decoder'), got: %v", err)
	}

	// 3. Positive cache invalidates when cached binary disappears (ENOENT) and
	// picks up replacement `convert` binary on PATH.
	if err := os.Remove(magickBin); err != nil {
		t.Fatalf("remove magick: %v", err)
	}
	convertBin := filepath.Join(dir, "convert")
	if err := os.WriteFile(convertBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write convert: %v", err)
	}
	// Trigger execution against stale cached magick path -> ENOENT invalidates cache.
	_, _ = ctx.generateThumbnailWithImageMagick(context.Background(), strings.NewReader("data"), "image/avif", 200, 0)
	gotBin2, err := findImageMagickConvertPath()
	if err != nil || gotBin2 != convertBin {
		t.Fatalf("expected cache recovery to %q after magick removal, got %q err=%v", convertBin, gotBin2, err)
	}
}

// R1-8: nullPreviewDimsCache uses UTC microsecond precision so PostgreSQL
// timestamptz truncation matches Go's freshly created Preview.CreatedAt.
func TestNullPreviewDimsCache_MicrosecondPrecisionMatchesPostgres(t *testing.T) {
	cache := newNullPreviewDimsCache(64)
	tGo := time.Date(2026, 6, 15, 14, 30, 0, 123456789, time.FixedZone("UTC+2", 2*3600))
	tPG := tGo.UTC().Truncate(time.Microsecond) // 123456000 ns in UTC

	cache.put(7, 11, previewCacheTimestamp(tGo), 800, 600)
	w, h, ok := cache.get(7, 11, previewCacheTimestamp(tPG))
	if !ok || w != 800 || h != 600 {
		t.Fatalf("expected cache hit across sub-microsecond truncation, got ok=%v (%dx%d)", ok, w, h)
	}
}

// R1-10: Extreme SVG viewBoxes must clamp in float64 without int overflow or panic.
func TestSVGThumbnail_ExtremeViewBoxDoesNotOverflowOrPanic(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_svg_extreme_vb")
	for _, vb := range []string{
		"0 0 1 0.000000000000000001",
		"0 0 1 1e-308",
		"0 0 0.000000000000000001 1",
	} {
		svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="%s"><rect width="1" height="1" fill="#ff0000"/></svg>`, vb)
		for _, dims := range [][2]uint{{0, 300}, {300, 0}, {0, 0}} {
			img, alreadySized, err := ctx.decodeSVGForTarget(strings.NewReader(svg), dims[0], dims[1])
			if err != nil {
				t.Fatalf("viewBox=%q dims=%v: unexpected error: %v", vb, dims, err)
			}
			if !alreadySized {
				t.Fatalf("viewBox=%q dims=%v: expected alreadySized=true", vb, dims)
			}
			b := img.Bounds()
			if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > maxDerivedThumbnailEdge || b.Dy() > maxDerivedThumbnailEdge {
				t.Errorf("viewBox=%q dims=%v: out-of-bounds raster %dx%d", vb, dims, b.Dx(), b.Dy())
			}
			if int64(b.Dx())*int64(b.Dy()) > maxDerivedThumbnailPixels {
				t.Errorf("viewBox=%q dims=%v: pixel area %d exceeds cap", vb, dims, int64(b.Dx())*int64(b.Dy()))
			}
		}
	}
}

// R1-11: computeActualTargetDims and decodeSVGForTarget must agree on dimensions
// for wide SVGs (both below and above maxDerivedThumbnailEdge) so the second
// request always hits the cache with zero duplicate rows.
func TestSVGThumbnail_WideAspectConsistentLookupAndCacheHit(t *testing.T) {
	for _, tc := range []struct {
		name           string
		vbW, vbH       int
		wantW, wantH   uint
	}{
		{"WithinCap_2000x100", 2000, 100, 6000, 300},
		{"AboveCap_20000x100", 20000, 100, maxDerivedThumbnailEdge, 41},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newThumbnailTestContext(t, "thumb_svg_wide_"+tc.name)
			owner := &models.Group{Name: "svg-owner"}
			if err := ctx.db.Create(owner).Error; err != nil {
				t.Fatalf("create owner: %v", err)
			}
			svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"><rect width="%d" height="%d" fill="#2266cc"/></svg>`,
				tc.vbW, tc.vbH, tc.vbW, tc.vbH)
			res, err := ctx.AddResource(newBytesFile([]byte(svg)), tc.name+".svg", makeCreator(owner.ID, tc.name))
			if err != nil {
				t.Fatalf("AddResource svg: %v", err)
			}

			p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
			if err != nil || p1 == nil {
				t.Fatalf("first svg thumb: %v", err)
			}
			if p1.Width != tc.wantW || p1.Height != tc.wantH {
				t.Fatalf("first svg dims = %dx%d, want %dx%d", p1.Width, p1.Height, tc.wantW, tc.wantH)
			}

			p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
			if err != nil || p2 == nil {
				t.Fatalf("second svg thumb: %v", err)
			}
			if p2.ID != p1.ID {
				t.Fatalf("expected cache hit (same Preview ID %d), got %d", p1.ID, p2.ID)
			}

			var count int64
			ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
			if count != 1 {
				t.Fatalf("expected 1 preview row, got %d", count)
			}
		})
	}
}

// R1-13: SVGs with positive or negative non-zero viewBox origins must render
// centered content in place at both smaller (25x25) and larger (300x300) sizes.
func TestSVGThumbnail_NonZeroViewBoxOriginPositiveAndNegative(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_svg_nonzero_origin")
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}

	cases := []struct {
		name string
		svg  string
	}{
		{
			name: "PositiveOrigin",
			svg:  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="100 100 100 100"><rect x="100" y="100" width="100" height="100" fill="#ff0000"/></svg>`,
		},
		{
			name: "NegativeOrigin",
			svg:  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-50 -50 100 100"><rect x="-50" y="-50" width="100" height="100" fill="#ff0000"/></svg>`,
		},
	}

	for _, tc := range cases {
		for _, size := range []uint{25, 300} {
			t.Run(fmt.Sprintf("%s_%dx%d", tc.name, size, size), func(t *testing.T) {
				img, alreadySized, err := ctx.decodeSVGForTarget(strings.NewReader(tc.svg), size, size)
				if err != nil {
					t.Fatalf("decodeSVGForTarget: %v", err)
				}
				if !alreadySized {
					t.Fatal("expected alreadySized=true")
				}
				b := img.Bounds()
				if b.Dx() != int(size) || b.Dy() != int(size) {
					t.Fatalf("got %dx%d, want %dx%d", b.Dx(), b.Dy(), size, size)
				}
				r, g, bl, a := img.At(b.Dx()/2, b.Dy()/2).RGBA()
				center := color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(bl >> 8), A: uint8(a >> 8)}
				if !colorClose(center, red, 10) {
					t.Fatalf("center pixel = %+v, want red %+v (content shifted off canvas)", center, red)
				}
			})
		}
	}
}

// R1-12: An image stored with unknown dimensions (0x0) must backfill its true
// dimensions on first thumbnail generation so the second request hits cache.
func TestThumbnail_UnknownDimensionImageBackfillsAndHitsCache(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_unknown_dims_backfill")
	owner := &models.Group{Name: "unknown-dims-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 300, 200, color.RGBA{R: 120, G: 200, B: 80, A: 255})),
		"unknown.jpg", makeCreator(owner.ID, "unknown"))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	// Clear stored dimensions to simulate legacy/unknown-dimension image.
	if err := ctx.db.Model(res).Updates(map[string]any{"width": 0, "height": 0}).Error; err != nil {
		t.Fatalf("clear dims: %v", err)
	}

	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("first request: %v", err)
	}
	if p1.Width != 150 || p1.Height != 100 {
		t.Fatalf("first thumb = %dx%d, want 150x100", p1.Width, p1.Height)
	}

	var refreshed models.Resource
	if err := ctx.db.First(&refreshed, res.ID).Error; err != nil {
		t.Fatalf("reload resource: %v", err)
	}
	if refreshed.Width != 300 || refreshed.Height != 200 {
		t.Fatalf("expected backfilled resource dims 300x200, got %dx%d", refreshed.Width, refreshed.Height)
	}

	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second request: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected second request to hit cache (ID=%d), got ID=%d", p1.ID, p2.ID)
	}
	var count int64
	ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
	if count != 1 {
		t.Fatalf("expected exactly 1 preview row, got %d", count)
	}
}

// R1-16: Office thumbnail generation derives its first returned variant from
// canonicalImg so oversized (>1920px) LibreOffice pages return identical dims
// and hit cache on the second request.
func TestOfficeThumbnail_OversizedPageConsistentDimsAndCacheHit(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_office_oversized_consistent")

	pngImg := image.NewRGBA(image.Rect(0, 0, 2000, 510))
	for y := 0; y < 510; y++ {
		for x := 0; x < 2000; x++ {
			pngImg.SetRGBA(x, y, color.RGBA{R: 50, G: 150, B: 220, A: 255})
		}
	}
	dir := t.TempDir()
	samplePNG := filepath.Join(dir, "wide.png")
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, pngImg); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(samplePNG, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write sample png: %v", err)
	}

	logPath := filepath.Join(dir, "soffice.log")
	shimPath := filepath.Join(dir, "soffice")
	script := fmt.Sprintf(`#!/bin/sh
echo run >> %q
outdir=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--outdir" ]; then
    outdir="$2"
    shift 2
  else
    shift
  fi
done
cp %q "$outdir/page.png"
`, logPath, samplePNG)
	if err := os.WriteFile(shimPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write soffice shim: %v", err)
	}
	ctx.Config.LibreOfficePath = shimPath

	owner := &models.Group{Name: "office-wide-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	loc := "wide-doc.docx"
	_ = afero.WriteFile(ctx.fs, loc, []byte("PK\x03\x04fake-wide-docx"), 0o644)
	res := &models.Resource{
		Name:               "wide.docx",
		Location:           loc,
		Hash:               "officewidehash",
		ContentType:        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		OwnerId:            &owner.ID,
		ResourceCategoryId: ctx.DefaultResourceCategoryID,
	}
	if err := ctx.db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 600, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("first office request: %v", err)
	}
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 600, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second office request: %v", err)
	}
	if p1.Width != p2.Width || p1.Height != p2.Height {
		t.Fatalf("dims drifted between identical requests: %dx%d vs %dx%d", p1.Width, p1.Height, p2.Width, p2.Height)
	}
	if p1.ID != p2.ID {
		t.Fatalf("expected second identical office request to hit cache (ID=%d), got ID=%d", p1.ID, p2.ID)
	}

	var nonNullCount int64
	ctx.db.Model(&models.Preview{}).Where("resource_id = ? AND width > 0 AND height > 0", res.ID).Count(&nonNullCount)
	if nonNullCount != 1 {
		t.Fatalf("expected exactly 1 non-null preview row, got %d", nonNullCount)
	}
	if runs := ffmpegRuns(t, logPath); runs != 1 {
		t.Fatalf("expected soffice to run once, got %d", runs)
	}
}

// R1-18: Height-only thumbnail generation on an extreme-aspect video (e.g. 640x2)
// must clamp derived dimensions so JPEG encoding succeeds without huge allocation.
func TestThumbnail_ExtremeAspectVideoHeightOnlyBounded(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_extreme_video_aspect")
	owner := &models.Group{Name: "vid-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res := &models.Resource{
		Name:               "ribbon.mp4",
		Location:           "ribbon.mp4",
		Hash:               "ribbonhash",
		ContentType:        "video/mp4",
		OwnerId:            &owner.ID,
		ResourceCategoryId: ctx.DefaultResourceCategoryID,
	}
	if err := ctx.db.Create(res).Error; err != nil {
		t.Fatalf("create video resource: %v", err)
	}

	// Store a 640x2 canonical null frame directly (or via ffmpeg).
	nullFrame := &models.Preview{
		Data:        makeColorJPEG(t, 640, 2, color.RGBA{R: 100, G: 180, B: 220, A: 255}),
		Width:       0,
		Height:      0,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(nullFrame).Error; err != nil {
		t.Fatalf("create null frame: %v", err)
	}

	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("height-only thumb for 640x2 video failed: %v", err)
	}
	w, h := decodeJPEGOrFail(t, p1.Data)
	if w <= 0 || h <= 0 || w > maxDerivedThumbnailEdge || h > maxDerivedThumbnailEdge {
		t.Fatalf("decoded JPEG dims %dx%d out of safe bounds", w, h)
	}
	if int64(w)*int64(h) > maxDerivedThumbnailPixels {
		t.Fatalf("decoded JPEG pixel count %d exceeds cap", int64(w)*int64(h))
	}

	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second height-only request failed: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected cache hit (ID=%d), got ID=%d", p1.ID, p2.ID)
	}
}

// R1-19: Cold canonical misses read the (0,0) BLOB once (not twice); warm hits
// read the (0,0) BLOB zero times; custom replacement invalidates and re-reads once.
func TestThumbnail_CanonicalBlobReadCounts(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_canonical_blob_reads")
	res := addJPEGResource(t, ctx, 600, 400, "blob-reads")

	if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 600, 400, color.RGBA{B: 255, A: 255}))); err != nil {
		t.Fatalf("SetCustomThumbnail 1: %v", err)
	}
	var nullRow models.Preview
	if err := ctx.db.Where("resource_id = ? AND width = 0 AND height = 0", res.ID).First(&nullRow).Error; err != nil {
		t.Fatalf("load null row: %v", err)
	}

	var canonicalDataReads atomic.Int64
	var trackedNullID atomic.Uint64
	trackedNullID.Store(uint64(nullRow.ID))

	if err := ctx.db.Callback().Query().After("gorm:query").Register("test:count_canonical_blob_reads", func(db *gorm.DB) {
		if db.Statement == nil {
			return
		}
		sql := strings.ToLower(db.Statement.SQL.String())
		// Match only canonical (0,0) BLOB reads (`SELECT data FROM previews WHERE id = ?`),
		// not exact-size variant lookups (`WHERE resource_id = ? AND width = ? AND height = ?`).
		if !strings.Contains(sql, "previews") || !strings.Contains(sql, "data") || strings.Contains(sql, "width =") {
			return
		}
		targetID := uint(trackedNullID.Load())
		for _, v := range db.Statement.Vars {
			if id, ok := v.(uint); ok && id == targetID {
				canonicalDataReads.Add(1)
				return
			}
		}
	}); err != nil {
		t.Fatalf("register query callback: %v", err)
	}

	// (a) Cold canonical miss (LRU cleared): must read canonical BLOB exactly ONCE.
	ctx.nullPreviewDims.invalidateResource(res.ID)
	canonicalDataReads.Store(0)
	if _, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background()); err != nil {
		t.Fatalf("cold canonical miss: %v", err)
	}
	if got := canonicalDataReads.Load(); got != 1 {
		t.Fatalf("cold canonical miss read (0,0) data %d times, want 1", got)
	}

	// (b) Warm canonical hit: must read canonical BLOB ZERO times.
	canonicalDataReads.Store(0)
	if _, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background()); err != nil {
		t.Fatalf("warm canonical hit: %v", err)
	}
	if got := canonicalDataReads.Load(); got != 0 {
		t.Fatalf("warm canonical hit read (0,0) data %d times, want 0", got)
	}

	// (c) Custom replacement invalidates cache and re-reads new canonical BLOB once on cold miss.
	if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 400, 600, color.RGBA{G: 255, A: 255}))); err != nil {
		t.Fatalf("SetCustomThumbnail 2: %v", err)
	}
	var nullRow2 models.Preview
	if err := ctx.db.Where("resource_id = ? AND width = 0 AND height = 0", res.ID).First(&nullRow2).Error; err != nil {
		t.Fatalf("load null row 2: %v", err)
	}
	trackedNullID.Store(uint64(nullRow2.ID))
	ctx.nullPreviewDims.invalidateResource(res.ID)
	canonicalDataReads.Store(0)
	p3, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p3 == nil {
		t.Fatalf("after replacement: %v", err)
	}
	if p3.Width != 67 || p3.Height != 100 {
		t.Errorf("expected 67x100 after 2:3 replacement, got %dx%d", p3.Width, p3.Height)
	}
	if got := canonicalDataReads.Load(); got != 1 {
		t.Fatalf("after replacement cold miss read (0,0) data %d times, want 1", got)
	}
}

// R1-20: Larger-preview selection orders ascending (smallest sufficient first)
// and skips corrupt candidates before falling back to the original file.
func TestThumbnail_LargerPreviewSkipsCorruptAndSelectsSmallestValid(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_larger_preview_resilient")
	res := addJPEGResource(t, ctx, 1920, 1080, "resilient-larger")

	// Remove original file to prove we serve from a valid cached candidate.
	if err := ctx.fs.Remove(res.GetCleanLocation()); err != nil {
		t.Fatalf("remove original: %v", err)
	}

	blue := color.RGBA{B: 255, A: 255}
	red := color.RGBA{R: 255, A: 255}
	candidates := []*models.Preview{
		// Smallest eligible (320x180) is corrupt -> must be skipped.
		{Data: []byte("not-a-jpeg"), Width: 320, Height: 180, ContentType: "image/jpeg", ResourceId: &res.ID},
		// Next smallest valid (400x225, blue) -> must be selected!
		{Data: makeColorJPEG(t, 400, 225, blue), Width: 400, Height: 225, ContentType: "image/jpeg", ResourceId: &res.ID},
		// Larger valid (800x450, red) -> should not be needed since 400x225 already succeeded.
		{Data: makeColorJPEG(t, 800, 450, red), Width: 800, Height: 450, ContentType: "image/jpeg", ResourceId: &res.ID},
	}
	for _, c := range candidates {
		if err := ctx.db.Create(c).Error; err != nil {
			t.Fatalf("insert candidate %dx%d: %v", c.Width, c.Height, err)
		}
	}

	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 120, context.Background())
	if err != nil || p == nil {
		t.Fatalf("expected fallback to second valid candidate without reading original: %v", err)
	}
	if w, h := decodeJPEGOrFail(t, p.Data); w != 213 || h != 120 {
		t.Errorf("expected 213x120, got %dx%d", w, h)
	}
	if c := sampleCenterColor(t, p.Data); !colorClose(c, blue, 25) {
		t.Errorf("expected smallest valid candidate (blue), got center color %v", c)
	}
}

// R1-22: Verify ffmpeg arguments for both local-file and stdin paths include
// -v error, -threads 2, -an, -sn, -dn.
func TestVideoThumbnail_FFmpegArgsIncludeQuietThreadsAndSkipNonVideoStreams(t *testing.T) {
	ctx := newThumbnailTestContext(t, "thumb_ffmpeg_args")

	dir := t.TempDir()
	frameJPG := filepath.Join(dir, "frame.jpg")
	if err := os.WriteFile(frameJPG, makeColorJPEG(t, 640, 360, color.RGBA{R: 50, G: 180, B: 90, A: 255}), 0o644); err != nil {
		t.Fatalf("write frame jpg: %v", err)
	}
	argvLog := filepath.Join(dir, "ffmpeg-argv.log")
	shim := filepath.Join(dir, "ffmpeg")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
/bin/cat %q
`, argvLog, frameJPG)
	if err := os.WriteFile(shim, []byte(script), 0o755); err != nil {
		t.Fatalf("write ffmpeg shim: %v", err)
	}
	ctx.Config.FfmpegPath = shim
	ctx.Config.VideoThumbnailTimeout = 10 * time.Second
	ctx.Config.VideoThumbnailLockTimeout = 10 * time.Second

	// 1. Local file path (createThumbFromVideoFileAtTime).
	vidPath := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(vidPath, []byte("fake-mp4"), 0o644); err != nil {
		t.Fatalf("write clip.mp4: %v", err)
	}
	var out1 bytes.Buffer
	if err := ctx.createThumbFromVideoFileAtTime(context.Background(), vidPath, &out1, 1); err != nil {
		t.Fatalf("createThumbFromVideoFileAtTime: %v", err)
	}

	// 2. Stdin path (createThumbFromVideoAtGivenTime).
	var out2 bytes.Buffer
	if err := ctx.createThumbFromVideoAtGivenTime(context.Background(), strings.NewReader("fake-mp4"), &out2, 1); err != nil {
		t.Fatalf("createThumbFromVideoAtGivenTime: %v", err)
	}

	logged, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("read ffmpeg argv log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(logged)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 ffmpeg invocations, got %d (%q)", len(lines), string(logged))
	}
	for i, line := range lines {
		for _, want := range []string{"-v error", "-threads 2", "-an", "-sn", "-dn"} {
			if !strings.Contains(line, want) {
				t.Errorf("ffmpeg call %d missing %q; got %q", i+1, want, line)
			}
		}
	}
}

// R2-1: Scoped canonical-refresh retry must re-verify resource visibility before
// returning a cached variant, and poison repair must never delete rows of an
// out-of-subtree resource.
func TestThumbnail_R2_1_ScopedCanonicalRefreshAndPoisonRepairDenied(t *testing.T) {
	t.Run("CanonicalRefreshRetryDeniedAfterSubtreeMove", func(t *testing.T) {
		ctx := newThumbnailTestContextOnWALFile(t)

		inGroup := &models.Group{Name: "r2-in-subtree"}
		outGroup := &models.Group{Name: "r2-out-subtree"}
		if err := ctx.db.Create(inGroup).Error; err != nil {
			t.Fatalf("create inGroup: %v", err)
		}
		if err := ctx.db.Create(outGroup).Error; err != nil {
			t.Fatalf("create outGroup: %v", err)
		}

		res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 400, 300, color.RGBA{R: 220, A: 255})), "r2-move.jpg",
			makeCreator(inGroup.ID, "r2-move"))
		if err != nil {
			t.Fatalf("AddResource: %v", err)
		}

		// Upload custom thumbnail #1 (primes nullPreviewDims LRU so locked lookup
		// hits LRU without reading BLOB yet, then fetches BLOB by custom1.ID).
		if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 400, 300, color.RGBA{B: 255, A: 255}))); err != nil {
			t.Fatalf("SetCustomThumbnail 1: %v", err)
		}
		var custom1 models.Preview
		if err := ctx.db.Where("resource_id = ? AND width = 0 AND height = 0", res.ID).First(&custom1).Error; err != nil {
			t.Fatalf("find custom1: %v", err)
		}

		inGroupID := inGroup.ID
		scopedCtx := ctx.WithPrincipal(&auth.Principal{
			UserID:       99,
			Username:     "r2-guest",
			Role:         models.RoleGuest,
			ScopeGroupID: &inGroupID,
		})

		// Fire once right before the scoped caller reads custom1.ID's BLOB:
		// move resource outside the subtree, replace custom1 with custom2, and
		// cache custom2's 200x150 variant so the canonical-refresh retry finds
		// an existing cached variant.
		var triggered atomic.Bool
		var injectErr error
		if err := ctx.db.Callback().Query().Before("gorm:query").Register("test:r2_1_move_before_blob_read", func(db *gorm.DB) {
			if db.Statement == nil || triggered.Load() {
				return
			}
			// Match `SELECT data FROM previews WHERE id = custom1.ID` before SQL build.
			if _, ok := db.Statement.Dest.(*models.Preview); !ok {
				return
			}
			if len(db.Statement.Selects) != 1 || db.Statement.Selects[0] != "data" {
				return
			}
			if !triggered.CompareAndSwap(false, true) {
				return
			}

			// Use a fresh unscoped DB session to simulate an admin moving the
			// resource and replacing its canonical preview concurrently.
			adminDB := ctx.db.Session(&gorm.Session{NewDB: true})
			if err := adminDB.Where("resource_id = ?", res.ID).Delete(&models.Preview{}).Error; err != nil {
				injectErr = err
				return
			}
			custom2 := &models.Preview{
				Data:        makeColorJPEG(t, 400, 300, color.RGBA{G: 255, A: 255}),
				Width:       0,
				Height:      0,
				ContentType: "image/jpeg",
				ResourceId:  &res.ID,
			}
			if err := adminDB.Create(custom2).Error; err != nil {
				injectErr = err
				return
			}
			variant2 := &models.Preview{
				Data:        makeColorJPEG(t, 200, 150, color.RGBA{G: 255, A: 255}),
				Width:       200,
				Height:      150,
				ContentType: "image/jpeg",
				ResourceId:  &res.ID,
			}
			if err := adminDB.Create(variant2).Error; err != nil {
				injectErr = err
				return
			}
			if err := adminDB.Model(&models.Resource{}).Where("id = ?", res.ID).Update("owner_id", outGroup.ID).Error; err != nil {
				injectErr = err
				return
			}
		}); err != nil {
			t.Fatalf("register callback: %v", err)
		}

		p, err := scopedCtx.LoadOrCreateThumbnailForResource(res.ID, 0, 150, context.Background())
		if !triggered.Load() {
			t.Fatal("expected race hook to fire before BLOB read")
		}
		if injectErr != nil {
			t.Fatalf("race hook admin mutation failed: %v", injectErr)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) || p != nil {
			t.Fatalf("expected ErrRecordNotFound and nil preview on scoped canonical-refresh after move, got preview=%v err=%v", p, err)
		}
	})

	t.Run("PoisonRepairDoesNotDeleteOutOfSubtreePreview", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_1_poison_scoped")

		inGroup := &models.Group{Name: "r2-poison-in"}
		outGroup := &models.Group{Name: "r2-poison-out"}
		if err := ctx.db.Create(inGroup).Error; err != nil {
			t.Fatalf("create inGroup: %v", err)
		}
		if err := ctx.db.Create(outGroup).Error; err != nil {
			t.Fatalf("create outGroup: %v", err)
		}
		outRes, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 400, 300, color.RGBA{R: 200, A: 255})), "out-poison.jpg",
			makeCreator(outGroup.ID, "out-poison"))
		if err != nil {
			t.Fatalf("AddResource out: %v", err)
		}
		poisoned := &models.Preview{
			Data:        []byte("corrupt-canonical"),
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &outRes.ID,
		}
		if err := ctx.db.Create(poisoned).Error; err != nil {
			t.Fatalf("create poisoned preview: %v", err)
		}

		inGroupID := inGroup.ID
		scopedCtx := ctx.WithPrincipal(&auth.Principal{
			UserID:       100,
			Username:     "r2-poison-guest",
			Role:         models.RoleGuest,
			ScopeGroupID: &inGroupID,
		})

		gone := scopedCtx.discardPoisonedPreview(outRes.ID, poisoned.ID, context.Background())
		if !gone {
			t.Fatal("expected discardPoisonedPreview to report gone=true for out-of-subtree resource")
		}

		var count int64
		ctx.db.Model(&models.Preview{}).Where("id = ?", poisoned.ID).Count(&count)
		if count != 1 {
			t.Fatalf("poison repair deleted out-of-subtree preview row %d (count=%d, want 1)", poisoned.ID, count)
		}
	})
}

// R2-3: Clearing thumbnails while resizing from a larger cached preview must
// not resurrect the deleted preview; the caller falls back to the original.
func TestThumbnail_R2_3_ClearingThumbnailsDoesNotResurrectDeletedLargerPreview(t *testing.T) {
	t.Run("PublishRefusesWhenSourcePreviewDeleted", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_3_publish_source_gone")
		res := addJPEGResource(t, ctx, 1920, 1080, "r2-3-unit")

		larger := &models.Preview{
			Data:        makeColorJPEG(t, 533, 300, color.RGBA{R: 255, A: 255}),
			Width:       533,
			Height:      300,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(larger).Error; err != nil {
			t.Fatalf("create larger preview: %v", err)
		}
		snap := thumbnailSnapshot{
			resourceID:       res.ID,
			hash:             res.Hash,
			currentVersionID: cloneUintPtr(res.CurrentVersionID),
			sourcePreviewID:  larger.ID,
		}

		// Delete larger preview before publication (simulating ClearThumbnails).
		if err := ctx.db.Where("resource_id = ?", res.ID).Delete(&models.Preview{}).Error; err != nil {
			t.Fatalf("delete previews: %v", err)
		}

		derived := &models.Preview{
			Data:        makeColorJPEG(t, 213, 120, color.RGBA{R: 255, A: 255}),
			Width:       213,
			Height:      120,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		persisted, gone, err := ctx.publishPreviewIfCurrent(snap, derived, context.Background())
		if err != nil || persisted || gone {
			t.Fatalf("expected skipped publish (persisted=false, gone=false, err=nil), got persisted=%v gone=%v err=%v", persisted, gone, err)
		}
		var count int64
		ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
		if count != 0 {
			t.Fatalf("expected 0 previews persisted, got %d", count)
		}
	})

	t.Run("EndToEndFallbackToOriginalAfterClear", func(t *testing.T) {
		ctx := newThumbnailTestContextOnWALFile(t)
		owner := &models.Group{Name: "r2-3-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}
		blue := color.RGBA{B: 255, A: 255}
		red := color.RGBA{R: 255, A: 255}
		res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 1920, 1080, blue)), "blue-orig.jpg", makeCreator(owner.ID, "blue-orig"))
		if err != nil {
			t.Fatalf("AddResource: %v", err)
		}

		// Insert a stale RED 533x300 preview that tryGenerateFromLargerCachedPreview will pick.
		staleLarger := &models.Preview{
			Data:        makeColorJPEG(t, 533, 300, red),
			Width:       533,
			Height:      300,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(staleLarger).Error; err != nil {
			t.Fatalf("create staleLarger: %v", err)
		}

		// Right after tryGenerateFromLargerCachedPreview reads staleLarger's BLOB,
		// simulate a second handle clearing all thumbnails before publication.
		var cleared atomic.Bool
		var clearErr error
		if err := ctx.db.Callback().Query().After("gorm:query").Register("test:r2_3_clear_after_source_read", func(db *gorm.DB) {
			if db.Statement == nil || cleared.Load() || db.Statement.Table != "previews" {
				return
			}
			matchesID := false
			for _, v := range db.Statement.Vars {
				if id, ok := v.(uint); ok && id == staleLarger.ID {
					matchesID = true
					break
				}
			}
			if !matchesID {
				return
			}
			if !cleared.CompareAndSwap(false, true) {
				return
			}
			otherHandle := ctx.db.Session(&gorm.Session{NewDB: true})
			clearErr = otherHandle.Where("resource_id = ?", res.ID).Delete(&models.Preview{}).Error
		}); err != nil {
			t.Fatalf("register callback: %v", err)
		}

		p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 120, context.Background())
		if err != nil || p == nil {
			t.Fatalf("LoadOrCreateThumbnailForResource: preview=%v err=%v", p, err)
		}
		if !cleared.Load() {
			t.Fatal("expected clear hook to fire after reading larger preview BLOB")
		}
		if clearErr != nil {
			t.Fatalf("clear hook error: %v", clearErr)
		}
		if p.ID == 0 {
			t.Fatal("expected fresh fallback preview to be persisted (ID > 0)")
		}
		if w, h := decodeJPEGOrFail(t, p.Data); w != 213 || h != 120 {
			t.Fatalf("expected 213x120, got %dx%d", w, h)
		}
		// Must be BLUE (freshly regenerated from original), NOT RED (deleted larger preview).
		if c := sampleCenterColor(t, p.Data); !colorClose(c, blue, 25) {
			t.Fatalf("expected fresh BLUE preview from original, got %v (deleted RED preview was resurrected!)", c)
		}
		var rows []models.Preview
		ctx.db.Where("resource_id = ?", res.ID).Find(&rows)
		if len(rows) != 1 || rows[0].ID != p.ID {
			t.Fatalf("expected exactly 1 persisted fresh preview (ID=%d), got %d rows", p.ID, len(rows))
		}
	})
}

// R2-4: Converter timeouts must terminate stalled ffmpeg / soffice subprocesses
// promptly and release ThumbnailGenerationLock so SetCustomThumbnail and
// ClearThumbnails do not block.
func TestThumbnail_R2_4_ConverterTimeoutKillsSubprocessAndReleasesLock(t *testing.T) {
	t.Run("VideoFFmpegTimeoutReleasesLock", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_4_video_timeout")
		dir := t.TempDir()
		shim := filepath.Join(dir, "ffmpeg")
		// exec replaces the shell with sleep so killing the process terminates it immediately.
		if err := os.WriteFile(shim, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
			t.Fatalf("write ffmpeg shim: %v", err)
		}
		ctx.Config.FfmpegPath = shim
		ctx.Config.VideoThumbnailTimeout = 150 * time.Millisecond
		ctx.Config.VideoThumbnailLockTimeout = 1 * time.Second

		owner := &models.Group{Name: "r2-4-vid-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}
		_ = afero.WriteFile(ctx.fs, "stalled.mp4", []byte("fake-mp4-data"), 0o644)
		res := &models.Resource{
			Name:               "stalled.mp4",
			Location:           "stalled.mp4",
			Hash:               "stalledvidhash",
			ContentType:        "video/mp4",
			OwnerId:            &owner.ID,
			ResourceCategoryId: ctx.DefaultResourceCategoryID,
		}
		if err := ctx.db.Create(res).Error; err != nil {
			t.Fatalf("create video resource: %v", err)
		}

		start := time.Now()
		_, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected timeout error from stalled ffmpeg")
		}
		if !errors.Is(err, errTransientVideoThumbnail) {
			t.Errorf("expected errTransientVideoThumbnail, got %v", err)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("stalled ffmpeg did not terminate promptly: took %v", elapsed)
		}

		// ThumbnailGenerationLock must be released immediately so SetCustomThumbnail
		// and ClearThumbnails succeed without blocking.
		opCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := ctx.SetCustomThumbnail(opCtx, res.ID, bytes.NewReader(makeColorJPEG(t, 200, 150, color.RGBA{G: 255, A: 255}))); err != nil {
			t.Fatalf("SetCustomThumbnail blocked or failed after video timeout: %v", err)
		}
		if err := ctx.ClearThumbnails(opCtx, res.ID); err != nil {
			t.Fatalf("ClearThumbnails blocked or failed after video timeout: %v", err)
		}
	})

	t.Run("OfficeLibreOfficeTimeoutReleasesLock", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_4_office_timeout")
		origTimeout := officeDocumentThumbnailTimeout
		officeDocumentThumbnailTimeout = 150 * time.Millisecond
		t.Cleanup(func() { officeDocumentThumbnailTimeout = origTimeout })

		dir := t.TempDir()
		shim := filepath.Join(dir, "soffice")
		if err := os.WriteFile(shim, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
			t.Fatalf("write soffice shim: %v", err)
		}
		ctx.Config.LibreOfficePath = shim

		owner := &models.Group{Name: "r2-4-office-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}
		_ = afero.WriteFile(ctx.fs, "stalled.docx", []byte("PK\x03\x04stalled-docx"), 0o644)
		res := &models.Resource{
			Name:               "stalled.docx",
			Location:           "stalled.docx",
			Hash:               "stalleddochash",
			ContentType:        "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			OwnerId:            &owner.ID,
			ResourceCategoryId: ctx.DefaultResourceCategoryID,
		}
		if err := ctx.db.Create(res).Error; err != nil {
			t.Fatalf("create office resource: %v", err)
		}

		start := time.Now()
		_, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected timeout error from stalled soffice")
		}
		if elapsed > 3*time.Second {
			t.Fatalf("stalled soffice did not terminate promptly: took %v", elapsed)
		}

		opCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := ctx.SetCustomThumbnail(opCtx, res.ID, bytes.NewReader(makeColorJPEG(t, 200, 150, color.RGBA{B: 255, A: 255}))); err != nil {
			t.Fatalf("SetCustomThumbnail blocked or failed after office timeout: %v", err)
		}
		if err := ctx.ClearThumbnails(opCtx, res.ID); err != nil {
			t.Fatalf("ClearThumbnails blocked or failed after office timeout: %v", err)
		}
	})
}

// R2-6: Requesting a forced-aspect thumbnail (reqW > 0 && reqH > 0) through
// ImageMagick must never infer EXIF rotation or corrupt stored resource dims.
func TestThumbnail_R2_6_ForcedAspectImageMagickDoesNotCorruptStoredDims(t *testing.T) {
	ctx := newThumbnailTestContext(t, "r2_6_forced_aspect_no_corrupt")
	resetImageMagickConvertCache()
	t.Cleanup(resetImageMagickConvertCache)

	dir := t.TempDir()
	jpg200x400 := filepath.Join(dir, "forced_200x400.jpg")
	jpg100x50 := filepath.Join(dir, "width_100x50.jpg")
	if err := os.WriteFile(jpg200x400, makeColorJPEG(t, 200, 400, color.RGBA{R: 120, G: 180, B: 60, A: 255}), 0o644); err != nil {
		t.Fatalf("write forced jpg: %v", err)
	}
	if err := os.WriteFile(jpg100x50, makeColorJPEG(t, 100, 50, color.RGBA{R: 120, G: 180, B: 60, A: 255}), 0o644); err != nil {
		t.Fatalf("write width-only jpg: %v", err)
	}
	shim := fmt.Sprintf(`#!/bin/sh
/bin/cat > /dev/null
if [ "$1" = "identify" ]; then
  printf '400 200 TopLeft\n'
  exit 0
fi
case "$*" in
  *"-thumbnail 200x400!"*) /bin/cat %q ;;
  *"-thumbnail 100x8192"*) /bin/cat %q ;;
  *) exit 1 ;;
esac
`, jpg200x400, jpg100x50)
	if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
		t.Fatalf("write magick shim: %v", err)
	}
	t.Setenv("PATH", dir)

	owner := &models.Group{Name: "r2-6-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(newBytesFile([]byte("not-native-unrotated-400x200-avif")), "unrotated.avif", makeCreator(owner.ID, "unrotated"))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	if err := ctx.db.Model(res).Updates(map[string]any{
		"content_type": "image/avif",
		"width":        400,
		"height":       200,
	}).Error; err != nil {
		t.Fatalf("update resource: %v", err)
	}

	// Forced 200x400 request on an unrotated 400x200 resource.
	pForced, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 400, context.Background())
	if err != nil || pForced == nil {
		t.Fatalf("forced 200x400 request failed: %v", err)
	}
	if pForced.Width != 200 || pForced.Height != 400 {
		t.Fatalf("expected forced 200x400, got %dx%d", pForced.Width, pForced.Height)
	}

	// Stored resource dimensions MUST remain 400x200 (not corrupted to 200x400).
	var reloaded models.Resource
	if err := ctx.db.First(&reloaded, res.ID).Error; err != nil {
		t.Fatalf("reload resource: %v", err)
	}
	if reloaded.Width != 400 || reloaded.Height != 200 {
		t.Fatalf("stored resource dims corrupted! got %dx%d, want 400x200", reloaded.Width, reloaded.Height)
	}

	// Subsequent width-only 100 request MUST return 100x50.
	pWidth, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 100, 0, context.Background())
	if err != nil || pWidth == nil {
		t.Fatalf("width-only 100 request failed: %v", err)
	}
	if pWidth.Width != 100 || pWidth.Height != 50 {
		t.Fatalf("expected 100x50, got %dx%d", pWidth.Width, pWidth.Height)
	}
}

// R2-7: Direct SVG rasterization must scale stroke widths, dashes, and dash
// offsets for uniform scaling, and fall back to uniform rasterization + resize
// for non-uniform forced aspect ratios.
func TestSVGThumbnail_R2_7_StrokeWidthDashAndNonUniformScaling(t *testing.T) {
	ctx := newThumbnailTestContext(t, "r2_7_svg_strokes")

	isReddish := func(c color.Color) bool {
		r, g, b, _ := c.RGBA()
		return (r >> 8) > 180 && (g >> 8) < 120 && (b >> 8) < 120
	}

	t.Run("UniformScaleStrokeWidth", func(t *testing.T) {
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 1000"><line x1="0" y1="500" x2="1000" y2="500" stroke="#ff0000" stroke-width="20"/></svg>`
		img, alreadySized, err := ctx.decodeSVGForTarget(strings.NewReader(svg), 100, 100)
		if err != nil {
			t.Fatalf("decodeSVGForTarget: %v", err)
		}
		if !alreadySized {
			t.Fatal("expected alreadySized=true for uniform 100x100 scale")
		}
		redCount := 0
		for y := 0; y < 100; y++ {
			if isReddish(img.At(50, y)) {
				redCount++
			}
		}
		if redCount < 1 || redCount > 4 {
			t.Fatalf("expected ~2 red pixels vertically at x=50 (range 1..4), got %d (unscaled stroke would be ~20)", redCount)
		}
	})

	t.Run("UniformScaleDashedPath", func(t *testing.T) {
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 1000"><line x1="0" y1="500" x2="1000" y2="500" stroke="#ff0000" stroke-width="20" stroke-dasharray="100,100"/></svg>`
		img, alreadySized, err := ctx.decodeSVGForTarget(strings.NewReader(svg), 100, 100)
		if err != nil {
			t.Fatalf("decodeSVGForTarget dashed: %v", err)
		}
		if !alreadySized {
			t.Fatal("expected alreadySized=true for uniform dashed 100x100 scale")
		}
		// Count transitions between red dash and white gap across y=50.
		transitions := 0
		prevRed := isReddish(img.At(0, 50))
		redPixels := 0
		for x := 0; x < 100; x++ {
			curRed := isReddish(img.At(x, 50))
			if curRed {
				redPixels++
			}
			if curRed != prevRed {
				transitions++
				prevRed = curRed
			}
		}
		// 100,100 scaled by 0.1 = 10px red, 10px white -> 5 dashes & 5 gaps (~9 transitions, ~50 red px).
		if transitions < 6 || redPixels < 30 || redPixels > 70 {
			t.Fatalf("expected ~5 dashes across 100px (transitions>=6, redPixels 30..70), got transitions=%d redPixels=%d", transitions, redPixels)
		}
	})

	t.Run("NonUniformForcedAspectStrokedSVG", func(t *testing.T) {
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 1000">` +
			`<line x1="0" y1="500" x2="1000" y2="500" stroke="#ff0000" stroke-width="20"/>` +
			`<line x1="500" y1="0" x2="500" y2="1000" stroke="#0000ff" stroke-width="20"/>` +
			`</svg>`
		_, alreadySized, err := ctx.decodeSVGForTarget(strings.NewReader(svg), 200, 100)
		if err != nil {
			t.Fatalf("decodeSVGForTarget non-uniform: %v", err)
		}
		if alreadySized {
			t.Fatal("expected alreadySized=false for forced non-uniform 200x100 SVG")
		}

		loc := "stroked-nonuniform.svg"
		_ = afero.WriteFile(ctx.fs, loc, []byte(svg), 0o644)
		jpgBytes, _, _, err := ctx.generateSVGThumbnailFromFileWithMeta(ctx.fs, loc, 200, 100, context.Background())
		if err != nil {
			t.Fatalf("generateSVGThumbnailFromFileWithMeta: %v", err)
		}
		img, _, err := image.Decode(bytes.NewReader(jpgBytes))
		if err != nil {
			t.Fatalf("decode svg jpeg: %v", err)
		}
		if img.Bounds().Dx() != 200 || img.Bounds().Dy() != 100 {
			t.Fatalf("expected 200x100 output, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
		}
		// Horizontal red stroke (20 units in 1000 -> 100px tall) should be ~2px tall at x=40.
		// Check hue dominance to accommodate JPEG 4:2:0 chroma subsampling on white.
		horizRed := 0
		for y := 0; y < 100; y++ {
			r, g, b, _ := img.At(40, y).RGBA()
			ri, gi, bi := int(r>>8), int(g>>8), int(b>>8)
			if ri > gi+30 && ri > bi+30 {
				horizRed++
			}
		}
		if horizRed < 1 || horizRed > 4 {
			t.Fatalf("expected horizontal stroke ~2px tall (1..4), got %d", horizRed)
		}
		// Vertical blue stroke (20 units in 1000 -> 200px wide) should be ~4px wide at y=20.
		vertBlue := 0
		for x := 0; x < 200; x++ {
			r, g, b, _ := img.At(x, 20).RGBA()
			ri, gi, bi := int(r>>8), int(g>>8), int(b>>8)
			if bi > ri+30 && bi > gi+30 {
				vertBlue++
			}
		}
		if vertBlue < 2 || vertBlue > 7 {
			t.Fatalf("expected vertical stroke ~4px wide (2..7), got %d", vertBlue)
		}
	})
}

// R2-8 & R2-9: Oversized canonical rows and truncated canonical JPEGs (whose
// headers pass DecodeConfig) must be classified as poisoned, repaired under the
// resource lock, and regenerated + cached from the original file.
func TestThumbnail_R2_8_And_R2_9_OversizedAndTruncatedCanonicalRepairedAndCached(t *testing.T) {
	t.Run("R2_8_OversizedCanonicalHeaderRepairedAndCached", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_8_oversized_canonical_repair")
		res := addJPEGResource(t, ctx, 400, 300, "r2-8-src")

		oversizedNull := &models.Preview{
			Data:        buildHeaderOnlyPNG(20000, 20000),
			Width:       0,
			Height:      0,
			ContentType: "image/png",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(oversizedNull).Error; err != nil {
			t.Fatalf("insert oversized canonical: %v", err)
		}

		p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
		if err != nil || p1 == nil {
			t.Fatalf("first request failed: %v", err)
		}
		if p1.ID == 0 {
			t.Fatal("expected regenerated preview to be persisted (ID > 0)")
		}
		if p1.Width != 200 || p1.Height != 150 {
			t.Fatalf("expected 200x150, got %dx%d", p1.Width, p1.Height)
		}

		var poisonedCount int64
		ctx.db.Model(&models.Preview{}).Where("id = ?", oversizedNull.ID).Count(&poisonedCount)
		if poisonedCount != 0 {
			t.Fatalf("expected oversized canonical row %d to be deleted, found %d", oversizedNull.ID, poisonedCount)
		}

		p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
		if err != nil || p2 == nil {
			t.Fatalf("second request failed: %v", err)
		}
		if p2.ID != p1.ID {
			t.Fatalf("expected cache hit on second request (ID=%d), got ID=%d", p1.ID, p2.ID)
		}
	})

	t.Run("R2_9_TruncatedCanonicalJPEGRepairedAndCached", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_9_truncated_canonical_repair")
		green := color.RGBA{G: 220, A: 255}
		owner := &models.Group{Name: "r2-9-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}
		res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 400, 300, green)), "r2-9.jpg", makeCreator(owner.ID, "r2-9"))
		if err != nil {
			t.Fatalf("AddResource: %v", err)
		}

		// Build a valid JPEG then cut it right after the SOS (0xFF 0xDA) marker
		// so image.DecodeConfig passes (400x300) while image.Decode fails with EOF.
		fullJPEG := makeColorJPEG(t, 400, 300, color.RGBA{R: 255, A: 255})
		sosIdx := bytes.Index(fullJPEG, []byte{0xFF, 0xDA})
		if sosIdx < 0 || sosIdx+20 >= len(fullJPEG) {
			t.Fatalf("could not locate SOS marker in JPEG (len=%d, sosIdx=%d)", len(fullJPEG), sosIdx)
		}
		truncatedJPEG := fullJPEG[:sosIdx+18]
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(truncatedJPEG)); err != nil || cfg.Width != 400 || cfg.Height != 300 {
			t.Fatalf("test fixture sanity: DecodeConfig should pass on truncated JPEG, got %dx%d err=%v", cfg.Width, cfg.Height, err)
		}
		if _, _, err := image.Decode(bytes.NewReader(truncatedJPEG)); err == nil {
			t.Fatal("test fixture sanity: image.Decode must fail on truncated JPEG")
		}

		truncNull := &models.Preview{
			Data:        truncatedJPEG,
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(truncNull).Error; err != nil {
			t.Fatalf("insert truncated canonical: %v", err)
		}

		p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
		if err != nil || p1 == nil {
			t.Fatalf("first request should repair truncated canonical and regenerate from original: %v", err)
		}
		if p1.ID == 0 {
			t.Fatal("expected regenerated preview to be persisted (ID > 0)")
		}
		if p1.Width != 200 || p1.Height != 150 {
			t.Fatalf("expected 200x150, got %dx%d", p1.Width, p1.Height)
		}
		if c := sampleCenterColor(t, p1.Data); !colorClose(c, green, 25) {
			t.Fatalf("expected regenerated green original, got %v", c)
		}

		var truncCount int64
		ctx.db.Model(&models.Preview{}).Where("id = ?", truncNull.ID).Count(&truncCount)
		if truncCount != 0 {
			t.Fatalf("expected truncated canonical row %d to be deleted, found %d", truncNull.ID, truncCount)
		}

		p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
		if err != nil || p2 == nil {
			t.Fatalf("second request failed: %v", err)
		}
		if p2.ID != p1.ID {
			t.Fatalf("expected cache hit on second request (ID=%d), got ID=%d", p1.ID, p2.ID)
		}
	})
}

// R2-10: An image with unknown dimensions (0x0) must not match a legacy
// zero-axis preview row (0, H) in the locked double-check.
func TestThumbnail_R2_10_UnknownDimsIgnoresLegacyZeroAxisRow(t *testing.T) {
	ctx := newThumbnailTestContext(t, "r2_10_ignore_legacy_zero_axis")
	owner := &models.Group{Name: "r2-10-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 300, 150, color.RGBA{R: 40, G: 160, B: 220, A: 255})),
		"wide300x150.jpg", makeCreator(owner.ID, "wide300x150"))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	if err := ctx.db.Model(res).Updates(map[string]any{"width": 0, "height": 0}).Error; err != nil {
		t.Fatalf("clear dims: %v", err)
	}

	// Insert legacy (0, 100) square preview row that must be ignored.
	legacy := &models.Preview{
		Data:        makeColorJPEG(t, 100, 100, color.RGBA{R: 255, A: 255}),
		Width:       0,
		Height:      100,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(legacy).Error; err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("request (0,100) failed: %v", err)
	}
	if p1.ID == legacy.ID {
		t.Fatal("returned legacy (0, 100) zero-axis row instead of generating 200x100!")
	}
	if p1.Width != 200 || p1.Height != 100 {
		t.Fatalf("expected 200x100, got %dx%d", p1.Width, p1.Height)
	}

	var refreshed models.Resource
	if err := ctx.db.First(&refreshed, res.ID).Error; err != nil {
		t.Fatalf("reload resource: %v", err)
	}
	if refreshed.Width != 300 || refreshed.Height != 150 {
		t.Fatalf("expected backfilled dims 300x150, got %dx%d", refreshed.Width, refreshed.Height)
	}

	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second request failed: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected cache hit (ID=%d), got ID=%d", p1.ID, p2.ID)
	}
}

// R2-11: ViewBox-less SVGs and fractional/huge-viewBox SVGs must persist
// effective source dimensions so subsequent requests hit the cache.
func TestSVGThumbnail_R2_11_NoViewBoxAndFractionalViewBoxCacheHit(t *testing.T) {
	cases := []struct {
		name         string
		svg          string
		wantW, wantH uint
	}{
		{
			name:  "NoViewBox",
			svg:   `<svg xmlns="http://www.w3.org/2000/svg"><rect x="0" y="0" width="800" height="600" fill="#228844"/></svg>`,
			wantW: 400,
			wantH: 300,
		},
		{
			name:  "FractionalViewBox",
			svg:   `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 0.5 0.25"><rect x="0" y="0" width="0.5" height="0.25" fill="#cc4422"/></svg>`,
			wantW: 600,
			wantH: 300,
		},
		{
			name:  "HugeViewBox",
			svg:   `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 2000000 1000000"><rect x="0" y="0" width="2000000" height="1000000" fill="#4466cc"/></svg>`,
			wantW: 600,
			wantH: 300,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newThumbnailTestContext(t, "r2_11_"+tc.name)
			owner := &models.Group{Name: "r2-11-owner"}
			if err := ctx.db.Create(owner).Error; err != nil {
				t.Fatalf("create owner: %v", err)
			}
			res, err := ctx.AddResource(newBytesFile([]byte(tc.svg)), tc.name+".svg", makeCreator(owner.ID, tc.name))
			if err != nil {
				t.Fatalf("AddResource svg: %v", err)
			}
			// Clear dims to mirror SVGs added without intrinsic parsed dimensions.
			if err := ctx.db.Model(res).Updates(map[string]any{"width": 0, "height": 0}).Error; err != nil {
				t.Fatalf("clear dims: %v", err)
			}

			p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
			if err != nil || p1 == nil {
				t.Fatalf("first request: %v", err)
			}
			if p1.Width != tc.wantW || p1.Height != tc.wantH {
				t.Fatalf("first dims = %dx%d, want %dx%d", p1.Width, p1.Height, tc.wantW, tc.wantH)
			}

			p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 300, context.Background())
			if err != nil || p2 == nil {
				t.Fatalf("second request: %v", err)
			}
			if p2.ID != p1.ID {
				t.Fatalf("expected cache hit (same Preview ID %d), got %d", p1.ID, p2.ID)
			}
			var count int64
			ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&count)
			if count != 1 {
				t.Fatalf("expected 1 preview row, got %d", count)
			}
		})
	}
}

// R2-12, R2-16, R2-18: ImageMagick derived-axis geometry bounds, half-pixel
// rounding parity (131x120 @ h=300 -> 328x300), and ImageMagick JPEG quality.
func TestThumbnail_R2_12_R2_16_R2_18_ImageMagickGeometryRoundingAndQuality(t *testing.T) {
	t.Run("R2_12_ImageMagickBoundedDerivedGeometry", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_12_magick_bounds")
		resetImageMagickConvertCache()
		t.Cleanup(resetImageMagickConvertCache)

		dir := t.TempDir()
		outWide := filepath.Join(dir, "8192x82.jpg")
		if err := os.WriteFile(outWide, makeColorJPEG(t, 8192, 82, color.RGBA{R: 80, G: 160, B: 200, A: 255}), 0o644); err != nil {
			t.Fatalf("write wide jpg: %v", err)
		}
		argvLog := filepath.Join(dir, "argv.log")
		shim := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
/bin/cat > /dev/null
if [ "$1" = "identify" ]; then
  printf '1000 10 TopLeft\n'
  exit 0
fi
/bin/cat %q
`, argvLog, outWide)
		if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
			t.Fatalf("write magick shim: %v", err)
		}
		t.Setenv("PATH", dir)

		owner := &models.Group{Name: "r2-12-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}
		res, err := ctx.AddResource(newBytesFile([]byte("extreme-1000x10-avif")), "ribbon.avif", makeCreator(owner.ID, "ribbon"))
		if err != nil {
			t.Fatalf("AddResource: %v", err)
		}
		if err := ctx.db.Model(res).Updates(map[string]any{"content_type": "image/avif", "width": 1000, "height": 10}).Error; err != nil {
			t.Fatalf("update resource: %v", err)
		}

		p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
		if err != nil || p == nil {
			t.Fatalf("extreme-aspect magick thumb failed: %v", err)
		}
		if p.Width != 8192 || p.Height != 82 {
			t.Fatalf("expected 8192x82, got %dx%d", p.Width, p.Height)
		}
		logged, _ := os.ReadFile(argvLog)
		if !strings.Contains(string(logged), "-thumbnail 8192x100 ") {
			t.Fatalf("expected bounded height-only geometry '-thumbnail 8192x100 ', got %q", string(logged))
		}
	})

	t.Run("R2_16_HalfPixelRoundingConsistency_131x120_At_Height300", func(t *testing.T) {
		// Exact math: 300 * 131 / 120 = 327.5 -> half-up = 328.
		w, h := computeDerivedTargetDims(131, 120, 0, 300)
		if w != 328 || h != 300 {
			t.Fatalf("computeDerivedTargetDims(131,120,0,300) = %dx%d, want 328x300", w, h)
		}

		ctx := newThumbnailTestContext(t, "r2_16_rounding")
		owner := &models.Group{Name: "r2-16-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}

		// Native JPEG path.
		jpgRes, err := ctx.AddResource(newBytesFile(makeColorJPEG(t, 131, 120, color.RGBA{R: 100, G: 150, B: 200, A: 255})),
			"r2-16.jpg", makeCreator(owner.ID, "r2-16-jpg"))
		if err != nil {
			t.Fatalf("AddResource jpg: %v", err)
		}
		pJPG, err := ctx.LoadOrCreateThumbnailForResource(jpgRes.ID, 0, 300, context.Background())
		if err != nil || pJPG == nil {
			t.Fatalf("native jpg thumb: %v", err)
		}
		if pJPG.Width != 328 || pJPG.Height != 300 {
			t.Fatalf("native jpg = %dx%d, want 328x300", pJPG.Width, pJPG.Height)
		}

		// SVG path.
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 131 120"><rect width="131" height="120" fill="#336699"/></svg>`
		svgRes, err := ctx.AddResource(newBytesFile([]byte(svg)), "r2-16.svg", makeCreator(owner.ID, "r2-16-svg"))
		if err != nil {
			t.Fatalf("AddResource svg: %v", err)
		}
		pSVG, err := ctx.LoadOrCreateThumbnailForResource(svgRes.ID, 0, 300, context.Background())
		if err != nil || pSVG == nil {
			t.Fatalf("svg thumb: %v", err)
		}
		if pSVG.Width != 328 || pSVG.Height != 300 {
			t.Fatalf("svg = %dx%d, want 328x300", pSVG.Width, pSVG.Height)
		}

		// ImageMagick fallback path: cache lookup target matches ImageMagick's 328x300 output.
		resetImageMagickConvertCache()
		t.Cleanup(resetImageMagickConvertCache)
		dir := t.TempDir()
		out328 := filepath.Join(dir, "328x300.jpg")
		if err := os.WriteFile(out328, makeColorJPEG(t, 328, 300, color.RGBA{R: 100, G: 150, B: 200, A: 255}), 0o644); err != nil {
			t.Fatalf("write 328x300 jpg: %v", err)
		}
		shim := fmt.Sprintf("#!/bin/sh\n/bin/cat > /dev/null\n/bin/cat %q\n", out328)
		if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
			t.Fatalf("write magick shim: %v", err)
		}
		t.Setenv("PATH", dir)

		avifRes, err := ctx.AddResource(newBytesFile([]byte("avif-131x120")), "r2-16.avif", makeCreator(owner.ID, "r2-16-avif"))
		if err != nil {
			t.Fatalf("AddResource avif: %v", err)
		}
		if err := ctx.db.Model(avifRes).Updates(map[string]any{"content_type": "image/avif", "width": 131, "height": 120}).Error; err != nil {
			t.Fatalf("update avif: %v", err)
		}
		p1, err := ctx.LoadOrCreateThumbnailForResource(avifRes.ID, 0, 300, context.Background())
		if err != nil || p1 == nil {
			t.Fatalf("avif thumb 1: %v", err)
		}
		p2, err := ctx.LoadOrCreateThumbnailForResource(avifRes.ID, 0, 300, context.Background())
		if err != nil || p2 == nil {
			t.Fatalf("avif thumb 2: %v", err)
		}
		if p2.ID != p1.ID {
			t.Fatalf("expected ImageMagick 328x300 cache hit on 2nd request (ID=%d), got ID=%d", p1.ID, p2.ID)
		}
	})

	t.Run("R2_18_ImageMagickQualityTiers", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_18_magick_quality")
		resetImageMagickConvertCache()
		t.Cleanup(resetImageMagickConvertCache)

		dir := t.TempDir()
		outJPG := filepath.Join(dir, "out.jpg")
		if err := os.WriteFile(outJPG, makeColorJPEG(t, 600, 300, color.RGBA{R: 100, G: 100, B: 100, A: 255}), 0o644); err != nil {
			t.Fatalf("write out jpg: %v", err)
		}
		argvLog := filepath.Join(dir, "argv.log")
		// Shim fails identify so unresolved dimensionless fallback is exercised,
		// and emits outJPG for conversions.
		shim := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
/bin/cat > /dev/null
if [ "$1" = "identify" ]; then
  exit 1
fi
/bin/cat %q
`, argvLog, outJPG)
		if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(shim), 0o755); err != nil {
			t.Fatalf("write magick shim: %v", err)
		}
		t.Setenv("PATH", dir)

		owner := &models.Group{Name: "r2-18-owner"}
		if err := ctx.db.Create(owner).Error; err != nil {
			t.Fatalf("create owner: %v", err)
		}

		// 1. Unresolved dimensionless (0,0) -> quality 85 (NOT 70).
		if _, err := ctx.generateThumbnailWithImageMagick(context.Background(), strings.NewReader("avif"), "image/avif", 0, 0); err != nil {
			t.Fatalf("dimensionless magick: %v", err)
		}
		logged, _ := os.ReadFile(argvLog)
		if !strings.Contains(string(logged), "-quality 85 ") {
			t.Fatalf("expected dimensionless (0,0) to use '-quality 85 ', got %q", string(logged))
		}

		// 2. Panoramic 2000x100 requested at height=100 -> resolved 2000x100 -> quality 85 (NOT 70).
		_ = os.WriteFile(argvLog, nil, 0o644)
		panoRes, err := ctx.AddResource(newBytesFile([]byte("pano-2000x100-avif")), "pano.avif", makeCreator(owner.ID, "pano"))
		if err != nil {
			t.Fatalf("AddResource pano: %v", err)
		}
		if err := ctx.db.Model(panoRes).Updates(map[string]any{"content_type": "image/avif", "width": 2000, "height": 100}).Error; err != nil {
			t.Fatalf("update pano: %v", err)
		}
		if _, err := ctx.LoadOrCreateThumbnailForResource(panoRes.ID, 0, 100, context.Background()); err != nil {
			t.Fatalf("panoramic magick thumb: %v", err)
		}
		logged, _ = os.ReadFile(argvLog)
		if !strings.Contains(string(logged), "-quality 85 ") {
			t.Fatalf("expected panoramic 2000x100 @ h=100 to use '-quality 85 ', got %q", string(logged))
		}
	})
}

// R2-15: Preview byte limit must be enforced in SQL BEFORE reading BLOB data,
// and concurrent cold canonical lookups must read the canonical BLOB only once.
func TestThumbnail_R2_15_ByteLimitCheckedInSQLAndConcurrentColdReadsOnce(t *testing.T) {
	t.Run("OversizedBlobNeverSelected", func(t *testing.T) {
		ctx := newThumbnailTestContext(t, "r2_15_sql_byte_limit")
		origMax := maxPreviewDecodeBytes
		maxPreviewDecodeBytes = 500
		t.Cleanup(func() { maxPreviewDecodeBytes = origMax })

		res := addJPEGResource(t, ctx, 400, 300, "r2-15-limit")

		// Insert an oversized canonical (0,0) row (1000 bytes > 500) AND an
		// oversized larger preview row (1000 bytes > 500).
		oversizedNull := &models.Preview{
			Data:        bytes.Repeat([]byte("A"), 1000),
			Width:       0,
			Height:      0,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(oversizedNull).Error; err != nil {
			t.Fatalf("insert oversized canonical: %v", err)
		}
		oversizedLarger := &models.Preview{
			Data:        bytes.Repeat([]byte("B"), 1000),
			Width:       320,
			Height:      240,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(oversizedLarger).Error; err != nil {
			t.Fatalf("insert oversized larger: %v", err)
		}

		var oversizedDataReads atomic.Int64
		if err := ctx.db.Callback().Query().After("gorm:query").Register("test:r2_15_count_oversized_data", func(db *gorm.DB) {
			if db.Statement == nil {
				return
			}
			sql := strings.ToLower(db.Statement.SQL.String())
			if !strings.Contains(sql, "previews") || strings.Contains(sql, "length(data)") || strings.Contains(sql, "width =") {
				return
			}
			if !strings.Contains(sql, "data") {
				return
			}
			for _, v := range db.Statement.Vars {
				if id, ok := v.(uint); ok && (id == oversizedNull.ID || id == oversizedLarger.ID) {
					oversizedDataReads.Add(1)
					return
				}
			}
		}); err != nil {
			t.Fatalf("register callback: %v", err)
		}

		p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
		if err != nil || p == nil {
			t.Fatalf("expected fallback to original: %v", err)
		}
		if got := oversizedDataReads.Load(); got != 0 {
			t.Fatalf("expected ZERO SELECT data queries for oversized preview rows, got %d", got)
		}
		if p.ID == 0 {
			t.Fatal("expected regenerated preview to be persisted after oversized canonical repair")
		}
	})

	t.Run("ConcurrentColdCanonicalReadsBlobOnce", func(t *testing.T) {
		ctx := newThumbnailTestContextOnWALFile(t)
		res := addJPEGResource(t, ctx, 600, 400, "r2-15-cold-stampede")

		if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(makeColorJPEG(t, 600, 400, color.RGBA{B: 255, A: 255}))); err != nil {
			t.Fatalf("SetCustomThumbnail: %v", err)
		}
		var nullRow models.Preview
		if err := ctx.db.Where("resource_id = ? AND width = 0 AND height = 0", res.ID).First(&nullRow).Error; err != nil {
			t.Fatalf("load nullRow: %v", err)
		}

		var canonicalDataReads atomic.Int64
		if err := ctx.db.Callback().Query().After("gorm:query").Register("test:r2_15_count_cold_reads", func(db *gorm.DB) {
			if db.Statement == nil {
				return
			}
			sql := strings.ToLower(db.Statement.SQL.String())
			if !strings.Contains(sql, "previews") || strings.Contains(sql, "length(data)") || strings.Contains(sql, "width =") {
				return
			}
			if !strings.Contains(sql, "data") {
				return
			}
			for _, v := range db.Statement.Vars {
				if id, ok := v.(uint); ok && id == nullRow.ID {
					canonicalDataReads.Add(1)
					return
				}
			}
		}); err != nil {
			t.Fatalf("register callback: %v", err)
		}

		// Clear LRU so all 10 concurrent goroutines see a cold canonical row.
		ctx.nullPreviewDims.invalidateResource(res.ID)
		canonicalDataReads.Store(0)

		const workers = 10
		var wg sync.WaitGroup
		startCh := make(chan struct{})
		previews := make([]*models.Preview, workers)
		errs := make([]error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-startCh
				previews[idx], errs[idx] = ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 100, context.Background())
			}(i)
		}
		close(startCh)
		wg.Wait()

		for i := 0; i < workers; i++ {
			if errs[i] != nil || previews[i] == nil {
				t.Fatalf("worker %d failed: preview=%v err=%v", i, previews[i], errs[i])
			}
			if previews[i].ID != previews[0].ID {
				t.Errorf("worker %d got preview ID %d, want %d", i, previews[i].ID, previews[0].ID)
			}
		}
		if got := canonicalDataReads.Load(); got != 1 {
			t.Fatalf("expected 10 concurrent cold canonical requests to read BLOB exactly ONCE, got %d reads", got)
		}
	})
}

// R2-19: Larger-preview selection must paginate past >32 (and >pageSize)
// ineligible aspect-mismatched rows to find a valid larger cached source.
func TestThumbnail_R2_19_LargerPreviewSelectionPaginatesPastIneligibleRows(t *testing.T) {
	ctx := newThumbnailTestContext(t, "r2_19_larger_paginate")
	res := addJPEGResource(t, ctx, 1920, 1080, "r2-19-paginate")

	// Insert 70 ineligible forced-square previews (250x250..319x319, all smaller
	// in width than 533 so they sort ahead of 533x300 and exceed both the old
	// LIMIT 32 and the 64-row page size).
	sqBytes := makeColorJPEG(t, 250, 250, color.RGBA{R: 255, A: 255})
	for i := 0; i < 70; i++ {
		dim := uint(250 + i)
		sq := &models.Preview{
			Data:        sqBytes,
			Width:       dim,
			Height:      dim,
			ContentType: "image/jpeg",
			ResourceId:  &res.ID,
		}
		if err := ctx.db.Create(sq).Error; err != nil {
			t.Fatalf("insert square %dx%d: %v", dim, dim, err)
		}
	}

	green := color.RGBA{G: 230, A: 255}
	validLarger := &models.Preview{
		Data:        makeColorJPEG(t, 533, 300, green),
		Width:       533,
		Height:      300,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(validLarger).Error; err != nil {
		t.Fatalf("insert valid 533x300 preview: %v", err)
	}

	// Remove original file to prove 533x300 was found and reused across pages.
	if err := ctx.fs.Remove(res.GetCleanLocation()); err != nil {
		t.Fatalf("remove original: %v", err)
	}

	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 0, 120, context.Background())
	if err != nil || p == nil {
		t.Fatalf("expected pagination past 70 squares to find and reuse 533x300: %v", err)
	}
	if w, h := decodeJPEGOrFail(t, p.Data); w != 213 || h != 120 {
		t.Fatalf("expected 213x120, got %dx%d", w, h)
	}
	if c := sampleCenterColor(t, p.Data); !colorClose(c, green, 25) {
		t.Fatalf("expected green reused preview, got %v", c)
	}
}

// R3-1: Verify pixel-level equivalence of resizeForThumbnail (both >=4x
// box+Lanczos, <4x direct Lanczos, horizontal-only, and vertical-only) against
// imaging.Resize(..., imaging.Lanczos) on SubImage-derived images with non-zero
// even and odd positive origins across YCbCr (444/422/420/440), RGBA, and NRGBA.
func TestResizeForThumbnail_R3_1_SubImagePixelEquivalence(t *testing.T) {
	const fullW, fullH = 640, 480

	borderColor := color.NRGBA{R: 200, G: 20, B: 200, A: 255} // magenta outside sub-image
	quadTL := color.NRGBA{R: 220, G: 30, B: 30, A: 255}       // red
	quadTR := color.NRGBA{R: 30, G: 200, B: 30, A: 255}       // green
	quadBL := color.NRGBA{R: 30, G: 40, B: 220, A: 255}       // blue
	quadBR := color.NRGBA{R: 230, G: 220, B: 30, A: 255}      // yellow

	pixelColorForRect := func(sub image.Rectangle, x, y int, semiAlpha bool) color.NRGBA {
		if x < sub.Min.X || x >= sub.Max.X || y < sub.Min.Y || y >= sub.Max.Y {
			c := borderColor
			if semiAlpha {
				c.A = 200
			}
			return c
		}
		midX := sub.Min.X + sub.Dx()/2
		midY := sub.Min.Y + sub.Dy()/2
		var c color.NRGBA
		switch {
		case x < midX && y < midY:
			c = quadTL
		case x >= midX && y < midY:
			c = quadTR
		case x < midX && y >= midY:
			c = quadBL
		default:
			c = quadBR
		}
		if semiAlpha {
			// Vary alpha per quadrant so premultiplied/non-premultiplied paths are exercised.
			switch {
			case x < midX && y < midY:
				c.A = 255
			case x >= midX && y < midY:
				c.A = 180
			case x < midX && y >= midY:
				c.A = 120
			default:
				c.A = 0
			}
		}
		return c
	}

	buildYCbCrSub := func(ratio image.YCbCrSubsampleRatio, subRect image.Rectangle) image.Image {
		full := image.NewYCbCr(image.Rect(0, 0, fullW, fullH), ratio)
		for y := 0; y < fullH; y++ {
			for x := 0; x < fullW; x++ {
				c := pixelColorForRect(subRect, x, y, false)
				yy, cb, cr := color.RGBToYCbCr(c.R, c.G, c.B)
				full.Y[full.YOffset(x, y)] = yy
				full.Cb[full.COffset(x, y)] = cb
				full.Cr[full.COffset(x, y)] = cr
			}
		}
		return full.SubImage(subRect)
	}

	buildRGBASub := func(subRect image.Rectangle, semiAlpha bool) image.Image {
		full := image.NewRGBA(image.Rect(0, 0, fullW, fullH))
		for y := 0; y < fullH; y++ {
			for x := 0; x < fullW; x++ {
				c := pixelColorForRect(subRect, x, y, semiAlpha)
				full.Set(x, y, c) // premultiplies into RGBA
			}
		}
		return full.SubImage(subRect)
	}

	buildNRGBASub := func(subRect image.Rectangle, semiAlpha bool) image.Image {
		full := image.NewNRGBA(image.Rect(0, 0, fullW, fullH))
		for y := 0; y < fullH; y++ {
			for x := 0; x < fullW; x++ {
				c := pixelColorForRect(subRect, x, y, semiAlpha)
				full.SetNRGBA(x, y, c)
			}
		}
		return full.SubImage(subRect)
	}

	absDiff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}

	pixelChannelDiff := func(g, r color.NRGBA) int {
		// Fully transparent pixels (A == 0) are visually identical regardless
		// of undefined unpremultiplied RGB values (Lanczos negative lobes can
		// leave imaging.Resize with non-zero RGB when A clamps to 0).
		if g.A == 0 && r.A == 0 {
			return 0
		}
		d := absDiff(g.R, r.R)
		if dg := absDiff(g.G, r.G); dg > d {
			d = dg
		}
		if db := absDiff(g.B, r.B); db > d {
			d = db
		}
		if da := absDiff(g.A, r.A); da > d {
			d = da
		}
		return d
	}

	origins := []struct {
		name string
		rect image.Rectangle
	}{
		{"OddMin_11x13", image.Rect(11, 13, 11+481, 13+361)},
		{"EvenMin_20x20", image.Rect(20, 20, 20+480, 20+360)},
	}

	type imageSpec struct {
		name      string
		semiAlpha bool
		build     func(subRect image.Rectangle) image.Image
	}
	specs := []imageSpec{
		{"YCbCr444", false, func(r image.Rectangle) image.Image { return buildYCbCrSub(image.YCbCrSubsampleRatio444, r) }},
		{"YCbCr422", false, func(r image.Rectangle) image.Image { return buildYCbCrSub(image.YCbCrSubsampleRatio422, r) }},
		{"YCbCr420", false, func(r image.Rectangle) image.Image { return buildYCbCrSub(image.YCbCrSubsampleRatio420, r) }},
		{"YCbCr440", false, func(r image.Rectangle) image.Image { return buildYCbCrSub(image.YCbCrSubsampleRatio440, r) }},
		{"RGBA_Opaque", false, func(r image.Rectangle) image.Image { return buildRGBASub(r, false) }},
		{"RGBA_Alpha", true, func(r image.Rectangle) image.Image { return buildRGBASub(r, true) }},
		{"NRGBA_Opaque", false, func(r image.Rectangle) image.Image { return buildNRGBASub(r, false) }},
		{"NRGBA_Alpha", true, func(r image.Rectangle) image.Image { return buildNRGBASub(r, true) }},
	}

	expectedQuadrants := func(semiAlpha bool) [4]color.NRGBA {
		q := [4]color.NRGBA{quadTL, quadTR, quadBL, quadBR}
		if semiAlpha {
			q[0].A = 255
			q[1].A = 180
			q[2].A = 120
			q[3].A = 0
		}
		return q
	}

	for _, orig := range origins {
		subW, subH := orig.rect.Dx(), orig.rect.Dy()
		modes := []struct {
			name       string
			dstW, dstH uint
			boxStage   bool // >=4x uses box pre-shrink + Lanczos, so slight edge ringing diff vs pure Lanczos is expected
		}{
			{"BoxPlusLanczos_6x", 80, 60, true},
			{"DirectLanczos_2x", 240, 180, false},
			{"VerticalOnly", uint(subW), 180, false},
			{"HorizontalOnly", 240, uint(subH), false},
		}

		for _, sp := range specs {
			sub := sp.build(orig.rect)
			wantQuads := expectedQuadrants(sp.semiAlpha)

			// Verify fastBoxDownscale directly on SubImage reads the exact sub-region.
			t.Run(orig.name+"/"+sp.name+"/DirectFastBoxDownscale", func(t *testing.T) {
				out := fastBoxDownscale(sub, 160, 120)
				if out == nil {
					t.Fatal("fastBoxDownscale returned nil")
				}
				if out.Bounds().Dx() != 160 || out.Bounds().Dy() != 120 {
					t.Fatalf("unexpected dims %v", out.Bounds())
				}
				centers := [4][2]int{{40, 30}, {120, 30}, {40, 90}, {120, 90}}
				for i, pt := range centers {
					g := color.NRGBAModel.Convert(out.At(pt[0], pt[1])).(color.NRGBA)
					if diff := pixelChannelDiff(g, wantQuads[i]); diff > 3 {
						t.Fatalf("fastBoxDownscale quadrant %d at (%d,%d): got=%+v want=%+v (diff=%d)",
							i, pt[0], pt[1], g, wantQuads[i], diff)
					}
				}
			})

			for _, m := range modes {
				t.Run(orig.name+"/"+sp.name+"/"+m.name, func(t *testing.T) {
					got := resizeForThumbnail(sub, m.dstW, m.dstH)
					ref := imaging.Resize(sub, int(m.dstW), int(m.dstH), imaging.Lanczos)

					if got.Bounds().Dx() != ref.Bounds().Dx() || got.Bounds().Dy() != ref.Bounds().Dy() {
						t.Fatalf("dims mismatch: got %dx%d, want %dx%d",
							got.Bounds().Dx(), got.Bounds().Dy(), ref.Bounds().Dx(), ref.Bounds().Dy())
					}

					w, h := got.Bounds().Dx(), got.Bounds().Dy()
					maxAllowed := 2
					if !m.boxStage {
						// Direct Lanczos (2x, vertical-only, horizontal-only) must match imaging.Resize
						// across every pixel within float32/float64 rounding tolerance.
						var maxDiff int
						var worstX, worstY int
						var worstGot, worstRef color.NRGBA
						for y := 0; y < h; y++ {
							for x := 0; x < w; x++ {
								g := color.NRGBAModel.Convert(got.At(got.Bounds().Min.X+x, got.Bounds().Min.Y+y)).(color.NRGBA)
								r := color.NRGBAModel.Convert(ref.At(ref.Bounds().Min.X+x, ref.Bounds().Min.Y+y)).(color.NRGBA)
								d := pixelChannelDiff(g, r)
								if d > maxDiff {
									maxDiff = d
									worstX, worstY = x, y
									worstGot, worstRef = g, r
								}
							}
						}
						if maxDiff > maxAllowed {
							t.Fatalf("pixel mismatch vs imaging.Resize: maxDiff=%d at (%d,%d) got=%+v ref=%+v",
								maxDiff, worstX, worstY, worstGot, worstRef)
						}
					} else {
						// For >=4x box+Lanczos, check all interior pixels (away from the 3px seam between
						// quadrants where Lanczos-3 ringing differs slightly from box+Lanczos-3) AND the
						// outer edges (proving the magenta border outside SubImage was never read).
						midX, midY := w/2, h/2
						for y := 0; y < h; y++ {
							if y >= midY-3 && y <= midY+3 {
								continue
							}
							for x := 0; x < w; x++ {
								if x >= midX-3 && x <= midX+3 {
									continue
								}
								g := color.NRGBAModel.Convert(got.At(got.Bounds().Min.X+x, got.Bounds().Min.Y+y)).(color.NRGBA)
								r := color.NRGBAModel.Convert(ref.At(ref.Bounds().Min.X+x, ref.Bounds().Min.Y+y)).(color.NRGBA)
								d := pixelChannelDiff(g, r)
								// At edge (0,0) on odd-origin subsampled YCbCr, 1 source pixel shares chroma
								// with the border, so box vs Lanczos tap weights can differ slightly on the
								// outermost 2px; interior pixels must match closely.
								tol := 2
								if x < 2 || y < 2 || x >= w-2 || y >= h-2 {
									tol = 20
								}
								if d > tol {
									t.Fatalf("box+Lanczos pixel mismatch at (%d,%d): diff=%d (tol %d) got=%+v ref=%+v",
										x, y, d, tol, g, r)
								}
							}
						}
					}

					// Explicitly sample the four quadrant centers to confirm each quadrant matches
					// both imaging.Resize and its true source quadrant color (not the magenta border).
					centers := [4][2]int{
						{w / 4, h / 4},
						{3 * w / 4, h / 4},
						{w / 4, 3 * h / 4},
						{3 * w / 4, 3 * h / 4},
					}
					for i, pt := range centers {
						g := color.NRGBAModel.Convert(got.At(got.Bounds().Min.X+pt[0], got.Bounds().Min.Y+pt[1])).(color.NRGBA)
						r := color.NRGBAModel.Convert(ref.At(ref.Bounds().Min.X+pt[0], ref.Bounds().Min.Y+pt[1])).(color.NRGBA)
						if diff := pixelChannelDiff(g, r); diff > 2 {
							t.Fatalf("quadrant %d center (%d,%d) mismatch vs imaging.Resize: got=%+v ref=%+v (diff=%d)", i, pt[0], pt[1], g, r, diff)
						}
						if diff := pixelChannelDiff(g, wantQuads[i]); diff > 3 {
							t.Fatalf("quadrant %d center (%d,%d) mismatch vs expected color: got=%+v want=%+v (diff=%d)", i, pt[0], pt[1], g, wantQuads[i], diff)
						}
					}
				})
			}
		}
	}
}

// R3-2: aspectRatioMatches must never overflow or wrap on huge uint values
// near math.MaxUint32 or math.MaxInt64.
func TestAspectRatioMatches_OverflowSafe(t *testing.T) {
	const u32Max = uint(math.MaxUint32)
	const i64Max = uint(math.MaxInt64)

	cases := []struct {
		name               string
		w, h, refW, refH   uint
		want               bool
	}{
		{"ZeroRejected", 0, 100, 100, 100, false},
		{"ExactNormal", 533, 300, 1920, 1080, true},
		{"WrongAspectNormal", 400, 400, 1920, 1080, false},
		// Previously hit int64(w)*int64(refH) - int64(h)*int64(refW) == math.MinInt64
		// where -diff stayed negative <= tol, returning true for 3:1 vs 1:3!
		{"MinInt64WrapFalsePositive_3to1_vs_1to3", 3 << 30, 1 << 30, 1 << 30, 3 << 30, false},
		// Previously wrapped (2^32+1)*(2^32-1) = 2^64-1 -> -1 in int64, diff = -2 -> 2 <= tol!
		{"WrapToMinusOne_FalsePositive", (1 << 32) + 1, 1, 1, u32Max, false},
		{"MaxUint32_OppositeExtremes", u32Max, 1, 1, u32Max, false},
		{"MaxUint32_ExactSquare", u32Max, u32Max, u32Max, u32Max, true},
		{"MaxUint32_ExactSquareVsSmall", u32Max, u32Max, 100, 100, true},
		{"MaxUint32_NearSquareFalseNegativeCheck", 3037000500, 3037000499, 3037000499, 3037000500, false},
		{"MaxUint32_SameRatioHuge", 3037000500, 3037000500, 3037000499, 3037000499, true},
		{"MaxInt64_ExactSquare", i64Max, i64Max, i64Max, i64Max, true},
		{"MaxInt64_OppositeExtremes", i64Max, 1, 1, i64Max, false},
		{"MaxInt64_MismatchedHalf", i64Max, i64Max / 2, i64Max / 2, i64Max, false},
		{"MaxInt64_2to1MatchesSmall2to1", i64Max - 1, (i64Max - 1) / 2, 2, 1, true},
		{"MaxUint64_OppositeExtremes", math.MaxUint, 1, 1, math.MaxUint, false},
		{"MaxUint64_ExactSquare", math.MaxUint, math.MaxUint, 1, 1, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := aspectRatioMatches(tc.w, tc.h, tc.refW, tc.refH); got != tc.want {
				t.Fatalf("aspectRatioMatches(%d, %d, %d, %d) = %v, want %v",
					tc.w, tc.h, tc.refW, tc.refH, got, tc.want)
			}
		})
	}
}

// R3-3: A corrupt canonical (0,0) row with SQL NULL data must be classified as
// poisoned (COALESCE(LENGTH(data), 0) == 0) and repaired cleanly instead of
// failing to scan NULL into int64.
func TestThumbnail_R3_3_NullDataCanonicalPreviewRepairedCleanly(t *testing.T) {
	ctx := newThumbnailTestContext(t, "r3_3_null_data_canonical")
	res := addJPEGResource(t, ctx, 400, 300, "r3-3-null-data")

	// Insert a canonical (0,0) preview row and force its data column to SQL NULL.
	corruptNull := &models.Preview{
		Data:        []byte("placeholder"),
		Width:       0,
		Height:      0,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(corruptNull).Error; err != nil {
		t.Fatalf("insert canonical row: %v", err)
	}
	if err := ctx.db.Exec("UPDATE previews SET data = NULL WHERE id = ?", corruptNull.ID).Error; err != nil {
		t.Fatalf("set previews.data = NULL: %v", err)
	}
	ctx.nullPreviewDims.invalidateResource(res.ID)

	// Also insert a larger preview row with SQL NULL data to verify
	// tryGenerateFromLargerCachedPreview skips it cleanly too.
	corruptLarger := &models.Preview{
		Data:        []byte("placeholder"),
		Width:       320,
		Height:      240,
		ContentType: "image/jpeg",
		ResourceId:  &res.ID,
	}
	if err := ctx.db.Create(corruptLarger).Error; err != nil {
		t.Fatalf("insert larger row: %v", err)
	}
	if err := ctx.db.Exec("UPDATE previews SET data = NULL WHERE id = ?", corruptLarger.ID).Error; err != nil {
		t.Fatalf("set larger previews.data = NULL: %v", err)
	}

	// LoadOrCreateThumbnailForResource must repair the NULL canonical row and
	// return a valid persisted preview.
	p1, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || p1 == nil {
		t.Fatalf("LoadOrCreateThumbnailForResource with NULL canonical data failed: %v", err)
	}
	if p1.ID == 0 {
		t.Fatal("expected repaired preview to be persisted with non-zero ID")
	}
	if w, h := decodeJPEGOrFail(t, p1.Data); w != 200 || h != 150 {
		t.Fatalf("expected 200x150 preview, got %dx%d", w, h)
	}

	// Verify the poisoned NULL canonical row was deleted.
	var remaining int64
	ctx.db.Model(&models.Preview{}).Where("id = ?", corruptNull.ID).Count(&remaining)
	if remaining != 0 {
		t.Fatalf("expected NULL canonical row %d to be deleted, found %d", corruptNull.ID, remaining)
	}

	// Subsequent request must hit the persisted preview cache cleanly.
	p2, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 200, 0, context.Background())
	if err != nil || p2 == nil {
		t.Fatalf("second request failed: %v", err)
	}
	if p2.ID != p1.ID {
		t.Fatalf("expected cache hit (ID=%d), got ID=%d", p1.ID, p2.ID)
	}
}
