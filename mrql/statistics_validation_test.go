package mrql

import (
	"strings"
	"testing"
)

// validationErrorCases is the error table for the statistics grammar: one row
// per rule, asserting the message and the byte position of the offending text.
// at is a substring of the query whose last occurrence is the expected error
// position.
var validationErrorCases = []struct {
	name  string
	query string
	want  string
	at    string
}{
	// Summaries
	{"summary without entity type", `COUNT()`, "a summary needs an explicit entity type, e.g. type = resource COUNT()", "COUNT"},
	{"summary without entity type after filter", `name ~ "x" MEDIAN(fileSize)`, "a summary needs an explicit entity type", "MEDIAN"},
	{"order by non-output key in a summary", `type = resource COUNT() ORDER BY name`, `ORDER BY "name" is not valid in a summary`, "name"},
	{"grouped order by message is unchanged", `type = resource GROUP BY contentType COUNT() ORDER BY name`, `ORDER BY "name" is not valid in aggregated GROUP BY; use a group-by field or aggregate key`, "name"},
	{"grouped having without aggregate is unchanged", `type = resource GROUP BY hash HAVING COUNT() > 1`, "HAVING requires at least one aggregate function in GROUP BY (e.g. GROUP BY hash COUNT() HAVING COUNT() > 1)", ""},

	// Aggregate arguments
	{"median of a string", `type = resource MEDIAN(name)`, `MEDIAN requires a numeric field, but "name" is a string field`, "name)"},
	{"median of a datetime", `type = resource MEDIAN(created)`, `MEDIAN requires a numeric field, but "created" is a datetime field; use MIN or MAX for datetime fields`, "created"},
	{"percentile of a datetime", `type = resource PERCENTILE(created, 50)`, "use MIN or MAX for datetime fields", "created"},
	{"stddev of a relation", `type = resource STDDEV(tags)`, `STDDEV requires a numeric field, but "tags" is a relation field`, "tags"},
	{"sum of a datetime keeps its message", `type = resource SUM(created)`, `SUM requires a numeric field, but "created" is a datetime field`, "created"},
	{"percent of a string", `type = resource PERCENT(name)`, `PERCENT requires a numeric field, but "name" is a string field`, "name"},
	{"count of a relation", `type = resource COUNT(tags)`, "COUNT(tags) does not accept a relation field; use COUNT(tags.count)", "tags"},
	{"unknown field", `type = resource MEDIAN(nope)`, "unknown or invalid field", "nope"},
	{"distinct on a relation count", `type = resource COUNT(DISTINCT tags.count)`, "COUNT(DISTINCT tags.count) is not supported", "tags.count"},
	{"distinct outside count", `type = resource SUM(DISTINCT fileSize)`, "DISTINCT is only supported in COUNT(DISTINCT field), not in SUM", "fileSize"},
	{"distinct in median", `type = resource MEDIAN(DISTINCT fileSize)`, "DISTINCT is only supported in COUNT(DISTINCT field), not in MEDIAN", "fileSize"},
	{"p below range", `type = resource PERCENTILE(fileSize, 101)`, "PERCENTILE's percentage must be between 0 and 100, got 101", "101"},
	{"p above range in having", `type = resource GROUP BY contentType COUNT() HAVING PERCENTILE(fileSize, 100.5) > 1`, "must be between 0 and 100, got 100.5", "100.5"},
	{"count_if of nothing valid", `type = resource COUNT_IF(nope = 1) AS n`, "unknown or invalid field", "nope"},
	{"count_if restating type", `type = resource COUNT_IF(type = note) AS n`, "the type field cannot be used inside COUNT_IF", "type = note"},
	{"count_if condition names no field", `type = resource COUNT_IF(SIMILAR TO resource(5))`, "COUNT_IF's output key comes from the first field its condition names, and this condition names none; name the result with AS", "COUNT_IF"},
	{"percent_if condition names no field", `type = resource PERCENT_IF(SIMILAR TO resource(5))`, "PERCENT_IF's output key comes from the first field", "PERCENT_IF"},
	{"similar to on a note", `type = note COUNT_IF(SIMILAR TO resource(5)) AS s`, "resource", "SIMILAR"},

	// BIN
	{"bin width zero", `type = resource GROUP BY BIN(width, 0) COUNT()`, "BIN's width must be greater than zero, got 0", "0)"},
	{"bin width too many decimals", `type = resource GROUP BY BIN(fileSize, 0.0000000000000000000001) COUNT()`, "BIN's width may have at most 9 decimal places, got 22", "0.0000000000000000000001"},
	{"bin width ten decimals", `type = resource GROUP BY BIN(meta.x, 0.0000000001) COUNT()`, "BIN's width may have at most 9 decimal places, got 10", "0.0000000001"},
	{"bin width huge integer", `type = resource GROUP BY BIN(fileSize, 9007199254740992) COUNT()`, "BIN's width is too large: the width times 10^decimals must be below 2^53 (9007199254740992)", "9007199254740992"},
	{"bin width huge on meta", `type = resource GROUP BY BIN(meta.x, 99999999999999999999) COUNT()`, "BIN's width is too large", "99999999999999999999"},
	{"bin width huge scaled", `type = resource GROUP BY BIN(meta.x, 9007199.254740992) COUNT()`, "BIN's width is too large", "9007199.254740992"},
	{"bin width huge unit", `type = resource GROUP BY BIN(fileSize, 9007199254740gb) COUNT()`, "BIN's width is too large", "9007199254740gb"},
	{"bin unit on width", `type = resource GROUP BY BIN(width, 5mb) COUNT()`, "size units (kb, mb, gb) are only valid for fileSize, not width", "5mb"},
	{"bin unit on meta", `type = resource GROUP BY BIN(meta.x, 5kb) COUNT()`, "size units (kb, mb, gb) are only valid for fileSize, not meta.x", "5kb"},
	{"bin unit on count", `type = resource GROUP BY BIN(tags.count, 5gb) COUNT()`, "size units (kb, mb, gb) are only valid for fileSize", "5gb"},
	{"bin on datetime", `type = resource GROUP BY BIN(created, 5) COUNT()`, `BIN requires a numeric field, but "created" is a datetime field; group dates with created.day`, "created"},
	{"bin on date bucket", `type = resource GROUP BY BIN(created.month, 5) COUNT()`, "is a datetime bucket", "created.month"},
	{"bin on string", `type = resource GROUP BY BIN(name, 5) COUNT()`, `BIN requires a numeric field, but "name" is a string field`, "name"},
	{"bin on relation", `type = resource GROUP BY BIN(tags, 5) COUNT()`, `"tags" is a relation field; use BIN(tags.count, width)`, "tags"},
	{"bin on traversal", `type = resource GROUP BY BIN(owner.name, 5) COUNT()`, "BIN requires a numeric field of the entity", "owner.name"},
	{"bin on unknown", `type = resource GROUP BY BIN(nope, 5) COUNT()`, "unknown or invalid field", "nope"},
	{"bin same field twice with different widths", `type = resource GROUP BY BIN(width, 5), BIN(width, 10) COUNT()`, `duplicate output key "bin_width"`, "width, 10"},

	// Output keys
	{"duplicate percentile keys", `type = resource PERCENTILE(fileSize, 90) PERCENTILE(fileSize, 90.0)`, `duplicate output key "p90_fileSize"`, "PERCENTILE(fileSize, 90.0)"},
	{"duplicate count_if on same leading field", `type = resource COUNT_IF(tags = "a") COUNT_IF(tags = "b")`, `duplicate output key "count_if_tags": it is already used by another aggregate; name one of them with AS`, "COUNT_IF(tags = \"b\")"},
	{"duplicate median", `type = resource MEDIAN(width) MEDIAN(width)`, `duplicate output key "median_width"`, "MEDIAN(width)"},
	{"duplicate alias differing only in case", `type = resource COUNT() AS n SUM(width) AS N`, `duplicate output key "N"`, "N"},
	{"alias equals a group key in another case", `type = resource GROUP BY contentType COUNT() AS CONTENTTYPE`, `alias "CONTENTTYPE" is already a GROUP BY key`, "CONTENTTYPE"},
	{"duplicate alias", `type = resource COUNT() AS n SUM(width) AS n`, `duplicate output key "n"`, "n"},
	{"alias equals a group key", `type = resource GROUP BY contentType COUNT() AS contentType`, `alias "contentType" is already a GROUP BY key`, "contentType"},
	{"alias equals a derived key", `type = resource COUNT() AS count_width COUNT(width)`, `duplicate output key "count_width"`, "COUNT(width)"},
	{"derived key longer than 63 bytes", `type = resource MEDIAN(meta.` + strings.Repeat("x", 60) + `)`, "is 72 bytes long", "MEDIAN"},
	{"alias longer than 63 bytes", `type = resource COUNT() AS ` + strings.Repeat("a", 64), "is 64 bytes long", strings.Repeat("a", 64)},
}

