//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/models/query_models"
)

// The group tree lock is held for the whole of a group delete or merge, which
// can run for minutes. An interactive group edit must not queue behind it:
// one that leaves the owner alone (a rename) takes no tree lock at all, and one
// that changes the owner waits at most groupTreeLockWait and then answers
// ErrGroupTreeBusy, a retryable refusal, instead of hanging the request.
func TestInteractiveGroupEditsDoNotQueueBehindTheTreeLock_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	previousWait := groupTreeLockWait
	groupTreeLockWait = 300 * time.Millisecond
	t.Cleanup(func() { groupTreeLockWait = previousWait })

	parent := &models.Group{Name: "tree-wait-parent"}
	other := &models.Group{Name: "tree-wait-other"}
	for _, g := range []*models.Group{parent, other} {
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group: %v", err)
		}
	}
	parentID := parent.ID
	child := &models.Group{Name: "tree-wait-child", OwnerId: &parentID}
	if err := ctx.db.Create(child).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}

	holder, err := sqlx.Connect("pgx", dsn)
	if err != nil {
		t.Fatalf("open holder connection: %v", err)
	}
	t.Cleanup(func() { holder.Close() })
	held, err := holder.Beginx()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	t.Cleanup(func() { _ = held.Rollback() })
	if _, err := held.Exec("SELECT pg_advisory_xact_lock($1)", groupTreeAdvisoryLockKey); err != nil {
		t.Fatalf("hold the tree lock: %v", err)
	}

	within := func(name string, limit time.Duration, run func() error) error {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- run() }()
		select {
		case err := <-done:
			return err
		case <-time.After(limit):
			t.Fatalf("%s still waiting after %v behind the held tree lock", name, limit)
			return nil
		}
	}

	rename := query_models.GroupEditor{}
	rename.ID = child.ID
	rename.Name = "tree-wait-child renamed"
	rename.OwnerId = parentID
	if err := within("a rename", 5*time.Second, func() error {
		_, err := ctx.UpdateGroup(&rename)
		return err
	}); err != nil {
		t.Fatalf("a rename behind the held tree lock failed: %v", err)
	}

	move := query_models.GroupEditor{}
	move.ID = child.ID
	move.Name = "tree-wait-child renamed"
	move.OwnerId = other.ID
	err = within("an owner change", 5*time.Second, func() error {
		_, err := ctx.UpdateGroup(&move)
		return err
	})
	if !errors.Is(err, ErrGroupTreeBusy) {
		t.Fatalf("an owner change behind the held tree lock returned %v, want ErrGroupTreeBusy", err)
	}

	err = within("a mass-edit owner op", 5*time.Second, func() error {
		_, err := ctx.MassEditGroups(&query_models.MassEditQuery{ID: []uint{child.ID}, OwnerOp: "set", OwnerId: other.ID})
		return err
	})
	if !errors.Is(err, ErrGroupTreeBusy) {
		t.Fatalf("a mass-edit owner op behind the held tree lock returned %v, want ErrGroupTreeBusy", err)
	}

	var stored models.Group
	if err := ctx.db.First(&stored, child.ID).Error; err != nil {
		t.Fatalf("reload child: %v", err)
	}
	if stored.Name != "tree-wait-child renamed" || stored.OwnerId == nil || *stored.OwnerId != parentID {
		t.Fatalf("child is %q owned by %v; want the rename applied and the owner unchanged", stored.Name, stored.OwnerId)
	}
}
