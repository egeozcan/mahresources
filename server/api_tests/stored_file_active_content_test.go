package api_tests

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// A stored resource is served with the content type it was stored under. On
// the share server (CSP allows inline script) and on the main origin (/files/),
// an uploaded text/html or image/svg+xml would therefore run its script in that
// origin. Active types must be attachments inside a CSP sandbox; the inline
// allow-list (raster images, audio, video, PDF, plain text) is untouched.
type storedFileCase struct {
	name        string
	ext         string
	contentType string
	body        string
	active      bool
}

var storedFileCases = []storedFileCase{
	{"html", "html", "text/html; charset=utf-8", "<script>alert(document.domain)</script>", true},
	{"svg", "svg", "image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, true},
	{"xhtml", "xhtml", "application/xhtml+xml", "<html xmlns='http://www.w3.org/1999/xhtml'><script>1</script></html>", true},
	{"xml", "xml", "text/xml", "<a/>", true},
	{"js", "js", "application/javascript", "alert(1)", true},
	{"unknown", "bin", "application/x-whatever", "x", true},
	{"malformed", "dat", "not a media type;;", "x", true},
	{"jpeg", "jpg", "image/jpeg", "jpegbytes", false},
	{"png", "png", "image/png", "pngbytes", false},
	{"mp4", "mp4", "video/mp4", "videobytes", false},
	{"mp3", "mp3", "audio/mpeg", "audiobytes", false},
	{"pdf", "pdf", "application/pdf", "%PDF-1.4", false},
	{"text", "txt", "text/plain; charset=utf-8", "hello", false},
}

func assertStoredFileHeaders(t *testing.T, h http.Header, c storedFileCase) {
	t.Helper()
	assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
	cd := h.Get("Content-Disposition")
	csp := h.Get("Content-Security-Policy")
	if c.active {
		// SVG is sandboxed but stays inline so the lightbox's <object> renders it.
		if c.name != "svg" {
			assert.True(t, strings.HasPrefix(cd, "attachment"), "Content-Disposition = %q", cd)
		}
		assert.Contains(t, csp, "sandbox", "Content-Security-Policy = %q", csp)
		return
	}
	assert.False(t, strings.HasPrefix(cd, "attachment"), "Content-Disposition = %q", cd)
	assert.NotContains(t, csp, "sandbox", "Content-Security-Policy = %q", csp)
}

func TestShareServerServesActiveResourcesAsSandboxedAttachments(t *testing.T) {
	tc := SetupTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	note := &models.Note{Name: "active-content-note"}
	require.NoError(t, tc.DB.Create(note).Error)
	for i, c := range storedFileCases {
		hash := "activehash" + string(rune('a'+i)) + strings.Repeat("0", 8)
		loc := "/resources/ac/" + hash + "." + c.ext
		require.NoError(t, afero.WriteFile(tc.Fs, loc, []byte(c.body), 0o644))
		res := &models.Resource{Name: "file." + c.ext, Hash: hash, Location: loc, ContentType: c.contentType}
		require.NoError(t, tc.DB.Create(res).Error)
		require.NoError(t, tc.DB.Model(note).Association("Resources").Append(res))
	}
	token, err := tc.AppCtx.ShareNote(note.ID)
	require.NoError(t, err)

	for i, c := range storedFileCases {
		t.Run(c.name, func(t *testing.T) {
			hash := "activehash" + string(rune('a'+i)) + strings.Repeat("0", 8)
			rr := shareGet(t, shareRouter, "/s/"+token+"/resource/"+hash)
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
			assert.Equal(t, c.body, rr.Body.String())
			assertStoredFileHeaders(t, rr.Header(), c)
			if !c.active {
				assert.Equal(t, c.contentType, rr.Header().Get("Content-Type"))
			}
		})
	}
}

func TestMainServerRawFilesServeActiveContentAsSandboxedAttachments(t *testing.T) {
	tc := SetupTestEnv(t)
	for _, c := range storedFileCases {
		t.Run(c.name, func(t *testing.T) {
			loc := "/resources/ac/raw/file." + c.ext
			require.NoError(t, afero.WriteFile(tc.Fs, loc, []byte(c.body), 0o644))
			rr := tc.MakeRequest(http.MethodGet, "/files"+loc, nil)
			require.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, c.body, rr.Body.String())
			// The type here comes from the extension, so only the safety
			// headers are compared, and only for types the extension maps.
			if c.name == "malformed" || c.name == "unknown" {
				return
			}
			assertStoredFileHeaders(t, rr.Header(), c)
		})
	}
}

func TestMainServerResourceViewRedirectLandsOnProtectedFile(t *testing.T) {
	tc := SetupTestEnv(t)
	loc := "/resources/ac/view/evil.html"
	require.NoError(t, afero.WriteFile(tc.Fs, loc, []byte("<script>1</script>"), 0o644))
	res := &models.Resource{Name: "evil.html", Hash: "viewhash0001", Location: loc, ContentType: "text/html"}
	require.NoError(t, tc.DB.Create(res).Error)

	rr := tc.MakeRequest(http.MethodGet, "/v1/resource/view?id="+strconv.Itoa(int(res.ID)), nil)
	require.Equal(t, http.StatusFound, rr.Code)
	file := tc.MakeRequest(http.MethodGet, rr.Header().Get("Location"), nil)
	require.Equal(t, http.StatusOK, file.Code)
	assertStoredFileHeaders(t, file.Header(), storedFileCase{active: true})
}
