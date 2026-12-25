package application_context

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"mahresources/models"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/disintegration/imaging"
	"github.com/srwiley/oksvg"
)

// This file holds the pieces the image transform paths (rotate, crop) and the
// thumbnail pipeline share. They used to be duplicated or missing entirely:
// CropResource carried a per-format encoder switch while RotateResource
// hardcoded JPEG, so rotating a transparent PNG silently produced a 7x larger
// JPEG with its alpha flattened (finding 12).

// encodedImage is the result of re-encoding a transformed image: the bytes to
// store, the file extension that matches them, and a note for the version
// comment when the format had to change.
type encodedImage struct {
	Data []byte
	Ext  string
	Note string
}

// encodeInSourceFormat re-encodes img in the format it was decoded from,
// falling back to PNG for formats we can decode but not write. PNG is the
// fallback rather than JPEG because it is lossless and keeps transparency.
//
// format is the string returned by image.Decode, or decodeFallbackFormat for
// images that needed the external decoder (HEIC, AVIF, …).
func encodeInSourceFormat(img image.Image, format string) (encodedImage, error) {
	switch format {
	case "jpeg":
		var buf bytes.Buffer
		if err := imaging.Encode(&buf, img, imaging.JPEG, imaging.JPEGQuality(95)); err != nil {
			return encodedImage{}, fmt.Errorf("failed to encode JPEG: %w", err)
		}
		return encodedImage{Data: buf.Bytes(), Ext: ".jpg"}, nil

	case "png":
		var buf bytes.Buffer
		if err := imaging.Encode(&buf, img, imaging.PNG); err != nil {
			return encodedImage{}, fmt.Errorf("failed to encode PNG: %w", err)
		}
		return encodedImage{Data: buf.Bytes(), Ext: ".png"}, nil

	case "gif":
		return encodeAsPNG(img, " (animation dropped, re-encoded as PNG)")
	case "webp", "bmp", "tiff":
		return encodeAsPNG(img, " (re-encoded as PNG)")
	case decodeFallbackFormat:
		return encodeAsPNG(img, " (decoded via ImageMagick, re-encoded as PNG)")
	}

	return encodedImage{}, fmt.Errorf("image format %q cannot be re-encoded", format)
}

// decodeFallbackFormat marks images that only the external decoder could read.
const decodeFallbackFormat = "fallback"

func encodeAsPNG(img image.Image, note string) (encodedImage, error) {
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, img, imaging.PNG); err != nil {
		return encodedImage{}, fmt.Errorf("failed to encode PNG: %w", err)
	}
	return encodedImage{Data: buf.Bytes(), Ext: ".png", Note: note}, nil
}

// errNotRasterImage builds the rejection returned when a transform is asked to
// operate on something it cannot decode. The message names the content type so
// the caller learns what was wrong, and its wording is what
// statusCodeForError maps to 415 Unsupported Media Type.
func errNotRasterImage(operation, contentType string) error {
	return fmt.Errorf(
		"%s needs a raster image, but content type %q is not a raster image format (supported: %s)",
		operation, contentType, strings.Join(models.RasterImageContentTypes, ", "),
	)
}

// errUndecodableImage builds the rejection for a resource that claims a raster
// content type but whose bytes will not decode — a truncated upload, or an
// empty file. Also a 4xx: the request is well-formed, the stored payload is
// not usable.
func errUndecodableImage(operation, contentType string, cause error) error {
	return fmt.Errorf(
		"%s failed: the file stored for this resource (content type %q) could not be decoded as an image: %w",
		operation, contentType, cause,
	)
}

const (
	// Minimum downscale ratio on both axes before activating the coverage-weighted
	// box pre-shrink to 2x target size ahead of Lanczos-3. Below this crossover,
	// direct separable Lanczos-3 allocates less memory and runs at least as fast.
	boxPreshrinkMinRatio = 4

	maxPooledF32Cap  = 65536
	maxPooledByteCap = 65536
)

var (
	resizeF32Pool = sync.Pool{
		New: func() any {
			s := make([]float32, 0, 4096)
			return &s
		},
	}
	resizeBytePool = sync.Pool{
		New: func() any {
			s := make([]uint8, 0, 8192)
			return &s
		},
	}
)

func getF32Scratch(n int) (*[]float32, []float32) {
	p := resizeF32Pool.Get().(*[]float32)
	if cap(*p) < n {
		*p = make([]float32, n)
	}
	return p, (*p)[:n]
}

func putF32Scratch(p *[]float32) {
	if cap(*p) <= maxPooledF32Cap {
		resizeF32Pool.Put(p)
	}
}

func getByteScratch(n int) (*[]uint8, []uint8) {
	p := resizeBytePool.Get().(*[]uint8)
	if cap(*p) < n {
		*p = make([]uint8, n)
	}
	return p, (*p)[:n]
}

func putByteScratch(p *[]uint8) {
	if cap(*p) <= maxPooledByteCap {
		resizeBytePool.Put(p)
	}
}

// resizeForThumbnail resizes src to the requested box, deriving any axis the
// caller left at zero from the source image instead of handing the zero
// straight to imaging.Resize.
//
// imaging.Resize(img, 0, 0) returns a 0x0 image. That single behaviour is what
// poisoned the preview cache: a dimensionless request for a resource with
// unknown stored dimensions produced a 0x0 preview, which was then persisted
// with Width=0/Height=0 — the sentinel meaning "canonical custom thumbnail" —
// so every later request at any size resized from the degenerate row and
// returned 0x0 forever (findings 69, 72, 73).
func resizeForThumbnail(src image.Image, width, height uint) image.Image {
	if src == nil {
		return nil
	}
	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return src
	}

	// Share one dimension-derivation and clamping policy (derivedAxisFromRatio +
	// clampDerivedThumbnailDims) with cache lookup so resize and lookup never
	// disagree on half-pixel boundaries or extreme aspect ratios. Note that
	// explicit callers (e.g. Office canonical 1920px or wide SVG 6000x300) may
	// pass target dimensions above MaxThumbWidth/Height, so we apply the shared
	// safety bounds without re-clamping explicit axes to 600px.
	var targetW, targetH uint
	switch {
	case width > 0 && height > 0:
		const maxInputDim = 1 << 30
		if width > maxInputDim {
			width = maxInputDim
		}
		if height > maxInputDim {
			height = maxInputDim
		}
		targetW, targetH = clampDerivedThumbnailDims(float64(width), float64(height))
	case width > 0:
		const maxInputDim = 1 << 30
		if width > maxInputDim {
			width = maxInputDim
		}
		if w, h, ok := derivedAxisFromRatio(width, float64(srcH), float64(srcW)); ok {
			targetW, targetH = w, h
		} else {
			targetW, targetH = clampDerivedThumbnailDims(float64(width), float64(width)*float64(srcH)/float64(srcW))
		}
	case height > 0:
		const maxInputDim = 1 << 30
		if height > maxInputDim {
			height = maxInputDim
		}
		if h, w, ok := derivedAxisFromRatio(height, float64(srcW), float64(srcH)); ok {
			targetW, targetH = w, h
		} else {
			targetW, targetH = clampDerivedThumbnailDims(float64(height)*float64(srcW)/float64(srcH), float64(height))
		}
	default:
		// Neither axis was requested: scale down to fit thumbnail caps using the
		// exact same formula as computeDerivedTargetDims.
		targetW, targetH = computeDerivedTargetDims(float64(srcW), float64(srcH), 0, 0)
	}
	if targetW == 0 || targetH == 0 {
		return src
	}
	dstW, dstH := int(targetW), int(targetH)

	// For large downscales (>= 4x on both axes), pre-shrink directly from the
	// source pixel buffers to 2x target size with exact coverage-weighted box
	// averaging before running Lanczos-3. This touches every source pixel once
	// instead of 6*scale times and cuts both CPU and peak memory on large photos.
	if srcW >= dstW*boxPreshrinkMinRatio && srcH >= dstH*boxPreshrinkMinRatio {
		if mid := fastBoxDownscale(src, dstW*2, dstH*2); mid != nil {
			if out := fastLanczosResize(mid, dstW, dstH); out != nil {
				return out
			}
			return imaging.Resize(mid, dstW, dstH, imaging.Lanczos)
		}
	}

	if out := fastLanczosResize(src, dstW, dstH); out != nil {
		return out
	}

	return imaging.Resize(src, dstW, dstH, imaging.Lanczos)
}

