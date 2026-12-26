package mrql

import (
	"reflect"
	"testing"
)

func TestNameRefs(t *testing.T) {
	type ref struct {
		kind NameKind
		name string
	}
	cases := []struct {
		query string
		want  []ref
	}{
		{`tags = "a" OR tags != "b"`, []ref{{NameTag, "a"}, {NameTag, "b"}}},
		{`type = resource AND tags IN ("a", "b") AND groups NOT IN ("c")`, []ref{{NameTag, "a"}, {NameTag, "b"}, {NameGroup, "c"}}},
		{`type = resource AND owner = "o" AND owner.name = "n" AND owner.tags = "t" AND owner.category = "c"`,
			[]ref{{NameGroup, "o"}, {NameGroup, "n"}, {NameTag, "t"}, {NameCategory, "c"}}},
		{`type = group AND parent.children.name = "p" AND ancestors.tags = "a" AND descendants.name != "d" AND children = "k"`,
			[]ref{{NameGroup, "p"}, {NameTag, "a"}, {NameGroup, "d"}, {NameGroup, "k"}}},
		{`(type = resource AND category = "r") OR (type = group AND category = "g") OR (type = note AND noteType = "n")`,
			[]ref{{NameResourceCategory, "r"}, {NameCategory, "g"}, {NameNoteType, "n"}}},
		{`NOT (type = resource AND category = "r")`, []ref{{NameResourceCategory, "r"}}},
		{`type = resource GROUP BY contentType COUNT_IF(tags = "x") HAVING COUNT_IF(owner = "y") > 1`,
			[]ref{{NameTag, "x"}, {NameGroup, "y"}}},
		{`type = note PERCENT_IF(noteType != "z")`, []ref{{NameNoteType, "z"}}},
		{`type = resource AND notes.noteType = "n" AND notes.name = "x" AND groups.category = "c" AND groups.name = "g"`,
			[]ref{{NameNoteType, "n"}, {NameCategory, "c"}, {NameGroup, "g"}}},
		{`type = group AND ownResources.category = "r" AND ownResources.tags = "t" AND ownNotes = "x" AND ownNotes.meta.category = "m"`,
			[]ref{{NameResourceCategory, "r"}, {NameTag, "t"}}},
		// Patterns, IDs, stored values, the entity's own name and values that
		// are not typed names.
		{`type = resource AND tags ~ "a*" AND name = "n" AND category = 3 AND category = "3"`, nil},
		{`type = resource AND owner.meta.name = "m" AND meta.tags = "m" AND owner.name ~ "x" AND owner = 5`, nil},
		{`type = resource AND tags = $t AND tags = ""`, nil},
	}
	for _, c := range cases {
		q, err := Parse(c.query)
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if err := Validate(q); err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		var got []ref
		for _, r := range NameRefs(q) {
			got = append(got, ref{r.Kind, r.Name})
			if literal := c.query[r.Pos : r.Pos+r.Length]; literal != `"`+r.Name+`"` {
				t.Errorf("%s: %q is placed at %s", c.query, r.Name, literal)
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %v\nwant %v", c.query, got, c.want)
		}
	}
}
