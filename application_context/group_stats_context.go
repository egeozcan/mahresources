package application_context

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"mahresources/contracts"
)

// groupStatsMaxDepth caps recursive subtree traversal in GetGroupStatistics.
const groupStatsMaxDepth = 256

// IsGroupVisibleForStats reports whether groupID can be read by this context's
// principal for group statistics without running SQL.
//
// It checks groupID == 0 first, then propagates scope.err before checking
// membership (preserving scopeUnavailableError -> HTTP 500 instead of masking
// it as 404), and returns contracts.ErrGroupStatsUnavailable when a scoped
// principal was bound without an ORM scope snapshot (e.g. WithMRQLPrincipal).
func (ctx *MahresourcesContext) IsGroupVisibleForStats(groupID uint) (bool, error) {
	if groupID == 0 {
		return false, nil
	}
	if scope := ctx.groupScopeFilter(); scope != nil {
		if scope.err != nil {
			return false, scope.err
		}
		return scope.containsGroup(groupID), nil
	}
	if ctx.isScopedPrincipal() {
		return false, contracts.ErrGroupStatsUnavailable
	}
	return true, nil
}

type groupStatsScanRow struct {
	GroupExistsCount      int64
	OwnResourcesCount     int64
	OwnResourcesSize      int64
	OwnSubgroupsCount     int64
	OwnNotesCount         int64
	TreeResourcesCount    int64
	TreeResourcesSize     int64
	TreeSubgroupsCount    int64
	TreeMaxDepth          int64
	TreeNotesCount        int64
	RelatedResourcesCount int64
	RelatedNotesCount     int64
	RelatedGroupsCount    int64
	RelationsCount        int64
	TagsCount             int64
}

func buildGroupStatsQuery(db *gorm.DB, groupID uint, scope *scopeFilter) (string, []any) {
	isPostgres := db.Dialector.Name() == "postgres"
	sqlitePlus := func(col string) string {
		if isPostgres {
			return col
		}
		return "+" + col
	}

	var args []any
	scopeCTE := ""
	treeScopePred := ""
	relResScopePred := ""
	relNoteScopePred := ""
	relGroupScopePred := ""
	relOutScopePred := ""
	relInScopePred := ""

	if scope != nil {
		scopeCTE = fmt.Sprintf("scope_ids(id) AS MATERIALIZED (%s),\n", scopeIDsSubquery(db))
		args = append(args, scope.relationScopeJSON())
		treeScopePred = " AND " + sqlitePlus("g.id") + " IN (SELECT id FROM scope_ids)"
		relResScopePred = " AND " + sqlitePlus("r.owner_id") + " IN (SELECT id FROM scope_ids)"
		relNoteScopePred = " AND " + sqlitePlus("n.owner_id") + " IN (SELECT id FROM scope_ids)"
		relGroupScopePred = " AND " + sqlitePlus("g.id") + " IN (SELECT id FROM scope_ids)"
		relOutScopePred = " AND " + sqlitePlus("gr.to_group_id") + " IN (SELECT id FROM scope_ids)"
		relInScopePred = " AND " + sqlitePlus("gr.from_group_id") + " IN (SELECT id FROM scope_ids)"
	}

	sql := fmt.Sprintf(`
WITH RECURSIVE
%stree(id, depth, path) AS MATERIALIZED (
	SELECT id, 0, ',' || CAST(id AS TEXT) || ','
	FROM groups
	WHERE id = ?
	UNION ALL
	SELECT g.id, t.depth + 1, t.path || CAST(g.id AS TEXT) || ','
	FROM groups g
	INNER JOIN tree t ON g.owner_id = t.id
	WHERE t.depth < %d
	  AND t.path NOT LIKE ('%%,' || CAST(g.id AS TEXT) || ',%%')%s
),
res_agg AS (
	SELECT
		COUNT(*) AS tree_resources_count,
		CAST(COALESCE(SUM(r.file_size), 0) AS BIGINT) AS tree_resources_size,
		CAST(COALESCE(SUM(CASE WHEN r.owner_id = ? THEN 1 ELSE 0 END), 0) AS BIGINT) AS own_resources_count,
		CAST(COALESCE(SUM(CASE WHEN r.owner_id = ? THEN r.file_size ELSE 0 END), 0) AS BIGINT) AS own_resources_size
	FROM tree s
	INNER JOIN resources r ON r.owner_id = s.id
),
note_agg AS (
	SELECT
		COUNT(*) AS tree_notes_count,
		CAST(COALESCE(SUM(CASE WHEN n.owner_id = ? THEN 1 ELSE 0 END), 0) AS BIGINT) AS own_notes_count
	FROM tree s
	INNER JOIN notes n ON n.owner_id = s.id
),
tree_agg AS (
	SELECT
		COUNT(*) AS group_exists_count,
		CAST(COALESCE(SUM(CASE WHEN depth = 1 THEN 1 ELSE 0 END), 0) AS BIGINT) AS own_subgroups_count,
		CASE WHEN COUNT(*) > 0 THEN COUNT(*) - 1 ELSE 0 END AS tree_subgroups_count,
		CAST(COALESCE(MAX(depth), 0) AS BIGINT) AS tree_max_depth
	FROM tree
)
SELECT
	ta.group_exists_count,
	ra.own_resources_count,
	ra.own_resources_size,
	ta.own_subgroups_count,
	na.own_notes_count,
	ra.tree_resources_count,
	ra.tree_resources_size,
	ta.tree_subgroups_count,
	ta.tree_max_depth,
	na.tree_notes_count,
	(SELECT COUNT(*) FROM groups_related_resources j INNER JOIN resources r ON r.id = j.resource_id WHERE j.group_id = ?%s) AS related_resources_count,
	(SELECT COUNT(*) FROM groups_related_notes j INNER JOIN notes n ON n.id = j.note_id WHERE j.group_id = ?%s) AS related_notes_count,
	(SELECT COUNT(*) FROM group_related_groups j INNER JOIN groups g ON g.id = j.related_group_id WHERE j.group_id = ?%s) AS related_groups_count,
	(
		(SELECT COUNT(*) FROM group_relations gr INNER JOIN groups g ON g.id = gr.to_group_id INNER JOIN group_relation_types rt ON rt.id = gr.relation_type_id WHERE gr.from_group_id = ?%s) +
		(SELECT COUNT(*) FROM group_relations gr INNER JOIN groups g ON g.id = gr.from_group_id INNER JOIN group_relation_types rt ON rt.id = gr.relation_type_id WHERE gr.to_group_id = ?%s)
	) AS relations_count,
	(SELECT COUNT(*) FROM group_tags gt INNER JOIN tags t ON t.id = gt.tag_id WHERE gt.group_id = ?) AS tags_count
FROM tree_agg ta, res_agg ra, note_agg na`,
		scopeCTE,
		groupStatsMaxDepth,
		treeScopePred,
		relResScopePred,
		relNoteScopePred,
		relGroupScopePred,
		relOutScopePred,
		relInScopePred,
	)

	args = append(args,
		groupID, // tree root
		groupID, // own_resources_count
		groupID, // own_resources_size
		groupID, // own_notes_count
		groupID, // related_resources_count
		groupID, // related_notes_count
		groupID, // related_groups_count
		groupID, // relations outgoing
		groupID, // relations incoming
		groupID, // tags_count
	)
	return sql, args
}

