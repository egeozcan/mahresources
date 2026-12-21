package database_scopes

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"weak"

	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"mahresources/models"
)

func TestConvertMetaSortForSQLite(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "meta with double arrow no direction",
			input:    "meta->>'key_name'",
			expected: "json_extract(meta, '$.key_name')",
		},
		{
			name:     "meta with double arrow desc",
			input:    "meta->>'key_name' desc",
			expected: "json_extract(meta, '$.key_name') desc",
		},
		{
			name:     "meta with double arrow asc",
			input:    "meta->>'key_name' asc",
			expected: "json_extract(meta, '$.key_name') asc",
		},
		{
			name:     "meta with single arrow",
			input:    "meta->'key_name'",
			expected: "json_extract(meta, '$.key_name')",
		},
		{
			name:     "meta with single arrow desc",
			input:    "meta->'key_name' desc",
			expected: "json_extract(meta, '$.key_name') desc",
		},
		{
			name:     "non-meta column unchanged",
			input:    "created_at desc",
			expected: "created_at desc",
		},
		{
			name:     "simple column unchanged",
			input:    "name",
			expected: "name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertMetaSortForSQLite(tt.input, "")
			if result != tt.expected {
				t.Errorf("convertMetaSortForSQLite(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestConvertMetaSortForPostgresPreservesJSONType(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		tablePrefix string
		expected    string
	}{
		{"text extraction becomes JSONB extraction", "meta->>'score' asc", "", "meta->'score' asc"},
		{"table prefix is applied", "meta->>'score' desc", "resources.", "resources.meta->'score' desc"},
		{"single arrow remains type preserving", "meta->'score'", "groups.", "groups.meta->'score'"},
		{"non-meta sort is unchanged", "created_at desc", "resources.", "created_at desc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := convertMetaSortForPostgres(tt.input, tt.tablePrefix); got != tt.expected {
				t.Errorf("convertMetaSortForPostgres(%q, %q) = %q, want %q", tt.input, tt.tablePrefix, got, tt.expected)
			}
		})
	}
}

func TestValidateSortColumn(t *testing.T) {
	tests := []struct {
		input string
		valid bool
	}{
		{"name", true},
		{"name desc", true},
		{"name asc", true},
		{"created_at", true},
		{"created_at desc", true},
		{"meta->>'key_name'", true},
		{"meta->>'key_name' desc", true},
		{"meta->'key_name'", true},
		{"meta->'key_name' asc", true},
		{"", false},
		{"invalid-column", false},
		{"name; DROP TABLE users", false},
		{"meta->>'KEY'", false}, // uppercase not allowed
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := ValidateSortColumn(tt.input)
			if result != tt.valid {
				t.Errorf("ValidateSortColumn(%q) = %v, want %v", tt.input, result, tt.valid)
			}
		})
	}
}

func TestValidateResourceSortColumn(t *testing.T) {
	tests := []struct {
		input string
		valid bool
	}{
		// Valid resource columns
		{"id", true},
		{"id desc", true},
		{"name", true},
		{"name asc", true},
		{"name desc", true},
		{"created_at", true},
		{"created_at desc", true},
		{"updated_at asc", true},
		{"file_size desc", true},
		{"width", true},
		{"height", true},
		{"owner_id", true},
		{"resource_category_id", true},
		{"series_id", true},
		{"created_by_user_id", true},
		{"original_name asc", true},
		{"original_location", true},
		{"content_type", true},
		{"content_category", true},
		{"hash", true},
		// Valid meta sorts
		{"meta->>'rating' desc", true},
		{"meta->'score' asc", true},
		{"meta->>'key_name'", true},
		// SQL reserved words rejected
		{"order", false},
		{"order desc", false},
		{"select", false},
		{"group", false},
		{"where", false},
		{"union", false},
		{"limit", false},
		// SQL literals rejected
		{"null", false},
		{"null asc", false},
		{"true", false},
		{"false", false},
		// Unknown / credential / invalid syntax rejected
		{"no_such_col", false},
		{"share_token", false},
		{"password_hash", false},
		{"", false},
		{"name sideways", false},
		{"name; DROP TABLE resources", false},
		{"meta->>'KEY'", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := ValidateResourceSortColumn(tt.input); got != tt.valid {
				t.Errorf("ValidateResourceSortColumn(%q) = %v, want %v", tt.input, got, tt.valid)
			}
		})
	}
}

