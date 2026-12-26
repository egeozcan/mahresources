package mrql

import (
	"slices"
	"strings"
	"testing"
)

// accept applies a suggestion at the "|" of query as the clients do.
func accept(t *testing.T, query string, s Suggestion) string {
	t.Helper()
	cut := strings.Index(query, "|")
	text := query[:cut] + query[cut+1:]
	from, to := cut, cut
	if s.From != nil {
		from, to = byteOffset(text, *s.From), byteOffset(text, *s.To)
	} else {
		for from > 0 && (isWordChar(text[from-1]) || text[from-1] == '.') {
			from--
		}
	}
	return text[:from] + s.Value + text[to:]
}

func valuesAt(t *testing.T, query string) []string {
	t.Helper()
	c, _ := completeAtMark(t, query)
	var values []string
	for _, s := range c.Suggestions {
		values = append(values, s.Value)
	}
	return values
}

// After SCOPE both readings are possible only at the start of a query.
func TestCompleteAfterScope(t *testing.T) {
	operators := []string{"=", "!=", "IN", "NOT IN"}
	for _, c := range []struct {
		query string
		want  []string // the static list
		names bool
		also  string
	}{
		{`type = note AND scope |`, operators, false, ""},
		{`type = note OR scope |`, operators, false, ""},
		{`NOT scope |`, operators, false, ""},
		{`type = note AND (scope |`, operators, false, ""},
		{`type = resource COUNT_IF(scope |`, operators, false, ""},
		{`type = note AND scope n|`, []string{"NOT IN"}, false, ""},
		{`type = note AND scope "Ac|"`, nil, false, ""},
		{`type = note AND scope = |`, []string{`"group name"`}, true, ""},
		{`type = note AND scope NOT IN (|`, []string{`"group name"`}, true, ""},
		{`scope |`, append(slices.Clone(operators), `"group name"`), true, "operator"},
		{`scope i|`, []string{"IN"}, true, "operator"},
		{`scope "Ac|"`, nil, true, ""},
		{`type = note SCOPE |`, []string{`"group name"`}, true, ""},
	} {
		got, _ := completeAtMark(t, c.query)
		if values := valuesAt(t, c.query); !slices.Equal(values, c.want) {
			t.Errorf("%s: offered %q, want %q", c.query, values, c.want)
		}
		if names := got.Wanted != nil; names != c.names {
			t.Errorf("%s: names wanted: %v, want %v", c.query, names, c.names)
		} else if names && got.Wanted.Also != c.also {
			t.Errorf("%s: also %q, want %q", c.query, got.Wanted.Also, c.also)
		}
	}
	if c, _ := completeAtMark(t, `type = note SCOPE |`); !c.Wanted.ScopeClause {
		t.Error("a name after a finished filter belongs to the clause")
	}
	if c, _ := completeAtMark(t, `scope |`); c.Wanted.ScopeClause {
		t.Error("at the start scope can be a condition")
	}
}

func TestCompleteLinkedFieldsAsPaths(t *testing.T) {
	for query, want := range map[string]string{
		`type = resource AND groups.|`:              "groups.category",
		`type = resource AND groups.cat|`:           "groups.category",
		`type = note AND resources.con|`:            "resources.contentType",
		`type = group AND ownNotes.no| = "Meeting"`: "ownNotes.noteType",
		`type = note AND owner.parent.na|`:          "owner.parent.name",
		`type = resource AND tags.c|`:               "tags.count",
		`type = note GROUP BY created.|`:            "created.month",
		`type = note AND name = "Ü" OR notes.no|`:   "",
	} {
		c, text := completeAtMark(t, query)
		i := slices.IndexFunc(c.Suggestions, func(s Suggestion) bool { return s.Value == want })
		if want == "" {
			if len(c.Suggestions) != 0 {
				t.Errorf("%s: offered %v", query, c.Suggestions)
			}
			continue
		}
		if i < 0 || c.Suggestions[i].From == nil {
			t.Errorf("%s: no %s with a range in %v", query, want, c.Suggestions)
			continue
		}
		s := c.Suggestions[i]
		replaced := text[byteOffset(text, *s.From):byteOffset(text, *s.To)]
		if root, _, _ := strings.Cut(want, "."); !strings.HasPrefix(replaced, root+".") {
			t.Errorf("%s: replaces %q", query, replaced)
		}
	}
	// The order is the field table's, not a map's.
	first := valuesAt(t, `type = note AND owner.|`)
	for range 20 {
		if again := valuesAt(t, `type = note AND owner.|`); !slices.Equal(first, again) {
			t.Fatalf("the order changes: %v, %v", first, again)
		}
	}
}

