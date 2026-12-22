package mrql

import "testing"

func TestSplitFilter(t *testing.T) {
	for query, want := range map[string][2]string{
		`type = resource`:                             {`type = resource`, ``},
		`  type = resource  ORDER BY name ASC `:       {`type = resource`, `ORDER BY name ASC`},
		`name = "a LIMIT 3" LIMIT 5`:                  {`name = "a LIMIT 3"`, `LIMIT 5`},
		`type = note SCOPE "x" ORDER BY name ASC`:     {`type = note`, `SCOPE "x" ORDER BY name ASC`},
		`scope != "x" SCOPE 3`:                        {`scope != "x"`, `SCOPE 3`},
		`type = note AND scope IN (1, "x") LIMIT 5`:   {`type = note AND scope IN (1, "x")`, `LIMIT 5`},
		`type = note GROUP BY tags COUNT()`:           {`type = note`, `GROUP BY tags COUNT()`},
		`type = note COUNT()`:                         {`type = note`, `COUNT()`},
		`type = note OFFSET 3`:                        {`type = note`, `OFFSET 3`},
		`type = note AND ! ORDER BY name`:             {`type = note AND ! ORDER BY name`, ``},
		`(type = note AND name = "it's") ORDER BY id`: {`(type = note AND name = "it's")`, `ORDER BY id`},
	} {
		filter, clauses := SplitFilter(query)
		if filter != want[0] || clauses != want[1] {
			t.Errorf("SplitFilter(%q) = %q, %q; want %q, %q", query, filter, clauses, want[0], want[1])
		}
	}
}
