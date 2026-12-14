package mrql

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// The statistics suite: every new aggregate, BIN and .count key, PERCENT and the
// _IF aggregates, summaries and HAVING, on a fixed fixture whose expected values
// come from the independent Go reference in statistics_fixture_test.go. The same
// bodies run on SQLite (statistics_translate_test.go) and PostgreSQL
// (statistics_translate_pg_test.go).

func runStatisticsSummary(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)
	sizes := floats(rows, func(r statRow) (int64, bool) { return r.Size, true })
	row := statOne(t, db, `type = resource COUNT() MEDIAN(fileSize) PERCENTILE(fileSize, 90) PERCENTILE(fileSize, 99.9) PERCENTILE(fileSize, 0) PERCENTILE(fileSize, 100) IQR(fileSize) STDDEV(fileSize) STDDEV_POP(fileSize) VARIANCE(fileSize) VARIANCE_POP(fileSize) SUM(fileSize) AVG(fileSize) MIN(fileSize) MAX(fileSize)`)
	if row["count"] != int64(36) {
		t.Errorf("count = %v (%T)", row["count"], row["count"])
	}
	var sum float64
	for _, v := range sizes {
		sum += v
	}
	iqr := *refPercentile(sizes, 75) - *refPercentile(sizes, 25)
	for key, want := range map[string]*float64{
		"median_fileSize":       refPercentile(sizes, 50),
		"p90_fileSize":          refPercentile(sizes, 90),
		"p99_9_fileSize":        refPercentile(sizes, 99.9),
		"p0_fileSize":           ptr(0),
		"p100_fileSize":         ptr(15_000_000),
		"iqr_fileSize":          &iqr,
		"stddev_fileSize":       refStddev(sizes, true),
		"stddev_pop_fileSize":   refStddev(sizes, false),
		"variance_fileSize":     refVariance(sizes, true),
		"variance_pop_fileSize": refVariance(sizes, false),
		"sum_fileSize":          &sum,
		"avg_fileSize":          ptr(sum / 36),
		"min_fileSize":          ptr(0),
		"max_fileSize":          ptr(15_000_000),
	} {
		expectNear(t, row, key, want)
	}
}

func runStatisticsMeta(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)
	n := metaFloats(rows, "n")
	rating := metaFloats(rows, "rating")

	// COUNT: key present and not JSON null. COUNT(DISTINCT): per JSON type,
	// numbers as doubles, strings as text, booleans as true/false.
	present, distinctN, distinctCamera := 0, map[string]bool{}, map[string]bool{}
	cameraPresent := 0
	for _, r := range rows {
		if v, ok := r.metaRaw("n"); ok && v != nil {
			present++
			switch x := v.(type) {
			case float64:
				distinctN[fmt.Sprintf("num:%v", x)] = true
			case string:
				distinctN["str:"+x] = true
			case bool:
				distinctN[fmt.Sprintf("bool:%v", x)] = true
			}
		}
		if v, ok := r.metaRaw("camera"); ok && v != nil {
			cameraPresent++
			distinctCamera[v.(string)] = true
		}
	}
	row := statOne(t, db, `type = resource MEDIAN(meta.n) STDDEV(meta.n) VARIANCE_POP(meta.n) PERCENTILE(meta.rating, 75) IQR(meta.rating) SUM(meta.n) AVG(meta.n) COUNT(meta.n) COUNT(meta.camera) COUNT(DISTINCT meta.camera) COUNT(DISTINCT meta.n) COUNT(DISTINCT contentType)`)
	var sum float64
	for _, v := range n {
		sum += v
	}
	iqr := *refPercentile(rating, 75) - *refPercentile(rating, 25)
	for key, want := range map[string]*float64{
		"median_meta.n":       refPercentile(n, 50),
		"stddev_meta.n":       refStddev(n, true),
		"variance_pop_meta.n": refVariance(n, false),
		"p75_meta.rating":     refPercentile(rating, 75),
		"iqr_meta.rating":     &iqr,
		"sum_meta.n":          &sum,
		"avg_meta.n":          ptr(sum / float64(len(n))),
	} {
		expectNear(t, row, key, want)
	}
	requireInt64(t, row, "count_meta.n", int64(present))
	requireInt64(t, row, "count_meta.camera", int64(cameraPresent))
	requireInt64(t, row, "count_distinct_meta.camera", int64(len(distinctCamera)))
	requireInt64(t, row, "count_distinct_meta.n", int64(len(distinctN)))
	requireInt64(t, row, "count_distinct_contentType", 4)
}

