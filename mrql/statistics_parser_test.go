package mrql

import (
	"strings"
	"testing"
)

func TestStatisticsParser_SummaryShape(t *testing.T) {
	q := mustParse(t, `type = resource AND contentType ~ "image/*" COUNT() AVG(fileSize) MEDIAN(fileSize) STDDEV(fileSize)`)
	if !q.IsSummary() {
		t.Fatal("expected a summary")
	}
	if len(q.GroupBy.Fields) != 0 || len(q.GroupBy.Aggregates) != 4 {
		t.Fatalf("fields=%d aggregates=%d", len(q.GroupBy.Fields), len(q.GroupBy.Aggregates))
	}
	var names []string
	for _, a := range q.GroupBy.Aggregates {
		names = append(names, a.Name)
	}
	if got := strings.Join(names, ","); got != "COUNT,AVG,MEDIAN,STDDEV" {
		t.Errorf("names = %s", got)
	}
}

func TestStatisticsParser_SummaryAfterScopeWithClauses(t *testing.T) {
	q := mustParse(t, `type = resource SCOPE 5 COUNT() MEDIAN(fileSize) HAVING COUNT() >= 30 ORDER BY count DESC LIMIT 1 OFFSET 0`)
	if !q.IsSummary() || q.Scope == nil {
		t.Fatal("expected a scoped summary")
	}
	if q.GroupBy.Having == nil || len(q.OrderBy) != 1 {
		t.Error("HAVING and ORDER BY must attach to the summary")
	}
	if q.GroupBy.SummaryLimit == nil || *q.GroupBy.SummaryLimit != 1 {
		t.Errorf("SummaryLimit = %v, want 1", q.GroupBy.SummaryLimit)
	}
	if q.GroupBy.SummaryOffset == nil || *q.GroupBy.SummaryOffset != 0 {
		t.Errorf("SummaryOffset = %v, want 0", q.GroupBy.SummaryOffset)
	}
}

func TestStatisticsParser_SummaryLimitOffsetAbsent(t *testing.T) {
	q := mustParse(t, `type = resource COUNT()`)
	if q.GroupBy.SummaryLimit != nil || q.GroupBy.SummaryOffset != nil {
		t.Error("SummaryLimit/Offset must stay nil when the text states none")
	}
	g := mustParse(t, `type = resource GROUP BY contentType COUNT() LIMIT 3`)
	if g.GroupBy.SummaryLimit != nil {
		t.Error("a grouped query is not a summary and must not record SummaryLimit")
	}
}

func TestStatisticsParser_BareAggregateParses(t *testing.T) {
	// Without a type the parser accepts it; Validate reports the missing type.
	q := mustParse(t, `COUNT()`)
	if !q.IsSummary() || q.Where != nil {
		t.Fatal("expected a summary with no filter")
	}
}

func TestStatisticsParser_NewAggregates(t *testing.T) {
	cases := []struct {
		src      string
		name     string
		field    string
		distinct bool
		p        float64
		hasP     bool
		alias    string
	}{
		{`type = resource COUNT(fileSize)`, "COUNT", "fileSize", false, 0, false, ""},
		{`type = resource COUNT(DISTINCT meta.camera)`, "COUNT", "meta.camera", true, 0, false, ""},
		{`type = resource count(distinct meta.camera)`, "COUNT", "meta.camera", true, 0, false, ""},
		{`type = resource MEDIAN(width)`, "MEDIAN", "width", false, 0, false, ""},
		{`type = resource PERCENTILE(fileSize, 90)`, "PERCENTILE", "fileSize", false, 90, true, ""},
		{`type = resource PERCENTILE(fileSize, 99.9) AS p999`, "PERCENTILE", "fileSize", false, 99.9, true, "p999"},
		{`type = resource IQR(width)`, "IQR", "width", false, 0, false, ""},
		{`type = resource STDDEV(width)`, "STDDEV", "width", false, 0, false, ""},
		{`type = resource STDDEV_POP(width)`, "STDDEV_POP", "width", false, 0, false, ""},
		{`type = resource VARIANCE(width)`, "VARIANCE", "width", false, 0, false, ""},
		{`type = resource VARIANCE_POP(meta.x)`, "VARIANCE_POP", "meta.x", false, 0, false, ""},
		{`type = resource PERCENT()`, "PERCENT", "", false, 0, false, ""},
		{`type = resource PERCENT(fileSize)`, "PERCENT", "fileSize", false, 0, false, ""},
		{`type = resource MEDIAN(tags.count)`, "MEDIAN", "tags.count", false, 0, false, ""},
		{`type = resource COUNT() AS n`, "COUNT", "", false, 0, false, "n"},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			q := mustParse(t, tc.src)
			a := q.GroupBy.Aggregates[0]
			if a.Name != tc.name {
				t.Errorf("Name = %s, want %s", a.Name, tc.name)
			}
			gotField := ""
			if a.Field != nil {
				gotField = a.Field.Name()
			}
			if gotField != tc.field {
				t.Errorf("Field = %q, want %q", gotField, tc.field)
			}
			if a.Distinct != tc.distinct {
				t.Errorf("Distinct = %v, want %v", a.Distinct, tc.distinct)
			}
			if (a.Percentile != nil) != tc.hasP || (tc.hasP && a.Percentile.Value != tc.p) {
				t.Errorf("Percentile = %v, want %v/%v", a.Percentile, tc.p, tc.hasP)
			}
			if a.Alias != tc.alias {
				t.Errorf("Alias = %q, want %q", a.Alias, tc.alias)
			}
		})
	}
}

