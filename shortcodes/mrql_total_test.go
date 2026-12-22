package shortcodes

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func int64p(n int64) *int64 { return &n }

func TestMRQLTotalCountsEveryMatch(t *testing.T) {
	list := &QueryResult{Mode: "flat", Items: []QueryResultItem{{EntityType: "note", EntityID: 1}}, Total: int64p(1430)}
	for markup, want := range map[string]string{
		`[mrql query='type = note' value="total"]`:                                                                       "1430",
		`[mrql query='type = note' value="total" limit="5" format="plural" one="file"]`:                                  "1,430 files",
		`[mrql saved="s" value="total"]`:                                                                                 "1430",
		`[conditional mrql='type = note' aggregate="total" gt="20"]many[else]few[/conditional]`:                          "many",
		`[conditional mrql='type = note' aggregate="total" gt="1430"]many[else]few[/conditional]`:                        "few",
		`[conditional path="x" empty="true" mrql2='type = note' aggregate2="total" eq2="1430"]yes[else]no[/conditional]`: "yes",
	} {
		exec := &fakeUsingExecutor{result: list}
		assert.Equal(t, want, Process(context.Background(), markup, noteCtx(), nil, exec.exec), markup)
		require.Len(t, exec.calls, 1, markup)
		// One row and the count, never a page nobody reads.
		assert.True(t, exec.calls[0].opts.WantTotal, markup)
		assert.Equal(t, 1, exec.calls[0].opts.Limit, markup)
	}

	exec := &fakeUsingExecutor{result: &QueryResult{Mode: "flat", Total: int64p(0)}}
	assert.Equal(t, "0", Process(context.Background(), `[mrql query='type = note' value="total"]`, noteCtx(), nil, exec.exec))

	// value="count" is unchanged.
	exec = &fakeUsingExecutor{result: list}
	assert.Equal(t, "1", Process(context.Background(), `[mrql query='type = note' value="count"]`, noteCtx(), nil, exec.exec))
	assert.False(t, exec.calls[0].opts.WantTotal)
	assert.Equal(t, 20, exec.calls[0].opts.Limit)
}

func TestMRQLTotalOnGroupedQueries(t *testing.T) {
	render := func(markup string, result *QueryResult) string {
		return strings.NewReplacer("&#34;", `"`, "&#39;", "'").Replace(Process(context.Background(), markup, noteCtx(), nil, (&fakeUsingExecutor{result: result}).exec))
	}
	total := &QueryResult{Mode: "aggregated", Columns: []string{"name", "total"}, Rows: []map[string]any{{"name": "a", "total": 7.0}}}
	other := &QueryResult{Mode: "aggregated", Columns: []string{"name", "count"}, Rows: []map[string]any{{"name": "a", "count": 7.0}}}
	buckets := &QueryResult{Mode: "bucketed", Groups: []QueryResultGroup{{}}}
	const inline, cond = `[mrql query='q' value="total"]`, `[conditional mrql='q' aggregate="total" gt="6"]yes[else]no[/conditional]`

	assert.Equal(t, "7", render(inline, total))
	assert.Equal(t, "yes", render(cond, total))
	// HAVING can leave no row at all.
	assert.Equal(t, "", render(inline, &QueryResult{Mode: "aggregated", Columns: []string{"name", "total"}}))
	for _, markup := range []string{inline, cond} {
		out := render(markup, other)
		assert.Contains(t, out, `class="shortcode-error`)
		assert.Contains(t, out, "no column named total; use one of: name, count")
		assert.NotContains(t, out, "no</")
		out = render(markup, buckets)
		assert.Contains(t, out, `class="shortcode-error`)
		assert.Contains(t, out, `total needs a list of entities; use value="count" for the number of groups`)
	}
}

