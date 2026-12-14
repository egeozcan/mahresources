package api_tests

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

// The three statistics queries every surface has to carry. A surface that does
// not know the new syntax (BIN, a .count key, PERCENT_IF, MEDIAN, a summary)
// fails in this one table.
var statisticsSurfaceQueries = []struct {
	name, query string
	wantColumns []string
	summary     bool
	// rows are the expected run rows as "column=value" cells, one string per
	// row, computed by hand from seedStatisticsSurfaces.
	rows []string
}{
	{name: "Q1 summary", query: `type = resource COUNT() MEDIAN(fileSize) STDDEV(fileSize) HAVING COUNT() >= 1`,
		wantColumns: []string{"count", "median_fileSize", "stddev_fileSize"}, summary: true,
		rows: []string{"count=5 median_fileSize=4194304 stddev_fileSize=" + formatStat(surfaceStddev())}},
	{name: "Q2 bins", query: `type = resource GROUP BY BIN(fileSize, 5mb) COUNT() PERCENT()`,
		wantColumns: []string{"bin_fileSize", "count", "percent"},
		rows:        []string{"bin_fileSize=0 count=3 percent=60", "bin_fileSize=10485760 count=1 percent=20", "bin_fileSize=5242880 count=1 percent=20"}},
	{name: "Q3 tags.count", query: `type = resource GROUP BY tags.count COUNT() PERCENT_IF(contentType = "image/png")`,
		wantColumns: []string{"tags.count", "count", "percent_if_contentType"},
		rows:        []string{"count=1 percent_if_contentType=0 tags.count=2", "count=2 percent_if_contentType=100 tags.count=1", "count=2 percent_if_contentType=50 tags.count=0"}},
}

var surfaceSizes = []float64{1 << 20, 4 << 20, 6 << 20, 12 << 20, 3 << 20}

func surfaceStddev() float64 {
	var sum float64
	for _, s := range surfaceSizes {
		sum += s
	}
	mean := sum / float64(len(surfaceSizes))
	var ss float64
	for _, s := range surfaceSizes {
		ss += (s - mean) * (s - mean)
	}
	return math.Sqrt(ss / float64(len(surfaceSizes)-1))
}

func formatStat(v float64) string { return strconv.FormatFloat(v, 'g', 8, 64) }

