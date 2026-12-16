//go:build postgres && json1 && fts5

package application_context

import (
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/models/query_models"
)

// A resource edit linking note N must not wait for a note edit that holds N's
// row through an ordinary UPDATE. The link goes in through appendLinks, which
// writes the join row only: GORM's plain Append upserted the note, and that
// insert's unique-index check waits for any in-flight UPDATE of the row, so a
// resource edit and a note edit linking each other waited in opposite orders
// and Postgres aborted one with 40P01.
func TestResourceEditDoesNotWaitOnALinkedNoteUpdatePG(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	owner := &models.Group{Name: "ks-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	ownerID := owner.ID
	res := &models.Resource{Name: "ks-res", OwnerId: &ownerID}
	note := &models.Note{Name: "ks-note", OwnerId: &ownerID}
	for _, row := range []any{res, note} {
		if err := ctx.db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}

	holder, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open holder connection: %v", err)
	}
	t.Cleanup(func() { holder.Close() })
	tx, err := holder.Beginx()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = tx.Rollback()
		}
	})
	if _, err := tx.Exec("UPDATE notes SET name = 'ks-note-edited' WHERE id = $1", note.ID); err != nil {
		t.Fatalf("hold the note's row: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := ctx.EditResource(&query_models.ResourceEditor{ID: res.ID, ResourceQueryBase: query_models.ResourceQueryBase{
			Name: "ks-res", OwnerId: ownerID, Notes: []uint{note.ID},
		}})
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("EditResource: %v", err)
		}
	case <-time.After(10 * time.Second):
		var q []string
		_ = holder.Select(&q, "SELECT query FROM pg_stat_activity WHERE wait_event_type = 'Lock'")
		t.Logf("blocked statements: %v", q)
		t.Fatal("EditResource blocked on a concurrent UPDATE of the linked note: the link write upserted the note")
	}
	released = true
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}
