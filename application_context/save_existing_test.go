package application_context

import (
	"errors"
	"math"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"

	"gorm.io/gorm"
)

// deleteBeforeNextUpdate deletes the row of table with id through another
// statement just before the next UPDATE of that table runs: a delete that
// committed after a writer read the row and before it wrote it back.
func deleteBeforeNextUpdate(t *testing.T, ctx *MahresourcesContext, table string, id uint) (fired *bool) {
	t.Helper()
	fired = new(bool)
	name := "test:delete-before-update-" + t.Name()
	if err := ctx.db.Callback().Update().Before("gorm:update").Register(name, func(db *gorm.DB) {
		if *fired || db.Statement.Table != table {
			return
		}
		*fired = true
		if err := ctx.db.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM "+table+" WHERE id = ?", id).Error; err != nil {
			t.Errorf("delete %s %d: %v", table, id, err)
		}
	}); err != nil {
		t.Fatalf("register the callback: %v", err)
	}
	t.Cleanup(func() { _ = ctx.db.Callback().Update().Remove(name) })
	return fired
}

// saveExisting writes a row the way Save's update does, and reports a row
// that is gone as gorm.ErrRecordNotFound instead of inserting it again.
func TestSaveExisting(t *testing.T) {
	ctx := createTestContext(t)
	tag := models.Tag{Name: "save-existing", Description: "before"}
	if err := ctx.db.Create(&tag).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	tag.Description = "after"
	if err := saveExisting(ctx.db, &tag); err != nil {
		t.Fatalf("saveExisting: %v", err)
	}
	var stored models.Tag
	if err := ctx.db.First(&stored, tag.ID).Error; err != nil || stored.Description != "after" {
		t.Fatalf("stored %+v (%v), want the new description", stored, err)
	}

	// Omit still applies.
	tag.Name, tag.Description = "renamed", "omitted"
	if err := saveExisting(ctx.db.Omit("Description"), &tag); err != nil {
		t.Fatalf("saveExisting with Omit: %v", err)
	}
	if err := ctx.db.First(&stored, tag.ID).Error; err != nil || stored.Name != "renamed" || stored.Description != "after" {
		t.Fatalf("stored %+v (%v), want the name written and the description left", stored, err)
	}

	if err := ctx.db.Delete(&models.Tag{}, tag.ID).Error; err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := saveExisting(ctx.db, &tag); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("saveExisting on a deleted row: %v, want gorm.ErrRecordNotFound", err)
	}
	var n int64
	ctx.db.Model(&models.Tag{}).Where("id = ?", tag.ID).Count(&n)
	if n != 0 {
		t.Fatal("the deleted row was inserted again")
	}

	if err := saveExisting(ctx.db, &models.Tag{Name: "no key"}); !errors.Is(err, errSaveExistingZeroKey) {
		t.Fatalf("saveExisting without a key: %v, want errSaveExistingZeroKey", err)
	}
}

// testUpdateTagDoesNotRecreateADeletedTag: a tag deleted after UpdateTag read
// it and before it wrote it back stays deleted, and the update reports it as
// not found. GORM's Save inserted it again under its old id.
func testUpdateTagDoesNotRecreateADeletedTag(t *testing.T, ctx *MahresourcesContext) {
	tag := models.Tag{Name: "deleted-under-update"}
	if err := ctx.db.Create(&tag).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	fired := deleteBeforeNextUpdate(t, ctx, "tags", tag.ID)

	_, err := ctx.UpdateTag(&query_models.TagCreator{ID: tag.ID, Name: "renamed"})
	if !*fired {
		t.Fatal("the update never ran")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("UpdateTag: %v, want gorm.ErrRecordNotFound", err)
	}
	var n int64
	if err := ctx.db.Model(&models.Tag{}).Where("id = ?", tag.ID).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Error("the deleted tag was created again")
	}
}

func TestUpdateTagDoesNotRecreateADeletedTag(t *testing.T) {
	testUpdateTagDoesNotRecreateADeletedTag(t, createTestContext(t))
}

