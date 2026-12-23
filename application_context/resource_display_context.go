package application_context

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/disintegration/imaging"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"gorm.io/gorm"

	"mahresources/contracts"
	"mahresources/models"
)

// GET /v1/resource/display converts the image types a browser may not decode
// (TIFF, HEIC/HEIF, PSD, JPEG XL, JPEG 2000, BMP, AVIF) into a JPEG or PNG whose
// long edge is at most 2560 px, for the lightbox's "Converted preview". Go's own
// decoders take TIFF and BMP first; every other type, and a TIFF or BMP Go
// rejects, goes to ImageMagick. See docs/plans/2026-12-17-lightbox-media-compat.md,
// section C.

const (
	displayMaxFileBytes = 200 << 20
	// displayMaxPixels bounds any source, measured before it is decoded.
	displayMaxPixels = 200_000_000
	// displayMaxEdge is the longest edge of the converted copy.
	displayMaxEdge       = 2560
	displayJPEGQuality   = 85
	displayMagickLimit   = 30 * time.Second
	displayMaxConcurrent = 2
	// displayMaxOutput bounds the PNG ImageMagick may write back: a 2560 px image
	// is far below it, so only a runaway reaches it.
	displayMaxOutput = 128 << 20
)

// displayMaxGoDecodedBytes bounds the full-size decode Go makes, measured from
// the header as pixels times the bytes the source's color model needs (RGBA 4,
// RGBA64 8, Gray16 2, CMYK 4). A conversion also holds the file itself (up to
// displayMaxFileBytes) and, past displayMaxEdge, the scaled copy, so one
// conversion peaks near file + 2 x this budget, and displayMaxConcurrent of them
// run at once. A source over the budget is not refused: it goes to ImageMagick,
// which runs with -limit memory in its own process and enforces displayMaxPixels.
// A variable only so a test can lower it.
var displayMaxGoDecodedBytes int64 = 128 << 20

// displaySlots is the process-wide conversion semaphore.
var displaySlots = make(chan struct{}, displayMaxConcurrent)

// displayCoders maps a stored content type to the ImageMagick coder that reads
// it. The coder is always spelled out in the argument (tiff:-), so ImageMagick
// never sniffs the bytes and an MVG, MSL, SVG or text payload under an image
// content type cannot select its own coder. A type outside this table is never
// handed to ImageMagick.
var displayCoders = map[string]string{
	"image/tiff":                "tiff",
	"image/heic":                "heic",
	"image/heif":                "heic",
	"image/vnd.adobe.photoshop": "psd",
	"image/x-photoshop":         "psd",
	"image/jxl":                 "jxl",
	"image/jp2":                 "jp2",
	"image/avif":                "avif",
	"image/bmp":                 "bmp",
}

// displayCoder returns the ImageMagick coder for a content type.
func displayCoder(contentType string) (string, bool) {
	coder, ok := displayCoders[models.BaseContentType(contentType)]
	return coder, ok
}

func isDisplayCoder(coder string) bool {
	for _, c := range displayCoders {
		if c == coder {
			return true
		}
	}
	return false
}

// imageMagickLimitArgs are the resource limits on every ImageMagick call.
func imageMagickLimitArgs() []string {
	return []string{
		"-limit", "memory", "256MiB",
		"-limit", "map", "512MiB",
		"-limit", "disk", "1GiB",
		"-limit", "area", "128MP",
		"-limit", "time", "30",
		"-limit", "thread", "2",
	}
}

// imageMagickProbeArgs are the arguments after the identify command: the pixel
// size and orientation of the first frame, read from the header only.
func imageMagickProbeArgs(coder string) ([]string, error) {
	if !isDisplayCoder(coder) {
		return nil, fmt.Errorf("refusing ImageMagick coder %q", coder)
	}
	args := imageMagickLimitArgs()
	args = append(args, "-ping", "-format", "%w %h %[orientation]", coder+":-[0]")
	return args, nil
}

