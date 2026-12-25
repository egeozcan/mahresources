package application_context

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"

	"github.com/disintegration/imaging"
)

func makeBenchImages(tb testing.TB, w, h int) (*image.YCbCr, *image.RGBA, *image.NRGBA) {
	tb.Helper()
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8((x*7 + y*3) & 0xff)
			g := uint8((x*5 + y*11) & 0xff)
			b := uint8((x*13 + y*2) & 0xff)
			off := y*rgba.Stride + x*4
			rgba.Pix[off] = r
			rgba.Pix[off+1] = g
			rgba.Pix[off+2] = b
			rgba.Pix[off+3] = 255
			nrgba.Pix[off] = r
			nrgba.Pix[off+1] = g
			nrgba.Pix[off+2] = b
			nrgba.Pix[off+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 85}); err != nil {
		tb.Fatalf("jpeg encode: %v", err)
	}
	decoded, _, err := image.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		tb.Fatalf("jpeg decode: %v", err)
	}
	ycbcr, ok := decoded.(*image.YCbCr)
	if !ok {
		tb.Fatalf("expected *image.YCbCr, got %T", decoded)
	}
	return ycbcr, rgba, nrgba
}

func computePSNR(a, b image.Image) float64 {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	var mse float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			dr := float64(r1>>8) - float64(r2>>8)
			dg := float64(g1>>8) - float64(g2>>8)
			db := float64(b1>>8) - float64(b2>>8)
			mse += dr*dr + dg*dg + db*db
		}
	}
	mse /= float64(w * h * 3)
	if mse == 0 {
		return 999.0
	}
	return 10 * math.Log10(255*255/mse)
}

func meanGray(img image.Image) float64 {
	b := img.Bounds()
	var sum float64
	var cnt int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			sum += (float64(r>>8) + float64(g>>8) + float64(bl>>8)) / 3.0
			cnt++
		}
	}
	return sum / float64(cnt)
}