func TestResourceSortColumnsMatchModelSchema(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Resource{}); err != nil {
		t.Fatalf("automigrate Resource: %v", err)
	}
	colTypes, err := db.Migrator().ColumnTypes(&models.Resource{})
	if err != nil {
		t.Fatalf("ColumnTypes: %v", err)
	}

	actualCols := make(map[string]struct{}, len(colTypes))
	for _, ct := range colTypes {
		name := ct.Name()
		actualCols[name] = struct{}{}
		if _, ok := resourceSortColumns[name]; !ok {
			t.Errorf("models.Resource column %q is missing from resourceSortColumns allowlist", name)
		}
	}
	for col := range resourceSortColumns {
		if _, ok := actualCols[col]; !ok {
			t.Errorf("resourceSortColumns contains %q which is not a column on models.Resource", col)
		}
	}
}

func TestValidateDateString(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"date only", "2024-01-15", true},
		{"datetime with Z", "2024-01-15T10:30:00Z", true},
		{"datetime with offset", "2024-01-15T10:30:00+05:00", true},
		{"datetime with negative offset", "2024-01-15T10:30:00-08:00", true},
		{"datetime with seconds and Z", "2024-01-15T10:30:45Z", true},
		{"not-a-date", "not-a-date", false},
		{"yesterday", "yesterday", false},
		{"random text", "hello world", false},
		{"partial date", "2024-01", false},
		{"empty string", "", false},
		{"unix timestamp", "1705312200", false},
		{"date with slashes", "01/15/2024", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ValidateDateString(tt.input)
			if result != tt.valid {
				t.Errorf("ValidateDateString(%q) = %v, want %v", tt.input, result, tt.valid)
			}
		})
	}
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open test database: %v", err)
	}
	return db
}

func TestApplyDateRange_RejectsInvalidDates(t *testing.T) {
	db := openTestDB(t)

	// Invalid "before" date should cause an error
	result := ApplyDateRange(db, "", "not-a-date", "")
	if result.Error == nil {
		t.Error("ApplyDateRange should return error for invalid 'before' date 'not-a-date'")
	}

	// Invalid "after" date should cause an error
	db2 := openTestDB(t)
	result = ApplyDateRange(db2, "", "", "yesterday")
	if result.Error == nil {
		t.Error("ApplyDateRange should return error for invalid 'after' date 'yesterday'")
	}

	// Valid dates should not cause an error
	db3 := openTestDB(t)
	result = ApplyDateRange(db3, "", "2024-01-15", "2024-01-01")
	if result.Error != nil {
		t.Errorf("ApplyDateRange should not return error for valid dates, got: %v", result.Error)
	}

	// Empty dates should not cause an error (they are simply ignored)
	db4 := openTestDB(t)
	result = ApplyDateRange(db4, "", "", "")
	if result.Error != nil {
		t.Errorf("ApplyDateRange should not return error for empty dates, got: %v", result.Error)
	}
}

func TestApplyUpdatedDateRange_RejectsInvalidDates(t *testing.T) {
	db := openTestDB(t)

	// Invalid "before" date should cause an error
	result := ApplyUpdatedDateRange(db, "", "not-a-date", "")
	if result.Error == nil {
		t.Error("ApplyUpdatedDateRange should return error for invalid 'before' date")
	}

	// Invalid "after" date should cause an error
	db2 := openTestDB(t)
	result = ApplyUpdatedDateRange(db2, "", "", "yesterday")
	if result.Error == nil {
		t.Error("ApplyUpdatedDateRange should return error for invalid 'after' date")
	}

	// Valid dates should not cause an error
	db3 := openTestDB(t)
	result = ApplyUpdatedDateRange(db3, "", "2024-01-15T10:30:00Z", "2024-01-01")
	if result.Error != nil {
		t.Errorf("ApplyUpdatedDateRange should not return error for valid dates, got: %v", result.Error)
	}
}

