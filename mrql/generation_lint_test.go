package mrql

import (
	"strings"
	"testing"
)

func TestLintGeneratedQuery(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantValid bool
		wantMsg   string
	}{
		{
			name:      "valid modest resource query",
			query:     `type = resource AND contentType ~ "image/*" LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "limit too large",
			query:     `type = resource LIMIT 1000000`,
			wantValid: false,
			wantMsg:   "LIMIT must be between 1 and 500",
		},
		{
			name:      "limit zero rejected",
			query:     `type = resource LIMIT 0`,
			wantValid: false,
			wantMsg:   "LIMIT must be between 1 and 500",
		},
		{
			name:      "limit one allowed",
			query:     `type = resource LIMIT 1`,
			wantValid: true,
		},
		{
			name:      "limit maximum allowed",
			query:     `type = resource LIMIT 500`,
			wantValid: true,
		},
		{
			name:      "limit above maximum rejected",
			query:     `type = resource LIMIT 501`,
			wantValid: false,
			wantMsg:   "LIMIT must be between 1 and 500",
		},
		{
			name:      "offset maximum allowed",
			query:     `type = resource LIMIT 50 OFFSET 10000`,
			wantValid: true,
		},
		{
			name:      "offset too large",
			query:     `type = resource LIMIT 50 OFFSET 10001`,
			wantValid: false,
			wantMsg:   "OFFSET must be between 0 and 10000",
		},
		{
			name:      "text wildcard only",
			query:     `TEXT ~ "*" LIMIT 50`,
			wantValid: false,
			wantMsg:   "TEXT search must contain at least one alphanumeric term",
		},
		{
			name:      "text punctuation only",
			query:     `TEXT ~ "!!!" LIMIT 50`,
			wantValid: false,
			wantMsg:   "TEXT search must contain at least one alphanumeric term",
		},
		{
			name:      "string category allowed",
			query:     `type = group AND category = "Invoices" LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "numeric category allowed",
			query:     `type = group AND category = 7 LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "category in string allowed",
			query:     `type = group AND category IN ("Invoices", 7) LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "nested category in string allowed",
			query:     `type = group AND NOT (category IN ("Archive")) LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "string note type allowed",
			query:     `type = note AND noteType = "Meeting" LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "note type in string allowed",
			query:     `type = note AND noteType IN ("Meeting") LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "traversal category string allowed",
			query:     `type = resource AND owner.category = "Invoices" LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "traversal category numeric allowed",
			query:     `type = resource AND owner.category = 7 LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "unrelated traversal string allowed",
			query:     `type = resource AND owner.name = "Invoices" LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "traversal meta category string allowed",
			query:     `type = resource AND owner.meta.category = "Invoices" LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "having query allowed",
			query:     `type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "relation count allowed",
			query:     `type = group AND resources.count >= 100 ORDER BY resources.count DESC LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "new relation fields allowed",
			query:     `type = resource AND notes IS EMPTY AND created > -30d LIMIT 50`,
			wantValid: true,
		},
		{
			name:      "date bucket group by allowed",
			query:     `type = note GROUP BY created.month COUNT() ORDER BY created.month ASC LIMIT 50`,
			wantValid: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := Parse(tc.query)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.query, err)
			}
			if err := Validate(parsed); err != nil {
				t.Fatalf("Validate(%q): %v", tc.query, err)
			}

			errs := LintGeneratedQuery(parsed)
			if tc.wantValid && len(errs) != 0 {
				t.Fatalf("expected no lint errors, got %#v", errs)
			}
			if !tc.wantValid {
				if len(errs) == 0 {
					t.Fatalf("expected lint error containing %q", tc.wantMsg)
				}
				got := errs[0]["message"]
				if got == nil || !strings.Contains(got.(string), tc.wantMsg) {
					t.Fatalf("first lint error = %#v, want message containing %q", errs[0], tc.wantMsg)
				}
			}
		})
	}
}