func TestStatisticsValidationErrors(t *testing.T) {
	for _, tc := range validationErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := Parse(tc.query)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.query, err)
			}
			err = Validate(q)
			if err == nil {
				t.Fatalf("Validate(%q) succeeded, want %q", tc.query, tc.want)
			}
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("error type %T: %v", err, err)
			}
			if !strings.Contains(ve.Message, tc.want) {
				t.Errorf("message = %q, want substring %q", ve.Message, tc.want)
			}
			if tc.at != "" {
				if want := strings.LastIndex(tc.query, tc.at); ve.Pos != want {
					t.Errorf("position = %d, want %d (%q)", ve.Pos, want, tc.at)
				}
			}
		})
	}
}

func TestStatisticsValidationAccepts(t *testing.T) {
	for _, src := range []string{
		`type = resource COUNT()`,
		`type = resource COUNT() AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)`,
		`type = resource COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30`,
		`type = resource SCOPE 1 COUNT() ORDER BY count DESC LIMIT 1 OFFSET 0`,
		`type = resource COUNT(fileSize) COUNT(DISTINCT meta.camera) COUNT(DISTINCT contentType) COUNT(created)`,
		`type = resource PERCENTILE(fileSize, 0) PERCENTILE(fileSize, 100) PERCENTILE(meta.x, 99.9)`,
		`type = resource IQR(width) VARIANCE(width) VARIANCE_POP(width) STDDEV_POP(width)`,
		`type = resource GROUP BY contentType PERCENT() PERCENT(fileSize) PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC`,
		`type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize ASC`,
		`type = resource GROUP BY BIN(meta.x, 0.000000001) COUNT()`,        // 9 decimals is the limit
		`type = resource GROUP BY BIN(fileSize, 9007199254740991) COUNT()`, // width*10^d just below 2^53
		`type = resource GROUP BY BIN(meta.x, 9007199.254740991) COUNT()`,
		`type = resource GROUP BY BIN(width, 500) COUNT() AVG(height)`,
		`type = resource GROUP BY BIN(meta.score, 0.25) COUNT()`,
		`type = resource GROUP BY BIN(tags.count, 5) COUNT()`,
		`type = resource GROUP BY tags.count COUNT()`,
		`type = resource GROUP BY tags.count COUNT() ORDER BY tags.count`,
		`type = resource GROUP BY contentType, BIN(width, 100) COUNT()`,
		`type = resource GROUP BY BIN(width, 100), BIN(height, 100) COUNT()`,
		`type = resource GROUP BY BIN(fileSize, 1mb)`, // bucketed BIN
		`type = resource AVG(tags.count) MEDIAN(tags.count) SUM(tags.count) MIN(tags.count) MAX(tags.count) STDDEV(tags.count)`,
		`type = group GROUP BY category COUNT() MEDIAN(children.count) HAVING MEDIAN(children.count) > 2 ORDER BY median_children.count DESC`,
		`type = resource COUNT_IF(tags IS EMPTY) COUNT_IF(meta.rating >= 4) COUNT_IF(name ~ "x") AS has_x`,
		`type = resource GROUP BY tags COUNT_IF(tags = "x") AS has_x COUNT_IF(owner.name = "y") AS in_y`,
		`type = resource COUNT_IF(SIMILAR TO resource(5)) AS similar`,
		`type = resource GROUP BY contentType COUNT() HAVING PERCENT_IF(tags IS EMPTY) > 50`,
		`type = resource COUNT() COUNT()`, // repeating a pre-existing aggregate was always accepted
		`type = resource SUM(width) SUM(width)`,
		`type = resource PERCENTILE(fileSize, 50) MEDIAN(fileSize)`, // different keys: p50_fileSize, median_fileSize
		`type = resource MEDIAN(meta.as) AS median`,
	} {
		t.Run(src, func(t *testing.T) {
			q, err := Parse(src)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if err := Validate(q); err != nil {
				t.Fatalf("Validate: %v", err)
			}
		})
	}
}

