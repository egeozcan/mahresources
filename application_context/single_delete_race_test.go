package application_context

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"mahresources/models"
)

// stealRowBeforeDelete removes the row a delete of table is about to remove, on
// the delete's own connection, the first time such a delete runs: the
// interleave of a concurrent delete that won after this one read the row.
func stealRowBeforeDelete(t *testing.T, db *gorm.DB, table string, id uint) {
	t.Helper()
	fired := false
	name := "test:steal_" + table
	if err := db.Callback().Delete().Before("gorm:delete").Register(name, func(tx *gorm.DB) {
		if fired || tx.Statement.Table != table {
			return
		}
		fired = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM "+table+" WHERE id = ?", id).Error; err != nil {
			t.Errorf("steal: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Delete().Remove(name) })
}

func countDeleteLogs(t *testing.T, ctx *MahresourcesContext, entityType string, id uint) int64 {
	t.Helper()
	var n int64
	if err := ctx.db.Model(&models.LogEntry{}).Where("entity_type = ? AND entity_id = ? AND action = ?", entityType, id, models.LogActionDelete).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// A single delete that loses a race to a concurrent one reports not found and
// emits no effects: only the committed deletion logs (review R3-4).
func TestSingleDeleteThatLosesARaceEmitsNothing(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	if err := ctx.db.AutoMigrate(&models.Query{}, &models.LogEntry{}); err != nil {
		t.Fatal(err)
	}

	tag := &models.Tag{Name: "raced-tag"}
	if err := ctx.db.Create(tag).Error; err != nil {
		t.Fatal(err)
	}
	stealRowBeforeDelete(t, ctx.db, "tags", tag.ID)
	if err := ctx.DeleteTag(tag.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("DeleteTag after a concurrent delete = %v, want not found", err)
	}
	if n := countDeleteLogs(t, ctx, "tag", tag.ID); n != 0 {
		t.Fatalf("tag delete logged %d times by the losing request, want 0", n)
	}

	query := &models.Query{Name: "raced-query", Text: "SELECT 1"}
	if err := ctx.db.Create(query).Error; err != nil {
		t.Fatal(err)
	}
	stealRowBeforeDelete(t, ctx.db, "queries", query.ID)
	if err := ctx.DeleteQuery(query.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("DeleteQuery after a concurrent delete = %v, want not found", err)
	}
	if n := countDeleteLogs(t, ctx, "query", query.ID); n != 0 {
		t.Fatalf("query delete logged %d times by the losing request, want 0", n)
	}
}
