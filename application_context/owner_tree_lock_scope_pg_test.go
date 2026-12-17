//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/models/query_models"
)

// Postgres parity for owner_tree_lock_scope_test.go, plus the races SQLite
// cannot show: its writers serialise, and the tree lock is a no-op there.

func TestStaleScopeCannotPlaceContentInARevokedGroup_Postgres(t *testing.T) {
	runStaleScopeCannotPlaceContentInARevokedGroup(t, newMassEditPGContext)
}

// waitForTreeLockWaiterOr returns once some backend waits for the tree lock.
// It fails the test if the write under test finishes first: then the write
// did not queue behind the group change in flight.
func waitForTreeLockWaiterOr(t *testing.T, ctx *MahresourcesContext, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("the owner change did not wait for the group tree lock: err=%v", err)
		default:
		}
		if countAdvisoryLocks(t, ctx, groupTreeAdvisoryLockKey, false) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the owner change never waited for the group tree lock")
}

// A scoped owner change that arrives while an admin's move or delete of B is
// in flight queues on the tree lock, and once the admin commits it judges B by
// the tree the admin left behind. Without the lock it validates B against the
// tree as it was, commits first, and puts a note or resource in a group that
// is leaving the subtree (or, for a delete, one that is about to be gone).
func TestScopedOwnerChangeQueuedBehindGroupChange_Postgres(t *testing.T) {
	runOwnerChangeQueuedBehindGroupChange(t, groupRevocations(), func(f *ownerLockFixture) *MahresourcesContext {
		return f.ctx.WithPrincipal(f.p)
	})
}

// The same race for an unscoped account: it may place content anywhere, but
// not in a group that is gone. Queued behind a delete of B, its owner change
// must find B missing once the delete commits, not write an owner_id that
// points at nothing.
func TestUnscopedOwnerChangeQueuedBehindGroupDelete_Postgres(t *testing.T) {
	var deletes []groupRevocation
	for _, rev := range groupRevocations() {
		if rev.name == "delete B" {
			deletes = append(deletes, rev)
		}
	}
	if len(deletes) != 1 {
		t.Fatal("groupRevocations has no \"delete B\" (renamed? update this test)")
	}
	runOwnerChangeQueuedBehindGroupChange(t, deletes, func(f *ownerLockFixture) *MahresourcesContext { return f.ctx })
}

func runOwnerChangeQueuedBehindGroupChange(t *testing.T, revocations []groupRevocation, writer func(f *ownerLockFixture) *MahresourcesContext) {
	t.Helper()
	for _, rev := range revocations {
		for _, pl := range ownerPlacements() {
			t.Run(rev.name+"/"+pl.name, func(t *testing.T) {
				f := newOwnerLockFixture(t, newMassEditPGContext(t))
				as := writer(f)

				written := make(chan struct{})
				release := make(chan struct{})
				var releaseOnce sync.Once
				releaseAdmin := func() { releaseOnce.Do(func() { close(release) }) }
				t.Cleanup(releaseAdmin)
				adminDone := make(chan error, 1)
				go func() {
					adminDone <- f.ctx.WithTransaction(func(txc *MahresourcesContext) error {
						if err := rev.revoke(txc, f); err != nil {
							return err
						}
						close(written)
						select {
						case <-release:
						case <-time.After(60 * time.Second):
						}
						return nil
					})
				}()
				select {
				case <-written:
				case err := <-adminDone:
					t.Fatalf("admin %s: %v", rev.name, err)
				case <-time.After(10 * time.Second):
					t.Fatalf("admin %s never ran", rev.name)
				}

				placed := make(chan error, 1)
				go func() { placed <- pl.place(as, f, f.b.ID) }()
				waitForTreeLockWaiterOr(t, f.ctx, placed)
				releaseAdmin()
				if err := <-adminDone; err != nil {
					t.Fatalf("admin %s: %v", rev.name, err)
				}

				select {
				case err := <-placed:
					if err == nil {
						t.Fatalf("the queued owner change placed content in B after the admin's %s", rev.name)
					}
					// Refused for B's new state, not for giving up on the lock.
					if errors.Is(err, ErrGroupTreeBusy) {
						t.Fatalf("the queued owner change gave up on the lock instead of judging B: %v", err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("the queued owner change never finished")
				}
				pl.check(t, f)
			})
		}
	}
}

// holdTreeLock takes the tree lock on a connection of its own, exclusive or
// shared, and keeps it until the test ends.
func holdTreeLock(t *testing.T, dsn string, shared bool) {
	t.Helper()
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
	fn := "pg_advisory_xact_lock"
	if shared {
		fn = "pg_advisory_xact_lock_shared"
	}
	if _, err := held.Exec("SELECT "+fn+"($1)", groupTreeAdvisoryLockKey); err != nil {
		t.Fatalf("hold the tree lock: %v", err)
	}
}

func finishWithin(t *testing.T, name string, limit time.Duration, run func() error) error {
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

// A group delete or merge holds the tree lock for its whole transaction. A
// note or resource save that keeps the owner takes no tree lock, so it does
// not queue behind one; an owner change waits at most groupTreeLockWait and
// then answers ErrGroupTreeBusy, with nothing written.
func TestNoteAndResourceEditsDoNotQueueBehindTheTreeLock_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	f := newOwnerLockFixture(t, ctx)
	previousWait := groupTreeLockWait
	groupTreeLockWait = 300 * time.Millisecond
	t.Cleanup(func() { groupTreeLockWait = previousWait })
	holdTreeLock(t, dsn, false)

	for _, as := range []struct {
		name string
		ctx  *MahresourcesContext
	}{{"admin", ctx}, {"scoped", ctx.WithPrincipal(f.p)}} {
		keep := []struct {
			name string
			run  func() error
		}{
			{"a note save that keeps the owner", func() error {
				_, err := as.ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: "renamed by " + as.name, OwnerId: f.a.ID}})
				return err
			}},
			{"a resource save that keeps the owner", func() error {
				_, err := as.ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "renamed by " + as.name, OwnerId: f.a.ID}})
				return err
			}},
		}
		for _, k := range keep {
			if err := finishWithin(t, as.name+": "+k.name, 5*time.Second, k.run); err != nil {
				t.Fatalf("%s: %s behind the held tree lock failed: %v", as.name, k.name, err)
			}
		}
		for _, pl := range ownerPlacements() {
			err := finishWithin(t, as.name+": "+pl.name, 5*time.Second, func() error { return pl.place(as.ctx, f, f.b.ID) })
			if !errors.Is(err, ErrGroupTreeBusy) {
				t.Fatalf("%s: %s behind the held tree lock returned %v, want ErrGroupTreeBusy", as.name, pl.name, err)
			}
			pl.check(t, f)
		}
	}

	// An unowned note is no placement at all.
	if err := finishWithin(t, "an unowned note create", 5*time.Second, func() error {
		_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: "unowned"}})
		return err
	}); err != nil {
		t.Fatalf("an unowned note create behind the held tree lock failed: %v", err)
	}

	var n models.Note
	if err := ctx.db.First(&n, f.note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	if n.Name != "renamed by scoped" {
		t.Fatalf("note name = %q, want the scoped rename applied", n.Name)
	}
	var r models.Resource
	if err := ctx.db.First(&r, f.resource.ID).Error; err != nil {
		t.Fatalf("reload resource: %v", err)
	}
	if r.Name != "renamed by scoped" {
		t.Fatalf("resource name = %q, want the scoped rename applied", r.Name)
	}
}

