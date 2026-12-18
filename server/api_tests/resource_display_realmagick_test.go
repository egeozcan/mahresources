package api_tests

import (
	"bytes"
	"fmt"
	"image"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// These tests run the real ImageMagick, and only when it is installed: the
// Ubuntu CI job (version 6: convert and identify) and a Docker container for
// version 7 (magick). Each format skips on its own when the installed build
// cannot read or write it (a missing delegate), never the whole file.

type realMagick struct {
	convert, identify []string
	formats           map[string]string // upper-case format name -> mode, e.g. "RW+"
}

func findRealMagick(t *testing.T) *realMagick {
	t.Helper()
	m := &realMagick{}
	if p, err := exec.LookPath("magick"); err == nil {
		m.convert, m.identify = []string{p}, []string{p, "identify"}
	} else if c, cErr := exec.LookPath("convert"); cErr == nil {
		i, iErr := exec.LookPath("identify")
		if iErr != nil {
			t.Skip("convert is on PATH but identify is not")
		}
		m.convert, m.identify = []string{c}, []string{i}
	} else {
		t.Skip("ImageMagick is not installed")
	}
	out, err := exec.Command(m.identify[0], append(m.identify[1:], "-list", "format")...).Output()
	if err != nil {
		t.Skipf("identify -list format failed: %v", err)
	}
	m.formats = map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		// "  PSD* PSD       rw+   Adobe Photoshop bitmap"; the module column is
		// blank for some formats ("  AVIF            rw+   AV1 Image File Format"),
		// so the mode is the first field shaped like one.
		fields := strings.Fields(line)
		for _, f := range fields[min(1, len(fields)):] {
			if len(f) == 3 && strings.Contains("r-", f[:1]) && strings.Contains("w-", f[1:2]) && strings.Contains("+-", f[2:]) {
				m.formats[strings.ToUpper(strings.TrimRight(fields[0], "*"))] = strings.ToUpper(f)
				break
			}
		}
	}
	t.Logf("ImageMagick: %v (%d formats)", m.convert, len(m.formats))
	return m
}

func (m *realMagick) canRead(f string) bool {
	return strings.HasPrefix(m.formats[strings.ToUpper(f)], "R")
}
func (m *realMagick) canWrite(f string) bool {
	return strings.Contains(m.formats[strings.ToUpper(f)], "W")
}

func (m *realMagick) run(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(m.convert[0], append(append([]string{}, m.convert[1:]...), args...)...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Skipf("could not build a fixture with %v %v: %v: %s", m.convert, args, err, stderr.String())
	}
	return out.Bytes()
}

func displayOK(t *testing.T, tc *TestContext, contentType, name string, data []byte) (image.Image, string, string) {
	t.Helper()
	res := displayResource(t, tc, name, contentType, data, nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d&v=%s", res.ID, res.Hash), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("%s: status %d: %s", contentType, rr.Code, rr.Body.String())
	}
	return decodeBody(t, rr.Body.Bytes()), rr.Header().Get("X-Original-Width"), rr.Header().Get("X-Original-Height")
}

// `[0]` on stdin selects the first page of a multi-page TIFF. The pages are JPEG
// compressed, which Go's TIFF decoder rejects, so the conversion is ImageMagick's.
func TestDisplayRealImageMagickTakesTheFirstTIFFPage(t *testing.T) {
	m := findRealMagick(t)
	if !m.canRead("TIFF") || !m.canWrite("TIFF") {
		t.Skip("this ImageMagick has no TIFF support")
	}
	for name, compress := range map[string][]string{"jpeg compressed": {"-compress", "jpeg"}, "uncompressed": {"-compress", "none"}} {
		t.Run(name, func(t *testing.T) {
			args := []string{"-size", "300x200", "xc:#d01010", "-size", "100x50", "xc:#1010d0"}
			args = append(append(args, compress...), "tiff:-")
			data := m.run(t, args...)
			tc := SetupTestEnv(t)
			img, w, h := displayOK(t, tc, "image/tiff", "pages.tiff", data)
			if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 200 {
				t.Fatalf("converted %dx%d, want the first page's 300x200", b.Dx(), b.Dy())
			}
			if p := nrgbaAt(img, 150, 100); p.R < 160 || p.B > 90 {
				t.Errorf("pixel = %v, want the first page's red", p)
			}
			if w != "300" || h != "200" {
				t.Errorf("X-Original-* = %sx%s, want 300x200", w, h)
			}
		})
	}
}