func TestStatisticsValidateOrderByKeys(t *testing.T) {
	for _, src := range []string{
		`type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize`,
		`type = resource PERCENTILE(fileSize, 90) ORDER BY p90_fileSize`,
		`type = resource PERCENTILE(fileSize, 99.9) ORDER BY p99_9_fileSize`,
		`type = resource MEDIAN(fileSize) ORDER BY median_fileSize`,
		`type = resource COUNT(DISTINCT meta.camera) ORDER BY count_distinct_meta.camera`,
		`type = resource COUNT(fileSize) ORDER BY count_fileSize`,
		`type = resource GROUP BY contentType PERCENT(fileSize) PERCENT() ORDER BY percent_fileSize, percent`,
		`type = resource GROUP BY contentType COUNT_IF(tags IS EMPTY) ORDER BY count_if_tags`,
		`type = resource GROUP BY contentType COUNT_IF(tags IS EMPTY) AS untagged ORDER BY untagged`,
		`type = group GROUP BY category MEDIAN(children.count) ORDER BY median_children.count DESC`,
		`type = resource GROUP BY meta.score IQR(meta.score) ORDER BY iqr_meta.score`,
		`type = resource GROUP BY tags.count COUNT() ORDER BY tags.count`,
	} {
		q, err := Parse(src)
		if err != nil {
			t.Errorf("Parse(%q): %v", src, err)
			continue
		}
		if err := Validate(q); err != nil {
			t.Errorf("Validate(%q): %v", src, err)
		}
	}
	// An aliased aggregate is ordered by its alias, not by its derived key.
	q, _ := Parse(`type = resource GROUP BY contentType COUNT_IF(tags IS EMPTY) AS untagged ORDER BY count_if_tags`)
	if err := Validate(q); err == nil {
		t.Error("ORDER BY the derived key of an aliased aggregate must fail")
	}
	// A BIN key is ordered by bin_<field>, not by the bare field.
	q, _ = Parse(`type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY fileSize`)
	if err := Validate(q); err == nil {
		t.Error("ORDER BY fileSize after BIN(fileSize, ...) must fail")
	}
}

