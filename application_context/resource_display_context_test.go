package application_context

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"mahresources/contracts"
)

func TestDisplayCoderIsExplicitPerAllowedType(t *testing.T) {
	cases := map[string]string{
		"image/tiff":                "tiff",
		"image/heic":                "heic",
		"image/heif":                "heic",
		"image/vnd.adobe.photoshop": "psd",
		"image/x-photoshop":         "psd",
		"image/jxl":                 "jxl",
		"image/jp2":                 "jp2",
		"image/avif":                "avif",
		"image/bmp":                 "bmp",
		"IMAGE/TIFF; charset=x":     "tiff",
	}
	for contentType, want := range cases {
		got, ok := displayCoder(contentType)
		if !ok || got != want {
			t.Errorf("displayCoder(%q) = %q, %v; want %q", contentType, got, ok, want)
		}
	}
}

// A type outside the allow-list is never handed to ImageMagick, whatever the
// bytes claim to be: MVG, MSL, SVG and text coders stay unreachable.
func TestDisplayCoderRefusesEverythingElse(t *testing.T) {
	for _, contentType := range []string{
		"image/jpeg", "image/png", "image/gif", "image/webp", "image/svg+xml",
		"image/x-mvg", "image/x-msl", "text/plain", "application/octet-stream",
		"application/pdf", "video/mp4", "", "image/",
	} {
		if coder, ok := displayCoder(contentType); ok {
			t.Errorf("displayCoder(%q) = %q, want a refusal", contentType, coder)
		}
	}
	for _, coder := range []string{"", "mvg", "msl", "svg", "text", "ephemeral", "label", "caption", "url", "https", "pdf", "ps", "tiff:-", "TIFF"} {
		if _, err := imageMagickConvertArgs(coder); err == nil {
			t.Errorf("imageMagickConvertArgs(%q) accepted a coder outside the allow-list", coder)
		}
		if _, err := imageMagickProbeArgs(coder); err == nil {
			t.Errorf("imageMagickProbeArgs(%q) accepted a coder outside the allow-list", coder)
		}
	}
}

func TestImageMagickArgumentConstruction(t *testing.T) {
	wantLimits := []string{
		"-limit", "memory", "256MiB", "-limit", "map", "512MiB", "-limit", "disk", "1GiB",
		"-limit", "area", "128MP", "-limit", "time", "30", "-limit", "thread", "2",
	}
	for _, coder := range []string{"tiff", "heic", "psd", "jxl", "jp2", "avif", "bmp"} {
		convert, err := imageMagickConvertArgs(coder)
		if err != nil {
			t.Fatalf("convert %s: %v", coder, err)
		}
		if !slices.Equal(convert[:len(wantLimits)], wantLimits) {
			t.Errorf("%s convert: limits = %v, want %v first", coder, convert[:len(wantLimits)], wantLimits)
		}
		wantTail := []string{coder + ":-[0]", "-auto-orient", "-colorspace", "sRGB", "-depth", "8", "-resize", "2560x2560>", "png:-"}
		if !slices.Equal(convert[len(wantLimits):], wantTail) {
			t.Errorf("%s convert: tail = %v, want %v", coder, convert[len(wantLimits):], wantTail)
		}

		probe, err := imageMagickProbeArgs(coder)
		if err != nil {
			t.Fatalf("probe %s: %v", coder, err)
		}
		if !slices.Equal(probe[:len(wantLimits)], wantLimits) {
			t.Errorf("%s probe: limits = %v", coder, probe[:len(wantLimits)])
		}
		if !slices.Equal(probe[len(wantLimits):], []string{"-ping", "-format", "%w %h %[orientation]", coder + ":-[0]"}) {
			t.Errorf("%s probe: tail = %v", coder, probe[len(wantLimits):])
		}
		// Only stdin is ever read, and only with an explicit coder.
		for _, a := range append(append([]string{}, convert...), probe...) {
			if a == "-" || (strings.Contains(a, ":") && !strings.HasSuffix(a, ":-[0]") && a != "png:-" && a != "%w %h %[orientation]") {
				t.Errorf("%s: unexpected input spelling %q", coder, a)
			}
		}
	}
}

func TestParseMagickProbe(t *testing.T) {
	cases := []struct {
		in   string
		w, h int
		bad  bool
	}{
		{"6000 4000 TopLeft", 6000, 4000, false},
		{"6000 4000 Undefined\n", 6000, 4000, false},
		{"6000 4000", 6000, 4000, false},
		{"6000 4000 RightTop", 4000, 6000, false}, // a quarter turn swaps the axes
		{"6000 4000 LeftBottom", 4000, 6000, false},
		{"6000 4000 BottomRight", 6000, 4000, false},
		{"100 50 TopLeft\n100 50 TopLeft\n", 100, 50, false}, // only the first frame
		{"", 0, 0, true},
		{"6000", 0, 0, true},
		{"x y", 0, 0, true},
		{"0 10", 0, 0, true},
	}
	for _, c := range cases {
		w, h, err := parseMagickProbe([]byte(c.in))
		if c.bad {
			if err == nil {
				t.Errorf("%q: want an error, got %dx%d", c.in, w, h)
			}
			continue
		}
		if err != nil || w != c.w || h != c.h {
			t.Errorf("%q: got %dx%d, %v; want %dx%d", c.in, w, h, err, c.w, c.h)
		}
	}
}

