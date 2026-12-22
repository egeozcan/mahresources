package shortcodes

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"slices"
	"strings"

	"mahresources/mrql"
)

const chartReloadError = "[chart] cannot be used inside a [reload] button face"

type chartPlan struct {
	limit     int
	hasHaving bool
}

// Reject unsupported shapes before a flat or bucketed query loads any entities.
// The static checker and the request executor receive the same effective limit.
func parseChart(attrs map[string]string) (chartPlan, error) {
	var plan chartPlan
	switch scope := attrs["scope"]; scope {
	case "", "entity", "parent", "root", "global":
	default:
		if _, ok := parseEntityID(scope); !ok {
			return plan, errors.New("[chart] scope must be entity, parent, root, global or a positive group ID")
		}
	}
	q, err := mrql.Parse(attrs["query"])
	if err != nil {
		return plan, fmt.Errorf("[chart] query: %w", err)
	}
	if problem := refuseThis("chart", q); problem != "" {
		return plan, errors.New(problem)
	}
	if len(mrql.ListParams(q)) != 0 {
		return plan, errors.New("[chart] replace query parameters with literal values")
	}
	if err := mrql.Validate(q); err != nil {
		return plan, fmt.Errorf("[chart] query: %w", err)
	}
	if q.Scope != nil {
		return plan, errors.New("[chart] use the scope attribute instead of SCOPE")
	}
	if q.Offset >= 0 {
		return plan, errors.New("[chart] remove OFFSET to avoid gaps in the chart")
	}
	if q.GroupBy == nil || len(q.GroupBy.Fields) != 1 {
		return plan, errors.New("[chart] group by exactly one field, for example GROUP BY created.month COUNT()")
	}
	numeric := false
	seen := map[string]bool{}
	for _, c := range mrql.AggregatedColumnInfo(q) {
		if seen[c.Name] {
			return plan, fmt.Errorf("[chart] name each measure uniquely with AS (duplicate %q)", c.Name)
		}
		seen[c.Name] = true
		if c.Role == "aggregate" && c.Kind == "number" {
			numeric = true
		}
	}
	if !numeric {
		return plan, errors.New("[chart] include a numeric aggregate such as COUNT()")
	}
	plan.limit = q.Limit
	if plan.limit < 0 {
		plan.limit = 100
	}
	if plan.limit == 0 || plan.limit > 500 {
		return plan, errors.New("[chart] use a LIMIT between 1 and 500")
	}
	plan.hasHaving = q.GroupBy.Having != nil
	return plan, nil
}

