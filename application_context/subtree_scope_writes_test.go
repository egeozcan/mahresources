package application_context

import (
	"errors"
	"fmt"
	"testing"

	"mahresources/auth"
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

// ownerClearFixture: P is top-level, R is P's child and the scoped account's
// scope group, C is R's child, and G, note N and resource X belong to C.
type ownerClearFixture struct {
	ctx            *MahresourcesContext
	p, r, c, g     uint
	note, resource uint
	principal      *auth.Principal
}

func newOwnerClearFixture(t *testing.T, ctx *MahresourcesContext) *ownerClearFixture {
	t.Helper()
	f := &ownerClearFixture{ctx: ctx}
	// Each owner pointer is a fresh copy: GORM writes through an OwnerId
	// pointer, so sharing one with another row's ID field corrupts it.
	own := func(id uint) *uint { v := id; return &v }
	mk := func(name string, owner *uint) uint {
		g := &models.Group{Name: name, OwnerId: owner}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group %s: %v", name, err)
		}
		return g.ID
	}
	f.p = mk("P", nil)
	f.r = mk("R", own(f.p))
	f.c = mk("C", own(f.r))
	f.g = mk("G", own(f.c))
	n := &models.Note{Name: "N", OwnerId: own(f.c)}
	if err := ctx.db.Create(n).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	f.note = n.ID
	x := &models.Resource{Name: "X", OwnerId: own(f.c)}
	if err := ctx.db.Create(x).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	f.resource = x.ID
	f.principal = accountPrincipal(t, ctx, "oc", models.RoleUser, own(f.r))
	return f
}

func (f *ownerClearFixture) scoped() *MahresourcesContext { return f.ctx.WithPrincipal(f.principal) }

func (f *ownerClearFixture) ownerOf(t *testing.T, model any, id uint) *uint {
	t.Helper()
	var row struct{ OwnerId *uint }
	if err := f.ctx.db.Model(model).Select("owner_id").Where("id = ?", id).Scan(&row).Error; err != nil {
		t.Fatalf("read owner of %T %d: %v", model, id, err)
	}
	return row.OwnerId
}

func (f *ownerClearFixture) wantOwner(t *testing.T, model any, id, want uint) {
	t.Helper()
	if got := f.ownerOf(t, model, id); got == nil || *got != want {
		t.Fatalf("owner of %T %d = %v, want %d", model, id, got, want)
	}
}

func (f *ownerClearFixture) updateGroup(ctx *MahresourcesContext, id, owner uint, name string) error {
	ed := query_models.GroupEditor{}
	ed.ID = id
	ed.Name = name
	ed.OwnerId = owner
	_, err := ctx.UpdateGroup(&ed)
	return err
}

// #104: a group-limited account must not produce an owner-less row, because
// such a row is in nobody's subtree. The scope root's own parent is outside the
// subtree, so a save that leaves the owner unchanged must not need to see it.
func TestScopedOwnerClearIsRefused(t *testing.T) {
	newF := func(t *testing.T) *ownerClearFixture {
		return newOwnerClearFixture(t, createTestContextWithPlugins(t, t.TempDir()))
	}
	runScopedOwnerClearIsRefused(t, newF)
}

