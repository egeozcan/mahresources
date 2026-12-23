package shortcodes

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"

	"mahresources/mrql"
)

// MaxPagerOffset is the furthest row [mrql pager="true"] starts a page at: the
// largest OFFSET an interactive query may use.
const MaxPagerOffset = 10_000

const (
	pagerValueProblem  = `[mrql] pager= cannot be combined with value=, which renders a single value`
	pagerReloadProblem = "[mrql] pager= cannot be used inside a [reload] button face"
)

// CheckPagedQuery refuses a query pages make no sense for. The executor applies
// it to the query it resolved (a saved one included) and lint to query=.
func CheckPagedQuery(q *mrql.Query) error {
	if q.GroupBy != nil {
		return mistakef("[mrql] pager= needs a list of entities; it cannot page GROUP BY or aggregates")
	}
	for _, ob := range q.OrderBy {
		if ob.Random {
			return mistakef("[mrql] pager= cannot page ORDER BY RANDOM(): every page would be a new shuffle")
		}
	}
	return nil
}

// mrqlPage is the page one [mrql pager="true"] shows.
type mrqlPage struct {
	number int // 1-based
	limit  int
}

func (p mrqlPage) offset() int { return (p.number - 1) * p.limit }

// lastPageNumber is the last page a reader can reach: the one holding the last
// match, or the last one MaxPagerOffset allows.
func (p mrqlPage) lastPageNumber(total int64) int {
	last := max(1, (total+int64(p.limit)-1)/int64(p.limit))
	return int(min(last, int64(MaxPagerOffset/p.limit)+1))
}

// runPagedQuery fetches one page and the total. A page past the end, which a
// button reaches when results disappeared since it was drawn, becomes the last
// page.
func runPagedQuery(reqCtx context.Context, executor QueryExecutor, query string, opts QueryOptions, page mrqlPage, ctx MetaShortcodeContext) (*QueryResult, mrqlPage, error) {
	page.number = min(page.number, MaxPagerOffset/page.limit+1)
	opts.Paged, opts.WantTotal = true, true
	for {
		opts.Offset = page.offset()
		result, err := runTemplateQuery(reqCtx, executor, query, opts, ctx)
		if err != nil || result == nil || result.Total == nil || len(result.Items) > 0 {
			return result, page, err
		}
		last := page.lastPageNumber(*result.Total)
		if last >= page.number {
			return result, page, nil
		}
		page.number = last
	}
}

// pagerRange is "Showing 21-40 of 143".
func pagerRange(page mrqlPage, shown int, total int64) string {
	if shown == 0 {
		return "No results"
	}
	of := " of " + strconv.FormatInt(total, 10)
	first := page.offset() + 1
	if shown == 1 {
		return "Showing " + strconv.Itoa(first) + of
	}
	return fmt.Sprintf("Showing %d-%d%s", first, first+shown-1, of)
}

// renderMRQLPager puts the page bar under body, the rendered results. Where the
// deferred endpoint can render the block again, that is a <mrql-pager> host
// with Previous and Next buttons, each holding this shortcode sealed with its
// page (as [calendar] does with its month). The host is there even with a
// single page, because it is what a swap looks for in the response. Elsewhere,
// or without JavaScript, the reader is told how many there are and given the
// full list.
func renderMRQLPager(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, result *QueryResult, page mrqlPage, body string) string {
	if result == nil || result.Total == nil {
		return body
	}
	shown, total := len(result.Items), *result.Total
	status := pagerRange(page, shown, total)

	viewAll := ""
	if u := viewAllURL(result); u != "" && sc.Attrs["link-all"] != "true" && !withinTooltip(reqCtx) {
		viewAll = `<a class="mrql-pager-all" href="` + html.EscapeString(u) + `">View all</a>`
	}

	seal := pagerSealer(reqCtx, sc, ctx)
	if seal == nil {
		if int64(shown) >= total {
			return body
		}
		if page.number == 1 {
			status = fmt.Sprintf("Showing %d of %d", shown, total)
		}
		return body + `<p class="mrql-pager-static">` + strings.TrimSpace(status+" "+viewAll) + `</p>`
	}

	var attrs, prev, next, note string
	last := page.lastPageNumber(total)
	if page.number > 1 && shown > 0 {
		attrs += ` data-prev-token="` + html.EscapeString(seal(page.number-1)) + `"`
		prev = `<button type="button" class="mrql-pager-button" data-mrql-page="prev">Previous<span class="sr-only"> page</span></button>`
	}
	if page.number < last {
		attrs += ` data-next-token="` + html.EscapeString(seal(page.number+1)) + `"`
		next = `<button type="button" class="mrql-pager-button" data-mrql-page="next">Next<span class="sr-only"> page</span></button>`
	} else if int64(page.offset()+shown) < total {
		// The last page an offset can reach, with more behind it.
		note = " " + viewAll
	}
	bar := ""
	if prev != "" || next != "" {
		bar = `<nav class="mrql-pager-bar" aria-label="Result pages">` + prev + `<span class="mrql-pager-range">` + status + note + `</span>` + next + `</nav>`
		if viewAll != "" && note == "" {
			bar += `<noscript>` + viewAll + `</noscript>`
		}
	}
	return `<mrql-pager class="mrql-pager" data-status="` + status + `"` + attrs + `>` + body + bar + `</mrql-pager>`
}

