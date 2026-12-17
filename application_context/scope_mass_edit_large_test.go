package application_context

import (
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// runMassEditReplacePastTheBindCeiling is #112 on the mass edit: a link
// replace binds the caller's allow-list in its purge statement, and the
// parse-time budget subtracts it, so a subtree past the bind ceiling refused
// the edit or failed it at apply time. It must replace the links and spare
// the hidden ones.
func runMassEditReplacePastTheBindCeiling(t *testing.T, ctx *MahresourcesContext, children int) {
	t.Helper()
	f := buildLargeScopeFixture(t, ctx, children)

	// The note links to the root (visible) and to OUTSIDE (hidden), and the
	// resource to the inside and outside notes. Replacing each with the
	// inside child (and the inside note) must drop the visible link and
	// keep the hidden one.
	if err := ctx.db.Model(&f.inNote).Association("Groups").Append(&f.root, &f.outside); err != nil {
		t.Fatalf("link note groups: %v", err)
	}
	if err := ctx.db.Model(&f.inResource).Association("Notes").Append(&f.outNote); err != nil {
		t.Fatalf("link resource notes: %v", err)
	}

	if _, err := f.scoped.MassEditNotes(&query_models.MassEditQuery{
		ID: []uint{f.inNote.ID}, GroupsOp: "replace", GroupIds: []uint{f.inChild.ID},
	}); err != nil {
		t.Fatalf("scoped note groups replace: %v", err)
	}
	var groupIDs []uint
	if err := ctx.db.Table("groups_related_notes").Where("note_id = ?", f.inNote.ID).Order("group_id").Pluck("group_id", &groupIDs).Error; err != nil {
		t.Fatalf("read note groups: %v", err)
	}
	if want := []uint{f.outside.ID, f.inChild.ID}; len(groupIDs) != 2 || !(groupIDs[0] == f.outside.ID || groupIDs[1] == f.outside.ID) || !(groupIDs[0] == f.inChild.ID || groupIDs[1] == f.inChild.ID) {
		t.Fatalf("note groups after replace = %v, want %v", groupIDs, want)
	}

	if _, err := f.scoped.MassEditResources(&query_models.MassEditQuery{
		ID: []uint{f.inResource.ID}, NotesOp: "replace", NoteIds: []uint{f.inNote.ID},
	}); err != nil {
		t.Fatalf("scoped resource notes replace: %v", err)
	}
	var res models.Resource
	if err := ctx.db.Preload("Notes").First(&res, f.inResource.ID).Error; err != nil {
		t.Fatalf("read resource notes: %v", err)
	}
	if len(res.Notes) != 2 {
		t.Fatalf("resource has %d notes after replace, want the inside note and the hidden outside one", len(res.Notes))
	}
}

func TestMassEditReplacePastTheBindCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("inserts more groups than SQLite can bind")
	}
	runMassEditReplacePastTheBindCeiling(t, createTestContextWithPlugins(t, ""), sqliteMaxVariables+500)
}
