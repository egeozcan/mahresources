//go:build postgres && json1 && fts5

package application_context

import (
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/models/query_models"
)

// R1-6: the endpoint locks only need to block a concurrent DELETE, so they are
// FOR KEY SHARE. A note edit holds its own row through an ordinary UPDATE (FOR
// NO KEY UPDATE), which KEY SHARE is compatible with. Were the endpoint lock
// FOR UPDATE, a resource edit linking that note would wait for the note edit
// while the note edit (which then locks its linked resources) waits for the
// resource edit: opposite orders, so Postgres aborts one with 40P01.
//
// Deterministic form: a second connection holds the UPDATE of note N open (as a
// note edit does), and EditResource linking N must still complete.
func TestEndpointLockDoesNotWaitOnACarrierUpdatePG(t *testing.T) {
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
		t.Fatal("EditResource blocked on a concurrent UPDATE of the linked note: the endpoint lock is stronger than FOR KEY SHARE")
	}
	released = true
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}
