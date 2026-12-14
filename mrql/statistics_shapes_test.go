package mrql

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// These tests pin the SQL shapes the statistics translator is built from. They
// call the production helpers (percentDenominator, ordinalGroupBy,
// numericArg, relationCountExpr) through a real translateContext, never
// hand-written SQL, so there is no second variant that could drift from what
// the translator emits. statistics_shapes_pg_test.go runs the same bodies on
// PostgreSQL.

func shapesQuery(t *testing.T, input string) *Query {
	t.Helper()
	q, err := Parse(input)
	if err != nil {
		t.Fatalf("parse %q: %v", input, err)
	}
	q.EntityType = EntityResource
	if err := Validate(q); err != nil {
		t.Fatalf("validate %q: %v", input, err)
	}
	return q
}

func shapesRows(t *testing.T, built *gorm.DB) []map[string]any {
	t.Helper()
	var rows []map[string]any
	if err := built.Find(&rows).Error; err != nil {
		t.Fatalf("query failed: %v", err)
	}
	derefRows(rows)
	return rows
}

// derefRows unwraps the *interface{} cells GORM's map scan can leave behind.
func derefRows(rows []map[string]any) {
	for _, row := range rows {
		for k, v := range row {
			if p, ok := v.(*interface{}); ok {
				if p == nil {
					row[k] = nil
				} else {
					row[k] = *p
				}
			}
		}
	}
}

func shapesSQL(built *gorm.DB) string {
	return ExplainDB(built, "shape", &[]map[string]any{}).SQL
}

func asFloat(t *testing.T, v any) float64 {
	t.Helper()
	switch n := v.(type) {
	case int64:
		return float64(n)
	case float64:
		return n
	case int:
		return float64(n)
	}
	t.Fatalf("not a number: %v (%T)", v, v)
	return 0
}

// runShapePercentCountKeyScoped: a .count key grouped by ordinal, a PERCENT
// denominator bound as a (?) subquery in SELECT and HAVING, and the scope
// applied inside that denominator. Under scope 1 the standard seed has two
// visible resources (1 and 3), so the total is 2 and each share is 50.
func runShapePercentCountKeyScoped(t *testing.T, db *gorm.DB) {
	q := shapesQuery(t, `type = resource GROUP BY contentType, tags.count COUNT() PERCENT()`)
	opts := TranslateOptions{ScopeGroupID: 1, VisibleRootID: 1}
	tc := newTranslateContext(db, EntityResource, q, opts)
	percent := AggregateFunc{Name: "PERCENT"}

	selectDen, err := tc.percentDenominator(q, percent)
	if err != nil {
		t.Fatal(err)
	}
	havingDen, err := tc.percentDenominator(q, percent)
	if err != nil {
		t.Fatal(err)
	}
	count, ok := tc.relationCountExpr("tags")
	if !ok {
		t.Fatal("tags is not countable")
	}

	built := applyScope(db.Table("resources"), EntityResource, opts)
	built = built.Select(
		`resources.content_type AS "contentType", (`+count+`) AS "tags.count", COUNT(*) AS "count", `+
			`CAST(COUNT(*) AS double precision) * 100 / NULLIF((?), 0) AS "percent"`, selectDen)
	built = ordinalGroupBy(built, "1")
	built = ordinalGroupBy(built, "2")
	built = built.Having(`CAST(COUNT(*) AS double precision) * 100 / NULLIF((?), 0) > ?`, havingDen, 0)
	built = built.Order(`"contentType" ASC`)

	sql := shapesSQL(built)
	if got := strings.Count(sql, "NULLIF((SELECT"); got != 2 {
		t.Errorf("NULLIF((SELECT appears %d times, want 2 (select and having):\n%s", got, sql)
	}
	if !strings.Contains(sql, "GROUP BY 1,2") {
		t.Errorf("GROUP BY is not the unquoted ordinal list 1,2:\n%s", sql)
	}

	rows := shapesRows(t, built)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: %v", len(rows), rows)
	}
	want := []struct {
		contentType string
		tags        float64
	}{{"application/pdf", 0}, {"image/jpeg", 1}}
	for i, w := range want {
		if rows[i]["contentType"] != w.contentType || asFloat(t, rows[i]["tags.count"]) != w.tags ||
			asFloat(t, rows[i]["count"]) != 1 || math.Abs(asFloat(t, rows[i]["percent"])-50) > 1e-9 {
			t.Errorf("row %d = %v, want %s tags.count %v count 1 percent 50", i, rows[i], w.contentType, w.tags)
		}
	}
}

