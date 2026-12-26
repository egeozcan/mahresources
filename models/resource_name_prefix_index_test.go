package models

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// EnsureResourceListIndexes creates both dedicated covering BINARY prefix
// indexes on SQLite (idx_resources_name_prefix and
// idx_resources_owner_name_prefix) while leaving any existing idx_resources_name
// untouched, and repairs malformed/partial/unique/wrong-collation/DESC variants
// of the dedicated indexes.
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
		"CREATE INDEX idx_resources_name ON resources(name)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create test table: %v", err)
		}
	}

	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("create resource list indexes: %v", err)
	}

	// Unscoped prefix (id, created_at) and count use COVERING INDEX idx_resources_name_prefix.
	plan := explainPlan(t, db, "SELECT id, created_at FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(plan, "COVERING INDEX idx_resources_name_prefix") || strings.Contains(plan, "SCAN resources") {
		t.Fatalf("prefix id/created_at query does not use covering idx_resources_name_prefix:\n%s", plan)
	}

	countPlan := explainPlan(t, db, "SELECT count(*) FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(countPlan, "COVERING INDEX idx_resources_name") {
		t.Fatalf("prefix count does not use a covering BINARY name index:\n%s", countPlan)
	}

	// Owner-filtered prefix (id, created_at) and count use COVERING INDEX idx_resources_owner_name_prefix.
	ownerPlan := explainPlan(t, db, "SELECT id, created_at FROM `resources` WHERE resources.owner_id = ? AND resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", 1, "/foo/bar/", "/foo/bar0")
	if !strings.Contains(ownerPlan, "COVERING INDEX idx_resources_owner_name_prefix") || strings.Contains(ownerPlan, "SCAN resources") {
		t.Fatalf("owner prefix id/created_at query does not use covering idx_resources_owner_name_prefix:\n%s", ownerPlan)
	}

	ownerCountPlan := explainPlan(t, db, "SELECT count(*) FROM `resources` WHERE resources.owner_id = ? AND resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", 1, "/foo/bar/", "/foo/bar0")
	if !strings.Contains(ownerCountPlan, "COVERING INDEX idx_resources_owner_name_prefix") {
		t.Fatalf("owner prefix count does not use covering idx_resources_owner_name_prefix:\n%s", ownerCountPlan)
	}

	// Second pass is idempotent (does not touch schema_version).
	var vBefore, vAfter int64
	if err := db.Raw("PRAGMA schema_version").Scan(&vBefore).Error; err != nil {
		t.Fatalf("PRAGMA schema_version before: %v", err)
	}
	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("idempotent ensure pass: %v", err)
	}
	if err := db.Raw("PRAGMA schema_version").Scan(&vAfter).Error; err != nil {
		t.Fatalf("PRAGMA schema_version after: %v", err)
	}
	if vBefore != vAfter {
		t.Fatalf("idempotent ensure pass modified schema (%d -> %d)", vBefore, vAfter)
	}

	// Repair pass replaces partial, wrong-column, DESC, or wrong-collation
	// (COLLATE NOCASE) non-unique variants of idx_resources_name_prefix.
	for _, wrong := range []string{
		"CREATE INDEX idx_resources_name_prefix ON resources(name COLLATE BINARY, created_at, id) WHERE owner_id = 1",
		"CREATE INDEX idx_resources_name_prefix ON resources(name COLLATE BINARY)",
		"CREATE INDEX idx_resources_name_prefix ON resources(owner_id)",
		"CREATE INDEX idx_resources_name_prefix ON resources(name COLLATE NOCASE, created_at, id)",
		"CREATE INDEX idx_resources_name_prefix ON resources(name COLLATE BINARY DESC, created_at, id)",
	} {
		if err := db.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
			t.Fatalf("drop: %v", err)
		}
		if err := db.Exec(wrong).Error; err != nil {
			t.Fatalf("create %q: %v", wrong, err)
		}
		if err := EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("repair pass after %q: %v", wrong, err)
		}
		var xinfo []sqliteIndexKeyInfo
		if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
			t.Fatalf("inspect xinfo after %q: %v", wrong, err)
		}
		if len(xinfo) != 3 || xinfo[0].Name != "name" || xinfo[0].Desc != 0 || !strings.EqualFold(xinfo[0].Coll, "BINARY") ||
			xinfo[1].Name != "created_at" || xinfo[2].Name != "id" {
			t.Fatalf("after %q, idx_resources_name_prefix xinfo = %+v, want [name(BINARY), created_at, id]", wrong, xinfo)
		}
	}

	// Repair pass also replaces malformed non-unique variants of idx_resources_owner_name_prefix.
	for _, wrong := range []string{
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id, name COLLATE BINARY, created_at, id) WHERE owner_id IS NOT NULL",
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id COLLATE NOCASE, name COLLATE BINARY, created_at, id)",
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id, name COLLATE NOCASE, created_at, id)",
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id, name COLLATE BINARY DESC, created_at, id)",
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id, created_at)",
	} {
		if err := db.Exec("DROP INDEX idx_resources_owner_name_prefix").Error; err != nil {
			t.Fatalf("drop owner prefix: %v", err)
		}
		if err := db.Exec(wrong).Error; err != nil {
			t.Fatalf("create %q: %v", wrong, err)
		}
		if err := EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("repair pass after %q: %v", wrong, err)
		}
		var xinfo []sqliteIndexKeyInfo
		if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_owner_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
			t.Fatalf("inspect owner xinfo after %q: %v", wrong, err)
		}
		if len(xinfo) != 4 || xinfo[0].Name != "owner_id" || xinfo[0].Desc != 0 || !strings.EqualFold(xinfo[0].Coll, "BINARY") ||
			xinfo[1].Name != "name" || xinfo[1].Desc != 0 || !strings.EqualFold(xinfo[1].Coll, "BINARY") ||
			xinfo[2].Name != "created_at" || xinfo[3].Name != "id" {
			t.Fatalf("after %q, idx_resources_owner_name_prefix xinfo = %+v, want [owner_id(BINARY), name(BINARY), created_at, id]", wrong, xinfo)
		}
	}
}

