package arch

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// mrqlGroupByConsumers is the audit list of non-test Go files that inspect an
// MRQL query's GROUP BY clause (q.GroupBy, GroupBy.Aggregates, GroupBy.Fields,
// .Aggregates). Aggregates no longer require GROUP BY (a summary is aggregates
// with no keys), so every one of these decides what a summary means for it, and
// each has a row in the consumer table test
// (application_context/mrql_summary_consumers_test.go and the package tests it
// names). The list lives here so the audit and its drift guard cannot diverge.
var mrqlGroupByConsumers = map[string]string{
	"mrql/ast.go":                                    "defines Query.IsSummary",
	"mrql/completer.go":                              "aggregate-list context and aggregated ORDER BY keys",
	"mrql/date_hints.go":                             "walks COUNT_IF conditions and HAVING; a summary is walked like any aggregated query",
	"mrql/empty_summary.go":                          "the row of a summary that matches nothing: aliases, HAVING, text LIMIT/OFFSET (TestEmptySummaryRow)",
	"mrql/explain.go":                                "EXPLAIN statements (reaches GroupBy through the translator)",
	"mrql/fingerprint.go":                            "shape fingerprint of keys, aggregates and a summary's text LIMIT/OFFSET",
	"mrql/name_refs.go":                              "names in COUNT_IF / PERCENT_IF conditions, summaries included (TestNameRefs)",
	"mrql/params.go":                                 "AggregatedColumns, BucketKeyColumns, ListParams",
	"mrql/parser.go":                                 "summary parsing and SummaryLimit/SummaryOffset",
	"mrql/translator.go":                             "aggregated SQL builder",
	"mrql/translator_groupby.go":                     "bucketed key discovery",
	"mrql/translator_statistics.go":                  "statistics SQL: summaries, the new aggregates, BIN and .count keys",
	"mrql/column_info.go":                            "AggregatedColumnInfo: kind, unit and bin width per output column",
	"mrql/scope_condition.go":                        "scope conditions in COUNT_IF/PERCENT_IF and HAVING, with or without keys (TestVisitScopeConditions)",
	"mrql/this.go":                                   "binds $this in COUNT_IF/PERCENT_IF and HAVING, with or without keys (TestBindThisPlaceholders)",
	"mrql/validator.go":                              "GROUP BY and summary validation",
	"mrql/hints_related.go":                          "hints on keys, aggregate arguments and conditions; a summary has no keys (TestRelatedNotOwnHints)",
	"application_context/mrql_context.go":            "execution paths, default LIMIT, EXPLAIN",
	"application_context/mass_edit_mrql.go":          "rejects aggregated queries (summaries included)",
	"application_context/mrql_template_check.go":     "treats a summary as aggregated",
	"application_context/plugin_mrql_adapter.go":     "grouped path for plugins",
	"application_context/assistant_read_tools.go":    "the assistant's query tool: a summary is aggregated, with its one row (TestAssistantReadTools)",
	"application_context/note_app_validate_query.go": "refuses GROUP BY and summaries in a note app grant's query (TestValidateAppGrants_QueryRules)",
	"server/api_handlers/mrql_api_handlers.go":       "run, saved run, list render",
	"server/api_handlers/mrql_export_handler.go":     "CSV/JSON export of aggregated rows",
	"server/template_handlers/template_filters/shortcode_query_executor.go": "[mrql] shortcode execution",
	"shortcodes/chart_handler.go":                                           "requires one grouping key and numeric aggregates (TestChartRejectsBeforeExecution)",
	"shortcodes/calendar_handler.go":                                        "rejects GROUP BY and aggregated input",
	"shortcodes/gallery_handler.go":                                         "rejects GROUP BY and aggregated input (TestGalleryProblemsMatchLint)",
	"shortcodes/lint.go":                                                    "[using] query shape lint",
	"shortcodes/mrql_pager.go":                                              "refuses GROUP BY and summaries (TestMRQLPagerMistakes)",
	"shortcodes/mrql_total.go":                                              "total is a column of any aggregated query, a summary included; LIMIT lint skips a summary (TestMRQLTotalOnGroupedQueries, TestLintMRQLCounts)",
	"shortcodes/this_query.go":                                              "the empty result of a query $this has no value for: a summary is aggregated, with the row of zero matches (TestThisMissingValueIsAnEmptyResult)",
	"shortcodes/pivot_handler.go":                                           "rejects GROUP BY and aggregated input; reads AggregatedColumns",
}