// imageMagickConvertArgs are the arguments after the convert command: the first
// frame, upright, as 8-bit sRGB no larger than displayMaxEdge, as PNG on stdout.
func imageMagickConvertArgs(coder string) ([]string, error) {
	if !isDisplayCoder(coder) {
		return nil, fmt.Errorf("refusing ImageMagick coder %q", coder)
	}
	args := imageMagickLimitArgs()
	args = append(args,
		coder+":-[0]",
		"-auto-orient",
		"-colorspace", "sRGB",
		"-depth", "8",
		"-resize", fmt.Sprintf("%dx%d>", displayMaxEdge, displayMaxEdge),
		"png:-",
	)
	return args, nil
}

// imageMagickBinaries finds ImageMagick the way decodeWithImageMagick does:
// `magick` (version 7, with `magick identify`), else version 6's `convert` and
// `identify`.
func imageMagickBinaries() (convert, identify []string, err error) {
	if p, lookErr := exec.LookPath("magick"); lookErr == nil {
		return []string{p}, []string{p, "identify"}, nil
	}
	c, cErr := exec.LookPath("convert")
	i, iErr := exec.LookPath("identify")
	if cErr == nil && iErr == nil {
		return []string{c}, []string{i}, nil
	}
	return nil, nil, errors.New("ImageMagick is not installed")
}

func displayUnprocessable(format string, args ...any) error {
	return contracts.NewDisplayError(http.StatusUnprocessableEntity, format, args...)
}

// ResolveDisplaySource implements contracts.ResourceDisplayConverter.
func (ctx *MahresourcesContext) ResolveDisplaySource(resourceID, versionID uint) (*contracts.DisplaySource, error) {
	notFound := contracts.NewDisplayError(http.StatusNotFound, "resource not found")
	resource, err := ctx.GetResourceByID(resourceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFound
		}
		return nil, err
	}

	src := &contracts.DisplaySource{
		Hash:            resource.Hash,
		ContentType:     resource.ContentType,
		StorageLocation: resource.StorageLocation,
		Location:        resource.GetCleanLocation(),
		FileSize:        resource.FileSize,
	}
	rawLocation := resource.Location
	if versionID != 0 {
		version, vErr := ctx.GetVersion(versionID)
		if vErr != nil {
			if errors.Is(vErr, gorm.ErrRecordNotFound) {
				return nil, notFound
			}
			return nil, vErr
		}
		if version.ResourceID != resource.ID {
			return nil, notFound
		}
		src = &contracts.DisplaySource{
			Hash:            version.Hash,
			ContentType:     version.ContentType,
			StorageLocation: version.StorageLocation,
			Location:        version.Location,
			FileSize:        version.FileSize,
		}
		rawLocation = version.Location
	}

	// Private storage is never served by resource ID, and this route reads the
	// file itself rather than redirecting to a guarded /files/ path.
	if ctx.StoredLocationIsPrivate(src.StorageLocation, rawLocation) {
		return nil, notFound
	}

	base := models.BaseContentType(src.ContentType)
	if _, ok := displayCoder(base); !ok {
		return nil, contracts.NewDisplayError(http.StatusUnsupportedMediaType,
			"%q is not a type that needs converting for display", base)
	}
	return src, nil
}

