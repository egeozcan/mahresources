package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// A query grant whose scope reaches the group of an own-scoped collection
// grant (in any app) shows every visitor everyone's entries. Approval is not
// refused: the summary says so, in bold, in the dialog's lines and in the MCP
// confirmation's brief (finding 3).

func ownReachQueryApp(t *testing.T, e *ownerEnv, scopeGroup uint) *ownerApp {
	t.Helper()
	grant := fmt.Sprintf(`{"name":"all","kind":"query","label":"Everyone","config":{"mrql":"type = note","params":[],"fields":["id","name"],"scopeGroupId":%d,"limit":10}}`, scopeGroup)
	body := fmt.Sprintf(`{"name":"Reader","title":"Reader","html":%q,"grants":[%s]}`, ownerHTML, grant)
	w := e.req(ownerBearer, http.MethodPost, "/v1/note/app", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	g0 := m["grants"].([]any)[0].(map[string]any)
	return &ownerApp{noteID: uint(m["noteId"].(float64)), blockID: uint(m["blockId"].(float64)), hash: m["contentHash"].(string),
		grantID: uint(g0["id"].(float64)), grantVersion: uint(g0["version"].(float64))}
}

func ownReachLines(t *testing.T, e *ownerEnv, app *ownerApp) (lines []map[string]any, brief string) {
	t.Helper()
	m := decodeOwnerJSON(t, e.req(ownerBearer, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""))
	sum := m["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)
	for _, l := range sum["lines"].([]any) {
		lines = append(lines, l.(map[string]any))
	}
	return lines, sum["brief"].(string)
}

func TestNoteAppOwnReach_SummaryWarnsAndConfirmationCarriesTheMarker(t *testing.T) {
	ce := newConfirmEnv(t)
	own := ce.app() // an own-scoped collection grant "RSVPs" in group "Party"
	reader := ownReachQueryApp(t, ce.oe, own.group)

	lines, brief := ownReachLines(t, ce.oe, reader)
	var warn map[string]any
	for _, l := range lines {
		if strings.Contains(l["text"].(string), "every visitor's entries in group “Party” (#") {
			warn = l
		}
	}
	require.NotNil(t, warn, "%v", lines)
	assert.Equal(t, true, warn["strong"])
	assert.Contains(t, warn["text"], fmt.Sprintf("(#%d) through this query, although grant “RSVPs” shows each visitor only their own", own.group))
	assert.Contains(t, brief, "shows every visitor's entries")

	// A query over another group says nothing.
	other := ownReachQueryApp(t, ce.oe, ce.env.tc.CreateDummyGroup("Elsewhere").ID)
	otherLines, otherBrief := ownReachLines(t, ce.oe, other)
	for _, l := range otherLines {
		assert.NotContains(t, l["text"], "every visitor's entries")
	}
	assert.NotContains(t, otherBrief, "every visitor's entries")

	// The approval is not refused, and the person is shown the marker.
	var seen []string
	cs := ce.env.connect(t, clientOpts{bearer: ce.env.bearer, answer: accept, seen: &seen})
	res := callTool(t, cs, "call_operation", enableCall(reader, nil))
	require.False(t, res.IsError, resultText(res))
	require.Len(t, seen, 1)
	assert.Contains(t, seen[0], "shows every visitor's entries")
	var row models.NoteAppGrant
	require.NoError(t, ce.env.tc.DB.First(&row, reader.grantID).Error)
	assert.Equal(t, models.NoteAppGrantEnabled, row.State)
}

func TestNoteAppOwnReach_AllScopedAndWholeSystemQueries(t *testing.T) {
	e := newOwnerEnv(t, false)
	e.createApp(ownerNoAuth, ownerHTML, true)
	// A collection that lists everything shows nothing new through a query.
	wide := strings.Replace(ownerGrantJSON(e.tc.CreateDummyGroup("Open").ID, "Open"), `"listScope":"own"`, `"listScope":"all"`, 1)
	body := fmt.Sprintf(`{"name":"Open app","title":"Open","html":%q,"grants":[%s]}`, ownerHTML, wide)
	require.Equal(t, http.StatusCreated, e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", body).Code)

	// A whole-system query reaches every own-scoped group.
	grant := `{"name":"all","kind":"query","label":"Everything","config":{"mrql":"type = note","params":[],"fields":["id"],"scope":"everything","limit":10}}`
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", fmt.Sprintf(`{"name":"Sys","title":"Sys","html":%q,"grants":[%s]}`, ownerHTML, grant))
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	m := decodeOwnerJSON(t, w)
	sum := m["grants"].([]any)[0].(map[string]any)["summary"].(map[string]any)
	text := sum["text"].(string)
	assert.Contains(t, text, "although grant “RSVPs” shows each visitor only their own")
	assert.NotContains(t, text, "grant “Open”", "a grant that lists everything is not narrower than the query")
}

// A stored app block whose content cannot be read is a 500 with the generic body:
// the parser's own words, which can quote the stored text, stay in the server log
// (finding 5).
func TestNoteAppOwner_UnreadableStoredContentIsAGenericInternalError(t *testing.T) {
	e := newOwnerEnv(t, false)
	app := e.createApp(ownerNoAuth, ownerHTML, false)
	require.NoError(t, e.tc.DB.Model(&models.NoteBlock{}).Where("id = ?", app.blockID).
		Update("content", `{"html": "SECRET-STORED-TEXT", "title": 7}`).Error)

	for name, w := range map[string]*httptest.ResponseRecorder{
		"get": e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app?blockId=%d", app.blockID), ""),
		"put": e.req(ownerNoAuth, http.MethodPut, "/v1/note/app/content", fmt.Sprintf(`{"blockId":%d,"title":"x"}`, app.blockID)),
	} {
		assert.Equal(t, http.StatusInternalServerError, w.Code, name+" "+w.Body.String())
		assert.NotContains(t, w.Body.String(), "SECRET-STORED-TEXT", name)
		assert.NotContains(t, w.Body.String(), "json:", name)
		assert.Equal(t, "internal error", decodeOwnerJSON(t, w)["error"], name)
	}
}
