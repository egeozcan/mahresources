package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"testing"

	"mahresources/constants"
	"mahresources/models"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The list-page MRQL bar resolves `owner = "test"` and `tags = "keo"` to form
// selections by asking the entity's list endpoint for that name. A substring
// search capped at MaxResultsPerPage lost the exact entity once more than a
// page of names contained it, and the form then refused the query. ExactName
// filters by the whole name, case-insensitively, as MRQL compares names.

func exactNameLookupNames(t *testing.T, tc *TestContext, path, name string) []string {
	t.Helper()
	resp := tc.MakeRequest(http.MethodGet, path+"?ExactName="+url.QueryEscape(name), nil)
	require.Equal(t, http.StatusOK, resp.Code, "%s: %s", path, resp.Body.String())
	var rows []struct{ Name string }
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &rows))
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	sort.Strings(names)
	return names
}

func TestExactNameLookupFindsTheNameBeyondAPageOfSubstringMatches(t *testing.T) {
	assertExactNameLookup(t, SetupTestEnv(t))
}

func assertExactNameLookup(t *testing.T, tc *TestContext) {
	t.Helper()
	decoys := constants.MaxResultsPerPage + 5

	// The exact names are created first, so a newest-first substring search
	// would push them past the first page of decoys.
	tc.DB.Create(&models.Tag{Name: "Keo"})
	tc.CreateDummyGroup("test")
	tc.CreateDummyGroup("TEST")
	tc.CreateDummyNote("memo")
	tc.CreateDummyResource(t, "photo")
	for i := 0; i < decoys; i++ {
		tc.DB.Create(&models.Tag{Name: fmt.Sprintf("keo %d", i)})
		tc.CreateDummyGroup(fmt.Sprintf("my test %d", i))
		tc.CreateDummyNote(fmt.Sprintf("memo %d", i))
		tc.CreateDummyResource(t, fmt.Sprintf("photo %d", i))
	}

	assert.Equal(t, []string{"Keo"}, exactNameLookupNames(t, tc, "/v1/tags", "keo"))
	assert.Equal(t, []string{"Keo"}, exactNameLookupNames(t, tc, "/v1/tags/suggest", "keo"))
	assert.Equal(t, []string{"TEST", "test"}, exactNameLookupNames(t, tc, "/v1/groups", "Test"))
	assert.Equal(t, []string{"memo"}, exactNameLookupNames(t, tc, "/v1/notes", "MEMO"))
	assert.Equal(t, []string{"photo"}, exactNameLookupNames(t, tc, "/v1/resources", "photo"))
}

func TestExactNameLookupTreatsLikeWildcardsLiterally(t *testing.T) {
	tc := SetupTestEnv(t)
	tc.DB.Create(&models.Tag{Name: "50%"})
	tc.DB.Create(&models.Tag{Name: "500"})
	tc.DB.Create(&models.Tag{Name: "a_b"})
	tc.DB.Create(&models.Tag{Name: "axb"})

	assert.Equal(t, []string{"50%"}, exactNameLookupNames(t, tc, "/v1/tags", "50%"))
	assert.Equal(t, []string{"a_b"}, exactNameLookupNames(t, tc, "/v1/tags", "a_b"))
}