// Regression test for R1-9: 4:1:1, 4:1:0, and negative-origin YCbCr images
// must never produce a typed-nil image.Image interface or panic.
func TestResizeForThumbnail_YCbCrUnsupportedRatiosAndNegativeOrigin(t *testing.T) {
	fillYCbCr := func(img *image.YCbCr) {
		for i := range img.Y {
			img.Y[i] = 160
		}
		for i := range img.Cb {
			img.Cb[i] = 110
			img.Cr[i] = 140
		}
	}

	cases := []struct {
		name  string
		rect  image.Rectangle
		ratio image.YCbCrSubsampleRatio
		dstW  uint
		dstH  uint
	}{
		{"411_large_preshrink", image.Rect(0, 0, 1600, 1200), image.YCbCrSubsampleRatio411, 300, 225},
		{"411_medium_direct", image.Rect(0, 0, 900, 600), image.YCbCrSubsampleRatio411, 300, 200},
		{"410_large_preshrink", image.Rect(0, 0, 1600, 1200), image.YCbCrSubsampleRatio410, 300, 225},
		{"410_medium_direct", image.Rect(0, 0, 900, 600), image.YCbCrSubsampleRatio410, 300, 200},
		{"neg_origin_420", image.Rect(-20, -10, 1580, 1190), image.YCbCrSubsampleRatio420, 300, 225},
		{"neg_origin_422", image.Rect(-15, -7, 1585, 1193), image.YCbCrSubsampleRatio422, 300, 225},
		{"neg_origin_444", image.Rect(-10, -10, 1590, 1190), image.YCbCrSubsampleRatio444, 300, 225},
		{"neg_origin_411", image.Rect(-8, -8, 1592, 1192), image.YCbCrSubsampleRatio411, 300, 225},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewYCbCr(tc.rect, tc.ratio)
			fillYCbCr(img)

			if mid := fastBoxDownscale(img, int(tc.dstW)*2, int(tc.dstH)*2); mid != nil {
				t.Fatalf("expected untyped nil from fastBoxDownscale for %s, got %T (%v)", tc.name, mid, mid)
			}
			if fast := fastLanczosResize(img, int(tc.dstW), int(tc.dstH)); fast != nil {
				t.Fatalf("expected untyped nil from fastLanczosResize for %s, got %T (%v)", tc.name, fast, fast)
			}

			got := resizeForThumbnail(img, tc.dstW, tc.dstH)
			if got == nil {
				t.Fatalf("resizeForThumbnail returned nil for %s", tc.name)
			}
			if got.Bounds().Dx() != int(tc.dstW) || got.Bounds().Dy() != int(tc.dstH) {
				t.Fatalf("dims mismatch: got %dx%d, want %dx%d",
					got.Bounds().Dx(), got.Bounds().Dy(), tc.dstW, tc.dstH)
			}
			ref := imaging.Resize(img, int(tc.dstW), int(tc.dstH), imaging.Lanczos)
			if psnr := computePSNR(got, ref); psnr < 50.0 {
				t.Errorf("PSNR mismatch vs imaging.Resize: %.2f dB", psnr)
			}
		})
	}

	// Unsupported pixel type (e.g. *image.Gray) must also fall back cleanly.
	gray := image.NewGray(image.Rect(0, 0, 1600, 1200))
	for i := range gray.Pix {
		gray.Pix[i] = 123
	}
	if mid := fastBoxDownscale(gray, 600, 450); mid != nil {
		t.Fatalf("expected nil from fastBoxDownscale for *image.Gray, got %T", mid)
	}
	outGray := resizeForThumbnail(gray, 300, 225)
	if outGray.Bounds().Dx() != 300 || outGray.Bounds().Dy() != 225 {
		t.Fatalf("gray resize dims = %dx%d, want 300x225", outGray.Bounds().Dx(), outGray.Bounds().Dy())
	}

	// Negative-origin RGBA and NRGBA sub-images must resize accurately without panic.
	fullRGBA := image.NewRGBA(image.Rect(-50, -40, 1550, 1160))
	fullNRGBA := image.NewNRGBA(image.Rect(-50, -40, 1550, 1160))
	for y := -40; y < 1160; y++ {
		for x := -50; x < 1550; x++ {
			c := color.RGBA{R: uint8((x + 50) % 256), G: uint8((y + 40) % 256), B: 180, A: 255}
			fullRGBA.SetRGBA(x, y, c)
			fullNRGBA.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255})
		}
	}
	for _, sub := range []image.Image{
		fullRGBA.SubImage(image.Rect(-15, -13, 1185, 887)),
		fullNRGBA.SubImage(image.Rect(-15, -13, 1185, 887)),
	} {
		got := resizeForThumbnail(sub, 200, 150)
		ref := imaging.Resize(sub, 200, 150, imaging.Lanczos)
		if psnr := computePSNR(got, ref); psnr < 40.0 {
			t.Errorf("negative-origin sub-image %T: PSNR = %.2f dB, want >= 40 dB", sub, psnr)
		}
	}

	// Degenerate 1px dimensions and nil input must not panic.
	if resizeForThumbnail(nil, 100, 100) != nil {
		t.Error("expected nil for nil source")
	}
	if fastBoxDownscale(nil, 10, 10) != nil {
		t.Error("expected nil from fastBoxDownscale for nil source")
	}
	for _, tc := range []struct {
		srcW, srcH int
		dstW, dstH uint
	}{
		{1, 1, 1, 1},
		{100, 1, 10, 1},
		{1, 100, 1, 10},
		{100, 1, 0, 1},
		{1, 100, 1, 0},
	} {
		img := image.NewNRGBA(image.Rect(0, 0, tc.srcW, tc.srcH))
		out := resizeForThumbnail(img, tc.dstW, tc.dstH)
		if out == nil || out.Bounds().Dx() < 1 || out.Bounds().Dy() < 1 {
			t.Fatalf("degenerate resize %dx%d -> (%d,%d) failed: %v", tc.srcW, tc.srcH, tc.dstW, tc.dstH, out)
		}
	}
}

