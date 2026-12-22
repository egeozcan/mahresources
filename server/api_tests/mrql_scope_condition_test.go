package api_tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/mrql"
	"mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

type scopeConditionFixture struct {
	home, trash, hidden models.Group
	tag                 models.Tag
}

// seedScopeCondition builds Home > Trash and, beside it, Hidden. Each group
// owns a resource and Trash a note too; one resource has no owner.
func seedScopeCondition(t *testing.T, tc *TestContext) *scopeConditionFixture {
	t.Helper()
	giveNameLookupsTime(t)
	f := &scopeConditionFixture{home: models.Group{Name: "Home"}, hidden: models.Group{Name: "Hidden"}, tag: models.Tag{Name: "seen"}}
	require.NoError(t, tc.DB.Create(&f.home).Error)
	f.trash = models.Group{Name: "Trash", OwnerId: &f.home.ID}
	require.NoError(t, tc.DB.Create(&f.trash).Error)
	require.NoError(t, tc.DB.Create(&f.hidden).Error)
	require.NoError(t, tc.DB.Create(&f.tag).Error)
	for name, owner := range map[string]*uint{"kept": &f.home.ID, "junk": &f.trash.ID, "secret": &f.hidden.ID, "loose": nil} {
		require.NoError(t, tc.DB.Create(&models.Resource{Name: name, OwnerId: owner, ContentType: "text/plain", Hash: name, Location: name}).Error)
	}
	require.NoError(t, tc.DB.Create(&models.Note{Name: "junk note", OwnerId: &f.trash.ID}).Error)
	return f
}

func renderMRQLShortcodes(appCtx *application_context.MahresourcesContext, group *models.Group, markup string) string {
	meta := template_filters.BuildMetaContextForEntity(group, appCtx)
	return shortcodes.Process(context.Background(), markup, *meta, nil, template_filters.BuildQueryExecutor(appCtx))
}

func runMRQLInAnyMode(t *testing.T, appCtx *application_context.MahresourcesContext, query string) (string, error) {
	t.Helper()
	parsed, err := mrql.Parse(query)
	require.NoError(t, err, query)
	require.NoError(t, mrql.Validate(parsed), query)
	if parsed.GroupBy != nil {
		parsed.EntityType = mrql.ExtractEntityType(parsed)
		result, err := appCtx.ExecuteMRQLGrouped(context.Background(), parsed)
		if err != nil {
			return "", err
		}
		return summarizeMRQLResult(t, result), nil
	}
	result, err := appCtx.ExecuteMRQL(context.Background(), query, 0, 0, nil)
	if err != nil {
		return "", err
	}
	return summarizeMRQLResult(t, result), nil
}

func TestMRQLScopeConditionOnEverySurface(t *testing.T) {
	runMRQLScopeConditionOnEverySurface(t, SetupTestEnv(t))
}

