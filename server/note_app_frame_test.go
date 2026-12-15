package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

// The frame's headers are the sandbox: a change here must show up in every CI
// run, so the CSP is pinned to the character.
func TestNoteAppFrameHeadersArePinned(t *testing.T) {
	h := http.Header{}
	// What the share server's wrapper put there before the route ran.
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	setNoteAppFrameHeaders(h, `"abc-v1"`)

	const wantCSP = "sandbox allow-scripts allow-forms; default-src 'none'; script-src 'unsafe-inline'; " +
		"style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; " +
		"connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"
	want := map[string]string{
		"Content-Security-Policy": wantCSP,
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"Cache-Control":           "no-cache",
		"Etag":                    `"abc-v1"`,
		"Content-Type":            "text/html; charset=utf-8",
	}
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if _, ok := h["X-Frame-Options"]; ok {
		t.Error("X-Frame-Options must be removed so the share page can embed the frame")
	}
	if len(h) != len(want) {
		t.Errorf("frame sets %d headers, want exactly %d: %v", len(h), len(want), h)
	}
}

// The ETag is the published hash and the wrapper version, so a revalidation is a
// 304 while neither changed. A sibling-deduplicated label changes the document and
// therefore the tag.
func TestNoteAppFrameETag(t *testing.T) {
	if got := noteAppFrameETag("deadbeef", "Poll", "Poll"); got != `"deadbeef-v`+noteAppWrapperVersion+`"` {
		t.Errorf("etag = %s", got)
	}
	if noteAppFrameETag("h", "Poll", "Poll (2)") == noteAppFrameETag("h", "Poll", "Poll") {
		t.Error("a deduplicated label must change the etag")
	}
	if !etagMatches(`"x", "y"`, `"y"`) || !etagMatches(`W/"y"`, `"y"`) || etagMatches(`"z"`, `"y"`) || !etagMatches("*", `"y"`) {
		t.Error("etagMatches")
	}
}

// Changing the shim, the base CSS or the wrapper markup must bump
// noteAppWrapperVersion, so a cached frame revalidates. This fails with the new
// hash when any of them changes; bump the version and update both constants.
func TestNoteAppWrapperVersion(t *testing.T) {
	const wantVersion = "3"
	const wantHash = "2962f9c399475d22a97dd62b5b78dbc5e49773dfbeb366f208394e1ada7f2b08"
	sum := sha256.Sum256([]byte(
		noteAppFrameDocument("T", "L", "en", "<p>F</p>", true) + "\x00" + noteAppFixedPage("L", "S")))
	got := hex.EncodeToString(sum[:])
	if noteAppWrapperVersion != wantVersion || got != wantHash {
		t.Fatalf("the wrapper changed (sources hash %s, version %s): bump noteAppWrapperVersion and update wantVersion and wantHash here", got, noteAppWrapperVersion)
	}
}

func TestNoteAppFrameDocumentShape(t *testing.T) {
	doc := noteAppFrameDocument(`A <b>&"title`, `A <b>&"label`, `de-CH`, `<button>x</button>`, true)
	for _, want := range []string{
		`<!doctype html><html lang="de-CH">`,
		`<title>A &lt;b&gt;&amp;&#34;title</title>`,
		`<main id="app" aria-label="A &lt;b&gt;&amp;&#34;label"><button>x</button></main>`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("document lacks %q", want)
		}
	}
	// The shim comes before any app script, in the head.
	if i, j := strings.Index(doc, "window.mah"), strings.Index(doc, "<body>"); i < 0 || i > j {
		t.Error("the shim must be inline in the head")
	}
	if strings.Contains(noteAppFixedPage("L", "x"), "<script") {
		t.Error("a fixed page runs no script")
	}
	if !strings.Contains(noteAppFixedPage("L", "it's <b>"), "it&#39;s &lt;b&gt;") {
		t.Error("the sentence is escaped")
	}
}
