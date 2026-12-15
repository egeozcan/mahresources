package shortcodes

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The table is drawn in the order the query wrote its columns, which a Go map
// cannot supply, and a NULL cell is empty rather than "<nil>".
func TestRenderAggregatedTableColumnOrderAndNull(t *testing.T) {
	rows := []map[string]any{
		{"contentType": "image/png", "count": int64(3), "median_fileSize": nil, "percent": 12.5},
		{"contentType": nil, "count": int64(1), "median_fileSize": 2048.0, "percent": 0.5},
	}
	for i := 0; i < 20; i++ { // map iteration order is randomised per range
		m := newRenderMeter(context.Background())
		out := renderAggregatedTable(m, []string{"percent", "contentType", "count", "median_fileSize"}, rows)
		assert.NotContains(t, out, "&lt;nil&gt;")
		assert.NotContains(t, out, "<nil>")
		header := out[:strings.Index(out, "</tr></thead>")]
		order := []string{"percent", "contentType", "count", "median_fileSize"}
		last := -1
		for _, name := range order {
			at := strings.Index(header, ">"+name+"<")
			if at <= last {
				t.Fatalf("column %s out of order in %s", name, header)
			}
			last = at
		}
		assert.Contains(t, out, `whitespace-nowrap"></td>`)
	}
}
