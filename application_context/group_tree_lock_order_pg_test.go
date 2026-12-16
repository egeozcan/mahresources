//go:build postgres && json1 && fts5

package application_context

import (
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/query_models"
)

// R4-1: the advisory order is user-management lock, then tree lock. UpdateGroup
// used to take the tree lock alone, so a plugin's mah.db.transaction that ran
// UpdateGroup (holding the tree lock to the outer commit) and then DeleteGroup
// (user-management lock, then tree lock) deadlocked against a standalone delete
// that already held the user-management lock and waited for the tree lock, even
// when the three groups were unrelated.
func TestGroupTreeLockTakesUserManagementFirst_Postgres(t *testing.T) {
	ctx, _ := newMassEditPGContextWithDSN(t)
	mk := func(name string) *models.Group {
		g := &models.Group{Name: name}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return g
	}
	x, newOwner, y, z := mk("X"), mk("W"), mk("Y"), mk("Z")

	updated := make(chan struct{})
	deleteStarted := make(chan struct{})
	outerDone := make(chan error, 1)
	standaloneDone := make(chan error, 1)

	go func() {
		outerDone <- ctx.WithTransaction(func(txc *MahresourcesContext) error {
			edit := query_models.GroupEditor{}
			edit.ID, edit.Name, edit.OwnerId = x.ID, "X", newOwner.ID
			if _, err := txc.UpdateGroup(&edit); err != nil {
				return err
			}
			close(updated)
			// Hold the outer transaction until the standalone delete is
			// observably parked on an advisory lock.
			select {
			case <-deleteStarted:
			case <-time.After(30 * time.Second):
			}
			waitForLockWaiter(t, ctx)
			return txc.DeleteGroup(z.ID)
		})
	}()

	select {
	case <-updated:
	case err := <-outerDone:
		t.Fatalf("outer transaction ended early: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("outer UpdateGroup never ran")
	}
	go func() {
		close(deleteStarted)
		standaloneDone <- ctx.DeleteGroup(y.ID)
	}()

	for name, ch := range map[string]chan error{"outer transaction": outerDone, "standalone delete": standaloneDone} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("%s: %v (a 40P01 here is the lock-order inversion)", name, err)
			}
		case <-time.After(60 * time.Second):
			t.Fatalf("%s never finished", name)
		}
	}
	var left int64
	if err := ctx.db.Model(&models.Group{}).Where("id IN ?", []uint{y.ID, z.ID}).Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d of the deleted groups remain", left)
	}
}
