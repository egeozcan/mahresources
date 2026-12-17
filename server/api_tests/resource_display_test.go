package api_tests

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"mahresources/application_context"
	"mahresources/models"
)

func gradient(x, y int) [3]byte { return [3]byte{uint8(x % 251), uint8(y % 241), 90} }

func decodeBody(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("response body does not decode: %v", err)
	}
	return img
}

func nrgbaAt(img image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

func closeTo(got, want uint8, tol int) bool {
	d := int(got) - int(want)
	return d <= tol && -d <= tol
}

// TIFF is converted in Go: a 3000x2000 file comes back as a JPEG whose long edge
// is 2560, with the stored size in X-Original-* and the headers a same-origin
// fetch() and the browser's sniffer need.
func TestDisplayConvertsTIFFToJPEGWithinTheLongEdgeLimit(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "big.tiff", "image/tiff", rgbTIFF(3000, 2000, 0, gradient), nil)

	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d&v=%s", res.ID, res.Hash), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	h := rr.Header()
	if got := h.Get("Content-Type"); got != "image/jpeg" {
		t.Errorf("Content-Type = %q, want image/jpeg", got)
	}
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if h.Get("X-Original-Width") != "3000" || h.Get("X-Original-Height") != "2000" {
		t.Errorf("X-Original-* = %sx%s, want 3000x2000", h.Get("X-Original-Width"), h.Get("X-Original-Height"))
	}
	if got := h.Get("Access-Control-Expose-Headers"); !strings.Contains(got, "X-Original-Width") || !strings.Contains(got, "X-Original-Height") {
		t.Errorf("Access-Control-Expose-Headers = %q", got)
	}
	if got := h.Get("Content-Length"); got != strconv.Itoa(rr.Body.Len()) {
		t.Errorf("Content-Length = %q, body is %d bytes", got, rr.Body.Len())
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(rr.Body.Bytes()))
	if err != nil || format != "jpeg" {
		t.Fatalf("body is %q, %v; want a JPEG", format, err)
	}
	if cfg.Width != 2560 || (cfg.Height != 1706 && cfg.Height != 1707) {
		t.Errorf("converted size = %dx%d, want 2560 wide and 1706 or 1707 high", cfg.Width, cfg.Height)
	}
}

func TestDisplayLeavesASmallImageAtItsOwnSize(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "small.tiff", "image/tiff", rgbTIFF(120, 60, 0, gradient), nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if cfg, _, _ := image.DecodeConfig(bytes.NewReader(rr.Body.Bytes())); cfg.Width != 120 || cfg.Height != 60 {
		t.Errorf("size = %dx%d, want 120x60 (never enlarged)", cfg.Width, cfg.Height)
	}
}

// The TIFF's EXIF orientation is applied: 6 is a quarter turn clockwise, so a
// red-left, blue-right 80x40 image comes back 40x80 with red on top. The
// reported original size is the upright one.
func TestDisplayAppliesTIFFOrientation(t *testing.T) {
	tc := SetupTestEnv(t)
	data := rgbTIFF(80, 40, 6, func(x, y int) [3]byte {
		if x < 40 {
			return [3]byte{230, 20, 20}
		}
		return [3]byte{20, 20, 230}
	})
	res := displayResource(t, tc, "rot.tiff", "image/tiff", data, nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	img := decodeBody(t, rr.Body.Bytes())
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 80 {
		t.Fatalf("size = %v, want 40x80", b)
	}
	if top := nrgbaAt(img, 20, 10); top.R < 180 || top.B > 90 {
		t.Errorf("top = %v, want red", top)
	}
	if bottom := nrgbaAt(img, 20, 70); bottom.B < 180 || bottom.R > 90 {
		t.Errorf("bottom = %v, want blue", bottom)
	}
	if rr.Header().Get("X-Original-Width") != "40" || rr.Header().Get("X-Original-Height") != "80" {
		t.Errorf("X-Original-* = %sx%s, want the upright 40x80", rr.Header().Get("X-Original-Width"), rr.Header().Get("X-Original-Height"))
	}
}

func TestDisplayKeepsAlphaAsPNG(t *testing.T) {
	tc := SetupTestEnv(t)
	// RGBA TIFF (4 samples, 1 = associated alpha) written with the library encoder.
	res := displayResource(t, tc, "alpha.tiff", "image/tiff", alphaTIFF(t), nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png for an image with alpha", got)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(rr.Body.Bytes())); err != nil || format != "png" {
		t.Fatalf("body is %q, %v", format, err)
	}
}

func TestDisplayConvertsBMP(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "pic.bmp", "image/bmp", bmpFixture(t, 64, 32), nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("status %d, type %q: %s", rr.Code, rr.Header().Get("Content-Type"), rr.Body.String())
	}
	if rr.Header().Get("X-Original-Width") != "64" || rr.Header().Get("X-Original-Height") != "32" {
		t.Errorf("X-Original-* = %sx%s", rr.Header().Get("X-Original-Width"), rr.Header().Get("X-Original-Height"))
	}
}

