package api_tests

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// Issue #152: GET /v1/resource/preview wrote the stored preview row's content
// type as the response Content-Type, inline. A row planted through group import
// with text/html made the main origin serve the archive author's HTML. Only a
// raster image preview may be served; anything else falls back to the
// placeholder.
func TestPreviewServesOnlyRasterImageRows(t *testing.T) {
	tc := SetupTestEnv(t)
	jpegBytes, pngBytes := tinyImages(t)
	cases := []struct {
		resourceType, previewType string
		served                    bool
	}{
		{"application/x-foo", "text/html", false},
		{"text/plain", "text/html; charset=utf-8", false},
		{"image/png", "image/svg+xml", false},
		{"application/octet-stream", "application/xhtml+xml", false},
		{"application/x-foo", "image/jpeg", true},
		{"application/x-foo", "image/png", true},
		{"application/x-foo", "image/png; x=\"<b>\"", true},
	}
	for i, c := range cases {
		res := &models.Resource{Name: "pv" + strconv.Itoa(i), Hash: "pvhash" + strconv.Itoa(i), ContentType: c.resourceType}
		if err := tc.DB.Create(res).Error; err != nil {
			t.Fatal(err)
		}
		data := []byte("<script>alert(document.domain)</script>")
		if c.served {
			data = jpegBytes
			if strings.HasPrefix(c.previewType, "image/png") {
				data = pngBytes
			}
		}
		row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: c.previewType, Data: data}
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}

		rr := tc.MakeRequest(http.MethodGet, "/v1/resource/preview?id="+strconv.Itoa(int(res.ID))+"&width=100&height=100", nil)
		got := rr.Header().Get("Content-Type")
		if c.served {
			if rr.Code != http.StatusOK || got != models.BaseContentType(c.previewType) {
				t.Errorf("%s preview: %d %q, want 200 %q", c.previewType, rr.Code, got, models.BaseContentType(c.previewType))
			}
			if !bytes.Equal(rr.Body.Bytes(), data) {
				t.Errorf("%s preview body is %d bytes, want the stored %d image bytes", c.previewType, rr.Body.Len(), len(data))
			}
			continue
		}
		if rr.Header().Get("Etag") != "" {
			t.Errorf("%s fallback kept ETag %q", c.previewType, rr.Header().Get("Etag"))
		}
		if rr.Code == http.StatusOK {
			t.Errorf("%s preview was served inline as %q", c.previewType, got)
		} else if rr.Code != http.StatusTemporaryRedirect || rr.Header().Get("Location") != "/public/placeholders/file.jpg" {
			t.Errorf("%s preview: %d %q, want the placeholder redirect", c.previewType, rr.Code, rr.Header().Get("Location"))
		}
	}
}

// tinyImages returns a real, decodable JPEG and PNG.
func tinyImages(t *testing.T) (jpegBytes, pngBytes []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var j, p bytes.Buffer
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&p, img); err != nil {
		t.Fatal(err)
	}
	return j.Bytes(), p.Bytes()
}

func previewGet(tc *TestContext, url, ifNoneMatch string) *httptest.ResponseRecorder {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	return rr
}