// parallelChunks runs workerFn across up to GOMAXPROCS workers pulling row
// chunks dynamically from a single atomic counter. This avoids both per-row
// channel contention and static-chunk tail latency while letting each worker
// reuse one pooled scratch buffer across all chunks it processes.
func parallelChunks(n int, totalWork int64, workerFn func(next func() (start, end int, ok bool))) {
	if n <= 0 {
		return
	}
	const minWorkPerWorker = 65536
	const minRowsPerWorker = 4

	workers := runtime.GOMAXPROCS(0)
	if workers <= 1 || n < minRowsPerWorker*2 || totalWork < minWorkPerWorker*2 {
		done := false
		workerFn(func() (int, int, bool) {
			if done {
				return 0, 0, false
			}
			done = true
			return 0, n, true
		})
		return
	}
	if maxByRows := n / minRowsPerWorker; workers > maxByRows {
		workers = maxByRows
	}
	if maxByWork := int(totalWork / minWorkPerWorker); workers > maxByWork {
		workers = maxByWork
	}
	if workers <= 1 {
		done := false
		workerFn(func() (int, int, bool) {
			if done {
				return 0, 0, false
			}
			done = true
			return 0, n, true
		})
		return
	}

	chunk := n / (workers * 4)
	if chunk < 4 {
		chunk = 4
	} else if chunk > 16 {
		chunk = 16
	}

	var next atomic.Int64
	pull := func() (int, int, bool) {
		start := int(next.Add(int64(chunk))) - chunk
		if start >= n {
			return 0, 0, false
		}
		end := start + chunk
		if end > n {
			end = n
		}
		return start, end, true
	}

	var wg sync.WaitGroup
	wg.Add(workers - 1)
	for w := 0; w < workers-1; w++ {
		go func() {
			defer wg.Done()
			workerFn(pull)
		}()
	}
	workerFn(pull)
	wg.Wait()
}

// boxSpan describes the exact continuous-box coverage of one output index with
// weights pre-normalized to sum to 1.0, eliminating per-pixel division while
// preserving mean brightness and periodic patterns without flooring bias.
type boxSpan struct {
	i0     int
	i1     int
	wFirst float32
	wMid   float32
	wLast  float32
}

func makeBoxSpans(srcLen, dstLen int) []boxSpan {
	spans := make([]boxSpan, dstLen)
	src64 := int64(srcLen)
	dst64 := int64(dstLen)
	invSrc := 1.0 / float64(srcLen)
	wMid := float32(float64(dstLen) * invSrc)

	for d := 0; d < dstLen; d++ {
		start := int64(d) * src64
		end := int64(d+1) * src64
		i0 := int(start / dst64)
		i1 := int((end - 1) / dst64)
		if i0 == i1 {
			spans[d] = boxSpan{i0: i0, i1: i1, wFirst: 1.0}
		} else {
			wFirst := float32(float64(int64(i0+1)*dst64-start) * invSrc)
			wLast := float32(float64(end-int64(i1)*dst64) * invSrc)
			spans[d] = boxSpan{
				i0:     i0,
				i1:     i1,
				wFirst: wFirst,
				wMid:   wMid,
				wLast:  wLast,
			}
		}
	}
	return spans
}

func ycbcrSubsampleShifts(ratio image.YCbCrSubsampleRatio) (xShift, yShift uint, ok bool) {
	switch ratio {
	case image.YCbCrSubsampleRatio444:
		return 0, 0, true
	case image.YCbCrSubsampleRatio422:
		return 1, 0, true
	case image.YCbCrSubsampleRatio420:
		return 1, 1, true
	case image.YCbCrSubsampleRatio440:
		return 0, 1, true
	default:
		return 0, 0, false
	}
}

// fastBoxDownscale performs parallel, exact coverage-weighted box-average
// downscaling directly from common decoded image types without converting the
// full source frame to NRGBA. Returns untyped nil for unsupported types,
// unsupported YCbCr subsampling ratios (e.g. 4:1:1, 4:1:0), or negative YCbCr
// origins so callers fall back cleanly without a typed-nil interface panic.
func fastBoxDownscale(src image.Image, dstW, dstH int) image.Image {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return nil
	}
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	if srcW < dstW || srcH < dstH {
		return nil
	}

	switch img := src.(type) {
	case *image.YCbCr:
		if out := fastBoxDownscaleYCbCr(img, dstW, dstH); out != nil {
			return out
		}
		return nil
	case *image.RGBA:
		if out := fastBoxDownscaleRGBA(img, dstW, dstH); out != nil {
			return out
		}
		return nil
	case *image.NRGBA:
		if out := fastBoxDownscaleNRGBA(img, dstW, dstH); out != nil {
			return out
		}
		return nil
	default:
		return nil
	}
}

func ycbcrClampU8(v int32) uint8 {
	if uint32(v)&0xff000000 == 0 {
		return uint8(v >> 16)
	}
	return uint8(^(v >> 31))
}

