//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// rowLockSQL matches a statement that takes a row lock FOR UPDATE or FOR NO KEY UPDATE.
var rowLockSQL = regexp.MustCompile(`FOR (NO KEY )?UPDATE`)

// holdAfterLockedRead registers a callback that, right after the first locking
// read (FOR UPDATE) of table made once armed (the edit's locked read, which holds the row lock from
// here until its transaction commits), runs during and waits for it to return
// before the read does. The edit under test therefore holds the lock for exactly
// as long as during takes, with no sleep standing in for the interleave.
func holdAfterLockedRead(t *testing.T, ctx *MahresourcesContext, table string, during func()) (arm func(), fired *atomic.Bool) {
	t.Helper()
	fired = &atomic.Bool{}
	var armed atomic.Bool
	name := "test:hold_after_locked_read_" + t.Name()
	if err := ctx.db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if armed.Load() && tx.Statement.Table == table && tx.Error == nil && rowLockSQL.MatchString(tx.Statement.SQL.String()) && fired.CompareAndSwap(false, true) {
			during()
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Query().Remove(name) })
	return func() { armed.Store(true) }, fired
}

// waitForBlockedBackend polls Postgres until some backend is waiting on a lock:
// the proof that a second writer is queued behind the edit's row lock.
func waitForBlockedBackend(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var n int64
		if err := ctx.db.Raw(`SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no backend ever waited on a lock: the competing writer was not blocked by the edit's row lock")
}

// R6-12: one edit reads a self-reverse type as (A,A) and validates FromCategory=A
// against it; a second edit moves the type to (B,B). The first edit's locked read
// makes the second wait, so it applies on top of the first's commit and the type
// ends self-consistent, not as (A,B).
func TestSelfReverseTypeEditsSerialiseOnTheRowLock_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	catA, catB := &models.Category{Name: "A"}, &models.Category{Name: "B"}
	for _, c := range []*models.Category{catA, catB} {
		if err := ctx.db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	created, err := ctx.AddRelationType(&query_models.RelationshipTypeEditorQuery{
		Name: "peer of", ReverseName: "peer of", FromCategory: catA.ID, ToCategory: catA.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	secondDone := make(chan error, 1)
	arm, fired := holdAfterLockedRead(t, ctx, "group_relation_types", func() {
		go func() {
			_, err := ctx.EditRelationTypeWithOptions(&query_models.RelationshipTypeEditorQuery{
				Id: created.ID, FromCategory: catB.ID, ToCategory: catB.ID,
			}, query_models.RelationEditOptions{KeepDescription: true})
			secondDone <- err
		}()
		waitForBlockedBackend(t, ctx)
		select {
		case err := <-secondDone:
			t.Errorf("the second edit finished (err %v) while the first held the row lock", err)
			secondDone <- err
		default:
		}
	})
	arm()
	if _, err := ctx.EditRelationTypeWithOptions(&query_models.RelationshipTypeEditorQuery{
		Id: created.ID, FromCategory: catA.ID,
	}, query_models.RelationEditOptions{KeepDescription: true}); err != nil {
		t.Fatalf("first edit: %v", err)
	}
	if !fired.Load() {
		t.Fatal("the interleave never ran: the test would pass for the wrong reason")
	}
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("second edit: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the second edit never finished after the first committed")
	}

	var stored models.GroupRelationType
	if err := ctx.db.First(&stored, created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.FromCategoryId == nil || stored.ToCategoryId == nil || *stored.FromCategoryId != *stored.ToCategoryId {
		t.Fatalf("self-reverse type ended with categories %v -> %v, want them equal", stored.FromCategoryId, stored.ToCategoryId)
	}
	if *stored.FromCategoryId != catB.ID {
		t.Errorf("categories = %d, want the later edit's %d", *stored.FromCategoryId, catB.ID)
	}
}

// R6-1 on Postgres: a description update issued while the edit holds the row lock
// waits for it and applies after the edit commits, so the rename neither loses it
// nor is undone by it; the rename keeps the name.
func TestDescriptionUpdateDuringAnEditWaitsForTheLock_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	w := newRelationsWorld(t, ctx)
	edge := w.edge(t, w.queue, w.auth, w.dependsSvc, "before", "old text")

	updateDone := make(chan error, 1)
	arm, fired := holdAfterLockedRead(t, ctx, "group_relations", func() {
		go func() {
			updateDone <- ctx.db.Model(&models.GroupRelation{}).Where("id = ?", edge.ID).Update("description", "newer text").Error
		}()
		waitForBlockedBackend(t, ctx)
		select {
		case err := <-updateDone:
			t.Errorf("the competing update finished (err %v) while the edit held the row lock", err)
			updateDone <- err
		default:
		}
	})
	arm()
	saved, err := ctx.EditRelationWithOptions(query_models.GroupRelationshipQuery{Id: edge.ID, Name: "renamed"},
		query_models.RelationEditOptions{KeepDescription: true})
	if err != nil {
		t.Fatal(err)
	}
	if !fired.Load() {
		t.Fatal("the interleave never ran: the test would pass for the wrong reason")
	}
	if saved.Description != "old text" {
		t.Errorf("the edit returned description %q, want the row it saw, old text", saved.Description)
	}
	select {
	case err := <-updateDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the competing update never finished after the edit committed")
	}
	var stored models.GroupRelation
	if err := ctx.db.First(&stored, edge.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Name != "renamed" || stored.Description != "newer text" {
		t.Errorf("stored name %q, description %q; want renamed and newer text (no lost update)", stored.Name, stored.Description)
	}
}

// A relation deleted before the edit's locked read is not found and not recreated.
func TestEditOfADeletedRelationIsNotFound_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	w := newRelationsWorld(t, ctx)
	edge := w.edge(t, w.queue, w.auth, w.dependsSvc, "x", "")
	if err := ctx.db.Delete(&models.GroupRelation{}, edge.ID).Error; err != nil {
		t.Fatal(err)
	}
	_, err := ctx.EditRelationWithOptions(query_models.GroupRelationshipQuery{Id: edge.ID, Name: "ghost"}, query_models.RelationEditOptions{})
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("err = %v, want record not found", err)
	}
	var n int64
	ctx.db.Model(&models.GroupRelation{}).Where("id = ?", edge.ID).Count(&n)
	if n != 0 {
		t.Fatal("the deleted relation was recreated")
	}
}