// A pre-fix ETag may name a cached HTML/SVG body; it must not earn a 304. For
// a row that may not be served the answer is the placeholder redirect with no
// ETag; for a raster row the current ETag still earns its 304 while the
// pre-fix format does not.
func TestPreviewOldFormatETagGetsNo304(t *testing.T) {
	tc := SetupTestEnv(t)

	t.Run("ineligible row", func(t *testing.T) {
		res := &models.Resource{Name: "pvetag", Hash: "pvetaghash", ContentType: "application/x-foo"}
		if err := tc.DB.Create(res).Error; err != nil {
			t.Fatal(err)
		}
		row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "text/html", Data: []byte("<script>1</script>")}
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		url := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=100&height=100"
		for _, v := range []string{"0", strconv.Itoa(int(row.ID))} {
			old := `"pvetaghash-100-100-` + v + `"`
			rr := previewGet(tc, url, old)
			if rr.Code != http.StatusTemporaryRedirect || rr.Header().Get("Location") != "/public/placeholders/file.jpg" {
				t.Errorf("old-format ETag %s: %d %q, want 307 to the placeholder", old, rr.Code, rr.Header().Get("Location"))
			}
			if got := rr.Header().Get("Etag"); got != "" {
				t.Errorf("old-format ETag %s: placeholder carries ETag %q", old, got)
			}
		}
	})

	t.Run("ineligible row, current-format ETag", func(t *testing.T) {
		res := &models.Resource{Name: "pvetagcur", Hash: "pvetagcurhash", ContentType: "application/x-foo"}
		if err := tc.DB.Create(res).Error; err != nil {
			t.Fatal(err)
		}
		row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "text/html", Data: []byte("<script>1</script>")}
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		url := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=100&height=100"
		cur := `"v2-pvetagcurhash-100-100-` + strconv.Itoa(int(row.ID)) + `"`
		for _, inm := range []string{cur, "W/" + cur, `"x", ` + cur, "*"} {
			rr := previewGet(tc, url, inm)
			if rr.Code != http.StatusTemporaryRedirect || rr.Header().Get("Location") != "/public/placeholders/file.jpg" {
				t.Errorf("If-None-Match %s: %d %q, want 307 to the placeholder", inm, rr.Code, rr.Header().Get("Location"))
			}
			if got := rr.Header().Get("Etag"); got != "" {
				t.Errorf("If-None-Match %s: placeholder carries ETag %q", inm, got)
			}
		}
	})

	t.Run("raster row", func(t *testing.T) {
		res := &models.Resource{Name: "pvetagok", Hash: "pvetagokhash", ContentType: "application/x-foo"}
		if err := tc.DB.Create(res).Error; err != nil {
			t.Fatal(err)
		}
		row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "image/jpeg", Data: []byte("jpegbytes")}
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		url := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=100&height=100"

		first := previewGet(tc, url, "")
		etag := first.Header().Get("Etag")
		if first.Code != http.StatusOK || etag == "" {
			t.Fatalf("first request: %d, ETag %q, want 200 with an ETag", first.Code, etag)
		}
		if want := `"v2-pvetagokhash-100-100-` + strconv.Itoa(int(row.ID)) + `"`; etag != want {
			t.Errorf("ETag %q, want %q", etag, want)
		}
		if rr := previewGet(tc, url, etag); rr.Code != http.StatusNotModified {
			t.Errorf("current ETag %s: %d, want 304", etag, rr.Code)
		}
		if rr := previewGet(tc, url, `"x", W/`+etag); rr.Code != http.StatusNotModified {
			t.Errorf("weak/list ETag: %d, want 304", rr.Code)
		}
		if rr := previewGet(tc, url, `"v2-pvetagokhash-100-100-0"`); rr.Code == http.StatusNotModified {
			t.Errorf("different tag earned 304")
		}
		for _, v := range []string{"0", strconv.Itoa(int(row.ID))} {
			old := `"pvetagokhash-100-100-` + v + `"`
			if rr := previewGet(tc, url, old); rr.Code == http.StatusNotModified {
				t.Errorf("old-format ETag %s got 304", old)
			} else if rr.Code != http.StatusOK {
				t.Errorf("old-format ETag %s: %d, want 200 with the body", old, rr.Code)
			}
		}
	})
}

// An opaque entity tag may contain commas and asterisks; none of it is a list
// separator or a wildcard. "*" counts only as the whole field value.
func TestPreviewIfNoneMatchQuotedTagIsOpaque(t *testing.T) {
	tc := SetupTestEnv(t)
	res := &models.Resource{Name: "pvopaque", Hash: "pvopaquehash", ContentType: "application/x-foo"}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatal(err)
	}
	row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "image/jpeg", Data: []byte("jpegbytes")}
	if err := tc.DB.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	url := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=100&height=100"
	cur := `"v2-pvopaquehash-100-100-` + strconv.Itoa(int(row.ID)) + `"`

	for _, inm := range []string{`"other,*,tag"`, `W/"a,*"`, `"a, *"`, `"x", *`, `"a,` + cur} {
		if rr := previewGet(tc, url, inm); rr.Code != http.StatusOK {
			t.Errorf("If-None-Match %s: %d, want 200", inm, rr.Code)
		}
	}
	for _, inm := range []string{"*", " * ", cur, `"a,*", ` + cur, `W/"a,b",W/` + cur} {
		if rr := previewGet(tc, url, inm); rr.Code != http.StatusNotModified {
			t.Errorf("If-None-Match %s: %d, want 304", inm, rr.Code)
		}
	}
}

