package api_tests

import (
	"bytes"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shimOutputPNG is the fixed PNG every fake conversion writes.
const (
	shimOutputW = 200
	shimOutputH = 100
)

// installMagickShim puts fake ImageMagick binaries on PATH (and nothing else, so
// no real ImageMagick can be found). Every call appends its argv to argv.log
// (one tab-separated line), saves its stdin, and answers like ImageMagick:
// identify prints "6000 4000 TopLeft", the conversion writes a fixed PNG.
// version 7 installs `magick` (with `magick identify`); version 6 installs
// `convert` and `identify`, the second branch of decodeWithImageMagick's
// detection.
func installMagickShim(t *testing.T, version int) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.png"), solidPNG(t, shimOutputW, shimOutputH), 0o644); err != nil {
		t.Fatal(err)
	}
	record := `{ printf 'CALL'; for a in "$@"; do printf '\t%s' "$a"; done; printf '\n'; } >> "$SHIM_DIR/argv.log"`
	identify := `/bin/cat > "$SHIM_DIR/stdin-identify.bin"; printf '6000 4000 TopLeft'`
	convert := `/bin/cat > "$SHIM_DIR/stdin-convert.bin"; /bin/cat "$SHIM_DIR/out.png"`
	write := func(name, body string) {
		script := "#!/bin/sh\n" + record + "\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	switch version {
	case 7:
		write("magick", fmt.Sprintf("if [ \"$1\" = identify ]; then %s; else %s; fi", identify, convert))
	case 6:
		write("identify", identify)
		write("convert", convert)
	}
	t.Setenv("SHIM_DIR", dir)
	t.Setenv("PATH", dir)
	return dir
}

func shimCalls(t *testing.T, dir string) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "argv.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		fields := strings.Split(line, "\t")
		calls = append(calls, fields[1:])
	}
	return calls
}

func TestDisplayPipelineThroughFakeImageMagick(t *testing.T) {
	limits := []string{"-limit", "memory", "256MiB", "-limit", "map", "512MiB", "-limit", "disk", "1GiB",
		"-limit", "area", "128MP", "-limit", "time", "30", "-limit", "thread", "2"}
	types := []struct{ contentType, coder string }{
		{"image/heic", "heic"},
		{"image/vnd.adobe.photoshop", "psd"},
	}
	for _, version := range []int{7, 6} {
		for _, ty := range types {
			t.Run(fmt.Sprintf("IM%d/%s", version, ty.coder), func(t *testing.T) {
				tc := SetupTestEnv(t)
				source := []byte("pretend " + ty.coder + " bytes \x00\x01\x02\xff")
				res := displayResource(t, tc, "pic."+ty.coder, ty.contentType, source, nil)
				dir := installMagickShim(t, version)

				rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d&v=%s", res.ID, res.Hash), nil)
				if rr.Code != http.StatusOK {
					t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
				}

				calls := shimCalls(t, dir)
				if len(calls) != 2 {
					t.Fatalf("ImageMagick ran %d times, want 2 (probe, convert): %v", len(calls), calls)
				}
				identify, convert := calls[0], calls[1]
				wantIdentify := append(append([]string{}, limits...), "-ping", "-format", "%w %h %[orientation]", ty.coder+":-[0]")
				wantConvert := append(append([]string{}, limits...), ty.coder+":-[0]", "-auto-orient", "-colorspace", "sRGB",
					"-depth", "8", "-resize", "2560x2560>", "png:-")
				if version == 7 {
					wantIdentify = append([]string{"identify"}, wantIdentify...)
				}
				if strings.Join(identify, "|") != strings.Join(wantIdentify, "|") {
					t.Errorf("probe argv:\n got %q\nwant %q", identify, wantIdentify)
				}
				if strings.Join(convert, "|") != strings.Join(wantConvert, "|") {
					t.Errorf("convert argv:\n got %q\nwant %q", convert, wantConvert)
				}
				for _, name := range []string{"stdin-identify.bin", "stdin-convert.bin"} {
					got, err := os.ReadFile(filepath.Join(dir, name))
					if err != nil || !bytes.Equal(got, source) {
						t.Errorf("%s = %q, %v; want the stored file's bytes on stdin", name, got, err)
					}
				}

				h := rr.Header()
				if h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" {
					t.Errorf("Content-Type %q, nosniff %q", h.Get("Content-Type"), h.Get("X-Content-Type-Options"))
				}
				if h.Get("X-Original-Width") != "6000" || h.Get("X-Original-Height") != "4000" {
					t.Errorf("X-Original-* = %sx%s, want the probe's 6000x4000", h.Get("X-Original-Width"), h.Get("X-Original-Height"))
				}
				if h.Get("Cache-Control") != "private, max-age=31536000, immutable" {
					t.Errorf("Cache-Control = %q", h.Get("Cache-Control"))
				}
				cfg, format, err := image.DecodeConfig(bytes.NewReader(rr.Body.Bytes()))
				if err != nil || format != "jpeg" || cfg.Width != shimOutputW || cfg.Height != shimOutputH {
					t.Errorf("body = %dx%d %s, %v; want the re-encoded %dx%d JPEG", cfg.Width, cfg.Height, format, err, shimOutputW, shimOutputH)
				}
			})
		}
	}
}

