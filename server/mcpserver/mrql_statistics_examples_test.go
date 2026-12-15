package mcpserver

import (
	"strings"
	"testing"

	"mahresources/mrql"
)

// The mrql_query description quotes statistics queries from
// mrqlStatisticsExamples. They must parse and validate, and the description
// must actually contain them.
func TestMRQLStatisticsExamplesParse(t *testing.T) {
	if len(mrqlStatisticsExamples) < 2 {
		t.Fatal("mrql_query's description indexes the first two examples")
	}
	desc := mrqlQueryDescription()
	for _, ex := range mrqlStatisticsExamples {
		q, err := mrql.Parse(ex)
		if err != nil {
			t.Errorf("%s: %v", ex, err)
			continue
		}
		if err := mrql.Validate(q); err != nil {
			t.Errorf("%s: %v", ex, err)
		}
	}
	for _, ex := range mrqlStatisticsExamples[:2] {
		if !strings.Contains(desc, ex) {
			t.Errorf("mrql_query description lacks the example %q", ex)
		}
	}
}