// R4-10: When a SQLite deployment has resources.name COLLATE NOCASE and an
// existing idx_resources_name on (name) for ORDER BY name,
// EnsureResourceListIndexes MUST preserve idx_resources_name untouched (never
// drop or rebuild it), while creating the dedicated covering BINARY prefix
// indexes idx_resources_name_prefix and idx_resources_owner_name_prefix.
func TestNamePrefixIndexOnCollateNocaseColumnSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource_name_prefix_nocase_col?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	const existingNocaseDDL = "CREATE INDEX idx_resources_name ON resources(name)"
	for _, statement := range []string{
		"CREATE TABLE resources (id integer primary key, name text COLLATE NOCASE, owner_id integer, resource_category_id integer, created_at datetime)",
		existingNocaseDDL, // inherits NOCASE from column
		"INSERT INTO resources (name, owner_id, created_at) VALUES ('/foo/bar/exact.jpg', 1, '2026-01-01'), ('/FOO/bar/upper.jpg', 1, '2026-01-02'), ('/foo/bar0/after.jpg', 1, '2026-01-03')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("setup %q: %v", statement, err)
		}
	}

	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	// 1. Existing idx_resources_name was PRESERVED with its NOCASE collation.
	var preservedSQL string
	if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_name'").Scan(&preservedSQL).Error; err != nil {
		t.Fatalf("inspect idx_resources_name sql: %v", err)
	}
	if preservedSQL != existingNocaseDDL {
		t.Fatalf("existing idx_resources_name was altered: got %q, want %q", preservedSQL, existingNocaseDDL)
	}
	var nameIdxXinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name') WHERE key = 1 ORDER BY seqno`).Scan(&nameIdxXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_name xinfo: %v", err)
	}
	if len(nameIdxXinfo) != 1 || !strings.EqualFold(nameIdxXinfo[0].Coll, "NOCASE") {
		t.Fatalf("existing idx_resources_name xinfo = %+v, want preserved NOCASE collation", nameIdxXinfo)
	}

	// 2. ORDER BY name still uses idx_resources_name without a temp B-tree.
	orderPlan := explainPlan(t, db, "SELECT * FROM `resources` ORDER BY name LIMIT 50")
	if !strings.Contains(orderPlan, "idx_resources_name") || strings.Contains(orderPlan, "TEMP B-TREE") {
		t.Fatalf("ORDER BY name lost idx_resources_name:\n%s", orderPlan)
	}

	// 3. Dedicated prefix indexes have explicit BINARY collation and cover prefix queries.
	var prefixXinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&prefixXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_name_prefix xinfo: %v", err)
	}
	if len(prefixXinfo) != 3 || prefixXinfo[0].Name != "name" || !strings.EqualFold(prefixXinfo[0].Coll, "BINARY") {
		t.Fatalf("idx_resources_name_prefix xinfo = %+v, want BINARY leading name", prefixXinfo)
	}

	var ownerPrefixXinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_owner_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&ownerPrefixXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_owner_name_prefix xinfo: %v", err)
	}
	if len(ownerPrefixXinfo) != 4 || ownerPrefixXinfo[0].Name != "owner_id" || ownerPrefixXinfo[1].Name != "name" || !strings.EqualFold(ownerPrefixXinfo[1].Coll, "BINARY") {
		t.Fatalf("idx_resources_owner_name_prefix xinfo = %+v, want owner_id + BINARY name", ownerPrefixXinfo)
	}

	plan := explainPlan(t, db, "SELECT id, created_at FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(plan, "COVERING INDEX idx_resources_name_prefix") || strings.Contains(plan, "SCAN resources") {
		t.Fatalf("COLLATE NOCASE column prefix query did not seek covering idx_resources_name_prefix:\n%s", plan)
	}

	nocaseCountPlan := explainPlan(t, db, "SELECT count(*) FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(nocaseCountPlan, "COVERING INDEX idx_resources_name_prefix") || strings.Contains(nocaseCountPlan, "SCAN resources") {
		t.Fatalf("COLLATE NOCASE column prefix count did not seek covering idx_resources_name_prefix:\n%s", nocaseCountPlan)
	}

	ownerPlan := explainPlan(t, db, "SELECT id, created_at FROM `resources` WHERE resources.owner_id = ? AND resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", 1, "/foo/bar/", "/foo/bar0")
	if !strings.Contains(ownerPlan, "COVERING INDEX idx_resources_owner_name_prefix") || strings.Contains(ownerPlan, "SCAN resources") {
		t.Fatalf("COLLATE NOCASE column owner prefix query did not seek covering idx_resources_owner_name_prefix:\n%s", ownerPlan)
	}

	var matched []string
	if err := db.Raw("SELECT name FROM resources WHERE name COLLATE BINARY >= ? AND name COLLATE BINARY < ?", "/foo/bar/", "/foo/bar0").Scan(&matched).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(matched) != 1 || matched[0] != "/foo/bar/exact.jpg" {
		t.Fatalf("matched = %v, want [/foo/bar/exact.jpg]", matched)
	}
}

// A failed CREATE INDEX during SQLite index repair rolls back the DROP INDEX
// so the previously existing index remains intact.
func TestSQLiteIndexRepairRollbackOnCreateFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource_index_atomic_rollback?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Discard,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	for _, statement := range []string{
		"CREATE TABLE resources (id integer primary key, name text)",
		"CREATE INDEX idx_atomic_rollback_test ON resources(name)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("setup: %v", err)
		}
	}

	// Attempt to repair idx_atomic_rollback_test onto a non-existent column:
	// DROP succeeds inside the tx, CREATE fails, tx must roll back.
	err = ensurePlannedIndexes(db, "atomic rollback test", 0, []plannedIndex{
		{"idx_atomic_rollback_test", "resources", "no_such_column"},
	})
	if err == nil {
		t.Fatal("expected ensurePlannedIndexes to fail for non-existent column")
	}

	var cols []string
	if err := db.Raw("SELECT name FROM pragma_index_info('idx_atomic_rollback_test') ORDER BY seqno").Scan(&cols).Error; err != nil {
		t.Fatalf("inspect surviving index: %v", err)
	}
	if strings.Join(cols, ", ") != "name" {
		t.Fatalf("old index was lost after failed CREATE; pragma_index_info = %v, want [name]", cols)
	}
}

// Concurrent EnsureResourceListIndexes calls across separate SQLite connections
// serialize cleanly via writer transactions without leaving broken indexes or
// returning race errors.
func TestSQLiteIndexRepairConcurrentConnections(t *testing.T) {
	registerSQLiteDriver()
	dbPath := filepath.Join(t.TempDir(), "concurrent_indexes.db")

	openConn := func() *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dbPath,
		}, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}

	setupDB := openConn()
	for _, statement := range []string{
		"CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
		"CREATE INDEX idx_resources_name_prefix ON resources(name COLLATE NOCASE)",
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id, name COLLATE NOCASE)",
	} {
		if err := setupDB.Exec(statement).Error; err != nil {
			t.Fatalf("setup: %v", err)
		}
	}

	const workers = 6
	conns := make([]*gorm.DB, workers)
	for i := range conns {
		conns[i] = openConn()
	}

	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for _, conn := range conns {
		wg.Add(1)
		go func(c *gorm.DB) {
			defer wg.Done()
			<-start
			errs <- EnsureResourceListIndexes(c)
		}(conn)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent EnsureResourceListIndexes failed: %v", err)
		}
	}

	var xinfo []sqliteIndexKeyInfo
	if err := setupDB.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_name_prefix xinfo: %v", err)
	}
	if len(xinfo) != 3 || xinfo[0].Name != "name" || !strings.EqualFold(xinfo[0].Coll, "BINARY") {
		t.Fatalf("after concurrent repair, idx_resources_name_prefix xinfo = %+v, want [name(BINARY), created_at, id]", xinfo)
	}
	var ownerXinfo []sqliteIndexKeyInfo
	if err := setupDB.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_owner_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&ownerXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_owner_name_prefix xinfo: %v", err)
	}
	if len(ownerXinfo) != 4 || ownerXinfo[0].Name != "owner_id" || ownerXinfo[1].Name != "name" || !strings.EqualFold(ownerXinfo[1].Coll, "BINARY") {
		t.Fatalf("after concurrent repair, idx_resources_owner_name_prefix xinfo = %+v, want [owner_id, name(BINARY), created_at, id]", ownerXinfo)
	}
}

