//go:build postgres && json1 && fts5

package application_context

import (
	"fmt"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/query_models"
)

// A before_group_delete hook that opens mah.db.transaction runs a second
// transaction on the plugin's own connection. That transaction takes the
// user-management and group-tree advisory locks first thing (#187). If
// MergeGroups or BulkDeleteGroups dispatched the hook while holding those same
// locks, the hook would wait on its own caller and the caller could not finish
// until the hook returned: a self-deadlock Postgres cannot detect. Both must
// dispatch the hooks before taking their locks, as DeleteGroup does.
const hookTxSrc = `plugin = { name = "hooktx", version = "1.0", description = "opens a transaction inside before_group_delete" }
function init()
    mah.on("before_group_delete", function(data)
        local ok, err = mah.db.transaction(function() end)
        if not ok then
            mah.abort("hook transaction failed: " .. tostring(err))
        end
        return data
    end)
end
`

func runWithDeadline(t *testing.T, what string, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not return within 20s: a before_group_delete hook that opens "+
			"mah.db.transaction is waiting on the advisory locks its own caller holds", what)
		return nil
	}
}

func groupExists(t *testing.T, ctx *MahresourcesContext, id uint) bool {
	t.Helper()
	var n int64
	if err := ctx.db.Model(&models.Group{}).Where("id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count group %d: %v", id, err)
	}
	return n > 0
}

func TestGroupDeleteHookPG_MergeGroupsHookMayOpenATransaction(t *testing.T) {
	ctx := newPostgresPluginContext(t, map[string]string{"hooktx": hookTxSrc})
	mk := func(name string) *models.Group {
		g := &models.Group{Name: name}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return g
	}
	winner, a, b := mk("W"), mk("A"), mk("B")

	if err := runWithDeadline(t, "MergeGroups", func() error {
		return ctx.MergeGroups(winner.ID, []uint{a.ID, b.ID})
	}); err != nil {
		t.Fatalf("MergeGroups: %v", err)
	}
	if !groupExists(t, ctx, winner.ID) || groupExists(t, ctx, a.ID) || groupExists(t, ctx, b.ID) {
		t.Errorf("merge did not leave exactly the winner (winner=%v a=%v b=%v)",
			groupExists(t, ctx, winner.ID), groupExists(t, ctx, a.ID), groupExists(t, ctx, b.ID))
	}
}

func TestGroupDeleteHookPG_BulkDeleteGroupsHookMayOpenATransaction(t *testing.T) {
	ctx := newPostgresPluginContext(t, map[string]string{"hooktx": hookTxSrc})
	var ids []uint
	for i := 0; i < 3; i++ {
		g := &models.Group{Name: fmt.Sprintf("G%d", i)}
		if err := ctx.db.Create(g).Error; err != nil {
			t.Fatalf("create: %v", err)
		}
		ids = append(ids, g.ID)
	}

	if err := runWithDeadline(t, "BulkDeleteGroups", func() error {
		return ctx.BulkDeleteGroups(&query_models.BulkQuery{ID: ids})
	}); err != nil {
		t.Fatalf("BulkDeleteGroups: %v", err)
	}
	for _, id := range ids {
		if groupExists(t, ctx, id) {
			t.Errorf("group %d survived the bulk delete", id)
		}
	}
}
