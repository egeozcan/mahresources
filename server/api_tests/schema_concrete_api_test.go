package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
	"mahresources/models/query_models"
)

const apiConcreteSchema = `{
  "type": "object",
  "properties": {
    "status": { "type": "string", "enum": ["draft", "published"], "x-concrete": true },
    "rating": { "type": "integer", "minimum": 1, "maximum": 5, "x-concrete": true },
    "notes": { "type": "string" }
  },
  "required": ["status"]
}`

const apiAdvisorySchema = `{
  "type": "object",
  "properties": {
    "status": { "type": "string", "enum": ["draft", "published"] },
    "notes": { "type": "string" }
  },
  "required": ["status"]
}`

func TestSchemaConcreteAPI_EnforcementConflictsAndListFilter(t *testing.T) {
	tc := SetupTestEnv(t)

	// 1. Create advisory Category and a non-conforming Group.
	cat, err := tc.AppCtx.CreateCategory(&query_models.CategoryCreator{
		Name:       "Articles",
		MetaSchema: apiAdvisorySchema,
	})
	require.NoError(t, err)

	gBad, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{
		Name:       "Legacy Draft",
		CategoryId: cat.ID,
		Meta:       `{"status":"broken"}`,
	})
	require.NoError(t, err)

	// 2. Tighten Category to concrete via POST /v1/category.
	updateBody, _ := json.Marshal(map[string]any{
		"ID":         cat.ID,
		"Name":       cat.Name,
		"MetaSchema": apiConcreteSchema,
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/category", bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 3. GET /v1/category/schemaConflicts lists gBad.
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/category/schemaConflicts?id=%d", cat.ID), nil)
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var listResp struct {
		CheckState struct {
			HasConcrete bool   `json:"hasConcrete"`
			Status      string `json:"status"`
		} `json:"checkState"`
		TotalConflicts int64 `json:"totalConflicts"`
		Conflicts      []struct {
			EntityID   uint `json:"entityId"`
			Violations []struct {
				Path    string `json:"path"`
				Message string `json:"message"`
			} `json:"violations"`
		} `json:"conflicts"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.True(t, listResp.CheckState.HasConcrete)
	require.Equal(t, int64(1), listResp.TotalConflicts)
	require.Len(t, listResp.Conflicts, 1)
	require.Equal(t, gBad.ID, listResp.Conflicts[0].EntityID)
	require.NotEmpty(t, listResp.Conflicts[0].Violations)

	// 4. GET /v1/group/schemaConflict returns hasConflict=true for gBad.
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/group/schemaConflict?id=%d", gBad.ID), nil)
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var entResp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &entResp))
	require.Equal(t, true, entResp["hasConflict"])

	// 5. GET /v1/groups?HasSchemaConflict=true filters to gBad only.
	gGood, err := tc.AppCtx.CreateGroup(&query_models.GroupCreator{
		Name:       "Clean Article",
		CategoryId: cat.ID,
		Meta:       `{"status":"published","rating":5,"notes":12345}`,
	})
	require.NoError(t, err)

	req = httptest.NewRequest(http.MethodGet, "/v1/groups?HasSchemaConflict=true", nil)
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var filteredGroups []models.Group
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &filteredGroups))
	require.Len(t, filteredGroups, 1)
	require.Equal(t, gBad.ID, filteredGroups[0].ID)

	// 6. POST /v1/group with non-conforming Meta returns HTTP 400 + structured JSON.
	badGroupBody, _ := json.Marshal(map[string]any{
		"Name":       "Rejected",
		"CategoryId": cat.ID,
		"Meta":       `{"status":"invalid"}`,
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/group", bytes.NewReader(badGroupBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	var errPayload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errPayload))
	require.Equal(t, "concrete_schema_violation", errPayload["code"])
	require.NotEmpty(t, errPayload["violations"])

	// 7. POST /v1/group/editMeta with non-conforming value returns HTTP 400 + structured JSON.
	form := url.Values{}
	form.Set("path", "rating")
	form.Set("value", "99")
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/v1/group/editMeta?id=%d", gGood.ID), strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	errPayload = nil
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errPayload))
	require.Equal(t, "concrete_schema_violation", errPayload["code"])

	// 8. POST /v1/category/checkSchemaConflicts rechecks inline and succeeds.
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/v1/category/checkSchemaConflicts?id=%d", cat.ID), nil)
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 9. Multipart upload to concrete ResourceCategory with invalid Meta returns HTTP 400 + code.
	rc, err := tc.AppCtx.CreateResourceCategory(&query_models.ResourceCategoryCreator{
		Name:       "StrictMedia",
		MetaSchema: apiConcreteSchema,
	})
	require.NoError(t, err)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(t, mw.WriteField("ResourceCategoryId", fmt.Sprintf("%d", rc.ID)))
	require.NoError(t, mw.WriteField("Meta", `{"status":"bad"}`))
	part, err := mw.CreateFormFile("resource", "bad.txt")
	require.NoError(t, err)
	_, err = part.Write([]byte("hello-world-bytes"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req = httptest.NewRequest(http.MethodPost, "/v1/resource", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	errPayload = nil
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errPayload))
	require.Equal(t, "concrete_schema_violation", errPayload["code"])

	// 10. Carrier detail HTML page renders Schema Conflicts panel and entity detail renders callout.
	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/category?id=%d", cat.ID), nil)
	req.Header.Set("Accept", "text/html")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "data-testid=\"schema-conflicts-panel\"")

	req = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", gBad.ID), nil)
	req.Header.Set("Accept", "text/html")
	rec = httptest.NewRecorder()
	tc.Router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "data-testid=\"entity-schema-conflict-banner\"")
}
