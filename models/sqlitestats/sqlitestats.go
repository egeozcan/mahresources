// Package sqlitestats gives SQLite the statistics aggregates MRQL compiles to:
// mrql_percentile, mrql_stddev_samp, mrql_stddev_pop, mrql_var_samp and
// mrql_var_pop. SQLite has none of median, percentile, stddev or variance, and
// PostgreSQL's native ones (percentile_cont, stddev_samp, ...) are the
// definition these match.
//
// The functions are registered on every connection the server opens (models'
// SQLiteDriverName calls Register from its ConnectHook), and a test driver,
// TestDriverName, is plain go-sqlite3 plus these functions and nothing else.
// The saved raw-SQL driver deliberately does not get them: that SQL is written
// by users, and exposing mrql_* helpers there would be an undocumented API.
//
// The package imports go-sqlite3 and the standard library only.
package sqlitestats

import (
	"database/sql"
	"errors"
	"math"
	"sort"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// TestDriverName is a database/sql driver that is go-sqlite3's own plus the
// statistics functions: no PRAGMAs, no transaction wrapper. Test harnesses that
// run MRQL open their handle with it, so they behave exactly as they did on
// go-sqlite3's default driver.
const TestDriverName = "sqlite3_mrql_stats"

func init() {
	sql.Register(TestDriverName, &sqlite3.SQLiteDriver{ConnectHook: Register})
}

// maxPercentileValues bounds the values one group's percentile aggregator keeps
// (8 bytes each, 80 MB at the limit). It is a variable so a test can lower it.
var maxPercentileValues = 10_000_000

// ErrTooManyValues is returned (as the SQL error) when a group holds more
// values than a percentile can sort in memory.
var ErrTooManyValues = errors.New("MEDIAN/PERCENTILE/IQR on more than 10,000,000 values in one group; narrow the filter or group finer")

// Register installs the functions on one connection. Registration clones
// go-sqlite3's handle map, so it runs once per connection open (a ConnectHook),
// never per query.
func Register(conn *sqlite3.SQLiteConn) error {
	aggregators := []struct {
		name string
		impl any
	}{
		{"mrql_percentile", newPercentile},
		{"mrql_var_samp", func() *welford { return &welford{sample: true} }},
		{"mrql_var_pop", func() *welford { return &welford{} }},
		{"mrql_stddev_samp", func() *welford { return &welford{sample: true, root: true} }},
		{"mrql_stddev_pop", func() *welford { return &welford{root: true} }},
	}
	for _, a := range aggregators {
		if err := conn.RegisterAggregator(a.name, a.impl, true); err != nil {
			return err
		}
	}
	return nil
}

// number reads a SQL value as a finite float64. go-sqlite3 hands SQL NULL to an
// interface{} parameter as a typed []byte(nil), not a nil interface, so every
// non-numeric kind (nil, []byte, string) means "no value": the SQL side has
// already turned meta into numbers or NULL, so only int64 and float64 count.
func number(v interface{}) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case int64:
		f = float64(n)
	case float64:
		f = n
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func finiteOrNil(f float64) interface{} {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return f
}

// percentile implements mrql_percentile(x, p): the linear-interpolation
// percentile (Hyndman-Fan type 7, PostgreSQL's percentile_cont, Excel's
// PERCENTILE.INC) of the non-NULL x in a group, p being 0 to 100. p is a
// literal in every generated query, so it is read once from the first row.
type percentile struct {
	values []float64
	p      float64
	pKnown bool
	pValid bool
}

func newPercentile() *percentile { return &percentile{} }

func (a *percentile) Step(x interface{}, p interface{}) error {
	if !a.pKnown {
		a.pKnown = true
		a.p, a.pValid = number(p)
		a.pValid = a.pValid && a.p >= 0 && a.p <= 100
	}
	v, ok := number(x)
	if !ok {
		return nil
	}
	if len(a.values) >= maxPercentileValues {
		return ErrTooManyValues
	}
	a.values = append(a.values, v)
	return nil
}

func (a *percentile) Done() (interface{}, error) {
	n := len(a.values)
	if n == 0 || !a.pValid {
		return nil, nil
	}
	sort.Float64s(a.values)
	rank := float64(n-1) * (a.p / 100)
	lo := math.Floor(rank)
	hi := math.Ceil(rank)
	lower, upper := a.values[int(lo)], a.values[int(hi)]
	if lo == hi {
		return finiteOrNil(lower), nil
	}
	return finiteOrNil(lower + (rank-lo)*(upper-lower)), nil
}

// welford implements the four variance aggregators with Welford's online
// algorithm, which stays accurate where sum-of-squares cancels (fileSize-scale
// values with a small spread) and keeps O(1) memory. The result is NULL for no
// values, and for the sample forms for a single one.
type welford struct {
	sample bool // divide by n-1 (otherwise n)
	root   bool // report the standard deviation, not the variance
	n      float64
	mean   float64
	m2     float64
}

func (a *welford) Step(x interface{}) {
	v, ok := number(x)
	if !ok {
		return
	}
	a.n++
	delta := v - a.mean
	a.mean += delta / a.n
	a.m2 += delta * (v - a.mean)
}

func (a *welford) Done() (interface{}, error) {
	div := a.n
	if a.sample {
		div = a.n - 1
	}
	if a.n == 0 || div <= 0 {
		return nil, nil
	}
	variance := a.m2 / div
	if variance < 0 {
		variance = 0
	}
	if a.root {
		return finiteOrNil(math.Sqrt(variance)), nil
	}
	return finiteOrNil(variance), nil
}