func TestLintMRQLCounts(t *testing.T) {
	saved := map[string]string{"recent": "type = note ORDER BY created DESC LIMIT 5", "all": "type = note"}
	lint := func(markup string) []string {
		var out []string
		for _, i := range Lint(markup, LintOptions{
			Known:        KnownFromBuiltins(),
			ValidateMRQL: func(string, MRQLCheckOptions) error { return nil },
			SavedQuery:   func(name string) (string, bool) { q, ok := saved[name]; return q, ok },
		}) {
			out = append(out, i.Severity+": "+i.Message)
		}
		return out
	}
	const countHint = `info: value="count" counts the returned rows, at most 20; write value="total" to count every match`
	for _, c := range []struct {
		markup string
		want   []string
	}{
		{`[mrql query='type = note' value="count"]`, []string{countHint}},
		{`[mrql query='type = note' value="total"]`, nil},
		{`[mrql query='type = note GROUP BY name' value="count"]`, nil},
		{`[mrql query='type = note LIMIT 5' value="total"]`, []string{"warning: LIMIT 5 is ignored here: total counts every match"}},
		{`[mrql query='type = note GROUP BY name' value="total"]`, []string{`error: total needs a list of entities; use value="count" for the number of groups`}},
		{`[mrql query='type = note GROUP BY name COUNT()' value="total"]`, []string{"error: no column named total; use one of: name, count"}},
		{`[mrql query='type = note GROUP BY name COUNT() AS total' value="total"]`, nil},

		{`[mrql query='type = note LIMIT 5']`, []string{`warning: LIMIT 5 is ignored here; write limit="5"`}},
		{`[mrql query='type = note LIMIT 5']x[/mrql]`, []string{`warning: LIMIT 5 is ignored here; write limit="5"`}},
		{`[mrql query='type = note LIMIT 5' limit="5"]`, nil},
		{`[mrql query='type = note LIMIT 5' limit="9"]`, nil},
		{`[mrql query='type = note LIMIT 20']`, nil},
		{`[mrql query='type = note']`, nil},
		{`[mrql saved="recent"]`, []string{`warning: LIMIT 5 is ignored here; write limit="5"`}},
		{`[mrql saved="recent" limit="5"]`, nil},
		{`[mrql saved="all"]`, nil},
		{`[mrql saved="gone"]`, nil},
		{`[mrql query='type = note GROUP BY name COUNT() LIMIT 5']`, []string{`warning: LIMIT 5 is ignored here; write limit="5"`}},
		{`[mrql query='type = note GROUP BY name COUNT() ORDER BY count LIMIT 1' value="name"]`, nil},
		{`[mrql query='type = note COUNT() AS n LIMIT 1' value="n"]`, nil},
		{`[using query='type = note ORDER BY id LIMIT 1']x[/using]`, nil},

		{`[conditional mrql='type = note' gt="19"]x[/conditional]`, nil},
		{`[conditional mrql='type = note' gt="20"]x[/conditional]`, []string{`warning: at most 20 rows are counted, so gt="20" is never true; add aggregate="total"`}},
		{`[conditional mrql='type = note' gte="20"]x[/conditional]`, nil},
		{`[conditional mrql='type = note' gte="21"]x[/conditional]`, []string{`warning: at most 20 rows are counted, so gte="21" is never true; add aggregate="total"`}},
		{`[conditional mrql='type = note' eq="21"]x[/conditional]`, []string{`warning: at most 20 rows are counted, so eq="21" is never true; add aggregate="total"`}},
		{`[conditional mrql='type = note' lt="50"]x[/conditional]`, nil},
		{`[conditional mrql='type = note' gt="20" limit="21"]x[/conditional]`, nil},
		{`[conditional mrql='type = note' gt="5" limit="5"]x[/conditional]`, []string{`warning: at most 5 rows are counted, so gt="5" is never true; add aggregate="total"`}},
		{`[conditional mrql='type = note' gt="20" aggregate="total"]x[/conditional]`, nil},
		{`[conditional mrql='type = note GROUP BY name COUNT()' gt="20" aggregate="count"]x[/conditional]`, nil},
		{`[conditional mrql='type = note GROUP BY name COUNT()' gt="20" aggregate="total"]x[/conditional]`, []string{"error: no column named total; use one of: name, count"}},
		{`[conditional path="a" eq="1" mrql2='type = note LIMIT 5' gt2="30"]x[/conditional]`, []string{
			`warning: LIMIT 5 is ignored here; write limit2="5"`, `warning: at most 20 rows are counted, so gt2="30" is never true; add aggregate2="total"`}},
		{`[conditional path="a" eq="1"]x[elseif mrql='type = note' gt="30"]y[/conditional]`, []string{`warning: at most 20 rows are counted, so gt="30" is never true; add aggregate="total"`}},
	} {
		assert.Equal(t, c.want, lint(c.markup), c.markup)
	}
}
