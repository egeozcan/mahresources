package application_context

import (
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// relationCleanupFixture is the reparent fixture plus categories X and Y, a
// relation type constrained X -> X, and the edge A -> B of that type, with A
// and B both in category X.
type relationCleanupFixture struct {
	*reparentScopeFixture
	x, y *models.Category
	edge *models.GroupRelation
}

func newRelationCleanupFixture(t *testing.T, base *reparentScopeFixture) *relationCleanupFixture {
	t.Helper()
	f := &relationCleanupFixture{reparentScopeFixture: base}
	db := f.ctx.db
	f.x = &models.Category{Name: "X"}
	f.y = &models.Category{Name: "Y"}
	for _, c := range []*models.Category{f.x, f.y} {
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("create category %s: %v", c.Name, err)
		}
	}
	for _, g := range []*models.Group{f.a, f.b} {
		if err := db.Model(&models.Group{}).Where("id = ?", g.ID).Update("category_id", f.x.ID).Error; err != nil {
			t.Fatalf("categorise %s: %v", g.Name, err)
		}
	}
	rt := &models.GroupRelationType{Name: "x-to-x", FromCategoryId: &f.x.ID, ToCategoryId: &f.x.ID}
	if err := db.Create(rt).Error; err != nil {
		t.Fatalf("create relation type: %v", err)
	}
	f.edge = &models.GroupRelation{FromGroupId: &f.a.ID, ToGroupId: &f.b.ID, RelationTypeId: &rt.ID}
	if err := db.Create(f.edge).Error; err != nil {
		t.Fatalf("create edge: %v", err)
	}
	return f
}

// recategoriseA changes A's category to Y through ctx, keeping A where it is.
func (f *relationCleanupFixture) recategoriseA(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	ed := query_models.GroupEditor{}
	ed.ID = f.a.ID
	ed.Name = "A"
	ed.OwnerId = f.s.ID
	ed.CategoryId = f.y.ID
	if _, err := ctx.UpdateGroup(&ed); err != nil {
		t.Fatalf("recategorise A: %v", err)
	}
}

func (f *relationCleanupFixture) edgeCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := f.ctx.db.Model(&models.GroupRelation{}).Where("id = ?", f.edge.ID).Count(&n).Error; err != nil {
		t.Fatalf("count edge: %v", err)
	}
	return n
}

// moveBOut puts B under Out with a direct owner write, so B keeps its category
// (an admin UpdateGroup with no category would clear it and delete the edge).
// By id, not Model(f.b): f.b.OwnerId aliases &f.s.ID, and GORM writes the new
// value through that pointer.
func (f *relationCleanupFixture) moveBOut(t *testing.T) {
	t.Helper()
	if err := f.ctx.db.Model(&models.Group{}).Where("id = ?", f.b.ID).Update("owner_id", f.out.ID).Error; err != nil {
		t.Fatalf("move B out of S: %v", err)
	}
}

// #159: the category-change cleanup in UpdateGroup spares an edge whose far
// endpoint the caller cannot see. It must judge that against the tree as it is
// when the write runs, the same rescoped transaction the rest of UpdateGroup
// uses, and not against the allow-list bound when the request started.
func TestUpdateGroup_StaleScopeCategoryChangeSparesEdgeToRevokedGroup(t *testing.T) {
	runStaleScopeCategoryChange(t, newReparentScopeFixture)
}

func runStaleScopeCategoryChange(t *testing.T, newBase func(t *testing.T) *reparentScopeFixture) {
	t.Run("bound before the move", func(t *testing.T) {
		f := newRelationCleanupFixture(t, newBase(t))
		stale := f.ctx.WithPrincipal(f.p)
		f.moveBOut(t)
		f.recategoriseA(t, stale)
		if n := f.edgeCount(t); n != 1 {
			t.Fatalf("edge A -> B rows = %d, want 1: a stale allow-list judged B visible and deleted the edge", n)
		}
	})
	t.Run("control: bound after the move", func(t *testing.T) {
		f := newRelationCleanupFixture(t, newBase(t))
		f.moveBOut(t)
		f.recategoriseA(t, f.ctx.WithPrincipal(f.p))
		if n := f.edgeCount(t); n != 1 {
			t.Fatalf("edge A -> B rows = %d, want 1", n)
		}
	})
	t.Run("control: B stays inside", func(t *testing.T) {
		f := newRelationCleanupFixture(t, newBase(t))
		f.recategoriseA(t, f.ctx.WithPrincipal(f.p))
		if n := f.edgeCount(t); n != 0 {
			t.Fatalf("edge A -> B rows = %d, want 0: an edge the caller can see is cleaned up", n)
		}
	})
}