// An unrelated planned index without an explicit COLLATE clause on a
// TEXT COLLATE NOCASE column inherits NOCASE when SQLite builds it, so a
// second ensurePlannedIndexes pass must accept it without dropping and
// rebuilding on every startup. Meanwhile, idx_resources_name_prefix and
// idx_resources_owner_name_prefix explicitly request COLLATE BINARY and still
// rebuild inherited NOCASE definitions, while leaving idx_resources_name alone.
func TestSQLiteUncollatedPlannedIndexOnNocaseColumnNotRebuilt(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:sqlite_nocase_uncollated_planned?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	for _, stmt := range []string{
		"CREATE TABLE jobs (id integer primary key, state text COLLATE NOCASE, phase text, accepted_at datetime)",
		"CREATE TABLE resources (id integer primary key, name text COLLATE NOCASE, owner_id integer, resource_category_id integer, created_at datetime)",
		"CREATE INDEX idx_resources_name ON resources(name)",                        // inherits NOCASE; must be preserved
		"CREATE INDEX idx_resources_name_prefix ON resources(name, created_at, id)", // inherits NOCASE; must be rebuilt to BINARY
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id, name, created_at, id)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	schemaVersion := func() int64 {
		t.Helper()
		var v int64
		if err := db.Raw("PRAGMA schema_version").Scan(&v).Error; err != nil {
			t.Fatalf("PRAGMA schema_version: %v", err)
		}
		return v
	}

	uncollated := []plannedIndex{
		{"idx_jobs_state_phase_test", "jobs", "state, phase, accepted_at, id"},
	}
	if err := ensurePlannedIndexes(db, "nocase test", 0, uncollated); err != nil {
		t.Fatalf("pass 1: %v", err)
	}
	var xinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_jobs_state_phase_test') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
		t.Fatalf("inspect xinfo: %v", err)
	}
	if len(xinfo) != 4 || !strings.EqualFold(xinfo[0].Coll, "NOCASE") {
		t.Fatalf("expected inherited NOCASE on state key, got %+v", xinfo)
	}

	vBefore := schemaVersion()
	if err := ensurePlannedIndexes(db, "nocase test", 0, uncollated); err != nil {
		t.Fatalf("pass 2: %v", err)
	}
	vAfter := schemaVersion()
	if vBefore != vAfter {
		t.Fatalf("pass 2 needlessly modified schema (schema_version %d -> %d) for uncollated planned index on NOCASE column", vBefore, vAfter)
	}

	// Contrast: idx_resources_name_prefix and idx_resources_owner_name_prefix
	// explicitly specify COLLATE BINARY, so pass 1 rebuilds both inherited NOCASE
	// definitions to BINARY, leaves idx_resources_name as NOCASE, and pass 2 is
	// a no-op.
	vRes0 := schemaVersion()
	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes pass 1: %v", err)
	}
	vRes1 := schemaVersion()
	if vRes1 == vRes0 {
		t.Fatal("expected EnsureResourceListIndexes to rebuild inherited NOCASE prefix indexes")
	}
	var resXinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&resXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_name_prefix xinfo: %v", err)
	}
	if len(resXinfo) != 3 || !strings.EqualFold(resXinfo[0].Coll, "BINARY") {
		t.Fatalf("idx_resources_name_prefix xinfo = %+v, want BINARY", resXinfo)
	}
	var origNameXinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name') WHERE key = 1 ORDER BY seqno`).Scan(&origNameXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_name xinfo: %v", err)
	}
	if len(origNameXinfo) != 1 || !strings.EqualFold(origNameXinfo[0].Coll, "NOCASE") {
		t.Fatalf("idx_resources_name was altered: %+v, want preserved NOCASE", origNameXinfo)
	}
	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes pass 2: %v", err)
	}
	vRes2 := schemaVersion()
	if vRes2 != vRes1 {
		t.Fatalf("EnsureResourceListIndexes pass 2 needlessly modified schema (%d -> %d)", vRes1, vRes2)
	}
}

// R5-8: Index repair MUST refuse to drop an existing UNIQUE index or an index
// belonging to another table, leaving both intact and returning a conflict
// error, while still repairing malformed non-unique indexes on resources.
func TestEnsureResourceListIndexesRefusesUniqueAndOtherTableSQLite(t *testing.T) {
	openFresh := func(name string) *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=private"), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		if sqlDB, err := db.DB(); err == nil {
			t.Cleanup(func() { _ = sqlDB.Close() })
		}
		for _, stmt := range []string{
			"CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
			"CREATE TABLE other_items (id integer primary key, val text)",
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
		return db
	}

	t.Run("refuses_unique_index_on_resources", func(t *testing.T) {
		db := openFresh("refuse_unique_prefix_sqlite")
		const uniqueDDL = "CREATE UNIQUE INDEX idx_resources_name_prefix ON resources(name COLLATE BINARY, created_at, id)"
		if err := db.Exec(uniqueDDL).Error; err != nil {
			t.Fatalf("create unique index: %v", err)
		}
		err := EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), "unique") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want unique conflict error", err)
		}
		var flags struct {
			Unique int `gorm:"column:unique"`
		}
		if err := db.Raw(`SELECT "unique" AS "unique" FROM pragma_index_list('resources') WHERE name = 'idx_resources_name_prefix'`).Scan(&flags).Error; err != nil {
			t.Fatalf("inspect pragma_index_list: %v", err)
		}
		if flags.Unique != 1 {
			t.Fatalf("UNIQUE index was dropped or replaced (unique=%d, want 1)", flags.Unique)
		}
		var sqlText string
		if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_name_prefix'").Scan(&sqlText).Error; err != nil {
			t.Fatalf("inspect sqlite_master: %v", err)
		}
		if sqlText != uniqueDDL {
			t.Fatalf("UNIQUE index DDL changed: got %q, want %q", sqlText, uniqueDDL)
		}
	})

	t.Run("refuses_index_on_other_table", func(t *testing.T) {
		db := openFresh("refuse_other_table_prefix_sqlite")
		const otherDDL = "CREATE INDEX idx_resources_name_prefix ON other_items(val)"
		if err := db.Exec(otherDDL).Error; err != nil {
			t.Fatalf("create other-table index: %v", err)
		}
		err := EnsureResourceListIndexes(db)
		if err == nil || !strings.Contains(err.Error(), "other_items") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want other_items conflict error", err)
		}
		var row struct {
			TblName string `gorm:"column:tbl_name"`
			SQL     string `gorm:"column:sql"`
		}
		if err := db.Raw("SELECT tbl_name, sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_name_prefix'").Scan(&row).Error; err != nil {
			t.Fatalf("inspect sqlite_master: %v", err)
		}
		if row.TblName != "other_items" || row.SQL != otherDDL {
			t.Fatalf("other-table index was dropped or modified: got %+v, want other_items / %q", row, otherDDL)
		}
	})

	t.Run("repairs_malformed_non_unique_index_on_resources", func(t *testing.T) {
		db := openFresh("repair_non_unique_prefix_sqlite")
		if err := db.Exec("CREATE INDEX idx_resources_name_prefix ON resources(name COLLATE NOCASE)").Error; err != nil {
			t.Fatalf("create malformed non-unique index: %v", err)
		}
		if err := EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("EnsureResourceListIndexes failed on malformed non-unique index: %v", err)
		}
		var xinfo []sqliteIndexKeyInfo
		if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
			t.Fatalf("inspect xinfo: %v", err)
		}
		if len(xinfo) != 3 || xinfo[0].Name != "name" || !strings.EqualFold(xinfo[0].Coll, "BINARY") {
			t.Fatalf("repaired xinfo = %+v, want [name(BINARY), created_at, id]", xinfo)
		}
	})
}

