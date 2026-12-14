package api_tests

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/types"
)

// A randomized cross-dialect property test: for each seed, 300 resources with
// random sizes, types, widths, tags, creation times and a meta.n of every JSON
// kind are loaded, a fixed set of statistics queries is run through POST
// /v1/mrql, and every cell must equal a value computed in Go from the same rows.
// The SQLite test and the PostgreSQL twin use the same seeds, so a pass on both
// means SQLite == the Go reference == PostgreSQL.

type propRow struct {
	size    int64
	ct      string
	width   int
	tags    int
	created time.Time
	// n is meta.n as the numeric rule reads it, in hundredths (no float error in
	// the reference); ok is false when it is not a number under the rule.
	nCents int64
	nOK    bool
}

var propDecimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func genPropRows(seed int64) ([]propRow, []string) {
	r := rand.New(rand.NewSource(seed))
	cts := []string{"image/png", "image/jpeg", "application/pdf", "text/plain"}
	rows := make([]propRow, 300)
	metas := make([]string, 300)
	for i := range rows {
		row := propRow{
			size:    int64(r.Intn(20)) * int64(1+r.Intn(900)),
			ct:      cts[r.Intn(len(cts))],
			width:   100 + r.Intn(40)*25,
			tags:    r.Intn(4),
			created: time.Date(2023+r.Intn(3), time.Month(1+r.Intn(12)), 1+r.Intn(28), r.Intn(24), 0, 0, 0, time.UTC),
		}
		cents := int64(r.Intn(40001) - 10000) // -100.00 .. 300.00
		text := fmt.Sprintf("%d.%02d", cents/100, abs64(cents)%100)
		if cents < 0 && cents > -100 {
			text = "-" + text // -0.50, not 0.50
		}
		switch r.Intn(6) {
		case 0, 1: // a JSON number
			metas[i] = fmt.Sprintf(`{"n":%s}`, text)
			row.nCents, row.nOK = cents, true
		case 2: // a numeric string
			metas[i] = fmt.Sprintf(`{"n":%q}`, text)
			row.nCents, row.nOK = cents, true
		case 3: // text that is not a number
			metas[i] = `{"n":"abc"}`
		case 4:
			metas[i] = `{"n":null}`
		default:
			metas[i] = `{}`
		}
		rows[i] = row
	}
	return rows, metas
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func pctl(values []float64, p float64) any {
	if len(values) == 0 {
		return nil
	}
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	rank := float64(len(s)-1) * p / 100
	lo, hi := math.Floor(rank), math.Ceil(rank)
	return s[int(lo)] + (rank-lo)*(s[int(hi)]-s[int(lo)])
}

func variance(values []float64, sample bool) any {
	n := float64(len(values))
	if n == 0 || (sample && n < 2) {
		return nil
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / n
	var ss float64
	for _, v := range values {
		ss += (v - mean) * (v - mean)
	}
	if sample {
		return ss / (n - 1)
	}
	return ss / n
}

func stddev(values []float64, sample bool) any {
	v := variance(values, sample)
	if v == nil {
		return nil
	}
	return math.Sqrt(v.(float64))
}

func sum(values []float64) any {
	if len(values) == 0 {
		return nil
	}
	var s float64
	for _, v := range values {
		s += v
	}
	return s
}

func avg(values []float64) any {
	if len(values) == 0 {
		return nil
	}
	return sum(values).(float64) / float64(len(values))
}

func propCellOK(got, want any) error {
	if want == nil {
		if got != nil {
			return fmt.Errorf("got %v, want NULL", got)
		}
		return nil
	}
	if s, ok := want.(string); ok {
		if fmt.Sprint(got) != s {
			return fmt.Errorf("got %v, want %q", got, s)
		}
		return nil
	}
	var w float64
	switch n := want.(type) {
	case int:
		w = float64(n)
	case int64:
		w = float64(n)
	case float64:
		w = n
	default:
		return fmt.Errorf("bad expectation %T", want)
	}
	g, ok := got.(float64)
	if !ok {
		return fmt.Errorf("got %v (%T), want %v", got, got, w)
	}
	if math.Abs(g-w) > 1e-9*math.Max(1, math.Abs(w)) {
		return fmt.Errorf("got %v, want %v", g, w)
	}
	return nil
}

type propQuery struct {
	query string
	want  func(rows []propRow) []map[string]any
}

func propQueries() []propQuery {
	sizes := func(rows []propRow) []float64 {
		out := make([]float64, len(rows))
		for i, r := range rows {
			out[i] = float64(r.size)
		}
		return out
	}
	ns := func(rows []propRow) []float64 {
		var out []float64
		for _, r := range rows {
			if r.nOK {
				out = append(out, float64(r.nCents)/100)
			}
		}
		return out
	}
	byCT := func(rows []propRow) ([]string, map[string][]propRow) {
		groups := map[string][]propRow{}
		for _, r := range rows {
			groups[r.ct] = append(groups[r.ct], r)
		}
		keys := make([]string, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys, groups
	}
	return []propQuery{
		{`type = resource COUNT() SUM(fileSize) AVG(fileSize) MEDIAN(fileSize) PERCENTILE(fileSize, 90) STDDEV(fileSize) VARIANCE_POP(fileSize) IQR(fileSize)`,
			func(rows []propRow) []map[string]any {
				s := sizes(rows)
				return []map[string]any{{"count": len(rows), "sum_fileSize": sum(s), "avg_fileSize": avg(s), "median_fileSize": pctl(s, 50), "p90_fileSize": pctl(s, 90),
					"stddev_fileSize": stddev(s, true), "variance_pop_fileSize": variance(s, false), "iqr_fileSize": pctl(s, 75).(float64) - pctl(s, 25).(float64)}}
			}},
		{`type = resource SUM(meta.n) AVG(meta.n) MEDIAN(meta.n) STDDEV(meta.n) PERCENTILE(meta.n, 25)`,
			func(rows []propRow) []map[string]any {
				n := ns(rows)
				return []map[string]any{{"sum_meta.n": sum(n), "avg_meta.n": avg(n), "median_meta.n": pctl(n, 50), "stddev_meta.n": stddev(n, true), "p25_meta.n": pctl(n, 25)}}
			}},
		{`type = resource GROUP BY contentType COUNT() PERCENT() MEDIAN(width) ORDER BY contentType`,
			func(rows []propRow) []map[string]any {
				keys, groups := byCT(rows)
				var out []map[string]any
				for _, k := range keys {
					w := make([]float64, len(groups[k]))
					for i, r := range groups[k] {
						w[i] = float64(r.width)
					}
					out = append(out, map[string]any{"contentType": k, "count": len(groups[k]), "percent": 100 * float64(len(groups[k])) / float64(len(rows)), "median_width": pctl(w, 50)})
				}
				return out
			}},
		{`type = resource GROUP BY BIN(fileSize, 1000) COUNT() PERCENT()`,
			func(rows []propRow) []map[string]any {
				counts := map[int64]int{}
				for _, r := range rows {
					counts[r.size/1000*1000]++
				}
				var edges []int64
				for e := range counts {
					edges = append(edges, e)
				}
				sort.Slice(edges, func(i, j int) bool { return edges[i] < edges[j] })
				var out []map[string]any
				for _, e := range edges {
					out = append(out, map[string]any{"bin_fileSize": e, "count": counts[e], "percent": 100 * float64(counts[e]) / float64(len(rows))})
				}
				return out
			}},
		{`type = resource GROUP BY BIN(meta.n, 2.5) COUNT() AVG(fileSize)`,
			func(rows []propRow) []map[string]any {
				bins := map[int64][]propRow{}
				for _, r := range rows {
					if !r.nOK {
						bins[math.MinInt64] = append(bins[math.MinInt64], r)
						continue
					}
					edge := int64(math.Floor(float64(r.nCents)/250)) * 250
					bins[edge] = append(bins[edge], r)
				}
				var edges []int64
				for e := range bins {
					edges = append(edges, e)
				}
				// NULL bin last, the rest ascending.
				sort.Slice(edges, func(i, j int) bool {
					if edges[i] == math.MinInt64 || edges[j] == math.MinInt64 {
						return edges[j] == math.MinInt64 && edges[i] != math.MinInt64
					}
					return edges[i] < edges[j]
				})
				var out []map[string]any
				for _, e := range edges {
					row := map[string]any{"count": len(bins[e]), "avg_fileSize": avg(sizes(bins[e]))}
					if e == math.MinInt64 {
						row["bin_meta.n"] = nil
					} else {
						row["bin_meta.n"] = float64(e) / 100
					}
					out = append(out, row)
				}
				return out
			}},
		{`type = resource GROUP BY tags.count COUNT() AVG(fileSize) ORDER BY tags.count`,
			func(rows []propRow) []map[string]any {
				groups := map[int][]propRow{}
				for _, r := range rows {
					groups[r.tags] = append(groups[r.tags], r)
				}
				var out []map[string]any
				for n := 0; n <= 3; n++ {
					if len(groups[n]) > 0 {
						out = append(out, map[string]any{"tags.count": n, "count": len(groups[n]), "avg_fileSize": avg(sizes(groups[n]))})
					}
				}
				return out
			}},
		{`type = resource GROUP BY created.year COUNT() PERCENT_IF(contentType = "image/png") AS png_pct COUNT_IF(tags IS EMPTY) AS untagged ORDER BY created.year`,
			func(rows []propRow) []map[string]any {
				groups := map[string][]propRow{}
				for _, r := range rows {
					groups[strconv.Itoa(r.created.Year())] = append(groups[strconv.Itoa(r.created.Year())], r)
				}
				var years []string
				for y := range groups {
					years = append(years, y)
				}
				sort.Strings(years)
				var out []map[string]any
				for _, y := range years {
					png, untagged := 0, 0
					for _, r := range groups[y] {
						if r.ct == "image/png" {
							png++
						}
						if r.tags == 0 {
							untagged++
						}
					}
					out = append(out, map[string]any{"created.year": y, "count": len(groups[y]), "png_pct": 100 * float64(png) / float64(len(groups[y])), "untagged": untagged})
				}
				return out
			}},
		{`type = resource GROUP BY contentType COUNT() STDDEV(meta.n) HAVING COUNT() > 70 ORDER BY contentType`,
			func(rows []propRow) []map[string]any {
				keys, groups := byCT(rows)
				var out []map[string]any
				for _, k := range keys {
					if len(groups[k]) > 70 {
						out = append(out, map[string]any{"contentType": k, "count": len(groups[k]), "stddev_meta.n": stddev(ns(groups[k]), true)})
					}
				}
				return out
			}},
	}
}

func runMRQLStatisticsProperty(t *testing.T, newEnv func(*testing.T) *TestContext) {
	for seed := int64(1); seed <= 10; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			tc := newEnv(t)
			rows, metas := genPropRows(seed)
			tags := []*models.Tag{{Name: "p1"}, {Name: "p2"}, {Name: "p3"}}
			for _, tag := range tags {
				if err := tc.DB.Create(tag).Error; err != nil {
					t.Fatal(err)
				}
			}
			resources := make([]models.Resource, len(rows))
			for i, r := range rows {
				resources[i] = models.Resource{Name: fmt.Sprintf("p%d", i), ContentType: r.ct, FileSize: r.size, Width: uint(r.width), Hash: fmt.Sprintf("ph%d-%d", seed, i), Location: fmt.Sprintf("pl%d-%d", seed, i),
					ResourceCategoryId: 1, Meta: types.JSON(metas[i]), Tags: tags[:r.tags]}
				resources[i].CreatedAt, resources[i].UpdatedAt = r.created, r.created
			}
			if err := tc.DB.CreateInBatches(&resources, 50).Error; err != nil {
				t.Fatal(err)
			}
			for _, q := range propQueries() {
				resp := tc.MakeRequest(http.MethodPost, "/v1/mrql", map[string]any{"query": q.query, "limit": 500})
				if resp.Code != http.StatusOK {
					t.Fatalf("%s = %d: %s", q.query, resp.Code, resp.Body.String())
				}
				var body struct {
					Rows []map[string]any `json:"rows"`
				}
				if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				want := q.want(rows)
				if len(body.Rows) != len(want) {
					t.Errorf("%s\n  %d rows, want %d: %v", q.query, len(body.Rows), len(want), body.Rows)
					continue
				}
				for i, w := range want {
					for key, v := range w {
						if err := propCellOK(body.Rows[i][key], v); err != nil {
							t.Errorf("%s\n  row %d %s: %v", strings.Join(strings.Fields(q.query), " "), i, key, err)
						}
					}
				}
			}
		})
	}
}

func TestMRQLStatisticsProperty(t *testing.T) { runMRQLStatisticsProperty(t, SetupTestEnv) }