func runStatisticsCountArguments(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)
	c := tagCounts(rows)
	var sum float64
	for _, v := range c {
		sum += v
	}
	row := statOne(t, db, `type = resource AVG(tags.count) MEDIAN(tags.count) STDDEV_POP(tags.count) VARIANCE(tags.count) SUM(tags.count) COUNT(tags.count) MIN(tags.count) MAX(tags.count) IQR(tags.count) PERCENTILE(tags.count, 90)`)
	iqr := *refPercentile(c, 75) - *refPercentile(c, 25)
	for key, want := range map[string]*float64{
		"avg_tags.count":        ptr(sum / 36),
		"median_tags.count":     refPercentile(c, 50),
		"stddev_pop_tags.count": refStddev(c, false),
		"variance_tags.count":   refVariance(c, true),
		"min_tags.count":        ptr(0),
		"max_tags.count":        ptr(3),
		"iqr_tags.count":        &iqr,
		"p90_tags.count":        refPercentile(c, 90),
	} {
		expectNear(t, row, key, want)
	}
	requireInt64(t, row, "sum_tags.count", int64(sum))
	requireInt64(t, row, "count_tags.count", 36)
}

// groupedBy runs a one-key aggregated query and indexes its rows by the key's text.
func groupedBy(t *testing.T, db *gorm.DB, input, key string) map[string]map[string]any {
	t.Helper()
	rows := statRun(t, db, input)
	out := map[string]map[string]any{}
	for _, r := range rows {
		k := "NULL"
		if r[key] != nil {
			k = fmt.Sprint(r[key])
		}
		if _, dup := out[k]; dup {
			t.Fatalf("%s: duplicate key %s in %v", input, k, rows)
		}
		out[k] = r
	}
	return out
}