// testEditResourceDoesNotRecreateADeletedPreview: EditResource preloads every
// association, previews and versions included, and its save used to upsert
// them all back. A preview deleted after the preload (a thumbnail regenerated
// meanwhile) came back under its old id. The delete runs through the edit's
// own statement handle just before its first UPDATE of resources, which comes
// after the preload: on SQLite nothing else can write then, and on Postgres it
// is where a concurrent delete lands (TestEditResourceDoesNotRecreateDeletedAssociations_Postgres
// commits one from another connection).
func testEditResourceDoesNotRecreateADeletedPreview(t *testing.T, ctx *MahresourcesContext) {
	res := models.Resource{Name: "edited", ResourceCategoryId: 1}
	if err := ctx.db.Create(&res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	preview := models.Preview{Data: []byte("jpeg"), Width: 10, Height: 10, ContentType: "image/jpeg", ResourceId: &res.ID}
	if err := ctx.db.Create(&preview).Error; err != nil {
		t.Fatalf("create preview: %v", err)
	}
	fired := false
	name := "test:delete-preview-before-update-" + t.Name()
	if err := ctx.db.Callback().Update().Before("gorm:update").Register(name, func(db *gorm.DB) {
		if fired || db.Statement.Table != "resources" {
			return
		}
		fired = true
		if _, err := db.Statement.ConnPool.ExecContext(db.Statement.Context, db.Dialector.Explain("DELETE FROM previews WHERE id = ?", preview.ID)); err != nil {
			t.Errorf("delete the preview: %v", err)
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
	var n int64
	if err := ctx.db.Model(&models.Preview{}).Where("id = ?", preview.ID).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Error("the deleted preview was created again by the resource's save")
	}
}

func TestEditResourceDoesNotRecreateADeletedPreview(t *testing.T) {
	testEditResourceDoesNotRecreateADeletedPreview(t, createTestContext(t))
}

// EditResource preloads the resource's category, and its save used to write
// the preloaded category back over the one the edit chose: GORM's save of a
// belongs-to association sets the foreign key from the associated row. A
// resource's category could not be changed by an edit at all.
func TestEditResourceChangesTheResourceCategory(t *testing.T) {
	ctx := createTestContext(t)
	second := models.ResourceCategory{Name: "second"}
	if err := ctx.db.Create(&second).Error; err != nil {
		t.Fatalf("create category: %v", err)
	}
	res := models.Resource{Name: "categorised", ResourceCategoryId: 1}
	if err := ctx.db.Create(&res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}
	if second.ID == res.ResourceCategoryId {
		t.Fatalf("the new category has the resource's id %d", second.ID)
	}

	out, err := ctx.EditResource(&query_models.ResourceEditor{ResourceQueryBase: query_models.ResourceQueryBase{Name: "categorised", ResourceCategoryId: second.ID}, ID: res.ID})
	if err != nil {
		t.Fatalf("EditResource: %v", err)
	}
	var stored models.Resource
	if err := ctx.db.First(&stored, res.ID).Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	if stored.ResourceCategoryId != second.ID || out.ResourceCategoryId != second.ID {
		t.Errorf("category stored %d, returned %d, want %d", stored.ResourceCategoryId, out.ResourceCategoryId, second.ID)
	}
	// The handler serializes the returned resource, so its category is the
	// one it was moved to, not the one preloaded before the edit.
	if out.ResourceCategory == nil {
		t.Fatal("returned resource has no ResourceCategory")
	}
	if out.ResourceCategory.ID != second.ID || out.ResourceCategory.Name != "second" {
		t.Errorf("returned ResourceCategory = {%d %q}, want {%d %q}", out.ResourceCategory.ID, out.ResourceCategory.Name, second.ID, "second")
	}
}

// An edit to a resource category that does not exist is refused (with a
// message the HTTP layer maps to 404) and changes nothing: PostgreSQL
// migrations create no foreign keys, so nothing else stops the write.
func TestEditResourceRefusesAMissingResourceCategory(t *testing.T) {
	ctx := createTestContext(t)
	res := models.Resource{Name: "categorised", Description: "before", ResourceCategoryId: 1}
	if err := ctx.db.Create(&res).Error; err != nil {
		t.Fatalf("create resource: %v", err)
	}

	const missing = 232323
	_, err := ctx.EditResource(&query_models.ResourceEditor{ResourceQueryBase: query_models.ResourceQueryBase{Name: "renamed", Description: "after", ResourceCategoryId: missing}, ID: res.ID})
	if err == nil || err.Error() != "resource category not found" {
		t.Fatalf("EditResource to category %d: err = %v, want \"resource category not found\"", missing, err)
	}
	var stored models.Resource
	if err := ctx.db.First(&stored, res.ID).Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	if stored.ResourceCategoryId != 1 || stored.Name != "categorised" || stored.Description != "before" {
		t.Errorf("refused edit wrote the resource: category %d, name %q, description %q", stored.ResourceCategoryId, stored.Name, stored.Description)
	}
}

// runEditResourceCategoryIDAboveMaxInt64IsAMissingCategory (R6-3): a
// resource category id no row can have (above MaxInt64, the largest id a
// database column holds) is refused as a missing category, which the HTTP
// layer answers with 404, and changes nothing. PostgreSQL's driver refused to
// encode the id, a 500.
func runEditResourceCategoryIDAboveMaxInt64IsAMissingCategory(t *testing.T, newCtx func(t *testing.T) *MahresourcesContext) {
	f := newOwnerLockFixture(t, newCtx(t))
	for _, id := range []uint{uint(math.MaxInt64) + 1, uint(math.MaxUint64)} {
		_, err := f.ctx.EditResource(&query_models.ResourceEditor{ID: f.resource.ID, ResourceQueryBase: query_models.ResourceQueryBase{
			Name: "renamed", Description: "after", OwnerId: f.a.ID, ResourceCategoryId: id}})
		if err == nil || err.Error() != "resource category not found" {
			t.Errorf("EditResource to category %d: err = %v, want \"resource category not found\"", id, err)
		}
		var stored models.Resource
		if err := f.ctx.db.First(&stored, f.resource.ID).Error; err != nil {
			t.Fatalf("read back: %v", err)
		}
		if stored.ResourceCategoryId != f.resource.ResourceCategoryId || stored.Name != f.resource.Name || stored.Description != f.resource.Description {
			t.Errorf("refused edit to category %d wrote the resource: category %d, name %q, description %q", id, stored.ResourceCategoryId, stored.Name, stored.Description)
		}
	}
}

func TestEditResourceCategoryIDAboveMaxInt64IsAMissingCategory(t *testing.T) {
	runEditResourceCategoryIDAboveMaxInt64IsAMissingCategory(t, newOwnerLockSQLiteContext)
}
