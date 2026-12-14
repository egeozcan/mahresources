package application_context

import (
	"context"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/mrql"
	"mahresources/plugin_system"
	"mahresources/shortcodes"
)

// A summary is aggregates with no GROUP BY key: a GroupByClause with no Fields.
// Every consumer that reads GroupBy (internal/arch/mrql_group_by_consumers_test.go
// lists them) must treat it as an aggregated query with exactly one row. This is
// the consumer table for the Go consumers in application_context; the API,
// shortcode and calendar/pivot rows live beside their packages.

func seedSummaryResources(t *testing.T, ctx *MahresourcesContext) (groupID uint) {
	t.Helper()
	db := ctx.db
	if err := db.Create(&models.ResourceCategory{ID: 1, Name: "default"}).Error; err != nil {
		t.Fatal(err)
	}
	group := &models.Group{Name: "scope-root"}
	if err := db.Create(group).Error; err != nil {
		t.Fatal(err)
	}
	sizes := []int64{1000, 2000, 3000, 4000}
	for i, size := range sizes {
		r := &models.Resource{Name: "r" + string(rune('a'+i)), ResourceCategoryId: 1, FileSize: size, ContentType: "image/png", OwnerId: &group.ID}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	return group.ID
}

func parseSummary(t *testing.T, src string) *mrql.Query {
	t.Helper()
	q, err := mrql.Parse(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	if err := mrql.Validate(q); err != nil {
		t.Fatalf("validate %q: %v", src, err)
	}
	q.EntityType = mrql.EntityResource
	return q
}

func TestSummaryConsumers_RunPath(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)

	// No LIMIT in the text: one row, and the server never injects its default.
	q := parseSummary(t, `type = resource COUNT() SUM(fileSize)`)
	res, err := ctx.ExecuteMRQLGrouped(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "aggregated" || len(res.Rows) != 1 {
		t.Fatalf("mode=%s rows=%d, want aggregated with 1 row", res.Mode, len(res.Rows))
	}
	if res.DefaultLimitApplied || res.AppliedLimit != 0 {
		t.Errorf("summary got default limit applied=%v applied_limit=%d", res.DefaultLimitApplied, res.AppliedLimit)
	}
	if got := strings.Join(res.Columns, ","); got != "count,sum_fileSize" {
		t.Errorf("columns = %s", got)
	}

	// Control: a grouped query still gets the default.
	g := parseSummary(t, `type = resource GROUP BY contentType COUNT()`)
	gr, err := ctx.ExecuteMRQLGrouped(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if !gr.DefaultLimitApplied || gr.AppliedLimit == 0 {
		t.Errorf("grouped query must still get the default limit: applied=%v limit=%d", gr.DefaultLimitApplied, gr.AppliedLimit)
	}
}

// Request pagination (?page=2&limit=1 writes Query.Limit/Offset) is ignored by a
// summary; only LIMIT/OFFSET written in its text count.
func TestSummaryConsumers_RequestPaginationIsIgnored(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)

	q := parseSummary(t, `type = resource COUNT()`)
	q.Limit, q.Offset = 1, 1 // what applyGroupedPagination writes for ?page=2&limit=1
	res, err := ctx.ExecuteMRQLGrouped(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("a summary must return its row on page 2, got %d rows", len(res.Rows))
	}

	// LIMIT 0 in the text returns no row; OFFSET 1 in the text skips it.
	for _, src := range []string{`type = resource COUNT() LIMIT 0`, `type = resource COUNT() OFFSET 1`} {
		res, err := ctx.ExecuteMRQLGrouped(context.Background(), parseSummary(t, src))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Rows) != 0 {
			t.Errorf("%s returned %d rows, want 0", src, len(res.Rows))
		}
	}
	res, err = ctx.ExecuteMRQLGrouped(context.Background(), parseSummary(t, `type = resource COUNT() LIMIT 1 OFFSET 0`))
	if err != nil || len(res.Rows) != 1 || res.AppliedLimit != 1 || res.DefaultLimitApplied {
		t.Errorf("LIMIT 1 OFFSET 0: rows=%v applied=%v default=%v err=%v", len(res.Rows), res.AppliedLimit, res.DefaultLimitApplied, err)
	}
}

func TestSummaryConsumers_HavingKeepsOrDropsTheRow(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)
	for src, want := range map[string]int{
		`type = resource COUNT() HAVING COUNT() >= 3`:  1,
		`type = resource COUNT() HAVING COUNT() >= 30`: 0,
	} {
		res, err := ctx.ExecuteMRQLGrouped(context.Background(), parseSummary(t, src))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Rows) != want {
			t.Errorf("%s rows = %d, want %d", src, len(res.Rows), want)
		}
	}
}