var mrqlGroupByRef = regexp.MustCompile(`\.GroupBy\b|\bGroupBy\.(Aggregates|Fields)\b|\.Aggregates\b`)

// goSourceFiles returns the module's non-test Go files, relative to the root,
// skipping hidden directories, node_modules, e2e, testdata and nested checkouts.
func goSourceFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == "." {
				return nil
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "e2e" || name == "testdata" {
				return filepath.SkipDir
			}
			if _, statErr := os.Stat(filepath.Join(path, ".git")); statErr == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	sort.Strings(files)
	return files
}

// TestMRQLGroupByConsumersAreAudited fails when a Go file outside the audit list
// reads an MRQL query's GROUP BY clause. A summary query has a GroupByClause with
// no keys, so a new consumer that tests `GroupBy != nil` or `len(Aggregates) > 0`
// silently takes a position on summaries; the author must add the file to
// mrqlGroupByConsumers and a row for it to the consumer table test.
func TestMRQLGroupByConsumersAreAudited(t *testing.T) {
	root := moduleRoot(t)
	seen := map[string]bool{}
	var offenders []string
	for _, rel := range goSourceFiles(t, root) {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(data)
		// Only code that can see an MRQL query: the mrql package itself, or a
		// file that imports it.
		if !strings.HasPrefix(rel, "mrql/") && !strings.Contains(src, `"mahresources/mrql"`) {
			continue
		}
		if !mrqlGroupByRef.MatchString(stripGoComments(src)) {
			continue
		}
		if _, ok := mrqlGroupByConsumers[rel]; ok {
			seen[rel] = true
			continue
		}
		offenders = append(offenders, rel)
	}
	if len(offenders) > 0 {
		t.Errorf("these files read an MRQL query's GROUP BY clause but are not in mrqlGroupByConsumers (internal/arch/mrql_group_by_consumers_test.go):\n  %s\n"+
			"Aggregates may now appear with no GROUP BY (a summary), so decide what a summary means for each file, "+
			"add it to the list, and add a row for it to the consumer table test.",
			strings.Join(offenders, "\n  "))
	}
	// An entry that no longer references GroupBy is stale, except the files
	// listed for documentation of reaching it indirectly.
	var stale []string
	for rel := range mrqlGroupByConsumers {
		if !seen[rel] && rel != "mrql/explain.go" {
			stale = append(stale, rel)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("mrqlGroupByConsumers lists files that no longer read GroupBy; remove them:\n  %s", strings.Join(stale, "\n  "))
	}
}

var (
	summaryFieldRef    = regexp.MustCompile(`\bSummary(Limit|Offset)\b`)
	summaryFieldAssign = regexp.MustCompile(`\.Summary(Limit|Offset)\s*=[^=]`)
)

// summaryChokepoint names where GroupByClause.SummaryLimit / SummaryOffset may
// appear: declared in ast.go, assigned only by the parser, read only by the SQL
// builder (translator.go), its zero-match shortcut (empty_summary.go) and the
// fingerprint. Request code (the API handlers,
// executeMRQLParsed, the template check) writes Query.Limit/Offset; a summary
// ignores those by construction, and this guard keeps anyone from turning the
// side channel into a second pagination path.
var summaryChokepoint = map[string]string{
	"mrql/ast.go":           "declaration",
	"mrql/parser.go":        "the only writer",
	"mrql/translator.go":    "the SQL builder, and SummaryTextLimit for reporting applied_limit",
	"mrql/fingerprint.go":   "shape fingerprint",
	"mrql/empty_summary.go": "whether they cut the row of a summary that matches nothing",
}

func TestSummaryLimitOffsetChokepoint(t *testing.T) {
	root := moduleRoot(t)
	var offenders, writers []string
	for _, rel := range goSourceFiles(t, root) {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := stripGoComments(string(data))
		if !summaryFieldRef.MatchString(src) {
			continue
		}
		if _, ok := summaryChokepoint[rel]; !ok {
			offenders = append(offenders, rel)
		}
		if summaryFieldAssign.MatchString(src) && rel != "mrql/parser.go" {
			writers = append(writers, rel)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("SummaryLimit/SummaryOffset may be referenced only in %s; found in:\n  %s",
			strings.Join(keys(summaryChokepoint), ", "), strings.Join(offenders, "\n  "))
	}
	if len(writers) > 0 {
		t.Errorf("SummaryLimit/SummaryOffset may be assigned only in mrql/parser.go; assigned in:\n  %s", strings.Join(writers, "\n  "))
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