func runScopedOwnerClearIsRefused(t *testing.T, newF func(t *testing.T) *ownerClearFixture) {
	t.Run("the scope root saves with its unchanged, invisible parent", func(t *testing.T) {
		f := newF(t)
		if err := f.updateGroup(f.scoped(), f.r, f.p, "R renamed"); err != nil {
			t.Fatalf("rename of the scope root: %v", err)
		}
		f.wantOwner(t, &models.Group{}, f.r, f.p)
	})
	t.Run("the scope root cannot be detached from its parent", func(t *testing.T) {
		// The confined principal reads its scope root as owner-less (#158),
		// so a save that sends no owner reaches UpdateGroup with 0 (the API's
		// partial-update prefill finds none to copy): here 0 means unchanged.
		// The root keeps its stored parent and the save goes through. An
		// owner sent empty is refused by the handler, which can tell the two
		// apart (TestScopedOwnerClearOverHTTP).
		f := newF(t)
		if err := f.updateGroup(f.scoped(), f.r, 0, "R"); err != nil {
			t.Fatalf("save of the scope root with the owner it is shown (none): %v", err)
		}
		f.wantOwner(t, &models.Group{}, f.r, f.p)
	})
	t.Run("a child group cannot be made owner-less", func(t *testing.T) {
		f := newF(t)
		err := f.updateGroup(f.scoped(), f.c, 0, "C")
		if !errors.Is(err, ErrScopedOwnerClear) {
			t.Fatalf("err = %v, want ErrScopedOwnerClear", err)
		}
		f.wantOwner(t, &models.Group{}, f.c, f.r)
	})
	t.Run("a note cannot be made owner-less", func(t *testing.T) {
		f := newF(t)
		_, err := f.scoped().CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note, NoteCreator: query_models.NoteCreator{Name: "N"}})
		if !errors.Is(err, ErrScopedOwnerClear) {
			t.Fatalf("err = %v, want ErrScopedOwnerClear", err)
		}
		f.wantOwner(t, &models.Note{}, f.note, f.c)
	})
	t.Run("control: an unscoped caller still clears an owner", func(t *testing.T) {
		f := newF(t)
		if err := f.updateGroup(f.ctx, f.c, 0, "C"); err != nil {
			t.Fatalf("admin owner clear: %v", err)
		}
		if got := f.ownerOf(t, &models.Group{}, f.c); got != nil {
			t.Fatalf("owner of C = %d, want none", *got)
		}
	})
}

// #104: deleting a group, or merging a group into its own descendant, must not
// leave the content a scoped caller owned outside every subtree. A scoped delete
// hands the deleted group's children and content to its parent; a scoped merge
// into a descendant gives the winner the place of the loser it descended from.
func TestScopedDeleteAndMergeKeepContentInTheSubtree(t *testing.T) {
	newF := func(t *testing.T) *ownerClearFixture {
		return newOwnerClearFixture(t, createTestContextWithPlugins(t, t.TempDir()))
	}
	runScopedDeleteAndMergeKeepContentInTheSubtree(t, newF)
}

func runScopedDeleteAndMergeKeepContentInTheSubtree(t *testing.T, newF func(t *testing.T) *ownerClearFixture) {
	t.Run("scoped delete re-parents to the deleted group's parent", func(t *testing.T) {
		f := newF(t)
		if err := f.scoped().DeleteGroup(f.c); err != nil {
			t.Fatalf("scoped delete of C: %v", err)
		}
		f.wantOwner(t, &models.Group{}, f.g, f.r)
		f.wantOwner(t, &models.Note{}, f.note, f.r)
		f.wantOwner(t, &models.Resource{}, f.resource, f.r)
		fresh := f.scoped()
		if !fresh.GroupVisible(f.g) || !fresh.NoteVisible(f.note) || !fresh.ResourceVisible(f.resource) {
			t.Fatal("the deleted group's content left the scoped account's subtree")
		}
	})
	t.Run("scoped bulk delete re-parents too", func(t *testing.T) {
		f := newF(t)
		if err := f.scoped().BulkDeleteGroups(&query_models.BulkQuery{ID: []uint{f.c}}); err != nil {
			t.Fatalf("scoped bulk delete of C: %v", err)
		}
		f.wantOwner(t, &models.Group{}, f.g, f.r)
		f.wantOwner(t, &models.Note{}, f.note, f.r)
	})
	t.Run("control: an unscoped delete orphans as before", func(t *testing.T) {
		f := newF(t)
		if err := f.ctx.DeleteGroup(f.c); err != nil {
			t.Fatalf("admin delete of C: %v", err)
		}
		if got := f.ownerOf(t, &models.Group{}, f.g); got != nil {
			t.Fatalf("owner of G = %d, want none", *got)
		}
	})
	t.Run("scoped merge into a descendant keeps the winner in the subtree", func(t *testing.T) {
		f := newF(t)
		if err := f.scoped().MergeGroups(f.g, []uint{f.c}); err != nil {
			t.Fatalf("scoped merge of C into G: %v", err)
		}
		f.wantOwner(t, &models.Group{}, f.g, f.r)
		f.wantOwner(t, &models.Note{}, f.note, f.g)
		fresh := f.scoped()
		if !fresh.GroupVisible(f.g) || !fresh.NoteVisible(f.note) {
			t.Fatal("the merge winner left the scoped account's subtree")
		}
	})
	t.Run("control: an unscoped merge into a descendant breaks the cycle at the winner", func(t *testing.T) {
		f := newF(t)
		if err := f.ctx.MergeGroups(f.g, []uint{f.c}); err != nil {
			t.Fatalf("admin merge of C into G: %v", err)
		}
		if got := f.ownerOf(t, &models.Group{}, f.g); got != nil {
			t.Fatalf("owner of G = %d, want none", *got)
		}
	})
}

