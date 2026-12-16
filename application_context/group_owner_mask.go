package application_context

import "mahresources/models"

// MaskHiddenOwner presents OwnerId as null on a group whose owner the caller
// cannot read, so a response does not hand a confined principal the id of a
// group it may not see. The subtree is closed downward, so the scope root is
// the only visible group with a hidden owner. Unconfined principals and every
// other group are left alone.
//
// Reads through a scoped handle are already covered by
// scopeGroupProjectionCallback. This is for the one path with no scoped
// handle: MRQL's executeMRQLFind runs raw SQL on a WithMRQLPrincipal handle,
// which carries no allow-list, so the mask goes by the principal's scope root.
//
// Do not call it on a group that a write path reads back.
func (ctx *MahresourcesContext) MaskHiddenOwner(groups ...*models.Group) {
	root, forced, _ := ctx.principalForcedScope()
	if !forced {
		return
	}
	for _, g := range groups {
		if g != nil && g.ID == root {
			g.OwnerId, g.Owner = nil, nil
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