// The probe runs first and the pixel cap is applied before the conversion: a
// probe that reports a 250 MP image stops the conversion from running.
func TestDisplayProbeBoundsPixelsBeforeConverting(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "big.heic", "image/heic", []byte("heic"), nil)
	dir := installMagickShim(t, 7)
	// Report 20000x15000 = 300 MP.
	script := "#!/bin/sh\n" + `{ printf 'CALL'; for a in "$@"; do printf '\t%s' "$a"; done; printf '\n'; } >> "$SHIM_DIR/argv.log"` + "\n" +
		`/bin/cat > /dev/null; if [ "$1" = identify ]; then printf '20000 15000 TopLeft'; else /bin/cat "$SHIM_DIR/out.png"; fi` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "magick"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422: %s", rr.Code, rr.Body.String())
	}
	if calls := shimCalls(t, dir); len(calls) != 1 || calls[0][0] != "identify" {
		t.Fatalf("calls = %v, want only the probe", calls)
	}
}

// A TIFF Go cannot read goes to ImageMagick with the explicit tiff: coder; one
// Go can read never touches it.
func TestDisplayTIFFFallsBackToImageMagickOnlyWhenGoFails(t *testing.T) {
	tc := SetupTestEnv(t)
	dir := installMagickShim(t, 7)

	readable := displayResource(t, tc, "ok.tiff", "image/tiff", rgbTIFF(20, 10, 0, gradient), nil)
	if rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", readable.ID), nil); rr.Code != http.StatusOK {
		t.Fatalf("readable TIFF: %d", rr.Code)
	}
	if calls := shimCalls(t, dir); len(calls) != 0 {
		t.Fatalf("Go decodes this TIFF, but ImageMagick ran: %v", calls)
	}

	// A valid header over a truncated body: DecodeConfig passes, Decode fails.
	broken := displayResource(t, tc, "broken.tiff", "image/tiff", rgbTIFF(20, 10, 0, gradient)[:200], nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", broken.ID), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("fallback: %d: %s", rr.Code, rr.Body.String())
	}
	calls := shimCalls(t, dir)
	if len(calls) != 2 || calls[1][len(calls[1])-9] != "tiff:-[0]" {
		t.Fatalf("calls = %v, want the probe and the conversion through tiff:-[0]", calls)
	}
}

// With no ImageMagick on PATH a type that needs it is a 422 that is never cached.
func TestDisplayWithoutImageMagickIs422(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "pic.heic", "image/heic", []byte("heic"), nil)
	t.Setenv("PATH", t.TempDir())
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), map[string]string{"Accept": "application/json"})
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", rr.Code)
	}
	if rr.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rr.Header().Get("Cache-Control"))
	}
	if !strings.Contains(rr.Body.String(), "ImageMagick") {
		t.Errorf("the refusal should name ImageMagick: %s", rr.Body.String())
	}
}

// A payload that is not what its content type says never reaches another coder:
// whatever the bytes are, the conversion argument names the type's own coder.
func TestDisplayNeverLetsBytesChooseTheCoder(t *testing.T) {
	tc := SetupTestEnv(t)
	dir := installMagickShim(t, 7)
	payloads := map[string][]byte{
		"mvg": []byte("push graphic-context\nviewbox 0 0 10 10\nfill red\nrectangle 0 0 10 10\npop graphic-context\n"),
		"svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`),
		"msl": []byte(`<?xml version="1.0"?><image><read filename="/etc/passwd"/></image>`),
		"txt": []byte("caption:hello"),
	}
	for name, data := range payloads {
		res := displayResource(t, tc, "evil."+name, "image/tiff", data, nil)
		displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	}
	for _, call := range shimCalls(t, dir) {
		var inputs int
		for _, a := range call {
			if strings.HasSuffix(a, ":-[0]") {
				inputs++
				if a != "tiff:-[0]" {
					t.Errorf("input %q in %v, want only the image/tiff coder", a, call)
				}
			}
			for _, bad := range []string{"mvg:", "msl:", "svg:", "caption:", "label:", "text:", "url:", "@", "ephemeral:"} {
				if strings.HasPrefix(a, bad) || strings.Contains(a, bad+"-") {
					t.Errorf("argument %q in %v names a coder outside the allow-list", a, call)
				}
			}
		}
		if inputs != 1 {
			t.Errorf("call %v has %d inputs, want exactly one", call, inputs)
		}
	}
}
