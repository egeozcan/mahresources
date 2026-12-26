package mrql

import (
	"slices"
	"strings"
	"testing"
)

// Every field of every entity is a column, except the two a query can only
// test, and every relation has a link to read its list from. A field added to
// fields.go is covered without a change here.
func TestEveryFieldIsAColumn(t *testing.T) {
	own := map[EntityType][]FieldDef{EntityResource: resourceFields, EntityNote: noteFields, EntityGroup: groupFields}
	for entityType, fields := range own {
		names := ColumnNames(entityType)
		for _, field := range append(append([]FieldDef{}, commonFields...), fields...) {
			columns, err := ParseColumns(field.Name, entityType)
			if field.Name == "similarImages" || field.Name == "shared" {
				if err == nil || slices.Contains(names, field.Name) {
					t.Errorf("%s: %s should not be a column", entityType, field.Name)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %s: %v", entityType, field.Name, err)
				continue
			}
			if !slices.Contains(names, field.Name) {
				t.Errorf("%s: %s is missing from the listed columns", entityType, field.Name)
			}
			if got, ok := columns[0].FieldOn(entityType); !ok || got != field {
				t.Errorf("%s: %s shows %+v", entityType, field.Name, got)
			}
			if columns[0].Kind != ColumnList {
				continue
			}
			link, ok := LookupRelationLink(entityType, field.Name)
			if !ok || link.Table == "" || link.EntityColumn == "" || link.RelatedTable == "" || link.RelatedColumn == "" {
				t.Errorf("%s: no link reads the list of %s: %+v", entityType, field.Name, link)
			}
			counts, err := ParseColumns(field.Name+".count", entityType)
			if err != nil || counts[0].Kind != ColumnCount || counts[0].Field != field.Name {
				t.Errorf("%s: %s.count: %+v, %v", entityType, field.Name, counts, err)
			}
		}
	}
}

func TestParseColumns(t *testing.T) {
	columns, err := ParseColumns(" name, startDate ,meta.status, meta.address.city,owner,noteType, tags, tags.count, type,fileSize", EntityNote, EntityResource)
	if err != nil {
		t.Fatal(err)
	}
	want := []Column{
		{"name", "name", ColumnValue}, {"startDate", "startDate", ColumnDate},
		{"meta.status", "status", ColumnMeta}, {"meta.address.city", "address.city", ColumnMeta},
		{"owner", "owner", ColumnRecord}, {"noteType", "noteType", ColumnRecord},
		{"tags", "tags", ColumnList}, {"tags.count", "tags", ColumnCount}, {"type", "type", ColumnType},
		{"fileSize", "fileSize", ColumnValue},
	}
	for i := range want {
		if columns[i] != want[i] {
			t.Errorf("column %d: %+v, want %+v", i, columns[i], want[i])
		}
	}
	if _, ok := columns[1].FieldOn(EntityResource); ok {
		t.Error("a resource has no startDate")
	}
}

func TestParseColumnsProblems(t *testing.T) {
	cases := map[string]string{
		"startdate":                          `"startdate" is not a column; did you mean "startDate"?`,
		"createdAt":                          `did you mean "created"?`,
		"tag":                                `did you mean "tags"?`,
		"owner.name":                         `did you mean "owner"?`,
		"fileSize":                           `"fileSize" is not a column; a column is type, meta.<path> or a field of the query: type, id, name,`,
		"shared":                             `"shared" is not a column`,
		"meta.":                              `"meta." is not a column`,
		"meta.a..b":                          `"meta.a..b" is not a column`,
		"parent":                             `"parent" is not a column`,
		"name,":                              "empty column name",
		"":                                   "empty column name",
		strings.Repeat("name,", 12) + "name": "at most 12 columns, not 13",
	}
	for spec, want := range cases {
		if _, err := ParseColumns(spec, EntityNote); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %s", spec, err, want)
		}
	}
	if _, err := ParseColumns(strings.TrimSuffix(strings.Repeat("name,", 12), ","), EntityNote); err != nil {
		t.Errorf("12 columns: %v", err)
	}
}

func TestCheckColumnsFollowsTheQuery(t *testing.T) {
	cases := []struct{ query, spec, problem string }{
		{`type = note`, "startDate", ""},
		{`type = note`, "fileSize", `"fileSize" is not a column`},
		{`name ~ "a"`, "fileSize, startDate, parent", ""},
		{`type = note GROUP BY owner`, "startDate", ""},
		{`type = resource GROUP BY contentType COUNT() SUM(fileSize)`, "sum_fileSize, contentType", ""},
		{`type = resource GROUP BY contentType COUNT()`, "counts", `did you mean "count"?`},
		{`type = resource GROUP BY contentType COUNT()`, "name", `"name" is not a column; this query returns contentType, count`},
	}
	for _, c := range cases {
		q, err := Parse(c.query)
		if err != nil {
			t.Fatal(err)
		}
		err = CheckColumns(c.spec, q)
		if c.problem == "" && err != nil || c.problem != "" && (err == nil || !strings.Contains(err.Error(), c.problem)) {
			t.Errorf("%s with %s: %v, want %q", c.query, c.spec, err, c.problem)
		}
	}
}
