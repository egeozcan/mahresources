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