// #185: the mass edit's parse-time bind budget subtracts the request-bound
// allow-list, and the transaction re-derives the allow-list (#113). A subtree
// that grows between binding and the transaction must not push a statement the
// budget admitted past the engine's bind ceiling: the confirmed submit would
// die with a driver error (500) after its DryRun passed.
func TestMassEditSubtreeGrowthAfterBindingStaysInBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a 23,700-group subtree")
	}
	f := newMassScopedFixture(t, "bindgrow", 1, 0)
	addChildren := func(n int, prefix string) []uint {
		t.Helper()
		groups := make([]models.Group, n)
		for i := range groups {
			owner := f.scopeGroup.ID
			groups[i] = models.Group{Name: fmt.Sprintf("%s-%d", prefix, i), OwnerId: &owner}
		}
		if err := f.ctx.db.CreateInBatches(groups, 1000).Error; err != nil {
			t.Fatalf("create %s children: %v", prefix, err)
		}
		ids := make([]uint, n)
		for i := range groups {
			ids[i] = groups[i].ID
		}
		return ids
	}
	// 21,700 children leave a scoped replace's far budget at
	// 32766 - 512 - 21701 - 516 = 10037 on SQLite.
	original := addChildren(21_700, "orig")
	scoped := scopedMassEditContext(f.ctx, f.scopeGroup)
	// More growth after binding than the margin absorbs.
	addChildren(2_000, "late")

	q := &query_models.MassEditQuery{ID: []uint{f.inside[0].ID}, GroupsOp: "replace", GroupIds: original[:10_000]}
	if _, err := scoped.MassEditResources(q); err != nil {
		t.Fatalf("a mass edit the parse-time budget admitted failed at apply time: %v", err)
	}
	var n int64
	if err := f.ctx.db.Table("groups_related_resources").Where("resource_id = ?", f.inside[0].ID).Count(&n).Error; err != nil {
		t.Fatalf("count links: %v", err)
	}
	if n != 10_000 {
		t.Fatalf("resource has %d group links, want 10000", n)
	}
}

// A deep scoped merge: one loser sits directly above the winner and another
// more than a hundred ancestors above it. The winner must take the place of
// the HIGHEST loser; taking the nearer one's parent would close a new
// ownership cycle once the higher loser's children move onto the winner.
func TestScopedMergeWithDeepHigherLoserTakesTheHighestLosersPlace(t *testing.T) {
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
	high := mk("high", own(r))
	prev := high
	var middle []uint
	for i := 0; i < 120; i++ {
		prev = mk(fmt.Sprintf("m%d", i), own(prev))
		middle = append(middle, prev)
	}
	low := mk("low", own(prev))
	winner := mk("winner", own(low))
	principal := accountPrincipal(t, ctx, "deepmerge", models.RoleUser, own(r))

	if err := ctx.WithPrincipal(principal).MergeGroups(winner, []uint{high, low}); err != nil {
		t.Fatalf("scoped deep merge: %v", err)
	}

	ownerOf := func(id uint) *uint {
		var row struct{ OwnerId *uint }
		if err := ctx.db.Model(&models.Group{}).Select("owner_id").Where("id = ?", id).Scan(&row).Error; err != nil {
			t.Fatalf("read owner of %d: %v", id, err)
		}
		return row.OwnerId
	}
	if got := ownerOf(winner); got == nil || *got != r {
		t.Fatalf("owner of the winner = %v, want the scope root %d (the highest loser's parent)", got, r)
	}
	// Every surviving group still reaches R by walking owners.
	for _, id := range append([]uint{winner}, middle...) {
		cur := &id
		for hops := 0; cur != nil && *cur != r; hops++ {
			if hops > 500 {
				t.Fatalf("group %d never reaches the scope root: ownership cycle", id)
			}
			cur = ownerOf(*cur)
		}
		if cur == nil {
			t.Fatalf("group %d is detached from the scope root", id)
		}
	}
}