// A 304 needs an eligible row for this very request. A resource with only a
// 100x100 row has no 50x50 preview (and cannot generate one), so a 50x50
// request is a placeholder redirect whatever If-None-Match says.
func TestPreview304NeedsEligibleRowForThisRequest(t *testing.T) {
	tc := SetupTestEnv(t)
	res := &models.Resource{Name: "pvsib", Hash: "pvsibhash", ContentType: "application/x-foo"}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatal(err)
	}
	good := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "image/jpeg", Data: []byte("jpegbytes")}
	if err := tc.DB.Create(good).Error; err != nil {
		t.Fatal(err)
	}
	id := strconv.Itoa(int(res.ID))
	url := "/v1/resource/preview?id=" + id + "&width=100&height=100"
	cur := `"v2-pvsibhash-100-100-` + strconv.Itoa(int(good.ID)) + `"`
	if rr := previewGet(tc, url, cur); rr.Code != http.StatusNotModified {
		t.Errorf("stored raster row with matching ETag: %d, want 304", rr.Code)
	}
	missing := "/v1/resource/preview?id=" + id + "&width=50&height=50"
	exact := `"v2-pvsibhash-50-50-` + strconv.Itoa(int(good.ID)) + `"`
	for _, inm := range []string{"*", exact} {
		rr := previewGet(tc, missing, inm)
		if rr.Code != http.StatusTemporaryRedirect || rr.Header().Get("Location") != "/public/placeholders/file.jpg" {
			t.Errorf("missing size, If-None-Match %s: %d %q, want 307 placeholder", inm, rr.Code, rr.Header().Get("Location"))
		}
	}
}

// A cold request generates the preview. Its ETag must name the row it served,
// so revalidating with that ETag immediately earns a 304 (not a stale tag from
// before the row existed), and the body matches the stored row. The resource
// is a real uploaded image and the requested rendition does not exist until
// the first GET creates it.
func TestPreviewColdRequestETagRevalidates(t *testing.T) {
	tc := SetupTestEnv(t)
	var src bytes.Buffer
	if err := png.Encode(&src, image.NewRGBA(image.Rect(0, 0, 400, 300))); err != nil {
		t.Fatal(err)
	}
	res, err := tc.AppCtx.AddResource(io.NopCloser(bytes.NewReader(src.Bytes())), "cold.png", &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: "pvcold"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rendition := func() *gorm.DB {
		return tc.DB.Model(&models.Preview{}).Where("resource_id = ? AND width = ? AND height = ?", res.ID, 100, 100)
	}
	var n int64
	if err := rendition().Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("requested rendition exists before the first GET: count %d err %v", n, err)
	}
	url := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=100&height=100"
	first := previewGet(tc, url, "")
	etag := first.Header().Get("Etag")
	if first.Code != http.StatusOK {
		t.Fatalf("cold request: %d", first.Code)
	}
	row := &models.Preview{}
	if err := rendition().First(row).Error; err != nil {
		t.Fatalf("first GET did not create the rendition: %v", err)
	}
	jpegBytes := row.Data
	if !bytes.Equal(first.Body.Bytes(), jpegBytes) {
		t.Fatalf("body (%d bytes) differs from the created row (%d bytes)", first.Body.Len(), len(jpegBytes))
	}
	if want := `"v2-` + res.Hash + `-100-100-` + strconv.Itoa(int(row.ID)) + `"`; etag != want {
		t.Fatalf("ETag %q, want %q", etag, want)
	}
	if rr := previewGet(tc, url, etag); rr.Code != http.StatusNotModified {
		t.Errorf("immediate revalidation with %s: %d, want 304", etag, rr.Code)
	}
	// Replacing the row changes the served row's ID, so the old tag misses.
	if err := tc.DB.Delete(row).Error; err != nil {
		t.Fatal(err)
	}
	repl := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "image/jpeg", Data: jpegBytes}
	if err := tc.DB.Create(repl).Error; err != nil {
		t.Fatal(err)
	}
	rr := previewGet(tc, url, etag)
	if rr.Code != http.StatusOK || rr.Header().Get("Etag") == etag {
		t.Errorf("after replacement: %d ETag %q, want 200 with a new ETag", rr.Code, rr.Header().Get("Etag"))
	}
}