func runStatisticsBins(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)

	// Integer branch: floor(size / 5 MB) * 5 MB. The row at exactly 5 MB is in
	// the bin that starts at 5 MB, and the output is ordered by bin (implicit
	// ORDER BY on a first BIN key).
	const mb5 = 5 * 1024 * 1024
	want := map[int64]int{}
	for _, r := range rows {
		want[r.Size/mb5*mb5]++
	}
	got := statRun(t, db, `type = resource GROUP BY BIN(fileSize, 5mb) COUNT() PERCENT()`)
	var keys []int64
	for k := range want {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	if len(got) != len(keys) {
		t.Fatalf("got %d bins, want %d: %v", len(got), len(keys), got)
	}
	for i, k := range keys {
		requireInt64(t, got[i], "bin_fileSize", k)
		requireInt64(t, got[i], "count", int64(want[k]))
		expectNear(t, got[i], "percent", ptr(float64(want[k])*100/36))
	}

	// .count key: one row per distinct count, zero included (not NULL).
	byCount := groupedBy(t, db, `type = resource GROUP BY tags.count COUNT()`, "tags.count")
	wantCount := map[string]int64{}
	for _, r := range rows {
		wantCount[fmt.Sprint(len(r.Tags))]++
	}
	if len(byCount) != len(wantCount) {
		t.Fatalf("tags.count groups = %v", byCount)
	}
	for k, n := range wantCount {
		requireInt64(t, byCount[k], "count", n)
	}

	// BIN over a .count, integer width.
	byBinCount := groupedBy(t, db, `type = resource GROUP BY BIN(tags.count, 2) COUNT()`, "bin_tags.count")
	requireInt64(t, byBinCount["0"], "count", wantCount["0"]+wantCount["1"])
	requireInt64(t, byBinCount["2"], "count", wantCount["2"]+wantCount["3"])

	// Real branch on meta: fractional width, negatives, NULL bin for the
	// non-numeric values and the missing key.
	wantReal := map[string]int64{}
	for _, r := range rows {
		if v := r.metaNumber("n"); v != nil {
			wantReal[fmt.Sprint(math.Floor(*v/0.5)*0.5)]++
		} else {
			wantReal["NULL"]++
		}
	}
	byReal := groupedBy(t, db, `type = resource GROUP BY BIN(meta.n, 0.5) COUNT() ORDER BY bin_meta.n ASC`, "bin_meta.n")
	if len(byReal) != len(wantReal) {
		t.Fatalf("real bins = %v, want %v", byReal, wantReal)
	}
	for k, n := range wantReal {
		if byReal[k] == nil {
			t.Errorf("missing real bin %s in %v", k, byReal)
			continue
		}
		requireInt64(t, byReal[k], "count", n)
	}
	// A whole width over meta still uses the real branch: -3 -> -5, 2.5 -> 0.
	wantWhole := map[string]int64{}
	for _, r := range rows {
		if v := r.metaNumber("n"); v != nil {
			wantWhole[fmt.Sprint(math.Floor(*v/5)*5)]++
		} else {
			wantWhole["NULL"]++
		}
	}
	byWhole := groupedBy(t, db, `type = resource GROUP BY BIN(meta.n, 5) COUNT()`, "bin_meta.n")
	for k, n := range wantWhole {
		if byWhole[k] == nil {
			t.Errorf("missing whole-width bin %s in %v", k, byWhole)
			continue
		}
		requireInt64(t, byWhole[k], "count", n)
	}

	// NULL bin sorts last, explicitly, on both dialects.
	ordered := statRun(t, db, `type = resource GROUP BY BIN(meta.n, 0.5) COUNT() ORDER BY bin_meta.n DESC`)
	if ordered[len(ordered)-1]["bin_meta.n"] != nil {
		t.Errorf("DESC order does not end with the NULL bin: %v", ordered)
	}
	ordered = statRun(t, db, `type = resource GROUP BY BIN(meta.n, 0.5) COUNT()`)
	if ordered[len(ordered)-1]["bin_meta.n"] != nil || ordered[0]["bin_meta.n"] == nil {
		t.Errorf("implicit order does not put the NULL bin last: %v", ordered)
	}
}

func runStatisticsPercentAndIf(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)
	type agg struct {
		n, untagged, wide int
		size              float64
	}
	by := map[string]*agg{}
	var total int
	var totalSize float64
	for _, r := range rows {
		a := by[r.CT]
		if a == nil {
			a = &agg{}
			by[r.CT] = a
		}
		a.n++
		a.size += float64(r.Size)
		if len(r.Tags) == 0 {
			a.untagged++
		}
		if r.W > 1000 {
			a.wide++
		}
		total++
		totalSize += float64(r.Size)
	}
	got := groupedBy(t, db, `type = resource GROUP BY contentType COUNT() PERCENT() PERCENT(fileSize) COUNT_IF(tags IS EMPTY) AS untagged PERCENT_IF(tags IS EMPTY) AS untagged_pct COUNT_IF(width > 1000) AS wide`, "contentType")
	for ct, a := range by {
		row := got[ct]
		expectNear(t, row, "percent", ptr(float64(a.n)*100/float64(total)))
		expectNear(t, row, "percent_fileSize", ptr(a.size*100/totalSize))
		requireInt64(t, row, "untagged", int64(a.untagged))
		expectNear(t, row, "untagged_pct", ptr(float64(a.untagged)*100/float64(a.n)))
		requireInt64(t, row, "wide", int64(a.wide))
	}

	// HAVING does not change a share: PERCENT's denominator is the whole
	// filtered set, so shares of the surviving groups no longer sum to 100.
	having := statRun(t, db, `type = resource GROUP BY contentType COUNT() PERCENT() HAVING COUNT() >= 9`)
	for _, r := range having {
		expectNear(t, r, "percent", ptr(float64(by[r["contentType"].(string)].n)*100/float64(total)))
	}

	// An _IF in HAVING that the select list does not name builds its own subquery.
	hv := statRun(t, db, `type = resource GROUP BY contentType COUNT() HAVING PERCENT_IF(tags IS EMPTY) > 20 AND PERCENT() > 1`)
	wantGroups := 0
	for _, a := range by {
		if float64(a.untagged)*100/float64(a.n) > 20 {
			wantGroups++
		}
	}
	if len(hv) != wantGroups {
		t.Errorf("HAVING on an unselected PERCENT_IF returned %d groups, want %d: %v", len(hv), wantGroups, hv)
	}

	// A junction key: shares of join rows still sum to 100.
	var sum float64
	for _, r := range statRun(t, db, `type = resource GROUP BY tags COUNT() PERCENT()`) {
		sum += r["percent"].(float64)
	}
	if math.Abs(sum-100) > 1e-9 {
		t.Errorf("shares over a junction key sum to %v, want 100", sum)
	}

	// Conditions that join: owner and tags inside the subquery.
	r := statOne(t, db, `type = resource COUNT_IF(tags = "photo") AS has_photo COUNT_IF(owner.name = "Nobody") AS owned`)
	photo := 0
	for _, row := range rows {
		if len(row.Tags) >= 1 {
			photo++
		}
	}
	requireInt64(t, r, "has_photo", int64(photo))
	requireInt64(t, r, "owned", 0)
}