func runMRQLScopeConditionOnEverySurface(t *testing.T, tc *TestContext) {
	f := seedScopeCondition(t, tc)
	const outside = `type = resource AND scope != "Trash"`

	for _, c := range []struct{ query, want string }{
		{outside + ` ORDER BY name`, "kept,loose,secret"},
		{outside + ` COUNT()`, "count=3"},
		{`type = resource COUNT_IF(scope = "Trash") COUNT_IF(scope IN ("Home", "Hidden")) AS both`, "both=3 count_if_scope=1"},
		{outside + ` GROUP BY contentType COUNT()`, "contentType=text/plain count=3"},
		{outside + ` GROUP BY contentType`, "contentType=text/plain: kept,loose,secret; total=1"},
		// Notes, resources and groups at once.
		{`scope = "Trash" ORDER BY name`, "order:junk,junk note,Trash"},
		{`scope = "Home" AND scope NOT IN ("Trash") ORDER BY name`, "order:Home,kept"},
		{`type = resource AND scope != "Trash" SCOPE "Home"`, "kept"},
	} {
		got, err := runMRQLInAnyMode(t, tc.AppCtx, c.query)
		require.NoError(t, err, c.query)
		// The databases order upper and lower case differently.
		if strings.HasPrefix(c.want, "order:") {
			require.ElementsMatch(t, strings.Split(c.want[6:], ","), strings.Split(strings.TrimPrefix(got, "order:"), ","), c.query)
			continue
		}
		require.Equal(t, c.want, got, c.query)
	}

	names := func(body []byte) []string {
		var rows []models.Resource
		require.NoError(t, json.Unmarshal(body, &rows), string(body))
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return out
	}
	rr := tc.MakeRequest(http.MethodGet, resourceListURL(`scope != "Trash"`), nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"kept", "loose", "secret"}, names(rr.Body.Bytes()))

	rr = tc.MakeRequest(http.MethodPost, "/v1/mrql/export?format=csv", map[string]any{"query": outside})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "loose")
	require.NotContains(t, rr.Body.String(), "junk")

	for _, query := range []string{outside, outside + ` COUNT()`, outside + ` GROUP BY contentType`, `scope != "Trash"`} {
		rr = tc.MakeRequest(http.MethodPost, "/v1/mrql/explain", map[string]any{"query": query})
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", query, rr.Body.String())
	}

	// Within the group whose page it is on: a shortcode adds its own scope.
	rendered := renderMRQLShortcodes(tc.AppCtx, &f.home, `[mrql query='type = resource AND scope != "Trash"' format="list"]`)
	require.Contains(t, rendered, "kept")
	require.NotContains(t, rendered, "junk")
	require.NotContains(t, rendered, "loose")
	require.Equal(t, "yes", renderMRQLShortcodes(tc.AppCtx, &f.home, `[conditional mrql='scope = "Trash"' scope="global" eq="3"]yes[else]no[/conditional]`))

	rr = tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
		"Target": "mrql", "MRQLQuery": outside, "ExpectedCount": 3, "TagsOp": "add", "TagIds": []uint{f.tag.ID},
	})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	rr = tc.MakeRequest(http.MethodGet, resourceListURL(`tags = "seen"`), nil)
	require.ElementsMatch(t, []string{"kept", "loose", "secret"}, names(rr.Body.Bytes()))
}

// An unresolved group stops the query on every surface; it never runs with the
// condition left out.
func TestMRQLScopeConditionUnknownGroupStopsEverySurface(t *testing.T) {
	tc := SetupTestEnv(t)
	f := seedScopeCondition(t, tc)
	const message = `scope group not found: "Trsh". Did you mean "Trash"?`

	for _, query := range []string{
		`type = resource AND scope != "Trsh"`,
		`type = resource AND (name = "kept" OR scope = "Trsh")`,
		`type = resource AND scope != "Trsh" COUNT()`,
		`type = resource COUNT_IF(scope = "Trsh")`,
		`type = resource AND scope != "Trsh" GROUP BY contentType`,
		`scope != "Trsh"`,
		`type = resource SCOPE "Trsh"`,
	} {
		for _, path := range []string{"/v1/mrql", "/v1/mrql/export?format=json", "/v1/mrql/explain"} {
			rr := tc.MakeRequest(http.MethodPost, path, map[string]any{"query": query})
			require.Equal(t, http.StatusNotFound, rr.Code, "%s %s: %s", path, query, rr.Body.String())
			var body map[string]any
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
			require.Contains(t, fmt.Sprint(body), message, "%s %s", path, query)
		}
	}

	rr := tc.MakeRequest(http.MethodGet, resourceListURL(`scope != "Trsh"`), nil)
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	filterErr := tc.AppCtx.CheckMRQLFilter(mrql.EntityResource, `scope != "Trsh"`)
	require.NotNil(t, filterErr)
	require.Equal(t, message, filterErr.Message)
	require.Equal(t, []int{9, 6}, []int{filterErr.Pos, filterErr.Length})

	// The list page shows the message and no rows.
	rr = tc.MakeRequest(http.MethodGet, "/resources?"+url.Values{"mrql": {`scope != "Trsh"`}}.Encode(), nil)
	require.Contains(t, rr.Body.String(), "scope group not found")
	require.NotContains(t, rr.Body.String(), "junk")

	rendered := renderMRQLShortcodes(tc.AppCtx, &f.home, `[mrql query='type = resource AND scope != "Trsh"']`)
	require.Contains(t, rendered, "scope group not found")
	require.NotContains(t, rendered, "junk")

	rr = tc.MakeRequest(http.MethodPost, "/v1/resources/massEdit", map[string]any{
		"Target": "mrql", "MRQLQuery": `type = resource AND scope != "Trsh"`, "ExpectedCount": 4, "TagsOp": "add", "TagIds": []uint{f.tag.ID},
	})
	require.GreaterOrEqual(t, rr.Code, 400, rr.Body.String())
	require.Contains(t, rr.Body.String(), "scope group not found")
}

