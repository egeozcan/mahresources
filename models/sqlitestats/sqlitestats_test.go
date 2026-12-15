package sqlitestats

import (
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"
)

func openTest(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open(TestDriverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func queryFloat(t *testing.T, db *sql.DB, query string, args ...any) sql.NullFloat64 {
	t.Helper()
	var out sql.NullFloat64
	if err := db.QueryRow(query, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

func TestSmoke(t *testing.T) {
	db := openTest(t)
	got := queryFloat(t, db, `SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2)))`)
	if !got.Valid || got.Float64 != 1.5 {
		t.Fatalf("median of 1,2 = %v, want 1.5", got)
	}
}

// go-sqlite3 hands SQL NULL to an interface{} parameter as a typed nil []byte,
// so NULL, an empty string and text must all mean "no value", not a number or
// an error.
func TestPercentileIgnoresNullAndText(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec(`CREATE TABLE v (x)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO v VALUES (1), (NULL), (''), ('abc'), (3), (X'0102')`); err != nil {
		t.Fatal(err)
	}
	if got := queryFloat(t, db, `SELECT mrql_percentile(x, 50) FROM v`); !got.Valid || got.Float64 != 2 {
		t.Errorf("median = %v, want 2 (only 1 and 3 are values)", got)
	}
	if got := queryFloat(t, db, `SELECT mrql_percentile(x, 50) FROM v WHERE x IS NULL`); got.Valid {
		t.Errorf("median of only NULL = %v, want NULL", got)
	}
	if got := queryFloat(t, db, `SELECT mrql_percentile(x, 50) FROM v WHERE 0`); got.Valid {
		t.Errorf("median of no rows = %v, want NULL", got)
	}
}

func TestPercentileInterpolatesLikePercentileCont(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec(`CREATE TABLE v (g, x)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO v VALUES (1, 40), (1, 10), (1, 30), (1, 20), (2, 7)`); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		p    float64
		g    int
		want float64
	}{
		{0, 1, 10}, {25, 1, 17.5}, {50, 1, 25}, {75, 1, 32.5}, {90, 1, 37}, {99.9, 1, 39.97}, {100, 1, 40},
		{0, 2, 7}, {50, 2, 7}, {100, 2, 7},
	}
	for _, c := range cases {
		got := queryFloat(t, db, `SELECT mrql_percentile(x, ?) FROM v WHERE g = ?`, c.p, c.g)
		if !got.Valid || math.Abs(got.Float64-c.want) > 1e-9 {
			t.Errorf("p%v of group %d = %v, want %v", c.p, c.g, got, c.want)
		}
	}
	// Grouped, each group is its own aggregator.
	rows, err := db.Query(`SELECT g, mrql_percentile(x, 50) FROM v GROUP BY g ORDER BY g`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var g int
		var m float64
		if err := rows.Scan(&g, &m); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d:%v", g, m))
	}
	if strings.Join(got, ",") != "1:25,2:7" {
		t.Errorf("grouped medians = %v", got)
	}
}

func TestPercentileCapIsAClearError(t *testing.T) {
	old := maxPercentileValues
	maxPercentileValues = 3
	defer func() { maxPercentileValues = old }()
	db := openTest(t)
	err := db.QueryRow(`SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2),(3),(4)))`).Scan(new(any))
	if err == nil || !strings.Contains(err.Error(), "more than 10,000,000 values in one group") {
		t.Fatalf("err = %v, want the too-many-values message", err)
	}
	// At the cap itself it still answers.
	if got := queryFloat(t, db, `SELECT mrql_percentile(x, 50) FROM (SELECT column1 AS x FROM (VALUES (1),(2),(3)))`); !got.Valid || got.Float64 != 2 {
		t.Errorf("median at the cap = %v", got)
	}
}

func twoPass(values []float64, sample bool) float64 {
	var mean float64
	for _, v := range values {
		mean += v
	}
	mean /= float64(len(values))
	var ss float64
	for _, v := range values {
		ss += (v - mean) * (v - mean)
	}
	div := float64(len(values))
	if sample {
		div--
	}
	return ss / div
}

func TestVarianceNullRules(t *testing.T) {
	db := openTest(t)
	for _, c := range []struct {
		fn, values string
		want       *float64
	}{
		{"mrql_var_samp", "", nil},
		{"mrql_var_pop", "", nil},
		{"mrql_stddev_samp", "", nil},
		{"mrql_stddev_pop", "", nil},
		{"mrql_var_samp", "(5)", nil},
		{"mrql_stddev_samp", "(5)", nil},
		{"mrql_var_pop", "(5)", f(0)},
		{"mrql_stddev_pop", "(5)", f(0)},
		{"mrql_var_samp", "(2),(4),(4),(4),(5),(5),(7),(9)", f(32.0 / 7)},
		{"mrql_var_pop", "(2),(4),(4),(4),(5),(5),(7),(9)", f(4)},
		{"mrql_stddev_pop", "(2),(4),(4),(4),(5),(5),(7),(9)", f(2)},
		{"mrql_stddev_samp", "(2),(NULL),(4),(4),(4),(5),(5),(7),(9),('x')", f(math.Sqrt(32.0 / 7))},
	} {
		src := `SELECT NULL AS x WHERE 0`
		if c.values != "" {
			src = `SELECT column1 AS x FROM (VALUES ` + c.values + `)`
		}
		got := queryFloat(t, db, `SELECT `+c.fn+`(x) FROM (`+src+`)`)
		switch {
		case c.want == nil && got.Valid:
			t.Errorf("%s(%s) = %v, want NULL", c.fn, c.values, got.Float64)
		case c.want != nil && (!got.Valid || math.Abs(got.Float64-*c.want) > 1e-12):
			t.Errorf("%s(%s) = %v, want %v", c.fn, c.values, got, *c.want)
		}
	}
}

func f(v float64) *float64 { return &v }

// 1,000 values near 1e10 with a spread of about 1e3: the sum-of-squares formula
// loses every significant digit here, Welford does not.
func TestWelfordMatchesTwoPassOnIllConditionedData(t *testing.T) {
	db := openTest(t)
	if _, err := db.Exec(`CREATE TABLE v (x)`); err != nil {
		t.Fatal(err)
	}
	values := make([]float64, 1000)
	state := uint64(42)
	for i := range values {
		state = state*6364136223846793005 + 1442695040888963407
		values[i] = 1e10 + float64(state>>40)/float64(1<<24)*2000 - 1000
		if _, err := db.Exec(`INSERT INTO v VALUES (?)`, values[i]); err != nil {
			t.Fatal(err)
		}
	}
	for fn, want := range map[string]float64{
		"mrql_var_samp":    twoPass(values, true),
		"mrql_var_pop":     twoPass(values, false),
		"mrql_stddev_samp": math.Sqrt(twoPass(values, true)),
		"mrql_stddev_pop":  math.Sqrt(twoPass(values, false)),
	} {
		got := queryFloat(t, db, `SELECT `+fn+`(x) FROM v`)
		if !got.Valid || math.Abs(got.Float64-want)/want > 1e-9 {
			t.Errorf("%s = %v, want %v", fn, got.Float64, want)
		}
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	if got := queryFloat(t, db, `SELECT mrql_percentile(x, 50) FROM v`); math.Abs(got.Float64-(sorted[499]+sorted[500])/2) > 1e-6 {
		t.Errorf("median = %v", got.Float64)
	}
}

// A variance that overflows a double is NULL, as it is on PostgreSQL.
func TestNonFiniteResultIsNull(t *testing.T) {
	db := openTest(t)
	got := queryFloat(t, db, `SELECT mrql_var_samp(x) FROM (SELECT column1 AS x FROM (VALUES (1e154),(-1e154),(3e154)))`)
	if got.Valid {
		t.Errorf("var_samp over +-1e154 = %v, want NULL", got.Float64)
	}
}
