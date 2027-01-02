package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/constants"
	"mahresources/models"
)

// A group's page shows only the first of its related groups. What saves a group
// must know all of them, because an update takes its list as the whole one (#278).
func groupRelatedOverLimit(t *testing.T, tc *TestContext) (hub *models.Group, want int, related func() int) {
	t.Helper()
	want = constants.MaxResultsPerPage + 10
	groups := make([]*models.Group, want)
	for i := range groups {
		groups[i] = &models.Group{Name: fmt.Sprintf("Related %d", i)}
	}
	require.NoError(t, tc.DB.Create(&groups).Error)
	hub = &models.Group{Name: "Hub"}
	require.NoError(t, tc.DB.Create(hub).Error)
	require.NoError(t, tc.DB.Model(hub).Omit("RelatedGroups.*").Association("RelatedGroups").Append(groups))
	related = func() int { return int(tc.DB.Model(hub).Association("RelatedGroups").Count()) }
	require.Equal(t, want, related())
	return hub, want, related
}

func testGroupEditFormHoldsEveryRelatedGroup(t *testing.T, tc *TestContext) {
	hub, want, related := groupRelatedOverLimit(t, tc)

	resp := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group/edit.json?id=%d", hub.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	var page struct {
		Groups []struct{ ID uint } `json:"groups"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &page))

	form := url.Values{"ID": {fmt.Sprint(hub.ID)}, "name": {"Hub"}}
	for _, g := range page.Groups {
		form.Add("groups", fmt.Sprint(g.ID))
	}
	resp = tc.MakeFormRequest(http.MethodPost, "/v1/group", form)
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	assert.Equal(t, want, related(), "related groups left after the form was saved as it was")
}

func testGroupPartialUpdateKeepsEveryRelatedGroup(t *testing.T, tc *TestContext) {
	hub, want, related := groupRelatedOverLimit(t, tc)

	resp := tc.MakeRequest(http.MethodPost, "/v1/group", map[string]any{"ID": hub.ID, "Name": "Hub 2"})
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	assert.Equal(t, want, related(), "after a JSON update of the name")

	resp = tc.MakeFormRequest(http.MethodPost, "/v1/group", url.Values{"ID": {fmt.Sprint(hub.ID)}, "name": {"Hub 3"}})
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	assert.Equal(t, want, related(), "after a form without the field")

	// An empty list that was sent still clears them.
	resp = tc.MakeRequest(http.MethodPost, "/v1/group", map[string]any{"ID": hub.ID, "Name": "Hub 4", "Groups": []uint{}})
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	assert.Zero(t, related(), "after an empty list")
}

func TestGroupEditFormHoldsEveryRelatedGroup(t *testing.T) {
	testGroupEditFormHoldsEveryRelatedGroup(t, SetupTestEnv(t))
}

func TestGroupPartialUpdateKeepsEveryRelatedGroup(t *testing.T) {
	testGroupPartialUpdateKeepsEveryRelatedGroup(t, SetupTestEnv(t))
}
