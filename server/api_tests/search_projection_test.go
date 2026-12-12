//go:build json1 && fts5

package api_tests

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// Search needs taxonomy and tag names, but loading full rows also fetches
// every template, stylesheet and metadata document for each page of hits.
func TestGlobalSearchReadsOnlyResultAndScoringFields(t *testing.T) {
	tc := SetupTestEnv(t)
	pool, err := tc.DB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	const term = "searchprojection"
	tag := &models.Tag{Name: term}
	require.NoError(t, tc.DB.Create(tag).Error)
	photo := &models.Resource{
		Name: "image", OriginalName: term, ContentType: "image/png",
		ResourceCategory: &models.ResourceCategory{Name: "Photograph"},
	}
	note := &models.Note{
		Name: "entry", Description: term, Tags: []*models.Tag{tag},
		NoteType: &models.NoteType{Name: "Journal"},
	}
	group := &models.Group{
		Name: "collection", Description: term, Tags: []*models.Tag{tag},
		Category: &models.Category{Name: "Album"},
	}
	for _, row := range []any{photo, note, group} {
		require.NoError(t, tc.DB.Create(row).Error)
	}

	const callback = "test:search_projection"
	seen := map[string]bool{}
	require.NoError(t, tc.DB.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		switch tx.Statement.Table {
		case "resources", "notes", "groups", "resource_categories", "note_types", "categories", "tags":
			seen[tx.Statement.Table] = true
			columns, _, _ := strings.Cut(tx.Statement.SQL.String(), " FROM ")
			if strings.Contains(columns, "*") || strings.Contains(columns, "meta") || strings.Contains(columns, "custom_") {
				t.Errorf("search read unnecessary fields from %s: %s", tx.Statement.Table, columns)
			}
		}
	}))
	t.Cleanup(func() { _ = tc.DB.Callback().Query().Remove(callback) })

	for _, backend := range []string{"LIKE", "FTS"} {
		t.Run(backend, func(t *testing.T) {
			score := 90 // exact original filename or tag name
			if backend == "FTS" {
				require.NoError(t, tc.AppCtx.InitFTS())
				score = 100 // first hit of each type
			}
			clear(seen)
			// Search one kind at a time so the query observer runs serially.
			for kind, display := range map[string]string{"resource": "Photograph", "note": "Journal", "group": "Album"} {
				res, err := tc.AppCtx.GlobalSearch(&query_models.GlobalSearchQuery{Query: term, Types: []string{kind}})
				require.NoError(t, err)
				require.Len(t, res.Results, 1, kind)
				hit := res.Results[0]
				require.Equal(t, display, hit.DisplayType)
				require.Equal(t, score, hit.Score, kind)
				if kind == "resource" {
					require.Equal(t, "image/png", hit.Extra["contentType"])
				} else {
					require.Equal(t, term, hit.Description)
				}
			}
			for _, table := range []string{"resources", "notes", "groups", "resource_categories", "note_types", "categories"} {
				require.True(t, seen[table], "missing query for %s", table)
			}
			require.Equal(t, backend == "LIKE", seen["tags"], "only LIKE uses tag names for scoring")
		})
	}
}
