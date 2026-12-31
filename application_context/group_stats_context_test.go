package application_context

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/contracts"
	"mahresources/models"
)

func runGroupStatsHierarchyAndAssociations(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	bg := context.Background()

	// Empty leaf group.
	empty := &models.Group{Name: "Empty Leaf"}
	require.NoError(t, ctx.db.Create(empty).Error)

	emptyStats, err := ctx.GetGroupStatistics(bg, empty.ID)
	require.NoError(t, err)
	require.Equal(t, &contracts.GroupStatistics{GroupID: empty.ID}, emptyStats)
	require.False(t, emptyStats.HasAny())
	require.False(t, emptyStats.HasAssociations())

	// Nonexistent and zero IDs fail with ErrRecordNotFound.
	_, err = ctx.GetGroupStatistics(bg, 0)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = ctx.GetGroupStatistics(bg, 99999999)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// Build a 3-level hierarchy:
	//   root
	//     ├── childA (own 2 res = 3000B, 1 note)
	//     │     └── grandA1 (own 1 res = 5000B, 2 notes)
	//     └── childB (own 0 res, 0 notes)
	//   outside (separate root for associations & scoping)
	root := &models.Group{Name: "Root"}
	require.NoError(t, ctx.db.Create(root).Error)
	childA := &models.Group{Name: "ChildA", OwnerId: &root.ID}
	childB := &models.Group{Name: "ChildB", OwnerId: &root.ID}
	require.NoError(t, ctx.db.Create(childA).Error)
	require.NoError(t, ctx.db.Create(childB).Error)
	grandA1 := &models.Group{Name: "GrandA1", OwnerId: &childA.ID}
	require.NoError(t, ctx.db.Create(grandA1).Error)
	outside := &models.Group{Name: "Outside"}
	require.NoError(t, ctx.db.Create(outside).Error)

	rc := &models.ResourceCategory{Name: "DefaultStatsRC"}
	require.NoError(t, ctx.db.Create(rc).Error)
	mkRes := func(name string, owner *models.Group, size int64) *models.Resource {
		r := &models.Resource{Name: name, ResourceCategoryId: rc.ID, FileSize: size}
		if owner != nil {
			r.OwnerId = &owner.ID
		}
		require.NoError(t, ctx.db.Create(r).Error)
		return r
	}
	mkNote := func(name string, owner *models.Group) *models.Note {
		n := &models.Note{Name: name}
		if owner != nil {
			n.OwnerId = &owner.ID
		}
		require.NoError(t, ctx.db.Create(n).Error)
		return n
	}

	// Owned resources & notes across the tree.
	_ = mkRes("root-r1", root, 1000)
	_ = mkRes("childA-r1", childA, 1200)
	_ = mkRes("childA-r2", childA, 1800)
	_ = mkRes("grandA1-r1", grandA1, 5000)

	_ = mkNote("root-n1", root)
	_ = mkNote("childA-n1", childA)
	_ = mkNote("grandA1-n1", grandA1)
	_ = mkNote("grandA1-n2", grandA1)

	// Associations on root: one inside subtree, one outside subtree.
	inScopeRelRes := mkRes("in-scope-rel-res", childB, 500)
	outScopeRelRes := mkRes("out-scope-rel-res", outside, 900)
	inScopeRelNote := mkNote("in-scope-rel-note", childB)
	outScopeRelNote := mkNote("out-scope-rel-note", outside)
	require.NoError(t, ctx.db.Model(root).Association("RelatedResources").Append(inScopeRelRes, outScopeRelRes))
	require.NoError(t, ctx.db.Model(root).Association("RelatedNotes").Append(inScopeRelNote, outScopeRelNote))
	require.NoError(t, ctx.db.Model(root).Association("RelatedGroups").Append(childB, outside))

	// Typed relations on root: 1 outgoing in-scope, 1 outgoing out-of-scope, 1 incoming out-of-scope.
	relType := &models.GroupRelationType{Name: "StatsRelType"}
	require.NoError(t, ctx.db.Create(relType).Error)
	require.NoError(t, ctx.db.Create(&models.GroupRelation{FromGroupId: &root.ID, ToGroupId: &childA.ID, RelationTypeId: &relType.ID}).Error)
	require.NoError(t, ctx.db.Create(&models.GroupRelation{FromGroupId: &root.ID, ToGroupId: &outside.ID, RelationTypeId: &relType.ID}).Error)
	require.NoError(t, ctx.db.Create(&models.GroupRelation{FromGroupId: &outside.ID, ToGroupId: &root.ID, RelationTypeId: &relType.ID}).Error)

	// Tags on root.
	t1 := &models.Tag{Name: "stats-tag-1"}
	t2 := &models.Tag{Name: "stats-tag-2"}
	require.NoError(t, ctx.db.Create(t1).Error)
	require.NoError(t, ctx.db.Create(t2).Error)
	require.NoError(t, ctx.db.Model(root).Association("Tags").Append(t1, t2))

	// Unscoped admin view of root.
	// Note: inScopeRelRes (500B) is owned by childB, so tree resources = 1+2+1+1 = 5, size = 1000+1200+1800+5000+500 = 9500.
	// inScopeRelNote is owned by childB, so tree notes = 1+1+2+1 = 5.
	rootStats, err := ctx.GetGroupStatistics(bg, root.ID)
	require.NoError(t, err)
	require.Equal(t, &contracts.GroupStatistics{
		GroupID:               root.ID,
		OwnResourcesCount:     1,
		OwnResourcesSize:      1000,
		OwnSubgroupsCount:     2,
		OwnNotesCount:         1,
		TreeResourcesCount:    5,
		TreeResourcesSize:     9500,
		TreeSubgroupsCount:    3,
		TreeMaxDepth:          2,
		TreeNotesCount:        5,
		RelatedResourcesCount: 2,
		RelatedNotesCount:     2,
		RelatedGroupsCount:    2,
		RelationsCount:        3,
		TagsCount:             2,
	}, rootStats)
	require.True(t, rootStats.HasAny())
	require.True(t, rootStats.HasAssociations())

	// Mid-tree view (childA).
	childAStats, err := ctx.GetGroupStatistics(bg, childA.ID)
	require.NoError(t, err)
	require.Equal(t, &contracts.GroupStatistics{
		GroupID:            childA.ID,
		OwnResourcesCount:  2,
		OwnResourcesSize:   3000,
		OwnSubgroupsCount:  1,
		OwnNotesCount:      1,
		TreeResourcesCount: 3,
		TreeResourcesSize:  8000,
		TreeSubgroupsCount: 1,
		TreeMaxDepth:       1,
		TreeNotesCount:     3,
		RelationsCount:     1, // incoming from root
	}, childAStats)

	// Scoped principal confined to root's subtree:
	// - outside group returns ErrRecordNotFound
	// - root's associations pointing to outside are NOT counted!
	rootID := root.ID
	scopedCtx := ctx.WithPrincipal(&auth.Principal{
		UserID:       99,
		Role:         models.RoleGuest,
		ScopeGroupID: &rootID,
	})
	_, err = scopedCtx.GetGroupStatistics(bg, outside.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	scopedRootStats, err := scopedCtx.GetGroupStatistics(bg, root.ID)
	require.NoError(t, err)
	require.Equal(t, &contracts.GroupStatistics{
		GroupID:               root.ID,
		OwnResourcesCount:     1,
		OwnResourcesSize:      1000,
		OwnSubgroupsCount:     2,
		OwnNotesCount:         1,
		TreeResourcesCount:    5,
		TreeResourcesSize:     9500,
		TreeSubgroupsCount:    3,
		TreeMaxDepth:          2,
		TreeNotesCount:        5,
		RelatedResourcesCount: 1, // only inScopeRelRes
		RelatedNotesCount:     1, // only inScopeRelNote
		RelatedGroupsCount:    1, // only childB
		RelationsCount:        1, // only root -> childA
		TagsCount:             2,
	}, scopedRootStats)

	// Confined principal bound for MRQL only (no ORM scope) fails closed with ErrGroupStatsUnavailable.
	mrqlScopedCtx := ctx.WithMRQLPrincipal(bg, &auth.Principal{
		UserID:       100,
		Role:         models.RoleUser,
		ScopeGroupID: &rootID,
	})
	_, err = mrqlScopedCtx.GetGroupStatistics(bg, root.ID)
	require.ErrorIs(t, err, contracts.ErrGroupStatsUnavailable)

	// Scope resolution failure (scope.err != nil) propagates scope.err rather than masking as ErrRecordNotFound.
	brokenScope := &scopeFilter{err: scopeUnavailable(errors.New("simulated subtree failure"))}
	brokenCtx := *ctx
	brokenCtx.db = ctx.db.WithContext(context.WithValue(context.Background(), scopeCtxKey{}, brokenScope))
	_, err = brokenCtx.GetGroupStatistics(bg, root.ID)
	require.Error(t, err)
	require.False(t, errors.Is(err, gorm.ErrRecordNotFound), "scope.err must never be masked as ErrRecordNotFound")
	require.True(t, errors.Is(err, brokenScope.err))
}

func runGroupStatsCycles(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	bg := context.Background()

	rc := &models.ResourceCategory{Name: "CycleStatsRC"}
	require.NoError(t, ctx.db.Create(rc).Error)

	// 1. Self-cycle: self.owner_id = self.id (bypassing write guards via raw SQL).
	selfGrp := &models.Group{Name: "SelfCycle"}
	require.NoError(t, ctx.db.Create(selfGrp).Error)
	require.NoError(t, ctx.db.Create(&models.Resource{Name: "self-r1", OwnerId: &selfGrp.ID, ResourceCategoryId: rc.ID, FileSize: 400}).Error)
	require.NoError(t, ctx.db.Exec("UPDATE groups SET owner_id = ? WHERE id = ?", selfGrp.ID, selfGrp.ID).Error)

	selfStats, err := ctx.GetGroupStatistics(bg, selfGrp.ID)
	require.NoError(t, err)
	require.Equal(t, int64(0), selfStats.OwnSubgroupsCount)
	require.Equal(t, int64(0), selfStats.TreeSubgroupsCount)
	require.Equal(t, int64(0), selfStats.TreeMaxDepth)
	require.Equal(t, int64(1), selfStats.OwnResourcesCount)
	require.Equal(t, int64(1), selfStats.TreeResourcesCount)
	require.Equal(t, int64(400), selfStats.TreeResourcesSize)

	// 2. Two-node cycle: A -> B -> A.
	a := &models.Group{Name: "CycleA"}
	require.NoError(t, ctx.db.Create(a).Error)
	b := &models.Group{Name: "CycleB", OwnerId: &a.ID}
	require.NoError(t, ctx.db.Create(b).Error)
	require.NoError(t, ctx.db.Create(&models.Resource{Name: "a-r1", OwnerId: &a.ID, ResourceCategoryId: rc.ID, FileSize: 100}).Error)
	require.NoError(t, ctx.db.Create(&models.Resource{Name: "b-r1", OwnerId: &b.ID, ResourceCategoryId: rc.ID, FileSize: 250}).Error)
	require.NoError(t, ctx.db.Exec("UPDATE groups SET owner_id = ? WHERE id = ?", b.ID, a.ID).Error)

	aStats, err := ctx.GetGroupStatistics(bg, a.ID)
	require.NoError(t, err)
	require.Equal(t, int64(1), aStats.OwnSubgroupsCount)
	require.Equal(t, int64(1), aStats.TreeSubgroupsCount)
	require.Equal(t, int64(1), aStats.TreeMaxDepth)
	require.Equal(t, int64(1), aStats.OwnResourcesCount)
	require.Equal(t, int64(100), aStats.OwnResourcesSize)
	require.Equal(t, int64(2), aStats.TreeResourcesCount)
	require.Equal(t, int64(350), aStats.TreeResourcesSize)
}

func TestGetGroupStatistics_SQLite(t *testing.T) {
	ctx := setupTestContext(t)
	require.NoError(t, models.EnsureGroupStatsIndexes(ctx.db))
	runGroupStatsHierarchyAndAssociations(t, ctx)
}

func TestGetGroupStatistics_Cycles_SQLite(t *testing.T) {
	ctx := setupTestContext(t)
	require.NoError(t, models.EnsureGroupStatsIndexes(ctx.db))
	runGroupStatsCycles(t, ctx)
}

func TestGetGroupStatistics_DanglingJoinRowsIgnored_SQLite(t *testing.T) {
	ctx := setupTestContext(t)
	require.NoError(t, models.EnsureGroupStatsIndexes(ctx.db))

	g := &models.Group{Name: "DanglingHost"}
	other := &models.Group{Name: "OtherGroup"}
	require.NoError(t, ctx.db.Create(g).Error)
	require.NoError(t, ctx.db.Create(other).Error)

	// Disable FK enforcement momentarily on SQLite to insert dangling join & relation rows.
	require.NoError(t, ctx.db.Exec("PRAGMA foreign_keys = OFF").Error)
	defer func() { _ = ctx.db.Exec("PRAGMA foreign_keys = ON").Error }()

	require.NoError(t, ctx.db.Exec("INSERT INTO groups_related_resources (group_id, resource_id) VALUES (?, 999991)", g.ID).Error)
	require.NoError(t, ctx.db.Exec("INSERT INTO groups_related_notes (group_id, note_id) VALUES (?, 999992)", g.ID).Error)
	require.NoError(t, ctx.db.Exec("INSERT INTO group_related_groups (group_id, related_group_id) VALUES (?, 999993)", g.ID).Error)
	require.NoError(t, ctx.db.Exec("INSERT INTO group_tags (group_id, tag_id) VALUES (?, 999994)", g.ID).Error)
	// Relation pointing to a real group but with a dangling relation_type_id.
	require.NoError(t, ctx.db.Exec("INSERT INTO group_relations (from_group_id, to_group_id, relation_type_id, name) VALUES (?, ?, 999995, 'dangling-type')", g.ID, other.ID).Error)

	stats, err := ctx.GetGroupStatistics(context.Background(), g.ID)
	require.NoError(t, err)
	require.Equal(t, &contracts.GroupStatistics{GroupID: g.ID}, stats)
}

func TestGetGroupStatistics_SingleSQLStatement(t *testing.T) {
	ctx := setupTestContext(t)
	require.NoError(t, models.EnsureGroupStatsIndexes(ctx.db))

	g := &models.Group{Name: "StatementCountGroup"}
	require.NoError(t, ctx.db.Create(g).Error)

	var queries int
	cbName := fmt.Sprintf("count_group_stats_queries_%d", g.ID)
	unscoped := ctx.unscopedDB()
	require.NoError(t, unscoped.Callback().Row().Before("gorm:row").Register(cbName, func(*gorm.DB) {
		queries++
	}))
	defer func() { _ = unscoped.Callback().Row().Remove(cbName) }()

	_, err := ctx.GetGroupStatistics(context.Background(), g.ID)
	require.NoError(t, err)
	require.Equal(t, 1, queries, "GetGroupStatistics must execute exactly one SQL statement")
}
