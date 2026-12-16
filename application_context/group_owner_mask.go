package application_context

import "mahresources/models"

// MaskHiddenOwner presents OwnerId as null on a group whose owner the caller
// cannot read, so a response does not hand a confined principal the id of a
// group it may not see. The subtree is closed downward, so the scope root is
// the only visible group with a hidden owner. Unconfined principals and every
// other group are left alone.
//
// This is a response-boundary mask. Do not call it on a group that a write
// path reads back: the group handler fills an omitted OwnerId from the stored
// row on a partial update, and a masked row would re-parent the scope root.
func (ctx *MahresourcesContext) MaskHiddenOwner(groups ...*models.Group) {
	root, forced, _ := ctx.principalForcedScope()
	if !forced {
		return
	}
	hide := func(g *models.Group) {
		if g != nil && g.ID == root {
			g.OwnerId, g.Owner = nil, nil
		}
	}
	for _, g := range groups {
		if g == nil {
			continue
		}
		hide(g)
		// The scope root also appears nested: as a related or child group of
		// a group inside the subtree, and as an end of one of its relations.
		for i := range g.RelatedGroups {
			hide(g.RelatedGroups[i])
		}
		for i := range g.OwnGroups {
			hide(g.OwnGroups[i])
		}
		for _, r := range g.Relationships {
			if r != nil {
				hide(r.ToGroup)
			}
		}
		for _, r := range g.BackRelations {
			if r != nil {
				hide(r.FromGroup)
			}
		}
	}
}

// maskHiddenOwners is MaskHiddenOwner over a slice of rows.
func (ctx *MahresourcesContext) maskHiddenOwners(groups []models.Group) {
	if _, forced, _ := ctx.principalForcedScope(); !forced {
		return
	}
	for i := range groups {
		ctx.MaskHiddenOwner(&groups[i])
	}
}

// GetGroupForRead is GetGroup for a response: the same row with the hidden
// owner masked. The write path keeps calling GetGroup.
func (ctx *MahresourcesContext) GetGroupForRead(id uint) (*models.Group, error) {
	group, err := ctx.GetGroup(id)
	if err == nil {
		ctx.MaskHiddenOwner(group)
	}
	return group, err
}
