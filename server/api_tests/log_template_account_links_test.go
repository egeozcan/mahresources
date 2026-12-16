package api_tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func logPageHTML(tc *TestContext, path string) string {
	req, _ := http.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Accept", "text/html")
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	return rr.Body.String()
}

// Account links filter by user id and keep the username as the label; an entry
// with an entity name but no entity id still shows the name; the filter sidebar
// offers a User ID field.
func TestLogTemplatesLinkAccountsByIDAndShowNameWithoutEntityID(t *testing.T) {
	tc := SetupTestEnv(t)
	uid := uint(7)
	acted := &models.LogEntry{Level: models.LogLevelInfo, Action: models.LogActionUpdate, EntityType: "plugin",
		EntityName: "name-only-<b>x", Message: "m", UserID: &uid, Username: "alice smith"}
	require.NoError(t, tc.DB.Create(acted).Error)

	list := logPageHTML(tc, "/logs")
	require.Contains(t, list, `href="/logs?UserID=7"`)
	require.Contains(t, list, ">alice smith<")
	require.NotContains(t, list, "/logs?Username=")
	require.Contains(t, list, "name-only-&lt;b&gt;x")
	require.Contains(t, list, `name="UserID"`)
	require.Contains(t, list, `name="Username"`)

	detail := logPageHTML(tc, fmt.Sprintf("/log?id=%d", acted.ID))
	require.Contains(t, detail, `href="/logs?UserID=7"`)
	require.Contains(t, detail, "name-only-&lt;b&gt;x")
}
