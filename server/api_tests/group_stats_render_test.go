package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/types"
)

func TestGroupDetailPage_StatisticsSectionAndOverride(t *testing.T) {
	tc := SetupTestEnv(t)

	// 1. Empty leaf group: Statistics panel exists but is collapsed in default state.
	empty := &models.Group{Name: "EmptyLeafStats"}
	require.NoError(t, tc.DB.Create(empty).Error)

	resp := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", empty.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	html := resp.Body.String()
	assert.Contains(t, html, `<details id="statistics" class="detail-collapsible mb-6" >`)
	assert.Contains(t, html, `<summary>Statistics</summary>`)
	assert.Contains(t, html, `Leaf group`)

	// 2. Populated hierarchy: Statistics panel auto-opens, shows direct & subtree counts,
	// links tree resources with includeSubgroups=true, and renders associations.
	root := &models.Group{Name: "PopulatedStatsRoot"}
	require.NoError(t, tc.DB.Create(root).Error)
	child := &models.Group{Name: "PopulatedStatsChild", OwnerId: &root.ID}
	require.NoError(t, tc.DB.Create(child).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "r1", OwnerId: &root.ID, ResourceCategoryId: 1, FileSize: 1024}).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "r2", OwnerId: &child.ID, ResourceCategoryId: 1, FileSize: 2048}).Error)
	require.NoError(t, tc.DB.Create(&models.Note{Name: "n1", OwnerId: &child.ID}).Error)
	tag := &models.Tag{Name: "render-stats-tag"}
	require.NoError(t, tc.DB.Create(tag).Error)
	require.NoError(t, tc.DB.Model(root).Association("Tags").Append(tag))

	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", root.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	html = resp.Body.String()
	assert.Contains(t, html, `<details id="statistics" class="detail-collapsible mb-6" open>`)
	assert.Contains(t, html, fmt.Sprintf(`/resources?ownerId=%d&amp;includeSubgroups=true`, root.ID))
	assert.Contains(t, html, `1 in tree`)
	assert.Contains(t, html, `depth 1`)
	assert.Contains(t, html, `data-testid="group-statistics-associations"`)

	// 3. Relations hidden in SectionConfig -> Relations association renders plain text (no #relations link).
	relType := &models.GroupRelationType{Name: "RenderStatsRel"}
	require.NoError(t, tc.DB.Create(relType).Error)
	require.NoError(t, tc.DB.Create(&models.GroupRelation{FromGroupId: &root.ID, ToGroupId: &child.ID, RelationTypeId: &relType.ID}).Error)

	catNoRel := &models.Category{
		Name:          "StatsNoRelationsCat",
		SectionConfig: types.JSON(`{"relations":{"state":"off"}}`),
	}
	require.NoError(t, tc.DB.Create(catNoRel).Error)
	require.NoError(t, tc.DB.Model(root).Update("category_id", catNoRel.ID).Error)

	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", root.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	html = resp.Body.String()
	assert.NotContains(t, html, `href="#relations"`)

	// 4. CustomStatistics override replaces built-in grid, auto-opens even on empty group,
	// and renders [stats] + [conditional stat=] shortcodes.
	catOverride := &models.Category{
		Name:                "StatsOverrideCat",
		CustomStatistics:    `<div class="my-custom-stats">[stats metric="tree_resources"] total / [stats metric="tree_resource_size" format="filesize"][conditional stat="tree_subgroups" gt="0"] (with kids)[/conditional]</div>`,
		CustomStatisticsCSS: `.my-custom-stats { font-weight: 700; }`,
	}
	require.NoError(t, tc.DB.Create(catOverride).Error)
	require.NoError(t, tc.DB.Model(root).Update("category_id", catOverride.ID).Error)

	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", root.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	html = resp.Body.String()
	assert.Contains(t, html, `<details id="statistics" class="detail-collapsible mb-6" open>`)
	assert.Contains(t, html, `2 total / 3.0 KB (with kids)`)
	assert.Contains(t, html, `.my-custom-stats { font-weight: 700; }`)
	assert.NotContains(t, html, `data-testid="group-statistics-grid"`)

	// 5. SectionConfig statistics.state = "off" hides section even when CustomStatistics is set.
	require.NoError(t, tc.DB.Model(catOverride).Update("section_config", types.JSON(`{"statistics":{"state":"off"}}`)).Error)
	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", root.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	html = resp.Body.String()
	assert.NotContains(t, html, `id="statistics"`)
	assert.NotContains(t, html, `2 total / 3.0 KB`)
}