func runStatisticsSummaryClauses(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)

	// Zero matching rows: one row, COUNT forms 0 and everything else NULL.
	empty := statOne(t, db, `type = resource AND id = 999999 COUNT() COUNT(width) COUNT_IF(width > 1) AS w COUNT(DISTINCT meta.n) PERCENT() MEDIAN(fileSize) STDDEV(fileSize) VARIANCE_POP(fileSize) SUM(fileSize) AVG(fileSize) IQR(fileSize) PERCENT_IF(width > 1) AS wp PERCENT(fileSize)`)
	for _, key := range []string{"count", "count_width", "w", "count_distinct_meta.n"} {
		requireInt64(t, empty, key, 0)
	}
	for _, key := range []string{"percent", "median_fileSize", "stddev_fileSize", "variance_pop_fileSize", "sum_fileSize", "avg_fileSize", "iqr_fileSize", "wp", "percent_fileSize"} {
		if empty[key] != nil {
			t.Errorf("%s over no rows = %v, want NULL", key, empty[key])
		}
	}

	// A single value: sample spread is NULL, population spread 0, every percentile is the value.
	one := statOne(t, db, `type = resource AND id = 100 STDDEV(fileSize) VARIANCE(fileSize) STDDEV_POP(fileSize) VARIANCE_POP(fileSize) MEDIAN(fileSize) PERCENTILE(fileSize, 0) PERCENTILE(fileSize, 100) PERCENT()`)
	if one["stddev_fileSize"] != nil || one["variance_fileSize"] != nil {
		t.Errorf("sample spread of one value = %v, %v, want NULL", one["stddev_fileSize"], one["variance_fileSize"])
	}
	expectNear(t, one, "stddev_pop_fileSize", ptr(0))
	expectNear(t, one, "variance_pop_fileSize", ptr(0))
	expectNear(t, one, "median_fileSize", ptr(100))
	expectNear(t, one, "p0_fileSize", ptr(100))
	expectNear(t, one, "p100_fileSize", ptr(100))
	expectNear(t, one, "percent", ptr(100))

	// HAVING keeps or drops the one row.
	if got := statRun(t, db, `type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30`); len(got) != 1 {
		t.Errorf("HAVING COUNT() >= 30 over 36 rows returned %d rows", len(got))
	}
	if got := statRun(t, db, `type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 37`); len(got) != 0 {
		t.Errorf("HAVING COUNT() >= 37 over 36 rows returned %d rows", len(got))
	}
	if got := statRun(t, db, `type = resource COUNT() HAVING MEDIAN(fileSize) > 1mb`); len(got) != 1 {
		t.Errorf("HAVING MEDIAN(fileSize) > 1mb returned %d rows, want 1 (median 1,536,000)", len(got))
	}
	// LIMIT 0 and OFFSET 1 leave no row; a summary has no default LIMIT.
	if got := statRun(t, db, `type = resource COUNT() LIMIT 0`); len(got) != 0 {
		t.Errorf("LIMIT 0 returned %v", got)
	}
	if got := statRun(t, db, `type = resource COUNT() OFFSET 1`); len(got) != 0 {
		t.Errorf("OFFSET 1 returned %v", got)
	}
	if got := statRun(t, db, `type = resource COUNT() ORDER BY count DESC`); len(got) != 1 {
		t.Errorf("ORDER BY on a summary returned %v", got)
	}
}

