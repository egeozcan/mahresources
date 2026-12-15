package application_context

import "testing"

// setupTestContext runs on the statistics test driver, so MRQL tests that go
// through a context find mrql_percentile.
func TestContextHarnessHasStatisticsFunctions(t *testing.T) {
	ctx := setupTestContext(t)
	var median float64
	if err := ctx.db.Raw(`SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2)))`).Scan(&median).Error; err != nil || median != 1.5 {
		t.Fatalf("median = %v, %v", median, err)
	}
}
