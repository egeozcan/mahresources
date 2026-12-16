package storedfile

import (
	"mime"
	"net/http"
	"strings"

	"mahresources/models"
)

// InlineSafeStoredContentType reports whether a stored file of this type may be
// shown inline from the application's own origin. The list is deliberately
// short: formats the browser renders without running author-supplied script in
// the page's origin. Everything else (HTML, SVG, XML, XHTML, JavaScript, an
// unknown or malformed type) is active until proven otherwise.
func InlineSafeStoredContentType(contentType string) bool {
	base, ok := models.ParseContentType(contentType)
	if !ok {
		return false
	}
	switch {
	case models.IsRasterImageContentType(base),
		strings.HasPrefix(base, "audio/"),
		strings.HasPrefix(base, "video/"),
		base == "application/pdf",
		base == "text/plain":
		return true
	}
	return false
}

// ApplyStoredFileSafety sets the headers that keep a user-supplied file from
// executing in the serving origin. It always sets X-Content-Type-Options:
// nosniff. A type that is not InlineSafeStoredContentType additionally gets
// "Content-Security-Policy: sandbox" (an opaque origin with scripts disabled,
// even if the file is opened directly or in a frame) and, when asDownload is
// true, "Content-Disposition: attachment". filename may be empty. An
// <img src> of an SVG is unaffected by either header.
//
// image/svg+xml is the one active type that is never made a download: the
// lightbox shows an SVG in an <object>, which a Content-Disposition: attachment
// response would not render. The sandbox alone already stops its script, since
// a sandboxed document has an opaque origin and scripts disabled.
//
// Call it before the first write; it only touches headers.
func ApplyStoredFileSafety(h http.Header, contentType, filename string, asDownload bool) {
	h.Set("X-Content-Type-Options", "nosniff")
	if InlineSafeStoredContentType(contentType) {
		return
	}
	h.Set("Content-Security-Policy", "sandbox")
	if !asDownload {
		return
	}
	if base, ok := models.ParseContentType(contentType); ok && base == "image/svg+xml" {
		return
	}
	disposition := "attachment"
	if filename != "" {
		if v := mime.FormatMediaType("attachment", map[string]string{"filename": filename}); v != "" {
			disposition = v
		}
	}
	h.Set("Content-Disposition", disposition)
}