func TestPostgresPlannedIndexMatchesCollationSpellings(t *testing.T) {
	idx := resourceNamePrefixIndexPostgres.plannedIndex
	ownerPrefixIdx := resourceOwnerNamePrefixIndexPostgres.plannedIndex
	plainIdx := plannedIndex{"idx_resources_owner_created", "resources", "owner_id, created_at"}
	cases := []struct {
		name       string
		index      plannedIndex
		def        string
		collations []string
		keyCols    []string
		want       bool
	}{
		{
			name:       "explicit COLLATE C spelling with pg_catalog.C OID",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       true,
		},
		{
			name:       "explicit schema-qualified pg_catalog.C spelling",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE pg_catalog."C")`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       true,
		},
		{
			name:       "column already COLLATE C (pg_get_indexdef omits COLLATE)",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name)`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       true,
		},
		{
			name:       "custom schema collation named C rejected even when pg_get_indexdef omits schema",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: []string{"custom_s.C"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "custom schema collation named C rejected when schema-qualified",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE custom_s."C")`,
			collations: []string{"custom_s.C"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "wrong quoted mixed-case column Name rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree ("Name" COLLATE "C")`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"Name"},
			want:       false,
		},
		{
			name:       "wrong quoted mixed-case column on plain index rejected",
			index:      plainIdx,
			def:        `CREATE INDEX idx_resources_owner_created ON public.resources USING btree ("Owner_Id", created_at)`,
			collations: []string{"", ""},
			keyCols:    []string{"Owner_Id", "created_at"},
			want:       false,
		},
		{
			name:       "expression key (empty attname) rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{""},
			want:       false,
		},
		{
			name:       "bare name with default (non-C) collation rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name)`,
			collations: []string{"pg_catalog.default"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "bare name with nondeterministic ICU collation rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name)`,
			collations: []string{"public.nd_ci"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "legacy text_pattern_ops rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name text_pattern_ops)`,
			collations: []string{"pg_catalog.default"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "DESC direction rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C" DESC)`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "UNIQUE index rejected",
			index:      idx,
			def:        `CREATE UNIQUE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "partial index rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C") WHERE (owner_id IS NOT NULL)`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "hash access method rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING hash (name COLLATE "C")`,
			collations: []string{"pg_catalog.C"},
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "composite owner_id + pg_get_indexdef quoted \"left\"(name, 256) COLLATE C matches",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, "left"(name, 256) COLLATE "C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       true,
		},
		{
			name:       "composite owner_id + left(name, 256) COLLATE C matches",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256) COLLATE "C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       true,
		},
		{
			name:       "composite owner_id + left(name, 256) explicit pg_catalog.C matches",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256) COLLATE pg_catalog."C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       true,
		},
		{
			name:       "composite owner_id + left(name, 256) on COLLATE C column (omitted COLLATE) matches",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256))`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       true,
		},
		{
			name:       "older full-column composite owner_id + name COLLATE C rejected for repair",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, name COLLATE "C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", "name"},
			want:       false,
		},
		{
			name:       "composite owner_id + left(name, 256) with default collation rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256))`,
			collations: []string{"", "pg_catalog.default"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
		{
			name:       "composite owner_id + left(name, 256) with custom schema C collation rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256) COLLATE custom_s."C")`,
			collations: []string{"", "custom_s.C"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
		{
			name:       "composite owner_id + left(name, 128) wrong prefix length rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 128) COLLATE "C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
		{
			name:       "composite owner_id + left(\"Name\", 256) quoted mixed-case column rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left("Name", 256) COLLATE "C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
		{
			name:       "composite owner_id DESC + left(name, 256) COLLATE C rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id DESC, left(name, 256) COLLATE "C")`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
		{
			name:       "composite owner_id + left(name, 256) COLLATE C DESC rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256) COLLATE "C" DESC)`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
		{
			name:       "composite owner_id + left(name, 256) text_pattern_ops rejected",
			index:      ownerPrefixIdx,
			def:        `CREATE INDEX idx_resources_owner_name_prefix ON public.resources USING btree (owner_id, left(name, 256) text_pattern_ops)`,
			collations: []string{"", "pg_catalog.C"},
			keyCols:    []string{"owner_id", ""},
			want:       false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := postgresPlannedIndexMatches(tc.index, tc.def, tc.collations, tc.keyCols); got != tc.want {
				t.Fatalf("postgresPlannedIndexMatches(%q, %v, %v) = %v, want %v", tc.def, tc.collations, tc.keyCols, got, tc.want)
			}
		})
	}
}

func TestPostgresEquivalentIndexMatches(t *testing.T) {
	prefixIdx := resourceNamePrefixIndexPostgres.plannedIndex
	ownerPrefixIdx := resourceOwnerNamePrefixIndexPostgres.plannedIndex
	ownerCreatedIdx := plannedIndex{"idx_resources_owner_created", "resources", "owner_id, created_at"}

	cases := []struct {
		name  string
		index plannedIndex
		cand  postgresIndexCandidate
		want  bool
	}{
		{
			name:  "exact match idx_resources_name on COLLATE pg_catalog.C column",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"pg_catalog.C"},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: true,
		},
		{
			name:  "super-index leading with name COLLATE pg_catalog.C",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name", "created_at", "id"},
				Collations:     []string{"pg_catalog.C", "", ""},
				Options:        []int{0, 0, 0},
				DefaultOpclass: []bool{true, true, true},
				MatchesAttColl: []bool{true, true, true},
			},
			want: true,
		},
		{
			name:  "custom schema collation named C rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"custom_s.C"},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "public schema collation named C rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"public.C"},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "default collation (not C) rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"pg_catalog.default"},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "text_pattern_ops non-default opclass rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"pg_catalog.C"},
				Options:        []int{0},
				DefaultOpclass: []bool{false},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "DESC indoption rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"pg_catalog.C"},
				Options:        []int{1},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "NULLS FIRST indoption rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"name"},
				Collations:     []string{"pg_catalog.C"},
				Options:        []int{2},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "expression key (empty attname) rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{""},
				Collations:     []string{"pg_catalog.C"},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{false},
			},
			want: false,
		},
		{
			name:  "quoted mixed-case Name rejected",
			index: prefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"Name"},
				Collations:     []string{"pg_catalog.C"},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "non-collated planned index rejects mismatched column collation",
			index: ownerCreatedIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id", "created_at"},
				Collations:     []string{"", ""},
				Options:        []int{0, 0},
				DefaultOpclass: []bool{true, true},
				MatchesAttColl: []bool{true, false},
			},
			want: false,
		},
		{
			name:  "fewer keys than planned rejected",
			index: ownerCreatedIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id"},
				Collations:     []string{""},
				Options:        []int{0},
				DefaultOpclass: []bool{true},
				MatchesAttColl: []bool{true},
			},
			want: false,
		},
		{
			name:  "composite owner_id + quoted \"left\"(name, 256) COLLATE C super-index matches",
			index: ownerPrefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id", "", "created_at", "id"},
				KeyExprs:       []string{"owner_id", `"left"(name, 256)`, "created_at", "id"},
				Collations:     []string{"", "pg_catalog.C", "", ""},
				Options:        []int{0, 0, 0, 0},
				DefaultOpclass: []bool{true, true, true, true},
				MatchesAttColl: []bool{true, false, true, true},
			},
			want: true,
		},
		{
			name:  "composite owner_id + full name COLLATE C is not equivalent to left(name, 256)",
			index: ownerPrefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id", "name"},
				KeyExprs:       []string{"owner_id", "name"},
				Collations:     []string{"", "pg_catalog.C"},
				Options:        []int{0, 0},
				DefaultOpclass: []bool{true, true},
				MatchesAttColl: []bool{true, false},
			},
			want: false,
		},
		{
			name:  "composite owner_id + left(name, 256) with default collation rejected",
			index: ownerPrefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id", ""},
				KeyExprs:       []string{"owner_id", "left(name, 256)"},
				Collations:     []string{"", "pg_catalog.default"},
				Options:        []int{0, 0},
				DefaultOpclass: []bool{true, true},
				MatchesAttColl: []bool{true, false},
			},
			want: false,
		},
		{
			name:  "composite owner_id + left(name, 128) rejected",
			index: ownerPrefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id", ""},
				KeyExprs:       []string{"owner_id", "left(name, 128)"},
				Collations:     []string{"", "pg_catalog.C"},
				Options:        []int{0, 0},
				DefaultOpclass: []bool{true, true},
				MatchesAttColl: []bool{true, false},
			},
			want: false,
		},
		{
			name:  "composite owner_id + left(\"Name\", 256) rejected",
			index: ownerPrefixIdx,
			cand: postgresIndexCandidate{
				KeyColumns:     []string{"owner_id", ""},
				KeyExprs:       []string{"owner_id", `left("Name", 256)`},
				Collations:     []string{"", "pg_catalog.C"},
				Options:        []int{0, 0},
				DefaultOpclass: []bool{true, true},
				MatchesAttColl: []bool{true, false},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := postgresEquivalentIndexMatches(tc.index, tc.cand); got != tc.want {
				t.Fatalf("postgresEquivalentIndexMatches = %v, want %v", got, tc.want)
			}
		})
	}
}