func TestStatisticsValidateHavingParamsAndValues(t *testing.T) {
	q, err := Parse(`type = resource GROUP BY contentType MEDIAN(fileSize) HAVING MEDIAN(fileSize) > $min AND PERCENTILE(fileSize, 90) < 5mb`)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(q); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	q, _ = Parse(`type = resource GROUP BY contentType COUNT() HAVING MEDIAN(fileSize) > "x"`)
	if err := Validate(q); err == nil || !strings.Contains(err.Error(), "requires a numeric value") {
		t.Errorf("non-numeric HAVING value: %v", err)
	}
}

func TestStatisticsAggregateAliases(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{`type = resource COUNT() COUNT(width) COUNT(DISTINCT meta.camera) SUM(width) PERCENT() PERCENT(fileSize)`,
			[]string{"count", "count_width", "count_distinct_meta.camera", "sum_width", "percent", "percent_fileSize"}},
		{`type = resource MEDIAN(width) IQR(width) STDDEV(width) STDDEV_POP(width) VARIANCE(width) VARIANCE_POP(width)`,
			[]string{"median_width", "iqr_width", "stddev_width", "stddev_pop_width", "variance_width", "variance_pop_width"}},
		{`type = resource PERCENTILE(fileSize, 90) PERCENTILE(fileSize, 90.0) PERCENTILE(fileSize, 99.9) PERCENTILE(fileSize, 0.5) PERCENTILE(meta.x, 100)`,
			[]string{"p90_fileSize", "p90_fileSize", "p99_9_fileSize", "p0_5_fileSize", "p100_meta.x"}},
		{`type = resource COUNT_IF(tags IS EMPTY) PERCENT_IF(meta.rating >= 4 AND name ~ "x") COUNT_IF(NOT (owner.name = "y")) COUNT_IF(width BETWEEN 1 AND 2)`,
			[]string{"count_if_tags", "percent_if_meta.rating", "count_if_owner.name", "count_if_width"}},
		{`type = resource COUNT() AS n PERCENTILE(fileSize, 90) AS p90 COUNT_IF(tags IS EMPTY) AS untagged`,
			[]string{"n", "p90", "untagged"}},
		{`type = group MEDIAN(children.count) AVG(tags.count)`, []string{"median_children.count", "avg_tags.count"}},
	}
	for _, tc := range cases {
		q, err := Parse(tc.src)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.src, err)
		}
		var got []string
		for _, a := range q.GroupBy.Aggregates {
			got = append(got, AggregateAlias(a))
		}
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s\n got %v\nwant %v", tc.src, got, tc.want)
		}
	}
}