func TestMRQLScopeConditionWithinScope(t *testing.T) {
	runMRQLScopeConditionWithinScope(t, SetupTestEnv(t))
}

// runMRQLScopeConditionWithinScope: for a user confined to Home, the groups in
// it work as for anyone, and a group elsewhere gives the text of a missing one,
// for = and != alike and on each kind of context the server hands out.
func runMRQLScopeConditionWithinScope(t *testing.T, tc *TestContext) {
	f := seedScopeCondition(t, tc)
	principal := &auth.Principal{UserID: 1, Username: "confined", Role: models.RoleUser, ScopeGroupID: &f.home.ID}
	for label, confined := range map[string]*application_context.MahresourcesContext{
		"scoped handle": tc.AppCtx.WithPrincipal(principal),
		"mrql handle":   tc.AppCtx.WithMRQLPrincipal(context.Background(), principal),
	} {
		for query, want := range map[string]string{
			`type = resource AND scope != "Trash"`:         "kept",
			`type = resource AND scope = "Trash"`:          "junk",
			`type = resource AND scope = "Home" COUNT()`:   "count=2",
			`type = resource AND scope != "Home" COUNT()`:  "count=0",
			`type = resource COUNT_IF(scope != "Trash")`:   "count_if_scope=1",
			`type = resource AND scope != "Trash" SCOPE 0`: "kept",
		} {
			got, err := runMRQLInAnyMode(t, confined, query)
			require.NoError(t, err, "%s: %s", label, query)
			require.Equal(t, want, got, "%s: %s", label, query)
		}

		// Text by text, with only the name replaced.
		say := func(format string, value any) string {
			_, err := runMRQLInAnyMode(t, confined, fmt.Sprintf(format, value))
			require.Error(t, err, format)
			return strings.ReplaceAll(err.Error(), strings.Trim(fmt.Sprint(value), `"`), "X")
		}
		for _, format := range []string{
			`type = resource AND scope = %v`, `type = resource AND scope != %v`, `type = resource AND scope NOT IN ("Trash", %v)`,
			`type = resource COUNT_IF(scope = %v)`, `scope != %v`, `type = resource AND scope = %v GROUP BY contentType`,
		} {
			hidden, missing := say(format, `"Hidden"`), say(format, `"Absent"`)
			require.Equal(t, missing, hidden, "%s: %s", label, format)
			require.Contains(t, hidden, "scope group not found, or outside your part of the archive")
			require.Equal(t, say(format, 987654), say(format, f.hidden.ID), "%s: %s", label, format)
			// A near miss must not name the hidden group either.
			require.NotContains(t, say(format, `"Hiden"`), "Hidden")
		}
		require.Contains(t, say(`type = resource AND scope = %v`, `"Trsh"`), `Did you mean "Trash"?`)

		filterErr := confined.CheckMRQLFilter(mrql.EntityResource, `scope != "Hidden"`)
		require.NotNil(t, filterErr, label)
		require.Equal(t, `scope group not found, or outside your part of the archive: "Hidden"`, filterErr.Message, label)
	}

	// A principal that must be confined and has no group gets no rows, and finds
	// no group.
	denied := tc.AppCtx.WithMRQLPrincipal(context.Background(), &auth.Principal{Role: models.RoleGuest})
	got, err := runMRQLInAnyMode(t, denied, `type = resource AND scope != "Home"`)
	require.NoError(t, err)
	require.Empty(t, got)
	filterErr := denied.CheckMRQLFilter(mrql.EntityResource, `scope != "Home"`)
	require.NotNil(t, filterErr)
	require.Contains(t, filterErr.Message, "scope group not found")
}

