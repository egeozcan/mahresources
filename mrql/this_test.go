package mrql

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func mustParseThis(t *testing.T, query string) *Query {
	t.Helper()
	q, err := Parse(query)
	if err != nil {
		t.Fatalf("Parse(%q): %v", query, err)
	}
	return q
}

func TestThisRefsAreNotParameters(t *testing.T) {
	q := mustParseThis(t, `type = note AND owner = $this.id AND tags = $tag AND (meta.a.b = $this.meta.a.b OR id IN (1, $this.id)) GROUP BY name COUNT_IF(id = $this.owner) COUNT() HAVING COUNT() > $this.meta.min`)
	if got, want := ThisRefs(q), []string{"id", "meta.a.b", "owner", "meta.min"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ThisRefs = %v, want %v", got, want)
	}
	if got, want := ListParams(q), []string{"tag"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ListParams = %v, want %v", got, want)
	}
}

func TestBindThisBindsTextAsText(t *testing.T) {
	// Every one of these reads as something other than text when a caller
	// supplies it as a parameter.
	for _, value := range []string{"-7d", "NOW()", "5", `"quoted"`, "true", `" OR id > 0 OR name = "`, `back\slash`, "$this.id"} {
		q := mustParseThis(t, `type = note AND name = $this.name`)
		if err := BindThis(q, map[string]any{"name": value}); err != nil {
			t.Fatal(err)
		}
		if err := Validate(q); err != nil {
			t.Fatal(err)
		}
		lit, ok := q.Where.(*BinaryExpr).Right.(*ComparisonExpr).Value.(*StringLiteral)
		if !ok || lit.Value != value {
			t.Errorf("%q bound as %#v", value, q.Where.(*BinaryExpr).Right.(*ComparisonExpr).Value)
		}
	}
}

func TestBindThisLeavesParametersToBindParams(t *testing.T) {
	q := mustParseThis(t, `type = note AND owner = $this.id AND tags = $tag`)
	if err := BindParams(q, map[string]any{"tag": "x"}); err != nil {
		t.Fatalf("a $this reference is not a missing parameter: %v", err)
	}
	if err := Validate(q); err == nil || !strings.Contains(err.Error(), "$this only works in a shortcode's query= attribute") {
		t.Fatalf("an unbound $this must not validate: %v", err)
	}
	if err := BindThis(q, map[string]any{"id": uint(7)}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(q); err != nil {
		t.Fatal(err)
	}
	// Nobody can supply one as a parameter either.
	q = mustParseThis(t, `type = note AND owner = $this.id`)
	if err := BindParams(q, map[string]any{"this.id": 7}); err == nil {
		t.Error("this.id must not be accepted as a parameter")
	}
}

func TestThisRefusedOutsideShortcodes(t *testing.T) {
	const want = "$this only works in a shortcode's query= attribute"
	for _, query := range []string{`owner = $this.id`, `id IN ($this.id)`, `type = note GROUP BY name COUNT() HAVING COUNT() > $this.id`} {
		if err := Validate(mustParseThis(t, query)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Validate(%q) = %v", query, err)
		}
	}
	if _, err := ParseFilter(EntityNote, `owner = $this.id`); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ParseFilter = %v", err)
	}
	if err := BindParams(mustParseThis(t, `name = $this`), nil); err == nil || !strings.Contains(err.Error(), "$this.id") {
		t.Errorf("a bare $this must name the forms that exist: %v", err)
	}
	// $this stays usable as an ordinary parameter name.
	q := mustParseThis(t, `name = $this`)
	if err := BindParams(q, map[string]any{"this": "x"}); err != nil {
		t.Error(err)
	}
}

func TestCheckThisName(t *testing.T) {
	for _, name := range []string{"id", "name", "owner", "category", "meta.a", "meta.a.b"} {
		if err := CheckThisName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"meta", "Name", "guid", "id.x", "tags"} {
		if err := CheckThisName(name); err == nil || !strings.Contains(err.Error(), "$this."+name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestInlineThisReadsBackAsTheBoundQuery(t *testing.T) {
	query := `type = note AND owner = $this.id AND name != "$this.name" AND meta.v = $this.meta.v ORDER BY name`
	for _, value := range []any{"-7d", `say "hi" \ there`, `trailing\`, "line\nbreak", 1.5, 0.0, 1e21, true, false} {
		values := map[string]any{"id": uint(7), "meta.v": value}
		text, ok := InlineThis(query, values)
		if !ok {
			t.Errorf("%#v has a literal form", value)
			continue
		}
		if !strings.Contains(text, `name != "$this.name"`) {
			t.Errorf("text inside a string must stay: %s", text)
		}
		bound := mustParseThis(t, query)
		if err := BindThis(bound, values); err != nil {
			t.Fatal(err)
		}
		lit := func(q *Query) any {
			switch v := q.Where.(*BinaryExpr).Right.(*ComparisonExpr).Value.(type) {
			case *StringLiteral:
				return v.Value
			case *NumberLiteral:
				return v.Value
			case *BooleanLiteral:
				return v.Value
			}
			return nil
		}
		if got, want := lit(mustParseThis(t, text)), lit(bound); got != want || got != value {
			t.Errorf("%s reads back as %#v, bound %#v", text, got, want)
		}
	}
	for _, value := range []any{-5.0, math.Copysign(0, -1), strings.Repeat("x", MaxQueryBytes), nil} {
		if text, ok := InlineThis(query, map[string]any{"id": uint(7), "meta.v": value}); ok {
			t.Errorf("no literal can say %.20v, got %.60s", value, text)
		}
	}
}

// Every placeholder passes where a real value of a fitting kind would, and
// fails where no value of that name's kind could.
func TestBindThisPlaceholders(t *testing.T) {
	valid := []string{
		`type = note AND owner = $this.id`, `type = note AND name = $this.name`, `type = note AND created > $this.meta.due`,
		`type = resource AND fileSize > $this.meta.min`, `type = resource AND tags.count >= $this.meta.n`, `type = note AND shared = $this.meta.pub`,
		`type = group AND parent.name = $this.meta.p`, `type = resource AND category = $this.category`, `type = resource AND id IN ($this.id, $this.owner)`,
		`type = note GROUP BY name COUNT() HAVING COUNT() > $this.meta.n`, `type = note GROUP BY name MAX(created) HAVING MAX(created) > $this.meta.due`,
		`type = resource GROUP BY name COUNT() SUM(fileSize) HAVING SUM(fileSize) > $this.meta.n`, `name = $this.meta.x`,
		`type = note COUNT_IF(owner = $this.id) AS n`,
	}
	for _, query := range valid {
		q := mustParseThis(t, query)
		if err := BindThisPlaceholders(q); err != nil {
			t.Errorf("%s: %v", query, err)
		} else if err := Validate(q); err != nil {
			t.Errorf("%s: %v", query, err)
		}
	}
	for _, query := range []string{`type = note AND created > $this.id`, `type = resource AND fileSize > $this.name`, `type = note AND bogus = $this.id`, `type = note AND name = $this.title`} {
		q := mustParseThis(t, query)
		if err := BindThisPlaceholders(q); err == nil {
			err = Validate(q)
			if err == nil {
				t.Errorf("%s must be refused", query)
			}
		}
	}
}
