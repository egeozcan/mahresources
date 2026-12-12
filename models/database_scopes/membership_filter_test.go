package database_scopes

import (
	"fmt"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestMembershipFilters(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tag{}, &models.LogEntry{}, &models.Group{},
		&models.Resource{}, &models.Note{}, &models.GroupRelation{}))
	require.NoError(t, models.EnsureSupplementalIndexes(db))
	// 10 also links to its owner. 11 links only to its other group. 12
	// and 14 have no owner. 13 has two paths to just one group. The
	// dangling link to 99 can occur on Postgres without foreign keys.
	require.NoError(t, db.Exec(`
		INSERT INTO groups (id) VALUES (1),(2);
		UPDATE groups SET created_at = datetime('2026-01-01', '+' || id || ' days');
		INSERT INTO notes (id,owner_id) VALUES (10,1),(11,2),(12,NULL),(13,1),(14,NULL);
		UPDATE notes SET created_at = datetime('2026-01-01', '+' || id || ' days');
		INSERT INTO groups_related_notes (group_id,note_id)
			VALUES (1,10),(2,10),(1,11),(1,12),(1,13),(1,14),(2,14),(2,99);
		INSERT INTO resources (id,owner_id) SELECT id,owner_id FROM notes;
		INSERT INTO groups_related_resources (group_id,resource_id) SELECT group_id,note_id FROM groups_related_notes;
	`).Error)

	explain := func(t *testing.T, stmt *gorm.Statement) string {
		t.Helper()
		var rows []struct{ Detail string }
		require.NoError(t, db.Raw("EXPLAIN QUERY PLAN "+stmt.SQL.String(), stmt.Vars...).Scan(&rows).Error)
		return fmt.Sprint(rows)
	}
	check := func(name, table string, scope func(*gorm.DB) *gorm.DB, want ...uint) string {
		var plan string
		t.Run(name, func(t *testing.T) {
			query := func() *gorm.DB { return db.Table(table).Scopes(scope) }
			var ids []uint
			require.NoError(t, query().Pluck("id", &ids).Error)
			require.ElementsMatch(t, want, ids)
			var count int64
			require.NoError(t, query().Count(&count).Error)
			require.Equal(t, int64(len(want)), count)

			// A count must start from indexed matches, even without a page limit.
			stmt := query().Session(&gorm.Session{DryRun: true}).Count(&count).Statement
			plan = explain(t, stmt)
			require.NotContains(t, plan, "CORRELATED")
			require.NotContains(t, plan, "SCAN "+table)
			require.Contains(t, plan, "SEARCH "+table)
		})
		return plan
	}
	notes := func(ids ...uint) func(*gorm.DB) *gorm.DB {
		return NoteQuery(&query_models.NoteQuery{Groups: ids}, true, db, Visibility{})
	}
	groups := func(q query_models.GroupQuery) func(*gorm.DB) *gorm.DB {
		return GroupQuery(&q, true, db, Visibility{})
	}
	// Aggregates benefit from starting at the selected groups. A page
	// within a broad group must be able to stop after the first matches
	// in date order, without sorting the whole group.
	page := func(name, table string, scope func(*gorm.DB) *gorm.DB, want ...uint) {
		t.Run(name, func(t *testing.T) {
			query := func() *gorm.DB { return db.Table(table).Scopes(scope).Limit(2) }
			var got []uint
			require.NoError(t, query().Pluck("id", &got).Error)
			require.Equal(t, want, got)
			stmt := query().Session(&gorm.Session{DryRun: true}).Pluck("id", &got).Statement
			plan := explain(t, stmt)
			require.Contains(t, plan, "idx_"+table+"_created_at")
			require.NotContains(t, plan, "TEMP B-TREE")
			if table == "groups" {
				// Look up this group's memberships. Walking every selected
				// member for every group gets expensive even for empty groups.
				require.Contains(t, plan, "owner_id=?")
			}
		})
	}
	page("one group page", "notes", NoteQuery(&query_models.NoteQuery{Groups: []uint{1}}, false, db, Visibility{}), 14, 13)
	page("two groups page", "notes", NoteQuery(&query_models.NoteQuery{Groups: []uint{1, 2}}, false, db, Visibility{}), 14, 11)
	page("notes page", "groups", GroupQuery(&query_models.GroupQuery{Notes: []uint{10, 11}}, false, db, Visibility{}), 2, 1)
	page("resources page", "groups", GroupQuery(&query_models.GroupQuery{Resources: []uint{10, 12}}, false, db, Visibility{}), 1)
	t.Run("mass edit keyset page", func(t *testing.T) {
		query := db.Model(&models.Note{}).Scopes(notes(1, 2)).Where("notes.id > ?", 10).Order("notes.id").Limit(2)
		var got []uint
		stmt := query.Session(&gorm.Session{DryRun: true}).Pluck("notes.id", &got).Statement
		require.NoError(t, query.Pluck("notes.id", &got).Error)
		require.Equal(t, []uint{11, 14}, got)
		require.Contains(t, explain(t, stmt), "rowid>?")
	})
	check("one group", "notes", notes(1, 1), 10, 11, 12, 13, 14)
	check("owner only or related", "notes", notes(2), 10, 11, 14)
	plan := check("both groups", "notes", notes(1, 2, 1), 10, 11, 14)
	// Even if one group owns every note, only notes with a link can match.
	require.NotContains(t, plan, "idx_notes_owner_id")
	check("hidden related group", "notes", NoteQuery(&query_models.NoteQuery{Ids: []uint{10}, Groups: []uint{1, 2}},
		true, db, Visibility{Confined: true, RootID: 1}))
	check("both notes", "groups", groups(query_models.GroupQuery{Notes: []uint{10, 11, 10}}), 1, 2)
	check("all resources", "groups", groups(query_models.GroupQuery{Resources: []uint{10, 11, 12, 12}}), 1)
	check("missing note", "groups", groups(query_models.GroupQuery{Notes: []uint{99}}))
	check("missing resource", "groups", groups(query_models.GroupQuery{Resources: []uint{99}}))
}
