package api_tests

import "testing"

// The api test harness opens its handles on the statistics test driver, so the
// MRQL statistics tests that run through the HTTP surface find mrql_percentile.
func TestAPIHarnessHasStatisticsFunctions(t *testing.T) {
	tc := SetupTestEnv(t)
	var median float64
	if err := tc.DB.Raw(`SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2)))`).Scan(&median).Error; err != nil || median != 1.5 {
		t.Fatalf("median = %v, %v", median, err)
	}
}
