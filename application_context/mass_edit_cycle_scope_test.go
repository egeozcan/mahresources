package application_context

import (
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// A group enters the scoped subtree after the request bound its allow-list
// and ends up between the new owner and the target. The cycle walk must read
// ancestry without the scope filter, or the missing intermediate reads as "no
// cycle" and the write detaches the branch from the scope root.
func TestMassEditGroupReparentCycleThroughGroupAddedAfterBinding(t *testing.T) {
	f := newMassScopedFixture(t, "cyclegrow", 0, 0)
	scopeID := f.scopeGroup.ID
	target := &models.Group{Name: "cyclegrow-target", OwnerId: &scopeID}
	newOwner := &models.Group{Name: "cyclegrow-owner", OwnerId: &scopeID}
	for _, g := range []*models.Group{target, newOwner} {
		if err := f.ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create %s: %v", g.Name, err)
		}
	}
	scoped := scopedMassEditContext(f.ctx, f.scopeGroup) // snapshot: scope, target, newOwner

	// After binding: X appears under the target and the new owner moves under X.
	x := &models.Group{Name: "cyclegrow-mid", OwnerId: &target.ID}
	if err := f.ctx.db.Create(x).Error; err != nil {
		t.Fatalf("create mid: %v", err)
	}
	if err := f.ctx.db.Model(&models.Group{}).Where("id = ?", newOwner.ID).Update("owner_id", x.ID).Error; err != nil {
		t.Fatalf("move owner under mid: %v", err)
	}

	_, err := scoped.MassEditGroups(&query_models.MassEditQuery{
		ID:      []uint{target.ID},
		OwnerOp: "set",
		OwnerId: newOwner.ID,
	})
	if err == nil {
		t.Fatal("mass edit committed a group ownership cycle through a group outside the stale allow-list")
	}
	var fresh models.Group
	if err := f.ctx.db.First(&fresh, target.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if fresh.OwnerId == nil || *fresh.OwnerId != scopeID {
		t.Fatalf("target owner changed to %v, want it left under the scope root", fresh.OwnerId)
	}
}
