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
		INSERT INTO notes (id,owner_id) VALUES (10,1),(11,2),(12,NULL),(13,1),(14,NULL);
		INSERT INTO groups_related_notes (group_id,note_id)
			VALUES (1,10),(2,10),(1,11),(1,12),(1,13),(1,14),(2,14),(2,99);
		INSERT INTO resources (id,owner_id) SELECT id,owner_id FROM notes;
		INSERT INTO groups_related_resources (group_id,resource_id) SELECT group_id,note_id FROM groups_related_notes;
	`).Error)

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
			var rows []struct{ Detail string }
			require.NoError(t, db.Raw("EXPLAIN QUERY PLAN "+stmt.SQL.String(), stmt.Vars...).Scan(&rows).Error)
			plan = fmt.Sprint(rows)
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