// ConvertForDisplay implements contracts.ResourceDisplayConverter.
func (ctx *MahresourcesContext) ConvertForDisplay(reqCtx context.Context, src *contracts.DisplaySource) (*contracts.DisplayImage, error) {
	coder, ok := displayCoder(src.ContentType)
	if !ok {
		return nil, contracts.NewDisplayError(http.StatusUnsupportedMediaType, "%q is not convertible", src.ContentType)
	}
	if src.FileSize > displayMaxFileBytes {
		return nil, displayUnprocessable("file is larger than %d MB", displayMaxFileBytes>>20)
	}

	select {
	case displaySlots <- struct{}{}:
		defer func() { <-displaySlots }()
	case <-reqCtx.Done():
		return nil, reqCtx.Err()
	}

	fs, err := ctx.GetFsForStorageLocation(src.StorageLocation)
	if err != nil {
		return nil, err
	}
	info, err := fs.Stat(src.Location)
	if err != nil {
		return nil, contracts.NewDisplayError(http.StatusNotFound, "file not found")
	}
	if info.Size() > displayMaxFileBytes {
		return nil, displayUnprocessable("file is larger than %d MB", displayMaxFileBytes>>20)
	}
	open := func() (io.ReadCloser, error) {
		f, openErr := fs.Open(src.Location)
		if openErr != nil {
			return nil, contracts.NewDisplayError(http.StatusNotFound, "file not found")
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(f, displayMaxFileBytes+1), f}, nil
	}

	if coder == "tiff" || coder == "bmp" {
		rc, openErr := open()
		if openErr != nil {
			return nil, openErr
		}
		data, readErr := io.ReadAll(rc)
		rc.Close()
		if readErr != nil {
			return nil, readErr
		}
		out, goErr := displayWithGo(coder, data)
		if goErr == nil {
			return out, nil
		}
		var de *contracts.DisplayError
		if errors.As(goErr, &de) {
			return nil, goErr
		}
		// Go rejected a variant its decoder lacks (JPEG-compressed or tiled
		// TIFF, an unusual BMP): ImageMagick reads the same type.
	}
	return displayWithImageMagick(reqCtx, coder, open)
}

// displayWithGo decodes a TIFF or BMP with Go's decoders, scales it to the
// display size, applies its EXIF orientation and encodes it. It returns a
// *contracts.DisplayError for a refusal and any other error for "Go cannot read
// this file", which sends the caller to ImageMagick.
func displayWithGo(coder string, data []byte) (*contracts.DisplayImage, error) {
	var cfg image.Config
	var err error
	if coder == "tiff" {
		cfg, err = tiff.DecodeConfig(bytes.NewReader(data))
	} else {
		cfg, err = bmp.DecodeConfig(bytes.NewReader(data))
	}
	if err != nil {
		return nil, err
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("empty image")
	}
	if pixels > displayMaxPixels {
		return nil, displayUnprocessable("image is %d megapixels; the limit is %d", pixels/1_000_000, displayMaxPixels/1_000_000)
	}
	if pixels*displayBytesPerPixel(cfg.ColorModel) > displayMaxGoDecodedBytes {
		// Not a *DisplayError: the caller hands the file to ImageMagick.
		return nil, errors.New("decoded size over the Go budget")
	}

	var img image.Image
	if coder == "tiff" {
		img, err = tiff.Decode(bytes.NewReader(data))
	} else {
		img, err = bmp.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, err
	}
	orientation := 1
	if coder == "tiff" {
		orientation = exifOrientation(data)
	}
	origW, origH := cfg.Width, cfg.Height
	if orientationSwapsAxes(orientation) {
		origW, origH = origH, origW
	}
	return encodeDisplayImage(img, orientation, origW, origH)
}

// displayBytesPerPixel is what Go's decoder allocates per pixel for a color
// model; an unrecognised model is costed as RGBA64, the widest.
func displayBytesPerPixel(m color.Model) int64 {
	switch m {
	case color.GrayModel, color.AlphaModel:
		return 1
	case color.Gray16Model, color.Alpha16Model:
		return 2
	case color.RGBAModel, color.NRGBAModel, color.CMYKModel:
		return 4
	}
	if _, ok := m.(color.Palette); ok {
		return 1
	}
	return 8
}

// jpegExifMaxBytes is how much of a JPEG is searched for its EXIF block, a
// segment of at most 64 KiB near the start.
const jpegExifMaxBytes = 128 << 10

