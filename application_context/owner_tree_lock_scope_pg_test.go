//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"image"
	"image/png"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"mahresources/models"
	"mahresources/models/query_models"
)

// Postgres parity for owner_tree_lock_scope_test.go, plus the races SQLite
// cannot show: its writers serialise, and the tree lock is a no-op there.

// newOwnerLockPGContext is newMassEditPGContext whose context's workers (the
// download manager's cleanup loop among them) are stopped when the test ends.
func newOwnerLockPGContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx, _ := newOwnerLockPGContextWithDSN(t)
	return ctx
}

// newOwnerLockPGContextWithDSN is newMassEditPGContextWithDSN with the same
// cleanup, registered after the fixture's own so it runs first.
func newOwnerLockPGContextWithDSN(t *testing.T) (*MahresourcesContext, string) {
	t.Helper()
	ctx, dsn := newMassEditPGContextWithDSN(t)
	cleanupMahresourcesTestContext(t, ctx)
	return ctx, dsn
}

func TestStaleScopeCannotPlaceContentInARevokedGroup_Postgres(t *testing.T) {
	runStaleScopeCannotPlaceContentInARevokedGroup(t, newOwnerLockPGContext)
}

func TestScopedOwnerClearDoesNotRevealHiddenResources_Postgres(t *testing.T) {
	runScopedOwnerClearDoesNotRevealHiddenResources(t, newOwnerLockPGContext)
}

func TestOwnerIDAboveMaxInt64IsAMissingOwner_Postgres(t *testing.T) {
	runOwnerIDAboveMaxInt64IsAMissingOwner(t, newOwnerLockPGContext)
}