func TestStatisticsParser_CountIfCondition(t *testing.T) {
	q := mustParse(t, `type = resource GROUP BY contentType COUNT_IF(tags IS EMPTY) PERCENT_IF(meta.rating >= $min AND name ~ "x") AS good`)
	aggs := q.GroupBy.Aggregates
	if len(aggs) != 2 {
		t.Fatalf("aggregates = %d", len(aggs))
	}
	if aggs[0].Condition == nil || aggs[0].ConditionText != "tags IS EMPTY" {
		t.Errorf("condition 0 = %v %q", aggs[0].Condition, aggs[0].ConditionText)
	}
	if aggs[1].Alias != "good" || aggs[1].ConditionText != `meta.rating >= $min AND name ~ "x"` {
		t.Errorf("aggregate 1 = %+v", aggs[1])
	}
	if got := ListParams(q); len(got) != 1 || got[0] != "min" {
		t.Errorf("ListParams = %v, want [min]", got)
	}
}

func TestStatisticsParser_AsIsNotReserved(t *testing.T) {
	for _, src := range []string{
		`type = resource AND meta.as = 1`,
		`type = resource AND name = "as"`,
		`type = resource AND name = as`,
		`type = resource GROUP BY meta.as COUNT()`,
		`type = resource GROUP BY contentType COUNT() ORDER BY meta.as`,
		`type = resource AND as = 1`,
	} {
		if _, err := Parse(src); err != nil {
			t.Errorf("Parse(%q): %v", src, err)
		}
	}
}

func TestStatisticsParser_AggregateNamesStayFields(t *testing.T) {
	for _, src := range []string{
		`type = resource AND meta.median = 1`,
		`type = resource AND meta.bin = 1`,
		`type = resource AND percent = 1`,
		`type = resource GROUP BY meta.percentile COUNT()`,
		`type = resource AND meta.count_if > 2`,
	} {
		if _, err := Parse(src); err != nil {
			t.Errorf("Parse(%q): %v", src, err)
		}
	}
}

func TestStatisticsParser_Bin(t *testing.T) {
	cases := []struct {
		src      string
		field    string
		width    float64
		isInt    bool
		unit     string
		decimals int
	}{
		{`type = resource GROUP BY BIN(fileSize, 5mb) COUNT()`, "fileSize", 5 * 1024 * 1024, true, "mb", 0},
		{`type = resource GROUP BY BIN(width, 500) COUNT()`, "width", 500, true, "", 0},
		{`type = resource GROUP BY BIN(meta.score, 0.25) COUNT()`, "meta.score", 0.25, false, "", 2},
		{`type = resource GROUP BY BIN(meta.score, 5.0) COUNT()`, "meta.score", 5, true, "", 0},
		{`type = resource GROUP BY BIN(meta.score, 0.50) COUNT()`, "meta.score", 0.5, false, "", 1},
		{`type = resource GROUP BY BIN(tags.count, 5) COUNT()`, "tags.count", 5, true, "", 0},
		{`type = resource GROUP BY BIN(fileSize, 1.5mb) COUNT()`, "fileSize", 1.5 * 1024 * 1024, true, "mb", 0},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			q := mustParse(t, tc.src)
			f := q.GroupBy.Fields[0]
			if f.Bin == nil {
				t.Fatal("Bin not set")
			}
			if f.Name() != tc.field {
				t.Errorf("Name = %s, want %s", f.Name(), tc.field)
			}
			if f.Bin.Width != tc.width || f.Bin.IsInt != tc.isInt || f.Bin.Unit != tc.unit || f.Bin.Decimals != tc.decimals {
				t.Errorf("Bin = %+v, want width=%v isInt=%v unit=%q decimals=%d", f.Bin, tc.width, tc.isInt, tc.unit, tc.decimals)
			}
		})
	}
}

