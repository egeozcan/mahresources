package api_tests

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"mahresources/models"
)

// R6-2: POST /v1/resource/edit reads the resource first and copies the fields
// the request left out into the editor, so a rename does not clear them. It
// copied the resource category too, and EditResource then took the copied id
// as one the caller asked for. When the resource's category changed between
// that read and the edit, a rename that never named a category either failed
// with 404 for the category it was read with (that category deleted, the
// resource reassigned to the default) or silently put that category back (the
// resource moved to another one). A request that leaves the category out now
// keeps whatever category the resource has when the edit locks it; one that
// names a category still gets that one, or a 404 when it is gone.
//
// Each case runs the request through the server's router with the real
// application context, and makes the competing change from a GORM callback
// that fires once the handler's preliminary read has finished, before
// EditResource opens its transaction.

type keepCategoryFixture struct {
	tc       *TestContext
	a, b     models.ResourceCategory
	resource models.Resource
}

func newKeepCategoryFixture(t *testing.T) *keepCategoryFixture {
	t.Helper()
	f := &keepCategoryFixture{tc: SetupTestEnv(t), a: models.ResourceCategory{Name: "A"}, b: models.ResourceCategory{Name: "B"}}
	require.NoError(t, f.tc.DB.Create(&f.a).Error)
	require.NoError(t, f.tc.DB.Create(&f.b).Error)
	f.resource = models.Resource{Name: "keeper", Description: "kept", ResourceCategoryId: f.a.ID}
	require.NoError(t, f.tc.DB.Create(&f.resource).Error)
	require.NotEqual(t, f.tc.AppCtx.DefaultResourceCategoryID, f.a.ID)
	return f
}

// afterPreliminaryRead runs change once, right after the next read of the
// resource with its associations preloaded outside a transaction: the edit
// handler's GetResource. Nothing else in the request reads a resource that way
// before EditResource's transaction. Each fixture has a database of its own,
// so the callback is left registered.
func (f *keepCategoryFixture) afterPreliminaryRead(t *testing.T, change func() error) *atomic.Bool {
	t.Helper()
	var fired atomic.Bool
	name := "test:after-preliminary-resource-read-" + t.Name()
	require.NoError(t, f.tc.DB.Callback().Query().After("gorm:after_query").Register(name, func(tx *gorm.DB) {
		if tx.Error != nil || tx.Statement.Table != "resources" || len(tx.Statement.Preloads) == 0 {
			return
		}
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx {
			return
		}
		if fired.CompareAndSwap(false, true) {
			if err := change(); err != nil {
				t.Errorf("the competing change: %v", err)
			}
		}
	}))
	return &fired
}

func (f *keepCategoryFixture) stored(t *testing.T) models.Resource {
	t.Helper()
	var r models.Resource
	require.NoError(t, f.tc.DB.First(&r, f.resource.ID).Error)
	return r
}