// R6-1: On SQLite, healthy indexes must be verified via a read-only transaction
// without ever acquiring the writer lock, while missing/malformed indexes must
// retry transient SQLite busy/lock contention with bounded backoff.
func TestSQLiteHealthyIndexesSkipWriterLockAndRepairRetriesContention(t *testing.T) {
	registerSQLiteDriver()

	openBusyConn := func(dbPath string) *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dbPath,
		}, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		if err := db.Exec("PRAGMA busy_timeout = 100").Error; err != nil {
			t.Fatalf("set busy_timeout: %v", err)
		}
		return db
	}

	t.Run("healthy_indexes_succeed_while_writer_lock_held", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "healthy_lock_test.db")
		conn1 := openBusyConn(dbPath)
		conn2 := openBusyConn(dbPath)

		if err := conn1.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("initial EnsureResourceListIndexes: %v", err)
		}

		// Hold a BEGIN IMMEDIATE writer lock on conn2 for the entire duration
		// of EnsureResourceListIndexes on conn1 (far longer than conn1's 100ms
		// busy_timeout). If conn1 attempted a writer transaction, it would block
		// for 100ms and fail with "database is locked".
		sqlDB2, err := conn2.DB()
		if err != nil {
			t.Fatalf("conn2.DB: %v", err)
		}
		tx2, err := sqlDB2.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("conn2 BEGIN IMMEDIATE: %v", err)
		}
		released := false
		defer func() {
			if !released {
				_ = tx2.Rollback()
			}
		}()

		start := time.Now()
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("EnsureResourceListIndexes failed on healthy indexes while writer lock held: %v", err)
		}
		elapsed := time.Since(start)
		if elapsed >= 400*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes on healthy indexes took %v, expected immediate read-only return", elapsed)
		}

		// Confirm conn2 still held the writer lock by verifying a write
		// transaction on conn1 actually hits SQLITE_BUSY right now.
		writeErr := conn1.Transaction(func(tx *gorm.DB) error {
			return nil
		})
		if !isSQLiteBusyError(writeErr) {
			t.Fatalf("expected writer tx on conn1 while conn2 holds lock to fail with busy error, got %v", writeErr)
		}

		if err := tx2.Rollback(); err != nil {
			t.Fatalf("rollback tx2: %v", err)
		}
		released = true
	})

	t.Run("repair_retries_transient_writer_lock_contention", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "repair_lock_retry_test.db")
		conn1 := openBusyConn(dbPath)
		conn2 := openBusyConn(dbPath)

		if err := conn1.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("initial EnsureResourceListIndexes: %v", err)
		}
		if err := conn1.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}

		sqlDB2, err := conn2.DB()
		if err != nil {
			t.Fatalf("conn2.DB: %v", err)
		}
		tx2, err := sqlDB2.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("conn2 BEGIN IMMEDIATE: %v", err)
		}

		// Release conn2's writer lock after 300ms (3x conn1's 100ms
		// busy_timeout), forcing at least one SQLITE_BUSY retry.
		releaseDone := make(chan error, 1)
		go func() {
			time.Sleep(300 * time.Millisecond)
			releaseDone <- tx2.Rollback()
		}()

		if err := EnsureResourceListIndexes(conn1); err != nil {
			<-releaseDone
			t.Fatalf("EnsureResourceListIndexes failed to recover from transient 300ms writer lock: %v", err)
		}
		if err := <-releaseDone; err != nil {
			t.Fatalf("tx2 rollback: %v", err)
		}

		var xinfo []sqliteIndexKeyInfo
		if err := conn1.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
			t.Fatalf("inspect repaired index: %v", err)
		}
		if len(xinfo) != 3 || !asciiEqualFold(xinfo[0].Name, "name") || !asciiEqualFold(xinfo[0].Coll, "BINARY") {
			t.Fatalf("repaired idx_resources_name_prefix xinfo = %+v, want [name(BINARY), created_at, id]", xinfo)
		}
	})
}

