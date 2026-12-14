package mrql

import "testing"

func completeAtEnd(q string) []Suggestion { return Complete(q, len(q)) }

func requireSuggestions(t *testing.T, q string, want ...string) {
	t.Helper()
	got := completeAtEnd(q)
	for _, w := range want {
		if !hasSuggestion(got, w) {
			t.Errorf("query %q: missing suggestion %q in %v", q, w, got)
		}
	}
}

func forbidSuggestions(t *testing.T, q string, bad ...string) {
	t.Helper()
	got := completeAtEnd(q)
	for _, b := range bad {
		if hasSuggestion(got, b) {
			t.Errorf("query %q: unexpected suggestion %q", q, b)
		}
	}
}

var newAggregateSuggestionValues = []string{
	"MEDIAN(field)", "PERCENTILE(field, 90)", "IQR(field)", "STDDEV(field)", "STDDEV_POP(field)",
	"VARIANCE(field)", "VARIANCE_POP(field)", "COUNT(DISTINCT field)", "PERCENT()", "PERCENT(field)",
	"COUNT_IF(condition)", "PERCENT_IF(condition)",
}

func TestCompleteStatistics_AggregatesAfterGroupByField(t *testing.T) {
	requireSuggestions(t, `type = "resource" GROUP BY contentType `, newAggregateSuggestionValues...)
}

func TestCompleteStatistics_AggregatesDirectlyAfterFilter(t *testing.T) {
	for _, q := range []string{
		`type = "resource" `,
		`type = resource AND contentType ~ "image/*" `,
		`type = resource AND fileSize > 5mb `,
		`type = resource AND (name = "x" OR name = "y") `,
		`type = resource AND tags IS EMPTY `,
		`type = resource AND owner IS NOT NULL `,
		`type = resource AND created > -7d `,
		`type = resource AND created > NOW() `,
		`type = resource AND SIMILAR TO resource(5) `,
	} {
		requireSuggestions(t, q, append([]string{"COUNT()", "SUM(field)"}, newAggregateSuggestionValues...)...)
		// The existing next-clause keywords stay available.
		requireSuggestions(t, q, "GROUP BY", "ORDER BY", "LIMIT")
	}
}

func TestCompleteStatistics_AggregatesAfterScopeValue(t *testing.T) {
	requireSuggestions(t, `type = resource SCOPE 5 `, "COUNT()", "MEDIAN(field)", "GROUP BY", "ORDER BY", "LIMIT")
	requireSuggestions(t, `type = resource SCOPE "Photos" `, "COUNT()", "MEDIAN(field)")
	forbidSuggestions(t, `type = resource SCOPE 5 `, "AND", "SCOPE")
}

func TestCompleteStatistics_NoAggregatesWithoutEntityTypeOrInsideFilter(t *testing.T) {
	forbidSuggestions(t, `name = "x" `, "COUNT()", "MEDIAN(field)")
	forbidSuggestions(t, `type = resource AND (name = "x" `, "COUNT()", "MEDIAN(field)")
	forbidSuggestions(t, `type = resource AND name = `, "COUNT()", "MEDIAN(field)")
	forbidSuggestions(t, `type = resource ORDER BY name `, "COUNT()", "MEDIAN(field)")
}

func TestCompleteStatistics_AfterSummaryAggregate(t *testing.T) {
	for _, q := range []string{
		`type = resource COUNT() `,
		`type = resource MEDIAN(fileSize) `,
		`type = resource PERCENTILE(fileSize, 90) `,
		`type = resource COUNT_IF(tags IS EMPTY) `,
		`type = resource SCOPE 3 COUNT() AVG(width) `,
		`type = resource COUNT() AS n `,
	} {
		requireSuggestions(t, q, "COUNT()", "MEDIAN(field)", "PERCENT_IF(condition)", "HAVING", "ORDER BY", "LIMIT")
	}
	requireSuggestions(t, `type = resource COUNT() `, "AS")
	requireSuggestions(t, `type = resource GROUP BY contentType COUNT() `, "AS")
	forbidSuggestions(t, `type = resource COUNT() `, "SCOPE", "GROUP BY")
}

func TestCompleteStatistics_AfterAS(t *testing.T) {
	if got := completeAtEnd(`type = resource COUNT() AS `); len(got) != 0 {
		t.Errorf("an alias name is free text, got suggestions %v", got)
	}
	if got := completeAtEnd(`type = resource COUNT() AS untag`); len(got) != 0 {
		t.Errorf("typing an alias name, got suggestions %v", got)
	}
}

func TestCompleteStatistics_AfterHavingInSummary(t *testing.T) {
	requireSuggestions(t, `type = resource COUNT() HAVING `, "COUNT()", "MEDIAN(field)")
}

func TestCompleteStatistics_BinInGroupByKeyPosition(t *testing.T) {
	requireSuggestions(t, `type = resource GROUP BY `, "BIN(field, width)")
	requireSuggestions(t, `type = resource GROUP BY contentType, `, "BIN(field, width)")
	forbidSuggestions(t, `type = resource AND `, "BIN(field, width)")
}