func TestUnreadableSubtreeUnderTheLockIsScopeUnavailable_Postgres(t *testing.T) {
	runUnreadableSubtreeUnderTheLockIsScopeUnavailable(t, newOwnerLockPGContext)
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
				f := newOwnerLockFixture(t, newOwnerLockPGContext(t))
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
				assertCompletes(t, adminDone, "admin "+rev.name)

				select {
				case err := <-placed:
					// Refused for B's new state, not for giving up on the lock.
					wantRefusedForB(t, "the queued "+pl.name+" after the admin's "+rev.name, err)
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
// not queue behind one; an owner change, a permitted clear included, waits at
// most groupTreeLockWait and then answers ErrGroupTreeBusy, with nothing
// written.
func TestNoteAndResourceEditsDoNotQueueBehindTheTreeLock_Postgres(t *testing.T) {
	ctx, dsn := newOwnerLockPGContextWithDSN(t)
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

	// A permitted owner clear is an owner change too.
	for _, cl := range ownerClears() {
		err := finishWithin(t, "admin: "+cl.name, 5*time.Second, func() error { return cl.clear(ctx, f) })
		if !errors.Is(err, ErrGroupTreeBusy) {
			t.Fatalf("admin: %s behind the held tree lock returned %v, want ErrGroupTreeBusy", cl.name, err)
		}
		wantOwner(t, cl.name, cl.owner(f, t), f.a.ID)
	}
	// A scoped clear of a visible resource is refused (403) before the lock,
	// and a hidden or missing one answers not found alike, also without waiting.
	checkScopedOwnerClearAnswers(t, f, func(name string, clear func() error) error {
		return finishWithin(t, "scoped: "+name, 5*time.Second, clear)
	})

	// A mass edit that explicitly sets the owner its targets already have is
	// an owner change too, unlike a single save that keeps it: it waits and is
	// refused whole, its meta op with it.
	setA := query_models.MassEditQuery{OwnerOp: "set", OwnerId: f.a.ID, MetaOp: "merge", Meta: `{"explicitOwnerSet":true}`}
	for _, me := range []struct {
		name  string
		table string
		id    uint
		run   func(q query_models.MassEditQuery) error
		owner func(f *ownerLockFixture, t *testing.T) *uint
	}{
		{"note mass edit setting A", "notes", f.note.ID, func(q query_models.MassEditQuery) error { _, err := ctx.MassEditNotes(&q); return err }, (*ownerLockFixture).noteOwner},
		{"resource mass edit setting A", "resources", f.resource.ID, func(q query_models.MassEditQuery) error { _, err := ctx.MassEditResources(&q); return err }, (*ownerLockFixture).resourceOwner},
	} {
		q := setA
		q.ID = []uint{me.id}
		err := finishWithin(t, "admin: "+me.name, 5*time.Second, func() error { return me.run(q) })
		if !errors.Is(err, ErrGroupTreeBusy) {
			t.Fatalf("admin: %s behind the held tree lock returned %v, want ErrGroupTreeBusy", me.name, err)
		}
		wantOwner(t, me.name, me.owner(f, t), f.a.ID)
		var applied int64
		if err := ctx.db.Table(me.table).Where("id = ? AND meta ->> 'explicitOwnerSet' IS NOT NULL", me.id).Count(&applied).Error; err != nil {
			t.Fatalf("%s: read meta: %v", me.name, err)
		}
		if applied != 0 {
			t.Fatalf("%s: the refused mass edit applied its meta op", me.name)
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
// Each writer gets a fixture of its own, so each one really moves its note or
// resource from A to B, or (an unscoped clear) out of A, beside the shared
// holder.
func TestNoteAndResourceOwnerChangesShareTheTreeLock_Postgres(t *testing.T) {
	placedInB := map[string]func(t *testing.T, f *ownerLockFixture){
		"note create": func(t *testing.T, f *ownerLockFixture) {
			var n models.Note
			if err := f.ctx.db.Where("name = ?", "placed note").First(&n).Error; err != nil {
				t.Fatalf("reload the created note: %v", err)
			}
			wantOwner(t, "created note", n.OwnerId, f.b.ID)
		},
		"note update":        func(t *testing.T, f *ownerLockFixture) { wantOwner(t, "note", f.noteOwner(t), f.b.ID) },
		"note mass edit":     func(t *testing.T, f *ownerLockFixture) { wantOwner(t, "note", f.noteOwner(t), f.b.ID) },
		"resource edit":      func(t *testing.T, f *ownerLockFixture) { wantOwner(t, "resource", f.resourceOwner(t), f.b.ID) },
		"resource mass edit": func(t *testing.T, f *ownerLockFixture) { wantOwner(t, "resource", f.resourceOwner(t), f.b.ID) },
	}
	for _, pl := range ownerPlacements() {
		t.Run(pl.name, func(t *testing.T) {
			placed, ok := placedInB[pl.name]
			if !ok {
				t.Fatalf("no check for %q (new placement? add it here)", pl.name)
			}
			ctx, dsn := newOwnerLockPGContextWithDSN(t)
			f := newOwnerLockFixture(t, ctx)
			holdTreeLock(t, dsn, true)
			if err := finishWithin(t, pl.name, 5*time.Second, func() error { return pl.place(ctx.WithPrincipal(f.p), f, f.b.ID) }); err != nil {
				t.Fatalf("%s beside a shared holder of the tree lock failed: %v", pl.name, err)
			}
			placed(t, f)
		})
	}
	for _, cl := range ownerClears() {
		t.Run("clear by "+cl.name, func(t *testing.T) {
			ctx, dsn := newOwnerLockPGContextWithDSN(t)
			f := newOwnerLockFixture(t, ctx)
			holdTreeLock(t, dsn, true)
			if err := finishWithin(t, cl.name, 5*time.Second, func() error { return cl.clear(ctx, f) }); err != nil {
				t.Fatalf("an owner clear by %s beside a shared holder of the tree lock failed: %v", cl.name, err)
			}
			if owner := cl.owner(f, t); owner != nil {
				t.Fatalf("%s left the owner %d, want it cleared", cl.name, *owner)
			}
		})
	}
}

// ownerClear is an unscoped account's owner clear, which is permitted: an
// owner change that puts the note or resource in no group. owner reads back
// the owner of the row it clears.
type ownerClear struct {
	name  string
	clear func(ctx *MahresourcesContext, f *ownerLockFixture) error
	owner func(f *ownerLockFixture, t *testing.T) *uint
}

func ownerClears() []ownerClear {
	return []ownerClear{
		{"note update", func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: f.note.Name}})
			return err
		}, (*ownerLockFixture).noteOwner},
		{"resource edit", func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: f.resource.Name}})
			return err
		}, (*ownerLockFixture).resourceOwner},
		{"note mass edit", func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			_, err := ctx.MassEditNotes(&query_models.MassEditQuery{ID: []uint{f.note.ID}, OwnerOp: "clear"})
			return err
		}, (*ownerLockFixture).noteOwner},
		{"resource mass edit", func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			_, err := ctx.MassEditResources(&query_models.MassEditQuery{ID: []uint{f.resource.ID}, OwnerOp: "clear"})
			return err
		}, (*ownerLockFixture).resourceOwner},
	}
}

// saveQueuedBehindScopedDeleteOfA runs save as the scoped account while its
// delete of A, which re-owns A's note and resource to S, is in flight: save
// starts, queues on a lock behind the delete, and finishes once the delete
// commits. It returns save's error.
func saveQueuedBehindScopedDeleteOfA(t *testing.T, f *ownerLockFixture, save func(scoped *MahresourcesContext) error) error {
	t.Helper()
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
	go func() { saveDone <- save(scoped) }()
	waitForLockWaiter(t, f.ctx)
	releaseDelete()
	assertCompletes(t, deleteDone, "scoped delete of A")
	select {
	case err := <-saveDone:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the save queued behind the delete never finished")
		return nil
	}
}

