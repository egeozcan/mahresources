package application_context

import (
	"fmt"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// moveBIn is the move-in counterpart of moveBOut: B starts outside the
// subtree and an admin writes it into S after a request has been bound.
func (f *relationCleanupFixture) putBOutside(t *testing.T) {
	t.Helper()
	f.moveBOut(t)
}

func (f *relationCleanupFixture) moveBIn(t *testing.T) {
	t.Helper()
	if err := f.ctx.db.Model(&models.Group{}).Where("id = ?", f.b.ID).Update("owner_id", f.s.ID).Error; err != nil {
		t.Fatalf("move B into S: %v", err)
	}
}

// #159 (move-in): deleteRelationsSparingUnseen must judge the far endpoint on
// what the caller could see when the request was bound AND what is visible
// now. A group an admin moved into the subtree after binding was never seen by
// the caller, so an edge to it is spared.
func TestUpdateGroup_StaleScopeCategoryChangeSparesEdgeToGroupMovedIn(t *testing.T) {
	runStaleScopeCategoryChangeMoveIn(t, newReparentScopeFixture)
}

func runStaleScopeCategoryChangeMoveIn(t *testing.T, newBase func(t *testing.T) *reparentScopeFixture) {
	t.Run("bound before B moved in", func(t *testing.T) {
		f := newRelationCleanupFixture(t, newBase(t))
		f.putBOutside(t)
		stale := f.ctx.WithPrincipal(f.p)
		f.moveBIn(t)
		f.recategoriseA(t, stale)
		if n := f.edgeCount(t); n != 1 {
			t.Fatalf("edge A -> B rows = %d, want 1: the fresh allow-list alone judged the moved-in B visible and deleted the edge", n)
		}
	})
	t.Run("control: bound after B moved in", func(t *testing.T) {
		f := newRelationCleanupFixture(t, newBase(t))
		f.putBOutside(t)
		f.moveBIn(t)
		f.recategoriseA(t, f.ctx.WithPrincipal(f.p))
		if n := f.edgeCount(t); n != 0 {
			t.Fatalf("edge A -> B rows = %d, want 0: an edge the caller can see is cleaned up", n)
		}
	})
}

// R6-2: a loop above the winner that does not pass through it predates the
// merge. The merge must leave it alone.
func TestMergeGroupsLeavesPreexistingLoopAboveWinnerAlone(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	mk := func(name string) uint {
		g := &models.Group{Name: name}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group %s: %v", name, err)
		}
		return g.ID
	}
	l1, l2, w, loser := mk("L1"), mk("L2"), mk("W"), mk("Loser")
	setOwner := func(id, owner uint) {
		if err := ctx.db.Model(&models.Group{}).Where("id = ?", id).Update("owner_id", owner).Error; err != nil {
			t.Fatalf("set owner of %d: %v", id, err)
		}
	}
	setOwner(l1, l2)
	setOwner(l2, l1)
	setOwner(w, l1)

	if err := ctx.MergeGroups(w, []uint{loser}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	ownerOf := func(id uint) *uint {
		var row struct{ OwnerId *uint }
		if err := ctx.db.Model(&models.Group{}).Select("owner_id").Where("id = ?", id).Scan(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.OwnerId
	}
	for _, c := range []struct {
		name      string
		id, owner uint
	}{{"L1", l1, l2}, {"L2", l2, l1}, {"W", w, l1}} {
		if got := ownerOf(c.id); got == nil || *got != c.owner {
			t.Fatalf("owner of %s = %v, want %d", c.name, got, c.owner)
		}
	}
	var n int64
	ctx.db.Model(&models.Group{}).Where("id = ?", loser).Count(&n)
	if n != 0 {
		t.Fatal("the loser survived the merge")
	}
}

// R6-6: each mention type is appended in its own transaction, so one type that
// fails does not roll back another.
func TestGroupMentionTypeFailureKeepsOtherTypes(t *testing.T) {
	ctx := createTestContext(t)
	tag := &models.Tag{Name: "iso-tag"}
	other := &models.Group{Name: "iso-other"}
	for _, r := range []any{tag, other} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	// The group step has a row to link and no table to link it in.
	if err := ctx.db.Exec("DROP TABLE group_related_groups").Error; err != nil {
		t.Fatalf("drop link table: %v", err)
	}
	desc := fmt.Sprintf("@[tag:%d:iso-tag] @[group:%d:iso-other]", tag.ID, other.ID)
	created, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "iso-carrier", Description: desc})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var n int64
	if err := ctx.db.Table("group_tags").Where("group_id = ? AND tag_id = ?", created.ID, tag.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("tag link rows = %d, want 1: a failed group step rolled the tag back", n)
	}
	if len(created.Tags) != 1 || created.Tags[0].ID != tag.ID {
		t.Fatalf("response tags = %+v, want the mentioned tag", created.Tags)
	}
}

