package api_tests

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"mahresources/models"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The group Name filter treats a value wrapped in double quotes as an exact
// match and strips the quotes by slicing. A Name that is a single `"` both
// starts and ends with a quote, so the slice was [1:0] and the request
// panicked (#248). A lone quote is not a quoted name: it is a substring search
// for names containing a double quote.

// groupNameRequest fails the test, instead of crashing the package, when the
// request panics.
func groupNameRequest(t *testing.T, tc *TestContext, path string) (code int, body []byte) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("GET %s panicked: %v", path, r)
		}
	}()
	resp := tc.MakeRequest(http.MethodGet, path, nil)
	return resp.Code, resp.Body.Bytes()
}

type groupNameRows []struct{ Name string }

// groupNamesFrom reads the names from a /v1 list, which is a bare array, or
// from a page's .json route, which carries them under "groups".
func groupNamesFrom(t *testing.T, tc *TestContext, path string) []string {
	t.Helper()
	code, body := groupNameRequest(t, tc, path)
	require.Equal(t, http.StatusOK, code, "%s: %s", path, body)
	var rows groupNameRows
	if strings.HasPrefix(path, "/v1/") {
		require.NoError(t, json.Unmarshal(body, &rows), "%s: %s", path, body)
	} else {
		var page struct{ Groups groupNameRows }
		require.NoError(t, json.Unmarshal(body, &page), "%s: %s", path, body)
		rows = page.Groups
	}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	sort.Strings(names)
	return names
}

func TestGroupNameFilterLoneQuoteIsASubstringSearch(t *testing.T) {
	assertGroupNameLoneQuote(t, SetupTestEnv(t))
}

func assertGroupNameLoneQuote(t *testing.T, tc *TestContext) {
	t.Helper()
	quoted := tc.CreateDummyGroup(`say "hi"`)
	floppy := tc.CreateDummyGroup(`5" floppy`)
	tc.CreateDummyGroup("plain")
	// "inner" and "folder" have no quote; only their parent or child does.
	tc.DB.Create(&models.Group{Name: "inner", OwnerId: &quoted.ID})
	require.NoError(t, tc.DB.Model(floppy).Update("owner_id", tc.CreateDummyGroup("folder").ID).Error)

	withQuote := []string{`5" floppy`, `say "hi"`}
	assert.Equal(t, withQuote, groupNamesFrom(t, tc, "/v1/groups?Name=%22"))
	assert.Equal(t, withQuote, groupNamesFrom(t, tc, "/groups.json?Name=%22"))
	// The parent and child searches use the same substring match.
	assert.Equal(t, []string{`5" floppy`, "inner", `say "hi"`},
		groupNamesFrom(t, tc, "/v1/groups?Name=%22&SearchParentsForName=true"))
	assert.Equal(t, []string{`5" floppy`, "folder", `say "hi"`},
		groupNamesFrom(t, tc, "/v1/groups?Name=%22&SearchChildrenForName=true"))

	// Every other list built on the group scope answers without failing.
	for _, path := range []string{
		"/groups?Name=%22",
		"/groups/text?Name=%22",
		"/groups/timeline?Name=%22",
		"/v1/groups/timeline?Name=%22",
	} {
		code, body := groupNameRequest(t, tc, path)
		assert.Equal(t, http.StatusOK, code, "%s: %s", path, body)
	}

	// Control: a name wrapped in quotes is still an exact match.
	assert.Equal(t, []string{"plain"}, groupNamesFrom(t, tc, "/v1/groups?Name=%22plain%22"))
	assert.Empty(t, groupNamesFrom(t, tc, "/v1/groups?Name=%22pla%22"))
}
