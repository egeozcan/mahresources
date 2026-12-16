package application_context

import (
	"testing"

	"gorm.io/gorm/clause"

	"mahresources/models"
)

// appendLinks must write only the rows it is given. GORM's many2many Append
// saves the carrier's whole association slice, so a carrier preloaded before a
// concurrent unlink would put that link back: a scoped edit keeps unseen links
// in the slice (clearLinks deletes only the visible ones), and an admin's
// unlink of one of them, committed after the preload, was undone.
func TestAppendLinksDoesNotReplayThePreloadedSlice(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	a := &models.Group{Name: "append-carrier-A"}
	b := &models.Group{Name: "append-carrier-B"}
	for _, g := range []*models.Group{a, b} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group: %v", err)
		}
	}
	res := &models.Resource{Name: "append-carrier-resource"}
	if err := ctx.db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	if err := ctx.db.Exec("INSERT INTO groups_related_resources (resource_id, group_id) VALUES (?, ?)", res.ID, a.ID).Error; err != nil {
		t.Fatalf("link A: %v", err)
	}

	var carrier models.Resource
	if err := ctx.db.Preload(clause.Associations).First(&carrier, res.ID).Error; err != nil {
		t.Fatalf("preload: %v", err)
	}
	if len(carrier.Groups) != 1 {
		t.Fatalf("preloaded %d groups, want 1", len(carrier.Groups))
	}
	// The concurrent unlink, committed after the preload.
	if err := ctx.db.Exec("DELETE FROM groups_related_resources WHERE resource_id = ? AND group_id = ?", res.ID, a.ID).Error; err != nil {
		t.Fatalf("unlink A: %v", err)
	}

	add := []models.Group{{ID: b.ID}}
	if err := appendLinks(ctx.db, &carrier, "Groups", &add); err != nil {
		t.Fatalf("appendLinks: %v", err)
	}

	count := func(groupID uint) int64 {
		var n int64
		if err := ctx.db.Table("groups_related_resources").Where("resource_id = ? AND group_id = ?", res.ID, groupID).Count(&n).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	if n := count(a.ID); n != 0 {
		t.Fatalf("appendLinks re-inserted the unlinked group from the preloaded slice (count %d)", n)
	}
	if n := count(b.ID); n != 1 {
		t.Fatalf("appendLinks did not link the new group (count %d)", n)
	}
	// The caller's in-memory slice still gains the appended rows, as Append's did.
	have := map[uint]bool{}
	for _, g := range carrier.Groups {
		have[g.ID] = true
	}
	if !have[b.ID] {
		t.Fatalf("the carrier's slice lacks the appended group: %+v", carrier.Groups)
	}
}
