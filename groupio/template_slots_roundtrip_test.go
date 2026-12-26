package groupio

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"mahresources/archive"
	"mahresources/models"
)

// TestExportImportPreservesEveryTemplateSlot gives every tracked Custom* field
// of every carrier its own value and moves it through an archive, so a slot
// that is left out or read from another field or carrier fails.
func TestExportImportPreservesEveryTemplateSlot(t *testing.T) {
	src := newRevisionImportCtx(t, "every_slot_src")
	snapshot := func(kind string) models.TemplateSnapshot {
		snap := models.TemplateSnapshot{}
		for _, f := range models.TemplateFields(kind) {
			if strings.HasPrefix(f.Name, "Custom") {
				snap[f.Name] = kind + " " + f.Name
			}
		}
		return snap
	}
	category := models.Category{Name: "Slot groups"}
	noteType := models.NoteType{Name: "Slot notes"}
	resourceCategory := models.ResourceCategory{Name: "Slot resources"}
	carriers := map[string]any{
		models.TemplateCarrierCategory:         &category,
		models.TemplateCarrierNoteType:         &noteType,
		models.TemplateCarrierResourceCategory: &resourceCategory,
	}
	for kind, carrier := range carriers {
		models.ApplyTemplateSnapshot(kind, carrier, snapshot(kind))
		require.NoError(t, src.db.Create(carrier).Error)
	}
	root := mustCreateGroup(t, src, "Slot root", nil)
	require.NoError(t, src.db.Model(root).Update("category_id", category.ID).Error)
	note := mustCreateNote(t, src, "Slot note", &root.ID)
	require.NoError(t, src.db.Model(note).Update("note_type_id", noteType.ID).Error)
	resource := mustCreateResource(t, src, "Slot resource", &root.ID, []byte("every slot fixture"))
	require.NoError(t, src.db.Model(resource).Update("resource_category_id", resourceCategory.ID).Error)

	var buf bytes.Buffer
	require.NoError(t, src.StreamExport(context.Background(), &ExportRequest{
		RootGroupIDs: []uint{root.ID},
		Scope:        archive.ExportScope{Subtree: true, OwnedNotes: true, OwnedResources: true},
		Fidelity:     archive.ExportFidelity{ResourceBlobs: true},
		SchemaDefs:   archive.ExportSchemaDefs{CategoriesAndTypes: true},
	}, &buf, nil))
	dst := newRevisionImportCtx(t, "every_slot_dst")
	require.NoError(t, dst.fs.MkdirAll("_imports", 0755))
	require.NoError(t, afero.WriteFile(dst.fs, "_imports/slots.tar", buf.Bytes(), 0644))
	plan, err := dst.ParseImport(context.Background(), "slots", "_imports/slots.tar")
	require.NoError(t, err)
	decisions := buildDefaultDecisions(plan)
	decisions.GUIDCollisionPolicy = "merge"
	_, err = dst.ApplyImport(context.Background(), "slots", importPlanPath("slots"), decisions, noopSinkAltFS{})
	require.NoError(t, err)

	for kind, saved := range map[string]any{
		models.TemplateCarrierCategory:         &models.Category{},
		models.TemplateCarrierNoteType:         &models.NoteType{},
		models.TemplateCarrierResourceCategory: &models.ResourceCategory{},
	} {
		require.NoError(t, dst.db.Where("name LIKE ?", "Slot %").First(saved).Error)
		got := models.NewTemplateSnapshot(kind, saved)
		for name, value := range snapshot(kind) {
			require.Equal(t, value, got[name], "%s %s", kind, name)
		}
	}
}
