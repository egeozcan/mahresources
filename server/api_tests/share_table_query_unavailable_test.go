package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/models"
)

const shareTableUnavailableText = "This table is unavailable right now."

func renderSharedTableNote(t *testing.T, tc *TestContext, queryID uint) string {
	t.Helper()
	note := tc.CreateDummyNote("table-share-note")
	createBlock(t, tc, note.ID, "table", "a", []byte(fmt.Sprintf(`{"queryId":%d,"queryParams":{}}`, queryID)))
	token := shareNote(t, tc, note.ID)
	rr := httptest.NewRecorder()
	setupShareServer(t, tc).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/s/"+token, nil))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	return rr.Body.String()
}

// A table block whose saved query fails shows a neutral placeholder, with no
// SQL or error text, instead of an empty table.
func TestShareTableBlock_FailedQueryRendersPlaceholder(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	q := createSavedQuery(t, tc, "broken", "SELECT * FROM no_such_table_xyz")
	body := renderSharedTableNote(t, tc, q.ID)
	assert.Contains(t, body, shareTableUnavailableText)
	assert.NotContains(t, body, "no_such_table_xyz")
	assert.NotContains(t, body, "no such table")
}

// A query row that was deleted is the same failure.
func TestShareTableBlock_DeletedQueryRendersPlaceholder(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	q := createSavedQuery(t, tc, "gone", "SELECT 1 AS one")
	id := q.ID
	require.NoError(t, tc.DB.Delete(&models.Query{}, id).Error)
	body := renderSharedTableNote(t, tc, id)
	assert.Contains(t, body, shareTableUnavailableText)
}

// A query that ran and returned no rows keeps the empty-table rendering.
func TestShareTableBlock_ZeroRowQueryHasNoPlaceholder(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	q := createSavedQuery(t, tc, "empty", "SELECT id, name FROM notes WHERE 1 = 0")
	body := renderSharedTableNote(t, tc, q.ID)
	assert.NotContains(t, body, shareTableUnavailableText)
}
