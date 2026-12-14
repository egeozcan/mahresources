package application_context

import (
	"strings"
	"testing"

	"mahresources/mrql"
)

// Every example mapping in the generation prompt that is a complete query (no
// <placeholder>) must parse, validate and pass the generated-query lint. The
// prompt is what teaches a model the syntax, so an example that the parser
// rejects teaches the model to write an invalid query. The statistics examples
// are all complete queries, so this is what keeps them honest.
func TestMRQLGenerationPromptExamplesParse(t *testing.T) {
	complete, statistics := 0, 0
	for _, line := range mrqlExampleLines() {
		_, query, ok := strings.Cut(line, " -> ")
		if !ok || strings.Contains(query, "<") {
			continue
		}
		complete++
		q, err := mrql.Parse(query)
		if err != nil {
			t.Errorf("prompt example does not parse: %v\n  %s", err, query)
			continue
		}
		if err := mrql.Validate(q); err != nil {
			t.Errorf("prompt example does not validate: %v\n  %s", err, query)
			continue
		}
		if lint := mrql.LintGeneratedQuery(q); len(lint) > 0 {
			t.Errorf("prompt example fails the generated-query lint: %v\n  %s", lint, query)
		}
		if q.GroupBy != nil && (q.IsSummary() || len(q.GroupBy.Aggregates) > 0) {
			for _, agg := range q.GroupBy.Aggregates {
				switch agg.Name {
				case "MEDIAN", "PERCENTILE", "STDDEV", "PERCENT", "PERCENT_IF":
					statistics++
				}
			}
			for _, f := range q.GroupBy.Fields {
				if f.Bin != nil {
					statistics++
				}
			}
		}
	}
	if complete < 8 {
		t.Fatalf("only %d complete examples found in the prompt; the extractor is probably broken", complete)
	}
	if statistics < 5 {
		t.Errorf("the prompt teaches only %d statistics functions in complete examples, want at least 5", statistics)
	}
}

// The syntax rules also quote queries after "e.g."; those must parse too.
func TestMRQLGenerationPromptRuleExamplesParse(t *testing.T) {
	checked := 0
	for _, line := range mrqlLanguageReferenceLines() {
		for _, part := range strings.Split(line, "(e.g. ")[1:] {
			query := untilUnbalancedParen(part)
			// A rule's example may be a fragment ("tags.count = 0") rather than
			// a query; only complete queries start with type.
			if !strings.HasPrefix(query, "type = ") || strings.Contains(query, "<") {
				continue
			}
			checked++
			q, err := mrql.Parse(query)
			if err == nil {
				err = mrql.Validate(q)
			}
			if err != nil {
				t.Errorf("rule example does not parse: %v\n  %s", err, query)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no rule examples found; the extractor is probably broken")
	}
}

// untilUnbalancedParen returns the text before the first ")" that closes a "("
// opened before s (the one around "e.g. ..."), skipping balanced pairs inside.
func untilUnbalancedParen(s string) string {
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return s[:i]
			}
			depth--
		}
	}
	return s
}
