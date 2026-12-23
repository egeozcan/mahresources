package shortcodes

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mahresources/mrql"
)

// totalKey is value="total" and aggregate="total": on a list, every match the
// viewer may see, whatever limit= or a LIMIT or OFFSET in the query say. On an
// aggregated query it is a column name like any other.
const totalKey = "total"

const totalBucketsProblem = `total needs a list of entities; use value="count" for the number of groups`

func totalColumnProblem(columns []string) string {
	return "no column named total; use one of: " + strings.Join(columns, ", ")
}

// totalOptions makes the query count instead of fetching a page nobody reads:
// one row (the first, for an aggregated query with a total column) and the
// count.
func totalOptions(opts QueryOptions) QueryOptions {
	opts.Limit, opts.WantTotal = 1, true
	return opts
}

// totalFromResult reads totalKey off a result fetched with totalOptions.
func totalFromResult(result *QueryResult) (any, error) {
	if result == nil {
		return nil, nil
	}
	switch result.Mode {
	case "bucketed":
		return nil, mistakef("%s", totalBucketsProblem)
	case "aggregated":
		if len(result.Columns) > 0 && !slices.Contains(result.Columns, totalKey) {
			return nil, mistakef("%s", totalColumnProblem(result.Columns))
		}
		return extractScalarFromResult(result, totalKey), nil
	}
	if result.Total == nil {
		return nil, nil
	}
	return float64(*result.Total), nil
}

// totalQueryProblem is totalFromResult's verdict on the query alone, for lint.
func totalQueryProblem(q *mrql.Query) string {
	if q.GroupBy == nil {
		return ""
	}
	columns := mrql.AggregatedColumns(q)
	if columns == nil {
		return totalBucketsProblem
	}
	if !slices.Contains(columns, totalKey) {
		return totalColumnProblem(columns)
	}
	return ""
}

// lintMRQLCount checks an [mrql] opener for a count or a LIMIT that does not do
// what it says. text is the query it runs, from query= or a saved query.
func lintMRQLCount(attrs map[string]string, text string, add func(severity, msg string)) {
	q, err := mrql.Parse(text)
	if err != nil {
		return // the query check reports it
	}
	value := attrs["value"]
	switch {
	case value == totalKey:
		if problem := totalQueryProblem(q); problem != "" {
			add(SeverityError, problem)
		} else if q.GroupBy == nil && q.Limit >= 0 {
			add(SeverityWarning, fmt.Sprintf("LIMIT %d is ignored here: total counts every match", q.Limit))
		}
		return
	case value == "count" && q.GroupBy == nil:
		add(SeverityInfo, fmt.Sprintf(`value="count" counts the returned rows, at most %d; write value="total" to count every match`,
			parseIntAttr(attrs["limit"], defaultMRQLShortcodeLimit)))
	}
	lintReplacedLimit(attrs, "limit", value != "" && value != "count", q, add)
}

// lintConditionCount is lintMRQLCount for one mrql source of a [conditional] or
// [elseif], whose attributes carry suffix.
func lintConditionCount(attrs map[string]string, suffix string, add func(severity, msg string)) {
	q, err := mrql.Parse(attrs["mrql"+suffix])
	if err != nil {
		return
	}
	aggregate := attrs["aggregate"+suffix]
	if aggregate == totalKey {
		if problem := totalQueryProblem(q); problem != "" {
			add(SeverityError, problem)
		} else if q.GroupBy == nil && q.Limit >= 0 {
			add(SeverityWarning, fmt.Sprintf("LIMIT %d is ignored here: total counts every match", q.Limit))
		}
		return
	}
	lintReplacedLimit(attrs, "limit"+suffix, aggregate != "", q, add)
	if q.GroupBy != nil {
		return
	}
	limit := parseIntAttr(attrs["limit"+suffix], defaultMRQLShortcodeLimit)
	for _, op := range []string{"gt", "gte", "eq"} {
		threshold, err := strconv.ParseFloat(attrs[op+suffix], 64)
		if err != nil || threshold < float64(limit) || threshold == float64(limit) && op != "gt" {
			continue
		}
		add(SeverityWarning, fmt.Sprintf(`at most %d rows are counted, so %s="%s" is never true; add aggregate%s="total"`,
			limit, op+suffix, attrs[op+suffix], suffix))
	}
}

// lintReplacedLimit reports a LIMIT in the query that the shortcode's own limit
// replaces, when no limit attribute shows that this was meant. readsColumn says
// a column of the query's first row is read, which no limit changes.
func lintReplacedLimit(attrs map[string]string, limitAttr string, readsColumn bool, q *mrql.Query, add func(severity, msg string)) {
	if _, set := attrs[limitAttr]; set || q.Limit < 0 || q.Limit == defaultMRQLShortcodeLimit || q.IsSummary() || q.GroupBy != nil && readsColumn {
		return
	}
	add(SeverityWarning, fmt.Sprintf(`LIMIT %d is ignored here; write %s="%d"`, q.Limit, limitAttr, q.Limit))
}