func TestStatisticsGroupKeyAlias(t *testing.T) {
	q, err := Parse(`type = resource GROUP BY BIN(fileSize, 5mb), contentType, tags.count, created.month, BIN(meta.score, 0.5), BIN(tags.count, 2) COUNT()`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range q.GroupBy.Fields {
		got = append(got, GroupKeyAlias(f))
	}
	want := "bin_fileSize|contentType|tags.count|created.month|bin_meta.score|bin_tags.count"
	if strings.Join(got, "|") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

func TestStatisticsAggregatedColumns(t *testing.T) {
	q, err := Parse(`type = resource GROUP BY BIN(fileSize, 5mb), contentType PERCENTILE(fileSize, 90) COUNT() PERCENT_IF(tags IS EMPTY) AS untagged`)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(q); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(AggregatedColumns(q), "|")
	if want := "bin_fileSize|contentType|p90_fileSize|count|untagged"; got != want {
		t.Errorf("AggregatedColumns = %s, want %s", got, want)
	}
	b, _ := Parse(`type = resource GROUP BY BIN(width, 100), contentType`)
	if got := strings.Join(BucketKeyColumns(b), "|"); got != "bin_width|contentType" {
		t.Errorf("BucketKeyColumns = %s", got)
	}
	s, _ := Parse(`type = resource COUNT() MEDIAN(width)`)
	if got := strings.Join(AggregatedColumns(s), "|"); got != "count|median_width" {
		t.Errorf("summary AggregatedColumns = %s", got)
	}
}

func TestStatisticsListParamsInHavingAndConditions(t *testing.T) {
	q, err := Parse(`type = resource AND name ~ $n GROUP BY contentType COUNT_IF(meta.rating >= $r) PERCENT_IF(owner.name = $o) AS x PERCENTILE(fileSize, 90) HAVING MEDIAN(fileSize) > $min AND COUNT_IF(width > $w) > 1`)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ListParams(q), ",")
	if want := "n,r,o,min,w"; got != want {
		t.Errorf("ListParams = %s, want %s", got, want)
	}
	q, _ = Parse(`type = resource PERCENTILE(fileSize, 90) GROUP BY` + ` contentType`)
	_ = q
	h, _ := Parse(`type = resource GROUP BY contentType COUNT() HAVING MEDIAN(fileSize) > $min`)
	if got := ListParams(h); len(got) != 1 || got[0] != "min" {
		t.Errorf("ListParams = %v", got)
	}
}

func TestStatisticsBindParamsReachesConditions(t *testing.T) {
	q, err := Parse(`type = resource GROUP BY contentType COUNT_IF(meta.rating >= $r) AS good`)
	if err != nil {
		t.Fatal(err)
	}
	if err := BindParams(q, map[string]any{"r": 4}); err != nil {
		t.Fatal(err)
	}
	cmp := q.GroupBy.Aggregates[0].Condition.(*ComparisonExpr)
	if n, ok := cmp.Value.(*NumberLiteral); !ok || n.Value != 4 {
		t.Errorf("condition value = %#v, want bound 4", cmp.Value)
	}
	if err := Validate(q); err != nil {
		t.Errorf("Validate after bind: %v", err)
	}
}

func TestStatisticsBinKeyBackCompat(t *testing.T) {
	// bin and the other new names remain ordinary fields and meta keys.
	for _, src := range []string{
		`type = resource GROUP BY meta.bin COUNT()`,
		`type = resource GROUP BY meta.percent SUM(meta.median) COUNT()`,
		`type = resource AND meta.iqr > 1 GROUP BY contentType AVG(meta.percentile)`,
	} {
		q, err := Parse(src)
		if err != nil {
			t.Errorf("Parse(%q): %v", src, err)
			continue
		}
		if err := Validate(q); err != nil {
			t.Errorf("Validate(%q): %v", src, err)
		}
	}
}
