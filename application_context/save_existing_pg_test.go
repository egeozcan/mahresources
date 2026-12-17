//go:build postgres && json1 && fts5

package application_context

import (
	"context"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/query_models"

	"gorm.io/gorm"
)

func TestUpdateTagDoesNotRecreateADeletedTag_Postgres(t *testing.T) {
	testUpdateTagDoesNotRecreateADeletedTag(t, newMassEditPGContext(t))
}

// A preview and a version deleted and committed by another connection after
// EditResource's final (FOR UPDATE) preload stay deleted under PostgreSQL's
// READ COMMITTED isolation. The edit holds them in the struct it saves, and
// GORM's save used to upsert both back under their old ids. Unlike the
// SQLite test, the delete commits on its own connection while the edit's
// transaction is open, so it is a concurrent writer, not the edit itself.
func TestEditResourceDoesNotRecreateDeletedAssociations_Postgres(t *testing.T) {
	ctx := newMassEditPGContext(t)

	res := models.Resource{Name: "edited", ResourceCategoryId: 1}
	if err := ctx.db.Create(&res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	preview := models.Preview{Data: []byte("jpeg"), Width: 10, Height: 10, ContentType: "image/jpeg", ResourceId: &res.ID}
	if err := ctx.db.Create(&preview).Error; err != nil {
		t.Fatalf("create preview: %v", err)
	}
	// An older version: the resource's CurrentVersionID stays nil, so the row
	// is reached only through the Versions association.
	version := models.ResourceVersion{ResourceID: res.ID, VersionNumber: 1, Hash: "old", FileSize: 1, Location: "/old"}
	if err := ctx.db.Create(&version).Error; err != nil {
		t.Fatalf("create version: %v", err)
	}

	fired := false
	name := "test:commit-delete-before-update-" + t.Name()
	if err := ctx.db.Callback().Update().Before("gorm:update").Register(name, func(db *gorm.DB) {
		// The edit's own save of the row, not the UPDATE the Tags
		// association's Clear runs on a bare resource before it.
		r, ok := db.Statement.Dest.(*models.Resource)
		if fired || db.Statement.Table != "resources" || !ok || r.Name != "renamed" {
			return
		}
		fired = true
		// The pause is after the final preload: the struct being saved still
		// carries the rows about to be deleted.
		if len(r.Previews) != 1 || len(r.Versions) != 1 {
			t.Errorf("the saved resource carries %d previews and %d versions, want the preloaded 1 and 1", len(r.Previews), len(r.Versions))
		}
		if db.Statement.ConnPool == ctx.db.Statement.ConnPool {
			t.Error("the edit is not running in its own transaction")
		}
		// A separate, autocommitted session: the edit holds FOR UPDATE on the
		// resource row only, so this must not wait on it. The timeout turns a
		// wait into a failure instead of a hang.
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		other := ctx.db.Session(&gorm.Session{NewDB: true, Context: c})
		if err := other.Exec("DELETE FROM previews WHERE id = ?", preview.ID).Error; err != nil {
			t.Errorf("delete the preview: %v", err)
		}
		if err := other.Exec("DELETE FROM resource_versions WHERE id = ?", version.ID).Error; err != nil {
			t.Errorf("delete the version: %v", err)
		}
	}); err != nil {
		t.Fatalf("register the callback: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Update().Remove(name) })

	if _, err := ctx.EditResource(&query_models.ResourceEditor{ResourceQueryBase: query_models.ResourceQueryBase{Name: "renamed"}, ID: res.ID}); err != nil {
		t.Fatalf("EditResource: %v", err)
	}
	if !fired {
		t.Fatal("the update never ran")
	}

	var stored models.Resource
	if err := ctx.db.First(&stored, res.ID).Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	if stored.Name != "renamed" {
		t.Errorf("stored name %q, want the edit committed", stored.Name)
	}
	var n int64
	if err := ctx.db.Model(&models.Preview{}).Where("id = ?", preview.ID).Count(&n).Error; err != nil {
		t.Fatalf("count previews: %v", err)
	}
	if n != 0 {
		t.Error("the deleted preview was created again by the resource's save")
	}
	if err := ctx.db.Model(&models.ResourceVersion{}).Where("id = ?", version.ID).Count(&n).Error; err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if n != 0 {
		t.Error("the deleted version was created again by the resource's save")
	}
}
