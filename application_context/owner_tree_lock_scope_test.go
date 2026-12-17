package application_context

import (
	"testing"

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
				if err := pl.place(stale, f, f.b.ID); err == nil {
					t.Fatalf("a stale binding placed content in B after the admin's %s", rev.name)
				}
				pl.check(t, f)
			})
		}
	}
}

func TestStaleScopeCannotPlaceContentInARevokedGroup(t *testing.T) {
	runStaleScopeCannotPlaceContentInARevokedGroup(t, func(t *testing.T) *MahresourcesContext {
		return createTestContextWithPlugins(t, t.TempDir())
	})
}
