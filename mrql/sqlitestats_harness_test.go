package mrql

import "testing"

// setupTestDB runs on the test driver (go-sqlite3 plus the statistics
// functions), so a statistics query run through it finds mrql_percentile. A
// plain-driver handle would fail here with "no such function".
func TestHarnessHasStatisticsFunctions(t *testing.T) {
	db := setupTestDB(t)
	var median float64
	if err := db.Raw(`SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2)))`).Scan(&median).Error; err != nil || median != 1.5 {
		t.Fatalf("median = %v, %v", median, err)
	}
}