func ycbcrToRGBInline(y, cb, cr uint8) (uint8, uint8, uint8) {
	yy1 := int32(y) * 0x10101
	cb1 := int32(cb) - 128
	cr1 := int32(cr) - 128
	return ycbcrClampU8(yy1 + 91881*cr1),
		ycbcrClampU8(yy1 - 22554*cb1 - 46802*cr1),
		ycbcrClampU8(yy1 + 116130*cb1)
}

func fastBoxDownscaleYCbCr(src *image.YCbCr, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	if sb.Min.X < 0 || sb.Min.Y < 0 {
		return nil
	}
	xShift, yShift, ok := ycbcrSubsampleShifts(src.SubsampleRatio)
	if !ok {
		return nil
	}

	srcW, srcH := sb.Dx(), sb.Dy()
	// Chroma parity remainders (0 or 1) relative to the subimage's chroma origin,
	// avoiding absolute-coordinate multiplication overflow on huge origins (R2-17).
	xRem := sb.Min.X & ((1 << xShift) - 1)
	yRem := sb.Min.Y & ((1 << yShift) - 1)
	cLen := ((xRem + srcW - 1) >> xShift) + 1

	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	xSpans := makeBoxSpans(srcW, dstW)
	ySpans := makeBoxSpans(srcH, dstH)

	yStride, cStride := src.YStride, src.CStride
	yPix, cbPix, crPix := src.Y, src.Cb, src.Cr

	parallelChunks(dstH, int64(srcW)*int64(srcH), func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(dstW * 3)
		defer putF32Scratch(bufPtr)
		rowR := buf[:dstW]
		rowG := buf[dstW : dstW*2]
		rowB := buf[dstW*2 : dstW*3]

		for {
			dyStart, dyEnd, ok := next()
			if !ok {
				return
			}
			for dy := dyStart; dy < dyEnd; dy++ {
				clear(buf)

				ys := ySpans[dy]
				for sy := ys.i0; sy <= ys.i1; sy++ {
					wy := ys.wMid
					if sy == ys.i0 {
						wy = ys.wFirst
					} else if sy == ys.i1 {
						wy = ys.wLast
					}
					yRow := yPix[sy*yStride : sy*yStride+srcW]
					cy := (yRem + sy) >> yShift
					cOff := cy * cStride
					cbRow := cbPix[cOff : cOff+cLen]
					crRow := crPix[cOff : cOff+cLen]

					// Convert each sample to clipped [0..255] RGB before coverage weighting
					// so clipping and averaging preserve saturated colors (R2-13).
					if xShift == 0 {
						for dx := range xSpans {
							xs := &xSpans[dx]
							r0, g0, b0 := ycbcrToRGBInline(yRow[xs.i0], cbRow[xs.i0], crRow[xs.i0])
							hR := float32(r0) * xs.wFirst
							hG := float32(g0) * xs.wFirst
							hB := float32(b0) * xs.wFirst
							if xs.i1 > xs.i0 {
								if xs.i1 > xs.i0+1 {
									var mR, mG, mB uint32
									for sx := xs.i0 + 1; sx < xs.i1; sx++ {
										r, g, b := ycbcrToRGBInline(yRow[sx], cbRow[sx], crRow[sx])
										mR += uint32(r)
										mG += uint32(g)
										mB += uint32(b)
									}
									hR += float32(mR) * xs.wMid
									hG += float32(mG) * xs.wMid
									hB += float32(mB) * xs.wMid
								}
								r1, g1, b1 := ycbcrToRGBInline(yRow[xs.i1], cbRow[xs.i1], crRow[xs.i1])
								hR += float32(r1) * xs.wLast
								hG += float32(g1) * xs.wLast
								hB += float32(b1) * xs.wLast
							}
							rowR[dx] += hR * wy
							rowG[dx] += hG * wy
							rowB[dx] += hB * wy
						}
					} else {
						for dx := range xSpans {
							xs := &xSpans[dx]
							cx0 := (xRem + xs.i0) >> 1
							r0, g0, b0 := ycbcrToRGBInline(yRow[xs.i0], cbRow[cx0], crRow[cx0])
							hR := float32(r0) * xs.wFirst
							hG := float32(g0) * xs.wFirst
							hB := float32(b0) * xs.wFirst
							if xs.i1 > xs.i0 {
								if xs.i1 > xs.i0+1 {
									var mR, mG, mB uint32
									sx := xs.i0 + 1
									if (xRem+sx)&1 != 0 {
										cx := (xRem + sx) >> 1
										r, g, b := ycbcrToRGBInline(yRow[sx], cbRow[cx], crRow[cx])
										mR += uint32(r)
										mG += uint32(g)
										mB += uint32(b)
										sx++
									}
									cx := (xRem + sx) >> 1
									for ; sx+1 < xs.i1; sx += 2 {
										cb1 := int32(cbRow[cx]) - 128
										cr1 := int32(crRow[cx]) - 128
										cx++
										crR := 91881 * cr1
										cg := -22554*cb1 - 46802*cr1
										cbB := 116130 * cb1

										yy0 := int32(yRow[sx]) * 0x10101
										mR += uint32(ycbcrClampU8(yy0 + crR))
										mG += uint32(ycbcrClampU8(yy0 + cg))
										mB += uint32(ycbcrClampU8(yy0 + cbB))

										yy1 := int32(yRow[sx+1]) * 0x10101
										mR += uint32(ycbcrClampU8(yy1 + crR))
										mG += uint32(ycbcrClampU8(yy1 + cg))
										mB += uint32(ycbcrClampU8(yy1 + cbB))
									}
									if sx < xs.i1 {
										r, g, b := ycbcrToRGBInline(yRow[sx], cbRow[cx], crRow[cx])
										mR += uint32(r)
										mG += uint32(g)
										mB += uint32(b)
									}
									hR += float32(mR) * xs.wMid
									hG += float32(mG) * xs.wMid
									hB += float32(mB) * xs.wMid
								}
								cx1 := (xRem + xs.i1) >> 1
								r1, g1, b1 := ycbcrToRGBInline(yRow[xs.i1], cbRow[cx1], crRow[cx1])
								hR += float32(r1) * xs.wLast
								hG += float32(g1) * xs.wLast
								hB += float32(b1) * xs.wLast
							}
							rowR[dx] += hR * wy
							rowG[dx] += hG * wy
							rowB[dx] += hB * wy
						}
					}
				}

				dstRow := dst.Pix[dy*dst.Stride : dy*dst.Stride+dstW*4]
				for dx := 0; dx < dstW; dx++ {
					off := dx * 4
					d := dstRow[off : off+4 : off+4]
					d[0] = clampFloat32ToUint8(rowR[dx])
					d[1] = clampFloat32ToUint8(rowG[dx])
					d[2] = clampFloat32ToUint8(rowB[dx])
					d[3] = 255
				}
			}
		}
	})
	return dst
}