// Regression test for R1-15: exact coverage-weighted box pre-shrink and Lanczos
// must preserve mean brightness on periodic stripes, checkerboards, and thin lines.
func TestResizeForThumbnail_PeriodicPatternsAndBrightnessParity(t *testing.T) {
	makeStripes := func(w, h int) (*image.NRGBA, *image.RGBA, *image.YCbCr) {
		nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
		rgba := image.NewRGBA(image.Rect(0, 0, w, h))
		ycbcr := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio444)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				var v uint8
				if x%3 == 0 {
					v = 255
				}
				c := color.NRGBA{R: v, G: v, B: v, A: 255}
				nrgba.SetNRGBA(x, y, c)
				rgba.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
				ycbcr.Y[y*ycbcr.YStride+x] = v
				ycbcr.Cb[y*ycbcr.CStride+x] = 128
				ycbcr.Cr[y*ycbcr.CStride+x] = 128
			}
		}
		return nrgba, rgba, ycbcr
	}

	// 1. Repeating white-black-black vertical stripes: true mean brightness is 255/3 = 85.0.
	stripeCases := []struct {
		name       string
		srcW, srcH int
		dstW, dstH uint
	}{
		{"600x600_to_200x200", 600, 600, 200, 200},
		{"1800x1200_to_300x200", 1800, 1200, 300, 200},
		{"1920x1200_to_350x219_noninteger", 1920, 1200, 350, 219},
		{"2400x1600_to_300x200", 2400, 1600, 300, 200},
	}

	for _, tc := range stripeCases {
		nrgba, rgba, ycbcr := makeStripes(tc.srcW, tc.srcH)
		for _, f := range []struct {
			name string
			img  image.Image
		}{
			{"NRGBA", nrgba},
			{"RGBA", rgba},
			{"YCbCr444", ycbcr},
		} {
			t.Run("Stripes_"+tc.name+"_"+f.name, func(t *testing.T) {
				got := resizeForThumbnail(f.img, tc.dstW, tc.dstH)
				ref := imaging.Resize(f.img, int(tc.dstW), int(tc.dstH), imaging.Lanczos)

				gotMean := meanGray(got)
				refMean := meanGray(ref)
				if math.Abs(gotMean-85.0) > 2.0 {
					t.Errorf("mean brightness = %.2f, want ~85.0 (±2.0); ref=%.2f", gotMean, refMean)
				}
				if math.Abs(gotMean-refMean) > 2.0 {
					t.Errorf("mean brightness drift vs Lanczos: got=%.2f, ref=%.2f", gotMean, refMean)
				}

				// Also verify direct fastBoxDownscale at 1.5x (the exact R1-15 trigger: 600 -> 400).
				if tc.srcW == 600 && tc.srcH == 600 {
					mid := fastBoxDownscale(f.img, 400, 400)
					if mid == nil {
						t.Fatalf("fastBoxDownscale returned nil for %s", f.name)
					}
					if midMean := meanGray(mid); math.Abs(midMean-85.0) > 1.0 {
						t.Errorf("fastBoxDownscale(600->400) mean = %.2f, want 85.0 (±1.0)", midMean)
					}
				}
			})
		}
	}

	// 2. Checkerboard (1px and 2px) — true mean brightness is 127.5.
	for _, cell := range []int{1, 2} {
		for _, tc := range []struct {
			name       string
			srcW, srcH int
			dstW, dstH uint
		}{
			{"1200x900_to_400x300", 1200, 900, 400, 300},
			{"1600x1200_to_300x225", 1600, 1200, 300, 225},
		} {
			t.Run("Checker_"+tc.name, func(t *testing.T) {
				img := image.NewNRGBA(image.Rect(0, 0, tc.srcW, tc.srcH))
				for y := 0; y < tc.srcH; y++ {
					for x := 0; x < tc.srcW; x++ {
						var v uint8
						if ((x/cell)+(y/cell))%2 == 0 {
							v = 255
						}
						img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
					}
				}
				got := resizeForThumbnail(img, tc.dstW, tc.dstH)
				ref := imaging.Resize(img, int(tc.dstW), int(tc.dstH), imaging.Lanczos)
				gotMean := meanGray(got)
				refMean := meanGray(ref)
				if math.Abs(gotMean-127.5) > 2.0 {
					t.Errorf("cell=%d mean = %.2f, want ~127.5 (±2.0); ref=%.2f", cell, gotMean, refMean)
				}
				if math.Abs(gotMean-refMean) > 2.0 {
					t.Errorf("cell=%d mean drift vs Lanczos: got=%.2f, ref=%.2f", cell, gotMean, refMean)
				}
			})
		}
	}

	// 3. 1px thin lines on black background: lines must be preserved with accurate energy.
	t.Run("ThinLines_1600x1200_to_300x225", func(t *testing.T) {
		const srcW, srcH = 1600, 1200
		img := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		for y := 0; y < srcH; y++ {
			for x := 0; x < srcW; x++ {
				var v uint8
				if x%50 == 0 || y%50 == 0 {
					v = 255
				}
				img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
			}
		}
		got := resizeForThumbnail(img, 300, 225)
		ref := imaging.Resize(img, 300, 225, imaging.Lanczos)

		gotMean := meanGray(got)
		refMean := meanGray(ref)
		if math.Abs(gotMean-refMean) > 1.5 {
			t.Errorf("thin lines mean brightness drift: got=%.2f, ref=%.2f", gotMean, refMean)
		}
		// Verify thin lines were not dropped: peak brightness should stay clearly visible.
		var maxGot uint8
		for y := 0; y < 225; y++ {
			for x := 0; x < 300; x++ {
				r, _, _, _ := got.At(x, y).RGBA()
				if uint8(r>>8) > maxGot {
					maxGot = uint8(r >> 8)
				}
			}
		}
		if maxGot < 40 {
			t.Errorf("thin lines nearly vanished: max pixel=%d", maxGot)
		}
	})

	// 4. Transparent NRGBA & RGBA alpha parity against imaging.Lanczos.
	t.Run("AlphaParity_NRGBA_and_RGBA", func(t *testing.T) {
		const srcW, srcH = 1600, 1200
		nrgba := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
		for y := 0; y < srcH; y++ {
			for x := 0; x < srcW; x++ {
				var c color.NRGBA
				if x < srcW/2 {
					c = color.NRGBA{R: 240, G: 40, B: 20, A: 255}
				} else if x < (srcW*3)/4 {
					c = color.NRGBA{R: 20, G: 200, B: 60, A: 128}
				} else {
					c = color.NRGBA{R: 0, G: 0, B: 0, A: 0}
				}
				nrgba.SetNRGBA(x, y, c)
				rgba.Set(x, y, c)
			}
		}
		for _, tc := range []struct {
			name string
			img  image.Image
			w, h uint
		}{
			{"NRGBA_direct_3x", nrgba, 533, 400},
			{"NRGBA_preshrink_5x", nrgba, 320, 240},
			{"RGBA_direct_3x", rgba, 533, 400},
			{"RGBA_preshrink_5x", rgba, 320, 240},
		} {
			got := resizeForThumbnail(tc.img, tc.w, tc.h)
			ref := imaging.Resize(tc.img, int(tc.w), int(tc.h), imaging.Lanczos)
			if psnr := computePSNR(got, ref); psnr < 38.0 {
				t.Errorf("%s: PSNR = %.2f dB, want >= 38 dB", tc.name, psnr)
			}
			// Opaque left region must not darken; transparent right region must stay alpha=0.
			rL, _, _, aL := got.At(10, int(tc.h)/2).RGBA()
			if rL>>8 < 235 || aL>>8 != 255 {
				t.Errorf("%s: opaque left corrupted: R=%d A=%d", tc.name, rL>>8, aL>>8)
			}
			_, _, _, aR := got.At(int(tc.w)-10, int(tc.h)/2).RGBA()
			if aR != 0 {
				t.Errorf("%s: transparent right corrupted: A=%d", tc.name, aR>>8)
			}
		}
	})

	// 5. Smooth photo-like PSNR across 2x, 3x, 4.8x, 10x for YCbCr, RGBA, NRGBA.
	t.Run("PhotoPSNR_AcrossScales", func(t *testing.T) {
		ycbcr, rgba, nrgba := makeBenchImages(t, 1920, 1080)
		// Also use a smooth synthetic photo so high-frequency aliasing doesn't dominate PSNR.
		smooth := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
		for y := 0; y < 1080; y++ {
			for x := 0; x < 1920; x++ {
				smooth.SetRGBA(x, y, color.RGBA{
					R: uint8(128 + 100*math.Sin(float64(x)/40.0)*math.Cos(float64(y)/40.0)),
					G: uint8(128 + 100*math.Cos(float64(x+y)/55.0)),
					B: uint8((x * 255) / 1920),
					A: 255,
				})
			}
		}
		var jpgBuf bytes.Buffer
		_ = jpeg.Encode(&jpgBuf, smooth, &jpeg.Options{Quality: 90})
		smoothYCbCr, _, _ := image.Decode(bytes.NewReader(jpgBuf.Bytes()))
		smoothNRGBA := image.NewNRGBA(smooth.Bounds())
		copy(smoothNRGBA.Pix, smooth.Pix)
		_, _, _ = ycbcr, rgba, nrgba

		for _, scale := range []struct {
			name string
			w, h uint
		}{
			{"2x_960x540", 960, 540},
			{"3x_640x360", 640, 360},
			{"4.8x_400x225", 400, 225},
			{"10x_192x108", 192, 108},
		} {
			for _, f := range []struct {
				name string
				img  image.Image
			}{
				{"YCbCr", smoothYCbCr},
				{"RGBA", smooth},
				{"NRGBA", smoothNRGBA},
			} {
				got := resizeForThumbnail(f.img, scale.w, scale.h)
				ref := imaging.Resize(f.img, int(scale.w), int(scale.h), imaging.Lanczos)
				if psnr := computePSNR(got, ref); psnr < 40.0 {
					t.Errorf("%s/%s: PSNR = %.2f dB, want >= 40 dB", scale.name, f.name, psnr)
				}
			}
		}
	})
}