// readExifOrientation is exifOrientation for a file. It reads only the start of
// it, except for a TIFF, whose tags may be anywhere.
func readExifOrientation(r io.Reader) (int, error) {
	data, err := io.ReadAll(io.LimitReader(r, jpegExifMaxBytes))
	if err == nil && isTIFF(data) {
		data, err = io.ReadAll(io.MultiReader(bytes.NewReader(data), io.LimitReader(r, displayMaxFileBytes)))
	}
	if err != nil {
		return 0, err
	}
	return exifOrientation(data), nil
}

func isTIFF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))
}

// exifOrientation reads the orientation tag (1 to 8) of a JPEG or TIFF, or 1. It
// answers 1 for every other format: Go and ImageMagick return the pixels of those
// two as stored, but a HEIC may come out of its decoder already turned.
//
// It walks the first tag directory itself. goexif decodes every directory and
// value, so a file whose directories point at each other keeps it busy for ever,
// and this runs in a preview request.
func exifOrientation(data []byte) int {
	if bytes.HasPrefix(data, []byte{0xFF, 0xD8}) {
		data = data[:min(len(data), jpegExifMaxBytes)]
		// An APP1 marker and a 2-byte length come before the Exif header.
		i := bytes.Index(data, []byte("Exif\x00\x00"))
		if i < 4 || data[i-4] != 0xFF || data[i-3] != 0xE1 {
			return 1
		}
		data = data[i+6:]
	}
	if !isTIFF(data) || len(data) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		order = binary.BigEndian
	}
	const orientationTag, shortType, entrySize = 0x0112, 3, 12
	directory := int64(order.Uint32(data[4:]))
	if directory+2 > int64(len(data)) {
		return 1
	}
	entries := data[directory+2:]
	for n := order.Uint16(data[directory:]); n > 0 && len(entries) >= entrySize; n-- {
		if order.Uint16(entries) == orientationTag {
			o := int(order.Uint16(entries[8:]))
			if order.Uint16(entries[2:]) != shortType || o < 1 || o > 8 {
				return 1
			}
			return o
		}
		entries = entries[entrySize:]
	}
	return 1
}

func orientationSwapsAxes(o int) bool { return o >= 5 && o <= 8 }

// makeUpright turns the pixels of an image as its EXIF orientation says.
func makeUpright(img image.Image, orientation int) image.Image {
	switch orientation {
	case 2:
		return imaging.FlipH(img)
	case 3:
		return imaging.Rotate180(img)
	case 4:
		return imaging.FlipV(img)
	case 5:
		return imaging.Transpose(img)
	case 6:
		return imaging.Rotate270(img)
	case 7:
		return imaging.Transverse(img)
	case 8:
		return imaging.Rotate90(img)
	}
	return img
}

// encodeDisplayImage scales img to the display size (never up), makes it upright,
// flattens it to 8-bit sRGB (a CMYK or 16-bit source takes Go's color model
// conversion here) and encodes JPEG, or PNG when it has alpha.
func encodeDisplayImage(img image.Image, orientation, origW, origH int) (*contracts.DisplayImage, error) {
	b := img.Bounds()
	var flat *image.NRGBA
	if b.Dx() > displayMaxEdge || b.Dy() > displayMaxEdge {
		flat = imaging.Fit(img, displayMaxEdge, displayMaxEdge, imaging.Lanczos)
	} else {
		flat = imaging.Clone(img)
	}
	upright := makeUpright(flat, orientation)

	var buf bytes.Buffer
	contentType := "image/jpeg"
	var encErr error
	if flat.Opaque() {
		encErr = imaging.Encode(&buf, upright, imaging.JPEG, imaging.JPEGQuality(displayJPEGQuality))
	} else {
		contentType = "image/png"
		encErr = imaging.Encode(&buf, upright, imaging.PNG)
	}
	if encErr != nil {
		return nil, fmt.Errorf("encode converted image: %w", encErr)
	}
	return &contracts.DisplayImage{Data: buf.Bytes(), ContentType: contentType, OriginalWidth: origW, OriginalHeight: origH}, nil
}

