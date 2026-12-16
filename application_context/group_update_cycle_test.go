package application_context

import (
	"fmt"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// UpdateGroup's cycle walk used to stop after 100 ancestors and allow the
// write, so a new owner more than 100 levels below the edited group closed a
// cycle and detached the whole branch.
func TestUpdateGroupRefusesADeepOwnershipCycle(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	own := func(id uint) *uint { v := id; return &v }
	mk := func(name string, owner *uint) uint {
		g := &models.Group{Name: name, OwnerId: owner}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group %s: %v", name, err)
		}
		return g.ID
	}
	root := mk("root", nil)
	top := mk("top", own(root))
	prev := top
	for i := 0; i < 120; i++ {
		prev = mk(fmt.Sprintf("d%d", i), own(prev))
	}

	ed := query_models.GroupEditor{}
	ed.ID = top
	ed.Name = "top"
	ed.OwnerId = prev
	_, err := ctx.UpdateGroup(&ed)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("re-parenting a group under its 121st descendant = %v, want a cycle refusal", err)
	}
	var stored models.Group
	if err := ctx.db.First(&stored, top).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.OwnerId == nil || *stored.OwnerId != root {
		t.Fatalf("top's owner = %v, want %d", stored.OwnerId, root)
	}
}