func TestDisplayStatusCodes(t *testing.T) {
	tc := SetupTestEnv(t)
	tiff := displayResource(t, tc, "ok.tiff", "image/tiff", rgbTIFF(16, 16, 0, gradient), nil)
	other := displayResource(t, tc, "other.tiff", "image/tiff", rgbTIFF(16, 8, 0, gradient), nil)
	otherVersion := displayVersion(t, tc, other, 1, "image/tiff", rgbTIFF(24, 12, 0, gradient))
	ownVersion := displayVersion(t, tc, tiff, 1, "image/tiff", rgbTIFF(32, 20, 0, gradient))

	notConverted := map[string]string{
		"image/png": "p.png", "image/jpeg": "p.jpg", "image/gif": "p.gif", "image/webp": "p.webp",
		"image/svg+xml": "p.svg", "text/plain": "p.txt", "application/pdf": "p.pdf", "video/mp4": "p.mp4",
		"image/x-mvg": "p.mvg", "": "p.bin",
	}
	notConvertedURL := map[string]string{}
	for ct, name := range notConverted {
		r := displayResource(t, tc, name, ct, []byte("payload for "+ct), nil)
		notConvertedURL[ct] = fmt.Sprintf("/v1/resource/display?id=%d", r.ID)
	}

	cases := []struct {
		name, url string
		want      int
	}{
		{"no id", "/v1/resource/display", http.StatusBadRequest},
		{"zero id", "/v1/resource/display?id=0", http.StatusBadRequest},
		{"bad id", "/v1/resource/display?id=abc", http.StatusBadRequest},
		{"missing resource", "/v1/resource/display?id=999999", http.StatusNotFound},
		{"missing version", fmt.Sprintf("/v1/resource/display?id=%d&versionId=999999", tiff.ID), http.StatusNotFound},
		{"another resource's version", fmt.Sprintf("/v1/resource/display?id=%d&versionId=%d", tiff.ID, otherVersion.ID), http.StatusNotFound},
		{"own version", fmt.Sprintf("/v1/resource/display?id=%d&versionId=%d", tiff.ID, ownVersion.ID), http.StatusOK},
		{"current file", fmt.Sprintf("/v1/resource/display?id=%d", tiff.ID), http.StatusOK},
	}
	for ct, url := range notConvertedURL {
		cases = append(cases, struct {
			name, url string
			want      int
		}{"not convertible: " + ct, url, http.StatusUnsupportedMediaType})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rr := displayGet(tc, c.url, map[string]string{"Accept": "application/json"})
			if rr.Code != c.want {
				t.Fatalf("status %d, want %d: %s", rr.Code, c.want, rr.Body.String())
			}
			if c.want >= 400 && rr.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q on an error, want no-store", rr.Header().Get("Cache-Control"))
			}
		})
	}

	// The version's own bytes are converted, not the resource's current file.
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d&versionId=%d", tiff.ID, ownVersion.ID), nil)
	if rr.Header().Get("X-Original-Width") != "32" || rr.Header().Get("X-Original-Height") != "20" {
		t.Errorf("version converted to %sx%s, want its own 32x20", rr.Header().Get("X-Original-Width"), rr.Header().Get("X-Original-Height"))
	}
}

// A file in private storage is never served by resource ID, not even through a
// conversion that reads it directly.
func TestDisplayRefusesPrivateStorage(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "private.tiff", "image/tiff", rgbTIFF(8, 8, 0, gradient), nil)
	if err := tc.DB.Model(res).Update("location", "_exports/private.tiff").Error; err != nil {
		t.Fatal(err)
	}
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rr.Code)
	}
}