// cappedBuffer is a bytes.Buffer that refuses to grow past max.
type cappedBuffer struct {
	bytes.Buffer
	max        int
	overflowed bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.Len()+len(p) > c.max {
		c.overflowed = true
		return 0, errors.New("output exceeds limit")
	}
	return c.Buffer.Write(p)
}

// ReadFrom must be overridden: io.Copy (what os/exec uses) prefers the embedded
// Buffer's own ReadFrom, which would skip the cap in Write.
func (c *cappedBuffer) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{c}, r)
}

// runMagick runs one ImageMagick command with the file on stdin.
func runMagick(reqCtx context.Context, argv []string, open func() (io.ReadCloser, error)) ([]byte, error) {
	rc, err := open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	runCtx, cancel := context.WithTimeout(reqCtx, displayMagickLimit)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Stdin = rc
	stdout := &cappedBuffer{max: displayMaxOutput}
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		return nil, fmt.Errorf("%s: %w (stderr: %s)", argv[0], err, truncateStderr(stderr.String(), 300))
	}
	return stdout.Bytes(), nil
}

// parseMagickProbe reads "WIDTH HEIGHT ORIENTATION" and returns the upright size.
func parseMagickProbe(out []byte) (w, h int, err error) {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, 0, fmt.Errorf("unexpected identify output %q", line)
	}
	w, wErr := strconv.Atoi(fields[0])
	h, hErr := strconv.Atoi(fields[1])
	if wErr != nil || hErr != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("unexpected identify output %q", line)
	}
	if len(fields) >= 3 {
		switch strings.ToLower(fields[2]) {
		case "lefttop", "righttop", "rightbottom", "leftbottom":
			w, h = h, w
		}
	}
	return w, h, nil
}

// displayWithImageMagick converts through ImageMagick: a header-only probe of the
// pixel size first, then one conversion, and Go only re-encodes the small result.
func displayWithImageMagick(reqCtx context.Context, coder string, open func() (io.ReadCloser, error)) (*contracts.DisplayImage, error) {
	convert, identify, err := imageMagickBinaries()
	if err != nil {
		return nil, displayUnprocessable("%v, so this file type cannot be converted for display", err)
	}
	probeArgs, err := imageMagickProbeArgs(coder)
	if err != nil {
		return nil, displayUnprocessable("%v", err)
	}
	convertArgs, err := imageMagickConvertArgs(coder)
	if err != nil {
		return nil, displayUnprocessable("%v", err)
	}

	out, err := runMagick(reqCtx, append(append([]string{}, identify...), probeArgs...), open)
	if err != nil {
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		var de *contracts.DisplayError
		if errors.As(err, &de) {
			return nil, err
		}
		log.Printf("display: identify failed: %v", err)
		return nil, displayUnprocessable("the file cannot be read as an image")
	}
	origW, origH, err := parseMagickProbe(out)
	if err != nil {
		log.Printf("display: %v", err)
		return nil, displayUnprocessable("the file cannot be read as an image")
	}
	if int64(origW)*int64(origH) > displayMaxPixels {
		return nil, displayUnprocessable("image is %d megapixels; the limit is %d", int64(origW)*int64(origH)/1_000_000, displayMaxPixels/1_000_000)
	}

	png, err := runMagick(reqCtx, append(append([]string{}, convert...), convertArgs...), open)
	if err != nil {
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		var de *contracts.DisplayError
		if errors.As(err, &de) {
			return nil, err
		}
		log.Printf("display: convert failed: %v", err)
		return nil, displayUnprocessable("the file cannot be converted")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > displayMaxEdge || cfg.Height > displayMaxEdge {
		return nil, displayUnprocessable("the converter produced no usable image")
	}
	img, _, err := image.Decode(bytes.NewReader(png))
	if err != nil {
		return nil, displayUnprocessable("the converter produced no usable image")
	}
	// ImageMagick already applied -auto-orient and the resize, so Go only encodes.
	return encodeDisplayImage(img, 1, origW, origH)
}