// Note and resource owner changes take the tree lock in shared mode: they only
// need the tree to hold still, so they do not serialise against each other.
func TestNoteAndResourceOwnerChangesShareTheTreeLock_Postgres(t *testing.T) {
	ctx, dsn := newMassEditPGContextWithDSN(t)
	f := newOwnerLockFixture(t, ctx)
	holdTreeLock(t, dsn, true)

	scoped := ctx.WithPrincipal(f.p)
	for _, pl := range ownerPlacements() {
		if err := finishWithin(t, pl.name, 5*time.Second, func() error { return pl.place(scoped, f, f.b.ID) }); err != nil {
			t.Fatalf("%s beside a shared holder of the tree lock failed: %v", pl.name, err)
		}
	}
	wantOwner(t, "note", f.noteOwner(t), f.b.ID)
	wantOwner(t, "resource", f.resourceOwner(t), f.b.ID)
}

// A save that keeps the owner takes no tree lock, so it must not write the
// owner column either: a scoped delete of A, in flight, re-owns A's note and
// resource to S. The save queues on the row behind it and must leave S in
// place, not write back A, a group that no longer exists.
func TestOwnerKeepingSaveDoesNotUndoAConcurrentReown_Postgres(t *testing.T) {
	saves := []struct {
		name  string
		save  func(ctx *MahresourcesContext, f *ownerLockFixture) error
		owner func(f *ownerLockFixture, t *testing.T) *uint
	}{
		{"note", func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: "renamed", OwnerId: f.a.ID}})
			return err
		}, (*ownerLockFixture).noteOwner},
		{"resource", func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "renamed", OwnerId: f.a.ID}})
			return err
		}, (*ownerLockFixture).resourceOwner},
	}
	for _, s := range saves {
		t.Run(s.name, func(t *testing.T) {
			f := newOwnerLockFixture(t, newMassEditPGContext(t))
			scoped := f.ctx.WithPrincipal(f.p)

			deleted := make(chan struct{})
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseDelete := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releaseDelete)
			deleteDone := make(chan error, 1)
			go func() {
				deleteDone <- scoped.WithTransaction(func(txc *MahresourcesContext) error {
					if err := txc.DeleteGroup(f.a.ID); err != nil {
						return err
					}
					close(deleted)
					select {
					case <-release:
					case <-time.After(60 * time.Second):
					}
					return nil
				})
			}()
			select {
			case <-deleted:
			case err := <-deleteDone:
				t.Fatalf("scoped delete of A: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("scoped delete of A never ran")
			}

			saveDone := make(chan error, 1)
			go func() { saveDone <- s.save(scoped, f) }()
			waitForLockWaiter(t, f.ctx)
			releaseDelete()
			if err := <-deleteDone; err != nil {
				t.Fatalf("scoped delete of A: %v", err)
			}
			select {
			case err := <-saveDone:
				if err != nil {
					t.Fatalf("the save that keeps the owner failed: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the save that keeps the owner never finished")
			}
			wantOwner(t, s.name, s.owner(f, t), f.s.ID)
		})
	}
}
