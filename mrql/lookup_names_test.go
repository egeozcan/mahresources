package mrql

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// mrqlRowNames runs a flat query and returns the names of its rows, sorted.
func mrqlRowNames(t *testing.T, db *gorm.DB, input string, opts TranslateOptions) string {
	t.Helper()
	q := parseValidated(t, input)
	built, err := TranslateWithOptions(q, db, opts)
	if err != nil {
		t.Fatalf("%s: %v", input, err)
	}
	var names []string
	if err := built.Pluck("name", &names).Error; err != nil {
		t.Fatalf("%s: %v", input, err)
	}
	if len(q.OrderBy) == 0 {
		sort.Strings(names)
	}
	return strings.Join(names, ",")
}

// seedCategoryNames adds the three name tables and gives some rows of the
// shared fixture a category. Groups: Vacation has none, Work is "Projects",
// Archive is "Über", Sub-Work is the category named "2", Photos has ID 2.
func seedCategoryNames(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, sql := range []string{
		`CREATE TABLE categories (id BIGINT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE resource_categories (id BIGINT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE note_types (id BIGINT PRIMARY KEY, name TEXT)`,
		`ALTER TABLE notes ADD COLUMN note_type_id BIGINT`,
		`INSERT INTO categories (id, name) VALUES (1, 'Projects'), (2, 'Places'), (3, 'Über'), (9, '2')`,
		`INSERT INTO resource_categories (id, name) VALUES (5, 'Photos'), (6, 'Scans')`,
		`INSERT INTO note_types (id, name) VALUES (1, 'Meeting'), (2, 'Interview'), (3, 'meeting')`,
		`UPDATE groups SET category_id = 1 WHERE id = 2`,
		`UPDATE groups SET category_id = 3 WHERE id = 3`,
		`UPDATE groups SET category_id = 9 WHERE id = 4`,
		`UPDATE groups SET category_id = 2 WHERE id = 5`,
		`UPDATE resources SET resource_category_id = 5 WHERE id IN (1, 2)`,
		`UPDATE resources SET resource_category_id = 6 WHERE id = 3`,
		`UPDATE notes SET note_type_id = 3 WHERE id = 1`,
		`UPDATE resources SET owner_id = 1 WHERE id = 1`,
		`UPDATE resources SET owner_id = 2 WHERE id = 3`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

var categoryNameCases = []struct{ query, want string }{
	// Numbers are IDs, and a negated ID leaves out rows without a category.
	{`type = group AND category = 1`, "Work"},
	{`type = group AND category != 1`, "Archive,Photos,Sub-Work"},
	{`type = group AND category NOT IN (1, 2)`, "Archive,Sub-Work"},
	{`type = group AND category > 1`, "Archive,Photos,Sub-Work"},
	// Names, in any case.
	{`type = resource AND category = "photos"`, "photo_album.png,sunset.jpg"},
	{`type = note AND noteType = "MEETING"`, "Meeting notes"},
	{`type = group AND category = "Über"`, "Archive"},
	{`type = group AND category IN ("Über", "projects")`, "Archive,Work"},
	{`type = group AND category = "nothing"`, ""},
	{`type = group AND category = ""`, ""},
	// Digits in quotes: the ID, or a category of that name.
	{`type = group AND category = "2"`, "Photos,Sub-Work"},
	{`type = group AND category != "2"`, "Archive,Vacation,Work"},
	{`type = group AND category = "99999999999999999999999"`, ""},
	// A negated name includes rows without a category, written either way.
	{`type = group AND category != "Projects"`, "Archive,Photos,Sub-Work,Vacation"},
	{`type = group AND NOT category = "Projects"`, "Archive,Photos,Sub-Work,Vacation"},
	{`type = group AND NOT category != "Projects"`, "Work"},
	{`type = group AND category !~ "p*"`, "Archive,Sub-Work,Vacation"},
	{`type = group AND NOT category ~ "p*"`, "Archive,Sub-Work,Vacation"},
	{`type = note AND noteType != "meeting"`, "Todo list"},
	{`type = group AND category ~ "p*"`, "Photos,Work"},
	{`type = group AND category ~ 2`, "Sub-Work"},
	// Lists may mix names and IDs.
	{`type = group AND category IN ("projects", 3)`, "Archive,Work"},
	{`type = group AND category NOT IN ("projects", 3)`, "Photos,Sub-Work,Vacation"},
	{`type = group AND NOT category IN ("projects", 3)`, "Photos,Sub-Work,Vacation"},
	{`type = group AND category IN ("2")`, "Photos,Sub-Work"},
	{`type = group AND category IS EMPTY`, "Vacation"},
	{`type = group AND category IS NOT EMPTY`, "Archive,Photos,Sub-Work,Work"},
	{`type = note AND noteType IS NULL`, "Todo list"},
	{`type = group AND (category = "Projects" OR name = "Vacation")`, "Vacation,Work"},
	// Traversals. Work and Photos belong to Vacation, Sub-Work to Work.
	{`type = group AND parent.category = "projects"`, "Sub-Work"},
	{`type = group AND parent.category != "projects"`, "Archive,Photos,Vacation,Work"},
	{`type = resource AND owner.category = "Projects"`, "report.pdf"},
	{`type = resource AND owner.category = "1"`, "report.pdf"},
	{`type = resource AND owner.category ~ "proj*"`, "report.pdf"},
	{`type = group AND children.category = "Places"`, "Vacation"},
	{`type = group AND children.category != "Places"`, "Archive,Photos,Sub-Work,Work"},
	{`type = group AND ancestors.category = "Projects"`, "Sub-Work"},
	{`type = group AND ancestors.category != "Projects"`, "Archive,Photos,Vacation,Work"},
	{`type = group AND descendants.category = "Projects"`, "Vacation"},
	{`type = group AND descendants.category ~ "proj*"`, "Vacation"},
	{`type = group AND children.parent.category = "Projects"`, "Work"},
}

func runCategoryNameCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedCategoryNames(t, db)
	for _, c := range categoryNameCases {
		// Looked up inside the query, and before it.
		for i, opts := range []TranslateOptions{{}, {FindIDs: dbFinder(db, nil)}} {
			if got := mrqlRowNames(t, db, c.query, opts); got != c.want {
				t.Errorf("%s, %d\n got %s\nwant %s", c.query, i, got, c.want)
			}
		}
	}

	// The list filter bar and COUNT_IF go through the same translation.
	q, err := ParseFilter(EntityGroup, `category = "Projects"`)
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := ApplyFilterWithOptions(q, db.Table("groups"), TranslateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := filtered.Pluck("name", &names).Error; err != nil || strings.Join(names, ",") != "Work" {
		t.Errorf("filter bar: %v, %v", names, err)
	}
	res, err := TranslateGroupBy(parseValidated(t, `type = group COUNT_IF(category = "Projects") AS n`), db, TranslateOptions{})
	if err != nil {
		t.Fatalf("COUNT_IF: %v", err)
	}
	if rows, _ := json.Marshal(res.Rows); string(rows) != `[{"n":1}]` {
		t.Errorf("COUNT_IF gave %s", rows)
	}
}

func TestCategoryNames(t *testing.T) {
	runCategoryNameCases(t, setupTestDB(t))
}

func TestCategoryNameErrors(t *testing.T) {
	for _, c := range []struct{ query, want string }{
		{`type = group AND category > "Photos"`, `category has no order by name; use = or IN with a name, or an ID with >`},
		{`type = note AND noteType BETWEEN "a" AND "b"`, `noteType has no order by name`},
		{`type = resource AND owner.category < "Photos"`, `owner.category has no order by name`},
		{`type = group AND ancestors.category >= "3"`, `ancestors.category has no order by name`},
		{`type = group AND category = true`, `category takes a name in quotes or a numeric ID`},
		{`type = group AND category IN ("a", -7d)`, `category takes a name in quotes or a numeric ID`},
		{`type = group AND parent.category = NOW()`, `parent.category takes a name in quotes or a numeric ID`},
		{`category = "Photos"`, `unknown or invalid field "category"`},
	} {
		q, err := Parse(c.query)
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if err := Validate(q); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s\n got %v\nwant %s", c.query, err, c.want)
		}
	}

	// A bound parameter is checked like a literal.
	q, err := Parse(`type = group AND category > $c`)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(q); err != nil {
		t.Fatalf("unbound: %v", err)
	}
	if err := BindParams(q, map[string]any{"c": "Photos"}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(q); err == nil || !strings.Contains(err.Error(), "no order by name") {
		t.Errorf("bound to a name: %v", err)
	}
	// Meta keys called category are ordinary meta keys.
	parseValidated(t, `type = resource AND owner.meta.category > "a" AND ancestors.meta.category = true`)
}
