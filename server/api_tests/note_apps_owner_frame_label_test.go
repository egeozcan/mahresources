package api_tests

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The owner's page can hold the live and the draft frame of several apps, so
// their main landmarks need names that differ (finding 9): "Title (n)" among the
// note's apps with the same title, and "Draft of ..." for the draft frame.
func TestNoteAppOwnerFrame_LandmarkNamesAreUnique(t *testing.T) {
	e := newOwnerEnv(t, false)
	first := e.createApp(ownerNoAuth, ownerHTML, false)
	body := fmt.Sprintf(`{"noteId":%d,"title":"Party","html":%q}`, first.noteID, ownerHTML)
	w := e.req(ownerNoAuth, http.MethodPost, "/v1/note/app", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	second := uint(decodeOwnerJSON(t, w)["blockId"].(float64))

	frame := func(block uint, mode string) string {
		w := e.req(ownerNoAuth, http.MethodGet, fmt.Sprintf("/v1/note/app/frame?blockId=%d&mode=%s", block, mode), "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return w.Body.String()
	}
	assert.Contains(t, frame(first.blockID, "draft"), `<main id="app" aria-label="Draft of Party">`)
	assert.Contains(t, frame(second, "draft"), `<main id="app" aria-label="Draft of Party (2)">`)
	// Neither is published: the fixed page is named the same way.
	assert.Contains(t, frame(second, "published"), `aria-label="Party (2)"`)
}
