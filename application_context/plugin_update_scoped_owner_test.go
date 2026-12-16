package application_context

import (
	"testing"

	"mahresources/models"
)

// mah.db.update_note and update_group are full updates: an omitted owner_id
// clears the owner. A group-limited caller may not clear an owner (#104,
// ErrScopedOwnerClear), so for that caller an omitted owner_id keeps the
// current owner instead of failing every update that does not restate it.
// Unscoped callers keep the full-update behaviour.
func TestPluginFullUpdateKeepsTheOwnerForAScopedCaller(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	root := &models.Group{Name: "plugin-update-root"}
	if err := ctx.db.Create(root).Error; err != nil {
		t.Fatalf("create root: %v", err)
	}
	rootID := root.ID
	child := &models.Group{Name: "plugin-update-child", OwnerId: &rootID}
	if err := ctx.db.Create(child).Error; err != nil {
		t.Fatalf("create child: %v", err)
	}
	note := &models.Note{Name: "plugin-update-note", OwnerId: &rootID}
	if err := ctx.db.Create(note).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}

	scoped := &pluginDBAdapter{ctx: ctx.WithPrincipal(accountPrincipal(t, ctx, "plugin-update-scoped", models.RoleUser, &rootID))}
	if _, err := scoped.UpdateNote(note.ID, map[string]any{"name": "renamed note"}); err != nil {
		t.Fatalf("scoped update_note without owner_id: %v", err)
	}
	if _, err := scoped.UpdateGroup(child.ID, map[string]any{"name": "renamed child"}); err != nil {
		t.Fatalf("scoped update_group without owner_id: %v", err)
	}
	var n models.Note
	if err := ctx.db.First(&n, note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	if n.Name != "renamed note" || n.OwnerId == nil || *n.OwnerId != rootID {
		t.Fatalf("note is %q owned by %v; want the rename and the owner kept", n.Name, n.OwnerId)
	}
	var g models.Group
	if err := ctx.db.First(&g, child.ID).Error; err != nil {
		t.Fatalf("reload group: %v", err)
	}
	if g.Name != "renamed child" || g.OwnerId == nil || *g.OwnerId != rootID {
		t.Fatalf("group is %q owned by %v; want the rename and the owner kept", g.Name, g.OwnerId)
	}

	unscoped := &pluginDBAdapter{ctx: ctx}
	if _, err := unscoped.UpdateNote(note.ID, map[string]any{"name": "cleared note"}); err != nil {
		t.Fatalf("unscoped update_note: %v", err)
	}
	if err := ctx.db.First(&n, note.ID).Error; err != nil {
		t.Fatalf("reload note: %v", err)
	}
	if n.OwnerId != nil {
		t.Fatalf("an unscoped full update without owner_id kept owner %d; it clears the owner", *n.OwnerId)
	}
}