// runShapeCountKeyGroupsByOrdinal: GROUP BY 1 on a .count key returns one row
// per distinct count. A quoted "1" would be a string constant on SQLite (one
// group for every row), so three distinct counts must give three rows.
func runShapeCountKeyGroupsByOrdinal(t *testing.T, db *gorm.DB) {
	q := shapesQuery(t, `type = resource GROUP BY tags.count COUNT()`)
	tc := newTranslateContext(db, EntityResource, q, TranslateOptions{})
	count, _ := tc.relationCountExpr("tags")
	built := db.Table("resources").Select(`(` + count + `) AS "tags.count", COUNT(*) AS "count"`)
	built = ordinalGroupBy(built, "1").Order("1 ASC NULLS LAST")
	if !regexp.MustCompile(`GROUP BY 1( |$)`).MatchString(shapesSQL(built)) {
		t.Errorf("GROUP BY is not the bare ordinal 1: %s", shapesSQL(built))
	}
	rows := shapesRows(t, built)
	got := map[float64]float64{}
	for _, r := range rows {
		got[asFloat(t, r["tags.count"])] = asFloat(t, r["count"])
	}
	want := map[float64]float64{0: 2, 1: 1, 2: 1}
	if len(rows) != 3 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows = %v, want counts %v", rows, want)
	}
}

// runShapeCountInsideAggregate: a .count argument inside AVG, and inside the
// ordered-set percentile on PostgreSQL (percentile_cont accepts only double
// precision, so the correlated count is cast).
func runShapeCountInsideAggregate(t *testing.T, db *gorm.DB) {
	q := shapesQuery(t, `type = resource GROUP BY contentType AVG(tags.count)`)
	tc := newTranslateContext(db, EntityResource, q, TranslateOptions{})
	count, _ := tc.relationCountExpr("tags")
	sel := `resources.content_type AS "contentType", AVG((` + count + `)) AS "avg"`
	if tc.isPostgres() {
		sel += `, percentile_cont(0.5) WITHIN GROUP (ORDER BY (` + count + `)::float8) AS "median"`
	}
	built := db.Table("resources").Select(sel).Group("resources.content_type").Order(`"contentType" ASC`)
	rows := shapesRows(t, built)
	want := map[string]float64{"application/pdf": 0, "image/jpeg": 1, "image/png": 2, "text/plain": 0}
	if len(rows) != len(want) {
		t.Fatalf("rows = %v", rows)
	}
	for _, r := range rows {
		w := want[r["contentType"].(string)]
		if asFloat(t, r["avg"]) != w {
			t.Errorf("avg for %v = %v, want %v", r["contentType"], r["avg"], w)
		}
		if tc.isPostgres() && asFloat(t, r["median"]) != w {
			t.Errorf("median for %v = %v, want %v", r["contentType"], r["median"], w)
		}
	}
}

// metaNumericCases is the numeric meta rule's table: the JSON text of a meta
// value and the number it must read as (nil = NULL). It is asserted on SQLite
// (the pure-SQL mirror) and PostgreSQL (the regex), and against the Go regex
// the two are defined by.
var metaNumericCases = []struct {
	json string
	want *float64
}{
	{`1`, f64(1)}, {`2.5`, f64(2.5)}, {`-3`, f64(-3)}, {`"12"`, f64(12)}, {`"-3.25"`, f64(-3.25)},
	{`"00012"`, f64(12)}, {`"-0"`, f64(0)}, {`1500`, f64(1500)},
	{`"+5"`, nil}, {`".5"`, nil}, {`"5."`, nil}, {`" 5"`, nil}, {`"5 "`, nil}, {`"1e3"`, nil},
	{`"0x10"`, nil}, {`true`, nil}, {`false`, nil}, {`null`, nil}, {`"abc"`, nil}, {`""`, nil},
	{`"-"`, nil}, {`"1.2.3"`, nil}, {`"-.5"`, nil}, {`"--1"`, nil}, {`"1-"`, nil}, {`"12abc"`, nil},
	{`{}`, nil}, {`[1]`, nil},
}

func f64(v float64) *float64 { return &v }