func decodeDisplayPixel(t *testing.T, img *contracts.DisplayImage, x, y int) color.NRGBA {
	t.Helper()
	decoded, _, err := image.Decode(bytes.NewReader(img.Data))
	if err != nil {
		t.Fatalf("decode converted image: %v", err)
	}
	return color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA)
}

func near(got, want uint8, tol int) bool {
	d := int(got) - int(want)
	if d < 0 {
		d = -d
	}
	return d <= tol
}

// A CMYK source (Go's own CMYK type; no Go decoder here produces one for a TIFF,
// so a CMYK TIFF takes the ImageMagick fallback) comes out as 8-bit sRGB.
func TestEncodeDisplayImageConvertsCMYKToSRGB(t *testing.T) {
	src := image.NewCMYK(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			src.SetCMYK(x, y, color.CMYK{C: 255, M: 0, Y: 0, K: 0}) // pure cyan ink
		}
	}
	out, err := encodeDisplayImage(src, 1, 64, 64)
	if err != nil {
		t.Fatal(err)
	}
	if out.ContentType != "image/jpeg" {
		t.Fatalf("content type = %q, want image/jpeg", out.ContentType)
	}
	p := decodeDisplayPixel(t, out, 32, 32)
	if !near(p.R, 0, 6) || !near(p.G, 255, 6) || !near(p.B, 255, 6) {
		t.Fatalf("cyan CMYK -> sRGB %v, want about (0,255,255)", p)
	}
}

// A 16-bit TIFF decodes in Go and comes out 8-bit: 0x4000/0x8000/0xC000 are
// 64/128/192.
func TestDisplayWithGoConvertsSixteenBitTIFFToEightBit(t *testing.T) {
	src := image.NewRGBA64(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			src.SetRGBA64(x, y, color.RGBA64{R: 0x4000, G: 0x8000, B: 0xC000, A: 0xFFFF})
		}
	}
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, src, nil); err != nil {
		t.Fatal(err)
	}
	out, err := displayWithGo("tiff", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if out.OriginalWidth != 32 || out.OriginalHeight != 32 {
		t.Fatalf("original size = %dx%d, want 32x32", out.OriginalWidth, out.OriginalHeight)
	}
	p := decodeDisplayPixel(t, out, 16, 16)
	if !near(p.R, 64, 4) || !near(p.G, 128, 4) || !near(p.B, 192, 4) {
		t.Fatalf("16-bit pixel -> %v, want about (64,128,192)", p)
	}

	gray := image.NewGray16(image.Rect(0, 0, 16, 16))
	for i := range gray.Pix {
		gray.Pix[i] = 0x80 // every sample 0x8080
	}
	buf.Reset()
	if err := tiff.Encode(&buf, gray, nil); err != nil {
		t.Fatal(err)
	}
	out, err = displayWithGo("tiff", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if p := decodeDisplayPixel(t, out, 8, 8); !near(p.R, 128, 4) || !near(p.G, 128, 4) || !near(p.B, 128, 4) {
		t.Fatalf("Gray16 pixel -> %v, want about (128,128,128)", p)
	}
}

func TestEncodeDisplayImageKeepsAlphaAsPNG(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+3] = 255, 128
	}
	out, err := encodeDisplayImage(src, 1, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if out.ContentType != "image/png" {
		t.Fatalf("content type = %q, want image/png for an image with alpha", out.ContentType)
	}
}

func TestEncodeDisplayImageScalesDownNeverUp(t *testing.T) {
	big, err := encodeDisplayImage(image.NewNRGBA(image.Rect(0, 0, 5000, 1000)), 1, 5000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(big.Data))
	if cfg.Width != 2560 || cfg.Height != 512 {
		t.Fatalf("5000x1000 -> %dx%d, want 2560x512", cfg.Width, cfg.Height)
	}
	small, err := encodeDisplayImage(image.NewNRGBA(image.Rect(0, 0, 100, 50)), 1, 100, 50)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _ = image.DecodeConfig(bytes.NewReader(small.Data))
	if cfg.Width != 100 || cfg.Height != 50 {
		t.Fatalf("100x50 -> %dx%d, want it left at 100x50", cfg.Width, cfg.Height)
	}
}

// Waiting for one of the two conversion slots honors the request context.
func TestConvertForDisplayWaitHonorsContext(t *testing.T) {
	for i := 0; i < displayMaxConcurrent; i++ {
		displaySlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < displayMaxConcurrent; i++ {
			<-displaySlots
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := (&MahresourcesContext{}).ConvertForDisplay(ctx, &contracts.DisplaySource{ContentType: "image/tiff"})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want the context's deadline", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ConvertForDisplay kept waiting for a slot after its context ended")
	}
}

func TestConvertForDisplayRefusesTypesOutsideTheAllowList(t *testing.T) {
	_, err := (&MahresourcesContext{}).ConvertForDisplay(context.Background(), &contracts.DisplaySource{ContentType: "image/webp"})
	if contracts.DisplayErrorStatus(err) != http.StatusUnsupportedMediaType {
		t.Fatalf("err = %v, want a 415", err)
	}
}
