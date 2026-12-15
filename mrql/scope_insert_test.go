package mrql

import "testing"

func TestInsertScopeClause(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  string
	}{
		{"bare entity", `type = "resource"`, `type = "resource" SCOPE 5`},
		{"where only", `name ~ "x"`, `name ~ "x" SCOPE 5`},
		{"before LIMIT", `type = "resource" LIMIT 10`, `type = "resource" SCOPE 5 LIMIT 10`},
		{"before OFFSET", `type = "resource" OFFSET 3`, `type = "resource" SCOPE 5 OFFSET 3`},
		{"before ORDER BY", `type = "resource" ORDER BY name`, `type = "resource" SCOPE 5 ORDER BY name`},
		{"before LIMIT and OFFSET", `type = "resource" LIMIT 10 OFFSET 5`, `type = "resource" SCOPE 5 LIMIT 10 OFFSET 5`},
		{"before GROUP BY", `type = "resource" GROUP BY contentType COUNT()`, `type = "resource" SCOPE 5 GROUP BY contentType COUNT()`},
		{"where then order/limit", `name ~ "x" ORDER BY name DESC LIMIT 20`, `name ~ "x" SCOPE 5 ORDER BY name DESC LIMIT 20`},
		{"trailing whitespace", `type = "resource"   `, `type = "resource" SCOPE 5`},
		{"keyword-like string literal not confused", `name = "my LIMIT test"`, `name = "my LIMIT test" SCOPE 5`},
		{"summary", `type = resource COUNT() MEDIAN(fileSize)`, `type = resource SCOPE 5 COUNT() MEDIAN(fileSize)`},
		{"summary with trailing clauses", `type = resource AND name ~ "x" MEDIAN(fileSize) HAVING COUNT() > 1 ORDER BY median_fileSize LIMIT 1`, `type = resource AND name ~ "x" SCOPE 5 MEDIAN(fileSize) HAVING COUNT() > 1 ORDER BY median_fileSize LIMIT 1`},
		{"summary starting with a new aggregate", `type = resource PERCENTILE(fileSize, 90)`, `type = resource SCOPE 5 PERCENTILE(fileSize, 90)`},
		{"summary with condition aggregate", `type = resource COUNT_IF(tags IS EMPTY)`, `type = resource SCOPE 5 COUNT_IF(tags IS EMPTY)`},
		{"aggregate-like text inside a string", `name = "COUNT() PERCENT(" COUNT()`, `name = "COUNT() PERCENT(" SCOPE 5 COUNT()`},
		{"meta key named like an aggregate", `meta.median = 1 AND meta.percent > 2`, `meta.median = 1 AND meta.percent > 2 SCOPE 5`},
		{"already scoped is unchanged", `type = "resource" SCOPE 9`, `type = "resource" SCOPE 9`},
		{"already scoped before limit unchanged", `type = "resource" SCOPE 9 LIMIT 4`, `type = "resource" SCOPE 9 LIMIT 4`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InsertScopeClause(tc.query, 5)
			if got != tc.want {
				t.Fatalf("InsertScopeClause(%q) = %q, want %q", tc.query, got, tc.want)
			}
			// The result must parse (unless it was already scoped, which we don't
			// re-scope) — proving the SCOPE landed in a valid position.
			if _, err := Parse(got); err != nil {
				t.Fatalf("result %q does not parse: %v", got, err)
			}
		})
	}
}