// R6-2: SQLite identifier matching folds only ASCII ('A'..'Z' <-> 'a'..'z'),
// never Unicode equivalents such as U+017F ('ſ'). An index named
// idx_resources_name_prefix on distinct table "reſources" must be refused as a
// conflict and left intact rather than dropped as if it belonged to resources.
func TestSQLiteIdentifierASCIIEqualFoldRefusesUnicodeLongS(t *testing.T) {
	const longSTable = "re\u017fources" // "reſources"
	if !strings.EqualFold("resources", longSTable) {
		t.Fatal("sanity check: strings.EqualFold unexpectedly stopped folding U+017F")
	}
	if asciiEqualFold("resources", longSTable) {
		t.Fatal("asciiEqualFold must NOT fold U+017F to 's'")
	}
	if !asciiEqualFold("resources", "RESOURCES") {
		t.Fatal("asciiEqualFold must fold ASCII letters")
	}

	db, err := gorm.Open(sqlite.Open("file:sqlite_ascii_fold_long_s?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Discard,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}

	const longSIndexDDL = `CREATE INDEX idx_resources_name_prefix ON "re` + "\u017f" + `ources"(name)`
	for _, stmt := range []string{
		"CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
		`CREATE TABLE "` + longSTable + `" (id integer primary key, name text)`,
		longSIndexDDL,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	err = EnsureResourceListIndexes(db)
	if err == nil || !strings.Contains(err.Error(), longSTable) {
		t.Fatalf("EnsureResourceListIndexes err = %v, want conflict error naming %q", err, longSTable)
	}

	var row struct {
		TblName string `gorm:"column:tbl_name"`
		SQL     string `gorm:"column:sql"`
	}
	if err := db.Raw("SELECT tbl_name, sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_name_prefix'").Scan(&row).Error; err != nil {
		t.Fatalf("inspect sqlite_master: %v", err)
	}
	if row.TblName != longSTable || row.SQL != longSIndexDDL {
		t.Fatalf("distinct table %q index was dropped or modified: got %+v, want tbl=%q sql=%q", longSTable, row, longSTable, longSIndexDDL)
	}
}

// R7-1: On a shared-cache SQLite database, an uncommitted CREATE INDEX on
// another connection holds a schema lock that causes read-only sqlite_master
// inspection to fail with "database schema is locked" (SQLITE_LOCKED).
// EnsureResourceListIndexes must recognize this error as transient and retry
// the initial read-only inspection with bounded backoff (still skipping the
// writer lock once healthy indexes are verified).
func TestSQLiteReadOnlyInspectionRetriesSchemaLock(t *testing.T) {
	registerSQLiteDriver()

	if !isSQLiteBusyError(errors.New("database schema is locked: main")) {
		t.Fatal("isSQLiteBusyError must recognize \"database schema is locked\"")
	}
	if !isSQLiteBusyError(errors.New("SQLITE_LOCKED")) {
		t.Fatal("isSQLiteBusyError must recognize \"SQLITE_LOCKED\"")
	}

	openShared := func(dsn string) *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dsn,
		}, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		if err := db.Exec("PRAGMA busy_timeout = 50").Error; err != nil {
			t.Fatalf("set busy_timeout: %v", err)
		}
		return db
	}

	t.Run("healthy_indexes_retry_transient_schema_lock", func(t *testing.T) {
		dsn := "file:r7_1_schema_lock_healthy?mode=memory&cache=shared"
		conn1 := openShared(dsn)
		conn2 := openShared(dsn)

		if err := conn1.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("initial EnsureResourceListIndexes: %v", err)
		}

		sqlDB2, err := conn2.DB()
		if err != nil {
			t.Fatalf("conn2.DB: %v", err)
		}
		tx2, err := sqlDB2.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("conn2 BeginTx: %v", err)
		}
		if _, err := tx2.Exec("CREATE INDEX idx_temp_r7_1_schema_lock ON resources(name)"); err != nil {
			_ = tx2.Rollback()
			t.Fatalf("conn2 uncommitted CREATE INDEX: %v", err)
		}

		// Confirm read-only inspection on conn1 genuinely hits
		// "database schema is locked" while tx2 holds the schema lock.
		var probe []string
		probeErr := conn1.Transaction(func(tx *gorm.DB) error {
			return tx.Raw("SELECT tbl_name FROM sqlite_master WHERE type = 'index'").Scan(&probe).Error
		}, ReadOnlyTxOptions(conn1)...)
		if probeErr == nil || !strings.Contains(strings.ToLower(probeErr.Error()), "database schema is locked") {
			_ = tx2.Rollback()
			t.Fatalf("expected direct read-only probe to hit 'database schema is locked', got %v", probeErr)
		}

		releaseDone := make(chan error, 1)
		go func() {
			time.Sleep(200 * time.Millisecond)
			releaseDone <- tx2.Rollback()
		}()

		start := time.Now()
		err = EnsureResourceListIndexes(conn1)
		elapsed := time.Since(start)
		rollbackErr := <-releaseDone
		if rollbackErr != nil {
			t.Fatalf("tx2 rollback: %v", rollbackErr)
		}
		if err != nil {
			t.Fatalf("EnsureResourceListIndexes failed under transient schema lock: %v", err)
		}
		if elapsed < 150*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes returned too quickly (%v); expected retry across 200ms schema lock", elapsed)
		}
	})

	t.Run("missing_index_retries_transient_schema_lock_then_repairs", func(t *testing.T) {
		dsn := "file:r7_1_schema_lock_repair?mode=memory&cache=shared"
		conn1 := openShared(dsn)
		conn2 := openShared(dsn)

		if err := conn1.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("initial EnsureResourceListIndexes: %v", err)
		}
		if err := conn1.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}

		sqlDB2, err := conn2.DB()
		if err != nil {
			t.Fatalf("conn2.DB: %v", err)
		}
		tx2, err := sqlDB2.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("conn2 BeginTx: %v", err)
		}
		if _, err := tx2.Exec("CREATE INDEX idx_temp_r7_1_schema_lock_2 ON resources(name)"); err != nil {
			_ = tx2.Rollback()
			t.Fatalf("conn2 uncommitted CREATE INDEX: %v", err)
		}

		releaseDone := make(chan error, 1)
		go func() {
			time.Sleep(200 * time.Millisecond)
			releaseDone <- tx2.Rollback()
		}()

		err = EnsureResourceListIndexes(conn1)
		rollbackErr := <-releaseDone
		if rollbackErr != nil {
			t.Fatalf("tx2 rollback: %v", rollbackErr)
		}
		if err != nil {
			t.Fatalf("EnsureResourceListIndexes failed to repair after transient schema lock: %v", err)
		}

		var xinfo []sqliteIndexKeyInfo
		if err := conn1.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
			t.Fatalf("inspect repaired index: %v", err)
		}
		if len(xinfo) != 3 || !asciiEqualFold(xinfo[0].Name, "name") || !asciiEqualFold(xinfo[0].Coll, "BINARY") {
			t.Fatalf("repaired idx_resources_name_prefix xinfo = %+v, want [name(BINARY), created_at, id]", xinfo)
		}
	})
}

// R8-9: idx_resources_owner_name_prefix must require BINARY collation on
// owner_id as well as name so a malformed index built with
// (owner_id COLLATE NOCASE, name COLLATE BINARY, created_at, id) is repaired
// and SQLite uses COVERING INDEX idx_resources_owner_name_prefix
// (owner_id=? AND name>? AND name<?) for owner-filtered prefix counts.
func TestSQLiteOwnerNamePrefixIndexRequiresBinaryOwnerID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:r8_9_owner_id_binary_collation?mode=memory&cache=private"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	for _, stmt := range []string{
		"CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
		"CREATE INDEX idx_resources_owner_name_prefix ON resources(owner_id COLLATE NOCASE, name COLLATE BINARY, created_at, id)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("setup %q: %v", stmt, err)
		}
	}

	var before []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_owner_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&before).Error; err != nil {
		t.Fatalf("inspect before repair: %v", err)
	}
	if len(before) != 4 || !asciiEqualFold(before[0].Coll, "NOCASE") {
		t.Fatalf("setup expected NOCASE on owner_id, got %+v", before)
	}

	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	var after []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_owner_name_prefix') WHERE key = 1 ORDER BY seqno`).Scan(&after).Error; err != nil {
		t.Fatalf("inspect after repair: %v", err)
	}
	if len(after) != 4 ||
		!asciiEqualFold(after[0].Name, "owner_id") || after[0].Desc != 0 || !asciiEqualFold(after[0].Coll, "BINARY") ||
		!asciiEqualFold(after[1].Name, "name") || after[1].Desc != 0 || !asciiEqualFold(after[1].Coll, "BINARY") ||
		!asciiEqualFold(after[2].Name, "created_at") || !asciiEqualFold(after[3].Name, "id") {
		t.Fatalf("repaired idx_resources_owner_name_prefix xinfo = %+v, want [owner_id(BINARY), name(BINARY), created_at, id]", after)
	}

	countPlan := explainPlan(t, db, "SELECT count(*) FROM `resources` WHERE resources.owner_id = ? AND resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", 1, "/foo/bar/", "/foo/bar0")
	if !strings.Contains(countPlan, "COVERING INDEX idx_resources_owner_name_prefix (owner_id=? AND name>? AND name<?)") {
		t.Fatalf("owner-filtered prefix count did not seek covering idx_resources_owner_name_prefix with both owner_id and name range:\n%s", countPlan)
	}
}

