//go:build postgres

package api_tests

import "testing"

// Postgres returns infinite and NaN floats, and dates past year 9999, which
// time.Time.MarshalJSON refuses. Each used to leave the table endpoint a 200
// with an empty body.
func TestTableBlockQueryEndpointEncodesNonFiniteValuesPostgres(t *testing.T) {
	tc := SetupPostgresTestEnv(t)
	row := tableQueryFirstRow(t, tc, "SELECT 'Infinity'::float8 AS a, '-Infinity'::float8 AS b, 'NaN'::float8 AS c, DATE '10000-01-01' AS d, 42 AS e")
	if row["col_4"] != float64(42) {
		t.Errorf("e = %#v, want 42", row["col_4"])
	}
	for col, want := range map[string]string{"col_0": "Infinity", "col_1": "-Infinity", "col_2": "NaN"} {
		if row[col] != want {
			t.Errorf("%s = %#v, want %q", col, row[col], want)
		}
	}
	if d, ok := row["col_3"].(string); !ok || len(d) < 10 || d[:10] != "10000-01-0" {
		t.Errorf("d = %#v, want the date's text", row["col_3"])
	}
}
