package api_tests

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// The share page is the one page an anonymous outsider reads, so stored text
// on it is markup only where the page says so. Plain fields (the note's Name,
// heading text, todo labels, an app's title and label) are escaped by pongo2's
// autoescape; these tests pin that, each at its own element, so a `|safe`
// added to one of them fails.

// shareEscapeProbe is a payload marked with where it was stored, so an
// assertion can tell one field's output from another's.
func shareEscapeProbe(field string) string {
	return `<img src=x onerror="window.__xss='` + field + `'">`
}

// pongo2Escaper escapes the way pongo2's autoescape does (html.EscapeString
// writes " as &#34;, pongo2 as &quot;).
var pongo2Escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

// escapedProbe is the probe as pongo2's autoescape writes it.
func escapedProbe(field string) string {
	return pongo2Escaper.Replace(shareEscapeProbe(field))
}

// assertEscapedAt checks that the probe never reaches the page as markup and
// that its escaped form sits where want (a regexp with %s for the escaped
// probe) says it should.
func assertEscapedAt(t *testing.T, body, field, want string) {
	t.Helper()
	assert.NotContains(t, body, shareEscapeProbe(field), "%s: the probe reached the page as markup", field)
	re := regexp.MustCompile(fmt.Sprintf(want, regexp.QuoteMeta(escapedProbe(field))))
	assert.Regexp(t, re, body, "%s: the probe is shown as text in its element", field)
}

func TestSharePage_PlainFieldsAreEscaped(t *testing.T) {
	tc := SetupTestEnv(t)
	note := &models.Note{Name: shareEscapeProbe("name")}
	require.NoError(t, tc.DB.Create(note).Error)
	heading, err := json.Marshal(map[string]any{"text": shareEscapeProbe("heading"), "level": 1})
	require.NoError(t, err)
	tc.CreateDummyBlock(note.ID, "heading", string(heading), "a")
	todos, err := json.Marshal(map[string]any{"items": []map[string]string{{"id": "i1", "label": shareEscapeProbe("todo")}}})
	require.NoError(t, err)
	tc.CreateDummyBlock(note.ID, "todos", string(todos), "b")

	body := renderShare(t, tc, note.ID)
	assertEscapedAt(t, body, "name", `<h1[^>]*>%s</h1>`)
	assertEscapedAt(t, body, "name", `<title>[^<]*%s`)
	assertEscapedAt(t, body, "heading", `<h2[^>]*>%s</h2>`)
	assertEscapedAt(t, body, "todo", `<span[^>]*>\s*%s\s*</span>`)
}

func TestSharePage_AppTitleAndLabelAreEscaped(t *testing.T) {
	tc := newShareAppEnv(t)
	// The note's own name is plain, so only the app's fields carry the probe.
	a := addShareApp(t, tc, tc.CreateDummyNote("plain app note"), shareEscapeProbe("app"), `<p>app</p>`, true)
	page := a.get("/s/" + a.token)
	require.Equal(t, 200, page.Code, page.Body.String())
	body := page.Body.String()
	assertEscapedAt(t, body, "app", `<h2 class="note-app-title">%s</h2>`)
	assertEscapedAt(t, body, "app", `<section class="note-app" aria-label="%s"`)
	assertEscapedAt(t, body, "app", `<iframe class="note-app-frame" title="%s"`)
	assertEscapedAt(t, body, "app", `aria-label="Messages from %s"`)
}

// Stored Description and text-block markdown is sanitized on the share page
// with auth off too: unlike the primary server, whose readers are the
// operator's own accounts, the share page is read by anyone holding the link,
// and shared content can come from imports, plugins and agents rather than
// from the operator's hand. Raw HTML still renders on the primary (KAN-4).
func TestSharePage_AuthOff_StoredHTMLIsSanitized(t *testing.T) {
	tc := SetupTestEnv(t)
	descNote := &models.Note{Name: "raw-desc", Description: storedXSSPayload + "\n\n**kept**"}
	require.NoError(t, tc.DB.Create(descNote).Error)
	blockNote := &models.Note{Name: "raw-block"}
	require.NoError(t, tc.DB.Create(blockNote).Error)
	tc.CreateDummyBlock(blockNote.ID, "text", textBlockJSON(t, storedXSSPayload+"\n\n**kept**"), "a")

	for name, id := range map[string]uint{"Description": descNote.ID, "text block": blockNote.ID} {
		body := renderShare(t, tc, id)
		assertNoLiveStoredXSS(t, "share page, auth off ("+name+")", body)
		assert.Contains(t, body, "<strong>kept</strong>", "%s: markdown still renders", name)
	}
}