func TestApplyPrefixFilter_SQLiteUTF16Databases(t *testing.T) {
	for _, tc := range []struct {
		name           string
		pragmaEncoding string
		wantEncoding   string
		columnCollate  string
	}{
		{name: "UTF-16le", pragmaEncoding: "UTF-16le", wantEncoding: "UTF-16le"},
		{name: "UTF-16be", pragmaEncoding: "UTF-16be", wantEncoding: "UTF-16be"},
		{name: "UTF-16le_COLLATE_NOCASE", pragmaEncoding: "UTF-16le", wantEncoding: "UTF-16le", columnCollate: " COLLATE NOCASE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := fmt.Sprintf("file:utf16_prefix_%s_%d?mode=memory&cache=private", tc.name, time.Now().UnixNano())
			db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("db.DB: %v", err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })

			if err := db.Exec(fmt.Sprintf("PRAGMA encoding = '%s'", tc.pragmaEncoding)).Error; err != nil {
				t.Fatalf("set PRAGMA encoding=%s: %v", tc.pragmaEncoding, err)
			}
			if err := db.Exec("CREATE TABLE items (id integer primary key, name text" + tc.columnCollate + ")").Error; err != nil {
				t.Fatalf("create table: %v", err)
			}
			var actualEnc string
			if err := db.Raw("PRAGMA encoding").Scan(&actualEnc).Error; err != nil {
				t.Fatalf("read PRAGMA encoding: %v", err)
			}
			if !strings.EqualFold(strings.TrimSpace(actualEnc), tc.wantEncoding) {
				t.Fatalf("PRAGMA encoding = %q, want %q", actualEnc, tc.wantEncoding)
			}

			seedNames := []string{
				"/foo/bar",
				"/foo/baz",
				"/fooįbar", // U+012F: false positive under UTF-16LE range >= '/foo/' AND < '/foo0'
				"/FOO/bar", // case-sensitivity check
				"/foo",     // shorter than "/foo/"
				"/\u00ff/a",
				"/\u0100/a", // U+0100 sorts BEFORE U+00FF in UTF-16LE
				"/😀/x",      // U+1F600 (supplementary plane / UTF-16 surrogate pair)
				"/😀/y",
				"/😁/z",
			}
			for _, name := range seedNames {
				if err := db.Exec("INSERT INTO items (name) VALUES (?)", name).Error; err != nil {
					t.Fatalf("insert %q: %v", name, err)
				}
			}

			// First check inside a transaction on SetMaxOpenConns(1) to verify
			// PRAGMA encoding probe on cache miss never deadlocks inside a tx.
			err = db.Transaction(func(tx *gorm.DB) error {
				if SQLiteSupportsBinaryUTF8Prefix(tx) {
					t.Fatalf("SQLiteSupportsBinaryUTF8Prefix(%s) = true, want false", tc.name)
				}
				var got []string
				if err := ApplyPrefixFilter(tx.Table("items"), "name", "/foo/").Pluck("name", &got).Error; err != nil {
					return err
				}
				slices.Sort(got)
				if !slices.Equal(got, []string{"/foo/bar", "/foo/baz"}) {
					t.Fatalf("tx prefix '/foo/' = %v, want [/foo/bar /foo/baz]", got)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("tx check failed: %v", err)
			}

			queryPrefix := func(prefix string) []string {
				t.Helper()
				var got []string
				if err := ApplyPrefixFilter(db.Table("items"), "name", prefix).Pluck("name", &got).Error; err != nil {
					t.Fatalf("query prefix %q: %v", prefix, err)
				}
				slices.Sort(got)
				return got
			}

			for _, q := range []struct {
				prefix string
				want   []string
			}{
				{prefix: "/foo/", want: []string{"/foo/bar", "/foo/baz"}},
				{prefix: "/\u00ff/", want: []string{"/\u00ff/a"}},
				{prefix: "/\u0100/", want: []string{"/\u0100/a"}},
				{prefix: "/😀/", want: []string{"/😀/x", "/😀/y"}},
			} {
				if got := queryPrefix(q.prefix); !slices.Equal(got, q.want) {
					t.Errorf("[%s] prefix %q = %v, want %v", tc.name, q.prefix, got, q.want)
				}
			}
		})
	}

	// Standard UTF-8 SQLite database reports true for SQLiteSupportsBinaryUTF8Prefix.
	utf8DB := openTestDB(t)
	if !SQLiteSupportsBinaryUTF8Prefix(utf8DB) {
		t.Fatal("standard UTF-8 SQLite database reported SQLiteSupportsBinaryUTF8Prefix = false, want true")
	}
}