// A CMYK TIFF is photometric 5, which Go's decoder lacks; ImageMagick converts it
// to 8-bit sRGB.
func TestDisplayRealImageMagickConvertsCMYKTIFFToSRGB(t *testing.T) {
	m := findRealMagick(t)
	if !m.canRead("TIFF") || !m.canWrite("TIFF") {
		t.Skip("this ImageMagick has no TIFF support")
	}
	data := m.run(t, "-size", "60x40", "xc:#d01010", "-colorspace", "CMYK", "tiff:-")
	tc := SetupTestEnv(t)
	img, w, h := displayOK(t, tc, "image/tiff", "cmyk.tiff", data)
	if p := nrgbaAt(img, 30, 20); p.R < 150 || p.G > 110 || p.B > 110 {
		t.Errorf("CMYK red -> %v, want a red sRGB (an embedded CMYK profile is not applied, so approximate)", p)
	}
	if w != "60" || h != "40" {
		t.Errorf("X-Original-* = %sx%s, want 60x40", w, h)
	}
}

// A 12000x6000 JPEG-compressed TIFF is 72 MP: under the caps, decoded by
// ImageMagick and scaled to 2560 on the long edge before Go sees any pixel.
func TestDisplayRealImageMagickScalesALargeTIFF(t *testing.T) {
	m := findRealMagick(t)
	if !m.canRead("TIFF") || !m.canWrite("TIFF") {
		t.Skip("this ImageMagick has no TIFF support")
	}
	data := m.run(t, "-size", "12000x6000", "gradient:#d01010-#1010d0", "-compress", "jpeg", "-quality", "30", "tiff:-")
	tc := SetupTestEnv(t)
	img, w, h := displayOK(t, tc, "image/tiff", "large.tiff", data)
	if b := img.Bounds(); b.Dx() != 2560 || b.Dy() != 1280 {
		t.Errorf("converted %dx%d, want 2560x1280", b.Dx(), b.Dy())
	}
	if w != "12000" || h != "6000" {
		t.Errorf("X-Original-* = %sx%s, want 12000x6000", w, h)
	}
}

// -auto-orient is applied and the reported original size is the upright one: an
// 80x40 image tagged RightTop (a quarter turn) comes back 40x80.
func TestDisplayRealImageMagickAppliesOrientation(t *testing.T) {
	m := findRealMagick(t)
	if !m.canRead("TIFF") || !m.canWrite("TIFF") {
		t.Skip("this ImageMagick has no TIFF support")
	}
	data := m.run(t, "-size", "80x40", "xc:#d01010", "-orient", "RightTop", "-compress", "jpeg", "tiff:-")
	tc := SetupTestEnv(t)
	img, w, h := displayOK(t, tc, "image/tiff", "oriented.tiff", data)
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 80 {
		t.Errorf("converted %dx%d, want the upright 40x80", b.Dx(), b.Dy())
	}
	if w != "40" || h != "80" {
		t.Errorf("X-Original-* = %sx%s, want the upright 40x80", w, h)
	}
}

