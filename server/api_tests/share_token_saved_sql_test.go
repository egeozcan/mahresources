package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"mahresources/models"
)

// #153: a shared note's table block runs its saved query as the sharer and
// renders every column on the anonymous share page. A generic "all notes"
// query published the share token of every other shared note there. The saved
// SQL handle now reads notes.share_token as NULL, and the schema listing query
// authors see leaves it out.
func TestShareTableBlockDoesNotPublishOtherShareTokens(t *testing.T) {
	tc := setupShareEnabledTestEnv(t)
	shareRouter := setupShareServer(t, tc)

	victim := &models.Note{Name: "victim", Description: "victim body"}
	require.NoError(t, tc.DB.Create(victim).Error)
	victimToken := shareNote(t, tc, victim.ID)

	query := &models.Query{Name: "all-notes", Text: "SELECT * FROM notes"}
	require.NoError(t, tc.DB.Create(query).Error)
	public := &models.Note{Name: "public"}
	require.NoError(t, tc.DB.Create(public).Error)
	createBlock(t, tc, public.ID, "table", "a", []byte(fmt.Sprintf(`{"queryId":%d,"queryParams":{}}`, query.ID)))
	publicToken := shareNote(t, tc, public.ID)

	req := httptest.NewRequest(http.MethodGet, "/s/"+publicToken, nil)
	rr := httptest.NewRecorder()
	shareRouter.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	body := rr.Body.String()
	require.Contains(t, body, "victim", "positive control: the query's other columns still render")
	require.NotContains(t, body, victimToken, "the share page published another note's share token")

	schema := tc.MakeRequest(http.MethodGet, "/v1/query/schema", nil)
	require.Equal(t, http.StatusOK, schema.Code, schema.Body.String())
	require.Contains(t, schema.Body.String(), `"share_created_at"`)
	require.False(t, strings.Contains(schema.Body.String(), `"share_token"`), "schema lists share_token: %s", schema.Body.String())
}
