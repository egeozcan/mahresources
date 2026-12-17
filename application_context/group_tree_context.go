package application_context

import (
	"errors"
	"fmt"
	"mahresources/mrql"

	"mahresources/models/query_models"
)

// GetGroupTreeRoots returns top-level groups (no owner) with child counts.
// Always returns a non-nil slice so JSON marshaling produces [] instead of null.
func (ctx *MahresourcesContext) GetGroupTreeRoots(limit int) ([]query_models.GroupTreeNode, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	results := make([]query_models.GroupTreeNode, 0)

	// RBAC: a group-limited principal's tree is rooted at its scope group, not at
	// the global roots (owner_id IS NULL). A denied principal gets an empty tree.
	if scopeID, forced, deny := ctx.principalForcedScope(); deny {
		return results, nil
	} else if forced {
		err := ctx.db.Raw(`
			SELECT g.id, g.name, g.owner_id, COALESCE(c.name, '') AS category_name,
			       (SELECT COUNT(*) FROM groups ch WHERE ch.owner_id = g.id) AS child_count
			FROM groups g
			LEFT JOIN categories c ON c.id = g.category_id
			WHERE g.id = ?
		`, scopeID).Scan(&results).Error
		ctx.hideTreeRootOwner(results)
		return results, err
	}

	err := ctx.db.Raw(`
		SELECT g.id, g.name, g.owner_id, COALESCE(c.name, '') AS category_name,
		       (SELECT COUNT(*) FROM groups ch WHERE ch.owner_id = g.id) AS child_count
		FROM groups g
		LEFT JOIN categories c ON c.id = g.category_id
		WHERE g.owner_id IS NULL
		ORDER BY g.name
		LIMIT ?
	`, limit).Scan(&results).Error

	if err != nil {
		return nil, err
	}

	return results, nil
}

// GetGroupTreeChildren returns the direct children of a group with child counts.
// Always returns a non-nil slice so JSON marshaling produces [] instead of null.
func (ctx *MahresourcesContext) GetGroupTreeChildren(parentID uint, limit int) ([]query_models.GroupTreeNode, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	results := make([]query_models.GroupTreeNode, 0)

	// RBAC: a scoped principal may only expand groups inside its subtree. The
	// children of an in-subtree group are themselves in-subtree, so a single
	// visibility check on the parent suffices.
	if !ctx.GroupVisible(parentID) {
		return results, nil
	}

	err := ctx.db.Raw(`
		SELECT g.id, g.name, g.owner_id, COALESCE(c.name, '') AS category_name,
		       (SELECT COUNT(*) FROM groups ch WHERE ch.owner_id = g.id) AS child_count
		FROM groups g
		LEFT JOIN categories c ON c.id = g.category_id
		WHERE g.owner_id = ?
		ORDER BY g.name
		LIMIT ?
	`, parentID, limit).Scan(&results).Error

	if err != nil {
		return nil, err
	}
	ctx.hideTreeRootOwner(results)

	return results, nil
}

// collectSubtreeGroupIDs returns the flat list of all group IDs in the subtree
// rooted at rootID (including the root itself). It uses a recursive CTE with
// no artificial per-parent cap so it works correctly for large subtrees.
// A defensive ceiling of maxSubtreeGroupIDs rows is applied, and a subtree past
// it is an error rather than a truncated list: a partial allow-list would answer
// reads with part of what the principal may see, and disagree with MRQL's
// uncapped CTE.
func (ctx *MahresourcesContext) collectSubtreeGroupIDs(rootID uint) ([]uint, error) {
	var ids []uint
	// UNION (not UNION ALL) deduplicates within the recursion, so a group-tree
	// cycle (which write-time guards prevent, but a direct DB edit or import could
	// introduce) terminates instead of looping to the 1M-row ceiling and injecting
	// a giant IN-list into every scoped query.
	//
	// The CTE is mrql.SubtreeCTE, the one the MRQL translator restricts a
	// confined principal's joins with, so both see the same subtree.
	err := ctx.db.Raw(mrql.SubtreeCTE+" LIMIT ?", rootID, maxSubtreeGroupIDs+1).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("collectSubtreeGroupIDs(%d): %w", rootID, err)
	}
	if len(ids) > maxSubtreeGroupIDs {
		return nil, fmt.Errorf("collectSubtreeGroupIDs(%d): %w", rootID, errSubtreeTooLarge)
	}
	return ids, nil
}

// maxSubtreeGroupIDs is the most groups collectSubtreeGroupIDs materialises.
var maxSubtreeGroupIDs = 1_000_000

// errSubtreeTooLarge reports a subtree past maxSubtreeGroupIDs.
var errSubtreeTooLarge = errors.New("the group subtree is too large to materialise")

// GetGroupTreeDown returns a tree of groups starting from rootID, going maxLevels deep.
// Each parent's children are limited to childLimit to prevent explosions.
func (ctx *MahresourcesContext) GetGroupTreeDown(rootID uint, maxLevels int, childLimit int) ([]query_models.GroupTreeRow, error) {
	if maxLevels <= 0 {
		maxLevels = 3
	}
	if childLimit <= 0 || childLimit > 100 {
		childLimit = 50
	}

	// RBAC: a scoped principal may only walk down from a group inside its subtree.
	if !ctx.GroupVisible(rootID) {
		return []query_models.GroupTreeRow{}, nil
	}

	var results []query_models.GroupTreeRow

	err := ctx.db.Raw(`
		WITH RECURSIVE tree AS (
			SELECT id, name, owner_id, category_id, 0 AS level
			FROM groups WHERE id = ?
			UNION ALL
			SELECT g.id, g.name, g.owner_id, g.category_id, tree.level + 1
			FROM groups g
			INNER JOIN tree ON g.owner_id = tree.id
			WHERE tree.level < ?
		)
		SELECT t.id, t.name, t.owner_id, COALESCE(c.name, '') AS category_name,
		       (SELECT COUNT(*) FROM groups ch WHERE ch.owner_id = t.id) AS child_count,
		       t.level
		FROM tree t
		LEFT JOIN categories c ON c.id = t.category_id
		ORDER BY t.level, t.name
		LIMIT 5000
	`, rootID, maxLevels).Scan(&results).Error

	if err != nil {
		return nil, err
	}

	// Enforce per-parent child limit in Go
	parentChildCount := make(map[uint]int)
	filtered := make([]query_models.GroupTreeRow, 0, len(results))

	for _, row := range results {
		if row.Level == 0 {
			// Always include root
			filtered = append(filtered, row)
			continue
		}

		parentID := uint(0)
		if row.OwnerID != nil {
			parentID = *row.OwnerID
		}

		if parentChildCount[parentID] < childLimit {
			filtered = append(filtered, row)
			parentChildCount[parentID]++
		}
	}

	results = filtered
	for i := range results {
		ctx.hideTreeRootOwnerID(results[i].ID, &results[i].OwnerID)
	}

	return results, nil
}

// hideTreeRootOwnerID clears a tree row's owner_id when the row is the scope
// root of a group-limited principal. These rows come from raw SQL, which the
// scope projection callback never sees.
func (ctx *MahresourcesContext) hideTreeRootOwnerID(id uint, owner **uint) {
	if root, forced, _ := ctx.principalForcedScope(); forced && id == root {
		*owner = nil
	}
}

func (ctx *MahresourcesContext) hideTreeRootOwner(nodes []query_models.GroupTreeNode) {
	for i := range nodes {
		ctx.hideTreeRootOwnerID(nodes[i].ID, &nodes[i].OwnerID)
	}
}