func TestSummaryConsumers_ScopedRunPath(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	groupID := seedSummaryResources(t, ctx)
	res, err := ctx.ExecuteMRQLGroupedWithScope(context.Background(), parseSummary(t, `type = resource COUNT()`), groupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.DefaultLimitApplied {
		t.Fatalf("scoped summary rows=%d default=%v", len(res.Rows), res.DefaultLimitApplied)
	}
	q := parseSummary(t, `type = resource COUNT()`)
	q.Limit, q.Offset = 1, 1
	res, err = ctx.ExecuteMRQLGroupedWithScope(context.Background(), q, groupID)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("scoped summary on page 2: rows=%v err=%v", res, err)
	}
}

func TestSummaryConsumers_Explain(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)

	res, err := ctx.ExplainMRQL(context.Background(), parseSummary(t, `type = resource COUNT() SUM(fileSize)`))
	if err != nil {
		t.Fatal(err)
	}
	if res.DefaultLimitApplied || len(res.Statements) != 1 {
		t.Fatalf("default=%v statements=%d", res.DefaultLimitApplied, len(res.Statements))
	}
	sql := strings.ToUpper(res.Statements[0].SQL)
	if strings.Contains(sql, "LIMIT") || strings.Contains(sql, "GROUP BY") {
		t.Errorf("a summary without LIMIT must not have LIMIT or GROUP BY: %s", res.Statements[0].SQL)
	}

	q := parseSummary(t, `type = resource COUNT() LIMIT 0`)
	q.Limit = 5 // request pagination must not leak into the SQL
	res, err = ctx.ExplainMRQL(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if sql := strings.ToUpper(res.Statements[0].SQL); !strings.Contains(sql, "LIMIT 0") && !strings.Contains(sql, "LIMIT ?") {
		t.Errorf("EXPLAIN SQL of a summary with LIMIT 0 lost its LIMIT: %s", res.Statements[0].SQL)
	}
}

func TestSummaryConsumers_MassEditRejectsSummaries(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)
	spec := massEditSpec{entity: "resource"}
	_, _, err := ctx.resolveMassEditMRQL(spec, &query_models.MassEditQuery{MRQLQuery: `type = resource COUNT()`, DryRun: true})
	if err == nil || !strings.Contains(err.Error(), "aggregate rows cannot be mass edited") {
		t.Fatalf("mass edit of a summary: %v", err)
	}
}

func TestSummaryConsumers_TemplateCheckTreatsSummaryAsAggregated(t *testing.T) {
	env := MRQLStaticEnv{}
	if err := CheckTemplateMRQL(`type = resource COUNT() SUM(fileSize)`, shortcodes.MRQLCheckOptions{}, env); err != nil {
		t.Errorf("summary template check: %v", err)
	}
	// A summary needs an explicit type: the same verdict a render would give.
	err := CheckTemplateMRQL(`COUNT()`, shortcodes.MRQLCheckOptions{}, env)
	if err == nil || !strings.Contains(err.Error(), "a summary needs an explicit entity type") {
		t.Errorf("untyped summary: %v", err)
	}
}

func TestSummaryConsumers_PluginAdapter(t *testing.T) {
	ctx, _ := setupMRQLRenderDataTest(t)
	seedSummaryResources(t, ctx)
	adapter := &pluginMRQLAdapter{ctx: ctx}
	res, err := adapter.ExecuteMRQL(context.Background(), `type = resource COUNT() SUM(fileSize)`, plugin_system.MRQLExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("plugin summary rows = %d, want 1", len(res.Rows))
	}
	row := res.Rows[0]
	if _, ok := row["count"]; !ok {
		t.Errorf("plugin summary row lacks count: %v", row)
	}
	if _, ok := row["sum_fileSize"]; !ok {
		t.Errorf("plugin summary row lacks sum_fileSize: %v", row)
	}
}

func TestSummaryConsumers_StatisticsAggregatesAreRejectedUntilExecutionLands(t *testing.T) {
	// The language accepts MEDIAN, BIN and friends; their SQL arrives with the
	// execution milestone. Until then the translator says so instead of
	// emitting SQL for a name it does not know.
	ctx, _ := setupMRQLRenderDataTest(t)
	for _, src := range []string{
		`type = resource MEDIAN(fileSize)`,
		`type = resource GROUP BY BIN(fileSize, 5mb) COUNT()`,
		`type = resource GROUP BY tags.count COUNT()`,
		`type = resource COUNT_IF(tags IS EMPTY)`,
		`type = resource GROUP BY contentType COUNT() HAVING MEDIAN(fileSize) > 1`,
		`type = resource AVG(tags.count)`,
	} {
		_, err := ctx.ExecuteMRQLGrouped(context.Background(), parseSummary(t, src))
		if err == nil || !strings.Contains(err.Error(), "cannot be executed yet") {
			t.Errorf("%s: err = %v", src, err)
		}
	}
}