// R6-5: When PRAGMA encoding fails on a live SQLite connection (closed DB or
// transient error such as a canceled context), SQLiteSupportsBinaryUTF8Prefix
// must fail closed (return false) without poisoning sqliteUTF8Cache, while
// explicit DryRun SQL inspection sessions without a live connection still
// return true.
func TestSQLiteSupportsBinaryUTF8Prefix_FailsClosedOnProbeError(t *testing.T) {
	t.Run("closed_db_fails_closed_without_caching", func(t *testing.T) {
		dsn := fmt.Sprintf("file:utf8_probe_closed_%d?mode=memory&cache=private", time.Now().UnixNano())
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close sqlDB: %v", err)
		}
		if SQLiteSupportsBinaryUTF8Prefix(db) {
			t.Fatal("SQLiteSupportsBinaryUTF8Prefix on closed DB = true, want false (fail closed)")
		}
		if _, cached := sqliteUTF8Cache.Load(sqlDB); cached {
			t.Fatal("PRAGMA encoding failure on closed DB was cached; expected cache to stay empty")
		}
	})

	t.Run("canceled_context_fails_closed_without_poisoning_cache", func(t *testing.T) {
		dsn := fmt.Sprintf("file:utf8_probe_canceled_%d?mode=memory&cache=private", time.Now().UnixNano())
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		if SQLiteSupportsBinaryUTF8Prefix(db.WithContext(canceledCtx)) {
			t.Fatal("SQLiteSupportsBinaryUTF8Prefix with canceled context = true, want false (fail closed)")
		}
		if _, cached := sqliteUTF8Cache.Load(sqlDB); cached {
			t.Fatal("transient PRAGMA encoding failure poisoned sqliteUTF8Cache")
		}

		// Subsequent call with a healthy context succeeds and caches true.
		if !SQLiteSupportsBinaryUTF8Prefix(db) {
			t.Fatal("SQLiteSupportsBinaryUTF8Prefix with healthy context = false, want true")
		}
		v, cached := sqliteUTF8Cache.Load(sqlDB)
		if !cached || v != true {
			t.Fatalf("sqliteUTF8Cache after healthy probe = (%v, %v), want (true, true)", v, cached)
		}
	})

	t.Run("explicit_dry_run_returns_true", func(t *testing.T) {
		dsn := fmt.Sprintf("file:utf8_probe_dryrun_%d?mode=memory&cache=private", time.Now().UnixNano())
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("db.DB: %v", err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close sqlDB: %v", err)
		}
		dryDB := db.Session(&gorm.Session{DryRun: true})
		if !SQLiteSupportsBinaryUTF8Prefix(dryDB) {
			t.Fatal("SQLiteSupportsBinaryUTF8Prefix on explicit DryRun session = false, want true")
		}
	})
}

