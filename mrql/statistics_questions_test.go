package mrql

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// The 13 questions the statistics feature has to answer. Each is one query,
// parsed, validated and executed on a seeded database, and every row is compared
// with a value computed in Go from the fixture alone, on SQLite and PostgreSQL.
// The same queries are the docs examples.

type statQuestion struct {
	id     string
	title  string
	query  string
	params map[string]any
	// seed prepares the database beyond the resource fixture (notes, groups).
	seed func(t *testing.T, db *gorm.DB)
	// want computes the expected rows, in result order, from the fixture.
	want func(rows []statRow) []map[string]any
}

func imageRows(rows []statRow) []statRow {
	var out []statRow
	for _, r := range rows {
		if strings.HasPrefix(r.CT, "image/") {
			out = append(out, r)
		}
	}
	return out
}

func yearOf(r statRow) string { return fmt.Sprint(r.Created.UTC().Year()) }

func sortedKeys[K ~string](m map[K][]statRow) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

func byYear(rows []statRow) map[string][]statRow {
	out := map[string][]statRow{}
	for _, r := range rows {
		out[yearOf(r)] = append(out[yearOf(r)], r)
	}
	return out
}

func sizesOf(rows []statRow) []float64 {
	out := make([]float64, len(rows))
	for i, r := range rows {
		out[i] = float64(r.Size)
	}
	return out
}

func mean(values []float64) float64 {
	var s float64
	for _, v := range values {
		s += v
	}
	return s / float64(len(values))
}

