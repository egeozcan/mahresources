package models

import (
	"strings"
	"testing"

	"mahresources/constants"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// resource_tags is keyed (tag_id, resource_id), so without this index reading
// one resource's tags scans the join table.
func TestResourceTagIndexes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource_tag_indexes?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	if err := db.Exec("CREATE TABLE resource_tags (tag_id integer, resource_id integer, PRIMARY KEY (tag_id, resource_id))").Error; err != nil {
		t.Fatalf("create test table: %v", err)
	}
	plan := func() string {
		t.Helper()
		var rows []struct{ Detail string }
		if err := db.Raw("EXPLAIN QUERY PLAN SELECT tag_id FROM resource_tags WHERE resource_id = 1").Scan(&rows).Error; err != nil {
			t.Fatalf("explain: %v", err)
		}
		var details []string
		for _, r := range rows {
			details = append(details, r.Detail)
		}
		return strings.Join(details, "\n")
	}
	if got := plan(); !strings.Contains(got, "SCAN resource_tags") {
		t.Fatalf("without the index a per-resource lookup should scan, got %q", got)
	}
	for _, pass := range []string{"first pass", "second pass"} {
		if err := EnsureResourceTagIndexes(db); err != nil {
			t.Fatalf("%s: %v", pass, err)
		}
		var columns []string
		if err := db.Raw("SELECT name FROM pragma_index_info('idx_resource_tags_resource_tag') ORDER BY seqno").Scan(&columns).Error; err != nil {
			t.Fatalf("%s: inspect: %v", pass, err)
		}
		if strings.Join(columns, ", ") != "resource_id, tag_id" {
			t.Fatalf("%s: idx_resource_tags_resource_tag covers %v", pass, columns)
		}
	}
	if got := plan(); !strings.Contains(got, "SEARCH resource_tags USING COVERING INDEX idx_resource_tags_resource_tag (resource_id=?)") {
		t.Fatalf("a per-resource lookup should search the index, got %q", got)
	}
	if resourceTagIndexLockKey != constants.ResourceTableIndexBuildLockKey {
		t.Fatal("the resource_tags index build must take the resource table index lock")
	}
}
