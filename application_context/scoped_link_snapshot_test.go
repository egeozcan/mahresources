package application_context

import (
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// #105: a scoped save replaces only the links the caller could see when its
// request was bound. A related group an admin moves into the subtree after
// that is not in the list the caller sent (the edit form, or the handler's
// fill-in for an omitted list, read it with the bound allow-list), so the save
// must keep its link even though the transaction's fresh allow-list now
// includes it.
func TestScopedGroupSaveKeepsALinkToAGroupThatJoinedAfterBinding(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	own := func(id uint) *uint { v := id; return &v }
	mk := func(name string, owner *uint) uint {
		g := &models.Group{Name: name, OwnerId: owner}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group %s: %v", name, err)
		}
		return g.ID
	}
	p := mk("P", nil)
	r := mk("R", own(p))
	a := mk("A", own(r))
	x := mk("X", own(p))
	if err := ctx.db.Exec("INSERT INTO group_related_groups (group_id, related_group_id) VALUES (?, ?)", a, x).Error; err != nil {
		t.Fatalf("link A to X: %v", err)
	}

	principal := accountPrincipal(t, ctx, "joined", models.RoleUser, own(r))
	stale := ctx.WithPrincipal(principal)

	if err := ctx.db.Model(&models.Group{}).Where("id = ?", x).Update("owner_id", r).Error; err != nil {
		t.Fatalf("move X into the subtree: %v", err)
	}

	ed := query_models.GroupEditor{}
	ed.ID = a
	ed.Name = "A renamed"
	ed.OwnerId = r
	if _, err := stale.UpdateGroup(&ed); err != nil {
		t.Fatalf("scoped save: %v", err)
	}

	var n int64
	if err := ctx.db.Table("group_related_groups").Where("group_id = ? AND related_group_id = ?", a, x).Count(&n).Error; err != nil {
		t.Fatalf("count link: %v", err)
	}
	if n != 1 {
		t.Fatalf("the link to a group that joined the subtree after binding was removed (count %d)", n)
	}
}
