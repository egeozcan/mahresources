package models

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// EnsureResourceListIndexes creates idx_resources_name on SQLite when missing
// and repairs malformed/partial/unique/wrong-collation indexes under that name,
// so prefix searches (?NamePrefix=/foo/bar/) always seek the BINARY name B-tree.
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

	plan := explainPlan(t, db, "SELECT * FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ? ORDER BY created_at desc LIMIT 50", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(plan, "idx_resources_name") || strings.Contains(plan, "SCAN resources") {
		t.Fatalf("prefix query does not seek idx_resources_name:\n%s", plan)
	}

	countPlan := explainPlan(t, db, "SELECT count(*) FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ?", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(countPlan, "COVERING INDEX idx_resources_name") {
		t.Fatalf("prefix count does not use covering idx_resources_name:\n%s", countPlan)
	}

	// An existing healthy plain index on a standard TEXT column (whose default
	// collation is BINARY) is accepted without rebuilding.
	if err := db.Exec("DROP INDEX idx_resources_name").Error; err != nil {
		t.Fatalf("drop: %v", err)
	}
	const plainGormDDL = "CREATE INDEX idx_resources_name ON resources(name)"
	if err := db.Exec(plainGormDDL).Error; err != nil {
		t.Fatalf("create plain index: %v", err)
	}
	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("ensure pass on healthy plain index: %v", err)
	}
	var keptSQL string
	if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_resources_name'").Scan(&keptSQL).Error; err != nil {
		t.Fatalf("inspect kept sql: %v", err)
	}
	if keptSQL != plainGormDDL {
		t.Fatalf("healthy BINARY index was needlessly rebuilt: got %q, want %q", keptSQL, plainGormDDL)
	}

	// Repair pass replaces a partial, unique, wrong-column, DESC, or wrong-collation
	// (COLLATE NOCASE) index under the same name.
	for _, wrong := range []string{
		"CREATE INDEX idx_resources_name ON resources(name) WHERE owner_id = 1",
		"CREATE UNIQUE INDEX idx_resources_name ON resources(name)",
		"CREATE INDEX idx_resources_name ON resources(owner_id)",
		"CREATE INDEX idx_resources_name ON resources(name COLLATE NOCASE)",
		"CREATE INDEX idx_resources_name ON resources(name DESC)",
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
		var xinfo []sqliteIndexKeyInfo
		if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
			t.Fatalf("inspect xinfo after %q: %v", wrong, err)
		}
		if len(xinfo) != 1 || xinfo[0].Name != "name" || xinfo[0].Desc != 0 || !strings.EqualFold(xinfo[0].Coll, "BINARY") {
			t.Fatalf("after %q, idx_resources_name xinfo = %+v, want [{Name:name Desc:0 Coll:BINARY}]", wrong, xinfo)
		}
		repairedPlan := explainPlan(t, db, "SELECT * FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ? ORDER BY created_at desc LIMIT 50", "/foo/bar/", "/foo/bar0")
		if !strings.Contains(repairedPlan, "idx_resources_name") || strings.Contains(repairedPlan, "SCAN resources") {
			t.Fatalf("after repairing %q, prefix query does not seek idx_resources_name:\n%s", wrong, repairedPlan)
		}
	}
}

// Even if the SQLite resources.name column was declared COLLATE NOCASE,
// EnsureResourceListIndexes rebuilds idx_resources_name with explicit COLLATE
// BINARY so exact-case range queries seek the index and stay case-sensitive.
func TestNamePrefixIndexOnCollateNocaseColumnSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:resource_name_prefix_nocase_col?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	for _, statement := range []string{
		"CREATE TABLE resources (id integer primary key, name text COLLATE NOCASE, owner_id integer, resource_category_id integer, created_at datetime)",
		"CREATE INDEX idx_resources_name ON resources(name)", // inherits NOCASE from column
		"INSERT INTO resources (name, created_at) VALUES ('/foo/bar/exact.jpg', '2026-01-01'), ('/FOO/bar/upper.jpg', '2026-01-02'), ('/foo/bar0/after.jpg', '2026-01-03')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("setup %q: %v", statement, err)
		}
	}

	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes: %v", err)
	}

	var xinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
		t.Fatalf("inspect xinfo: %v", err)
	}
	if len(xinfo) != 1 || xinfo[0].Name != "name" || !strings.EqualFold(xinfo[0].Coll, "BINARY") {
		t.Fatalf("idx_resources_name xinfo = %+v, want BINARY collation", xinfo)
	}

	plan := explainPlan(t, db, "SELECT * FROM `resources` WHERE resources.name COLLATE BINARY >= ? AND resources.name COLLATE BINARY < ? ORDER BY created_at desc LIMIT 50", "/foo/bar/", "/foo/bar0")
	if !strings.Contains(plan, "idx_resources_name") || strings.Contains(plan, "SCAN resources") {
		t.Fatalf("COLLATE NOCASE column prefix query did not seek idx_resources_name:\n%s", plan)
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
		"CREATE INDEX idx_resources_name ON resources(name COLLATE NOCASE)",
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
	if err := setupDB.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name') WHERE key = 1 ORDER BY seqno`).Scan(&xinfo).Error; err != nil {
		t.Fatalf("inspect xinfo: %v", err)
	}
	if len(xinfo) != 1 || xinfo[0].Name != "name" || !strings.EqualFold(xinfo[0].Coll, "BINARY") {
		t.Fatalf("after concurrent repair, idx_resources_name xinfo = %+v, want BINARY", xinfo)
	}
}