// Regression test for R1-18: extreme aspect ratio requests must stay bounded
// and JPEG-encodable while wide-but-normal images like 6000x300 stay unchanged.
func TestResizeForThumbnail_ExtremeAspectRatioBounded(t *testing.T) {
	// 640x2 with height=300 would derive 96000x300 without bounds (exceeds JPEG 65535 limit).
	wide := image.NewRGBA(image.Rect(0, 0, 640, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 640; x++ {
			wide.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: 120, B: 200, A: 255})
		}
	}
	gotWide := resizeForThumbnail(wide, 0, 300)
	w, h := gotWide.Bounds().Dx(), gotWide.Bounds().Dy()
	if w < 1 || h < 1 || w > maxDerivedThumbnailEdge || h > maxDerivedThumbnailEdge || int64(w)*int64(h) > maxDerivedThumbnailPixels {
		t.Fatalf("640x2 -> (0,300) out of bounds: got %dx%d", w, h)
	}
	if w >= 65536 || h >= 65536 {
		t.Fatalf("640x2 -> (0,300) exceeds JPEG edge limit: %dx%d", w, h)
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, gotWide, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("JPEG encode of bounded 640x2 thumbnail (%dx%d) failed: %v", w, h, err)
	}

	// Symmetric tall case: 2x640 with width=300 would derive 300x96000.
	tall := image.NewRGBA(image.Rect(0, 0, 2, 640))
	gotTall := resizeForThumbnail(tall, 300, 0)
	tw, th := gotTall.Bounds().Dx(), gotTall.Bounds().Dy()
	if tw < 1 || th < 1 || tw > maxDerivedThumbnailEdge || th > maxDerivedThumbnailEdge || int64(tw)*int64(th) > maxDerivedThumbnailPixels {
		t.Fatalf("2x640 -> (300,0) out of bounds: got %dx%d", tw, th)
	}
	jpgBuf.Reset()
	if err := jpeg.Encode(&jpgBuf, gotTall, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("JPEG encode of bounded 2x640 thumbnail (%dx%d) failed: %v", tw, th, err)
	}

	// Normal wide image (6000x300 = 1.8M pixels, edge <= 8192) MUST NOT be shrunk.
	banner := image.NewRGBA(image.Rect(0, 0, 6000, 300))
	gotBanner := resizeForThumbnail(banner, 0, 300)
	if gotBanner.Bounds().Dx() != 6000 || gotBanner.Bounds().Dy() != 300 {
		t.Fatalf("6000x300 was unexpectedly shrunk to %dx%d", gotBanner.Bounds().Dx(), gotBanner.Bounds().Dy())
	}

	// Total-pixel cap check: 4000x3000 (12M > 8M) requested at full size must fit <= 8M pixels.
	bw, bh := clampDerivedThumbnailDims(4000, 3000)
	if bw > maxDerivedThumbnailEdge || bh > maxDerivedThumbnailEdge || int64(bw)*int64(bh) > maxDerivedThumbnailPixels {
		t.Fatalf("clampDerivedThumbnailDims(4000,3000) = %dx%d exceeds cap", bw, bh)
	}
	if bw < 3200 || bh < 2400 {
		t.Fatalf("clampDerivedThumbnailDims(4000,3000) = %dx%d shrank more than necessary", bw, bh)
	}
}