// R9-8: retrySQLiteOnBusy must bound each attempt with the shared deadline
// context and never sleep up to the deadline only to launch another full
// busy_timeout transaction past it.
func TestSQLiteIndexRepairDeadlineBoundsBusyTimeout(t *testing.T) {
	registerSQLiteDriver()

	openConn := func(t *testing.T, dbPath string, busyTimeoutMs int) *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dbPath,
		}, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		if err := db.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeoutMs)).Error; err != nil {
			t.Fatalf("set busy_timeout=%d: %v", busyTimeoutMs, err)
		}
		return db
	}

	t.Run("long_busy_timeout_canceled_promptly_at_deadline", func(t *testing.T) {
		origMaxWait := sqliteIndexRepairMaxWait
		sqliteIndexRepairMaxWait = 150 * time.Millisecond
		t.Cleanup(func() { sqliteIndexRepairMaxWait = origMaxWait })

		dbPath := filepath.Join(t.TempDir(), "r9_8_long_busy_timeout.db")
		conn1 := openConn(t, dbPath, 5000) // 5s busy_timeout >> 150ms deadline
		conn2 := openConn(t, dbPath, 5000)

		if err := conn1.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("initial EnsureResourceListIndexes: %v", err)
		}
		if err := conn1.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}

		sqlDB2, err := conn2.DB()
		if err != nil {
			t.Fatalf("conn2.DB: %v", err)
		}
		tx2, err := sqlDB2.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("conn2 BEGIN IMMEDIATE: %v", err)
		}
		stopHold := make(chan struct{})
		releaseDone := make(chan error, 1)
		go func() {
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-stopHold:
			}
			releaseDone <- tx2.Rollback()
		}()
		t.Cleanup(func() {
			select {
			case <-stopHold:
			default:
				close(stopHold)
			}
			<-releaseDone
		})

		start := time.Now()
		err = EnsureResourceListIndexes(conn1)
		elapsed := time.Since(start)
		close(stopHold)

		if err == nil || !isSQLiteBusyError(err) {
			t.Fatalf("EnsureResourceListIndexes err = %v, want SQLite busy error", err)
		}
		if elapsed > 600*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes waited %v (exceeded 150ms deadline; likely waited past deadline in 5s busy_timeout)", elapsed)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes returned too early (%v); expected wait near 150ms deadline", elapsed)
		}
		var restoredTimeout int
		if err := conn1.Raw("PRAGMA busy_timeout").Scan(&restoredTimeout).Error; err != nil {
			t.Fatalf("read restored busy_timeout: %v", err)
		}
		if restoredTimeout != 5000 {
			t.Fatalf("conn1 busy_timeout after EnsureResourceListIndexes = %d, want restored 5000", restoredTimeout)
		}
	})

	t.Run("backoff_returns_immediately_instead_of_sleeping_to_deadline_and_retrying", func(t *testing.T) {
		origMaxWait := sqliteIndexRepairMaxWait
		origMinBackoff := sqliteIndexRepairMinBackoff
		sqliteIndexRepairMaxWait = 150 * time.Millisecond
		sqliteIndexRepairMinBackoff = 120 * time.Millisecond
		t.Cleanup(func() {
			sqliteIndexRepairMaxWait = origMaxWait
			sqliteIndexRepairMinBackoff = origMinBackoff
		})

		dbPath := filepath.Join(t.TempDir(), "r9_8_no_post_deadline_retry.db")
		conn1 := openConn(t, dbPath, 50) // returns SQLITE_BUSY in ~50ms; remaining (~100ms) < 120ms backoff
		conn2 := openConn(t, dbPath, 5000)

		if err := conn1.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := EnsureResourceListIndexes(conn1); err != nil {
			t.Fatalf("initial EnsureResourceListIndexes: %v", err)
		}
		if err := conn1.Exec("DROP INDEX idx_resources_name_prefix").Error; err != nil {
			t.Fatalf("drop index: %v", err)
		}

		sqlDB2, err := conn2.DB()
		if err != nil {
			t.Fatalf("conn2.DB: %v", err)
		}
		tx2, err := sqlDB2.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatalf("conn2 BEGIN IMMEDIATE: %v", err)
		}
		defer func() { _ = tx2.Rollback() }()

		start := time.Now()
		err = EnsureResourceListIndexes(conn1)
		elapsed := time.Since(start)

		if err == nil || !isSQLiteBusyError(err) {
			t.Fatalf("EnsureResourceListIndexes err = %v, want SQLite busy error", err)
		}
		if elapsed > 350*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes waited %v, expected prompt return once backoff >= remaining", elapsed)
		}
	})
}

// R10-7: SQLite's repair deadline must bound connection-pool acquisition so a
// saturated pool (e.g. SetMaxOpenConns(1) with the lone connection held) cannot
// hang indefinitely before retries begin, while an acquired connection must run
// its statements on baseCtx so a legitimate long-running CREATE INDEX is not
// cancelled when the acquisition deadline later passes.
func TestSQLiteIndexRepairDeadlineBoundsConnAcquisition(t *testing.T) {
	registerSQLiteDriver()

	t.Run("saturated_pool_returns_promptly_at_deadline", func(t *testing.T) {
		origMaxWait := sqliteIndexRepairMaxWait
		sqliteIndexRepairMaxWait = 150 * time.Millisecond
		t.Cleanup(func() { sqliteIndexRepairMaxWait = origMaxWait })

		dbPath := filepath.Join(t.TempDir(), "r10_7_pool_exhausted.db")
		db, err := gorm.Open(sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dbPath,
		}, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		if err := db.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}

		// Pin the pool's sole connection past sqliteIndexRepairMaxWait.
		heldConn, err := sqlDB.Conn(context.Background())
		if err != nil {
			t.Fatalf("acquire sole conn: %v", err)
		}
		defer func() { _ = heldConn.Close() }()

		start := time.Now()
		err = EnsureResourceListIndexes(db)
		elapsed := time.Since(start)

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("EnsureResourceListIndexes err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed < 100*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes returned too early (%v); expected wait near 150ms deadline", elapsed)
		}
		if elapsed > 600*time.Millisecond {
			t.Fatalf("EnsureResourceListIndexes waited %v (exceeded 150ms deadline while waiting on saturated pool)", elapsed)
		}
	})

	t.Run("acquired_conn_runs_on_baseCtx_after_deadline_passes", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "r10_7_post_deadline_query.db")
		db, err := gorm.Open(sqlite.Dialector{
			DriverName: SQLiteDriverName,
			DSN:        dbPath,
		}, &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		// Acquire immediately under a 150ms deadline, then wait past the
		// deadline (220ms) and execute a statement on conn: it must succeed
		// because baseCtx (not acqCtx) governs work after acquisition.
		deadline := time.Now().Add(150 * time.Millisecond)
		var got int
		err = withSQLitePinnedConn(db, context.Background(), deadline, func(conn *gorm.DB, _ int, _ bool) error {
			time.Sleep(220 * time.Millisecond)
			return conn.Raw("SELECT 42").Scan(&got).Error
		})
		if err != nil {
			t.Fatalf("query on acquired conn after acquisition deadline failed: %v", err)
		}
		if got != 42 {
			t.Fatalf("SELECT 42 = %d, want 42", got)
		}
	})
}

// R11-12: UTF-16 SQLite databases use substring fallbacks instead of binary
// prefix-range predicates, so EnsureResourceListIndexes must create the
// chronological/adjacent indexes while skipping the unused dedicated prefix
// indexes (idx_resources_name_prefix and idx_resources_owner_name_prefix).
func TestEnsureResourceListIndexesSkipsPrefixIndexesOnUTF16SQLite(t *testing.T) {
	for _, enc := range []string{"UTF-16le", "UTF-16be"} {
		t.Run(enc, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), strings.ToLower(enc)+".db")
			db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Discard})
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("db.DB: %v", err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })

			if err := db.Exec(fmt.Sprintf(`PRAGMA encoding = '%s'`, enc)).Error; err != nil {
				t.Fatalf("PRAGMA encoding = %s: %v", enc, err)
			}
			if err := db.Exec("CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)").Error; err != nil {
				t.Fatalf("create table: %v", err)
			}

			var actualEnc string
			if err := db.Raw("PRAGMA encoding").Scan(&actualEnc).Error; err != nil {
				t.Fatalf("read PRAGMA encoding: %v", err)
			}
			if !asciiEqualFold(strings.TrimSpace(actualEnc), enc) {
				t.Fatalf("PRAGMA encoding = %q, want %q", actualEnc, enc)
			}

			if err := EnsureResourceListIndexes(db); err != nil {
				t.Fatalf("EnsureResourceListIndexes on %s: %v", enc, err)
			}

			var created []string
			if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'resources'").Scan(&created).Error; err != nil {
				t.Fatalf("list sqlite indexes: %v", err)
			}
			have := make(map[string]bool, len(created))
			for _, name := range created {
				have[name] = true
			}

			for _, wantIdx := range []string{
				"idx_resources_owner_created",
				"idx_resources_adjacent_created",
				"idx_resources_created_at_id",
			} {
				if !have[wantIdx] {
					t.Errorf("[%s] expected chronological/adjacent index %s to be created; got %v", enc, wantIdx, created)
				}
			}
			for _, skipIdx := range []string{
				"idx_resources_name_prefix",
				"idx_resources_owner_name_prefix",
			} {
				if have[skipIdx] {
					t.Errorf("[%s] expected unused prefix index %s to be skipped on UTF-16 SQLite; got %v", enc, skipIdx, created)
				}
			}
		})
	}
}