// R8-4: When SHOW server_encoding fails on a live PostgreSQL connection (or no
// connection is available on a non-DryRun session),
// PostgresSupportsBinaryUTF8Prefix must fail closed (return false) without
// poisoning postgresUTF8Cache, while explicit DryRun PostgreSQL sessions still
// return true and emit indexed COLLATE pg_catalog."C" range bounds.
func TestPostgresSupportsBinaryUTF8Prefix_FailsClosedOnProbeError(t *testing.T) {
	openClosedSQLDB := func(t *testing.T) *gorm.DB {
		t.Helper()
		dsn := fmt.Sprintf("file:pg_utf8_probe_closed_%d?mode=memory&cache=private", time.Now().UnixNano())
		sqDB, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatalf("open sqlite handle for closed sql.DB: %v", err)
		}
		rawDB, err := sqDB.DB()
		if err != nil {
			t.Fatalf("sqDB.DB: %v", err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatalf("close rawDB: %v", err)
		}
		pgDB, err := gorm.Open(postgres.New(postgres.Config{Conn: rawDB}), &gorm.Config{DisableAutomaticPing: true})
		if err != nil {
			t.Fatalf("open postgres dialector with closed conn: %v", err)
		}
		return pgDB
	}

	t.Run("closed_db_fails_closed_without_caching_and_uses_left_predicate", func(t *testing.T) {
		pgDB := openClosedSQLDB(t)
		sqlDB := underlyingSQLDB(pgDB)
		if sqlDB == nil {
			t.Fatal("expected non-nil underlying *sql.DB")
		}

		if PostgresSupportsBinaryUTF8Prefix(pgDB) {
			t.Fatal("PostgresSupportsBinaryUTF8Prefix on closed DB = true, want false (fail closed)")
		}
		if _, cached := postgresUTF8Cache.Load(sqlDB); cached {
			t.Fatal("SHOW server_encoding failure on closed DB was cached; expected cache to stay empty")
		}

		// When non-UTF-8 (or probe fails), ApplyPrefixFilter must emit the
		// encoding-independent bytea fallback using convert_to(col, 'UTF8') so
		// unrepresentable characters (e.g. emoji on LATIN1) never trigger a
		// PostgreSQL client->server text encoding error.
		postgresUTF8Cache.Store(sqlDB, false)
		t.Cleanup(func() { postgresUTF8Cache.Delete(sqlDB) })

		for _, prefix := range []string{"ÿ", "/😀/"} {
			stmt := ApplyPrefixFilter(
				pgDB.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}),
				"resources.name",
				prefix,
			).Find(&[]models.Resource{}).Statement
			gotSQL := stmt.SQL.String()
			wantFrag := `substring(convert_to(resources.name, 'UTF8') FROM 1 FOR $1) = $2`
			if !strings.Contains(gotSQL, wantFrag) {
				t.Fatalf("non-UTF-8 Postgres SQL for %q = %q, want %q", prefix, gotSQL, wantFrag)
			}
			wantBytes := []byte(prefix)
			if len(stmt.Vars) != 2 {
				t.Fatalf("non-UTF-8 Postgres vars for %q = %#v, want 2 args", prefix, stmt.Vars)
			}
			gotLen, okLen := stmt.Vars[0].(int)
			gotBytes, okBytes := stmt.Vars[1].([]byte)
			if !okLen || gotLen != len(wantBytes) || !okBytes || !bytes.Equal(gotBytes, wantBytes) {
				t.Fatalf("non-UTF-8 Postgres vars for %q = %#v, want [%d %x]", prefix, stmt.Vars, len(wantBytes), wantBytes)
			}
		}

		// ApplyOwnerPrefixFilter on non-UTF-8 Postgres must also delegate to
		// the bytea fallback without emitting left(resources.name, 256).
		ownerNonUTF8Stmt := ApplyOwnerPrefixFilter(
			pgDB.Session(&gorm.Session{DryRun: true}).Model(&models.Resource{}),
			"resources.name",
			"/😀/",
		).Find(&[]models.Resource{}).Statement
		if strings.Contains(ownerNonUTF8Stmt.SQL.String(), "left(resources.name") {
			t.Fatalf("non-UTF-8 ApplyOwnerPrefixFilter unexpectedly emitted left(): %q", ownerNonUTF8Stmt.SQL.String())
		}
		if !strings.Contains(ownerNonUTF8Stmt.SQL.String(), `substring(convert_to(resources.name, 'UTF8') FROM 1 FOR $1) = $2`) {
			t.Fatalf("non-UTF-8 ApplyOwnerPrefixFilter SQL = %q", ownerNonUTF8Stmt.SQL.String())
		}
	})

	t.Run("explicit_dry_run_without_live_conn_returns_true_and_uses_range", func(t *testing.T) {
		pgDB := openClosedSQLDB(t)
		dryDB := pgDB.Session(&gorm.Session{DryRun: true})
		if !PostgresSupportsBinaryUTF8Prefix(dryDB) {
			t.Fatal("PostgresSupportsBinaryUTF8Prefix on explicit DryRun session = false, want true")
		}

		stmt := ApplyPrefixFilter(
			dryDB.Model(&models.Resource{}),
			"resources.name",
			"/foo/",
		).Find(&[]models.Resource{}).Statement
		gotSQL := stmt.SQL.String()
		if !strings.Contains(gotSQL, `resources.name COLLATE pg_catalog."C" >= $1 AND resources.name COLLATE pg_catalog."C" < $2`) {
			t.Fatalf("DryRun Postgres SQL = %q, want COLLATE pg_catalog.\"C\" >= / < range", gotSQL)
		}

		// R11-1: For prefixes <= 256 runes, ApplyOwnerPrefixFilter emits the
		// exact bounded left(col, 256) range (avoiding redundant BitmapAnd with
		// idx_resources_name_prefix); for > 256 runes, it pairs equality on the
		// 256-rune head with the full-column exact residual range predicate.
		shortOwnerStmt := ApplyOwnerPrefixFilter(
			dryDB.Model(&models.Resource{}),
			"resources.name",
			"/foo/",
		).Find(&[]models.Resource{}).Statement
		shortSQL := shortOwnerStmt.SQL.String()
		if !strings.Contains(shortSQL, `left(resources.name, 256) COLLATE pg_catalog."C" >= $1 AND left(resources.name, 256) COLLATE pg_catalog."C" < $2`) ||
			len(shortOwnerStmt.Vars) != 2 {
			t.Fatalf("ApplyOwnerPrefixFilter short SQL = %q vars=%v", shortSQL, shortOwnerStmt.Vars)
		}

		// Exact 256-rune prefix still uses only the exact bounded range on left(col, 256).
		exact256 := strings.Repeat("a", models.PostgresOwnerNamePrefixKeyRunes)
		exact256Stmt := ApplyOwnerPrefixFilter(
			dryDB.Model(&models.Resource{}),
			"resources.name",
			exact256,
		).Find(&[]models.Resource{}).Statement
		if !strings.Contains(exact256Stmt.SQL.String(), `left(resources.name, 256) COLLATE pg_catalog."C" >= $1 AND left(resources.name, 256) COLLATE pg_catalog."C" < $2`) ||
			len(exact256Stmt.Vars) != 2 {
			t.Fatalf("ApplyOwnerPrefixFilter exact-256 SQL = %q vars=%d", exact256Stmt.SQL.String(), len(exact256Stmt.Vars))
		}

		// >256-rune multi-byte prefix emits equality on the first 256 runes plus
		// the full exact residual range predicate.
		head256 := strings.Repeat("é", models.PostgresOwnerNamePrefixKeyRunes)
		longPrefix := head256 + "/tail/"
		longOwnerStmt := ApplyOwnerPrefixFilter(
			dryDB.Model(&models.Resource{}),
			"resources.name",
			longPrefix,
		).Find(&[]models.Resource{}).Statement
		longSQL := longOwnerStmt.SQL.String()
		if !strings.Contains(longSQL, `left(resources.name, 256) COLLATE pg_catalog."C" = $1`) ||
			!strings.Contains(longSQL, `resources.name COLLATE pg_catalog."C" >= $2 AND resources.name COLLATE pg_catalog."C" < $3`) {
			t.Fatalf("ApplyOwnerPrefixFilter >256-rune SQL = %q", longSQL)
		}
		if len(longOwnerStmt.Vars) != 3 || longOwnerStmt.Vars[0] != head256 || longOwnerStmt.Vars[1] != longPrefix {
			t.Fatalf("ApplyOwnerPrefixFilter >256-rune vars mismatch: len=%d", len(longOwnerStmt.Vars))
		}

		// MaxRune prefix (!hasUpper) emits >= without upper bound.
		maxPrefix := string(rune(0x10FFFF))
		maxOwnerStmt := ApplyOwnerPrefixFilter(
			dryDB.Model(&models.Resource{}),
			"resources.name",
			maxPrefix,
		).Find(&[]models.Resource{}).Statement
		maxSQL := maxOwnerStmt.SQL.String()
		if !strings.Contains(maxSQL, `left(resources.name, 256) COLLATE pg_catalog."C" >= $1`) ||
			len(maxOwnerStmt.Vars) != 1 ||
			strings.Contains(maxSQL, `<`) {
			t.Fatalf("ApplyOwnerPrefixFilter MaxRune SQL = %q vars=%v", maxSQL, maxOwnerStmt.Vars)
		}
	})

	t.Run("nil_and_non_postgres_return_false", func(t *testing.T) {
		if PostgresSupportsBinaryUTF8Prefix(nil) {
			t.Fatal("PostgresSupportsBinaryUTF8Prefix(nil) = true, want false")
		}
		sqliteDB := openTestDB(t)
		if PostgresSupportsBinaryUTF8Prefix(sqliteDB) {
			t.Fatal("PostgresSupportsBinaryUTF8Prefix(sqlite) = true, want false")
		}
	})
}

