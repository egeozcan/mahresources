package api_tests

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// The share page is the one page an anonymous outsider reads, so stored text
// on it is markup only where the page says so. Plain fields (the note's Name,
// heading text, todo labels, an app's title and label) are escaped by pongo2's
// autoescape; these tests pin that, so a `|safe` added to one of them fails.

const shareEscapeProbe = `<img src=x onerror="window.__xss=1">`

func assertEscapedOnSharePage(t *testing.T, where, body string) {
	t.Helper()
	assert.NotContains(t, body, shareEscapeProbe, "%s: the probe reached the page as markup", where)
	assert.Contains(t, body, `&lt;img src=x onerror=&quot;window.__xss=1&quot;&gt;`, "%s: the probe is shown as text", where)
}

func TestSharePage_PlainFieldsAreEscaped(t *testing.T) {
	tc := SetupTestEnv(t)
	note := &models.Note{Name: shareEscapeProbe}
	require.NoError(t, tc.DB.Create(note).Error)
	heading, err := json.Marshal(map[string]any{"text": shareEscapeProbe, "level": 1})
	require.NoError(t, err)
	tc.CreateDummyBlock(note.ID, "heading", string(heading), "a")
	todos, err := json.Marshal(map[string]any{"items": []map[string]string{{"id": "i1", "label": shareEscapeProbe}}})
	require.NoError(t, err)
	tc.CreateDummyBlock(note.ID, "todos", string(todos), "b")

	body := renderShare(t, tc, note.ID)
	assertEscapedOnSharePage(t, "name, heading and todo label", body)
	// Name (h1 and <title>), heading, todo label.
	assert.GreaterOrEqual(t, strings.Count(body, `&lt;img src=x`), 4)
}

func TestSharePage_AppTitleAndLabelAreEscaped(t *testing.T) {
	tc := newShareAppEnv(t)
	a := newShareApp(t, tc, shareEscapeProbe, `<p>app</p>`, true)
	page := a.get("/s/" + a.token)
	require.Equal(t, 200, page.Code, page.Body.String())
	assertEscapedOnSharePage(t, "app title and label", page.Body.String())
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
