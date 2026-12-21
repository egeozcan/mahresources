package models

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// EnsureResourceListIndexes creates idx_resources_name on SQLite when missing
// and repairs malformed/partial/unique indexes under that name, so prefix
// searches (?NamePrefix=/foo/bar/) always seek the name B-tree.
func TestNamePrefixQueryReadsNameIndexSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource_name_prefix_index?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	for _, statement := range []string{
		"CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
		"CREATE INDEX idx_resources_created_at ON resources(created_at)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create test table: %v", err)
		}
	}

	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("create resource list indexes: %v", err)
	}

	plan := explainPlan(t, db, "SELECT * FROM `resources` WHERE resources.name >= ? AND resources.name < ? ORDER BY created_at desc LIMIT 50", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(plan, "idx_resources_name") || strings.Contains(plan, "SCAN resources") {
		t.Fatalf("prefix query does not seek idx_resources_name:\n%s", plan)
	}

	countPlan := explainPlan(t, db, "SELECT count(*) FROM `resources` WHERE resources.name >= ? AND resources.name < ?", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(countPlan, "COVERING INDEX idx_resources_name") {
		t.Fatalf("prefix count does not use covering idx_resources_name:\n%s", countPlan)
	}

	// Repair pass replaces a partial or unique index under the same name.
	for _, wrong := range []string{
		"CREATE INDEX idx_resources_name ON resources(name) WHERE owner_id = 1",
		"CREATE UNIQUE INDEX idx_resources_name ON resources(name)",
		"CREATE INDEX idx_resources_name ON resources(owner_id)",
	} {
		if err := db.Exec("DROP INDEX idx_resources_name").Error; err != nil {
			t.Fatalf("drop: %v", err)
		}
		if err := db.Exec(wrong).Error; err != nil {
			t.Fatalf("create %q: %v", wrong, err)
		}
		if err := EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("repair pass after %q: %v", wrong, err)
		}
		var cols []string
		if err := db.Raw("SELECT name FROM pragma_index_info('idx_resources_name') ORDER BY seqno").Scan(&cols).Error; err != nil {
			t.Fatalf("inspect: %v", err)
		}
		if strings.Join(cols, ", ") != "name" {
			t.Fatalf("after %q, idx_resources_name covers %v, want [name]", wrong, cols)
		}
	}
}
