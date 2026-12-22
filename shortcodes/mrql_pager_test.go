package shortcodes

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pagedExecutor serves rows 1..n, honouring Limit and Offset.
type pagedExecutor struct {
	n     int
	query string // EffectiveQuery
	calls []usingCall
}

func (p *pagedExecutor) exec(_ context.Context, query string, opts QueryOptions) (*QueryResult, error) {
	p.calls = append(p.calls, usingCall{query, opts})
	r := &QueryResult{EntityType: "note", Mode: "flat", EffectiveQuery: p.query, Total: int64p(int64(p.n))}
	for i := opts.Offset + 1; i <= p.n && len(r.Items) < opts.Limit; i++ {
		r.Items = append(r.Items, QueryResultItem{EntityType: "note", EntityID: uint(i), Entity: &usingEntity{ID: uint(i), Name: fmt.Sprintf("n%d", i)}})
	}
	return r, nil
}

// sealingContext seals a body as the body itself, so tests can read it.
func sealingContext() context.Context {
	return WithRefreshSigner(context.Background(), func(entityType string, entityID uint, body string, _ bool) string {
		return fmt.Sprintf("%s:%d:%s", entityType, entityID, body)
	})
}

var (
	pagerPrev  = regexp.MustCompile(`<mrql-pager[^>]* data-prev-token="note:3:([^"]*)"`)
	pagerNext  = regexp.MustCompile(`<mrql-pager[^>]* data-next-token="note:3:([^"]*)"`)
	pagerNames = regexp.MustCompile(`<i>(n\d+)</i>`)
)