func fastBoxDownscaleRGBA(src *image.RGBA, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	xSpans := makeBoxSpans(srcW, dstW)
	ySpans := makeBoxSpans(srcH, dstH)

	stride := src.Stride
	pix := src.Pix

	parallelChunks(dstH, int64(srcW)*int64(srcH), func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(dstW * 4)
		defer putF32Scratch(bufPtr)
		rowR := buf[:dstW]
		rowG := buf[dstW : dstW*2]
		rowB := buf[dstW*2 : dstW*3]
		rowA := buf[dstW*3 : dstW*4]

		for {
			dyStart, dyEnd, ok := next()
			if !ok {
				return
			}
			for dy := dyStart; dy < dyEnd; dy++ {
				clear(buf)

				ys := ySpans[dy]
				for sy := ys.i0; sy <= ys.i1; sy++ {
					wy := ys.wMid
					if sy == ys.i0 {
						wy = ys.wFirst
					} else if sy == ys.i1 {
						wy = ys.wLast
					}
					sRow := pix[sy*stride : sy*stride+srcW*4]
					for dx := range xSpans {
						xs := &xSpans[dx]
						i0 := xs.i0 * 4
						p0 := sRow[i0 : i0+4 : i0+4]
						hR := float32(p0[0]) * xs.wFirst
						hG := float32(p0[1]) * xs.wFirst
						hB := float32(p0[2]) * xs.wFirst
						hA := float32(p0[3]) * xs.wFirst
						if xs.i1 > xs.i0 {
							if xs.i1 > xs.i0+1 {
								var mR, mG, mB, mA uint32
								mid := sRow[(xs.i0+1)*4 : xs.i1*4]
								for i := 0; i < len(mid); i += 4 {
									p := mid[i : i+4 : i+4]
									mR += uint32(p[0])
									mG += uint32(p[1])
									mB += uint32(p[2])
									mA += uint32(p[3])
								}
								hR += float32(mR) * xs.wMid
								hG += float32(mG) * xs.wMid
								hB += float32(mB) * xs.wMid
								hA += float32(mA) * xs.wMid
							}
							i1 := xs.i1 * 4
							p1 := sRow[i1 : i1+4 : i1+4]
							hR += float32(p1[0]) * xs.wLast
							hG += float32(p1[1]) * xs.wLast
							hB += float32(p1[2]) * xs.wLast
							hA += float32(p1[3]) * xs.wLast
						}
						rowR[dx] += hR * wy
						rowG[dx] += hG * wy
						rowB[dx] += hB * wy
						rowA[dx] += hA * wy
					}
				}

				dstRow := dst.Pix[dy*dst.Stride : dy*dst.Stride+dstW*4]
				for dx := 0; dx < dstW; dx++ {
					off := dx * 4
					d := dstRow[off : off+4 : off+4]
					d[0] = clampFloat32ToUint8(rowR[dx])
					d[1] = clampFloat32ToUint8(rowG[dx])
					d[2] = clampFloat32ToUint8(rowB[dx])
					d[3] = clampFloat32ToUint8(rowA[dx])
				}
			}
		}
	})
	return dst
}

func fastBoxDownscaleNRGBA(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	xSpans := makeBoxSpans(srcW, dstW)
	ySpans := makeBoxSpans(srcH, dstH)

	stride := src.Stride
	pix := src.Pix

	parallelChunks(dstH, int64(srcW)*int64(srcH), func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(dstW * 4)
		defer putF32Scratch(bufPtr)
		rowR := buf[:dstW]
		rowG := buf[dstW : dstW*2]
		rowB := buf[dstW*2 : dstW*3]
		rowA := buf[dstW*3 : dstW*4]

		for {
			dyStart, dyEnd, ok := next()
			if !ok {
				return
			}
			for dy := dyStart; dy < dyEnd; dy++ {
				clear(buf)

				ys := ySpans[dy]
				allOpaque := true
				for sy := ys.i0; sy <= ys.i1; sy++ {
					if !rowIsOpaque(pix[sy*stride : sy*stride+srcW*4]) {
						allOpaque = false
						break
					}
				}

				if allOpaque {
					for sy := ys.i0; sy <= ys.i1; sy++ {
						wy := ys.wMid
						if sy == ys.i0 {
							wy = ys.wFirst
						} else if sy == ys.i1 {
							wy = ys.wLast
						}
						sRow := pix[sy*stride : sy*stride+srcW*4]
						for dx := range xSpans {
							xs := &xSpans[dx]
							i0 := xs.i0 * 4
							p0 := sRow[i0 : i0+3 : i0+3]
							hR := float32(p0[0]) * xs.wFirst
							hG := float32(p0[1]) * xs.wFirst
							hB := float32(p0[2]) * xs.wFirst
							if xs.i1 > xs.i0 {
								if xs.i1 > xs.i0+1 {
									var mR, mG, mB uint32
									mid := sRow[(xs.i0+1)*4 : xs.i1*4]
									for i := 0; i < len(mid); i += 4 {
										p := mid[i : i+3 : i+3]
										mR += uint32(p[0])
										mG += uint32(p[1])
										mB += uint32(p[2])
									}
									hR += float32(mR) * xs.wMid
									hG += float32(mG) * xs.wMid
									hB += float32(mB) * xs.wMid
								}
								i1 := xs.i1 * 4
								p1 := sRow[i1 : i1+3 : i1+3]
								hR += float32(p1[0]) * xs.wLast
								hG += float32(p1[1]) * xs.wLast
								hB += float32(p1[2]) * xs.wLast
							}
							rowR[dx] += hR * wy
							rowG[dx] += hG * wy
							rowB[dx] += hB * wy
						}
					}

					dstRow := dst.Pix[dy*dst.Stride : dy*dst.Stride+dstW*4]
					for dx := 0; dx < dstW; dx++ {
						off := dx * 4
						d := dstRow[off : off+4 : off+4]
						d[0] = clampFloat32ToUint8(rowR[dx])
						d[1] = clampFloat32ToUint8(rowG[dx])
						d[2] = clampFloat32ToUint8(rowB[dx])
						d[3] = 255
					}
					continue
				}

				for sy := ys.i0; sy <= ys.i1; sy++ {
					wy := ys.wMid
					if sy == ys.i0 {
						wy = ys.wFirst
					} else if sy == ys.i1 {
						wy = ys.wLast
					}
					sRow := pix[sy*stride : sy*stride+srcW*4]
					for dx := range xSpans {
						xs := &xSpans[dx]
						i0 := xs.i0 * 4
						p0 := sRow[i0 : i0+4 : i0+4]
						aw0 := float32(p0[3]) * xs.wFirst
						hR := float32(p0[0]) * aw0
						hG := float32(p0[1]) * aw0
						hB := float32(p0[2]) * aw0
						hA := aw0
						if xs.i1 > xs.i0 {
							if xs.i1 > xs.i0+1 {
								var mR, mG, mB, mA uint64
								mid := sRow[(xs.i0+1)*4 : xs.i1*4]
								for i := 0; i < len(mid); i += 4 {
									p := mid[i : i+4 : i+4]
									a := uint64(p[3])
									mR += uint64(p[0]) * a
									mG += uint64(p[1]) * a
									mB += uint64(p[2]) * a
									mA += a
								}
								hR += float32(mR) * xs.wMid
								hG += float32(mG) * xs.wMid
								hB += float32(mB) * xs.wMid
								hA += float32(mA) * xs.wMid
							}
							i1 := xs.i1 * 4
							p1 := sRow[i1 : i1+4 : i1+4]
							aw1 := float32(p1[3]) * xs.wLast
							hR += float32(p1[0]) * aw1
							hG += float32(p1[1]) * aw1
							hB += float32(p1[2]) * aw1
							hA += aw1
						}
						rowR[dx] += hR * wy
						rowG[dx] += hG * wy
						rowB[dx] += hB * wy
						rowA[dx] += hA * wy
					}
				}

				dstRow := dst.Pix[dy*dst.Stride : dy*dst.Stride+dstW*4]
				for dx := 0; dx < dstW; dx++ {
					sumA := rowA[dx]
					if sumA > 0 {
						invA := 1.0 / sumA
						off := dx * 4
						d := dstRow[off : off+4 : off+4]
						d[0] = clampFloat32ToUint8(rowR[dx] * invA)
						d[1] = clampFloat32ToUint8(rowG[dx] * invA)
						d[2] = clampFloat32ToUint8(rowB[dx] * invA)
						d[3] = clampFloat32ToUint8(sumA)
					}
				}
			}
		}
	})
	return dst
}