func TestCompleteStatistics_InsideBin(t *testing.T) {
	got := completeAtEnd(`type = resource GROUP BY BIN(`)
	for _, want := range []string{"fileSize", "width", "height", "meta.<key>", "tags.count"} {
		if !hasSuggestion(got, want) {
			t.Errorf("BIN( should offer %q, got %v", want, got)
		}
	}
	for _, bad := range []string{"name", "contentType", "created", "type", "TEXT"} {
		if hasSuggestion(got, bad) {
			t.Errorf("BIN( must not offer the non-numeric field %q", bad)
		}
	}
	requireSuggestions(t, `type = resource GROUP BY BIN(fileSize, `, "5mb", "10")
	forbidSuggestions(t, `type = resource GROUP BY BIN(fileSize, `, "name")
	// After the closing parenthesis the key is complete.
	requireSuggestions(t, `type = resource GROUP BY BIN(fileSize, 5mb) `, ",", "COUNT()", "MEDIAN(field)", "ORDER BY")
}

func TestCompleteStatistics_DistinctAfterCount(t *testing.T) {
	requireSuggestions(t, `type = resource COUNT(`, "DISTINCT", "fileSize")
	requireSuggestions(t, `type = resource GROUP BY contentType COUNT(`, "DISTINCT")
	forbidSuggestions(t, `type = resource SUM(`, "DISTINCT")
}

func TestCompleteStatistics_ConditionIsAWhereContext(t *testing.T) {
	requireSuggestions(t, `type = resource COUNT_IF(`, "name", "tags", "fileSize")
	requireSuggestions(t, `type = resource COUNT_IF(tags `, "IS", "=")
	requireSuggestions(t, `type = resource GROUP BY contentType PERCENT_IF(meta.rating >= `, `"value"`)
	requireSuggestions(t, `type = resource PERCENT_IF(tags IS EMPTY `, "AND", "OR", ")")
	requireSuggestions(t, `type = resource PERCENT_IF(name = "x" `, "AND", "OR", ")")
	forbidSuggestions(t, `type = resource PERCENT_IF(tags IS EMPTY `, "COUNT()", "GROUP BY", "ORDER BY")
	forbidSuggestions(t, `type = resource COUNT_IF(tags `, "COUNT()", "MEDIAN(field)")
	// Once the condition is closed the aggregate list continues.
	requireSuggestions(t, `type = resource PERCENT_IF(tags IS EMPTY) `, "COUNT()", "AS", "HAVING")
}

func orderKeys(t *testing.T, q string) map[string]bool {
	t.Helper()
	keys := map[string]bool{}
	for _, s := range completeAtEnd(q) {
		keys[s.Value] = true
	}
	return keys
}

func TestCompleteStatistics_OrderByKeysFromAggregateAlias(t *testing.T) {
	cases := []struct {
		q    string
		want []string
		not  []string
	}{
		{`type = resource COUNT() MEDIAN(fileSize) PERCENTILE(fileSize, 99.9) ORDER BY `,
			[]string{"count", "median_fileSize", "p99_9_fileSize"}, []string{"name", "fileSize"}},
		{`type = resource GROUP BY BIN(fileSize, 5mb), contentType COUNT() COUNT_IF(tags IS EMPTY) AS untagged ORDER BY `,
			[]string{"bin_fileSize", "contentType", "count", "untagged"}, []string{"count_if_tags", "fileSize"}},
		{`type = group GROUP BY category MEDIAN(children.count) PERCENT_IF(tags IS EMPTY) COUNT(DISTINCT meta.x) ORDER BY `,
			[]string{"category", "median_children.count", "percent_if_tags", "count_distinct_meta.x"}, nil},
		{`type = resource GROUP BY tags.count COUNT() ORDER BY `, []string{"tags.count", "count"}, nil},
		// HAVING aggregates are not select-list keys.
		{`type = resource GROUP BY contentType COUNT() HAVING MEDIAN(fileSize) > 5 ORDER BY `,
			[]string{"contentType", "count"}, []string{"median_fileSize"}},
		{`type = resource COUNT() HAVING MEDIAN(fileSize) > 5 ORDER BY `,
			[]string{"count"}, []string{"median_fileSize"}},
		// After a comma, and for a typed second key.
		{`type = resource COUNT() PERCENT() ORDER BY count DESC, `, []string{"count", "percent"}, nil},
	}
	for _, tc := range cases {
		keys := orderKeys(t, tc.q)
		for _, w := range tc.want {
			if !keys[w] {
				t.Errorf("query %q: missing ORDER BY key %q (got %v)", tc.q, w, keys)
			}
		}
		for _, n := range tc.not {
			if keys[n] {
				t.Errorf("query %q: unexpected ORDER BY key %q", tc.q, n)
			}
		}
	}
}

func TestCompleteStatistics_OrderByUnaggregatedUnchanged(t *testing.T) {
	// Bucketed and plain queries keep suggesting entity fields.
	requireSuggestions(t, `type = resource GROUP BY contentType ORDER BY `, "name", "fileSize")
	requireSuggestions(t, `type = resource ORDER BY `, "name", "fileSize")
}

func TestCompleteStatistics_LegacyPostAggregateStillOffered(t *testing.T) {
	// Pre-existing behavior for grouped queries stays.
	requireSuggestions(t, `type = "resource" GROUP BY contentType COUNT() `, "COUNT()", "SUM(field)", "HAVING", "ORDER BY", "LIMIT")
	forbidSuggestions(t, `type = "resource" GROUP BY contentType COUNT() `, "SCOPE")
}
