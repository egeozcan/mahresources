package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/models"
	"mahresources/mrql"
)

const vacatonHint = `No tag named "vacaton". Did you mean "vacation"?`

func giveNameLookupsTime(t *testing.T) {
	t.Helper()
	before := application_context.MRQLNameLookupTimeout
	application_context.MRQLNameLookupTimeout = time.Minute
	t.Cleanup(func() { application_context.MRQLNameLookupTimeout = before })
}

func seedHintTag(t *testing.T, tc *TestContext) models.Tag {
	t.Helper()
	giveNameLookupsTime(t)
	tag := models.Tag{Name: "vacation"}
	require.NoError(t, tc.DB.Create(&tag).Error)
	return tag
}

func TestMRQLValidateReturnsHints(t *testing.T) {
	tc := SetupTestEnv(t)
	seedHintTag(t, tc)

	type response struct {
		Valid  bool
		Errors []map[string]any
		Hints  []mrql.Hint
	}
	validate := func(body map[string]any) response {
		rr := tc.MakeRequest(http.MethodPost, "/v1/mrql/validate", body)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var got response
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		return got
	}
	got := validate(map[string]any{"query": ` type = note AND tags = "vacaton"`})
	require.Equal(t, response{Valid: true, Hints: []mrql.Hint{{Message: vacatonHint, Pos: 24, Length: 9}}}, got)

	got = validate(map[string]any{"query": `tags = "vacaton"`, "entityType": "note", "filter": true})
	require.Equal(t, response{Valid: true, Hints: []mrql.Hint{{Message: vacatonHint, Pos: 7, Length: 9}}}, got)

	require.Equal(t, response{Valid: true}, validate(map[string]any{"query": `tags = "Vacation"`}))
	got = validate(map[string]any{"query": `bogus = 1 AND tags = "vacaton"`})
	require.False(t, got.Valid)
	require.Empty(t, got.Hints)
}

// Running a query with an unknown name returns the same rows and status as
// before, and says so in the warnings of every response shape.
func TestMRQLExecutionWarnsAboutUnknownNames(t *testing.T) {
	tc := SetupTestEnv(t)
	tag := seedHintTag(t, tc)
	note := models.Note{Name: "Trip", Tags: []*models.Tag{&tag}}
	require.NoError(t, tc.DB.Create(&note).Error)

	run := func(method, path string, body any) map[string]any {
		rr := tc.MakeRequest(method, path, body)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var got map[string]any
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		return got
	}
	want := []any{vacatonHint}
	flat := `type = note AND tags != "vacaton" LIMIT 5`
	got := run(http.MethodPost, "/v1/mrql", map[string]any{"query": flat})
	require.Equal(t, want, got["warnings"])
	require.Len(t, got["notes"], 1)
	require.NotContains(t, run(http.MethodPost, "/v1/mrql", map[string]any{"query": `tags = "vacation" LIMIT 5`}), "warnings")

	require.Equal(t, want, run(http.MethodPost, "/v1/mrql", map[string]any{"query": `type = note AND tags = "vacaton" COUNT()`})["warnings"])
	require.Equal(t, want, run(http.MethodPost, "/v1/mrql", map[string]any{"query": `type = note AND tags = $t LIMIT 5`, "params": map[string]any{"t": "vacaton"}})["warnings"])

	saved, err := tc.AppCtx.CreateSavedMRQLQuery("hinted", flat, "")
	require.NoError(t, err)
	savedGrouped, err := tc.AppCtx.CreateSavedMRQLQuery("hinted-grouped", `type = note AND tags != "vacaton" GROUP BY name LIMIT 5`, "")
	require.NoError(t, err)
	for _, id := range []uint{saved.ID, savedGrouped.ID} {
		require.Equal(t, want, run(http.MethodPost, fmt.Sprintf("/v1/mrql/saved/run?id=%d", id), nil)["warnings"])
	}

	// A random sample's later pages come from its snapshot, which must not
	// collect the hint again.
	random := `type = note AND tags != "vacaton" ORDER BY RANDOM() LIMIT 5`
	first := run(http.MethodPost, "/v1/mrql?render=list", map[string]any{"query": random})
	require.Equal(t, want, first["warnings"])
	require.NotEmpty(t, first["snapshot"])
	second := run(http.MethodPost, "/v1/mrql?render=list", map[string]any{"query": random, "snapshot": first["snapshot"]})
	require.Equal(t, want, second["warnings"])
}

// Mass edit refuses a result with warnings, because they mean missing rows. A
// hint is not one of those.
func TestMRQLMassEditIgnoresHints(t *testing.T) {
	tc := SetupTestEnv(t)
	tag := seedHintTag(t, tc)
	note := models.Note{Name: "Trip"}
	require.NoError(t, tc.DB.Create(&note).Error)
	rr := tc.MakeRequest(http.MethodPost, "/v1/notes/massEdit", map[string]any{
		"Target": "mrql", "MRQLQuery": `type = note AND tags != "vacaton" LIMIT 5`, "ExpectedCount": 1,
		"TagsOp": "add", "TagIds": []uint{tag.ID},
	})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.EqualValues(t, 1, tc.DB.Model(&note).Association("Tags").Count())
}

// The MRQL endpoints run on a handle with no ORM scope filter, so the lookup
// itself must not tell a confined user about a group outside its subtree.
func TestMRQLHintsDoNotRevealHiddenGroups(t *testing.T) {
	tc := setupAuthEnv(t)
	giveNameLookupsTime(t)
	root := models.Group{Name: "Family"}
	require.NoError(t, tc.DB.Create(&root).Error)
	require.NoError(t, tc.DB.Create(&models.Group{Name: "Secret plans"}).Error)
	user, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "hint-scoped", Password: "password1", Role: models.RoleUser, ScopeGroupId: &root.ID,
	})
	require.NoError(t, err)
	token, _, err := tc.AppCtx.CreateApiToken(user.ID, "hints", nil)
	require.NoError(t, err)
	headers := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
	for _, name := range []string{"Secret plans", "Secret plan", "Nothing here"} {
		message := fmt.Sprintf("No group named %q.", name)
		query := fmt.Sprintf("type = resource AND owner = %q", name)
		body, _ := json.Marshal(map[string]any{"query": query})
		rr := doReq(tc, http.MethodPost, "/v1/mrql/validate", headers, nil, bytes.NewReader(body))
		var valid struct{ Hints []mrql.Hint }
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &valid))
		require.Len(t, valid.Hints, 1, rr.Body.String())
		require.Equal(t, message, valid.Hints[0].Message)

		rr = doReq(tc, http.MethodPost, "/v1/mrql", headers, nil, bytes.NewReader(body))
		var result struct{ Warnings []string }
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &result))
		require.Equal(t, []string{message}, result.Warnings)
	}
}
