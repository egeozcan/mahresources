package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mahresources/application_context"
	"mahresources/models"
)

// A tag's usage order (SortBy=most_used_<entity>) counted junction rows across
// the whole library, so a group-limited principal got tags ordered by usage on
// rows it cannot see. probe-hidden is older and used only under OUTSIDE;
// probe-visible is newer and used once inside the guest's subtree.
func runTagUsageOrderStopsAtTheSubtree(t *testing.T, tc *TestContext) {
	t.Helper()
	create := func(v any) {
		t.Helper()
		require.NoError(t, tc.DB.Create(v).Error)
	}
	outside := &models.Group{Name: "OUTSIDE"}
	create(outside)
	root := &models.Group{Name: "root"}
	create(root)

	hidden := &models.Tag{Name: "probe-hidden", CreatedAt: time.Now().Add(-time.Hour)}
	create(hidden)
	visible := &models.Tag{Name: "probe-visible", CreatedAt: time.Now()}
	create(visible)

	for _, name := range []string{"o1", "o2", "o3"} {
		create(&models.Resource{Name: name, OwnerId: &outside.ID, Hash: "tu-out" + name, Location: "tu-out" + name,
			Tags: []*models.Tag{hidden}})
	}
	create(&models.Resource{Name: "in", OwnerId: &root.ID, Hash: "tu-in", Location: "tu-in", Tags: []*models.Tag{visible}})
	create(&models.Note{Name: "out-note", OwnerId: &outside.ID, Tags: []*models.Tag{hidden}})
	create(&models.Note{Name: "in-note", OwnerId: &root.ID, Tags: []*models.Tag{visible}})
	create(&models.Group{Name: "out-group", OwnerId: &outside.ID, Tags: []*models.Tag{hidden}})
	create(&models.Group{Name: "in-group", OwnerId: &root.ID, Tags: []*models.Tag{visible}})
	// The guest's subtree holds one use of probe-visible per entity and none of
	// probe-hidden; the library holds more of probe-hidden for each.
	create(&models.Resource{Name: "o4", OwnerId: &outside.ID, Hash: "tu-out4", Location: "tu-out4", Tags: []*models.Tag{hidden}})
	create(&models.Note{Name: "out-note2", OwnerId: &outside.ID, Tags: []*models.Tag{hidden}})
	create(&models.Group{Name: "out-group2", OwnerId: &outside.ID, Tags: []*models.Tag{hidden}})

	guest, err := tc.AppCtx.CreateUser(&application_context.UserInput{
		Username: "tu-guest", Password: "password1", Role: models.RoleGuest, ScopeGroupId: &root.ID,
	})
	require.NoError(t, err)
	raw, _, err := tc.AppCtx.CreateApiToken(guest.ID, "t", nil)
	require.NoError(t, err)
	guestBearer := "Bearer " + raw
	adminBearer := unscopedAdminBearer(t, tc)

	order := func(bearer, path string) []string {
		rr := doReq(tc, http.MethodGet, path, map[string]string{"Accept": "application/json", "Authorization": bearer}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", path, rr.Body.String())
		var tags []models.Tag
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &tags), path)
		var names []string
		for _, tag := range tags {
			names = append(names, tag.Name)
		}
		return names
	}

	for _, base := range []string{"/v1/tags", "/v1/tags/suggest"} {
		for _, entity := range []string{"resource", "note", "group"} {
			sortBy := url.QueryEscape("most_used_" + entity)
			path := base + "?name=probe-&SortBy=" + sortBy
			assert.Equal(t, []string{"probe-visible", "probe-hidden"}, order(guestBearer, path), "guest %s", path)
			assert.Equal(t, []string{"probe-hidden", "probe-visible"}, order(adminBearer, path), "admin %s", path)
			asc := base + "?name=probe-&SortBy=" + url.QueryEscape("most_used_"+entity+" asc")
			assert.Equal(t, []string{"probe-visible", "probe-hidden"}, order(adminBearer, asc), "admin %s", asc)
		}
	}

	// Deny-all: a guest with no scope group counts nothing, so the tie falls to
	// the created_at default rather than to hidden usage.
}

func TestTagUsageOrderStopsAtTheSubtree(t *testing.T) {
	runTagUsageOrderStopsAtTheSubtree(t, setupAuthEnv(t))
}