// Regression test for R2-13: YCbCr box pre-shrink must convert each sample to
// clipped RGB before coverage-weighted averaging, matching imaging.Resize on
// saturated YCbCr fixtures and real high-contrast JPEGs.
func TestResizeForThumbnail_YCbCrSaturatedColorPreservation(t *testing.T) {
	assertInteriorMatches := func(t *testing.T, got, ref image.Image, margin int, maxDiff int) {
		t.Helper()
		b := got.Bounds()
		if b.Dx() != ref.Bounds().Dx() || b.Dy() != ref.Bounds().Dy() {
			t.Fatalf("dims mismatch: got %v, ref %v", b, ref.Bounds())
		}
		var worstDiff int
		var worstX, worstY int
		var worstGot, worstRef [3]int
		for y := b.Min.Y + margin; y < b.Max.Y-margin; y++ {
			for x := b.Min.X + margin; x < b.Max.X-margin; x++ {
				gr, gg, gb, _ := got.At(x, y).RGBA()
				rr, rg, rb, _ := ref.At(x, y).RGBA()
				gRGB := [3]int{int(gr >> 8), int(gg >> 8), int(gb >> 8)}
				rRGB := [3]int{int(rr >> 8), int(rg >> 8), int(rb >> 8)}
				for c := 0; c < 3; c++ {
					d := gRGB[c] - rRGB[c]
					if d < 0 {
						d = -d
					}
					if d > worstDiff {
						worstDiff = d
						worstX, worstY = x, y
						worstGot, worstRef = gRGB, rRGB
					}
				}
			}
		}
		if worstDiff > maxDiff {
			t.Errorf("interior RGB drift %d > %d at (%d,%d): got=%v, ref=%v",
				worstDiff, maxDiff, worstX, worstY, worstGot, worstRef)
		}
	}

	assertInteriorMeanMatches := func(t *testing.T, got, ref image.Image, margin int, maxDiff float64) {
		t.Helper()
		b := got.Bounds()
		var gSum, rSum [3]float64
		var count int
		for y := b.Min.Y + margin; y < b.Max.Y-margin; y++ {
			for x := b.Min.X + margin; x < b.Max.X-margin; x++ {
				gr, gg, gb, _ := got.At(x, y).RGBA()
				rr, rg, rb, _ := ref.At(x, y).RGBA()
				gSum[0] += float64(gr >> 8)
				gSum[1] += float64(gg >> 8)
				gSum[2] += float64(gb >> 8)
				rSum[0] += float64(rr >> 8)
				rSum[1] += float64(rg >> 8)
				rSum[2] += float64(rb >> 8)
				count++
			}
		}
		for c := 0; c < 3; c++ {
			gm := gSum[c] / float64(count)
			rm := rSum[c] / float64(count)
			if math.Abs(gm-rm) > maxDiff {
				t.Errorf("interior mean RGB drift on channel %d: got=%.2f, ref=%.2f (max %.2f)", c, gm, rm, maxDiff)
			}
		}
	}

	// 1. Saturated synthetic 4:2:0 fixture: alternating Y=255 and Y=0 with
	// Cb=128, Cr=192 clips R on bright pixels and G on dark pixels.
	// Averaging in YCbCr first yields (218,82,128) instead of (172,105,128).
	t.Run("SaturatedSynthetic420", func(t *testing.T) {
		const srcW, srcH = 320, 320
		img := image.NewYCbCr(image.Rect(0, 0, srcW, srcH), image.YCbCrSubsampleRatio420)
		for y := 0; y < srcH; y++ {
			for x := 0; x < srcW; x++ {
				if x%2 == 0 {
					img.Y[y*img.YStride+x] = 255
				} else {
					img.Y[y*img.YStride+x] = 0
				}
			}
		}
		for i := range img.Cb {
			img.Cb[i] = 128
			img.Cr[i] = 192
		}

		// 4x and 8x downscales (both exercise fastBoxDownscaleYCbCr): every interior
		// pixel must match imaging.Resize(..., imaging.Lanczos) within ±2 per channel.
		for _, tc := range []struct {
			name       string
			dstW, dstH uint
		}{
			{"4x_80x80", 80, 80},
			{"8x_40x40", 40, 40},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := resizeForThumbnail(img, tc.dstW, tc.dstH)
				ref := imaging.Resize(img, int(tc.dstW), int(tc.dstH), imaging.Lanczos)
				assertInteriorMatches(t, got, ref, 4, 2)
			})
		}

		// Non-integer 5x downscale (box pre-shrink 2.5x): interior mean RGB must still
		// match reference within ±1 per channel (broken YCbCr averaging drifted by +46 R, -23 G).
		t.Run("5x_64x64_mean", func(t *testing.T) {
			got := resizeForThumbnail(img, 64, 64)
			ref := imaging.Resize(img, 64, 64, imaging.Lanczos)
			assertInteriorMeanMatches(t, got, ref, 4, 1.0)
		})
	})

	// 2. Real JPEG-encoded alternating red and black vertical stripes resized >= 4x.
	t.Run("RealJPEG_RedBlackStripes", func(t *testing.T) {
		const srcW, srcH = 640, 480
		rgba := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
		for y := 0; y < srcH; y++ {
			for x := 0; x < srcW; x++ {
				if x%2 == 0 {
					rgba.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
				} else {
					rgba.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 255})
				}
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatalf("jpeg encode: %v", err)
		}
		decoded, _, err := image.Decode(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("jpeg decode: %v", err)
		}
		ycbcr, ok := decoded.(*image.YCbCr)
		if !ok {
			t.Fatalf("expected *image.YCbCr, got %T", decoded)
		}

		for _, tc := range []struct {
			name       string
			dstW, dstH uint
		}{
			{"4x_160x120", 160, 120},
			{"8x_80x60", 80, 60},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := resizeForThumbnail(ycbcr, tc.dstW, tc.dstH)
				ref := imaging.Resize(ycbcr, int(tc.dstW), int(tc.dstH), imaging.Lanczos)
				assertInteriorMatches(t, got, ref, 6, 2)
			})
		}

		t.Run("5x_128x96_mean", func(t *testing.T) {
			got := resizeForThumbnail(ycbcr, 128, 96)
			ref := imaging.Resize(ycbcr, 128, 96, imaging.Lanczos)
			assertInteriorMeanMatches(t, got, ref, 6, 1.0)
		})
	})
}