// R12-2 & R12-3: Policy flags are strictly opt-in:
//   - refuseOtherTable is true ONLY on idx_resources_name_prefix and
//     idx_resources_owner_name_prefix (both SQLite and PostgreSQL), so legacy
//     index families such as jobFilterIndexes and resourceListIndexes still
//     repair stale non-unique indexes retained on backup tables while still
//     refusing to drop any UNIQUE index.
//   - allowEquivalent is true ONLY on PostgreSQL idx_resources_name_prefix and
//     idx_resources_owner_created.
func TestPlannedIndexPoliciesAndBackupTableRepairSQLite(t *testing.T) {
	t.Run("policy_flags_opt_in_only", func(t *testing.T) {
		type policy struct {
			refuseOtherTable bool
			allowEquivalent  bool
		}
		wantPG := map[string]policy{
			"idx_resources_owner_created_id":  {refuseOtherTable: false, allowEquivalent: false},
			"idx_resources_owner_created":     {refuseOtherTable: false, allowEquivalent: true},
			"idx_resources_adjacent_created":  {refuseOtherTable: false, allowEquivalent: false},
			"idx_resources_created_at_id":     {refuseOtherTable: false, allowEquivalent: false},
			"idx_resources_name_prefix":       {refuseOtherTable: true, allowEquivalent: true},
			"idx_resources_owner_name_prefix": {refuseOtherTable: true, allowEquivalent: false},
		}
		pgSpecs := resourceListIndexesFor("postgres", true)
		if len(pgSpecs) != len(wantPG) {
			t.Fatalf("postgres spec count = %d, want %d", len(pgSpecs), len(wantPG))
		}
		for _, spec := range pgSpecs {
			want, ok := wantPG[spec.name]
			if !ok {
				t.Fatalf("unexpected postgres spec %q", spec.name)
			}
			if spec.refuseOtherTable != want.refuseOtherTable || spec.allowEquivalent != want.allowEquivalent {
				t.Fatalf("postgres spec %q = {refuseOtherTable:%v, allowEquivalent:%v}, want %+v",
					spec.name, spec.refuseOtherTable, spec.allowEquivalent, want)
			}
		}

		wantSQLite := map[string]policy{
			"idx_resources_owner_created":     {refuseOtherTable: false, allowEquivalent: false},
			"idx_resources_adjacent_created":  {refuseOtherTable: false, allowEquivalent: false},
			"idx_resources_created_at_id":     {refuseOtherTable: false, allowEquivalent: false},
			"idx_resources_name_prefix":       {refuseOtherTable: true, allowEquivalent: false},
			"idx_resources_owner_name_prefix": {refuseOtherTable: true, allowEquivalent: false},
		}
		sqliteSpecs := resourceListIndexesFor("sqlite", true)
		if len(sqliteSpecs) != len(wantSQLite) {
			t.Fatalf("sqlite spec count = %d, want %d", len(sqliteSpecs), len(wantSQLite))
		}
		for _, spec := range sqliteSpecs {
			want, ok := wantSQLite[spec.name]
			if !ok {
				t.Fatalf("unexpected sqlite spec %q", spec.name)
			}
			if spec.refuseOtherTable != want.refuseOtherTable || spec.allowEquivalent != want.allowEquivalent {
				t.Fatalf("sqlite spec %q = {refuseOtherTable:%v, allowEquivalent:%v}, want %+v",
					spec.name, spec.refuseOtherTable, spec.allowEquivalent, want)
			}
		}
	})

	t.Run("sqlite_repairs_non_unique_backup_index_for_legacy_but_refuses_prefix_and_unique", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open("file:r12_2_sqlite_backup_policy?mode=memory&cache=private"), &gorm.Config{
			Logger: logger.Discard,
		})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		if sqlDB, err := db.DB(); err == nil {
			t.Cleanup(func() { _ = sqlDB.Close() })
		}
		for _, stmt := range []string{
			"CREATE TABLE resources (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
			"CREATE TABLE resources_backup (id integer primary key, name text, owner_id integer, resource_category_id integer, created_at datetime)",
			"CREATE INDEX idx_resources_owner_created ON resources_backup(owner_id, created_at)",
		} {
			if err := db.Exec(stmt).Error; err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}

		// Legacy resourceListIndexes index on a backup table is repaired onto resources.
		if err := EnsureResourceListIndexes(db); err != nil {
			t.Fatalf("EnsureResourceListIndexes over backup-table idx_resources_owner_created: %v", err)
		}
		var tbl string
		if err := db.Raw("SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_owner_created'").Scan(&tbl).Error; err != nil || tbl != "resources" {
			t.Fatalf("idx_resources_owner_created tbl_name = %q (%v), want resources", tbl, err)
		}

		// Newly added idx_resources_owner_name_prefix on another table is refused.
		if err := db.Exec("DROP INDEX idx_resources_owner_name_prefix").Error; err != nil {
			t.Fatalf("drop owner_name_prefix: %v", err)
		}
		const ownerOtherDDL = "CREATE INDEX idx_resources_owner_name_prefix ON resources_backup(owner_id, name)"
		if err := db.Exec(ownerOtherDDL).Error; err != nil {
			t.Fatalf("create backup owner_name_prefix: %v", err)
		}
		if err := EnsureResourceListIndexes(db); err == nil || !strings.Contains(err.Error(), "resources_backup") {
			t.Fatalf("EnsureResourceListIndexes err = %v, want resources_backup conflict for idx_resources_owner_name_prefix", err)
		}
		if err := db.Exec("DROP INDEX idx_resources_owner_name_prefix").Error; err != nil {
			t.Fatalf("cleanup owner_name_prefix: %v", err)
		}

		// A UNIQUE index on a backup table is STILL refused even for legacy indexes.
		if err := db.Exec("DROP INDEX idx_resources_owner_created").Error; err != nil {
			t.Fatalf("drop owner_created: %v", err)
		}
		if err := db.Exec("CREATE UNIQUE INDEX idx_resources_owner_created ON resources_backup(owner_id, created_at)").Error; err != nil {
			t.Fatalf("create unique backup index: %v", err)
		}
		if err := EnsureResourceListIndexes(db); err == nil || !strings.Contains(err.Error(), "unique") {
			t.Fatalf("EnsureResourceListIndexes over unique backup index err = %v, want unique conflict", err)
		}
		if err := db.Raw("SELECT tbl_name FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_owner_created'").Scan(&tbl).Error; err != nil || tbl != "resources_backup" {
			t.Fatalf("unique backup index was dropped or moved: tbl_name=%q (%v)", tbl, err)
		}
	})
}
