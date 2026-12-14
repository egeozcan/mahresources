package server

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strings"
)

// The wrapper document an app runs in, and the headers its frame route sends
// (docs/plans/2026-12-14-note-apps.md, "Visitor surface"). The frame is served by
// its own route: the sandbox in its CSP gives it an opaque origin even when the
// URL is opened directly, and connect-src 'none' leaves the host bridge as its
// only data path.

//go:embed note_app_frame_shim.js
var noteAppFrameShim string

//go:embed note_app_frame.css
var noteAppFrameCSS string

// noteAppWrapperVersion is part of the frame's ETag. Bump it whenever the shim,
// the base CSS or the wrapper markup below changes; TestNoteAppWrapperVersion
// fails until you do, and records the hash it expects.
const noteAppWrapperVersion = "1"

// noteAppFrameCSP is the frame route's Content-Security-Policy, which the header
// unit test pins to the character. frame-ancestors 'self' was checked in Chromium,
// Firefox and WebKit by the pre-plan spike: the sandboxed frame renders inside a
// share page that sends frame-ancestors 'none' for itself.
const noteAppFrameCSP = "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline'; " +
	"style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; " +
	"connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

const noteAppFrameDocType = "<!doctype html>"

// setNoteAppFrameHeaders replaces the share server's default headers on a frame
// response. The frame must be embeddable by the share page, so X-Frame-Options
// goes and the CSP is the frame's own.
func setNoteAppFrameHeaders(h http.Header, etag string) {
	h.Del("X-Frame-Options")
	h.Set("Content-Security-Policy", noteAppFrameCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	if etag != "" {
		h.Set("ETag", etag)
	}
}

// noteAppFrameETag is the published content hash plus the wrapper version. The
// label joins it only when it differs from the title, because a label deduplicated
// against a sibling app ("Poll (2)") changes the document.
func noteAppFrameETag(contentHash, title, label string) string {
	tag := contentHash + "-v" + noteAppWrapperVersion
	if label != title {
		sum := sha256.Sum256([]byte(label))
		tag += "-" + hex.EncodeToString(sum[:4])
	}
	return `"` + tag + `"`
}

// noteAppFrameDocument wraps a fragment. title and lang are escaped here; the
// fragment is the app's own approved code and goes in as it is. withShim is false
// for the fixed pages that run no script (not published, over budget).
func noteAppFrameDocument(title, label, lang, fragment string, withShim bool) string {
	var b strings.Builder
	b.WriteString(noteAppFrameDocType)
	b.WriteString(`<html lang="`)
	b.WriteString(html.EscapeString(lang))
	b.WriteString(`"><head><meta charset="utf-8"><title>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</title><style>`)
	b.WriteString(noteAppFrameCSS)
	b.WriteString(`</style>`)
	if withShim {
		b.WriteString(`<script>`)
		b.WriteString(noteAppFrameShim)
		b.WriteString(`</script>`)
	}
	b.WriteString(`</head><body><main id="app" aria-label="`)
	b.WriteString(html.EscapeString(label))
	b.WriteString(`">`)
	b.WriteString(fragment)
	b.WriteString(`</main></body></html>`)
	return b.String()
}

// noteAppFixedPage is a page that runs no script: a sentence inside the wrapper.
func noteAppFixedPage(label, sentence string) string {
	return noteAppFrameDocument(label, label, "en", "<p>"+html.EscapeString(sentence)+"</p>", false)
}

func noteAppRetrySentence(seconds int) string {
	return fmt.Sprintf("Too many requests from your connection. Try again in %d seconds.", seconds)
}
