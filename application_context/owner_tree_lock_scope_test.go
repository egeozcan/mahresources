package application_context

import (
	"errors"
	"math"
	"slices"
	"testing"

	"gorm.io/gorm"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"
)

// Note and resource owner changes place content in a group, so whether a
// group-limited account may make one depends on where that group sits in the
// tree. They are judged against the tree as it stands when the write runs, and
// on Postgres they take the group tree lock (in shared mode) so that a group
// move, merge or delete in flight cannot change that answer between the check
// and the write. The runners here are shared with the Postgres twins in
// owner_tree_lock_scope_pg_test.go.

type ownerLockFixture struct {
	ctx          *MahresourcesContext
	s, a, b, out *models.Group
	note         *models.Note
	resource     *models.Resource
	p            *auth.Principal
}

// newOwnerLockFixture builds S{A, B} and Out, a note and a resource owned by
// A, and an account confined to S.
func newOwnerLockFixture(t *testing.T, ctx *MahresourcesContext) *ownerLockFixture {
	t.Helper()
	mk := func(name string, owner *uint) *models.Group {
		g := &models.Group{Name: name, OwnerId: owner}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create group %s: %v", name, err)
		}
		return g
	}
	f := &ownerLockFixture{ctx: ctx}
	f.s = mk("S", nil)
	f.a = mk("A", &f.s.ID)
	f.b = mk("B", &f.s.ID)
	f.out = mk("Out", nil)
	aID := f.a.ID
	f.note = &models.Note{Name: "owned note", OwnerId: &aID}
	if err := ctx.db.Create(f.note).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	// The default resource category, which a server creates at startup: a
	// resource edit checks the category it writes.
	if err := ctx.db.FirstOrCreate(&models.ResourceCategory{ID: 1, Name: "Default"}).Error; err != nil {
		t.Fatalf("create the default resource category: %v", err)
	}
	f.resource = &models.Resource{Name: "owned resource", OwnerId: &aID, ResourceCategoryId: 1}
	if err := ctx.db.Create(f.resource).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	f.p = accountPrincipal(t, ctx, "u", models.RoleUser, &f.s.ID)
	return f
}

func (f *ownerLockFixture) noteOwner(t *testing.T) *uint {
	t.Helper()
	var n models.Note
	if err := f.ctx.db.First(&n, f.note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	return n.OwnerId
}

func (f *ownerLockFixture) resourceOwner(t *testing.T) *uint {
	t.Helper()
	var r models.Resource
	if err := f.ctx.db.First(&r, f.resource.ID).Error; err != nil {
		t.Fatalf("reload resource: %v", err)
	}
	return r.OwnerId
}

func wantOwner(t *testing.T, what string, got *uint, want uint) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s has no owner, want %d", what, want)
	}
	if *got != want {
		t.Fatalf("%s owner = %d, want %d", what, *got, want)
	}
}

// ownerPlacement is one way of putting a note or a resource into a group, and
// check asserts that a refused placement into B changed nothing.
type ownerPlacement struct {
	name  string
	place func(ctx *MahresourcesContext, f *ownerLockFixture, owner uint) error
	check func(t *testing.T, f *ownerLockFixture)
}

// ownerGroupNotFound is every placement's answer when B is gone from the tree
// the write judges it against, or out of the writer's subtree.
const ownerGroupNotFound = "owner group not found"

// wantRefusedForB fails unless err is a placement's refusal of B as an owner,
// not some other failure (a broken statement, an aborted transaction) that
// also happens to leave the owner unchanged.
func wantRefusedForB(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s placed content in B", what)
	}
	if err.Error() != ownerGroupNotFound {
		t.Fatalf("%s was refused with %q, want %q", what, err, ownerGroupNotFound)
	}
}

