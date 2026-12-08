//go:build postgres && json1 && fts5

package application_context

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// holdAfterRowLockOf registers a callback that, right after the first
// SELECT ... FOR UPDATE on table made once armed (the edit's first row lock, held
// until its transaction ends), runs during and waits for it to return before the
// read does. It counts probes too: reads of the type's id and back_relation_id made
// without a lock, one per attempt of an edit's transaction, so a test can tell an
// edit that was never chosen as a deadlock victim from one that was retried.
func holdAfterRowLockOf(t *testing.T, ctx *MahresourcesContext, table string, during func()) (arm func(), fired *atomic.Bool, probes *atomic.Int64) {
	t.Helper()
	fired, probes = &atomic.Bool{}, &atomic.Int64{}
	var armed atomic.Bool
	name := "test:hold_after_row_lock_" + t.Name()
	if err := ctx.db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if !armed.Load() || tx.Statement.Table != table || tx.Error != nil {
			return
		}
		sql := tx.Statement.SQL.String()
		if strings.HasPrefix(sql, `SELECT "id","back_relation_id" FROM "`+table+`"`) {
			probes.Add(1)
		}
		if strings.Contains(sql, "FOR UPDATE") && fired.CompareAndSwap(false, true) {
			during()
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(name) })
	return func() { armed.Store(true) }, fired, probes
}

type reciprocalWorld struct {
	catA, catB, catC *models.Category
	forward, reverse *models.GroupRelationType
	from, to         *models.Group
}

// newReciprocalWorld builds reciprocal types T (A to B) and R (B to A) with one
// edge each way between a group in A and a group in B.
func newReciprocalWorld(t *testing.T, ctx *MahresourcesContext) *reciprocalWorld {
	t.Helper()
	w := &reciprocalWorld{catA: &models.Category{Name: "A"}, catB: &models.Category{Name: "B"}, catC: &models.Category{Name: "C"}}
	for _, c := range []*models.Category{w.catA, w.catB, w.catC} {
		if err := ctx.db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	var err error
	w.forward, err = ctx.AddRelationType(&query_models.RelationshipTypeEditorQuery{
		Name: "parent of", ReverseName: "child of", FromCategory: w.catA.ID, ToCategory: w.catB.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.forward.BackRelationId == nil {
		t.Fatal("the forward type has no back relation")
	}
	w.reverse = &models.GroupRelationType{}
	if err := ctx.db.First(w.reverse, *w.forward.BackRelationId).Error; err != nil {
		t.Fatal(err)
	}
	w.from = &models.Group{Name: "from", CategoryId: &w.catA.ID}
	w.to = &models.Group{Name: "to", CategoryId: &w.catB.ID}
	for _, g := range []*models.Group{w.from, w.to} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ctx.AddRelation(w.from.ID, w.to.ID, w.forward.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *reciprocalWorld) edgeCount(t *testing.T, ctx *MahresourcesContext, typeIDs ...uint) int64 {
	t.Helper()
	var n int64
	if err := ctx.db.Model(&models.GroupRelation{}).Where("relation_type_id IN ?", typeIDs).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// runEditAgainst runs an edit of the forward type (A to C, which sweeps the edges
// of both types) and, from inside its first row lock, a competing operation in
// another goroutine. It returns the edit's error, the competing operation's error
// and how many attempts the edit's transaction took.
func runEditAgainst(t *testing.T, ctx *MahresourcesContext, w *reciprocalWorld, competing func() error) (editErr, otherErr error, attempts int64) {
	t.Helper()
	done := make(chan error, 1)
	arm, fired, probes := holdAfterRowLockOf(t, ctx, "group_relation_types", func() {
		go func() { done <- competing() }()
		waitForBlockedBackend(t, ctx)
	})
	arm()
	_, editErr = ctx.EditRelationTypeWithOptions(&query_models.RelationshipTypeEditorQuery{
		Id: w.forward.ID, FromCategory: w.catC.ID,
	}, query_models.RelationEditOptions{KeepDescription: true})
	if !fired.Load() {
		t.Fatal("the interleave never ran: the edit took no row lock")
	}
	select {
	case otherErr = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the competing operation never finished")
	}
	return editErr, otherErr, probes.Load()
}

// R6-23: editing a reciprocal type T's category while R, its back relation, is
// deleted. Each used to take locks in the opposite order (the edit the type row
// then the edges, the delete the edges then the type row) and Postgres aborted
// one with 40P01. Both now lock the affected type rows in ascending id order first,
// so the edit succeeds on its first attempt and the delete runs after it.
func TestRelationTypeEditAndReciprocalDeleteDoNotDeadlock_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	w := newReciprocalWorld(t, ctx)

	editErr, delErr, attempts := runEditAgainst(t, ctx, w, func() error {
		return ctx.DeleteRelationshipType(w.reverse.ID)
	})
	if editErr != nil {
		t.Errorf("edit failed: %v", editErr)
	}
	if delErr != nil {
		t.Errorf("delete failed: %v", delErr)
	}
	if attempts != 1 {
		t.Errorf("the edit's transaction ran %d times, want 1: a retry means it was a deadlock victim", attempts)
	}
	var n int64
	ctx.db.Model(&models.GroupRelationType{}).Where("id = ?", w.reverse.ID).Count(&n)
	if n != 0 {
		t.Error("the reverse type survived its delete")
	}
	var kept models.GroupRelationType
	if err := ctx.db.First(&kept, w.forward.ID).Error; err != nil {
		t.Fatal(err)
	}
	if kept.BackRelationId != nil {
		t.Errorf("the forward type still points at the deleted reverse type (%d)", *kept.BackRelationId)
	}
	if kept.FromCategoryId == nil || *kept.FromCategoryId != w.catC.ID {
		t.Errorf("the forward type's from category = %v, want %d", kept.FromCategoryId, w.catC.ID)
	}
	if got := w.edgeCount(t, ctx, w.forward.ID, w.reverse.ID); got != 0 {
		t.Errorf("%d edges of the two types survived", got)
	}
}

// The same inversion through the category-delete cascade, which deletes the edges
// of every type that references the category before it clears back pointers and
// deletes the type rows.
func TestRelationTypeEditAndCategoryDeleteDoNotDeadlock_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	w := newReciprocalWorld(t, ctx)

	editErr, delErr, attempts := runEditAgainst(t, ctx, w, func() error {
		return ctx.DeleteCategory(w.catA.ID)
	})
	if editErr != nil {
		t.Errorf("edit failed: %v", editErr)
	}
	if delErr != nil {
		t.Errorf("category delete failed: %v", delErr)
	}
	if attempts != 1 {
		t.Errorf("the edit's transaction ran %d times, want 1: a retry means it was a deadlock victim", attempts)
	}
	var n int64
	ctx.db.Model(&models.Category{}).Where("id = ?", w.catA.ID).Count(&n)
	if n != 0 {
		t.Error("the category survived its delete")
	}
	if got := w.edgeCount(t, ctx, w.forward.ID, w.reverse.ID); got != 0 {
		t.Errorf("%d edges of the two types survived", got)
	}
}
