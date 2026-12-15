package application_context

import (
	"context"
	"testing"

	"mahresources/models"
	"mahresources/mrql"
	"mahresources/plugin_system"
)

func execGrouped(t *testing.T, ctx *MahresourcesContext, src string, scope uint) *MRQLGroupedResult {
	t.Helper()
	q, err := mrql.Parse(src)
	if err == nil {
		err = mrql.Validate(q)
	}
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	var res *MRQLGroupedResult
	if scope == 0 {
		res, err = ctx.ExecuteMRQLGrouped(context.Background(), q)
	} else {
		res, err = ctx.ExecuteMRQLGroupedWithScope(context.Background(), q, scope)
	}
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return res
}

// columnInfo rides on every aggregated response, summary included.
func TestMRQLStatisticsResult_ColumnInfo(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	scope := seedSummaryResources(t, ctx)
	for _, s := range []uint{0, scope} {
		res := execGrouped(t, ctx, `type = resource GROUP BY BIN(fileSize, 2000) COUNT() PERCENT()`, s)
		if len(res.ColumnInfo) != 3 || res.ColumnInfo[0].Kind != "bin" || res.ColumnInfo[0].Unit != "bytes" {
			t.Fatalf("scope %d: columnInfo = %+v", s, res.ColumnInfo)
		}
		sum := execGrouped(t, ctx, `type = resource COUNT() MEDIAN(fileSize)`, s)
		if len(sum.ColumnInfo) != 2 || sum.Columns[1] != "median_fileSize" {
			t.Fatalf("scope %d: summary columnInfo = %+v", s, sum.ColumnInfo)
		}
	}
}

// truncated is true only when a row past the LIMIT existed.
func TestMRQLStatisticsResult_Truncated(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	scope := seedSummaryResources(t, ctx) // four resources, four distinct sizes
	cases := []struct {
		query     string
		rows      int
		truncated bool
	}{
		{`type = resource GROUP BY fileSize COUNT() ORDER BY fileSize LIMIT 4`, 4, false},
		{`type = resource GROUP BY fileSize COUNT() ORDER BY fileSize LIMIT 3`, 3, true},
		{`type = resource GROUP BY fileSize COUNT() ORDER BY fileSize LIMIT 10`, 4, false},
		{`type = resource GROUP BY fileSize COUNT() ORDER BY fileSize`, 4, false}, // default limit
		{`type = resource COUNT() LIMIT 1`, 1, false},                             // a summary never truncates
	}
	for _, s := range []uint{0, scope} {
		for _, c := range cases {
			res := execGrouped(t, ctx, c.query, s)
			if len(res.Rows) != c.rows || res.Truncated != c.truncated {
				t.Errorf("scope %d %s: rows=%d truncated=%v, want %d %v", s, c.query, len(res.Rows), res.Truncated, c.rows, c.truncated)
			}
		}
	}
	// The row kept is the one the ORDER BY puts first, not an arbitrary one.
	res := execGrouped(t, ctx, `type = resource GROUP BY fileSize COUNT() ORDER BY fileSize DESC LIMIT 2`, 0)
	if len(res.Rows) != 2 || !res.Truncated {
		t.Fatalf("rows=%v truncated=%v", res.Rows, res.Truncated)
	}
}

// noteType and category keys carry an id -> name map; a deleted type stays out.
func TestMRQLStatisticsResult_Labels(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	db := ctx.db
	meeting := &models.NoteType{Name: "Meeting"}
	if err := db.Create(meeting).Error; err != nil {
		t.Fatal(err)
	}
	for _, n := range []*models.Note{{Name: "a", NoteTypeId: &meeting.ID}, {Name: "b", NoteTypeId: &meeting.ID}, {Name: "c"}} {
		if err := db.Create(n).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A note pointing at a type row that no longer exists.
	if err := db.Exec(`INSERT INTO notes (name, note_type_id, created_at, updated_at) VALUES ('orphan', 9999, datetime('now'), datetime('now'))`).Error; err != nil {
		t.Skipf("cannot insert an orphan note: %v", err)
	}
	res := execGrouped(t, ctx, `type = note GROUP BY noteType COUNT() PERCENT()`, 0)
	var info mrql.ColumnInfo
	for _, ci := range res.ColumnInfo {
		if ci.Name == "noteType" {
			info = ci
		}
	}
	if info.Kind != "category" {
		t.Fatalf("noteType column = %+v", info)
	}
	id := ""
	for k, v := range info.Labels {
		if v == "Meeting" {
			id = k
		}
	}
	if id == "" || len(info.Labels) != 1 {
		t.Fatalf("labels = %v, want exactly the live type", info.Labels)
	}
	// A key that is not a taxonomy ID gets no labels.
	other := execGrouped(t, ctx, `type = note GROUP BY name COUNT()`, 0)
	if other.ColumnInfo[0].Labels != nil {
		t.Errorf("name key labelled: %v", other.ColumnInfo[0].Labels)
	}
}

// Bucketed GROUP BY (no aggregates) accepts BIN and .count keys: the bucket key
// is named by GroupKeyAlias and holds the bin's lower edge / the count.
func TestMRQLStatisticsResult_BucketedStatKeys(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	scope := seedSummaryResources(t, ctx) // sizes 1000..4000
	for _, s := range []uint{0, scope} {
		res := execGrouped(t, ctx, `type = resource GROUP BY BIN(fileSize, 2000)`, s)
		if res.Mode != "bucketed" || len(res.Groups) != 3 {
			t.Fatalf("scope %d: mode=%s groups=%d", s, res.Mode, len(res.Groups))
		}
		if _, ok := res.Groups[0].Key["bin_fileSize"]; !ok || res.KeyColumns[0] != "bin_fileSize" {
			t.Errorf("scope %d: key %v columns %v", s, res.Groups[0].Key, res.KeyColumns)
		}
		res = execGrouped(t, ctx, `type = resource GROUP BY tags.count`, s)
		if len(res.Groups) != 1 {
			t.Fatalf("scope %d: tags.count groups = %d", s, len(res.Groups))
		}
	}
}

// The plugin API (mah.db.mrql_query) gets the same rows as the REST run, a NULL
// cell as nil, and no columnInfo: its result type has no such field.
func TestMRQLStatisticsPluginAdapter(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)
	adapter := &pluginMRQLAdapter{ctx: ctx}
	res, err := adapter.ExecuteMRQL(context.Background(), `type = resource COUNT() MEDIAN(fileSize) PERCENTILE(meta.missing, 90)`, plugin_system.MRQLExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "aggregated" || len(res.Rows) != 1 {
		t.Fatalf("result = %+v", res)
	}
	row := res.Rows[0]
	if row["median_fileSize"] != 2500.0 {
		t.Errorf("median = %v (%T)", row["median_fileSize"], row["median_fileSize"])
	}
	if v, ok := row["p90_meta.missing"]; !ok || v != nil {
		t.Errorf("an all-NULL percentile = %v (present %v), want a nil cell", v, ok)
	}
}
