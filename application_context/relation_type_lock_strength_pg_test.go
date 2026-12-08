//go:build postgres && json1 && fts5

package application_context

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// R6-29: a rename of the lower-id type of a reciprocal pair F < R, while a create
// of a relation of type R holds R. The create's mirror edge references F, which
// takes FOR KEY SHARE on F; the rename holds F and queues for R. With the rename
// locking FOR UPDATE that is a cycle (40P01) and Postgres aborts one of two valid
// writes; locking FOR NO KEY UPDATE it is only a wait, so both commit on their
// first attempt.
func TestTypeRenameAndReverseCreateDoNotDeadlock_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	w := newReciprocalWorld(t, ctx)
	// The scenario needs the edge table's foreign key to the type table. The test
	// schema is migrated without constraints (DisableForeignKeyConstraintWhenMigrating,
	// as production is), but a database that has the constraint, which the models
	// declare, takes FOR KEY SHARE on the type row for every edge insert.
	if err := ctx.db.Exec(`ALTER TABLE group_relations ADD CONSTRAINT fk_test_relation_type
		FOREIGN KEY (relation_type_id) REFERENCES group_relation_types(id) ON UPDATE CASCADE ON DELETE CASCADE`).Error; err != nil {
		t.Fatal(err)
	}

	low, high := w.forward, w.reverse
	if high.ID < low.ID {
		low, high = high, low
	}
	// Fresh groups for an edge of the higher-id type (the world's own pair already
	// has that edge): its from category is high's.
	g1 := &models.Group{Name: "g1", CategoryId: high.FromCategoryId}
	g2 := &models.Group{Name: "g2", CategoryId: high.ToCategoryId}
	for _, g := range []*models.Group{g1, g2} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}

	// The create pauses right after it locks the higher type (its first locking read
	// of group_relation_types), so it holds R while the rename runs.
	var createInserts, editProbes atomic.Int64
	var armed, paused atomic.Bool
	reached, release := make(chan struct{}), make(chan struct{})
	const hook = "test:rename_vs_create"
	if err := ctx.db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table != "group_relation_types" || tx.Error != nil {
			return
		}
		sql := tx.Statement.SQL.String()
		if strings.HasPrefix(sql, `SELECT "id","back_relation_id" FROM "group_relation_types"`) {
			editProbes.Add(1)
		}
		if armed.Load() && rowLockSQL.MatchString(sql) && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(hook) })
	const insertHook = "test:rename_vs_create_insert"
	if err := ctx.db.Callback().Create().Before("gorm:create").Register(insertHook, func(tx *gorm.DB) {
		if rel, ok := tx.Statement.Dest.(*models.GroupRelation); ok && rel.RelationTypeId != nil && *rel.RelationTypeId == high.ID {
			createInserts.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Create().Remove(insertHook) })

	armed.Store(true)
	createDone := make(chan error, 1)
	go func() {
		_, err := ctx.AddRelation(g1.ID, g2.ID, high.ID, "", "")
		createDone <- err
	}()
	select {
	case <-reached:
	case <-time.After(15 * time.Second):
		t.Fatal("the create never reached its type lock")
	}
	armed.Store(false)
	editProbes.Store(0)

	editDone := make(chan error, 1)
	go func() {
		_, err := ctx.EditRelationTypeWithOptions(&query_models.RelationshipTypeEditorQuery{
			Id: low.ID, Name: "renamed",
		}, query_models.RelationEditOptions{KeepDescription: true})
		editDone <- err
	}()
	// The rename holds F and is now queued behind the create's lock on R.
	waitForBlockedBackend(t, ctx)
	close(release)

	for name, ch := range map[string]chan error{"create": createDone, "rename": editDone} {
		select {
		case err := <-ch:
			if err != nil {
				t.Errorf("%s failed: %v", name, err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s never finished", name)
		}
	}
	if got := createInserts.Load(); got != 1 {
		t.Errorf("the create inserted its edge %d times, want 1: a retry means it was a deadlock victim", got)
	}
	if got := editProbes.Load(); got != 1 {
		t.Errorf("the rename's transaction ran %d times, want 1: a retry means it was a deadlock victim", got)
	}
	var stored models.GroupRelationType
	if err := ctx.db.First(&stored, low.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Name != "renamed" {
		t.Errorf("name = %q, want renamed", stored.Name)
	}
	var n int64
	ctx.db.Model(&models.GroupRelation{}).Where("relation_type_id IN ?", []uint{low.ID, high.ID}).Count(&n)
	if n != 4 {
		t.Errorf("%d edges of the pair, want 4 (the world's two plus the create's edge and mirror)", n)
	}
}

// R6-32: deleting a category takes its types' row locks in batches, not one
// statement per type: the lock statement count follows the batch count.
func TestCategoryDeleteLocksTypeRowsInBatches_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	cat := &models.Category{Name: "many"}
	if err := ctx.db.Create(cat).Error; err != nil {
		t.Fatal(err)
	}
	const types = 2*relationTypeLockBatch + 50
	rows := make([]*models.GroupRelationType, types)
	for i := range rows {
		rows[i] = &models.GroupRelationType{Name: fmt.Sprintf("t%d", i), FromCategoryId: &cat.ID, ToCategoryId: &cat.ID}
	}
	if err := ctx.db.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}

	var lockStatements atomic.Int64
	const hook = "test:count_type_locks"
	if err := ctx.db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "group_relation_types" && tx.Error == nil && rowLockSQL.MatchString(tx.Statement.SQL.String()) {
			lockStatements.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(hook) })

	if err := ctx.DeleteCategory(cat.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := lockStatements.Load(), int64(3); got != want {
		t.Errorf("%d type-row lock statements for %d types, want %d (one per batch of %d)", got, types, want, relationTypeLockBatch)
	}
	var left int64
	ctx.db.Model(&models.GroupRelationType{}).Where("id IN ?", []uint{rows[0].ID, rows[types-1].ID}).Count(&left)
	if left != 0 {
		t.Errorf("%d cascaded types survived", left)
	}
}
