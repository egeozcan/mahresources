package mrql

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// The BIN real branch is checked against exact rational floor division
// (math/big.Rat from the value's decimal string, sharing no formula with the
// SQL): every k/100 and k/1000 in a range, negatives included, plus seeded
// random values with 1 to d+6 decimals, at several widths. Inside the
// documented exact range (at most d+6 decimal places) the snapping never
// applies, so the reference is plain floor division.

var sweepWidths = []string{"0.1", "0.25", "0.05", "2.5", "5", "0.3"}

// refBin is floor(v/w)*w computed exactly, as the float64 nearest to it.
func refBin(value, width string) float64 {
	v, _ := new(big.Rat).SetString(value)
	w, _ := new(big.Rat).SetString(width)
	q := new(big.Rat).Quo(v, w)
	floor := new(big.Int).Div(q.Num(), q.Denom()) // Euclidean = floor for a positive denominator
	lo, _ := new(big.Rat).Mul(new(big.Rat).SetInt(floor), w).Float64()
	return lo
}

func decimalsOf(lit string) int {
	_, frac, ok := strings.Cut(lit, ".")
	if !ok {
		return 0
	}
	return len(strings.TrimRight(frac, "0"))
}

// sweepValues returns the decimal strings of the sweep: k/100 and k/1000 for k
// in [-span, span], plus count seeded-random values with 1 to maxDecimals
// decimals and magnitude up to 1e6.
func sweepValues(span, count, maxDecimals int) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s != "-0" && s != "-0.0" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for k := -span; k <= span; k++ {
		add(strconv.FormatFloat(float64(k)/100, 'f', -1, 64))
		add(strconv.FormatFloat(float64(k)/1000, 'f', -1, 64))
	}
	state := uint64(20261214)
	next := func() uint64 { state = state*6364136223846793005 + 1442695040888963407; return state >> 11 }
	for i := 0; i < count; i++ {
		decimals := int(next()%uint64(maxDecimals)) + 1
		whole := int64(next() % 1_000_000)
		frac := int64(next() % uint64(pow10(decimals)))
		sign := ""
		if next()%2 == 0 {
			sign = "-"
		}
		s := fmt.Sprintf("%s%d.%0*d", sign, whole, decimals, frac)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		add(s)
	}
	return out
}

func pow10(n int) int64 {
	p := int64(1)
	for i := 0; i < n; i++ {
		p *= 10
	}
	return p
}

// runBinRealSweep loads the values as meta.v and compares each width's bin
// expression, row by row, with the exact reference.
func runBinRealSweep(t *testing.T, db *gorm.DB, values []string, widths []string) {
	t.Helper()
	if err := db.Exec(`DELETE FROM resources`).Error; err != nil {
		t.Fatal(err)
	}
	batch := make([]testResource, 0, len(values))
	for i, v := range values {
		batch = append(batch, testResource{ID: uint(i + 1), Name: "s", Meta: `{"v":` + v + `}`})
	}
	if err := db.CreateInBatches(batch, 500).Error; err != nil {
		t.Fatal(err)
	}
	for _, width := range widths {
		q := shapesQuery(t, `type = resource GROUP BY BIN(meta.v, `+width+`) COUNT()`)
		tc := newTranslateContext(db, EntityResource, q, TranslateOptions{})
		expr, _, _ := tc.statKeyExpr(q.GroupBy.Fields[0])
		var got []struct {
			ID uint
			B  *float64
		}
		if err := db.Table("resources").Select("resources.id AS id, (" + expr + ") AS b").Order("resources.id").Scan(&got).Error; err != nil {
			t.Fatalf("width %s: %v", width, err)
		}
		if len(got) != len(values) {
			t.Fatalf("width %s: %d rows, want %d", width, len(got), len(values))
		}
		d := decimalsOf(width)
		mismatches := 0
		for i, row := range got {
			v := values[i]
			if decimalsOf(v) > d+6 {
				continue // beyond the documented exact range
			}
			want := refBin(v, width)
			if row.B == nil || *row.B != want {
				mismatches++
				if mismatches <= 5 {
					var gotText any = "NULL"
					if row.B != nil {
						gotText = *row.B
					}
					t.Errorf("BIN(%s, %s) = %v, want %v", v, width, gotText, want)
				}
			}
		}
		if mismatches > 0 {
			t.Errorf("width %s: %d mismatches of %d values", width, mismatches, len(values))
		}
	}
}

// namedBinCases are the boundary values called out by name: representation
// errors (0.57*100, 0.3/0.1), negatives, and an integer meta under a whole width.
var namedBinCases = []string{"0.3", "0.57", "1.15", "0.7", "0.30000000000000004", "-0.1", "-0.05", "0.35", "-0.5", "-1", "-5", "5", "4.999"}

func TestBinRealBranchSweep_SQLite(t *testing.T) {
	values := append(sweepValues(20000, 20000, 6), namedBinCases...)
	runBinRealSweep(t, setupTestDB(t), values, sweepWidths)
}

// A value past the exactly-representable bin range is the NULL bin on SQLite
// and PostgreSQL alike, never a saturated integer.
func runBinOutOfRangeIsNull(t *testing.T, db *gorm.DB) {
	if err := db.Exec(`DELETE FROM resources`).Error; err != nil {
		t.Fatal(err)
	}
	for i, v := range []string{"1e20", "-1e20", "5"} {
		if err := db.Create(&testResource{ID: uint(i + 1), Name: "x", Meta: `{"v":` + v + `}`}).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := groupedBy(t, db, `type = resource GROUP BY BIN(meta.v, 1) COUNT()`, "bin_meta.v")
	requireInt64(t, got["NULL"], "count", 2)
	requireInt64(t, got["5"], "count", 1)
}

func TestBinOutOfRangeIsNull_SQLite(t *testing.T) { runBinOutOfRangeIsNull(t, setupTestDB(t)) }
