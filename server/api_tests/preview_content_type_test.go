package api_tests

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"mahresources/models"
)

// Issue #152: GET /v1/resource/preview wrote the stored preview row's content
// type as the response Content-Type, inline. A row planted through group import
// with text/html made the main origin serve the archive author's HTML. Only a
// raster image preview may be served; anything else falls back to the
// placeholder.
func TestPreviewServesOnlyRasterImageRows(t *testing.T) {
	tc := SetupTestEnv(t)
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
		row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: c.previewType,
			Data: []byte("<script>alert(document.domain)</script>")}
		if err := tc.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}

		rr := tc.MakeRequest(http.MethodGet, "/v1/resource/preview?id="+strconv.Itoa(int(res.ID))+"&width=100&height=100", nil)
		got := rr.Header().Get("Content-Type")
		if c.served {
			if rr.Code != http.StatusOK || got != models.BaseContentType(c.previewType) {
				t.Errorf("%s preview: %d %q, want 200 %q", c.previewType, rr.Code, got, models.BaseContentType(c.previewType))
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

// A pre-fix ETag may name a cached HTML/SVG body; it must not earn a 304.
func TestPreviewOldFormatETagGetsNo304(t *testing.T) {
	tc := SetupTestEnv(t)
	res := &models.Resource{Name: "pvetag", Hash: "pvetaghash", ContentType: "application/x-foo"}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatal(err)
	}
	row := &models.Preview{ResourceId: &res.ID, Width: 100, Height: 100, ContentType: "text/html", Data: []byte("<script>1</script>")}
	if err := tc.DB.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	url := "/v1/resource/preview?id=" + strconv.Itoa(int(res.ID)) + "&width=100&height=100"
	var old string
	for _, v := range []string{"0", strconv.Itoa(int(row.ID))} {
		old = `"pvetaghash-100-100-` + v + `"`
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("If-None-Match", old)
		rr := httptest.NewRecorder()
		tc.Router.ServeHTTP(rr, req)
		if rr.Code == http.StatusNotModified {
			t.Errorf("old-format ETag %s got 304", old)
		}
	}
}
