//go:build fts5

package application_context

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

func TestSQLiteFTSStreamsGlobalSearch(t *testing.T) {
	ctx := createFacadeContext(t, "fts_stream")
	pool, err := ctx.db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	root := &models.Group{Name: "inside"}
	mustCreateFacade(t, ctx, root)
	child := &models.Group{Name: "child", OwnerId: &root.ID}
	mustCreateFacade(t, ctx, child)

	// All visible notes come after a full page of unowned matches.
	// The first note matches only the prefix.
	require.NoError(t, ctx.db.Exec(`WITH RECURSIVE seq(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<160
	) INSERT INTO notes(id, name, owner_id)
	SELECT i, CASE WHEN i=1 THEN 'inventory' ELSE 'invoice ' || i END,
		CASE WHEN i<=60 THEN NULL WHEN i%2=0 THEN ? ELSE ? END FROM seq`,
		root.ID, child.ID).Error)
	require.NoError(t, ctx.InitFTS())
	guest := ctx.WithPrincipal(scopedGuest(root.ID))

	// Under the owner filter the planner can visit hits in owner-index
	// order. Compare against the original query on this SQLite build.
	var scoped []models.Note
	require.NoError(t, guest.db.Where("notes.id IN (SELECT rowid FROM notes_fts WHERE notes_fts MATCH ?)", "invoice").
		Limit(50).Find(&scoped).Error)
	require.Len(t, scoped, 50)

	var sql string
	var args []any
	const callback = "test:fts_stream"
	require.NoError(t, ctx.db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "notes" {
			sql = tx.Statement.SQL.String()
			args = append([]any(nil), tx.Statement.Vars...)
		}
	}))
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(callback) })

	for _, tc := range []struct {
		term    string
		firstID uint
	}{{"=invoice", 2}, {"inv", 1}} {
		t.Run(tc.term, func(t *testing.T) {
			query := &query_models.GlobalSearchQuery{Query: tc.term, Limit: 50, Types: []string{"note"}}
			sql = ""
			page, err := ctx.GlobalSearch(query)
			require.NoError(t, err)
			require.Len(t, page.Results, 50)
			for i, hit := range page.Results {
				require.Equal(t, tc.firstID+uint(i), hit.ID)
				require.Equal(t, 100-i, hit.Score)
			}
			var plan []struct{ Detail string }
			require.NoError(t, ctx.db.Raw("EXPLAIN QUERY PLAN "+sql, args...).Scan(&plan).Error)
			details := fmt.Sprint(plan)
			require.Contains(t, details, "notes_fts VIRTUAL TABLE")
			require.NotContains(t, details, "LIST SUBQUERY")
			require.NotContains(t, details, "TEMP B-TREE")

			visible, err := guest.GlobalSearch(query)
			require.NoError(t, err)
			require.Len(t, visible.Results, 50)
			for i, hit := range visible.Results {
				require.Greater(t, hit.ID, uint(60))
				require.Equal(t, scoped[i].ID, hit.ID)
				require.Equal(t, 100-i, hit.Score)
			}
		})
	}
}