// pagerSealer returns the function that seals this shortcode with another
// page=, or nil where the deferred endpoint cannot render it again: no refresh
// signer (previews, the MRQL render API), a list header, a hover card, or an
// attribute the shortcode syntax cannot write back.
func pagerSealer(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext) func(page int) string {
	signer := refreshSignerFrom(reqCtx)
	if signer == nil || !isDeferrableEntity(ctx) || withinTooltip(reqCtx) {
		return nil
	}
	if _, ok := serializeOpener("mrql", sc.Attrs, "page", "1"); !ok {
		return nil
	}
	return func(page int) string {
		body, _ := serializeOpener("mrql", sc.Attrs, "page", strconv.Itoa(page))
		if sc.IsBlock {
			body += sc.InnerContent + "[/mrql]"
		}
		return signer(ctx.EntityType, ctx.EntityID, body, ctx.UntrustedSource)
	}
}

// serializeOpener writes [name …] back out with one attribute set, the author's
// others kept, in sorted key order. A value holding both quote characters is
// written unquoted when the parser can read it back that way; otherwise ok is
// false.
func serializeOpener(name string, attrs map[string]string, setKey, setValue string) (string, bool) {
	merged := make(map[string]string, len(attrs)+1)
	for k, v := range attrs {
		merged[k] = v
	}
	merged[setKey] = setValue
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("[" + name)
	for _, k := range keys {
		v := merged[k]
		quote := `"`
		if strings.Contains(v, `"`) {
			quote = "'"
			if strings.Contains(v, "'") {
				// Both quotes: only an unquoted value can hold it, which the
				// parser reads up to whitespace or "]".
				if v == "" || strings.ContainsAny(v, " \t\r\n]") || v[0] == '"' || v[0] == '\'' {
					return "", false
				}
				quote = ""
			}
		}
		// The deferred render unescapes the attributes again, so "&" is
		// written as "&amp;" for the value to survive the round trip.
		b.WriteString(" " + k + "=" + quote + strings.ReplaceAll(v, "&", "&amp;") + quote)
	}
	b.WriteString("]")
	return b.String(), true
}

// lintMRQLPager checks an [mrql] opener's pager= and page=. text is the query
// it runs, "" when unknown.
func lintMRQLPager(attrs map[string]string, text string, inReload bool, add func(severity, msg string)) {
	if value := attrs["pager"]; value != "true" {
		if value != "" && value != "false" {
			add(SeverityWarning, fmt.Sprintf(`[mrql] pager="%s" does nothing; write pager="true"`, value))
		}
		if _, set := attrs["page"]; set {
			add(SeverityWarning, `[mrql] page= works only with pager="true"`)
		}
		return
	}
	if attrs["value"] != "" {
		add(SeverityError, pagerValueProblem)
		return
	}
	if inReload {
		add(SeverityError, pagerReloadProblem)
		return
	}
	q, err := mrql.Parse(text)
	if err != nil {
		return // the query check reports it
	}
	if err := CheckPagedQuery(q); err != nil {
		add(SeverityError, err.Error())
	} else if q.Offset > 0 {
		add(SeverityWarning, fmt.Sprintf("OFFSET %d is ignored here: page 1 starts at the first match", q.Offset))
	}
}
