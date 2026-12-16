package application_context

import (
	"testing"

	"mahresources/auth"
	"mahresources/models"
)

// A scope group id of 0 names no group. The ORM filter resolves an empty
// subtree for it; principalForcedScope must report deny so MRQL, which reads a
// zero scope as unconfined, agrees (#142).
func TestPrincipalForcedScopeZeroIsDeny(t *testing.T) {
	zero, seven := uint(0), uint(7)
	cases := []struct {
		name         string
		p            *auth.Principal
		scope        uint
		forced, deny bool
	}{
		{"zero scope user", &auth.Principal{UserID: 2, Role: models.RoleUser, ScopeGroupID: &zero}, 0, false, true},
		{"zero scope guest", &auth.Principal{UserID: 2, Role: models.RoleGuest, ScopeGroupID: &zero}, 0, false, true},
		{"scoped user", &auth.Principal{UserID: 2, Role: models.RoleUser, ScopeGroupID: &seven}, 7, true, false},
		{"unscoped user", &auth.Principal{UserID: 2, Role: models.RoleUser}, 0, false, false},
		{"guest without scope", &auth.Principal{UserID: 2, Role: models.RoleGuest}, 0, false, true},
	}
	for _, c := range cases {
		ctx := &MahresourcesContext{principal: c.p}
		scope, forced, deny := ctx.principalForcedScope()
		if scope != c.scope || forced != c.forced || deny != c.deny {
			t.Fatalf("%s: got (%d, %v, %v), want (%d, %v, %v)", c.name, scope, forced, deny, c.scope, c.forced, c.deny)
		}
	}
}

// A restored or hand-edited database can hold a real group with id 0. A
// principal carrying a zero scope must still see nothing through the ORM
// filter: the subtree is never resolved from that row (#142, review R3-3).
func TestZeroScopeSeesNothingEvenWithAGroupZeroRow(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	if err := ctx.db.Exec("INSERT INTO groups (id, name, created_at, updated_at) VALUES (0, 'group zero', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatalf("insert group 0: %v", err)
	}
	if err := ctx.db.Exec("INSERT INTO groups (name, owner_id, created_at, updated_at) VALUES ('child of zero', 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)").Error; err != nil {
		t.Fatalf("insert child: %v", err)
	}
	zero := uint(0)
	for _, role := range []models.Role{models.RoleUser, models.RoleGuest} {
		scoped := ctx.WithPrincipal(&auth.Principal{UserID: 9, Role: role, ScopeGroupID: &zero})
		var n int64
		if err := scoped.db.Model(&models.Group{}).Count(&n).Error; err != nil {
			t.Fatalf("%s: count: %v", role, err)
		}
		if n != 0 {
			t.Fatalf("%s with scope 0 sees %d groups, want 0", role, n)
		}
	}
}
