package mrql

import (
	"testing"

	"gorm.io/gorm"
)

// runAggregateTypes runs an aggregated query and returns its single row, so a
// test can assert the Go type every dialect hands back for each aggregate.
func runAggregateTypes(t *testing.T, db *gorm.DB, input string) map[string]any {
	t.Helper()
	q := shapesQuery(t, input)
	result, err := TranslateGroupBy(q, db, TranslateOptions{})
	if err != nil {
		t.Fatalf("%s: %v", input, err)
	}
	derefRows(result.Rows)
	if len(result.Rows) != 1 {
		t.Fatalf("%s: got %d rows, want 1: %v", input, len(result.Rows), result.Rows)
	}
	return result.Rows[0]
}

func requireInt64(t *testing.T, row map[string]any, key string, want int64) {
	t.Helper()
	got, ok := row[key].(int64)
	if !ok {
		t.Errorf("%s is %T (%v), want int64", key, row[key], row[key])
		return
	}
	if got != want {
		t.Errorf("%s = %d, want %d", key, got, want)
	}
}

// runSumIntegerColumnIsInt64: SUM over an integer column is exact and an int64
// on both dialects. PostgreSQL's SUM(bigint) is numeric, which pgx hands back
// as float64 and the CLI printed as 3.5841e+06.
func runSumIntegerColumnIsInt64(t *testing.T, db *gorm.DB) {
	row := runAggregateTypes(t, db, `type = resource COUNT() SUM(fileSize) SUM(width)`)
	requireInt64(t, row, "count", 4)
	requireInt64(t, row, "sum_fileSize", 1024000+2048000+512000+100)
	requireInt64(t, row, "sum_width", 1920+800)
}

func TestSumIntegerColumnIsInt64_SQLite(t *testing.T) {
	runSumIntegerColumnIsInt64(t, setupTestDB(t))
}

// runSumAvgMetaFollowNumericRule: SUM and AVG over a meta key read only the
// values the numeric meta rule accepts (JSON numbers and plain-decimal strings).
// A non-numeric string, a boolean or "1e3" is NULL, so it adds nothing to the
// sum and does not count in AVG's denominator, on SQLite as on PostgreSQL.
func runSumAvgMetaFollowNumericRule(t *testing.T, db *gorm.DB) {
	want := metaNumericFixtureRows(t, db)
	var sum float64
	var n int
	for _, v := range want {
		if v != nil {
			sum += *v
			n++
		}
	}
	row := runAggregateTypes(t, db, `type = resource SUM(meta.p) AVG(meta.p)`)
	if got := asFloat(t, row["sum_meta.p"]); got != sum {
		t.Errorf("sum_meta.p = %v, want %v", got, sum)
	}
	if got := asFloat(t, row["avg_meta.p"]); got < sum/float64(n)-1e-9 || got > sum/float64(n)+1e-9 {
		t.Errorf("avg_meta.p = %v, want %v (%d numeric values)", got, sum/float64(n), n)
	}
}

func TestSumAvgMetaFollowNumericRule_SQLite(t *testing.T) {
	runSumAvgMetaFollowNumericRule(t, setupTestDB(t))
}
