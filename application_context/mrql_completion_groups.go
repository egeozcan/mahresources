package application_context

import (
	"mahresources/mrql"

	"gorm.io/gorm"
)

// mrqlGroupCandidates is how many group names are tested for a confined caller
// with a large subtree.
const mrqlGroupCandidates = 500

// groupCandidatesQuery reads the first groups by name, whoever may see them.
// What it returns must be tested before it is shown.
func (c *mrqlCompleter) groupCandidatesQuery(prefix string, limit int) (string, []any) {
	cond, args := c.prefixCondition("name", prefix)
	return "SELECT id, name, owner_id FROM groups WHERE " + cond + " ORDER BY LOWER(name), id LIMIT ?", append(args, limit)
}

// groupNames reads the names a caller may complete a group with.
//
// For a confined caller groupQuery reads the subtree, which costs more than a
// completion may take once the subtree is large. The names are then read in
// order first, and each is tested. That is the same answer when it fills the
// list, or when there were no more names. Otherwise groupQuery gets the time
// that is left, and when it does not finish the list holds what was found.
func (c *mrqlCompleter) groupNames(db *gorm.DB, prefix string, limit int) ([]mrqlGroupName, error) {
	var found []mrqlGroupName
	if c.root != 0 {
		large, err := subtreeIsLarge(db, c.root)
		if err != nil {
			return nil, err
		}
		if large {
			var complete bool
			if found, complete, err = c.testedGroupNames(db, prefix, limit); err != nil || complete {
				return found, err
			}
		}
	}
	sql, args := c.groupQuery(prefix, limit)
	var rows []mrqlGroupName
	if err := db.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return found, err
	}
	return rows, nil
}

// testedGroupNames returns the first groups by name that lie in the caller's
// subtree. complete is false when there may be more of them.
func (c *mrqlCompleter) testedGroupNames(db *gorm.DB, prefix string, limit int) (names []mrqlGroupName, complete bool, err error) {
	var candidates []struct {
		ID      uint
		Name    string
		OwnerID *uint
	}
	sql, args := c.groupCandidatesQuery(prefix, mrqlGroupCandidates)
	if err := db.Raw(sql, args...).Scan(&candidates).Error; err != nil {
		return nil, false, err
	}
	ids := make([]uint, len(candidates))
	for i, candidate := range candidates {
		ids[i] = candidate.ID
	}
	within, err := mrql.GroupsWithin(db, c.root, ids)
	if err != nil {
		return nil, false, err
	}
	// The owner of a visible group is visible too, except the scope root's.
	parents := map[uint]*string{}
	var parentIDs []uint
	for _, candidate := range candidates {
		if within[candidate.ID] && candidate.ID != c.root && candidate.OwnerID != nil {
			parentIDs = append(parentIDs, *candidate.OwnerID)
		}
	}
	if len(parentIDs) > 0 {
		var rows []struct {
			ID   uint
			Name string
		}
		if err := db.Raw("SELECT id, name FROM groups WHERE id IN ?", parentIDs).Scan(&rows).Error; err != nil {
			return nil, false, err
		}
		for _, row := range rows {
			parents[row.ID] = &row.Name
		}
	}
	for _, candidate := range candidates {
		if !within[candidate.ID] || len(names) == limit {
			continue
		}
		name := mrqlGroupName{Name: candidate.Name}
		if candidate.ID != c.root && candidate.OwnerID != nil {
			name.Parent = parents[*candidate.OwnerID]
		}
		names = append(names, name)
	}
	return names, len(names) == limit || len(candidates) < mrqlGroupCandidates, nil
}
