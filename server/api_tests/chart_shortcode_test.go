package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"

	"mahresources/models"
	"mahresources/mrql"
)

func TestChartShortcode(t *testing.T) {
	checkChartShortcode(t, setupAuthEnv(t))
}

// Exercise the recipes as delivered by the editor's built-in help. The same
// fixture runs on PostgreSQL, including date buckets and the exact bin edge.
func checkChartShortcode(t *testing.T, tc *TestContext) {
	root, outside := &models.Group{Name: "chart-root"}, &models.Group{Name: "chart-outside"}
	mkSim(t, tc, root)
	mkSim(t, tc, outside)
	child := &models.Group{Name: "chart-child", OwnerId: &root.ID}
	mkSim(t, tc, child)
	add := func(owner *models.Group, name, mime string, size int64, month time.Month) {
		mkSim(t, tc, &models.Resource{
			OwnerId: &owner.ID, Name: name, Location: name, Hash: name,
			ContentType: mime, FileSize: size, CreatedAt: time.Date(2026, month, 10, 12, 0, 0, 0, time.UTC),
		})
	}
	const width = 5 * 1024 * 1024
	add(root, "first", "image/png", 100, time.January)
	add(child, "second", "image/png", 200, time.March)
	add(child, "third", "text/plain", width, time.March)
	// Outside data both changes an existing total and introduces a new key.
	add(outside, "fourth", "image/png", 400, time.April)
	add(outside, "fifth", "video/mp4", 800, time.April)

	guest := pivotScopedBearer(t, tc, root.ID, "chart-guest", models.RoleGuest)
	admin := roleBearer(t, tc, models.RoleAdmin)
	render := func(t *testing.T, bearer, tpl string) string {
		t.Helper()
		return deferredHTML(t, tc, bearer, "group", root.ID, tpl)
	}
	columns := []string{"contentType", "count", "bytes"}
	inside := []map[string]any{
		{"contentType": "image/png", "count": 2, "bytes": 300},
		{"contentType": "text/plain", "count": 1, "bytes": width},
	}

	t.Run("editor examples", func(t *testing.T) {
		rr := doReq(tc, http.MethodGet, "/v1/shortcodes/docs", map[string]string{"Authorization": admin}, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code)
		var docs []shortcodeDoc
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &docs))
		var recipes []string
		for _, doc := range docs {
			if doc.Name == "chart" && doc.Source == "builtin" {
				for _, ex := range doc.Examples {
					recipes = append(recipes, ex.Code)
				}
			}
		}
		for _, recipe := range []struct {
			code    string
			columns []string
			rows    []map[string]any
		}{
			{`[chart title="Files by type" query="type = resource GROUP BY contentType COUNT() SUM(fileSize) AS bytes ORDER BY count DESC, contentType ASC"]`, columns, inside},
			{`[chart title="Uploads" query="type = resource GROUP BY created.month COUNT() ORDER BY created.month"]`, []string{"created.month", "count"}, []map[string]any{
				{"created.month": "2026-01", "count": 1}, {"created.month": "2026-03", "count": 2},
			}},
			{`[chart title="File sizes" query="type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize"]`, []string{"bin_fileSize", "count"}, []map[string]any{
				{"bin_fileSize": 0, "count": 2}, {"bin_fileSize": width, "count": 1},
			}},
		} {
			require.Contains(t, recipes, recipe.code)
			checkChartRows(t, render(t, admin, recipe.code), recipe.columns, recipe.rows, false, false)
		}
	})

	t.Run("viewer scope", func(t *testing.T) {
		const tpl = `[chart scope="%v" query="type = resource GROUP BY contentType COUNT() SUM(fileSize) AS bytes ORDER BY count DESC, contentType ASC"]`
		global, other := fmt.Sprintf(tpl, "global"), fmt.Sprintf(tpl, outside.ID)
		checkChartRows(t, render(t, admin, global), columns, []map[string]any{
			{"contentType": "image/png", "count": 3, "bytes": 700},
			inside[1],
			{"contentType": "video/mp4", "count": 1, "bytes": 800},
		}, false, false)
		checkChartRows(t, render(t, guest, global), columns, inside, false, false)
		checkChartRows(t, render(t, admin, other), columns, []map[string]any{
			{"contentType": "image/png", "count": 1, "bytes": 400},
			{"contentType": "video/mp4", "count": 1, "bytes": 800},
		}, false, false)
		empty := render(t, guest, other)
		require.Contains(t, empty, "No results.")
		require.NotContains(t, empty, "data-chart-result")
		require.NotContains(t, empty, "<table")
	})

	t.Run("truncation", func(t *testing.T) {
		const tpl = `[chart query="type = resource GROUP BY contentType COUNT() SUM(fileSize) AS bytes HAVING COUNT() >= 1 ORDER BY count DESC LIMIT %d"]`
		for _, limit := range []int{1, 2} {
			out := render(t, guest, fmt.Sprintf(tpl, limit))
			checkChartRows(t, out, columns, inside[:limit], limit < len(inside), true)
		}
	})
}

// Compare the chart input and the no-JavaScript table independently with
// the seeded aggregates, including column order and raw byte values.
func checkChartRows(t *testing.T, out string, columns []string, rows []map[string]any, truncated, having bool) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(out))
	require.NoError(t, err)
	var result struct {
		Rows                 json.RawMessage
		ColumnInfo           []mrql.ColumnInfo
		Truncated, HasHaving bool
	}
	var table [][]string
	for n := range doc.Descendants() {
		for _, a := range n.Attr {
			if a.Key == "data-chart-result" {
				require.NoError(t, json.Unmarshal([]byte(a.Val), &result))
			}
		}
		if n.Data != "details" {
			continue
		}
		for tr := range n.Descendants() {
			if tr.Data != "tr" {
				continue
			}
			var row []string
			for c := range tr.ChildNodes() {
				if c.Data == "th" || c.Data == "td" {
					require.NotNil(t, c.FirstChild)
					row = append(row, c.FirstChild.Data)
				}
			}
			table = append(table, row)
		}
	}
	require.NotEmpty(t, result.Rows, "chart input missing from %s", out)
	want, err := json.Marshal(rows)
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(result.Rows))
	require.Equal(t, truncated, result.Truncated)
	require.Equal(t, truncated, strings.Contains(out, "The query matched more groups."))
	require.Equal(t, having, result.HasHaving)
	var names []string
	for _, c := range result.ColumnInfo {
		names = append(names, c.Name)
	}
	require.Equal(t, columns, names)
	wantTable := [][]string{columns}
	for _, values := range rows {
		var row []string
		for _, name := range columns {
			row = append(row, fmt.Sprint(values[name]))
		}
		wantTable = append(wantTable, row)
	}
	require.Equal(t, wantTable, table)
}