// A source past Go's decode byte budget but under 200 MP is not refused by Go: it
// goes to ImageMagick (TestDisplayWithGoSendsOverBudgetSourcesToImageMagick).
func TestDisplayRefusesFilesOverThePixelCaps(t *testing.T) {
	tc := SetupTestEnv(t)
	cases := map[string][2]int{
		"over 200 MP": {16000, 14000},
	}
	for name, dims := range cases {
		t.Run(name, func(t *testing.T) {
			res := displayResource(t, tc, "huge.tiff", "image/tiff", headerOnlyTIFF(dims[0], dims[1]), nil)
			rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
			if rr.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422: %s", rr.Code, rr.Body.String())
			}
			if rr.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", rr.Header().Get("Cache-Control"))
			}
			if !strings.Contains(rr.Body.String(), "megapixel") {
				t.Errorf("the refusal should say why: %s", rr.Body.String())
			}
		})
	}
}

func TestDisplayRefusesFilesOver200MB(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "fat.tiff", "image/tiff", rgbTIFF(8, 8, 0, gradient), nil)
	if err := tc.DB.Model(res).Update("file_size", 200<<20+1).Error; err != nil {
		t.Fatal(err)
	}
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", rr.Code)
	}
}

// Garbage under an image content type is a 422 whether or not ImageMagick is
// installed: Go rejects it, and ImageMagick (or its absence) cannot read it.
func TestDisplayAnswers422ForUndecodableFiles(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, ct := range []string{"image/tiff", "image/bmp", "image/heic", "image/vnd.adobe.photoshop"} {
		t.Run(ct, func(t *testing.T) {
			res := displayResource(t, tc, "garbage", ct, []byte("this is not an image, it is just some text"), nil)
			rr := displayGet(tc, fmt.Sprintf("/v1/resource/display?id=%d", res.ID), nil)
			if rr.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422: %s", rr.Code, rr.Body.String())
			}
			if rr.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", rr.Header().Get("Cache-Control"))
			}
		})
	}
}

// Without sign-in a copy whose URL names the file's hash is kept for good; any
// other URL revalidates. Either way an If-None-Match for the file's ETag is a 304
// (after the scoped lookup), and a different file's tag is not.
func TestDisplayCachingWithoutAuth(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "c.tiff", "image/tiff", rgbTIFF(40, 30, 0, gradient), nil)
	base := fmt.Sprintf("/v1/resource/display?id=%d", res.ID)

	named := displayGet(tc, base+"&v="+res.Hash, nil)
	if named.Code != http.StatusOK {
		t.Fatalf("status %d", named.Code)
	}
	if got := named.Header().Get("Cache-Control"); got != "private, max-age=31536000, immutable" {
		t.Errorf("v = hash: Cache-Control = %q", got)
	}
	etag := named.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"`) || !strings.Contains(etag, res.Hash) {
		t.Fatalf("ETag = %q, want a quoted tag naming the hash", etag)
	}

	for name, url := range map[string]string{"no v": base, "stale v": base + "&v=0000"} {
		rr := displayGet(tc, url, nil)
		if got := rr.Header().Get("Cache-Control"); got != "private, no-cache" {
			t.Errorf("%s: Cache-Control = %q, want private, no-cache", name, got)
		}
		if rr.Header().Get("ETag") != etag {
			t.Errorf("%s: ETag = %q, want %q", name, rr.Header().Get("ETag"), etag)
		}
	}

	notModified := displayGet(tc, base+"&v="+res.Hash, map[string]string{"If-None-Match": etag})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Fatalf("matching If-None-Match: %d with %d body bytes, want an empty 304", notModified.Code, notModified.Body.Len())
	}
	if got := notModified.Header().Get("Cache-Control"); got != "private, max-age=31536000, immutable" {
		t.Errorf("304 Cache-Control = %q", got)
	}
	if rr := displayGet(tc, base, map[string]string{"If-None-Match": `"somebody-else"`}); rr.Code != http.StatusOK {
		t.Errorf("a foreign tag got %d, want a full 200", rr.Code)
	}

	// A new file hash is a new tag: the old one no longer matches.
	if err := tc.DB.Model(res).Update("hash", "ffffffffffffffffffffffffffffffffffffffff").Error; err != nil {
		t.Fatal(err)
	}
	if rr := displayGet(tc, base, map[string]string{"If-None-Match": etag}); rr.Code != http.StatusOK {
		t.Errorf("the old tag after the hash changed got %d, want 200", rr.Code)
	}
}