type lanczosTap struct {
	begin int
	w     []float32
}

func lanczos3Kernel(x float64) float64 {
	x = math.Abs(x)
	if x >= 3.0 {
		return 0
	}
	if x == 0 {
		return 1.0
	}
	px := math.Pi * x
	px3 := px / 3.0
	return (math.Sin(px) / px) * (math.Sin(px3) / px3)
}

func precomputeLanczosTaps(dstSize, srcSize int) []lanczosTap {
	du := float64(srcSize) / float64(dstSize)
	scale := du
	if scale < 1.0 {
		scale = 1.0
	}
	ru := math.Ceil(scale * 3.0)

	taps := make([]lanczosTap, dstSize)
	maxTaps := int(ru)*2 + 3
	backing := make([]float32, 0, dstSize*maxTaps)
	raw := make([]float64, 0, maxTaps)

	for v := 0; v < dstSize; v++ {
		fu := (float64(v)+0.5)*du - 0.5
		begin := int(math.Ceil(fu - ru))
		if begin < 0 {
			begin = 0
		}
		end := int(math.Floor(fu + ru))
		if end > srcSize-1 {
			end = srcSize - 1
		}

		raw = raw[:0]
		var sum float64
		for u := begin; u <= end; u++ {
			w := lanczos3Kernel((float64(u) - fu) / scale)
			raw = append(raw, w)
			sum += w
		}

		firstNZ := 0
		for firstNZ < len(raw) && raw[firstNZ] == 0 {
			firstNZ++
		}
		lastNZ := len(raw) - 1
		for lastNZ >= firstNZ && raw[lastNZ] == 0 {
			lastNZ--
		}
		if firstNZ > lastNZ || sum == 0 {
			continue
		}

		begin += firstNZ
		raw = raw[firstNZ : lastNZ+1]
		invSum := 1.0 / sum
		start := len(backing)
		for _, w := range raw {
			backing = append(backing, float32(w*invSum))
		}
		taps[v] = lanczosTap{
			begin: begin,
			w:     backing[start:],
		}
	}
	return taps
}

func clampFloat32ToUint8(x float32) uint8 {
	if x <= 0 {
		return 0
	}
	v := int32(x + 0.5)
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

// fastLanczosResize performs parallel, cache-friendly separable Lanczos-3
// resampling directly on *image.YCbCr (444/422/420/440, non-negative origin),
// *image.NRGBA, and *image.RGBA. Returns untyped nil for unsupported formats
// so the caller falls back to imaging.Resize.
func fastLanczosResize(src image.Image, dstW, dstH int) image.Image {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return nil
	}
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}
	if srcW == dstW && srcH == dstH {
		return nil
	}

	switch img := src.(type) {
	case *image.YCbCr:
		if sb.Min.X < 0 || sb.Min.Y < 0 {
			return nil
		}
		xShift, yShift, ok := ycbcrSubsampleShifts(img.SubsampleRatio)
		if !ok {
			return nil
		}
		return fastLanczosResizeYCbCr(img, dstW, dstH, xShift, yShift)
	case *image.NRGBA:
		return fastLanczosResizeNRGBA(img, dstW, dstH)
	case *image.RGBA:
		return fastLanczosResizeRGBA(img, dstW, dstH)
	default:
		return nil
	}
}