// seedStatisticsSurfaces: five resources of 1, 4, 6, 12 and 3 MB; png, png,
// jpeg, jpeg, png with 0, 1, 2, 0 and 1 tags.
func seedStatisticsSurfaces(t *testing.T, tc *TestContext) {
	t.Helper()
	tags := []*models.Tag{{Name: "stat-a"}, {Name: "stat-b"}}
	for _, tag := range tags {
		if err := tc.DB.Create(tag).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows := []models.Resource{
		{Name: "s1", ContentType: "image/png", FileSize: 1 << 20},
		{Name: "s2", ContentType: "image/png", FileSize: 4 << 20, Tags: tags[:1]},
		{Name: "s3", ContentType: "image/jpeg", FileSize: 6 << 20, Tags: tags},
		{Name: "s4", ContentType: "image/jpeg", FileSize: 12 << 20},
		{Name: "s5", ContentType: "image/png", FileSize: 3 << 20, Tags: tags[1:]},
	}
	for i := range rows {
		rows[i].Hash, rows[i].Location, rows[i].ResourceCategoryId = fmt.Sprintf("sh%d", i), fmt.Sprintf("sl%d", i), 1
		if err := tc.DB.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// surfaceCell renders a cell so that a JSON number, a CSV string and a shortcode
// string compare equal: numbers in %g, NULL and "" as empty.
func surfaceCell(v any) string {
	switch n := v.(type) {
	case nil:
		return ""
	case float64:
		return formatStat(n)
	case string:
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			return formatStat(f)
		}
		return n
	}
	return fmt.Sprint(v)
}

// surfaceRows renders rows as one sorted "col=value" string per row, columns
// in the given order.
func surfaceRows(columns []string, rows []map[string]any) []string {
	var out []string
	for _, row := range rows {
		var cells []string
		for _, c := range columns {
			cells = append(cells, c+"="+surfaceCell(row[c]))
		}
		out = append(out, strings.Join(cells, " "))
	}
	sort.Strings(out)
	return out
}

func sortedCells(rows []string) []string {
	// "col=value" cells inside each row sorted by column, so expectations can
	// be written in any order.
	out := make([]string, len(rows))
	for i, r := range rows {
		cells := strings.Fields(r)
		sort.Strings(cells)
		out[i] = strings.Join(cells, " ")
	}
	sort.Strings(out)
	return out
}

func decodeGrouped(t *testing.T, body []byte) (columns []string, info []map[string]any, rows []map[string]any, raw map[string]any) {
	t.Helper()
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode: %v\n%s", err, body)
	}
	var typed struct {
		Columns    []string         `json:"columns"`
		ColumnInfo []map[string]any `json:"columnInfo"`
		Rows       []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(body, &typed); err != nil {
		t.Fatal(err)
	}
	return typed.Columns, typed.ColumnInfo, typed.Rows, raw
}

func runMRQLStatisticsSurfaces(t *testing.T, tc *TestContext) {
	seedStatisticsSurfaces(t, tc)
	for _, q := range statisticsSurfaceQueries {
		t.Run(q.name, func(t *testing.T) {
			// run: the reference every other surface is compared with.
			resp := tc.MakeRequest(http.MethodPost, "/v1/mrql", map[string]any{"query": q.query})
			if resp.Code != http.StatusOK {
				t.Fatalf("run = %d: %s", resp.Code, resp.Body.String())
			}
			columns, info, rows, raw := decodeGrouped(t, resp.Body.Bytes())
			if !equalStrings(columns, q.wantColumns) {
				t.Fatalf("columns = %v, want %v", columns, q.wantColumns)
			}
			if len(info) != len(columns) {
				t.Fatalf("columnInfo has %d entries for %d columns", len(info), len(columns))
			}
			for i, c := range columns {
				if info[i]["name"] != c {
					t.Errorf("columnInfo[%d].name = %v, want %s", i, info[i]["name"], c)
				}
			}
			if _, truncated := raw["truncated"]; truncated {
				t.Errorf("a %d-row result is not truncated", len(rows))
			}
			want := sortedCells(q.rows)
			got := sortedCells(surfaceRows(columns, rows))
			if !equalStrings(got, want) {
				t.Fatalf("run rows:\n got  %v\n want %v", got, want)
			}
			reference := surfaceRows(columns, rows)

			// validate
			if resp := tc.MakeRequest(http.MethodPost, "/v1/mrql/validate", map[string]any{"query": q.query}); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"valid":true`) {
				t.Errorf("validate = %d %s", resp.Code, resp.Body.String())
			}

			// explain: one statement; a GROUP BY exactly when the query has a key.
			resp = tc.MakeRequest(http.MethodPost, "/v1/mrql/explain", map[string]any{"query": q.query})
			if resp.Code != http.StatusOK {
				t.Fatalf("explain = %d: %s", resp.Code, resp.Body.String())
			}
			explain := decodeExplain(t, resp.Body.Bytes())
			if len(explain.Statements) != 1 {
				t.Fatalf("explain has %d statements", len(explain.Statements))
			}
			if has := strings.Contains(explain.Statements[0].SQL, "GROUP BY"); has == q.summary {
				t.Errorf("GROUP BY in the SQL = %v for summary=%v: %s", has, q.summary, explain.Statements[0].SQL)
			}

			// fingerprint: stable across a whitespace reformat, different for a different query.
			reformatted := strings.Join(strings.Fields(q.query), "   ")
			again := decodeExplain(t, tc.MakeRequest(http.MethodPost, "/v1/mrql/explain", map[string]any{"query": "  " + reformatted + "\n"}).Body.Bytes())
			if again.QueryFingerprint == "" || again.QueryFingerprint != explain.QueryFingerprint {
				t.Errorf("fingerprint %q vs %q after a whitespace reformat", explain.QueryFingerprint, again.QueryFingerprint)
			}

			// CSV export: the header is the output keys in query order.
			resp = tc.MakeRequest(http.MethodPost, "/v1/mrql/export", map[string]any{"query": q.query, "format": "csv"})
			if resp.Code != http.StatusOK {
				t.Fatalf("csv export = %d: %s", resp.Code, resp.Body.String())
			}
			records, err := csv.NewReader(strings.NewReader(resp.Body.String())).ReadAll()
			if err != nil || len(records) < 2 {
				t.Fatalf("csv: %v %v", err, records)
			}
			if !equalStrings(records[0], q.wantColumns) {
				t.Errorf("csv header = %v, want %v", records[0], q.wantColumns)
			}
			var csvRows []map[string]any
			for _, rec := range records[1:] {
				row := map[string]any{}
				for i, c := range records[0] {
					row[c] = rec[i]
				}
				csvRows = append(csvRows, row)
			}
			if got := surfaceRows(columns, csvRows); !equalStrings(got, reference) {
				t.Errorf("csv rows:\n got  %v\n want %v", got, reference)
			}

			// JSON export: the same columns, columnInfo and rows.
			resp = tc.MakeRequest(http.MethodPost, "/v1/mrql/export", map[string]any{"query": q.query, "format": "json"})
			if resp.Code != http.StatusOK {
				t.Fatalf("json export = %d: %s", resp.Code, resp.Body.String())
			}
			jcols, jinfo, jrows, _ := decodeGrouped(t, resp.Body.Bytes())
			if !equalStrings(jcols, columns) || len(jinfo) != len(info) {
				t.Errorf("json export columns %v / %d info", jcols, len(jinfo))
			}
			if got := surfaceRows(columns, jrows); !equalStrings(got, reference) {
				t.Errorf("json export rows:\n got  %v\n want %v", got, reference)
			}

			// saved query: create, run by id.
			created := tc.MakeRequest(http.MethodPost, "/v1/mrql/saved", map[string]any{"name": "stat " + q.name, "query": q.query})
			if created.Code != http.StatusOK && created.Code != http.StatusCreated {
				t.Fatalf("saved create = %d: %s", created.Code, created.Body.String())
			}
			var saved models.SavedMRQLQuery
			if err := json.Unmarshal(created.Body.Bytes(), &saved); err != nil || saved.ID == 0 {
				t.Fatalf("saved create body: %v %s", err, created.Body.String())
			}
			resp = tc.MakeRequest(http.MethodPost, fmt.Sprintf("/v1/mrql/saved/run?id=%d", saved.ID), nil)
			if resp.Code != http.StatusOK {
				t.Fatalf("saved run = %d: %s", resp.Code, resp.Body.String())
			}
			scols, _, srows, _ := decodeGrouped(t, resp.Body.Bytes())
			if got := surfaceRows(scols, srows); !equalStrings(scols, columns) || !equalStrings(got, reference) {
				t.Errorf("saved run: columns %v rows %v", scols, got)
			}

			// [mrql] shortcode: value= reads a column of the first row. The key
			// "count" is reserved for the number of rows (extractScalarFromResult),
			// so a summary is read through its second aggregate.
			if q.summary {
				metaCtx := template_filters.BuildMetaContextForEntity(&models.Group{Name: "host"}, tc.AppCtx)
				first := columns[1]
				got := shortcodes.Process(context.Background(),
					fmt.Sprintf(`[mrql query='%s' scope="global" value="%s"]`, q.query, first), *metaCtx, nil, template_filters.BuildQueryExecutor(tc.AppCtx))
				if surfaceCell(got) != surfaceCell(rows[0][first]) {
					t.Errorf("[mrql value=%s] = %q, want %v", first, got, rows[0][first])
				}
			}
			table := shortcodes.Process(context.Background(),
				fmt.Sprintf(`[mrql query='%s' scope="global" format="table"]`, q.query),
				*template_filters.BuildMetaContextForEntity(&models.Group{Name: "host"}, tc.AppCtx), nil, template_filters.BuildQueryExecutor(tc.AppCtx))
			last := -1
			for _, c := range columns {
				at := strings.Index(table, ">"+c+"<")
				if at <= last {
					t.Errorf("[mrql] table header %s out of order:\n%s", c, table)
				}
				last = at
			}
		})
	}
}

func TestMRQLStatisticsSurfaces(t *testing.T) {
	runMRQLStatisticsSurfaces(t, SetupTestEnv(t))
}

func TestMCPMRQLStatisticsRows(t *testing.T) {
	env := newMCPEnv(t, false)
	seedStatisticsSurfaces(t, env.tc)
	cs := env.connect(t, clientOpts{})
	for _, q := range statisticsSurfaceQueries {
		res := callTool(t, cs, "mrql_query", map[string]any{"query": q.query})
		if res.IsError {
			t.Fatalf("%s: %s", q.name, resultText(res))
		}
		columns, info, rows, _ := decodeGrouped(t, []byte(resultText(res)))
		if !equalStrings(columns, q.wantColumns) || len(info) != len(columns) {
			t.Errorf("%s: columns %v info %d", q.name, columns, len(info))
		}
		if got := sortedCells(surfaceRows(columns, rows)); !equalStrings(got, sortedCells(q.rows)) {
			t.Errorf("%s:\n got  %v\n want %v", q.name, got, sortedCells(q.rows))
		}
	}
}
