package application_context

import (
	"testing"

	"mahresources/models"
	"mahresources/plugin_system"
)

// ProbeResourceExistsUnscoped answers only to a binding that can see every
// resource, and errors (never false) for any other, so a "false" always means
// the row is gone.
func TestPluginResourceExistsUnscoped(t *testing.T) {
	ctx := newRoleCapabilityTestContext(t)

	g := &models.Group{Name: "subtree"}
	if err := ctx.db.Create(g).Error; err != nil {
		t.Fatal(err)
	}
	inside := &models.Resource{Name: "in", OwnerId: &g.ID, Hash: "h1"}
	outside := &models.Resource{Name: "out", Hash: "h2"}
	for _, r := range []*models.Resource{inside, outside} {
		if err := ctx.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk := func(name string, role models.Role, scope *uint) *models.User {
		u, err := ctx.CreateUser(&UserInput{Username: name, Password: "password1", Role: role, ScopeGroupId: scope})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	admin := mk("root-ish", models.RoleAdmin, nil)
	// An administrator moved into a subtree is a user with a scope group: the
	// role change is what confines it (an admin account carries no scope).
	demoted := mk("demoted", models.RoleUser, &g.ID)
	guest := mk("guest", models.RoleGuest, &g.ID)
	disabled := mk("off", models.RoleAdmin, nil)
	if err := ctx.db.Model(&models.User{}).Where("id = ?", disabled.ID).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}

	exists := func(actor, id uint) (bool, error) {
		q, _, _ := bindPluginActor(ctx, actor)
		return q.(plugin_system.UnscopedResourceChecker).ProbeResourceExistsUnscoped(id)
	}

	// An unscoped administrator, and no acting account at all, see every row.
	for name, actor := range map[string]uint{"admin": admin.ID, "no actor": 0} {
		for id, want := range map[uint]bool{inside.ID: true, outside.ID: true, 9999: false} {
			if got, err := exists(actor, id); err != nil || got != want {
				t.Errorf("%s, resource %d: got %v, %v; want %v", name, id, got, err, want)
			}
		}
	}
	// Every other binding errors, for a present row and an absent one alike.
	for name, actor := range map[string]uint{"admin moved into a subtree": demoted.ID, "guest": guest.ID, "disabled": disabled.ID, "deleted": 4242} {
		for _, id := range []uint{inside.ID, outside.ID, 9999} {
			if got, err := exists(actor, id); err == nil || got {
				t.Errorf("%s, resource %d: got %v, %v; want an error", name, id, got, err)
			}
		}
	}
}
