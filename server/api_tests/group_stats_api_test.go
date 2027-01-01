package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/contracts"
	"mahresources/models"
)

func TestGetGroupStatsAPI(t *testing.T) {
	tc := SetupTestEnv(t)

	// Missing / invalid ID -> 400.
	resp := tc.MakeRequest(http.MethodGet, "/v1/group/stats", nil)
	require.Equal(t, http.StatusBadRequest, resp.Code)
	resp = tc.MakeRequest(http.MethodGet, "/v1/group/stats?id=0", nil)
	require.Equal(t, http.StatusBadRequest, resp.Code)
	resp = tc.MakeRequest(http.MethodGet, "/v1/group/stats?id=-5", nil)
	require.Equal(t, http.StatusBadRequest, resp.Code)

	// Nonexistent ID -> 404.
	resp = tc.MakeRequest(http.MethodGet, "/v1/group/stats?id=999999", nil)
	require.Equal(t, http.StatusNotFound, resp.Code)

	// Create root + child + resources + note.
	root := &models.Group{Name: "API Stats Root"}
	require.NoError(t, tc.DB.Create(root).Error)
	child := &models.Group{Name: "API Stats Child", OwnerId: &root.ID}
	require.NoError(t, tc.DB.Create(child).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "r1", OwnerId: &root.ID, ResourceCategoryId: 1, FileSize: 2048}).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "r2", OwnerId: &child.ID, ResourceCategoryId: 1, FileSize: 4096}).Error)
	require.NoError(t, tc.DB.Create(&models.Note{Name: "n1", OwnerId: &child.ID}).Error)

	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/v1/group/stats?id=%d", root.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())

	var got contracts.GroupStatistics
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &got))
	require.Equal(t, contracts.GroupStatistics{
		GroupID:            root.ID,
		OwnResourcesCount:  1,
		OwnResourcesSize:   2048,
		OwnSubgroupsCount:  1,
		OwnNotesCount:      0,
		TreeResourcesCount: 2,
		TreeResourcesSize:  6144,
		TreeSubgroupsCount: 1,
		TreeMaxDepth:       1,
		TreeNotesCount:     1,
	}, got)
}

func TestGetGroupStatsAPI_ScopedPrincipal(t *testing.T) {
	tc := setupAuthEnv(t)

	inside := &models.Group{Name: "Scoped Stats Inside"}
	outside := &models.Group{Name: "Scoped Stats Outside"}
	require.NoError(t, tc.DB.Create(inside).Error)
	require.NoError(t, tc.DB.Create(outside).Error)

	child := &models.Group{Name: "Scoped Stats Child", OwnerId: &inside.ID}
	require.NoError(t, tc.DB.Create(child).Error)
	inRes := &models.Resource{Name: "in-r", OwnerId: &child.ID, ResourceCategoryId: 1, FileSize: 512}
	outRes := &models.Resource{Name: "out-r", OwnerId: &outside.ID, ResourceCategoryId: 1, FileSize: 1024}
	require.NoError(t, tc.DB.Create(inRes).Error)
	require.NoError(t, tc.DB.Create(outRes).Error)
	require.NoError(t, tc.DB.Model(inside).Association("RelatedResources").Append(inRes, outRes))

	guestBearer := scopedRoleBearer(t, tc, models.RoleGuest, inside.ID, "stats-guest")
	headers := map[string]string{"Authorization": guestBearer, "Accept": "application/json"}

	// Out-of-scope group -> 404.
	resp := doReq(tc, http.MethodGet, fmt.Sprintf("/v1/group/stats?id=%d", outside.ID), headers, nil, nil)
	require.Equal(t, http.StatusNotFound, resp.Code)

	// In-scope group -> 200, with out-of-scope related resource excluded.
	resp = doReq(tc, http.MethodGet, fmt.Sprintf("/v1/group/stats?id=%d", inside.ID), headers, nil, nil)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())

	var got contracts.GroupStatistics
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &got))
	require.Equal(t, int64(1), got.TreeResourcesCount)
	require.Equal(t, int64(512), got.TreeResourcesSize)
	require.Equal(t, int64(1), got.RelatedResourcesCount)
}