func runStatisticsGoTypes(t *testing.T, db *gorm.DB) {
	loadStatFixture(t, db, statFixture())
	row := statOne(t, db, `type = resource COUNT() COUNT(width) COUNT(DISTINCT contentType) COUNT(meta.n) COUNT(DISTINCT meta.n) SUM(fileSize) SUM(tags.count) COUNT_IF(width > 1) AS ci AVG(fileSize) MEDIAN(fileSize) PERCENTILE(meta.n, 10) IQR(width) STDDEV(width) VARIANCE(width) STDDEV_POP(width) VARIANCE_POP(width) PERCENT() PERCENT(fileSize) PERCENT_IF(width > 1) AS pi MIN(fileSize) MAX(created)`)
	for _, key := range []string{"count", "count_width", "count_distinct_contentType", "count_meta.n", "count_distinct_meta.n", "sum_fileSize", "sum_tags.count", "ci", "min_fileSize"} {
		if _, ok := row[key].(int64); !ok {
			t.Errorf("%s is %T (%v), want int64", key, row[key], row[key])
		}
	}
	for _, key := range []string{"avg_fileSize", "median_fileSize", "p10_meta.n", "iqr_width", "stddev_width", "variance_width", "stddev_pop_width", "variance_pop_width", "percent", "percent_fileSize", "pi"} {
		if _, ok := row[key].(float64); !ok {
			t.Errorf("%s is %T (%v), want float64", key, row[key], row[key])
		}
	}
}

func runStatisticsBucketedKeys(t *testing.T, db *gorm.DB) {
	rows := statFixture()
	loadStatFixture(t, db, rows)
	for _, c := range []struct {
		query, key string
		want       int
	}{
		{`type = resource GROUP BY BIN(fileSize, 5mb)`, "bin_fileSize", 3},
		{`type = resource GROUP BY tags.count`, "tags.count", 4},
		{`type = resource GROUP BY BIN(meta.n, 0.5)`, "bin_meta.n", 0},
	} {
		q := shapesQuery(t, c.query)
		keys, err := TranslateGroupByKeys(q, db, TranslateOptions{})
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if c.want > 0 && len(keys) != c.want {
			t.Errorf("%s: %d keys, want %d: %v", c.query, len(keys), c.want, keys)
		}
		// Every key fetches its own bucket by the value the key query returned,
		// and the buckets together hold every row.
		total := 0
		for _, key := range keys {
			bucket, err := TranslateGroupByBucket(q, db, key, TranslateOptions{})
			if err != nil {
				t.Fatalf("%s bucket %v: %v", c.query, key, err)
			}
			var found []testResource
			if err := bucket.Find(&found).Error; err != nil {
				t.Fatalf("%s bucket %v: %v", c.query, key, err)
			}
			if len(found) == 0 {
				t.Errorf("%s: bucket %v is empty", c.query, key)
			}
			total += len(found)
		}
		if total != len(rows) {
			t.Errorf("%s: buckets hold %d rows, want %d", c.query, total, len(rows))
		}
		_ = strings.TrimSpace
	}
}

var statisticsSuites = []struct {
	name string
	run  func(*testing.T, *gorm.DB)
}{
	{"summary over fileSize", runStatisticsSummary},
	{"meta rule", runStatisticsMeta},
	{"count arguments", runStatisticsCountArguments},
	{"bins", runStatisticsBins},
	{"percent and if", runStatisticsPercentAndIf},
	{"summary clauses and zero rows", runStatisticsSummaryClauses},
	{"go types", runStatisticsGoTypes},
	{"bucketed keys", runStatisticsBucketedKeys},
}

func TestStatisticsTranslate_SQLite(t *testing.T) {
	for _, s := range statisticsSuites {
		t.Run(s.name, func(t *testing.T) { s.run(t, setupTestDB(t)) })
	}
}
