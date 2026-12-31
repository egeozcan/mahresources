//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"mahresources/models"
)

func TestGetGroupStatistics_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	runGroupStatsHierarchyAndAssociations(t, ctx)
}

func TestGetGroupStatistics_Cycles_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	runGroupStatsCycles(t, ctx)
}

func TestGetGroupStatistics_ExplainUsesIndexes_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	require.NoError(t, models.EnsureSupplementalIndexes(ctx.db))
	require.NoError(t, models.EnsureRelationIncomingIndexOnOwnConnection(dsn))
	require.NoError(t, models.EnsureGroupStatsIndexesOnOwnConnection(dsn))

	rc := &models.ResourceCategory{Name: "ExplainStatsRC"}
	require.NoError(t, ctx.db.Create(rc).Error)
	relType := &models.GroupRelationType{Name: "ExplainStatsRelType"}
	require.NoError(t, ctx.db.Create(relType).Error)

	// Seed realistic row volumes across all queried tables so PostgreSQL
	// chooses index plans over small-table sequential scans.
	require.NoError(t, ctx.db.Exec(`
		INSERT INTO groups (name, description, created_at, updated_at)
		SELECT 'grp-' || g, '', NOW(), NOW()
		FROM generate_series(1, 2000) AS g
	`).Error)

	var targetID uint
	require.NoError(t, ctx.db.Raw("SELECT id FROM groups ORDER BY id LIMIT 1").Scan(&targetID).Error)
	require.NotZero(t, targetID)

	// Attach a couple of subgroups to targetID.
	require.NoError(t, ctx.db.Exec(`
		UPDATE groups SET owner_id = ?
		WHERE id IN (SELECT id FROM groups WHERE id > ? ORDER BY id LIMIT 3)
	`, targetID, targetID).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO resources (name, resource_category_id, owner_id, file_size, created_at, updated_at)
		SELECT 'res-' || i, ?, (SELECT id FROM groups ORDER BY id OFFSET (i % 2000) LIMIT 1), 1024, NOW(), NOW()
		FROM generate_series(1, 6000) AS i
	`, rc.ID).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO notes (name, owner_id, created_at, updated_at)
		SELECT 'note-' || i, (SELECT id FROM groups ORDER BY id OFFSET (i % 2000) LIMIT 1), NOW(), NOW()
		FROM generate_series(1, 4000) AS i
	`).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO tags (name, description, created_at, updated_at)
		SELECT 'tag-' || i, '', NOW(), NOW()
		FROM generate_series(1, 500) AS i
	`).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO group_tags (group_id, tag_id)
		SELECT g.id, t.id
		FROM (SELECT id FROM groups ORDER BY id LIMIT 500) g
		CROSS JOIN (SELECT id FROM tags ORDER BY id LIMIT 10) t
		ON CONFLICT DO NOTHING
	`).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO groups_related_resources (group_id, resource_id)
		SELECT g.id, r.id
		FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM groups LIMIT 1500) g
		JOIN (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM resources LIMIT 1500) r ON r.rn = g.rn
		ON CONFLICT DO NOTHING
	`).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO groups_related_notes (group_id, note_id)
		SELECT g.id, n.id
		FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM groups LIMIT 1500) g
		JOIN (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM notes LIMIT 1500) n ON n.rn = g.rn
		ON CONFLICT DO NOTHING
	`).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO group_related_groups (group_id, related_group_id)
		SELECT g1.id, g2.id
		FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM groups ORDER BY id LIMIT 1500) g1
		JOIN (SELECT id, ROW_NUMBER() OVER (ORDER BY id DESC) AS rn FROM groups ORDER BY id DESC LIMIT 1500) g2 ON g2.rn = g1.rn
		WHERE g1.id <> g2.id
		ON CONFLICT DO NOTHING
	`).Error)

	require.NoError(t, ctx.db.Exec(`
		INSERT INTO group_relations (from_group_id, to_group_id, relation_type_id, name, description, created_at, updated_at)
		SELECT g1.id, g2.id, ?, 'rel', '', NOW(), NOW()
		FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM groups ORDER BY id LIMIT 1500) g1
		JOIN (SELECT id, ROW_NUMBER() OVER (ORDER BY id DESC) AS rn FROM groups ORDER BY id DESC LIMIT 1500) g2 ON g2.rn = g1.rn
		WHERE g1.id <> g2.id
		ON CONFLICT DO NOTHING
	`, relType.ID).Error)

	for _, tbl := range []string{
		"groups", "resources", "notes", "tags", "group_tags",
		"groups_related_resources", "groups_related_notes", "group_related_groups", "group_relations", "group_relation_types",
	} {
		require.NoError(t, ctx.db.Exec("VACUUM ANALYZE "+tbl).Error)
	}

	sql, args := buildGroupStatsQuery(ctx.db, targetID, nil)
	var lines []string
	require.NoError(t, ctx.db.Raw("EXPLAIN "+sql, args...).Scan(&lines).Error)
	plan := strings.Join(lines, "\n")

	// Assert zero Seq Scan on every large table (tiny lookup tables like
	// group_relation_types may legitimately use a 1-page Seq Scan).
	for _, tbl := range []string{
		"resources", "notes", "groups", "group_tags", "group_relations",
		"groups_related_resources", "groups_related_notes", "group_related_groups",
	} {
		require.NotContains(t, plan, "Seq Scan on "+tbl, "unexpected Seq Scan on %s:\n%s", tbl, plan)
	}
	require.Contains(t, plan, "idx__resources__owner_id_file_size", "expected covering resource index in plan:\n%s", plan)
	require.Contains(t, plan, "idx__group_tags__group_id_tag_id", "expected covering group_tags index in plan:\n%s", plan)

	// Sanity check actual execution succeeds on the populated Postgres DB.
	stats, err := ctx.GetGroupStatistics(context.Background(), targetID)
	require.NoError(t, err)
	require.Equal(t, int64(3), stats.TreeSubgroupsCount)
}