// An unrelated planned index without an explicit COLLATE clause on a
// TEXT COLLATE NOCASE column inherits NOCASE when SQLite builds it, so a
// second ensurePlannedIndexes pass must accept it without dropping and
// rebuilding on every startup. Meanwhile, idx_resources_name explicitly
// requests COLLATE BINARY and still rebuilds an inherited NOCASE index.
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
		"CREATE INDEX idx_resources_name ON resources(name)", // inherits NOCASE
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

	// Contrast: idx_resources_name explicitly specifies COLLATE BINARY, so pass 1
	// rebuilds the inherited NOCASE index to BINARY, and pass 2 leaves it alone.
	vRes0 := schemaVersion()
	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes pass 1: %v", err)
	}
	vRes1 := schemaVersion()
	if vRes1 == vRes0 {
		t.Fatal("expected EnsureResourceListIndexes to rebuild inherited NOCASE idx_resources_name")
	}
	var resXinfo []sqliteIndexKeyInfo
	if err := db.Raw(`SELECT COALESCE(name, '') AS name, "desc" AS "desc", coll FROM pragma_index_xinfo('idx_resources_name') WHERE key = 1 ORDER BY seqno`).Scan(&resXinfo).Error; err != nil {
		t.Fatalf("inspect idx_resources_name xinfo: %v", err)
	}
	if len(resXinfo) != 1 || !strings.EqualFold(resXinfo[0].Coll, "BINARY") {
		t.Fatalf("idx_resources_name xinfo = %+v, want BINARY", resXinfo)
	}
	if err := EnsureResourceListIndexes(db); err != nil {
		t.Fatalf("EnsureResourceListIndexes pass 2: %v", err)
	}
	vRes2 := schemaVersion()
	if vRes2 != vRes1 {
		t.Fatalf("EnsureResourceListIndexes pass 2 needlessly modified schema (%d -> %d)", vRes1, vRes2)
	}
}

func TestPostgresPlannedIndexMatchesCollationSpellings(t *testing.T) {
	idx := resourceNamePrefixIndexPostgres
	plainIdx := plannedIndex{"idx_resources_owner_created", "resources", "owner_id, created_at"}
	cases := []struct {
		name       string
		index      plannedIndex
		def        string
		collations string
		keyCols    []string
		want       bool
	}{
		{
			name:       "explicit COLLATE C spelling",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: "C",
			keyCols:    []string{"name"},
			want:       true,
		},
		{
			name:       "column already COLLATE C (pg_get_indexdef omits COLLATE)",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name)`,
			collations: "C",
			keyCols:    []string{"name"},
			want:       true,
		},
		{
			name:       "wrong quoted mixed-case column Name rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree ("Name" COLLATE "C")`,
			collations: "C",
			keyCols:    []string{"Name"},
			want:       false,
		},
		{
			name:       "wrong quoted mixed-case column on plain index rejected",
			index:      plainIdx,
			def:        `CREATE INDEX idx_resources_owner_created ON public.resources USING btree ("Owner_Id", created_at)`,
			collations: ",",
			keyCols:    []string{"Owner_Id", "created_at"},
			want:       false,
		},
		{
			name:       "expression key (empty attname) rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: "C",
			keyCols:    []string{""},
			want:       false,
		},
		{
			name:       "bare name with default (non-C) collation rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name)`,
			collations: "default",
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "bare name with nondeterministic ICU collation rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name)`,
			collations: "nd_ci",
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "legacy text_pattern_ops rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name text_pattern_ops)`,
			collations: "default",
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "DESC direction rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C" DESC)`,
			collations: "C",
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "UNIQUE index rejected",
			index:      idx,
			def:        `CREATE UNIQUE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C")`,
			collations: "C",
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "partial index rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING btree (name COLLATE "C") WHERE (owner_id IS NOT NULL)`,
			collations: "C",
			keyCols:    []string{"name"},
			want:       false,
		},
		{
			name:       "hash access method rejected",
			index:      idx,
			def:        `CREATE INDEX idx_resources_name_prefix ON public.resources USING hash (name COLLATE "C")`,
			collations: "C",
			keyCols:    []string{"name"},
			want:       false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := postgresPlannedIndexMatches(tc.index, tc.def, tc.collations, tc.keyCols); got != tc.want {
				t.Fatalf("postgresPlannedIndexMatches(%q, %q, %v) = %v, want %v", tc.def, tc.collations, tc.keyCols, got, tc.want)
			}
		})
	}
}