// Regression test for R2-17: large positive YCbCr subimage origins (e.g. 1<<62)
// must never overflow chroma span calculations or panic.
func TestResizeForThumbnail_YCbCrLargePositiveOrigin(t *testing.T) {
	ratios := []struct {
		name  string
		ratio image.YCbCrSubsampleRatio
	}{
		{"444", image.YCbCrSubsampleRatio444},
		{"422", image.YCbCrSubsampleRatio422},
		{"420", image.YCbCrSubsampleRatio420},
		{"440", image.YCbCrSubsampleRatio440},
	}

	const base = 1 << 62
	origins := []struct {
		name string
		x, y int
	}{
		{"even_1<<62", base, base},
		{"odd_1<<62+1", base + 1, base + 1},
	}

	for _, r := range ratios {
		for _, o := range origins {
			t.Run(r.name+"_"+o.name, func(t *testing.T) {
				const w, h = 40, 40
				rect := image.Rect(o.x, o.y, o.x+w, o.y+h)
				img := image.NewYCbCr(rect, r.ratio)
				// Create a low-origin twin with the same chroma parity for reference comparison.
				twinOriginX, twinOriginY := o.x&1, o.y&1
				twin := image.NewYCbCr(image.Rect(twinOriginX, twinOriginY, twinOriginX+w, twinOriginY+h), r.ratio)

				for i := range img.Y {
					v := uint8((i*37 + 19) & 0xff)
					img.Y[i] = v
					twin.Y[i] = v
				}
				for i := range img.Cb {
					cb := uint8(64 + (i*29)%128)
					cr := uint8(64 + (i*43)%128)
					img.Cb[i] = cb
					img.Cr[i] = cr
					twin.Cb[i] = cb
					twin.Cr[i] = cr
				}

				// 1. 5x downscale (40x40 -> 8x8): exercises fastBoxDownscaleYCbCr + fastLanczosResize.
				gotBox := resizeForThumbnail(img, 8, 8)
				wantBox := resizeForThumbnail(twin, 8, 8)
				if psnr := computePSNR(gotBox, wantBox); psnr < 999.0 {
					t.Errorf("40x40->8x8 mismatch vs parity twin: PSNR=%.2f dB", psnr)
				}

				// 2. Direct box call (40x40 -> 16x16).
				mid := fastBoxDownscale(img, 16, 16)
				wantMid := fastBoxDownscale(twin, 16, 16)
				if mid == nil {
					t.Fatalf("fastBoxDownscale returned nil for %s %s", r.name, o.name)
				}
				if psnr := computePSNR(mid, wantMid); psnr < 999.0 {
					t.Errorf("fastBoxDownscale mismatch vs parity twin: PSNR=%.2f dB", psnr)
				}

				// 3. 2x downscale (40x40 -> 20x20): exercises fastLanczosResizeYCbCr directly.
				gotLanczos := resizeForThumbnail(img, 20, 20)
				refLanczos := imaging.Resize(twin, 20, 20, imaging.Lanczos)
				if psnr := computePSNR(gotLanczos, refLanczos); psnr < 50.0 {
					t.Errorf("40x40->20x20 mismatch vs imaging.Resize: PSNR=%.2f dB", psnr)
				}

				// 4. Vertical-only resize (40x40 -> 40x10): exercises vertical-only YCbCr path.
				gotVert := resizeForThumbnail(img, 40, 10)
				refVert := imaging.Resize(twin, 40, 10, imaging.Lanczos)
				if psnr := computePSNR(gotVert, refVert); psnr < 50.0 {
					t.Errorf("40x40->40x10 mismatch vs imaging.Resize: PSNR=%.2f dB", psnr)
				}
			})
		}
	}
}