// R6-6: mention lookups are chunked, so a list past the engine's bind limit
// still links the ids that exist.
func TestGroupMentionLookupIsChunked(t *testing.T) {
	if testing.Short() {
		t.Skip("parses a 40,000-mention description")
	}
	ctx := createTestContext(t)
	tag := &models.Tag{Name: "chunk-tag"}
	other := &models.Group{Name: "chunk-other"}
	for _, r := range []any{tag, other} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	desc := fmt.Sprintf("@[tag:%d:t] @[group:%d:real]", tag.ID, other.ID)
	for i := 0; i < 40000; i++ {
		desc += fmt.Sprintf(" @[group:%d:x]", other.ID+1000+uint(i))
	}
	created, err := ctx.CreateGroup(&query_models.GroupCreator{Name: "chunk-carrier", Description: desc})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	var n int64
	if err := ctx.db.Table("group_related_groups").Where("group_id = ? AND related_group_id = ?", created.ID, other.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("group link rows = %d, want 1: the unchunked lookup exceeded the bind limit", n)
	}
}

// R6-8: a scoped bulk delete of a parent and its child in one batch hands the
// child's content to the nearest unselected ancestor, whatever the id order.
func TestScopedBulkDeleteOfParentAndChildReparentsToNearestUnselected(t *testing.T) {
	for _, order := range []string{"parent first", "child first"} {
		t.Run(order, func(t *testing.T) {
			ctx := createTestContextWithPlugins(t, t.TempDir())
			own := func(id uint) *uint { v := id; return &v }
			mk := func(name string, owner *uint) uint {
				g := &models.Group{Name: name, OwnerId: owner}
				if err := ctx.db.Create(g).Error; err != nil {
					t.Fatalf("create group %s: %v", name, err)
				}
				return g.ID
			}
			top := mk("Top", nil)
			r := mk("R", own(top))
			p := mk("P", own(r))
			c := mk("C", own(p))
			g := mk("G", own(c))
			n := &models.Note{Name: "N", OwnerId: own(c)}
			x := &models.Resource{Name: "X", OwnerId: own(c)}
			if err := ctx.db.Create(n).Error; err != nil {
				t.Fatal(err)
			}
			if err := ctx.db.Create(x).Error; err != nil {
				t.Fatal(err)
			}
			principal := accountPrincipal(t, ctx, "bulkpc", models.RoleUser, own(r))

			ids := []uint{p, c}
			if order == "child first" {
				ids = []uint{c, p}
			}
			if err := ctx.WithPrincipal(principal).BulkDeleteGroups(&query_models.BulkQuery{ID: ids}); err != nil {
				t.Fatalf("scoped bulk delete of P and C: %v", err)
			}
			for _, id := range []uint{p, c} {
				var cnt int64
				ctx.db.Model(&models.Group{}).Where("id = ?", id).Count(&cnt)
				if cnt != 0 {
					t.Fatalf("group %d survived the delete", id)
				}
			}
			for _, row := range []struct {
				what  string
				model any
				id    uint
			}{{"grandchild G", &models.Group{}, g}, {"note N", &models.Note{}, n.ID}, {"resource X", &models.Resource{}, x.ID}} {
				var o struct{ OwnerId *uint }
				if err := ctx.db.Model(row.model).Select("owner_id").Where("id = ?", row.id).Scan(&o).Error; err != nil {
					t.Fatal(err)
				}
				if o.OwnerId == nil || *o.OwnerId != r {
					t.Fatalf("owner of %s = %v, want the scope root %d", row.what, o.OwnerId, r)
				}
			}
		})
	}
}

// R6-9: a save that leaves the owner unchanged still returns the id-only owner.
func TestUpdateGroupUnchangedOwnerStillReturnsOwner(t *testing.T) {
	t.Run("unscoped", func(t *testing.T) {
		f := newReparentScopeFixture(t)
		ed := query_models.GroupEditor{}
		ed.ID = f.a.ID
		ed.Name = "A2"
		ed.OwnerId = f.s.ID
		got, err := f.ctx.UpdateGroup(&ed)
		if err != nil {
			t.Fatal(err)
		}
		if got.Owner == nil || got.Owner.ID != f.s.ID {
			t.Fatalf("Owner = %+v, want id %d", got.Owner, f.s.ID)
		}
	})
	t.Run("scoped, on the scope root", func(t *testing.T) {
		// The scope root's parent is outside the subtree, so the response
		// carries no owner, as every read of the root does (#158); the stored
		// parent is kept.
		f := newOwnerClearFixture(t, createTestContextWithPlugins(t, t.TempDir()))
		ed := query_models.GroupEditor{}
		ed.ID = f.r
		ed.Name = "R2"
		ed.OwnerId = f.p
		got, err := f.scoped().UpdateGroup(&ed)
		if err != nil {
			t.Fatal(err)
		}
		if got.Owner != nil || got.OwnerId != nil {
			t.Fatalf("Owner = %+v, OwnerId = %v; want neither for the scope root", got.Owner, got.OwnerId)
		}
		f.wantOwner(t, &models.Group{}, f.r, f.p)
	})
}
