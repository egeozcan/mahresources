package shortcodes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mahresources/mrql"
)

const chartSource = `[chart query="type = note GROUP BY meta.stage COUNT()"]`

func TestChartQueryAndFallback(t *testing.T) {
	ctx := WithQueryBudget(context.Background(), 1)
	calls := 0
	info := []mrql.ColumnInfo{{Name: "meta.stage", Role: "key", Kind: "text"}, {Name: "count", Role: "aggregate", Kind: "number", Label: "private filter literal"}}
	ex := BudgetedExecutor(func(_ context.Context, query string, o QueryOptions) (*QueryResult, error) {
		calls++
		if o.ScopeGroupID != 7 || o.Limit != 100 {
			t.Errorf("wrong scope or limit: %+v", o)
		}
		return &QueryResult{Mode: "aggregated", Columns: []string{"meta.stage", "count"}, ColumnInfo: info, Rows: []map[string]any{{"meta.stage": `"><img src=x>`, "count": 0}}, Truncated: true}, nil
	}, nil)
	src := strings.Replace(chartSource, "[chart", `[chart scope="parent" title="<b>Tasks</b>"`, 1)
	out := Process(ctx, src+src, MetaShortcodeContext{ParentGroupID: 7}, nil, ex)
	if calls != 1 || info[1].Label == "" {
		t.Fatalf("calls=%d, cached metadata=%+v", calls, info)
	}
	for _, part := range []string{"data-chart-result=", "&lt;b&gt;Tasks&lt;/b&gt;", "&lt;img src=x&gt;", "<details", ">0</td>", "more"} {
		if strings.Count(out, part) < 2 {
			t.Errorf("want %q twice: %s", part, out)
		}
	}
	for _, part := range []string{"<img", "<b>Tasks", "private filter literal", "type = note"} {
		if strings.Contains(out, part) {
			t.Errorf("unexpected %q in markup", part)
		}
	}
	_, err := ProcessChecked(WithRenderBudget(ctx, RenderBudget{OutputBytes: 200}), src, MetaShortcodeContext{ParentGroupID: 7}, nil, ex)
	if !errors.Is(err, ErrRenderBudgetExceeded) {
		t.Fatalf("budget: %v", err)
	}
}

func TestChartRejectsBeforeExecution(t *testing.T) {
	fail := func(context.Context, string, QueryOptions) (*QueryResult, error) {
		t.Fatal("unexpected query")
		return nil, nil
	}
	for _, q := range []string{
		"",
		"type = note",
		"type = note COUNT()",
		"type = note GROUP BY name",
		"type = note GROUP BY name, created.month COUNT()",
		"type = note GROUP BY name MAX(created)",
		"type = note GROUP BY name COUNT() COUNT()",
		"type = note GROUP BY name COUNT() LIMIT 501",
		"type = note GROUP BY name COUNT() LIMIT 0",
		"type = note GROUP BY name COUNT() OFFSET 1",
		"type = note SCOPE 3 GROUP BY name COUNT()",
		"type = note AND name = $n GROUP BY name COUNT()",
	} {
		src := `[chart query="` + q + `"]`
		if out := Process(context.Background(), src, MetaShortcodeContext{}, nil, fail); !strings.Contains(out, "mrql-error") {
			t.Errorf("%s returned %s", src, out)
		}
		if issues := Lint(src, LintOptions{Known: KnownFromBuiltins()}); len(issues) == 0 || issues[0].Severity != SeverityError {
			t.Errorf("%s: %v", src, issues)
		}
	}
	for _, src := range []string{chartSource + "[/chart]", "[reload]" + chartSource + "[/reload]", strings.Replace(chartSource, "[chart", `[chart scope="0"`, 1)} {
		if issues := Lint(src, LintOptions{Known: KnownFromBuiltins()}); len(issues) == 0 {
			t.Errorf("accepted %s", src)
		}
	}
	for _, tc := range []struct {
		ctx context.Context
		ex  QueryExecutor
	}{{WithinTooltip(context.Background()), fail}, {context.Background(), nil}} {
		if out := Process(tc.ctx, chartSource, MetaShortcodeContext{}, nil, tc.ex); out != "<!-- mr:chart unavailable in this context -->" {
			t.Error(out)
		}
	}
	Process(markReloadFace(context.Background()), chartSource, MetaShortcodeContext{}, nil, fail)
}

func TestChartEmptyAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{{nil, "No results."}, {ErrQueryUnavailable, "<!--"}, {errors.New("<oops>"), "&lt;oops&gt;"}} {
		out := Process(context.Background(), chartSource, MetaShortcodeContext{}, nil, func(context.Context, string, QueryOptions) (*QueryResult, error) {
			return &QueryResult{Mode: "aggregated"}, tc.err
		})
		if !strings.Contains(out, tc.want) || strings.Contains(out, "<svg") {
			t.Errorf("want %q in %s", tc.want, out)
		}
	}
}