// Regression test for R2-14: vertical-only resizing (srcW == dstW) must match
// imaging.Resize accurately for YCbCr, opaque RGBA, translucent RGBA, and NRGBA.
func TestResizeForThumbnail_VerticalOnlyAccuracy(t *testing.T) {
	const w, srcH, dstH = 120, 1200, 60
	ycbcr, rgba, nrgba := makeBenchImages(t, w, srcH)

	rgbaAlpha := image.NewRGBA(image.Rect(0, 0, w, srcH))
	for y := 0; y < srcH; y++ {
		for x := 0; x < w; x++ {
			a := uint8((y * 255) / srcH)
			if x < w/4 {
				a = 0
			} else if x > (w*3)/4 {
				a = 255
			}
			rgbaAlpha.Set(x, y, color.NRGBA{
				R: uint8((x * 255) / w),
				G: uint8((y * 255) / srcH),
				B: 180,
				A: a,
			})
		}
	}

	for _, tc := range []struct {
		name string
		img  image.Image
	}{
		{"YCbCr", ycbcr},
		{"RGBA_Opaque", rgba},
		{"RGBA_Alpha", rgbaAlpha},
		{"NRGBA", nrgba},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resizeForThumbnail(tc.img, w, dstH)
			ref := imaging.Resize(tc.img, w, dstH, imaging.Lanczos)
			if got.Bounds().Dx() != w || got.Bounds().Dy() != dstH {
				t.Fatalf("dims = %dx%d, want %dx%d", got.Bounds().Dx(), got.Bounds().Dy(), w, dstH)
			}
			if psnr := computePSNR(got, ref); psnr < 48.0 {
				t.Errorf("%s vertical-only PSNR = %.2f dB, want >= 48 dB", tc.name, psnr)
			}
		})
	}
}

