package mrql

import (
	"fmt"
	"testing"

	"gorm.io/gorm"
)

func insertMetaRows(t *testing.T, db *gorm.DB, metas ...string) {
	t.Helper()
	if err := db.Exec(`DELETE FROM resource_tags`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DELETE FROM resources`).Error; err != nil {
		t.Fatal(err)
	}
	for i, m := range metas {
		if err := db.Create(&testResource{ID: uint(i + 1), Name: "m", Meta: m, ContentType: "image/png"}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// COUNT(DISTINCT meta.x) compares values natively per JSON type and adds the
// per-type counts: numbers as doubles (1, 1.0 and 1e3/1000 collapse), the
// string "1" and the number 1 distinct, true counted, JSON null, objects and
// arrays and a missing key not. Two doubles differing at the 12th significant
// digit stay distinct.
func runStatisticsCountDistinctMeta(t *testing.T, db *gorm.DB) {
	insertMetaRows(t, db,
		`{"x":1}`, `{"x":"1"}`, `{"x":1.0}`, `{"x":1e3}`, `{"x":1000}`, `{"x":true}`,
		`{"x":null}`, `{"x":{}}`, `{"x":[1]}`, `{}`, `{"x":1.00000000001}`, `{"x":1.00000000002}`,
		`{"x":"abc"}`, `{"x":"abc"}`, `{"x":false}`)
	// numbers: 1, 1000, 1.00000000001, 1.00000000002 (4); strings: "1", "abc" (2);
	// booleans: true, false (2).
	row := statOne(t, db, `type = resource COUNT(DISTINCT meta.x) COUNT(meta.x) AS present`)
	requireInt64(t, row, "count_distinct_meta.x", 8)
	// present: every row with the key that is not JSON null (13 of 15: not null, not missing).
	requireInt64(t, row, "present", 13)
}

// A numeric meta value of magnitude 1e300 or more is non-numeric on both
// dialects, so it never reaches an aggregate where a float8 cast would overflow;
// a variance that overflows a double is NULL, not an error.
func runStatisticsOverflow(t *testing.T, db *gorm.DB) {
	insertMetaRows(t, db, `{"v":1}`, `{"v":3}`, `{"v":1e300}`, `{"v":1e308}`, `{"v":1e400}`, `{"v":"1e5"}`)
	row := statOne(t, db, `type = resource SUM(meta.v) AVG(meta.v) MEDIAN(meta.v) STDDEV_POP(meta.v) COUNT(DISTINCT meta.v) AS d`)
	expectNear(t, row, "sum_meta.v", ptr(4))
	expectNear(t, row, "avg_meta.v", ptr(2))
	expectNear(t, row, "median_meta.v", ptr(2))
	expectNear(t, row, "stddev_pop_meta.v", ptr(1))
	requireInt64(t, row, "d", 3) // 1, 3 and the "1e5" string; the big numbers are not counted
	bins := groupedBy(t, db, `type = resource GROUP BY BIN(meta.v, 1) COUNT()`, "bin_meta.v")
	requireInt64(t, bins["NULL"], "count", 4)

	insertMetaRows(t, db, `{"v":1e154}`, `{"v":-1e154}`, `{"v":3e154}`)
	row = statOne(t, db, `type = resource VARIANCE(meta.v) AS v STDDEV(meta.v) AS s COUNT(meta.v) AS n`)
	// The variance itself overflows a double on both dialects. The standard
	// deviation is NULL on SQLite and, because PostgreSQL's accumulator
	// scales before the square root, the exact 2e154 there.
	if row["v"] != nil {
		t.Errorf("a variance past double range = %v, want NULL", row["v"])
	}
	if s, ok := row["s"].(float64); ok && (s < 1.99e154 || s > 2.01e154) {
		t.Errorf("stddev = %v, want NULL or about 2e154", s)
	} else if !ok && row["s"] != nil {
		t.Errorf("stddev = %T %v", row["s"], row["s"])
	}
	requireInt64(t, row, "n", 3)
}

// Output keys that contain dots (median_tags.count, bin_meta.n, p90_meta.score)
// order and filter correctly, and the new keys sort NULLs last in both
// directions on both dialects.
func runStatisticsOrderByAndNulls(t *testing.T, db *gorm.DB) {
	if err := db.Exec(`DELETE FROM resource_tags`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DELETE FROM resources`).Error; err != nil {
		t.Fatal(err)
	}
	id := uint(0)
	add := func(ct, meta string, tags int) {
		id++
		if err := db.Create(&testResource{ID: id, Name: "o", ContentType: ct, Meta: meta}).Error; err != nil {
			t.Fatal(err)
		}
		for tag := 1; tag <= tags; tag++ {
			db.Exec(`INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)`, id, tag)
		}
	}
	add("a", `{"score":10}`, 3)
	add("a", `{"score":20}`, 3)
	add("b", `{"score":"high"}`, 0) // no numeric value: its statistics are NULL
	add("c", `{"score":30}`, 1)
	add("c", `{"score":50}`, 2)
	order := func(q string) []string {
		var out []string
		for _, r := range statRun(t, db, q) {
			out = append(out, fmt.Sprint(r["contentType"]))
		}
		return out
	}
	for q, want := range map[string][]string{
		`type = resource GROUP BY contentType MEDIAN(meta.score) AS m ORDER BY m ASC`:                                  {"a", "c", "b"},
		`type = resource GROUP BY contentType MEDIAN(meta.score) AS m ORDER BY m DESC`:                                 {"c", "a", "b"},
		`type = resource GROUP BY contentType PERCENTILE(meta.score, 90) ORDER BY p90_meta.score DESC`:                 {"c", "a", "b"},
		`type = resource GROUP BY contentType MEDIAN(tags.count) ORDER BY median_tags.count DESC`:                      {"a", "c", "b"},
		`type = resource GROUP BY contentType STDDEV(meta.score) ORDER BY stddev_meta.score ASC`:                       {"a", "c", "b"},
		`type = resource GROUP BY contentType AVG(meta.score) HAVING AVG(meta.score) > 10 ORDER BY avg_meta.score ASC`: {"a", "c"},
	} {
		if want == nil {
			continue
		}
		if got := order(q); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s\n  got %v, want %v", q, got, want)
		}
	}
	got := statRun(t, db, `type = resource GROUP BY BIN(meta.score, 25) COUNT() ORDER BY bin_meta.score DESC`)
	if len(got) != 4 {
		t.Errorf("bins = %v", got)
	}
	if last := got[len(got)-1]["bin_meta.score"]; last != nil {
		t.Errorf("DESC puts %v last; the NULL bin must be last", last)
	}
	byCount := statRun(t, db, `type = resource GROUP BY tags.count COUNT() ORDER BY tags.count DESC`)
	if len(byCount) != 4 || fmt.Sprint(byCount[0]["tags.count"]) != "3" {
		t.Errorf("tags.count DESC = %v", byCount)
	}
}

func TestStatisticsEdges_SQLite(t *testing.T) {
	for name, fn := range map[string]func(*testing.T, *gorm.DB){
		"count distinct meta": runStatisticsCountDistinctMeta,
		"overflow":            runStatisticsOverflow,
		"order by and nulls":  runStatisticsOrderByAndNulls,
	} {
		t.Run(name, func(t *testing.T) { fn(t, setupTestDB(t)) })
	}
}
