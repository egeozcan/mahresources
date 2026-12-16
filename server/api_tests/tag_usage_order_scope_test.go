package api_tests

import (
	"encoding/json"
	"fmt"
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

	// Creation order, newest first: probe-new, probe-old, probe-zero. Inside the
	// guest's subtree probe-old is used 3 times, probe-new once and probe-zero
	// never, so the scoped usage order (old, new, zero) differs from
	// created_at desc and from its reverse. Outside usage (probe-new 4 times,
	// probe-zero twice) would flip it if counted.
	zero := &models.Tag{Name: "probe-zero", CreatedAt: time.Now().Add(-2 * time.Hour)}
	create(zero)
	old := &models.Tag{Name: "probe-old", CreatedAt: time.Now().Add(-time.Hour)}
	create(old)
	newer := &models.Tag{Name: "probe-new", CreatedAt: time.Now()}
	create(newer)

	n := 0
	use := func(owner *models.Group, tag *models.Tag, times int) {
		for i := 0; i < times; i++ {
			n++
			id := fmt.Sprintf("tu%d", n)
			create(&models.Resource{Name: "r" + id, OwnerId: &owner.ID, Hash: id, Location: id, Tags: []*models.Tag{tag}})
			create(&models.Note{Name: "n" + id, OwnerId: &owner.ID, Tags: []*models.Tag{tag}})
			create(&models.Group{Name: "g" + id, OwnerId: &owner.ID, Tags: []*models.Tag{tag}})
		}
	}
	use(root, old, 3)
	use(root, newer, 1)
	use(outside, newer, 4)
	use(outside, zero, 2)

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
			desc := base + "?name=probe-&SortBy=" + url.QueryEscape("most_used_"+entity)
			asc := base + "?name=probe-&SortBy=" + url.QueryEscape("most_used_"+entity+" asc")
			assert.Equal(t, []string{"probe-old", "probe-new", "probe-zero"}, order(guestBearer, desc), "guest %s", desc)
			assert.Equal(t, []string{"probe-zero", "probe-new", "probe-old"}, order(guestBearer, asc), "guest %s", asc)
			assert.Equal(t, []string{"probe-new", "probe-old", "probe-zero"}, order(adminBearer, desc), "admin %s", desc)
			assert.Equal(t, []string{"probe-zero", "probe-old", "probe-new"}, order(adminBearer, asc), "admin %s", asc)
		}
	}

	// Deny-all (a scoped principal with no scope group) cannot be built here:
	// the API requires a scope group for guests and users
	// (ErrScopeGroupRequired). The builder test TestTagQueryMostUsedCountsOnlyVisibleRows
	// covers it with Visibility{Confined: true}.
}

func TestTagUsageOrderStopsAtTheSubtree(t *testing.T) {
	runTagUsageOrderStopsAtTheSubtree(t, setupAuthEnv(t))
}