func BenchmarkResizeForThumbnail_VerticalOnly(b *testing.B) {
	ycbcr, rgba, _ := makeBenchImages(b, 600, 6000)
	formats := []struct {
		name string
		img  image.Image
	}{
		{"YCbCr", ycbcr},
		{"RGBA", rgba},
	}

	for _, f := range formats {
		prefix := "600x6000_to_600x300/" + f.name
		b.Run(prefix+"/DirectLanczos", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = imaging.Resize(f.img, 600, 300, imaging.Lanczos)
			}
		})
		b.Run(prefix+"/ResizeForThumbnail", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = resizeForThumbnail(f.img, 600, 300)
			}
		})
	}
}

func BenchmarkResizeForThumbnail(b *testing.B) {
	cases := []struct {
		name       string
		srcW, srcH int
		dstW, dstH uint
	}{
		{"1200x900_to_400x300", 1200, 900, 400, 300},
		{"1920x1080_to_400x225", 1920, 1080, 400, 225},
		{"4000x3000_to_400x300", 4000, 3000, 400, 300},
	}

	for _, tc := range cases {
		ycbcr, rgba, nrgba := makeBenchImages(b, tc.srcW, tc.srcH)
		formats := []struct {
			name string
			img  image.Image
		}{
			{"YCbCr", ycbcr},
			{"RGBA", rgba},
			{"NRGBA", nrgba},
		}

		for _, f := range formats {
			prefix := tc.name + "/" + f.name

			b.Run(prefix+"/DirectLanczos_Serial", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					_ = imaging.Resize(f.img, int(tc.dstW), int(tc.dstH), imaging.Lanczos)
				}
			})
			b.Run(prefix+"/ResizeForThumbnail_Serial", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					_ = resizeForThumbnail(f.img, tc.dstW, tc.dstH)
				}
			})
			b.Run(prefix+"/DirectLanczos_Parallel", func(b *testing.B) {
				b.ReportAllocs()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						_ = imaging.Resize(f.img, int(tc.dstW), int(tc.dstH), imaging.Lanczos)
					}
				})
			})
			b.Run(prefix+"/ResizeForThumbnail_Parallel", func(b *testing.B) {
				b.ReportAllocs()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						_ = resizeForThumbnail(f.img, tc.dstW, tc.dstH)
					}
				})
			})
		}
	}
}
