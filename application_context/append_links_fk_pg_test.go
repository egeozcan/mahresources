//go:build postgres && json1 && fts5

package application_context

import (
	"errors"
	"testing"

	"mahresources/models"
)

// The app migrates Postgres without join-table foreign keys, but a database
// can carry them (added by hand or by an external migration). There a link to
// a target deleted after it was validated fails the join insert's foreign key,
// and appendLinks must report ErrLinkTargetGone, a request-level answer, not a
// raw driver error that maps to 500.
func TestAppendLinksReportsADeletedTargetAsGone_Postgres(t *testing.T) {
	ctx, _ := newMassEditPGContextWithDSN(t)
	if err := ctx.db.Exec(`ALTER TABLE groups_related_resources
		ADD CONSTRAINT test_grr_group_fk FOREIGN KEY (group_id) REFERENCES groups(id) ON DELETE CASCADE`).Error; err != nil {
		t.Fatalf("add the join foreign key: %v", err)
	}
	res := &models.Resource{Name: "append-gone-resource"}
	if err := ctx.db.Create(res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	gone := &models.Group{Name: "append-gone-group"}
	if err := ctx.db.Create(gone).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	if err := ctx.db.Delete(&models.Group{}, gone.ID).Error; err != nil {
		t.Fatalf("delete group: %v", err)
	}
	add := []models.Group{{ID: gone.ID}}
	err := appendLinks(ctx.db, &models.Resource{ID: res.ID}, "Groups", &add)
	if !errors.Is(err, ErrLinkTargetGone) {
		t.Fatalf("appendLinks to a deleted group returned %v, want ErrLinkTargetGone", err)
	}
}