func fromRef(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func seedNotesForQuestionC(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`ALTER TABLE notes ADD COLUMN note_type_id INTEGER`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DELETE FROM notes`).Error; err != nil {
		t.Fatal(err)
	}
	for i, nt := range []int{1, 1, 1, 2, 2, 3} {
		if err := db.Exec(`INSERT INTO notes (id, name, note_type_id, meta, created_at, updated_at) VALUES (?, ?, ?, '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, i+1, fmt.Sprintf("n%d", i+1), nt).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// groupsForQuestionJ: categories 1 to 3 own parents with 3/2/1, 1/0 and 4
// children; the children sit in category 9.
func seedGroupsForQuestionJ(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`DELETE FROM groups`).Error; err != nil {
		t.Fatal(err)
	}
	id := uint(0)
	add := func(category uint, owner *uint) uint {
		id++
		g := testGroup{ID: id, Name: fmt.Sprintf("g%d", id), CategoryID: &category, OwnerID: owner, Meta: `{}`}
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	for category, childCounts := range map[uint][]int{1: {3, 2, 1}, 2: {1, 0}, 3: {4}} {
		for _, n := range childCounts {
			parent := add(category, nil)
			for c := 0; c < n; c++ {
				add(9, &parent)
			}
		}
	}
}

var statQuestions = []statQuestion{
	{id: "a", title: "median and p90 fileSize of images per year",
		query: `type = resource AND contentType ~ "image/*" GROUP BY created.year MEDIAN(fileSize) PERCENTILE(fileSize, 90) ORDER BY created.year`,
		want: func(rows []statRow) []map[string]any {
			var out []map[string]any
			groups := byYear(imageRows(rows))
			for _, y := range sortedKeys(groups) {
				s := sizesOf(groups[y])
				out = append(out, map[string]any{"created.year": y, "median_fileSize": fromRef(refPercentile(s, 50)), "p90_fileSize": fromRef(refPercentile(s, 90))})
			}
			return out
		}},
	{id: "b", title: "5 MB size histogram",
		query: `type = resource GROUP BY BIN(fileSize, 5mb) COUNT()`,
		want: func(rows []statRow) []map[string]any {
			counts := map[int64]int{}
			for _, r := range rows {
				counts[r.Size/5242880*5242880]++
			}
			var edges []int64
			for e := range counts {
				edges = append(edges, e)
			}
			sort.Slice(edges, func(i, j int) bool { return edges[i] < edges[j] })
			var out []map[string]any
			for _, e := range edges {
				out = append(out, map[string]any{"bin_fileSize": float64(e), "count": counts[e]})
			}
			return out
		}},
	{id: "c", title: "note type share", query: `type = note GROUP BY noteType COUNT() PERCENT() ORDER BY noteType`,
		seed: seedNotesForQuestionC,
		want: func([]statRow) []map[string]any {
			return []map[string]any{
				{"noteType": 1, "count": 3, "percent": 50.0},
				{"noteType": 2, "count": 2, "percent": 100.0 * 2 / 6},
				{"noteType": 3, "count": 1, "percent": 100.0 / 6},
			}
		}},
	{id: "d", title: "average tags per resource", query: `type = resource AVG(tags.count)`,
		want: func(rows []statRow) []map[string]any {
			return []map[string]any{{"avg_tags.count": mean(tagCounts(rows))}}
		}},
	{id: "e", title: "standard deviation of meta.rating", query: `type = resource STDDEV(meta.rating)`,
		want: func(rows []statRow) []map[string]any {
			return []map[string]any{{"stddev_meta.rating": fromRef(refStddev(metaFloats(rows, "rating"), true))}}
		}},
	{id: "f", title: "whole-set summary",
		query: `type = resource COUNT() SUM(fileSize) AVG(fileSize) MIN(fileSize) MAX(fileSize) MEDIAN(fileSize)`,
		want: func(rows []statRow) []map[string]any {
			s := sizesOf(rows)
			sum, lo, hi := 0.0, s[0], s[0]
			for _, v := range s {
				sum += v
				lo, hi = math.Min(lo, v), math.Max(hi, v)
			}
			return []map[string]any{{"count": len(rows), "sum_fileSize": sum, "avg_fileSize": mean(s), "min_fileSize": lo, "max_fileSize": hi, "median_fileSize": fromRef(refPercentile(s, 50))}}
		}},
	{id: "g", title: "distinct cameras", query: `type = resource COUNT(DISTINCT meta.camera)`,
		want: func(rows []statRow) []map[string]any {
			seen := map[string]bool{}
			for _, r := range rows {
				if v, ok := r.metaRaw("camera"); ok && v != nil {
					seen[fmt.Sprint(v)] = true
				}
			}
			return []map[string]any{{"count_distinct_meta.camera": len(seen)}}
		}},
	{id: "h", title: "tag-count distribution", query: `type = resource GROUP BY tags.count COUNT() ORDER BY tags.count`,
		want: func(rows []statRow) []map[string]any {
			counts := map[int]int{}
			for _, r := range rows {
				counts[len(r.Tags)]++
			}
			var out []map[string]any
			for n := 0; n <= 3; n++ {
				if counts[n] > 0 {
					out = append(out, map[string]any{"tags.count": n, "count": counts[n]})
				}
			}
			return out
		}},
	{id: "i", title: "width bins with average height",
		query: `type = resource AND contentType ~ "image/*" GROUP BY BIN(width, 200) COUNT() AVG(height)`,
		want: func(rows []statRow) []map[string]any {
			bins := map[uint][]statRow{}
			for _, r := range imageRows(rows) {
				bins[r.W/200*200] = append(bins[r.W/200*200], r)
			}
			var edges []uint
			for e := range bins {
				edges = append(edges, e)
			}
			sort.Slice(edges, func(i, j int) bool { return edges[i] < edges[j] })
			var out []map[string]any
			for _, e := range edges {
				heights := make([]float64, len(bins[e]))
				for i, r := range bins[e] {
					heights[i] = float64(r.H)
				}
				out = append(out, map[string]any{"bin_width": float64(e), "count": len(bins[e]), "avg_height": mean(heights)})
			}
			return out
		}},
	{id: "j", title: "group categories whose groups have a median child count above $min",
		query:  `type = group GROUP BY category COUNT() MEDIAN(children.count) HAVING MEDIAN(children.count) > $min ORDER BY median_children.count DESC`,
		params: map[string]any{"min": float64(1)},
		seed:   seedGroupsForQuestionJ,
		want: func([]statRow) []map[string]any {
			// category 3: one group with 4 children (median 4); category 1:
			// children 3, 2, 1 (median 2). Category 2 (median 0.5) and the
			// children's category 9 (median 0) fall below $min.
			return []map[string]any{
				{"category": 3, "count": 1, "median_children.count": 4.0},
				{"category": 1, "count": 3, "median_children.count": 2.0},
			}
		}},
	{id: "k", title: "share of untagged resources per content type",
		query: `type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC, contentType`,
		want: func(rows []statRow) []map[string]any {
			groups := map[string][]statRow{}
			for _, r := range rows {
				groups[r.CT] = append(groups[r.CT], r)
			}
			type entry struct {
				ct  string
				n   int
				pct float64
			}
			var entries []entry
			for ct, g := range groups {
				untagged := 0
				for _, r := range g {
					if len(r.Tags) == 0 {
						untagged++
					}
				}
				entries = append(entries, entry{ct, len(g), 100 * float64(untagged) / float64(len(g))})
			}
			sort.Slice(entries, func(i, j int) bool {
				if entries[i].pct != entries[j].pct {
					return entries[i].pct > entries[j].pct
				}
				return entries[i].ct < entries[j].ct
			})
			var out []map[string]any
			for _, e := range entries {
				out = append(out, map[string]any{"contentType": e.ct, "count": e.n, "untagged_pct": e.pct})
			}
			return out
		}},
	{id: "l", title: "interquartile range of image widths per year",
		query: `type = resource AND contentType ~ "image/*" GROUP BY created.year IQR(width) MEDIAN(width) ORDER BY created.year`,
		want: func(rows []statRow) []map[string]any {
			var out []map[string]any
			groups := byYear(imageRows(rows))
			for _, y := range sortedKeys(groups) {
				w := make([]float64, len(groups[y]))
				for i, r := range groups[y] {
					w[i] = float64(r.W)
				}
				out = append(out, map[string]any{"created.year": y, "iqr_width": *refPercentile(w, 75) - *refPercentile(w, 25), "median_width": fromRef(refPercentile(w, 50))})
			}
			return out
		}},
	{id: "m", title: "share of PNGs within each year",
		query: `type = resource GROUP BY created.year COUNT() PERCENT_IF(contentType = "image/png") AS png_pct ORDER BY created.year`,
		want: func(rows []statRow) []map[string]any {
			var out []map[string]any
			groups := byYear(rows)
			for _, y := range sortedKeys(groups) {
				png := 0
				for _, r := range groups[y] {
					if r.CT == "image/png" {
						png++
					}
				}
				out = append(out, map[string]any{"created.year": y, "count": len(groups[y]), "png_pct": 100 * float64(png) / float64(len(groups[y]))})
			}
			return out
		}},
}

func matchCell(got, want any) error {
	switch w := want.(type) {
	case nil:
		if got != nil {
			return fmt.Errorf("got %v, want NULL", got)
		}
	case string:
		if fmt.Sprint(got) != w {
			return fmt.Errorf("got %v, want %q", got, w)
		}
	case int:
		f := float64(w)
		return near(got, &f)
	case float64:
		return near(got, &w)
	default:
		return fmt.Errorf("unsupported expectation %T", want)
	}
	return nil
}

// runStatisticsQuestions runs every question on one dialect. It returns the
// result rows, compactly, keyed by question, so a run can be reported.
func runStatisticsQuestions(t *testing.T, newDB func(testing.TB) *gorm.DB) map[string]string {
	t.Helper()
	fixture := statFixture()
	report := map[string]string{}
	for _, q := range statQuestions {
		t.Run(q.id, func(t *testing.T) {
			db := newDB(t)
			loadStatFixture(t, db, fixture)
			if q.seed != nil {
				q.seed(t, db)
			}
			parsed, err := Parse(q.query)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if q.params != nil {
				if err := BindParams(parsed, q.params); err != nil {
					t.Fatalf("bind: %v", err)
				}
			}
			parsed.EntityType = ExtractEntityType(parsed)
			if err := Validate(parsed); err != nil {
				t.Fatalf("validate: %v", err)
			}
			result, err := TranslateGroupBy(parsed, db, TranslateOptions{})
			if err != nil {
				t.Fatalf("translate: %v", err)
			}
			derefRows(result.Rows)
			want := q.want(fixture)
			if len(result.Rows) != len(want) {
				t.Fatalf("%s: %d rows, want %d: %v", q.query, len(result.Rows), len(want), result.Rows)
			}
			for i, row := range want {
				for key, w := range row {
					if err := matchCell(result.Rows[i][key], w); err != nil {
						t.Errorf("%s row %d %s: %v", q.query, i, key, err)
					}
				}
				if len(result.Rows[i]) != len(row) {
					t.Errorf("row %d has columns %v, want %d columns", i, result.Rows[i], len(row))
				}
			}
			report[q.id] = compactRows(AggregatedColumns(parsed), result.Rows)
		})
	}
	return report
}

func compactRows(columns []string, rows []map[string]any) string {
	var parts []string
	for _, row := range rows {
		var cells []string
		for _, c := range columns {
			cells = append(cells, fmt.Sprintf("%s=%s", c, formatCell(row[c])))
		}
		parts = append(parts, "{"+strings.Join(cells, " ")+"}")
	}
	return strings.Join(parts, " ")
}

func formatCell(v any) string {
	switch n := v.(type) {
	case nil:
		return "NULL"
	case float64:
		return fmt.Sprintf("%.6g", n)
	}
	return fmt.Sprint(v)
}

func TestStatisticsQuestions_SQLite(t *testing.T) {
	report := runStatisticsQuestions(t, setupTestDB)
	for _, q := range statQuestions {
		t.Logf("QUESTION %s (%s)\n  %s\n  SQLite: %s", q.id, q.title, q.query, report[q.id])
	}
}