func ownerPlacements() []ownerPlacement {
	noteUnchanged := func(t *testing.T, f *ownerLockFixture) { wantOwner(t, "note", f.noteOwner(t), f.a.ID) }
	resourceUnchanged := func(t *testing.T, f *ownerLockFixture) {
		wantOwner(t, "resource", f.resourceOwner(t), f.a.ID)
	}
	return []ownerPlacement{
		{
			name: "note create",
			place: func(ctx *MahresourcesContext, f *ownerLockFixture, owner uint) error {
				_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: "placed note", OwnerId: owner}})
				return err
			},
			check: func(t *testing.T, f *ownerLockFixture) {
				var n int64
				if err := f.ctx.db.Model(&models.Note{}).Where("name = ?", "placed note").Count(&n).Error; err != nil {
					t.Fatalf("count notes: %v", err)
				}
				if n != 0 {
					t.Fatalf("a refused note create left %d notes behind", n)
				}
			},
		},
		{
			name: "note update",
			place: func(ctx *MahresourcesContext, f *ownerLockFixture, owner uint) error {
				_, err := ctx.CreateOrUpdateNote(&query_models.NoteEditor{ID: f.note.ID, NoteCreator: query_models.NoteCreator{Name: f.note.Name, OwnerId: owner}})
				return err
			},
			check: noteUnchanged,
		},
		{
			name: "resource edit",
			place: func(ctx *MahresourcesContext, f *ownerLockFixture, owner uint) error {
				_, err := ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{Name: f.resource.Name, OwnerId: owner}})
				return err
			},
			check: resourceUnchanged,
		},
		{
			name: "note mass edit",
			place: func(ctx *MahresourcesContext, f *ownerLockFixture, owner uint) error {
				_, err := ctx.MassEditNotes(&query_models.MassEditQuery{ID: []uint{f.note.ID}, OwnerOp: "set", OwnerId: owner})
				return err
			},
			check: noteUnchanged,
		},
		{
			name: "resource mass edit",
			place: func(ctx *MahresourcesContext, f *ownerLockFixture, owner uint) error {
				_, err := ctx.MassEditResources(&query_models.MassEditQuery{ID: []uint{f.resource.ID}, OwnerOp: "set", OwnerId: owner})
				return err
			},
			check: resourceUnchanged,
		},
	}
}

// groupRevocation takes B out of the scoped account's subtree.
type groupRevocation struct {
	name   string
	revoke func(txc *MahresourcesContext, f *ownerLockFixture) error
}

func groupRevocations() []groupRevocation {
	return []groupRevocation{
		{"move B out", func(txc *MahresourcesContext, f *ownerLockFixture) error {
			ed := query_models.GroupEditor{}
			ed.ID, ed.Name, ed.OwnerId = f.b.ID, "B", f.out.ID
			_, err := txc.UpdateGroup(&ed)
			return err
		}},
		{"delete B", func(txc *MahresourcesContext, f *ownerLockFixture) error {
			return txc.DeleteGroup(f.b.ID)
		}},
	}
}

// runStaleScopeCannotPlaceContentInARevokedGroup: an account bound while B
// was in its subtree cannot place a note or a resource in B after an admin
// has moved B out or deleted it.
func runStaleScopeCannotPlaceContentInARevokedGroup(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	for _, rev := range groupRevocations() {
		for _, pl := range ownerPlacements() {
			t.Run(rev.name+"/"+pl.name, func(t *testing.T) {
				f := newOwnerLockFixture(t, newCtx(t))
				stale := f.ctx.WithPrincipal(f.p) // bound before the revocation
				if err := f.ctx.WithTransaction(func(txc *MahresourcesContext) error { return rev.revoke(txc, f) }); err != nil {
					t.Fatalf("admin %s: %v", rev.name, err)
				}
				wantRefusedForB(t, "a stale binding's "+pl.name+" after the admin's "+rev.name, pl.place(stale, f, f.b.ID))
				pl.check(t, f)
			})
		}
	}
}

// newOwnerLockSQLiteContext is createTestContextWithPlugins whose workers are
// stopped, and database closed, when the test ends.
func newOwnerLockSQLiteContext(t *testing.T) *MahresourcesContext {
	t.Helper()
	ctx := createTestContextWithPlugins(t, t.TempDir())
	cleanupMahresourcesTestContext(t, ctx)
	return ctx
}

func TestStaleScopeCannotPlaceContentInARevokedGroup(t *testing.T) {
	runStaleScopeCannotPlaceContentInARevokedGroup(t, newOwnerLockSQLiteContext)
}

// runScopedOwnerClearDoesNotRevealHiddenResources: a group-limited account
// that edits a resource with no owner is refused a clear (403) only for a
// resource it can see. One outside its subtree answers exactly as one that
// does not exist does, or the refusal tells it which ids exist elsewhere.
func runScopedOwnerClearDoesNotRevealHiddenResources(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	checkScopedOwnerClearAnswers(t, newOwnerLockFixture(t, newCtx(t)), func(_ string, clear func() error) error { return clear() })
}

