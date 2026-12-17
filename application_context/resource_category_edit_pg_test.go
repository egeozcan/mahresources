//go:build postgres && json1 && fts5

package application_context

import (
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/models"
	"mahresources/models/query_models"
)

// EditResource moving a resource to a category that DeleteResourceCategory is
// deleting at the same time. PostgreSQL migrations create no foreign keys, so
// without the edit's share lock on the category either order can leave
// resource_category_id pointing at a deleted row.

// waitForLockWaiterOr returns once some backend of this database waits on a
// lock, or reports (finished=true) the result of done if that comes first.
func waitForLockWaiterOr(t *testing.T, ctx *MahresourcesContext, done <-chan error) (finished bool, err error) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			return true, err
		default:
		}
		var n int64
		if err := ctx.db.Raw(`SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return false, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the competing writer neither finished nor waited on a lock")
	return false, nil
}

func awaitResult(t *testing.T, done <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		t.Fatalf("%s never returned", what)
		return nil
	}
}

type categoryEditFixture struct {
	ctx      *MahresourcesContext
	doomed   models.ResourceCategory
	resource models.Resource
}

func newCategoryEditFixture(t *testing.T) *categoryEditFixture {
	t.Helper()
	ctx := newMassEditPGContext(t)
	f := &categoryEditFixture{ctx: ctx, doomed: models.ResourceCategory{Name: "doomed"}}
	if err := ctx.db.Create(&f.doomed).Error; err != nil {
		t.Fatal(err)
	}
	f.resource = models.Resource{Name: "moving", ResourceCategoryId: ctx.DefaultResourceCategoryID}
	if err := ctx.db.Create(&f.resource).Error; err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *categoryEditFixture) edit() error {
	_, err := f.ctx.EditResource(&query_models.ResourceEditor{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: "moving", ResourceCategoryId: f.doomed.ID},
		ID:                f.resource.ID,
	})
	return err
}

// assertNoDanglingCategory fails if the resource points at a category row that
// does not exist, and returns the category it does point at.
func (f *categoryEditFixture) assertNoDanglingCategory(t *testing.T) uint {
	t.Helper()
	var stored models.Resource
	if err := f.ctx.db.First(&stored, f.resource.ID).Error; err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := f.ctx.db.Model(&models.ResourceCategory{}).Where("id = ?", stored.ResourceCategoryId).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("resource_category_id = %d points at a category that does not exist", stored.ResourceCategoryId)
	}
	var doomed int64
	if err := f.ctx.db.Model(&models.ResourceCategory{}).Where("id = ?", f.doomed.ID).Count(&doomed).Error; err != nil {
		t.Fatal(err)
	}
	if doomed != 0 {
		t.Fatalf("category %d was not deleted", f.doomed.ID)
	}
	return stored.ResourceCategoryId
}

// The edit holds the category (it is about to write the resource) when the
// delete starts: the delete waits for the edit to commit, then reassigns the
// resource it moved to the default category.
func TestEditResourceCategoryHeldDuringDeleteIsReassigned_Postgres(t *testing.T) {
	f := newCategoryEditFixture(t)

	held := make(chan struct{})
	release := make(chan struct{})
	var fired atomic.Bool
	name := "test:hold-before-resource-update-" + t.Name()
	if err := f.ctx.db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "resources" && fired.CompareAndSwap(false, true) {
			close(held)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.ctx.db.Callback().Update().Remove(name) })
	var released atomic.Bool
	releaseOnce := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	t.Cleanup(releaseOnce)

	editDone := make(chan error, 1)
	go func() { editDone <- f.edit() }()
	select {
	case <-held:
	case err := <-editDone:
		t.Fatalf("the edit returned %v before it wrote the resource", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the edit never reached its resource update")
	}

	deleteDone := make(chan error, 1)
	go func() { deleteDone <- f.ctx.DeleteResourceCategory(f.doomed.ID) }()
	finished, deleteErr := waitForLockWaiterOr(t, f.ctx, deleteDone)
	releaseOnce()

	if editErr := awaitResult(t, editDone, "the edit"); editErr != nil {
		t.Fatalf("EditResource: %v", editErr)
	}
	if !finished {
		deleteErr = awaitResult(t, deleteDone, "the delete")
	}
	if deleteErr != nil {
		t.Fatalf("DeleteResourceCategory: %v", deleteErr)
	}
	if finished {
		t.Error("the delete committed while the edit held its category: it did not wait for the edit")
	}
	if got := f.assertNoDanglingCategory(t); got != f.ctx.DefaultResourceCategoryID {
		t.Errorf("resource_category_id = %d, want the default %d", got, f.ctx.DefaultResourceCategoryID)
	}
}

// The delete holds the category when the edit starts: the edit waits for the
// delete to commit, then finds the category gone and is refused, leaving the
// resource where it was.
func TestEditResourceToCategoryBeingDeletedIsRefused_Postgres(t *testing.T) {
	f := newCategoryEditFixture(t)

	held := make(chan struct{})
	release := make(chan struct{})
	var fired atomic.Bool
	name := "test:hold-after-category-lock-" + t.Name()
	if err := f.ctx.db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Error == nil && tx.Statement.Table == "resource_categories" && rowLockSQL.MatchString(tx.Statement.SQL.String()) && fired.CompareAndSwap(false, true) {
			close(held)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.ctx.db.Callback().Query().Remove(name) })
	var released atomic.Bool
	releaseOnce := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	t.Cleanup(releaseOnce)

	deleteDone := make(chan error, 1)
	go func() { deleteDone <- f.ctx.DeleteResourceCategory(f.doomed.ID) }()
	select {
	case <-held:
	case err := <-deleteDone:
		t.Fatalf("the delete returned %v before it locked the category", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the delete never locked the category")
	}

	editDone := make(chan error, 1)
	go func() { editDone <- f.edit() }()
	finished, editErr := waitForLockWaiterOr(t, f.ctx, editDone)
	releaseOnce()

	if err := awaitResult(t, deleteDone, "the delete"); err != nil {
		t.Fatalf("DeleteResourceCategory: %v", err)
	}
	if !finished {
		editErr = awaitResult(t, editDone, "the edit")
	}
	if finished {
		t.Error("the edit finished while the delete held the category: it did not wait for the delete")
	}
	if editErr == nil || editErr.Error() != "resource category not found" {
		t.Errorf("EditResource: err = %v, want \"resource category not found\"", editErr)
	}
	if got := f.assertNoDanglingCategory(t); got != f.ctx.DefaultResourceCategoryID {
		t.Errorf("resource_category_id = %d, want the default %d it had", got, f.ctx.DefaultResourceCategoryID)
	}
}

func TestEditResourceCategoryIDAboveMaxInt64IsAMissingCategory_Postgres(t *testing.T) {
	runEditResourceCategoryIDAboveMaxInt64IsAMissingCategory(t, newOwnerLockPGContext)
}