var plainDecimalRegex = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// metaNumericFixtureRows inserts one resource per case (ids 100+) plus one with
// the key missing, and returns the per-row expected value by id.
func metaNumericFixtureRows(t *testing.T, db *gorm.DB) map[int]*float64 {
	t.Helper()
	want := map[int]*float64{}
	for i, c := range metaNumericCases {
		id := 100 + i
		if err := db.Exec(`INSERT INTO resources (id, name, meta, created_at, updated_at) VALUES (?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
			id, fmt.Sprintf("meta-%d", id), `{"p":`+c.json+`}`).Error; err != nil {
			t.Fatalf("insert %s: %v", c.json, err)
		}
		want[id] = c.want
	}
	id := 100 + len(metaNumericCases)
	if err := db.Exec(`INSERT INTO resources (id, name, meta, created_at, updated_at) VALUES (?, 'meta-missing', '{}', '2026-01-01 00:00:00', '2026-01-01 00:00:00')`, id).Error; err != nil {
		t.Fatal(err)
	}
	want[id] = nil
	return want
}

func runShapeNumericMetaRule(t *testing.T, db *gorm.DB) {
	// The table agrees with the rule it mirrors.
	for _, c := range metaNumericCases {
		if !strings.HasPrefix(c.json, `"`) {
			continue
		}
		text := c.json[1 : len(c.json)-1]
		if (c.want != nil) != plainDecimalRegex.MatchString(text) {
			t.Fatalf("case %s disagrees with the plain-decimal regex", c.json)
		}
	}
	want := metaNumericFixtureRows(t, db)

	q := shapesQuery(t, `type = resource SUM(meta.p)`)
	tc := newTranslateContext(db, EntityResource, q, TranslateOptions{})
	expr, integral := tc.numericArg(q.GroupBy.Aggregates[0].Field)
	if integral {
		t.Fatal("a meta argument must not be reported as an integer")
	}
	var rows []map[string]any
	if err := db.Table("resources").Select("resources.id AS id, (" + expr + ") AS v").Where("resources.id >= 100").Order("resources.id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	derefRows(rows)
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for _, r := range rows {
		id := int(asFloat(t, r["id"]))
		w := want[id]
		switch {
		case w == nil && r["v"] != nil:
			t.Errorf("id %d (%s): got %v, want NULL", id, metaCaseJSON(id), r["v"])
		case w != nil && r["v"] == nil:
			t.Errorf("id %d (%s): got NULL, want %v", id, metaCaseJSON(id), *w)
		case w != nil && math.Abs(asFloat(t, r["v"])-*w) > 1e-9:
			t.Errorf("id %d (%s): got %v, want %v", id, metaCaseJSON(id), r["v"], *w)
		}
	}
}

func metaCaseJSON(id int) string {
	if i := id - 100; i >= 0 && i < len(metaNumericCases) {
		return metaNumericCases[i].json
	}
	return "missing key"
}

// runShapeNumericMetaRuleFuzz feeds random strings over a small alphabet to the
// dialect's numeric meta rule and the Go regex, and requires the same verdict.
func runShapeNumericMetaRuleFuzz(t *testing.T, db *gorm.DB) {
	alphabet := []string{"0", "1", "7", "-", ".", "e", "+", " ", "a"}
	seen := map[string]bool{}
	var inputs []string
	state := uint32(12345)
	next := func() uint32 { state = state*1664525 + 1013904223; return state >> 8 }
	for len(inputs) < 400 {
		n := int(next()%6) + 1
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(alphabet[int(next())%len(alphabet)])
		}
		if s := b.String(); !seen[s] {
			seen[s] = true
			inputs = append(inputs, s)
		}
	}
	sort.Strings(inputs)
	for i, s := range inputs {
		if err := db.Exec(`INSERT INTO resources (id, name, meta, created_at, updated_at) VALUES (?, ?, ?, '2026-01-01 00:00:00', '2026-01-01 00:00:00')`,
			1000+i, fmt.Sprintf("fuzz-%d", i), fmt.Sprintf(`{"p":%q}`, s)).Error; err != nil {
			t.Fatalf("insert %q: %v", s, err)
		}
	}
	q := shapesQuery(t, `type = resource SUM(meta.p)`)
	tc := newTranslateContext(db, EntityResource, q, TranslateOptions{})
	expr, _ := tc.numericArg(q.GroupBy.Aggregates[0].Field)
	var rows []map[string]any
	if err := db.Table("resources").Select("resources.id AS id, (" + expr + ") AS v").Where("resources.id >= 1000").Order("resources.id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	derefRows(rows)
	for _, r := range rows {
		s := inputs[int(asFloat(t, r["id"]))-1000]
		if numeric := r["v"] != nil; numeric != plainDecimalRegex.MatchString(s) {
			t.Errorf("%q: numeric=%v, regex says %v", s, numeric, plainDecimalRegex.MatchString(s))
		}
	}
}

func TestStatisticsShapes_SQLite(t *testing.T) {
	for name, fn := range map[string]func(*testing.T, *gorm.DB){
		"percent denominator and .count key under scope": runShapePercentCountKeyScoped,
		"count key groups by ordinal":                    runShapeCountKeyGroupsByOrdinal,
		"count inside aggregates":                        runShapeCountInsideAggregate,
		"numeric meta rule table":                        runShapeNumericMetaRule,
		"numeric meta rule fuzz":                         runShapeNumericMetaRuleFuzz,
	} {
		t.Run(name, func(t *testing.T) { fn(t, setupTestDB(t)) })
	}
}