func fastLanczosResizeYCbCr(src *image.YCbCr, dstW, dstH int, xShift, yShift uint) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	xRem := sb.Min.X & ((1 << xShift) - 1)
	yRem := sb.Min.Y & ((1 << yShift) - 1)

	if srcW == dstW {
		return lanczosVerticalYCbCr(src, dstH, xShift, yShift)
	}

	cLen := ((xRem + srcW - 1) >> xShift) + 1
	tapsX := precomputeLanczosTaps(dstW, srcW)
	mid := image.NewNRGBA(image.Rect(0, 0, dstW, srcH))
	avgTaps := int64(len(tapsX[dstW/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}
	parallelChunks(srcH, int64(dstW)*int64(srcH)*avgTaps, func(next func() (int, int, bool)) {
		bufPtr, rgbBuf := getByteScratch(srcW * 4)
		defer putByteScratch(bufPtr)
		for {
			yStart, yEnd, ok := next()
			if !ok {
				return
			}
			for y := yStart; y < yEnd; y++ {
				yRow := src.Y[y*src.YStride : y*src.YStride+srcW]
				cy := (yRem + y) >> yShift
				cOff := cy * src.CStride
				cbRow := src.Cb[cOff : cOff+cLen]
				crRow := src.Cr[cOff : cOff+cLen]
				convertYCbCrRowToRGBA(yRow, cbRow, crRow, rgbBuf, srcW, xRem, xShift)
				lanczosHorizontalOpaqueRow(rgbBuf, mid.Pix[y*mid.Stride:y*mid.Stride+dstW*4], tapsX)
			}
		}
	})

	if srcH == dstH {
		return mid
	}
	return lanczosVerticalOpaque(mid, dstH)
}

func lanczosVerticalYCbCr(src *image.YCbCr, dstH int, xShift, yShift uint) *image.NRGBA {
	sb := src.Bounds()
	w, srcH := sb.Dx(), sb.Dy()
	xRem := sb.Min.X & ((1 << xShift) - 1)
	yRem := sb.Min.Y & ((1 << yShift) - 1)
	cLen := ((xRem + w - 1) >> xShift) + 1

	tapsY := precomputeLanczosTaps(dstH, srcH)
	dst := image.NewNRGBA(image.Rect(0, 0, w, dstH))

	avgTaps := int64(len(tapsY[dstH/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}

	parallelChunks(dstH, int64(w)*int64(dstH)*avgTaps, func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(w * 3)
		defer putF32Scratch(bufPtr)
		accR := buf[:w]
		accG := buf[w : w*2]
		accB := buf[w*2 : w*3]

		for {
			yStart, yEnd, ok := next()
			if !ok {
				return
			}
			for y := yStart; y < yEnd; y++ {
				clear(buf)

				tap := &tapsY[y]
				for k, weight := range tap.w {
					sy := tap.begin + k
					yRow := src.Y[sy*src.YStride : sy*src.YStride+w]
					cy := (yRem + sy) >> yShift
					cOff := cy * src.CStride
					cbRow := src.Cb[cOff : cOff+cLen]
					crRow := src.Cr[cOff : cOff+cLen]
					accumulateYCbCrRowWeighted(yRow, cbRow, crRow, accR, accG, accB, w, xRem, xShift, weight)
				}

				dRow := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
				for x := 0; x < w; x++ {
					d := dRow[x*4 : x*4+4 : x*4+4]
					d[0] = clampFloat32ToUint8(accR[x])
					d[1] = clampFloat32ToUint8(accG[x])
					d[2] = clampFloat32ToUint8(accB[x])
					d[3] = 255
				}
			}
		}
	})
	return dst
}

func accumulateYCbCrRowWeighted(yRow, cbRow, crRow []uint8, accR, accG, accB []float32, w, xRem int, xShift uint, weight float32) {
	if xShift == 0 {
		for x := 0; x < w; x++ {
			r, g, b := ycbcrToRGBInline(yRow[x], cbRow[x], crRow[x])
			accR[x] += float32(r) * weight
			accG[x] += float32(g) * weight
			accB[x] += float32(b) * weight
		}
		return
	}

	x := 0
	if xRem != 0 && w > 0 {
		r, g, b := ycbcrToRGBInline(yRow[0], cbRow[0], crRow[0])
		accR[0] += float32(r) * weight
		accG[0] += float32(g) * weight
		accB[0] += float32(b) * weight
		x = 1
	}
	cx := (xRem + x) >> 1
	for ; x+1 < w; x += 2 {
		cb1 := int32(cbRow[cx]) - 128
		cr1 := int32(crRow[cx]) - 128
		cx++
		crR := 91881 * cr1
		cg := -22554*cb1 - 46802*cr1
		cbB := 116130 * cb1

		yy0 := int32(yRow[x]) * 0x10101
		accR[x] += float32(ycbcrClampU8(yy0+crR)) * weight
		accG[x] += float32(ycbcrClampU8(yy0+cg)) * weight
		accB[x] += float32(ycbcrClampU8(yy0+cbB)) * weight

		yy1 := int32(yRow[x+1]) * 0x10101
		accR[x+1] += float32(ycbcrClampU8(yy1+crR)) * weight
		accG[x+1] += float32(ycbcrClampU8(yy1+cg)) * weight
		accB[x+1] += float32(ycbcrClampU8(yy1+cbB)) * weight
	}
	if x < w {
		r, g, b := ycbcrToRGBInline(yRow[x], cbRow[cx], crRow[cx])
		accR[x] += float32(r) * weight
		accG[x] += float32(g) * weight
		accB[x] += float32(b) * weight
	}
}

func convertYCbCrRowToRGBA(yRow, cbRow, crRow, dst []uint8, srcW, xRem int, xShift uint) {
	if xShift == 0 {
		for x := 0; x < srcW; x++ {
			r, g, b := ycbcrToRGBInline(yRow[x], cbRow[x], crRow[x])
			off := x * 4
			d := dst[off : off+4 : off+4]
			d[0] = r
			d[1] = g
			d[2] = b
			d[3] = 255
		}
		return
	}

	x := 0
	if xRem != 0 && srcW > 0 {
		r, g, b := ycbcrToRGBInline(yRow[0], cbRow[0], crRow[0])
		d := dst[:4:4]
		d[0] = r
		d[1] = g
		d[2] = b
		d[3] = 255
		x = 1
	}
	cx := (xRem + x) >> 1
	for ; x+1 < srcW; x += 2 {
		cb1 := int32(cbRow[cx]) - 128
		cr1 := int32(crRow[cx]) - 128
		cx++
		crR := 91881 * cr1
		cg := -22554*cb1 - 46802*cr1
		cbB := 116130 * cb1

		yy0 := int32(yRow[x]) * 0x10101
		off := x * 4
		d := dst[off : off+8 : off+8]
		d[0] = ycbcrClampU8(yy0 + crR)
		d[1] = ycbcrClampU8(yy0 + cg)
		d[2] = ycbcrClampU8(yy0 + cbB)
		d[3] = 255

		yy1 := int32(yRow[x+1]) * 0x10101
		d[4] = ycbcrClampU8(yy1 + crR)
		d[5] = ycbcrClampU8(yy1 + cg)
		d[6] = ycbcrClampU8(yy1 + cbB)
		d[7] = 255
	}
	if x < srcW {
		r, g, b := ycbcrToRGBInline(yRow[x], cbRow[cx], crRow[cx])
		off := x * 4
		d := dst[off : off+4 : off+4]
		d[0] = r
		d[1] = g
		d[2] = b
		d[3] = 255
	}
}

func fastLanczosResizeNRGBA(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()

	if srcW == dstW {
		if isNRGBAOpaque(src) {
			return lanczosVerticalOpaque(src, dstH)
		}
		return lanczosVerticalAlpha(src, dstH)
	}

	tapsX := precomputeLanczosTaps(dstW, srcW)
	mid := image.NewNRGBA(image.Rect(0, 0, dstW, srcH))
	avgTaps := int64(len(tapsX[dstW/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}

	var hasAlpha atomic.Bool
	parallelChunks(srcH, int64(dstW)*int64(srcH)*avgTaps, func(next func() (int, int, bool)) {
		localAlpha := false
		for {
			yStart, yEnd, ok := next()
			if !ok {
				break
			}
			for y := yStart; y < yEnd; y++ {
				sRow := src.Pix[y*src.Stride : y*src.Stride+srcW*4]
				dRow := mid.Pix[y*mid.Stride : y*mid.Stride+dstW*4]
				if rowIsOpaque(sRow) {
					lanczosHorizontalOpaqueRow(sRow, dRow, tapsX)
				} else {
					localAlpha = true
					lanczosHorizontalNRGBARow(sRow, dRow, tapsX)
				}
			}
		}
		if localAlpha {
			hasAlpha.Store(true)
		}
	})

	if srcH == dstH {
		return mid
	}
	if !hasAlpha.Load() {
		return lanczosVerticalOpaque(mid, dstH)
	}
	return lanczosVerticalAlpha(mid, dstH)
}

func fastLanczosResizeRGBA(src *image.RGBA, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()

	if srcW == dstW {
		if pixIsOpaque(src.Pix, src.Stride, srcW, srcH) {
			return lanczosVerticalOpaquePix(src.Pix, src.Stride, srcW, srcH, dstH)
		}
		return lanczosVerticalRGBAAlpha(src, dstH)
	}

	tapsX := precomputeLanczosTaps(dstW, srcW)
	mid := image.NewNRGBA(image.Rect(0, 0, dstW, srcH))
	avgTaps := int64(len(tapsX[dstW/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}

	var hasAlpha atomic.Bool
	parallelChunks(srcH, int64(dstW)*int64(srcH)*avgTaps, func(next func() (int, int, bool)) {
		localAlpha := false
		for {
			yStart, yEnd, ok := next()
			if !ok {
				break
			}
			for y := yStart; y < yEnd; y++ {
				sRow := src.Pix[y*src.Stride : y*src.Stride+srcW*4]
				dRow := mid.Pix[y*mid.Stride : y*mid.Stride+dstW*4]
				if rowIsOpaque(sRow) {
					lanczosHorizontalOpaqueRow(sRow, dRow, tapsX)
				} else {
					localAlpha = true
					lanczosHorizontalRGBARow(sRow, dRow, tapsX)
				}
			}
		}
		if localAlpha {
			hasAlpha.Store(true)
		}
	})

	if srcH == dstH {
		return mid
	}
	if !hasAlpha.Load() {
		return lanczosVerticalOpaque(mid, dstH)
	}
	return lanczosVerticalAlpha(mid, dstH)
}

func rowIsOpaque(row []uint8) bool {
	const alphaMask = uint64(0xff000000ff000000)
	i := 0
	for ; i+8 <= len(row); i += 8 {
		if binary.LittleEndian.Uint64(row[i:i+8])&alphaMask != alphaMask {
			return false
		}
	}
	for ; i+4 <= len(row); i += 4 {
		if row[i+3] != 255 {
			return false
		}
	}
	return true
}

func pixIsOpaque(pix []uint8, stride, w, h int) bool {
	for y := 0; y < h; y++ {
		if !rowIsOpaque(pix[y*stride : y*stride+w*4]) {
			return false
		}
	}
	return true
}

func isNRGBAOpaque(img *image.NRGBA) bool {
	sb := img.Bounds()
	return pixIsOpaque(img.Pix, img.Stride, sb.Dx(), sb.Dy())
}

func lanczosHorizontalOpaqueRow(src, dst []uint8, taps []lanczosTap) {
	for x := range taps {
		tap := &taps[x]
		ws := tap.w
		n := len(ws)
		if n == 0 {
			continue
		}
		s := src[tap.begin*4 : (tap.begin+n)*4]
		var r, g, b float32
		for k, w := range ws {
			off := k * 4
			p := s[off : off+3 : off+3]
			r += float32(p[0]) * w
			g += float32(p[1]) * w
			b += float32(p[2]) * w
		}
		j := x * 4
		d := dst[j : j+4 : j+4]
		d[0] = clampFloat32ToUint8(r)
		d[1] = clampFloat32ToUint8(g)
		d[2] = clampFloat32ToUint8(b)
		d[3] = 255
	}
}

func lanczosHorizontalNRGBARow(src, dst []uint8, taps []lanczosTap) {
	for x := range taps {
		tap := &taps[x]
		ws := tap.w
		n := len(ws)
		if n == 0 {
			continue
		}
		s := src[tap.begin*4 : (tap.begin+n)*4]
		var r, g, b, a float32
		for k, w := range ws {
			off := k * 4
			p := s[off : off+4 : off+4]
			aw := float32(p[3]) * w
			r += float32(p[0]) * aw
			g += float32(p[1]) * aw
			b += float32(p[2]) * aw
			a += aw
		}
		j := x * 4
		d := dst[j : j+4 : j+4]
		if a > 0 {
			aInv := 1.0 / a
			d[0] = clampFloat32ToUint8(r * aInv)
			d[1] = clampFloat32ToUint8(g * aInv)
			d[2] = clampFloat32ToUint8(b * aInv)
			d[3] = clampFloat32ToUint8(a)
		} else {
			d[0], d[1], d[2], d[3] = 0, 0, 0, 0
		}
	}
}

func lanczosHorizontalRGBARow(src, dst []uint8, taps []lanczosTap) {
	for x := range taps {
		tap := &taps[x]
		ws := tap.w
		n := len(ws)
		if n == 0 {
			continue
		}
		s := src[tap.begin*4 : (tap.begin+n)*4]
		var r, g, b, a float32
		for k, w := range ws {
			off := k * 4
			p := s[off : off+4 : off+4]
			if p[3] != 0 {
				r += float32(p[0]) * w
				g += float32(p[1]) * w
				b += float32(p[2]) * w
				a += float32(p[3]) * w
			}
		}
		j := x * 4
		d := dst[j : j+4 : j+4]
		if a > 0 {
			scale := 255.0 / a
			d[0] = clampFloat32ToUint8(r * scale)
			d[1] = clampFloat32ToUint8(g * scale)
			d[2] = clampFloat32ToUint8(b * scale)
			d[3] = clampFloat32ToUint8(a)
		} else {
			d[0], d[1], d[2], d[3] = 0, 0, 0, 0
		}
	}
}

func lanczosVerticalOpaque(src *image.NRGBA, dstH int) *image.NRGBA {
	sb := src.Bounds()
	return lanczosVerticalOpaquePix(src.Pix, src.Stride, sb.Dx(), sb.Dy(), dstH)
}

func lanczosVerticalOpaquePix(pix []uint8, stride, w, srcH, dstH int) *image.NRGBA {
	tapsY := precomputeLanczosTaps(dstH, srcH)
	dst := image.NewNRGBA(image.Rect(0, 0, w, dstH))

	avgTaps := int64(len(tapsY[dstH/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}

	parallelChunks(dstH, int64(w)*int64(dstH)*avgTaps, func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(w * 3)
		defer putF32Scratch(bufPtr)
		accR := buf[:w]
		accG := buf[w : w*2]
		accB := buf[w*2 : w*3]

		for {
			yStart, yEnd, ok := next()
			if !ok {
				return
			}
			for y := yStart; y < yEnd; y++ {
				clear(buf)

				tap := &tapsY[y]
				for k, weight := range tap.w {
					sRow := pix[(tap.begin+k)*stride : (tap.begin+k)*stride+w*4]
					for x := 0; x < w; x++ {
						p := sRow[x*4 : x*4+3 : x*4+3]
						accR[x] += float32(p[0]) * weight
						accG[x] += float32(p[1]) * weight
						accB[x] += float32(p[2]) * weight
					}
				}

				dRow := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
				for x := 0; x < w; x++ {
					d := dRow[x*4 : x*4+4 : x*4+4]
					d[0] = clampFloat32ToUint8(accR[x])
					d[1] = clampFloat32ToUint8(accG[x])
					d[2] = clampFloat32ToUint8(accB[x])
					d[3] = 255
				}
			}
		}
	})
	return dst
}

func lanczosVerticalRGBAAlpha(src *image.RGBA, dstH int) *image.NRGBA {
	sb := src.Bounds()
	w, srcH := sb.Dx(), sb.Dy()
	tapsY := precomputeLanczosTaps(dstH, srcH)
	dst := image.NewNRGBA(image.Rect(0, 0, w, dstH))

	avgTaps := int64(len(tapsY[dstH/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}

	parallelChunks(dstH, int64(w)*int64(dstH)*avgTaps, func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(w * 4)
		defer putF32Scratch(bufPtr)
		accR := buf[:w]
		accG := buf[w : w*2]
		accB := buf[w*2 : w*3]
		accA := buf[w*3 : w*4]

		for {
			yStart, yEnd, ok := next()
			if !ok {
				return
			}
			for y := yStart; y < yEnd; y++ {
				clear(buf)

				tap := &tapsY[y]
				for k, weight := range tap.w {
					sRow := src.Pix[(tap.begin+k)*src.Stride : (tap.begin+k)*src.Stride+w*4]
					for x := 0; x < w; x++ {
						p := sRow[x*4 : x*4+4 : x*4+4]
						if p[3] != 0 {
							accR[x] += float32(p[0]) * weight
							accG[x] += float32(p[1]) * weight
							accB[x] += float32(p[2]) * weight
							accA[x] += float32(p[3]) * weight
						}
					}
				}

				dRow := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
				for x := 0; x < w; x++ {
					a := accA[x]
					d := dRow[x*4 : x*4+4 : x*4+4]
					if a > 0 {
						scale := 255.0 / a
						d[0] = clampFloat32ToUint8(accR[x] * scale)
						d[1] = clampFloat32ToUint8(accG[x] * scale)
						d[2] = clampFloat32ToUint8(accB[x] * scale)
						d[3] = clampFloat32ToUint8(a)
					} else {
						d[0], d[1], d[2], d[3] = 0, 0, 0, 0
					}
				}
			}
		}
	})
	return dst
}

func lanczosVerticalAlpha(src *image.NRGBA, dstH int) *image.NRGBA {
	sb := src.Bounds()
	w, srcH := sb.Dx(), sb.Dy()
	tapsY := precomputeLanczosTaps(dstH, srcH)
	dst := image.NewNRGBA(image.Rect(0, 0, w, dstH))

	avgTaps := int64(len(tapsY[dstH/2].w))
	if avgTaps < 1 {
		avgTaps = 1
	}

	parallelChunks(dstH, int64(w)*int64(dstH)*avgTaps, func(next func() (int, int, bool)) {
		bufPtr, buf := getF32Scratch(w * 4)
		defer putF32Scratch(bufPtr)
		accR := buf[:w]
		accG := buf[w : w*2]
		accB := buf[w*2 : w*3]
		accA := buf[w*3 : w*4]

		for {
			yStart, yEnd, ok := next()
			if !ok {
				return
			}
			for y := yStart; y < yEnd; y++ {
				clear(buf)

				tap := &tapsY[y]
				for k, weight := range tap.w {
					sRow := src.Pix[(tap.begin+k)*src.Stride : (tap.begin+k)*src.Stride+w*4]
					for x := 0; x < w; x++ {
						p := sRow[x*4 : x*4+4 : x*4+4]
						aw := float32(p[3]) * weight
						accR[x] += float32(p[0]) * aw
						accG[x] += float32(p[1]) * aw
						accB[x] += float32(p[2]) * aw
						accA[x] += aw
					}
				}

				dRow := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
				for x := 0; x < w; x++ {
					a := accA[x]
					d := dRow[x*4 : x*4+4 : x*4+4]
					if a > 0 {
						aInv := 1.0 / a
						d[0] = clampFloat32ToUint8(accR[x] * aInv)
						d[1] = clampFloat32ToUint8(accG[x] * aInv)
						d[2] = clampFloat32ToUint8(accB[x] * aInv)
						d[3] = clampFloat32ToUint8(a)
					} else {
						d[0], d[1], d[2], d[3] = 0, 0, 0, 0
					}
				}
			}
		}
	})
	return dst
}

// hasPixels reports whether an encoded image decodes to a non-empty raster.
// Used as the invariant guarding every Preview row we persist.
func hasPixels(data []byte) bool {
	w, h, err := decodeImageDimensions(data)
	return err == nil && w > 0 && h > 0
}

// svgIntrinsicDimensions reads an SVG's natural size from its viewBox (or its
// width/height attributes, which preprocessSVG normalises into one).
//
// The upload path computes dimensions with a Go image decoder, which cannot
// read SVG, so every SVG landed in the database with Width=0/Height=0. That
// unknown aspect is the trigger condition for the preview cache poisoning, so
// recording real dimensions removes the whole class for new uploads.
func svgIntrinsicDimensions(data []byte) (uint, uint, bool) {
	icon, err := oksvg.ReadIconStream(bytes.NewReader(preprocessSVG(data)))
	if err != nil {
		return 0, 0, false
	}

	w, h := icon.ViewBox.W, icon.ViewBox.H
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}

	// Guard against absurd viewBoxes overflowing the uint conversion.
	const maxSVGDimension = 1 << 20
	if w > maxSVGDimension || h > maxSVGDimension {
		return 0, 0, false
	}

	return uint(math.Round(w)), uint(math.Round(h)), true
}

// svgIntrinsicDimensionsFromReader is the streaming form used by the upload
// path, which holds an io.Reader rather than the whole payload.
func svgIntrinsicDimensionsFromReader(r io.Reader) (uint, uint, bool) {
	// SVGs are text; cap the read so a hostile upload cannot exhaust memory
	// here. Anything larger than this has a viewBox in its first bytes anyway.
	const maxSVGRead = 8 << 20
	data, err := io.ReadAll(io.LimitReader(r, maxSVGRead))
	if err != nil {
		return 0, 0, false
	}
	return svgIntrinsicDimensions(data)
}