func TestMRQLScopeConditionOverHTTPForConfinedUser(t *testing.T) {
	tc := setupAuthEnv(t)
	f := seedScopeCondition(t, tc)
	user, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "condition-scoped", Password: "password1", Role: models.RoleUser, ScopeGroupId: &f.home.ID,
	})
	require.NoError(t, err)
	token, _, err := tc.AppCtx.CreateApiToken(user.ID, "condition", nil)
	require.NoError(t, err)
	headers := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
	send := func(method, path, query string) (int, string) {
		var reader io.Reader
		if method == http.MethodPost {
			body, _ := json.Marshal(map[string]any{"query": query})
			reader = bytes.NewReader(body)
		}
		rr := doReq(tc, method, path, headers, nil, reader)
		return rr.Code, rr.Body.String()
	}
	for _, path := range []string{"/v1/mrql", "/v1/mrql/export?format=json", "/v1/mrql/explain"} {
		code, ok := send(http.MethodPost, path, `type = resource AND scope != "Trash"`)
		require.Equal(t, http.StatusOK, code, "%s: %s", path, ok)
		require.NotContains(t, ok, "secret")

		code, hidden := send(http.MethodPost, path, `type = resource AND scope != "Hidden"`)
		require.Equal(t, http.StatusNotFound, code, "%s: %s", path, hidden)
		code, missing := send(http.MethodPost, path, `type = resource AND scope != "Absent"`)
		require.Equal(t, http.StatusNotFound, code, "%s: %s", path, missing)
		require.Equal(t, strings.ReplaceAll(missing, "Absent", "Hidden"), hidden, path)
	}
	code, hidden := send(http.MethodGet, resourceListURL(`scope != "Hidden"`), "")
	require.Equal(t, http.StatusBadRequest, code, hidden)
	_, missing := send(http.MethodGet, resourceListURL(`scope != "Absent"`), "")
	require.Equal(t, strings.ReplaceAll(missing, "Absent", "Hidden"), hidden)
	code, body := send(http.MethodGet, resourceListURL(`scope != "Trash"`), "")
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, "kept")
	require.NotContains(t, body, "junk")

	// /validate checks the text only, so it cannot tell the two apart either.
	_, hidden = send(http.MethodPost, "/v1/mrql/validate", `type = resource AND scope != "Hidden"`)
	_, missing = send(http.MethodPost, "/v1/mrql/validate", `type = resource AND scope != "Absent"`)
	require.Equal(t, missing, hidden)
}

// The filter bar offers the condition, while the clause of the same name stays
// out of it.
func TestMRQLCompleteFilterModeOffersScopeCondition(t *testing.T) {
	tc := SetupTestEnv(t)
	complete := func(query string) []string {
		rr := tc.MakeRequest(http.MethodPost, "/v1/mrql/complete", map[string]any{
			"query": query, "cursor": len(query), "entityType": "resource", "filter": true,
		})
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var resp completeResp
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp))
		var values []string
		for _, s := range resp.Suggestions {
			values = append(values, s.Value)
		}
		return values
	}
	require.Contains(t, complete(""), "scope")
	require.Contains(t, complete(`tags = "a" AND `), "scope")
	require.Equal(t, []string{"=", "!=", "IN", "NOT IN"}, complete("scope "))
	require.Equal(t, []string{`"group name"`}, complete("scope != "))
	require.NotContains(t, complete(`scope = "Work" `), "SCOPE")
}