// A save that keeps the owner takes no tree lock, so it must not write the
// owner column either: a scoped delete of A, in flight, re-owns A's note and
// resource to S. The save queues on the row behind it and must leave S in
// place, not write back A, a group that no longer exists. Nor may it hand A
// back to its caller (and the after-update hook, built from the same value)
// as the owner it saved.
func TestOwnerKeepingSaveDoesNotUndoAConcurrentReown_Postgres(t *testing.T) {
	saves := []struct {
		name  string
		save  func(ctx *MahresourcesContext, f *ownerLockFixture) (returned *uint, err error)
		owner func(f *ownerLockFixture, t *testing.T) *uint
	}{
		{"note", func(ctx *MahresourcesContext, f *ownerLockFixture) (*uint, error) {
			n, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: "renamed", OwnerId: f.a.ID}})
			if err != nil {
				return nil, err
			}
			return n.OwnerId, nil
		}, (*ownerLockFixture).noteOwner},
		{"resource", func(ctx *MahresourcesContext, f *ownerLockFixture) (*uint, error) {
			r, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: "renamed", OwnerId: f.a.ID}})
			if err != nil {
				return nil, err
			}
			if r.Owner == nil || r.OwnerId == nil || r.Owner.ID != *r.OwnerId {
				t.Errorf("the returned resource's Owner %+v does not match its OwnerId %v", r.Owner, r.OwnerId)
			}
			return r.OwnerId, nil
		}, (*ownerLockFixture).resourceOwner},
	}
	for _, s := range saves {
		t.Run(s.name, func(t *testing.T) {
			f := newOwnerLockFixture(t, newOwnerLockPGContext(t))
			var returned *uint
			if err := saveQueuedBehindScopedDeleteOfA(t, f, func(scoped *MahresourcesContext) error {
				var err error
				returned, err = s.save(scoped, f)
				return err
			}); err != nil {
				t.Fatalf("the save that keeps the owner failed: %v", err)
			}
			wantOwner(t, s.name, s.owner(f, t), f.s.ID)
			wantOwner(t, "the returned "+s.name, returned, f.s.ID)
		})
	}
}

// The dimension writers read the resource and then write its width and height.
// Queued on the row behind a scoped delete of A that re-owns the resource to S,
// they must write only those two columns: writing back the whole row they read
// puts the resource back in A, a group that no longer exists.
func TestDimensionWriteDoesNotUndoAConcurrentReown_Postgres(t *testing.T) {
	writers := []struct {
		name  string
		setup func(t *testing.T, f *ownerLockFixture)
		write func(ctx *MahresourcesContext, f *ownerLockFixture) error
	}{
		{"SetResourceDimensions", func(t *testing.T, f *ownerLockFixture) {}, func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			return ctx.SetResourceDimensions(f.resource.ID, 3, 2)
		}},
		{"RecalculateResourceDimensions", func(t *testing.T, f *ownerLockFixture) {
			file, err := f.ctx.fs.Create("/dimensions.png")
			if err != nil {
				t.Fatalf("create image: %v", err)
			}
			if err := png.Encode(file, image.NewGray(image.Rect(0, 0, 3, 2))); err != nil {
				t.Fatalf("encode image: %v", err)
			}
			_ = file.Close()
			if err := f.ctx.db.Model(&models.Resource{}).Where("id = ?", f.resource.ID).
				Updates(map[string]any{"location": "/dimensions.png", "content_type": "image/png"}).Error; err != nil {
				t.Fatalf("point the resource at the image: %v", err)
			}
		}, func(ctx *MahresourcesContext, f *ownerLockFixture) error {
			return ctx.RecalculateResourceDimensions(&query_models.EntityIdQuery{ID: f.resource.ID})
		}},
	}
	for _, w := range writers {
		t.Run(w.name, func(t *testing.T) {
			f := newOwnerLockFixture(t, newOwnerLockPGContext(t))
			w.setup(t, f)
			if err := saveQueuedBehindScopedDeleteOfA(t, f, func(scoped *MahresourcesContext) error {
				return w.write(scoped, f)
			}); err != nil {
				t.Fatalf("%s failed: %v", w.name, err)
			}
			wantOwner(t, "resource", f.resourceOwner(t), f.s.ID)
			var r models.Resource
			if err := f.ctx.db.First(&r, f.resource.ID).Error; err != nil {
				t.Fatalf("reload resource: %v", err)
			}
			if r.Width != 3 || r.Height != 2 {
				t.Fatalf("resource dimensions = %dx%d, want 3x2", r.Width, r.Height)
			}
		})
	}
}
