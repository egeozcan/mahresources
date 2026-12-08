//go:build postgres && json1 && fts5

package application_context

import (
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
)

// R6-34: deleting a category deletes its types, which takes their rows FOR UPDATE.
// A create of an edge of the higher-id type R holds R and then inserts the mirror
// edge of the lower-id type F; with a foreign key from the edge table to the type
// table (installed outside the app) that insert takes FOR KEY SHARE on F, which
// conflicts with the delete's lock. That is a cycle and Postgres aborts one of two
// valid writes. The delete is retried like a type delete, so it succeeds either way.
func TestCategoryDeleteAndReverseCreateDeadlock_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	w := newReciprocalWorld(t, ctx)
	if err := ctx.db.Exec(`ALTER TABLE group_relations ADD CONSTRAINT fk_test_relation_type
		FOREIGN KEY (relation_type_id) REFERENCES group_relation_types(id) ON UPDATE CASCADE ON DELETE CASCADE`).Error; err != nil {
		t.Fatal(err)
	}
	low, high := w.forward, w.reverse
	if high.ID < low.ID {
		low, high = high, low
	}
	g1 := &models.Group{Name: "g1", CategoryId: high.FromCategoryId}
	g2 := &models.Group{Name: "g2", CategoryId: high.ToCategoryId}
	for _, g := range []*models.Group{g1, g2} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}

	var deleteAttempts atomic.Int64
	var armed, paused atomic.Bool
	reached, release := make(chan struct{}), make(chan struct{})
	const hook = "test:category_delete_vs_create"
	if err := ctx.db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Error == nil && tx.Statement.Table == "categories" && rowLockSQL.MatchString(tx.Statement.SQL.String()) {
			deleteAttempts.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(hook) })
	// The create pauses right after its first insert (the edge of the higher type R,
	// which holds R FOR KEY SHARE through the foreign key) and before it locks its
	// groups. The delete then updates the groups' category, takes F, and queues for
	// R; when the create resumes it queues for the groups the delete updated.
	const insertHook = "test:category_delete_vs_create_insert"
	if err := ctx.db.Callback().Create().After("gorm:create").Register(insertHook, func(tx *gorm.DB) {
		if rel, ok := tx.Statement.Dest.(*models.GroupRelation); ok && tx.Error == nil && armed.Load() &&
			rel.RelationTypeId != nil && *rel.RelationTypeId == high.ID && paused.CompareAndSwap(false, true) {
			close(reached)
			<-release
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
	deleteAttempts.Store(0)

	// Deleting category A removes both types of the pair.
	deleteDone := make(chan error, 1)
	go func() { deleteDone <- ctx.DeleteCategory(*w.forward.FromCategoryId) }()
	waitForBlockedBackend(t, ctx)
	close(release)

	select {
	case err := <-deleteDone:
		if err != nil {
			t.Errorf("DeleteCategory failed: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("DeleteCategory never finished")
	}
	select {
	case err := <-createDone:
		t.Logf("create result: %v (a refusal is acceptable when the delete wins)", err)
	case <-time.After(30 * time.Second):
		t.Fatal("create never finished")
	}
	t.Logf("delete transaction ran %d time(s)", deleteAttempts.Load())

	var types, edges, cats int64
	ctx.db.Model(&models.GroupRelationType{}).Where("id IN ?", []uint{low.ID, high.ID}).Count(&types)
	ctx.db.Model(&models.GroupRelation{}).Where("relation_type_id IN ?", []uint{low.ID, high.ID}).Count(&edges)
	ctx.db.Model(&models.Category{}).Where("id = ?", *w.forward.FromCategoryId).Count(&cats)
	if types != 0 || edges != 0 || cats != 0 {
		t.Errorf("after the delete: %d types, %d edges, %d categories survive, want 0", types, edges, cats)
	}
}