func renderChartShortcode(reqCtx context.Context, sc Shortcode, ctx MetaShortcodeContext, executor QueryExecutor) string {
	if executor == nil || withinTooltip(reqCtx) {
		return shortcodeComment("chart unavailable in this context")
	}
	if withinReloadFace(reqCtx) {
		return shortcodeErrorMarker("chart", chartReloadError)
	}
	plan, err := parseChart(sc.Attrs)
	if err != nil {
		return mrqlErrorHTML(err, false)
	}
	result, err := executor(reqCtx, sc.Attrs["query"], QueryOptions{Limit: plan.limit, ScopeGroupID: resolveScopeKeyword(sc.Attrs["scope"], ctx)})
	if errors.Is(err, ErrQueryUnavailable) {
		return unavailableComment(err)
	}
	if err != nil {
		return mrqlErrorHTML(err, false)
	}
	m := meterFrom(reqCtx)
	if !m.alive() {
		return ""
	}
	title := html.EscapeString(strings.TrimSpace(sc.Attrs["title"]))
	if title == "" {
		title = "Chart"
	}
	if result == nil || len(result.Rows) == 0 {
		return `<p class="mrql-chart text-sm"><strong>` + title + `</strong> · No results.</p>`
	}

	table := renderAggregatedTable(m, result.Columns, result.Rows)
	if m.Err() != nil {
		return ""
	}
	notice := ""
	if result.Truncated {
		rows := "rows"
		if len(result.Rows) == 1 {
			rows = "row"
		}
		notice = fmt.Sprintf(`<p class="mrql-chart__notes">Showing the first %d %s. The query matched more groups.</p>`, len(result.Rows), rows)
	}
	// Privacy-mode generation previews supply only masked rows for the
	// model to read. They have no chart metadata or JavaScript renderer.
	if len(result.ColumnInfo) == 0 {
		return "<strong>" + title + "</strong>" + notice + table
	}
	// A condition label can contain literals from the query. Leave it out of
	// the page without modifying the cached result shared with other shortcodes.
	info := slices.Clone(result.ColumnInfo)
	for i := range info {
		info[i].Label = ""
	}
	data, err := json.Marshal(struct {
		Rows       []map[string]any  `json:"rows"`
		ColumnInfo []mrql.ColumnInfo `json:"columnInfo"`
		Truncated  bool              `json:"truncated"`
		HasHaving  bool              `json:"hasHaving"`
	}{result.Rows, info, result.Truncated, plan.hasHaving})
	if err != nil {
		return mrqlErrorHTML(err, false)
	}
	// Alpine morph otherwise retains the old chart model and replaces its
	// SVG with the empty server placeholder after an in-place page refresh.
	key := "chart-" + rand.Text()
	payload := html.EscapeString(string(data))
	if !m.chargeOut(int64(len(payload) + len(table) + 2*len(title) + len(notice) + 3*len(key) + len(chartMarkup))) {
		return ""
	}
	return fmt.Sprintf(chartMarkup, title, payload, notice, table, key)
}

// Keep all expressions static. Values enter the component only as JSON or
// escaped text. The disclosure stays usable before Alpine starts.
const chartMarkup = `<section class="mrql-chart my-2 [overflow-wrap:anywhere]" aria-label="%[1]s" x-data="mrqlChart" data-chart-result="%[2]s" key="%[5]s">
 <div class="mrql-chart__header">
  <strong class="mrql-chart__heading">%[1]s</strong>
  <label class="mrql-chart__measure text-xs max-w-full" x-cloak x-show="model && model.measures.length > 1">Measure
   <select class="max-w-full" x-model="measureName" @change="setMeasure()" @keydown.left.stop @keydown.right.stop>
    <template x-for="name in model.measures" :key="name"><option :value="name" x-text="name"></option></template>
   </select>
  </label>
 </div>
 %[3]s
 <div x-cloak x-show="visible">
  <figure class="mrql-chart__figure">
   <figcaption x-text="model.caption"></figcaption>
   <div class="mrql-chart__plot" data-chart-plot x-show="model.points.length">
    <div class="mrql-chart__canvas" @mousemove="pointer($event)" @click="pointer($event)" @mouseleave="leave()">
     <svg x-ignore aria-hidden="true" focusable="false" class="mrql-chart__svg"></svg>
     <div role="group" tabindex="0" aria-roledescription="chart" :aria-label="model.title" aria-describedby="%[5]s-help" class="mrql-chart__overlay" @keydown="key($event)" @blur="blur()"></div>
    </div>
   </div>
  </figure>
  <ul class="mrql-chart__notes"><template x-for="note in model.notes" :key="note"><li x-text="note"></li></template></ul>
  <p class="mrql-chart__message tabular-nums" :class="{ 'font-semibold': tooltipOpen }" x-show="model.points.length" x-text="tooltipOpen ? tooltipText : 'Hover, tap or use arrow keys to inspect values.'"></p>
  <p class="sr-only" id="%[5]s-help">Use arrow keys to inspect values, Home and End to jump, and Escape to clear.</p>
  <div role="status" aria-live="polite" class="sr-only" x-text="liveText"></div>
 </div>
 <details class="mt-2 text-sm"><summary class="cursor-pointer font-medium">Data table</summary>%[4]s</details>
</section>`