// checkScopedOwnerClearAnswers asserts those answers, each clear run through
// run (named for a failure message), and that no owner changed.
func checkScopedOwnerClearAnswers(t *testing.T, f *ownerLockFixture, run func(name string, clear func() error) error) {
	t.Helper()
	outID := f.out.ID
	hidden := &models.Resource{Name: "hidden resource", OwnerId: &outID, ResourceCategoryId: 1}
	if err := f.ctx.db.Create(hidden).Error; err != nil {
		t.Fatalf("create hidden resource: %v", err)
	}
	var maxID uint
	if err := f.ctx.db.Model(&models.Resource{}).Select("MAX(id)").Scan(&maxID).Error; err != nil {
		t.Fatalf("read max resource id: %v", err)
	}
	scoped := f.ctx.WithPrincipal(f.p)
	clear := func(name string, id uint) error {
		return run(name, func() error {
			_, err := scoped.EditResource(&query_models.ResourceEditor{ID: id, ResourceQueryBase: query_models.ResourceQueryBase{Name: "cleared"}})
			return err
		})
	}

	// The positive control: a visible resource's clear is refused as a clear.
	if err := clear("a visible resource's clear", f.resource.ID); !errors.Is(err, ErrScopedOwnerClear) {
		t.Fatalf("clearing a visible resource's owner returned %v, want ErrScopedOwnerClear", err)
	}
	wantOwner(t, "visible resource", f.resourceOwner(t), f.a.ID)
	hiddenErr, missingErr := clear("a hidden resource's clear", hidden.ID), clear("a missing resource's clear", maxID+1000)
	if !errors.Is(missingErr, gorm.ErrRecordNotFound) {
		t.Fatalf("clearing a missing resource's owner returned %v, want not found", missingErr)
	}
	if !errors.Is(hiddenErr, gorm.ErrRecordNotFound) || hiddenErr.Error() != missingErr.Error() {
		t.Fatalf("clearing a hidden resource's owner returned %v; a missing one returned %v", hiddenErr, missingErr)
	}
	var r models.Resource
	if err := f.ctx.db.First(&r, hidden.ID).Error; err != nil {
		t.Fatalf("reload hidden resource: %v", err)
	}
	wantOwner(t, "hidden resource", r.OwnerId, f.out.ID)
}

func TestScopedOwnerClearDoesNotRevealHiddenResources(t *testing.T) {
	runScopedOwnerClearDoesNotRevealHiddenResources(t, newOwnerLockSQLiteContext)
}

