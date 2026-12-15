package arch

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestEverySQLiteOpenerHasTheStatisticsFunctions: MRQL's MEDIAN, PERCENTILE,
// STDDEV and VARIANCE compile to SQLite functions that models/sqlitestats
// registers. A file allowed to open a SQLite handle (sqliteOpeners) must install
// them, through the production driver's ConnectHook or the sqlitestats test
// driver, or a statistics query on that handle fails with "no such function".
// A third opener added to the chokepoint map has to get them too.
func TestEverySQLiteOpenerHasTheStatisticsFunctions(t *testing.T) {
	root := moduleRoot(t)
	var missing []string
	for rel := range sqliteOpeners {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if !strings.Contains(string(data), "sqlitestats.") {
			missing = append(missing, rel)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("these SQLite openers do not reference sqlitestats (Register in the ConnectHook, or sqlitestats.TestDriverName):\n  %s", strings.Join(missing, "\n  "))
	}
}

// TestSavedSQLDriverDoesNotGetTheStatisticsFunctions: the saved raw-SQL driver
// runs SQL users wrote, and its authorizer would allow a mrql_* call. Leaving the
// helpers off it is a choice (an undocumented API with its own compatibility
// burden), so it cannot be made by accident.
func TestSavedSQLDriverDoesNotGetTheStatisticsFunctions(t *testing.T) {
	root := moduleRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "models", "saved_sql_driver.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sqlitestats") {
		t.Fatal("models/saved_sql_driver.go references sqlitestats; the saved-SQL driver deliberately has no mrql_* functions")
	}
}