func pageToken(t *testing.T, re *regexp.Regexp, out string) string {
	t.Helper()
	m := re.FindStringSubmatch(out)
	require.NotNil(t, m, out)
	return strings.NewReplacer("&#34;", `"`, "&#39;", "'", "&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(m[1])
}

func pagerRows(out string) string {
	var names []string
	for _, m := range pagerNames.FindAllStringSubmatch(out, -1) {
		names = append(names, m[1])
	}
	return strings.Join(names, " ")
}

// Following the sealed tokens walks the pages, forward and back, with the
// author's layout and attributes kept.
func TestMRQLPagerWalksPages(t *testing.T) {
	exec := &pagedExecutor{n: 5, query: "type = note"}
	render := func(markup string) string { return Process(sealingContext(), markup, noteCtx(), nil, exec.exec) }
	markup := `[mrql query='type = note AND name != "a ] &amp;lt; b" LIMIT 4' limit="2" pager="true"][header]<ul>[/header]<li><i>[property path="Name"]</i></li>[footer]</ul>[/footer][else]none[/mrql]`

	first := render(markup)
	assert.Equal(t, "n1 n2", pagerRows(first))
	assert.Contains(t, first, `data-status="Showing 1-2 of 5"`)
	assert.Contains(t, first, `</ul></div><nav class="mrql-pager-bar" aria-label="Result pages">`)
	assert.Contains(t, first, `<span class="mrql-pager-range">Showing 1-2 of 5</span>`)
	assert.NotContains(t, first, `data-mrql-page="prev"`)
	assert.NotContains(t, first, "data-prev-token")
	assert.Contains(t, first, `<button type="button" class="mrql-pager-button" data-mrql-page="next">Next<span class="sr-only"> page</span></button>`)
	assert.Contains(t, first, `<noscript><a class="mrql-pager-all" href="/mrql?q=type+%3D+note">View all</a></noscript>`)

	second := render(pageToken(t, pagerNext, first))
	assert.Equal(t, "n3 n4", pagerRows(second))
	assert.Contains(t, second, "Showing 3-4 of 5")
	third := render(pageToken(t, pagerNext, second))
	assert.Equal(t, "n5", pagerRows(third))
	assert.Contains(t, third, "Showing 5 of 5")
	assert.NotContains(t, third, "data-next-token")
	assert.NotContains(t, third, `data-mrql-page="next"`)
	back := render(pageToken(t, pagerPrev, third))
	assert.Equal(t, second, back)

	require.Len(t, exec.calls, 4)
	for i, offset := range []int{0, 2, 4, 2} {
		call := exec.calls[i]
		assert.Equal(t, `type = note AND name != "a ] &lt; b" LIMIT 4`, call.query, "the query survives being sealed")
		assert.Equal(t, QueryOptions{Limit: 2, Offset: offset, Paged: true, WantTotal: true, Buckets: 5, ScopeGroupID: 7}, call.opts)
	}
}

func TestMRQLPagerBounds(t *testing.T) {
	render := func(n int, attrs string) (string, *pagedExecutor) {
		exec := &pagedExecutor{n: n}
		return Process(sealingContext(), `[mrql query='type = note' pager="true" `+attrs+`]<i>[property path="Name"]</i>[else]none[/mrql]`, noteCtx(), nil, exec.exec), exec
	}
	// One page: the host a swap looks for, and no bar.
	out, _ := render(20, "")
	assert.Contains(t, out, `<mrql-pager class="mrql-pager" data-status="Showing 1-20 of 20"><div`)
	assert.NotContains(t, out, "<nav")
	assert.NotContains(t, out, "<noscript")
	out, _ = render(21, "")
	assert.Contains(t, out, "Showing 1-20 of 21")

	// Past the end: the last page. The results may all be gone.
	out, exec := render(5, `limit="2" page="9"`)
	assert.Equal(t, "n5", pagerRows(out))
	assert.Contains(t, out, "Showing 5 of 5")
	assert.Len(t, exec.calls, 2)
	out, _ = render(0, `limit="2" page="9"`)
	assert.Contains(t, out, `data-status="No results"`)
	assert.Contains(t, out, "none")
	assert.NotContains(t, out, "<nav")

	// Not a page number: the first page.
	for _, page := range []string{"0", "-1", "x", ""} {
		out, _ = render(5, `limit="2" page="`+page+`"`)
		assert.Equal(t, "n1 n2", pagerRows(out), page)
	}

	// No page starts past the largest OFFSET a query may use.
	out, exec = render(50_000, `limit="50" page="99999999999"`)
	assert.Equal(t, MaxPagerOffset, exec.calls[0].opts.Offset)
	assert.Contains(t, out, "Showing 10001-10050 of 50000")
	assert.NotContains(t, out, "data-next-token")
	assert.Contains(t, out, `data-mrql-page="prev"`)
}

func TestMRQLPagerWhereItCannotRenderAgain(t *testing.T) {
	markup := `[mrql query='type = note' pager="true" limit="2"]<i>[property path="Name"]</i>[/mrql]`
	header := noteCtx()
	header.EntityType = "category"
	for name, c := range map[string]struct {
		reqCtx context.Context
		ctx    MetaShortcodeContext
		want   string
	}{
		"no signer":   {context.Background(), noteCtx(), `<p class="mrql-pager-static">Showing 2 of 5 <a class="mrql-pager-all" href="/mrql?q=type+%3D+note">View all</a></p>`},
		"list header": {sealingContext(), header, `<p class="mrql-pager-static">Showing 2 of 5 <a class="mrql-pager-all" href="/mrql?q=type+%3D+note">View all</a></p>`},
		"hover card":  {WithinTooltip(sealingContext()), noteCtx(), `<p class="mrql-pager-static">Showing 2 of 5</p>`},
	} {
		out := Process(c.reqCtx, markup, c.ctx, nil, (&pagedExecutor{n: 5, query: "type = note"}).exec)
		assert.True(t, strings.HasSuffix(out, "</div>"+c.want), "%s: %s", name, out)
		assert.NotContains(t, out, "<button", name)
		assert.NotContains(t, out, "<mrql-pager", name)
		out = Process(c.reqCtx, markup, c.ctx, nil, (&pagedExecutor{n: 2, query: "type = note"}).exec)
		assert.NotContains(t, out, "Showing", name)
	}
	// link-all already has the link.
	out := Process(context.Background(), strings.Replace(markup, "pager", `link-all="true" pager`, 1), noteCtx(), nil, (&pagedExecutor{n: 5, query: "type = note"}).exec)
	assert.Equal(t, 1, strings.Count(out, "/mrql?q="))
	assert.Contains(t, out, `<p class="mrql-pager-static">Showing 2 of 5</p>`)
}

func TestMRQLPagerMistakes(t *testing.T) {
	for markup, want := range map[string]string{
		`[mrql query='type = note' pager="true" value="count"]`:           pagerValueProblem,
		`[mrql query='type = note GROUP BY name' pager="true"]`:           "[mrql] pager= needs a list of entities; it cannot page GROUP BY or aggregates",
		`[mrql query='type = note COUNT()' pager="true"]`:                 "[mrql] pager= needs a list of entities; it cannot page GROUP BY or aggregates",
		`[mrql query='type = note ORDER BY RANDOM()' pager="true"]`:       "[mrql] pager= cannot page ORDER BY RANDOM(): every page would be a new shuffle",
		`[mrql query='type = note ORDER BY name, RANDOM()' pager="true"]`: "[mrql] pager= cannot page ORDER BY RANDOM(): every page would be a new shuffle",
		`[reload][mrql query='type = note' pager="true"][/reload]`:        pagerReloadProblem,
	} {
		var messages []string
		for _, i := range Lint(markup, LintOptions{Known: KnownFromBuiltins(), ValidateMRQL: func(string, MRQLCheckOptions) error { return nil }}) {
			messages = append(messages, i.Severity+": "+i.Message)
		}
		assert.Contains(t, messages, "error: "+want, markup)
	}
	for _, markup := range []string{`[mrql query='type = note' pager="true" value="count"]`, `[reload][mrql query='type = note' pager="true"][/reload]`} {
		exec := &pagedExecutor{n: 5}
		assert.Contains(t, Process(sealingContext(), markup, noteCtx(), nil, exec.exec), `class="shortcode-error`)
		assert.Empty(t, exec.calls)
	}
	// $this with no value does not hide it either.
	exec := &pagedExecutor{n: 5}
	assert.Contains(t, Process(sealingContext(), `[mrql query='type = note AND name = $this.meta.none ORDER BY RANDOM()' pager="true"]`, noteCtx(), nil, exec.exec), `class="shortcode-error`)

	lint := func(markup string) (out []string) {
		for _, i := range Lint(markup, LintOptions{Known: KnownFromBuiltins(), ValidateMRQL: func(string, MRQLCheckOptions) error { return nil }}) {
			out = append(out, i.Severity+": "+i.Message)
		}
		return out
	}
	assert.Empty(t, lint(`[mrql query='type = note' pager="true" page="2"]`))
	assert.Equal(t, []string{`warning: [mrql] page= works only with pager="true"`}, lint(`[mrql query='type = note' page="2"]`))
	assert.Equal(t, []string{"warning: OFFSET 5 is ignored here: page 1 starts at the first match"}, lint(`[mrql query='type = note OFFSET 5' pager="true"]`))
	assert.Equal(t, []string{`warning: LIMIT 5 is ignored here; write limit="5"`}, lint(`[mrql query='type = note LIMIT 5' pager="true"]`))
}

func TestPageIsPartOfTheCacheKey(t *testing.T) {
	seen := map[string]bool{}
	for _, o := range []QueryOptions{{Limit: 20}, {Limit: 20, Paged: true}, {Limit: 20, Paged: true, Offset: 20}, {Limit: 20, Paged: true, Offset: 40}} {
		seen[budgetCacheKey("q", o)] = true
	}
	assert.Len(t, seen, 4)
}

func TestLintPagerValue(t *testing.T) {
	for value, want := range map[string]int{"true": 0, "false": 0, "": 0, "TRUE": 1, "1": 1, "yes": 1} {
		got := 0
		for _, issue := range Lint(`[mrql query='type = note' pager="`+value+`"]`, LintOptions{Known: KnownFromBuiltins(), ValidateMRQL: func(string, MRQLCheckOptions) error { return nil }}) {
			if issue.Message == `[mrql] pager="`+value+`" does nothing; write pager="true"` && issue.Severity == SeverityWarning {
				got++
			}
		}
		assert.Equal(t, want, got, value)
	}
}