// GetGroupStatistics computes direct, recursive subtree, and association
// statistics for groupID in a single read-only SQL statement, confined to the
// acting principal's visible subtree.
func (ctx *MahresourcesContext) GetGroupStatistics(reqCtx context.Context, groupID uint) (*contracts.GroupStatistics, error) {
	visible, err := ctx.IsGroupVisibleForStats(groupID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, gorm.ErrRecordNotFound
	}

	db := ctx.WithParentContext(reqCtx).unscopedDB()
	sql, args := buildGroupStatsQuery(db, groupID, ctx.groupScopeFilter())

	var row groupStatsScanRow
	if err := db.Raw(sql, args...).Scan(&row).Error; err != nil {
		return nil, err
	}
	if row.GroupExistsCount == 0 {
		return nil, gorm.ErrRecordNotFound
	}

	return &contracts.GroupStatistics{
		GroupID:               groupID,
		OwnResourcesCount:     row.OwnResourcesCount,
		OwnResourcesSize:      row.OwnResourcesSize,
		OwnSubgroupsCount:     row.OwnSubgroupsCount,
		OwnNotesCount:         row.OwnNotesCount,
		TreeResourcesCount:    row.TreeResourcesCount,
		TreeResourcesSize:     row.TreeResourcesSize,
		TreeSubgroupsCount:    row.TreeSubgroupsCount,
		TreeMaxDepth:          row.TreeMaxDepth,
		TreeNotesCount:        row.TreeNotesCount,
		RelatedResourcesCount: row.RelatedResourcesCount,
		RelatedNotesCount:     row.RelatedNotesCount,
		RelatedGroupsCount:    row.RelatedGroupsCount,
		RelationsCount:        row.RelationsCount,
		TagsCount:             row.TagsCount,
	}, nil
}