func TestGroupDetailPage_StatsQueryDeduplicationAndSkip(t *testing.T) {
	tc := SetupTestEnv(t)

	// Category with BOTH CustomCSS (so {% custom_css %} runs in <head> BEFORE body
	// {% process_shortcodes %}) AND [stats] in CustomHeader + CustomSidebar,
	// while built-in Statistics section is also enabled.
	cat := &models.Category{
		Name:          "StatsCacheCat",
		CustomCSS:     `.cache-probe { color: #333; }`,
		CustomHeader:  `<div class="hdr-stats">[stats metric="own_resources"]-[stats metric="tree_resources"]</div>`,
		CustomSidebar: `<div class="side-stats">[conditional stat="tree_resources" gt="0"][stats metric="tree_resource_size" format="filesize"][/conditional]</div>`,
	}
	require.NoError(t, tc.DB.Create(cat).Error)
	g := &models.Group{Name: "StatsCacheGroup", CategoryId: &cat.ID}
	require.NoError(t, tc.DB.Create(g).Error)
	require.NoError(t, tc.DB.Create(&models.Resource{Name: "r1", OwnerId: &g.ID, ResourceCategoryId: 1, FileSize: 4096}).Error)

	// Count how many times the group-statistics CTE executes on the DB.
	var statsQueries atomic.Int64
	cbName := "test_count_group_stats_sql"
	registerCounter := func(db *gorm.DB) {
		_ = db.Callback().Row().Before("gorm:row").Register(cbName, func(tx *gorm.DB) {
			if tx.Statement != nil && strings.Contains(tx.Statement.SQL.String(), "tree_resources_size") {
				statsQueries.Add(1)
			}
		})
	}
	// Attach to both main DB and unscoped DB (GetGroupStatistics uses unscoped).
	registerCounter(tc.DB)
	t.Cleanup(func() {
		_ = tc.DB.Callback().Row().Remove(cbName)
	})

	// HTML detail page with built-in Statistics + CustomCSS + 3 [stats] + 1 [conditional stat=]:
	// must execute at most 1 stats SQL statement (shared via pageRenderReqCtx!).
	statsQueries.Store(0)
	resp := tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", g.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	body := resp.Body.String()
	assert.Contains(t, body, `1-1`)
	assert.Contains(t, body, `4.0 KB`)
	assert.Equal(t, int64(1), statsQueries.Load(), "built-in stats + custom_css + multiple [stats] tags must share 1 DB query")

	// /group.json also reuses preloaded groupStats with at most 1 stats SQL statement.
	statsQueries.Store(0)
	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group.json?id=%d", g.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	var jsonPayload map[string]any
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &jsonPayload))
	assert.Contains(t, jsonPayload, "groupStats")
	assert.NotContains(t, jsonPayload, "_preloadedGroupStats")
	assert.Equal(t, int64(1), statsQueries.Load(), "/group.json must share 1 DB query")

	// /groups list page must run 0 stats queries.
	statsQueries.Store(0)
	resp = tc.MakeRequest(http.MethodGet, "/groups", nil)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, int64(0), statsQueries.Load(), "/groups list must execute 0 stats queries")

	// Statistics off + no [stats] in templates -> 0 stats queries.
	catOff := &models.Category{
		Name:          "StatsOffCat",
		SectionConfig: types.JSON(`{"statistics":{"state":"off"}}`),
	}
	require.NoError(t, tc.DB.Create(catOff).Error)
	gOff := &models.Group{Name: "StatsOffGroup", CategoryId: &catOff.ID}
	require.NoError(t, tc.DB.Create(gOff).Error)

	statsQueries.Store(0)
	resp = tc.MakeRequest(http.MethodGet, fmt.Sprintf("/group?id=%d", gOff.ID), nil)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, int64(0), statsQueries.Load(), "disabled statistics with no [stats] shortcodes must execute 0 stats queries")
}
