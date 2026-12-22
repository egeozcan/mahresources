//go:build postgres && json1 && fts5

package application_context

import (
	"fmt"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/shortcodes"
)

// Postgres parity for gallery_template_context_test.go.

func TestGalleryImagesForTemplateListing_Postgres(t *testing.T) {
	runGalleryImagesForTemplateListing(t, newMassEditPGContext(t))
}

func TestGalleryImagesForTemplateScope_Postgres(t *testing.T) {
	runGalleryImagesForTemplateScope(t, newMassEditPGContext(t))
}

func TestGalleryImagesForTemplateTotalIsCapped_Postgres(t *testing.T) {
	runGalleryImagesForTemplateTotalIsCapped(t, newMassEditPGContext(t))
}

func TestGalleryImagesForTemplateLargeAllowList_Postgres(t *testing.T) {
	runGalleryImagesForTemplateLargeAllowList(t, newMassEditPGContext(t), 70000)
}

func TestGalleryImagesForTemplateUseIndexes_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)
	if err := models.EnsureSupplementalIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	if err := models.EnsureResourceListIndexes(ctx.db); err != nil {
		t.Fatal(err)
	}
	w := newGalleryWorld(t, ctx)
	// One small gallery beside many files of another group, in rows as wide as
	// real ones, so that a scan of either table is clearly the worse plan.
	for _, sql := range []string{
		fmt.Sprintf(`INSERT INTO resources (name, description, content_type, owner_id, resource_category_id, created_at)
			SELECT 'bulk-' || i, repeat('x', 1000), 'image/png', CASE WHEN i <= 200 THEN %d ELSE %d END, %d, now() - i * interval '1 minute'
			FROM generate_series(1, 30000) i`, w.gIn.ID, w.gOut.ID, w.resCat.ID),
		fmt.Sprintf(`INSERT INTO groups_related_resources (group_id, resource_id)
			SELECT CASE WHEN id %% 100 = 0 THEN %d ELSE %d END, id FROM resources WHERE name LIKE 'bulk-%%'`, w.gIn.ID, w.gOut.ID),
		fmt.Sprintf(`INSERT INTO resource_notes (note_id, resource_id)
			SELECT CASE WHEN id %% 100 = 0 THEN %d ELSE %d END, id FROM resources WHERE name LIKE 'bulk-%%'`, w.note.ID, w.nOut.ID),
		`ANALYZE`,
	} {
		if err := ctx.db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for typ, id := range map[string]uint{"group": w.gIn.ID, "note": w.note.ID} {
		for _, scope := range []*scopeFilter{nil, {allowed: []uint{w.root.ID, w.gIn.ID}}} {
			sql, args := galleryQuery(ctx.db, shortcodes.GalleryRequest{EntityType: typ, EntityID: id}, 12, scope)
			var lines []string
			if err := ctx.db.Raw("EXPLAIN "+sql, args...).Scan(&lines).Error; err != nil {
				t.Fatal(err)
			}
			plan := strings.Join(lines, "\n")
			for _, bad := range []string{"Seq Scan on resources", "Seq Scan on groups_related_resources", "Seq Scan on resource_notes"} {
				if strings.Contains(plan, bad) {
					t.Errorf("%s (scoped=%v) has %q:\n%s", typ, scope != nil, bad, plan)
				}
			}
			if typ == "group" && !strings.Contains(plan, "idx_resources_owner_created") {
				t.Errorf("owned images (scoped=%v) are not read by owner and date:\n%s", scope != nil, plan)
			}
		}
	}

	// With many links, reading all resources newest first until enough of them
	// are linked looks cheap to the planner. It is not when the links are old.
	sql, args := galleryQuery(ctx.db, shortcodes.GalleryRequest{EntityType: "note", EntityID: w.nOut.ID}, 12, nil)
	var lines []string
	if err := ctx.db.Raw("EXPLAIN "+sql, args...).Scan(&lines).Error; err != nil {
		t.Fatal(err)
	}
	if plan := strings.Join(lines, "\n"); strings.Contains(plan, "using idx_resources_created_at") {
		t.Errorf("a note with many links walks every resource by date:\n%s", plan)
	}
}
