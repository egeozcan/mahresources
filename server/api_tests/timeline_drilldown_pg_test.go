//go:build postgres

package api_tests

import "testing"

// The drill-down check against a real Postgres, where the old inclusive upper
// bound handed a row stamped at a bucket's closing UTC midnight to the bucket
// before it. SetupTestEnv is SQLite even under the postgres tag, so the SQLite
// test says nothing about this engine.
func TestTimelineDrillDownListsTheRowsItsBarCountsOnPostgres(t *testing.T) {
	assertTimelineDrillDownMatchesBuckets(t, SetupPostgresTestEnv)
}