// R9-9: sqliteUTF8Cache and postgresUTF8Cache must NOT retain strong pointers
// to closed *sql.DB pools. Once a *sql.DB is closed and unreachable, GC +
// runtime.AddCleanup must automatically evict its weak cache entry.
func TestDBBoolCache_EvictsClosedSQLDBOnGC(t *testing.T) {
	waitEvicted := func(t *testing.T, cache *dbBoolCache, wk weak.Pointer[sql.DB], label string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			runtime.GC()
			if _, exists := cache.m.Load(wk); !exists {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s entry was not evicted after *sql.DB was closed and garbage-collected", label)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	t.Run("sqliteUTF8Cache_evicts_on_gc", func(t *testing.T) {
		var wk weak.Pointer[sql.DB]
		func() {
			dsn := fmt.Sprintf("file:r9_9_sqlite_weak_%d?mode=memory&cache=private", time.Now().UnixNano())
			db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("db.DB: %v", err)
			}
			if !SQLiteSupportsBinaryUTF8Prefix(db) {
				t.Fatal("expected UTF-8 SQLite DB to return true")
			}
			if v, ok := sqliteUTF8Cache.Load(sqlDB); !ok || !v {
				t.Fatalf("sqliteUTF8Cache.Load = (%v, %v), want (true, true)", v, ok)
			}
			wk = weak.Make(sqlDB)
			if err := sqlDB.Close(); err != nil {
				t.Fatalf("close sqlDB: %v", err)
			}
			runtime.KeepAlive(sqlDB)
		}()

		waitEvicted(t, &sqliteUTF8Cache, wk, "sqliteUTF8Cache")
		if wk.Value() != nil {
			t.Fatal("weak.Pointer[sql.DB] still non-nil after eviction")
		}
	})

	t.Run("postgresUTF8Cache_evicts_on_gc", func(t *testing.T) {
		var wk weak.Pointer[sql.DB]
		func() {
			dsn := fmt.Sprintf("file:r9_9_pg_weak_%d?mode=memory&cache=private", time.Now().UnixNano())
			db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
			if err != nil {
				t.Fatalf("open sqlite handle: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("db.DB: %v", err)
			}
			postgresUTF8Cache.Store(sqlDB, true)
			if v, ok := postgresUTF8Cache.Load(sqlDB); !ok || !v {
				t.Fatalf("postgresUTF8Cache.Load = (%v, %v), want (true, true)", v, ok)
			}
			// Overwriting an existing entry must keep working without leaking.
			postgresUTF8Cache.Store(sqlDB, false)
			if v, ok := postgresUTF8Cache.Load(sqlDB); !ok || v {
				t.Fatalf("postgresUTF8Cache.Load after overwrite = (%v, %v), want (false, true)", v, ok)
			}
			wk = weak.Make(sqlDB)
			if err := sqlDB.Close(); err != nil {
				t.Fatalf("close sqlDB: %v", err)
			}
			runtime.KeepAlive(sqlDB)
		}()

		waitEvicted(t, &postgresUTF8Cache, wk, "postgresUTF8Cache")
		if wk.Value() != nil {
			t.Fatal("weak.Pointer[sql.DB] still non-nil after eviction")
		}
	})
}