func TestResourceEditHandlerKeepsTheCategoryTheEditLocks(t *testing.T) {
	type interleaving struct {
		name   string
		change func(f *keepCategoryFixture) error
	}
	deleteA := interleaving{"category A deleted", func(f *keepCategoryFixture) error {
		return f.tc.AppCtx.DeleteResourceCategory(f.a.ID)
	}}
	moveToB := interleaving{"resource moved to B", func(f *keepCategoryFixture) error {
		return f.tc.DB.Model(&models.Resource{}).Where("id = ?", f.resource.ID).Update("resource_category_id", f.b.ID).Error
	}}
	send := map[string]func(f *keepCategoryFixture, fields map[string]any) int{
		"form": func(f *keepCategoryFixture, fields map[string]any) int {
			form := url.Values{}
			for k, v := range fields {
				form.Set(k, fmt.Sprint(v))
			}
			return f.tc.MakeFormRequest(http.MethodPost, "/v1/resource/edit", form).Code
		},
		"json": func(f *keepCategoryFixture, fields map[string]any) int {
			return f.tc.MakeRequest(http.MethodPost, "/v1/resource/edit", fields).Code
		},
	}

	for encoding, do := range send {
		t.Run(encoding, func(t *testing.T) {
			t.Run("category left out, "+deleteA.name, func(t *testing.T) {
				f := newKeepCategoryFixture(t)
				fired := f.afterPreliminaryRead(t, func() error { return deleteA.change(f) })
				code := do(f, map[string]any{"ID": f.resource.ID, "Name": "renamed"})
				require.True(t, fired.Load(), "the competing change never ran")
				require.Equal(t, http.StatusOK, code, "a rename that named no category was refused for the category it was read with")
				got := f.stored(t)
				require.Equal(t, "renamed", got.Name)
				require.Equal(t, "kept", got.Description)
				require.Equal(t, f.tc.AppCtx.DefaultResourceCategoryID, got.ResourceCategoryId, "the resource is not in the default category its category's delete moved it to")
			})

			t.Run("category left out, "+moveToB.name, func(t *testing.T) {
				f := newKeepCategoryFixture(t)
				fired := f.afterPreliminaryRead(t, func() error { return moveToB.change(f) })
				code := do(f, map[string]any{"ID": f.resource.ID, "Name": "renamed"})
				require.True(t, fired.Load(), "the competing change never ran")
				require.Equal(t, http.StatusOK, code)
				got := f.stored(t)
				require.Equal(t, "renamed", got.Name)
				require.Equal(t, f.b.ID, got.ResourceCategoryId, "a rename that named no category put back the category it was read with")
			})

			t.Run("category A named, "+deleteA.name, func(t *testing.T) {
				f := newKeepCategoryFixture(t)
				fired := f.afterPreliminaryRead(t, func() error { return deleteA.change(f) })
				code := do(f, map[string]any{"ID": f.resource.ID, "Name": "renamed", "ResourceCategoryId": f.a.ID})
				require.True(t, fired.Load(), "the competing change never ran")
				require.Equal(t, http.StatusNotFound, code, "an edit to a deleted category was not refused")
				got := f.stored(t)
				require.Equal(t, "keeper", got.Name, "the refused edit renamed the resource")
				require.Equal(t, f.tc.AppCtx.DefaultResourceCategoryID, got.ResourceCategoryId)
			})

			t.Run("category A named, "+moveToB.name, func(t *testing.T) {
				f := newKeepCategoryFixture(t)
				fired := f.afterPreliminaryRead(t, func() error { return moveToB.change(f) })
				code := do(f, map[string]any{"ID": f.resource.ID, "Name": "renamed", "ResourceCategoryId": f.a.ID})
				require.True(t, fired.Load(), "the competing change never ran")
				require.Equal(t, http.StatusOK, code)
				got := f.stored(t)
				require.Equal(t, "renamed", got.Name)
				require.Equal(t, f.a.ID, got.ResourceCategoryId, "the category the edit named was not written")
			})
		})
	}
}

// failPreliminaryRead makes the next read of the resource with its
// associations preloaded outside a transaction (the edit handler's
// GetResource, see afterPreliminaryRead) fail once, before it reaches the
// database. The edit that follows runs normally.
func (f *keepCategoryFixture) failPreliminaryRead(t *testing.T) *atomic.Bool {
	t.Helper()
	var fired atomic.Bool
	name := "test:fail-preliminary-resource-read-" + t.Name()
	require.NoError(t, f.tc.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Error != nil || tx.Statement.Table != "resources" || len(tx.Statement.Preloads) == 0 {
			return
		}
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx {
			return
		}
		if fired.CompareAndSwap(false, true) {
			_ = tx.AddError(errors.New("injected: the preliminary read failed"))
		}
	}))
	return &fired
}

// R7-3: the handler marked a request that left the category out as keeping it
// only when its preliminary read succeeded. When that read failed (a transient
// error) and the edit then succeeded, the editor carried no category and no
// keep flag, and the rename moved the resource to the default category.
func TestResourceEditHandlerKeepsTheCategoryWhenThePreliminaryReadFails(t *testing.T) {
	send := map[string]func(f *keepCategoryFixture, fields map[string]any) int{
		"form": func(f *keepCategoryFixture, fields map[string]any) int {
			form := url.Values{}
			for k, v := range fields {
				form.Set(k, fmt.Sprint(v))
			}
			return f.tc.MakeFormRequest(http.MethodPost, "/v1/resource/edit", form).Code
		},
		"json": func(f *keepCategoryFixture, fields map[string]any) int {
			return f.tc.MakeRequest(http.MethodPost, "/v1/resource/edit", fields).Code
		},
	}
	for encoding, do := range send {
		t.Run(encoding, func(t *testing.T) {
			f := newKeepCategoryFixture(t)
			fired := f.failPreliminaryRead(t)
			code := do(f, map[string]any{"ID": f.resource.ID, "Name": "renamed"})
			require.True(t, fired.Load(), "the preliminary read never failed")
			require.Equal(t, http.StatusOK, code)
			got := f.stored(t)
			require.Equal(t, "renamed", got.Name, "the edit did not run")
			require.Equal(t, f.a.ID, got.ResourceCategoryId, "a rename that named no category moved the resource out of its category")
		})
	}
}