// The owner checks answer "owner group not found" only when the group is not
// there. Any other failure of the lookup is returned as itself, so it is not
// reported to the client as a correctable request error. A note save checks
// its owner twice: once up front on the context's handle, and again under the
// tree lock inside the write's transaction. Each check is failed on its own.
func TestOwnerCheckReturnsALookupFailureAsItself(t *testing.T) {
	f := newOwnerLockFixture(t, newOwnerLockSQLiteContext(t))
	injected := errors.New("injected owner lookup failure")
	// failInTx picks the check that fails: a Select("id") read of a group on a
	// transaction handle (the check under the lock), or on one outside any
	// transaction (CreateOrUpdateNote's first check).
	var failInTx bool
	if err := f.ctx.db.Callback().Query().Before("gorm:query").Register("test:fail-owner-check", func(db *gorm.DB) {
		_, inTx := db.Statement.ConnPool.(gorm.TxCommitter)
		if inTx == failInTx && db.Statement.Table == "groups" && len(db.Statement.Selects) == 1 && db.Statement.Selects[0] == "id" {
			_ = db.AddError(injected)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	for _, check := range []struct {
		name       string
		inTx       bool
		placements []string
	}{
		{"the check under the lock", true, []string{"note create", "note update", "resource edit"}},
		{"the first check", false, []string{"note create", "note update"}},
	} {
		failInTx = check.inTx
		ran := 0
		for _, pl := range ownerPlacements() {
			if !slices.Contains(check.placements, pl.name) {
				continue
			}
			ran++
			if err := pl.place(f.ctx, f, f.b.ID); !errors.Is(err, injected) {
				t.Fatalf("%s whose owner lookup failed at %s returned %v, want the lookup's error", pl.name, check.name, err)
			}
			pl.check(t, f)
		}
		if ran != len(check.placements) {
			t.Fatalf("%s: ran %d of the placements %v (renamed? update this test)", check.name, ran, check.placements)
		}
	}
}

// runOwnerIDAboveMaxInt64IsAMissingOwner: an owner id above math.MaxInt64 fits
// a uint but no BIGINT column, so no group can have it. A note or resource save
// naming it answers "owner group not found", as for any other missing group,
// rather than the driver's failure to encode it (Postgres).
func runOwnerIDAboveMaxInt64IsAMissingOwner(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	f := newOwnerLockFixture(t, newCtx(t))
	placements := []string{"note create", "note update", "resource edit"}
	ran := 0
	for _, pl := range ownerPlacements() {
		if !slices.Contains(placements, pl.name) {
			continue
		}
		ran++
		err := pl.place(f.ctx, f, uint(math.MaxInt64)+1)
		if err == nil || err.Error() != ownerGroupNotFound {
			t.Errorf("%s with owner id MaxInt64+1 returned %v, want %q", pl.name, err, ownerGroupNotFound)
		}
		pl.check(t, f)
	}
	if ran != len(placements) {
		t.Fatalf("ran %d of the placements %v (renamed? update this test)", ran, placements)
	}
}

func TestOwnerIDAboveMaxInt64IsAMissingOwner(t *testing.T) {
	runOwnerIDAboveMaxInt64IsAMissingOwner(t, newOwnerLockSQLiteContext)
}

// runUnreadableSubtreeUnderTheLockIsScopeUnavailable: an owner change re-reads
// the account's subtree on its transaction (rescopeTx). When that read fails
// after the request was bound, the write fails as a subtree that could not be
// read, which the HTTP layer answers with the generic 500, never as an error
// whose cause a form redirect would carry.
func runUnreadableSubtreeUnderTheLockIsScopeUnavailable(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	f := newOwnerLockFixture(t, newCtx(t))
	scoped := f.ctx.WithPrincipal(f.p) // bound while S{A, B} was readable
	defer func(old int) { maxSubtreeGroupIDs = old }(maxSubtreeGroupIDs)
	maxSubtreeGroupIDs = 2
	for _, pl := range ownerPlacements() {
		err := pl.place(scoped, f, f.b.ID)
		var marked interface{ ScopeUnavailable() bool }
		if !errors.As(err, &marked) || !marked.ScopeUnavailable() || !errors.Is(err, errSubtreeTooLarge) {
			t.Errorf("%s whose subtree could not be read under the lock returned %v, want a scope-unavailable errSubtreeTooLarge", pl.name, err)
		}
		pl.check(t, f)
	}
}

func TestUnreadableSubtreeUnderTheLockIsScopeUnavailable(t *testing.T) {
	runUnreadableSubtreeUnderTheLockIsScopeUnavailable(t, newOwnerLockSQLiteContext)
}

// The dimension writers read the resource and then write its width and height.
// If the resource is deleted, or moved out of the caller's subtree, between the
// two, the write matches no row. It must answer not found, as the read would
// have, rather than report dimensions it never stored.
func TestDimensionWriteToAMissingOrHiddenResourceReportsNotFound(t *testing.T) {
	f := newOwnerLockFixture(t, newOwnerLockSQLiteContext(t))
	outID := f.out.ID
	hidden := &models.Resource{Name: "hidden resource", OwnerId: &outID, ResourceCategoryId: 1, Width: 7, Height: 5}
	if err := f.ctx.db.Create(hidden).Error; err != nil {
		t.Fatalf("create hidden resource: %v", err)
	}
	var maxID uint
	if err := f.ctx.db.Model(&models.Resource{}).Select("MAX(id)").Scan(&maxID).Error; err != nil {
		t.Fatalf("read max resource id: %v", err)
	}

	// The positive control: a visible resource's write succeeds.
	scoped := f.ctx.WithPrincipal(f.p)
	if err := scoped.writeResourceDimensions(f.resource.ID, 3, 2); err != nil {
		t.Fatalf("writing a visible resource's dimensions failed: %v", err)
	}
	if err := f.ctx.writeResourceDimensions(maxID+1000, 3, 2); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("writing a missing resource's dimensions returned %v, want not found", err)
	}
	if err := scoped.writeResourceDimensions(hidden.ID, 3, 2); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("writing a hidden resource's dimensions returned %v, want not found", err)
	}
	var r models.Resource
	if err := f.ctx.db.First(&r, hidden.ID).Error; err != nil {
		t.Fatalf("reload hidden resource: %v", err)
	}
	if r.Width != 7 || r.Height != 5 {
		t.Fatalf("hidden resource dimensions = %dx%d, want 7x5 unchanged", r.Width, r.Height)
	}
}