func TestDisplayRealImageMagickFormats(t *testing.T) {
	m := findRealMagick(t)
	green := "xc:#1e8c50"
	formats := []struct {
		name, contentType, format string
		fixture                   []string // args that write it to stdout
		file                      string   // or a checked-in file
	}{
		{name: "PSD", contentType: "image/vnd.adobe.photoshop", format: "PSD", fixture: []string{"-size", "64x32", green, "psd:-"}},
		{name: "PSD x-photoshop", contentType: "image/x-photoshop", format: "PSD", fixture: []string{"-size", "64x32", green, "psd:-"}},
		{name: "JPEG 2000", contentType: "image/jp2", format: "JP2", fixture: []string{"-size", "64x32", green, "jp2:-"}},
		{name: "JPEG XL", contentType: "image/jxl", format: "JXL", fixture: []string{"-size", "64x32", green, "jxl:-"}},
		{name: "HEIC", contentType: "image/heic", format: "HEIC", fixture: []string{"-size", "64x32", green, "heic:-"}},
		{name: "HEIF", contentType: "image/heif", format: "HEIC", fixture: []string{"-size", "64x32", green, "heic:-"}},
		{name: "AVIF", contentType: "image/avif", format: "AVIF", file: "../../e2e/test-assets/compare-avif-400x300.avif"},
		{name: "BMP", contentType: "image/bmp", format: "BMP", fixture: []string{"-size", "64x32", green, "bmp:-"}},
	}
	for _, f := range formats {
		t.Run(f.name, func(t *testing.T) {
			if !m.canRead(f.format) {
				t.Skipf("this ImageMagick cannot read %s", f.format)
			}
			var data []byte
			wantW, wantH := "64", "32"
			if f.file != "" {
				var err error
				if data, err = os.ReadFile(f.file); err != nil {
					t.Fatal(err)
				}
				wantW, wantH = "400", "300"
			} else {
				if !m.canWrite(f.format) {
					t.Skipf("this ImageMagick cannot write %s, so there is no fixture", f.format)
				}
				data = m.run(t, f.fixture...)
			}
			tc := SetupTestEnv(t)
			img, w, h := displayOK(t, tc, f.contentType, "pic", data)
			if w != wantW || h != wantH {
				t.Errorf("X-Original-* = %sx%s, want %sx%s", w, h, wantW, wantH)
			}
			if b := img.Bounds(); b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 2560 || b.Dy() > 2560 {
				t.Errorf("converted bounds %v", b)
			}
			if f.file == "" && f.format != "JXL" && f.format != "HEIC" {
				// lossless fixtures keep the flat colour; lossy ones drift a little
				if p := nrgbaAt(img, 32, 16); !closeTo(p.R, 0x1e, 24) || !closeTo(p.G, 0x8c, 24) || !closeTo(p.B, 0x50, 24) {
					t.Errorf("pixel = %v, want about (30,140,80)", p)
				}
			}
		})
	}
}

// MVG, SVG, MSL and text under an image content type are 422 with the real
// ImageMagick too: the explicit tiff: coder reads none of them. (MVG and MSL can
// otherwise draw, read and write files; that is what the allow-list keeps out.)
func TestDisplayRealImageMagickRefusesDisguisedPayloads(t *testing.T) {
	findRealMagick(t)
	tc := SetupTestEnv(t)
	marker := t.TempDir() + "/written-by-msl"
	payloads := map[string][]byte{
		"mvg": []byte("push graphic-context\nviewbox 0 0 10 10\nfill red\nrectangle 0 0 10 10\npop graphic-context\n"),
		"svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10" fill="red"/></svg>`),
		"msl": []byte(`<?xml version="1.0"?><image><read filename="xc:red"/><write filename="` + marker + `.png"/></image>`),
		"txt": []byte("label:hello"),
	}
	for name, data := range payloads {
		for _, ct := range []string{"image/tiff", "image/heic", "image/vnd.adobe.photoshop", "image/jp2"} {
			res := displayResource(t, tc, "evil."+name, ct, data, nil)
			rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
			if rr.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s as %s: status %d, want 422", name, ct, rr.Code)
			}
		}
	}
	if _, err := os.Stat(marker + ".png"); err == nil {
		t.Error("an MSL payload wrote a file")
	}
}