// A missing resource answers 404 even when the caller holds a matching validator.
func TestDisplayNotModifiedStillRequiresTheResource(t *testing.T) {
	tc := SetupTestEnv(t)
	res := displayResource(t, tc, "gone.tiff", "image/tiff", rgbTIFF(10, 10, 0, gradient), nil)
	url := fmt.Sprintf("/v1/resource/display?id=%d", res.ID)
	etag := displayGet(tc, url, nil).Header().Get("ETag")
	if err := tc.DB.Delete(res).Error; err != nil {
		t.Fatal(err)
	}
	if rr := displayGet(tc, url, map[string]string{"If-None-Match": etag}); rr.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rr.Code)
	}
}

// With accounts on, no response is cacheable without asking: the browser's cache
// spans accounts, so even v = hash revalidates through the scoped handler. A
// principal confined to another subtree gets a 404 for the same URL and the same
// ETag, never the 304 the owner of the subtree gets.
func TestDisplayWithAuthRevalidatesAndHonorsSubtreeScope(t *testing.T) {
	tc := setupAuthEnv(t)
	inside := &models.Group{Name: "display-inside"}
	outside := &models.Group{Name: "display-outside"}
	for _, g := range []*models.Group{inside, outside} {
		if err := tc.DB.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}
	mine := displayResource(t, tc, "mine.tiff", "image/tiff", rgbTIFF(30, 20, 0, gradient), &inside.ID)
	theirs := displayResource(t, tc, "theirs.tiff", "image/tiff", rgbTIFF(31, 21, 0, gradient), &outside.ID)
	theirVersion := displayVersion(t, tc, theirs, 1, "image/tiff", rgbTIFF(33, 22, 0, gradient))

	scoped, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "display_scoped", Password: "password1", Role: models.RoleUser, ScopeGroupId: &inside.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := tc.AppCtx.CreateApiToken(scoped.ID, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	scopedAuth := map[string]string{"Authorization": "Bearer " + raw}
	adminAuth := map[string]string{"Authorization": roleBearer(t, tc, models.RoleAdmin)}

	mineURL := fmt.Sprintf("/v1/resource/display?id=%d&v=%s", mine.ID, mine.Hash)
	theirURL := fmt.Sprintf("/v1/resource/display?id=%d&v=%s", theirs.ID, theirs.Hash)

	rr := displayGet(tc, mineURL, scopedAuth)
	if rr.Code != http.StatusOK {
		t.Fatalf("scoped, inside: %d: %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Errorf("with auth and v = hash, Cache-Control = %q, want private, no-cache", got)
	}
	if rr.Header().Get("ETag") == "" {
		t.Error("expected an ETag")
	}
	hdr := map[string]string{"Authorization": scopedAuth["Authorization"], "If-None-Match": rr.Header().Get("ETag")}
	if again := displayGet(tc, mineURL, hdr); again.Code != http.StatusNotModified {
		t.Errorf("scoped, inside, matching If-None-Match: %d, want 304", again.Code)
	}

	adminResp := displayGet(tc, theirURL, adminAuth)
	if adminResp.Code != http.StatusOK {
		t.Fatalf("admin on the outside resource: %d", adminResp.Code)
	}
	for name, target := range map[string]string{
		"current file": theirURL,
		"version":      fmt.Sprintf("/v1/resource/display?id=%d&versionId=%d", theirs.ID, theirVersion.ID),
	} {
		withTag := map[string]string{"Authorization": scopedAuth["Authorization"], "If-None-Match": adminResp.Header().Get("ETag")}
		if rr := displayGet(tc, target, withTag); rr.Code != http.StatusNotFound {
			t.Errorf("scoped, outside (%s), matching If-None-Match: %d, want 404", name, rr.Code)
		}
		if rr := displayGet(tc, target, scopedAuth); rr.Code != http.StatusNotFound {
			t.Errorf("scoped, outside (%s): %d, want 404", name, rr.Code)
		}
	}
	// A version of an inside resource requested under the wrong resource id.
	crossed := fmt.Sprintf("/v1/resource/display?id=%d&versionId=%d", mine.ID, theirVersion.ID)
	if rr := displayGet(tc, crossed, adminAuth); rr.Code != http.StatusNotFound {
		t.Errorf("a version of another resource: %d, want 404", rr.Code)
	}
	if rr := displayGet(tc, mineURL, nil); rr.Code != http.StatusUnauthorized {
		t.Errorf("no credential: %d, want 401", rr.Code)
	}
}