func TestStatisticsParser_BinMixedWithPlainKey(t *testing.T) {
	q := mustParse(t, `type = resource GROUP BY contentType, BIN(width, 100) COUNT()`)
	if len(q.GroupBy.Fields) != 2 || q.GroupBy.Fields[0].Bin != nil || q.GroupBy.Fields[1].Bin == nil {
		t.Fatal("expected a plain key then a BIN key")
	}
}

func TestStatisticsParser_Errors(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"percentile param", `type = resource PERCENTILE(fileSize, $p)`, "PERCENTILE's percentage must be a number, not a parameter"},
		{"percentile missing p", `type = resource PERCENTILE(fileSize)`, "PERCENTILE requires a percentage"},
		{"percentile no args", `type = resource PERCENTILE()`, "requires a field and a percentage"},
		{"percentile unit", `type = resource PERCENTILE(fileSize, 5mb)`, "must be a plain number"},
		{"percentile negative", `type = resource PERCENTILE(fileSize, -5)`, "number from 0 to 100"},
		{"bin param", `type = resource GROUP BY BIN(fileSize, $w) COUNT()`, "BIN's width must be a number, not a parameter"},
		{"bin no width", `type = resource GROUP BY BIN(fileSize) COUNT()`, "BIN requires a width"},
		{"bin empty", `type = resource GROUP BY BIN() COUNT()`, "BIN requires a field and a width"},
		{"bin negative", `type = resource GROUP BY BIN(fileSize, -5) COUNT()`, "BIN's width must be a positive number"},
		{"bin word width", `type = resource GROUP BY BIN(fileSize, big) COUNT()`, "BIN's width must be a positive number"},
		{"median empty", `type = resource MEDIAN()`, "MEDIAN() requires a field argument"},
		{"count_if empty", `type = resource COUNT_IF()`, "COUNT_IF requires a condition"},
		{"count_if unclosed", `type = resource COUNT_IF(tags IS EMPTY`, "expected ')' to close COUNT_IF("},
		{"alias missing name", `type = resource COUNT() AS`, "expected an alias name after AS"},
		{"alias keyword", `type = resource COUNT() AS limit`, "expected an alias name after AS"},
		{"aggregate after order by", `type = resource COUNT() ORDER BY count MEDIAN(width)`, "must come directly after"},
		{"having without aggregate", `type = resource HAVING COUNT() > 1`, "HAVING requires at least one aggregate, in a GROUP BY or in a summary"},
		{"alias in having", `type = resource COUNT() HAVING COUNT() AS n > 1`, "expected comparison operator"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.src)
			if err == nil {
				t.Fatalf("Parse(%q) succeeded", tc.src)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestStatisticsParser_PercentileParamErrorPosition(t *testing.T) {
	src := `type = resource PERCENTILE(fileSize, $p)`
	_, err := Parse(src)
	pe, ok := err.(*ParseError)
	if !ok {
		t.Fatalf("error type %T", err)
	}
	if want := strings.Index(src, "$p"); pe.Pos != want {
		t.Errorf("position = %d, want %d", pe.Pos, want)
	}
}

func TestStatisticsParser_DistinctIsNotAKeyword(t *testing.T) {
	// A field named distinct stays usable inside COUNT(...) and elsewhere.
	q := mustParse(t, `type = resource AND meta.distinct = 1 COUNT(distinct) COUNT(distinct.x)`)
	if q.GroupBy.Aggregates[0].Distinct || q.GroupBy.Aggregates[0].Field.Name() != "distinct" {
		t.Errorf("COUNT(distinct) must count the field named distinct: %+v", q.GroupBy.Aggregates[0])
	}
	if q.GroupBy.Aggregates[1].Distinct || q.GroupBy.Aggregates[1].Field.Name() != "distinct.x" {
		t.Errorf("COUNT(distinct.x): %+v", q.GroupBy.Aggregates[1])
	}
}

func TestStatisticsParser_ParseFilterRejectsAggregates(t *testing.T) {
	for _, src := range []string{`name ~ "x" COUNT()`, `name ~ "x" MEDIAN(fileSize)`} {
		_, err := ParseFilter(EntityResource, src)
		if err == nil || !strings.Contains(err.Error(), "not allowed in a filter expression") {
			t.Errorf("ParseFilter(%q) error = %v", src, err)
		}
	}
}

func TestStatisticsParser_HavingAcceptsNewAggregates(t *testing.T) {
	q := mustParse(t, `type = resource GROUP BY contentType COUNT() HAVING MEDIAN(fileSize) > $min AND PERCENT_IF(tags IS EMPTY) > 50`)
	if q.GroupBy.Having == nil {
		t.Fatal("HAVING missing")
	}
	if got := ListParams(q); len(got) != 1 || got[0] != "min" {
		t.Errorf("ListParams = %v", got)
	}
}
