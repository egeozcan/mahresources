package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gorm.io/gorm"

	"mahresources/constants"
	"mahresources/fts"
	"mahresources/models"
)

// migrateEverything builds the schema a server start builds: the model
// migration, the durable job core and, on SQLite, the full-text indexes.
func migrateEverything(t *testing.T, db *gorm.DB, dsn string) {
	t.Helper()
	// The startup wrapper, so tables it adds (the SQLite sequence journal) are
	// classified too.
	if err := migrateModelsPreservingSequences(db); err != nil {
		t.Fatalf("migrateModelsPreservingSequences: %v", err)
	}
	if err := migrateJobCore(db, dsn); err != nil {
		t.Fatalf("migrateJobCore: %v", err)
	}
	if db.Dialector.Name() == "sqlite" {
		if err := fts.NewSQLiteFTS().Setup(db); err != nil {
			t.Fatalf("FTS setup: %v", err)
		}
	}
}

// assertEveryTableClassified fails for a migrated table the saved-SQL table
// list does not decide, and for an entry in that list naming no table.
func assertEveryTableClassified(t *testing.T, tables []string, sqlite bool) {
	t.Helper()
	if len(tables) < 20 {
		t.Fatalf("only %d tables found (%v); the schema was not migrated", len(tables), tables)
	}
	present := map[string]bool{}
	for _, table := range tables {
		present[table] = true
		if !models.IsSavedSQLClassifiedTable(table) {
			t.Errorf("table %s is neither allowed nor denied to saved SQL; add it to savedSQLTables in models/saved_sql_tables.go", table)
		}
	}
	for table := range models.SavedSQLTableClassifications() {
		if !present[table] && (sqlite || table != models.SequenceJournalTable) {
			t.Errorf("savedSQLTables names %s, which the migration does not create", table)
		}
	}
}

// GitHub #87: saved SQL reads only tables on an allow-list, and every table
// the server creates is on it as allowed or denied, so a new table cannot
// become readable by default or be forgotten.
func TestSavedSQLTablesClassifyEveryMigratedTable(t *testing.T) {
	db, _, err := models.CreateDatabaseConnection(constants.DbTypeSqlite, filepath.Join(t.TempDir(), "schema.db"), "", 0)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	migrateEverything(t, db, "")

	var tables []string
	if err := db.Raw(`SELECT name FROM sqlite_master WHERE type IN ('table', 'view')
		AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`).Scan(&tables).Error; err != nil {
		t.Fatal(err)
	}
	assertEveryTableClassified(t, tables, true)
}

// credentialLikeColumn matches column names that suggest a secret.
var credentialLikeColumn = regexp.MustCompile(`token|secret|passw|api_?key|credential|cookie|session|salt`)

// reviewedNonCredentialColumns are columns of allowed tables whose names match
// credentialLikeColumn but which hold no secret.
var reviewedNonCredentialColumns = map[string]bool{}

// #153: a table saved SQL may read can still hold a credential in one column,
// as notes.share_token does. A credential-looking column added to an allowed
// table fails here until someone lists it in models/credential_columns.go (and
// so hides it from saved SQL) or records here that it is no secret.
func TestSavedSQLAllowedTablesDecideEveryCredentialLikeColumn(t *testing.T) {
	db, _, err := models.CreateDatabaseConnection(constants.DbTypeSqlite, filepath.Join(t.TempDir(), "schema.db"), "", 0)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	migrateEverything(t, db, "")

	sawShareToken := false
	for _, table := range models.SavedSQLAllowedTables() {
		var columns []string
		if err := db.Raw("SELECT name FROM pragma_table_xinfo(?)", table).Scan(&columns).Error; err != nil {
			t.Fatal(err)
		}
		for _, column := range columns {
			key := table + "." + strings.ToLower(column)
			if key == "notes.share_token" {
				sawShareToken = true
			}
			if !credentialLikeColumn.MatchString(strings.ToLower(column)) {
				continue
			}
			if !models.IsCredentialColumn(table, column) && !reviewedNonCredentialColumns[key] {
				t.Errorf("%s looks like a credential on a table saved SQL may read; list it in models/credential_columns.go or in reviewedNonCredentialColumns", key)
			}
		}
	}
	if !sawShareToken {
		t.Fatal("notes.share_token not found; the schema was not migrated")
	}
	for table, columns := range models.CredentialColumns() {
		for _, column := range columns {
			var n int
			if err := db.Raw("SELECT count(*) FROM pragma_table_xinfo(?) WHERE name = ?", table, column).Scan(&n).Error; err != nil || n != 1 {
				t.Errorf("credential column %s.%s is not in the migrated schema (n=%d, err=%v)", table, column, n, err)
			}
		}
	}
}