func TestCompleteUnquotedValues(t *testing.T) {
	for query, want := range map[string][]string{
		`type = note AND created = T|`:                      {"TODAY()", "TOMORROW()", "THIS_WEEK()", "THIS_MONTH()", "THIS_YEAR()"},
		`type = note AND endDate <= LAST|`:                  {"LAST_WEEK()", "LAST_MONTH()", "LAST_YEAR()"},
		`meta.due < now|`:                                   {"NOW()"},
		`created IN (YES|`:                                  {"YESTERDAY()"},
		`created NOT BETWEEN YES|`:                          {"YESTERDAY()"},
		`type = note AND created BETWEEN -7d AND no|`:       {"NOW()"},
		`type = resource AND owner.created > NO| AND id=1`:  {"NOW()"},
		`type = re|`:                                        {"resource"},
		`type = resource|`:                                  nil,
		`type = note AND created = tag|`:                    nil,
		`type = note AND created BETWEEN -7d |`:             {"AND"},
		`type = resource AND created ~ T|`:                  nil,
		`type = note AND (name = "a" AND created BETWEEN |`: valuesAt(t, `created > |`),
	} {
		if got := valuesAt(t, query); !slices.Equal(got, want) {
			t.Errorf("%s: offered %q, want %q", query, got, want)
		}
	}
	for _, query := range []string{`type = resource |`, `type = resource A|`, `meta.flag = true |`, `tags = "x" a|`} {
		got := valuesAt(t, query)
		if !slices.Contains(got, "AND") || slices.Contains(got, "=") || slices.Contains(got, "ancestors.name") {
			t.Errorf("%s: offered %q after a finished condition", query, got)
		}
	}
	c, _ := completeAtMark(t, `meta.due = T|`)
	if c.Wanted == nil || c.Wanted.Also != "function" || c.Wanted.Written != "T" {
		t.Errorf("wanted = %+v", c.Wanted)
	}
}

// Every path offered after a dot is one the validator accepts.
func TestCompletePathsAreValid(t *testing.T) {
	for _, query := range []string{
		`type = resource AND owner.|`, `type = resource AND groups.|`, `type = resource AND notes.|`, `type = resource AND tags.|`,
		`type = resource AND ancestors.|`, `type = note AND owner.parent.|`, `type = note AND resources.|`,
		`type = group AND children.|`, `type = group AND parent.|`, `type = group AND parent.children.|`, `type = group AND ownResources.|`,
		`type = group AND descendants.|`, `type = resource AND owner.tags.|`,
		`type = note ORDER BY owner.|`, `type = note GROUP BY owner.|`, `type = group ORDER BY children.|`,
	} {
		c, _ := completeAtMark(t, query)
		for _, s := range c.Suggestions {
			switch {
			case strings.HasSuffix(s.Value, ".parent"), strings.HasSuffix(s.Value, ".children"), strings.HasSuffix(s.Value, "."):
				continue // leads on to another part
			}
			got := accept(t, query, s)
			if strings.Contains(query, " BY ") {
				if strings.Contains(query, "GROUP") {
					got += " COUNT()"
				}
			} else if strings.HasSuffix(s.Value, ".count") || strings.HasSuffix(s.Value, ".width") {
				got += " > 1"
			} else if strings.HasSuffix(s.Value, "ed") || strings.HasSuffix(s.Value, "Date") {
				got += " > -1d"
			} else {
				got += ` = "1"`
				if field := s.Value[strings.LastIndexByte(s.Value, '.')+1:]; field == "id" || field == "fileSize" || field == "height" {
					got = strings.ReplaceAll(got, `"1"`, "1")
				}
			}
			q, err := Parse(got)
			if err == nil {
				err = Validate(q)
			}
			if err != nil {
				t.Errorf("%s: %v", got, err)
			}
		}
	}
}

// Letters directly behind a number are its unit, not the start of a word.
func TestCompleteNothingInAUnit(t *testing.T) {
	for _, query := range []string{
		`type = note AND created > -1m|`, `type = note AND created > -1mo|`, `type = note AND created > -30x|`,
		`type = resource AND fileSize > 5m|`, `type = resource AND fileSize > 5mb|`, `type = resource AND fileSize > 1.5g|`,
		`type = resource AND fileSize IN (5m|`, `type = note LIMIT 5a|`,
	} {
		if c, _ := completeAtMark(t, query); len(c.Suggestions) != 0 || c.Wanted != nil {
			t.Errorf("%s: offered %v, wanted %+v", query, c.Suggestions, c.Wanted)
		}
	}
	for _, query := range []string{`type = note AND created > -1m |`, `type = note AND created > -1m a|`, `type = resource AND fileSize > 5|`} {
		if got := valuesAt(t, query); !slices.Contains(got, "AND") {
			t.Errorf("%s: offered %q, want AND", query, got)
		}
	}
	if c, _ := completeAtMark(t, `type = note AND name = "5m|"`); len(c.Suggestions) != 0 && c.Suggestions[0].Type != "value" {
		t.Errorf("a digit in a text is no number: %v", c.Suggestions)
	}
}

func TestNoteTypeNamesNeedAType(t *testing.T) {
	if c, _ := completeAtMark(t, `noteType = |`); c.Wanted != nil {
		t.Errorf("wanted = %+v without a type", c.Wanted)
	}
}
