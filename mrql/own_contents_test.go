package mrql

import (
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// seedOwnContents sets the owners of the shared fixture. Vacation (1) owns
// sunset.jpg and photo_album.png and relates to sunset.jpg; Work (2, a child of
// Vacation) owns report.pdf and both notes and relates to report.pdf; Archive
// (3), Sub-Work (4) and Photos (5) own nothing. Archive relates to report.pdf
// without owning it.
func seedOwnContents(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, sql := range []string{
		`UPDATE resources SET owner_id = 1 WHERE id IN (1, 2)`,
		`UPDATE resources SET owner_id = 2 WHERE id = 3`,
		`UPDATE resources SET owner_id = NULL WHERE id = 4`,
		`UPDATE notes SET owner_id = 2`,
		`INSERT INTO groups_related_resources (resource_id, group_id) VALUES (3, 3)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

func runOwnContentsCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedOwnContents(t, db)
	for _, c := range []struct{ query, want string }{
		{`type = group AND ownResources IS EMPTY`, "Archive,Photos,Sub-Work"},
		{`type = group AND ownResources IS NOT EMPTY`, "Vacation,Work"},
		{`type = group AND ownResources IS EMPTY AND ownNotes IS EMPTY AND children IS EMPTY`, "Archive,Photos,Sub-Work"},
		{`type = group AND resources IS EMPTY`, "Photos,Sub-Work"}, // the related ones
		{`type = group AND ownResources = "REPORT.pdf"`, "Work"},
		{`type = group AND ownResources = 3`, "Work"},
		{`type = group AND ownResources != "report.pdf"`, "Archive,Photos,Sub-Work,Vacation"},
		{`type = group AND ownResources != 3`, "Archive,Photos,Sub-Work,Vacation"},
		{`type = group AND NOT ownResources = "report.pdf"`, "Archive,Photos,Sub-Work,Vacation"},
		{`type = group AND ownResources ~ "sunset*"`, "Vacation"},
		{`type = group AND ownResources !~ "sunset*"`, "Archive,Photos,Sub-Work,Work"},
		{`type = group AND ownNotes ~ "meeting"`, "Work"},
		{`type = group AND ownResources IN ("sunset.jpg", "report.pdf")`, "Vacation,Work"},
		{`type = group AND ownResources IN ("sunset.jpg", 3)`, "Vacation,Work"},
		{`type = group AND ownResources IN (3, 4)`, "Work"},
		{`type = group AND ownResources NOT IN ("sunset.jpg")`, "Archive,Photos,Sub-Work,Work"},
		{`type = group AND ownResources.count = 2`, "Vacation"},
		{`type = group AND ownNotes.count >= 2`, "Work"},
		{`type = group AND ownResources.count = 0`, "Archive,Photos,Sub-Work"},
		{`type = group ORDER BY ownResources.count DESC, name ASC`, "Vacation,Work,Archive,Photos,Sub-Work"},
		{`type = group AND (ownNotes.count > 0 OR ownResources = "sunset.jpg")`, "Vacation,Work"},
	} {
		if got := mrqlRowNames(t, db, c.query, TranslateOptions{}); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.query, got, c.want)
		}
	}

	for _, c := range []struct{ query, want string }{
		{`type = group GROUP BY ownResources.count COUNT() ORDER BY ownResources.count ASC`, `[{"count":3,"ownResources.count":0},{"count":1,"ownResources.count":1},{"count":1,"ownResources.count":2}]`},
		{`type = group GROUP BY ownNotes COUNT() ORDER BY count DESC`, `[{"count":4,"ownNotes":null},{"count":1,"ownNotes":"Meeting notes"},{"count":1,"ownNotes":"Todo list"}]`},
		{`type = group MAX(ownResources.count) AS most COUNT_IF(ownNotes IS NOT EMPTY) AS with_notes`, `[{"most":2,"with_notes":1}]`},
	} {
		res, err := TranslateGroupBy(parseValidated(t, c.query), db, TranslateOptions{})
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		rows, _ := json.Marshal(res.Rows)
		if string(rows) != c.want && !sameRowsAnyTie(string(rows), c.want) {
			t.Errorf("%s\n got %s\nwant %s", c.query, rows, c.want)
		}
	}
}

// sameRowsAnyTie compares two JSON row lists that may differ in the order of
// rows with an equal sort key.
func sameRowsAnyTie(a, b string) bool {
	split := func(s string) map[string]int {
		n := map[string]int{}
		for _, row := range strings.Split(strings.Trim(s, "[]"), "},{") {
			n[strings.Trim(row, "{}")]++
		}
		return n
	}
	x, y := split(a), split(b)
	for k, v := range x {
		if y[k] != v {
			return false
		}
	}
	return len(x) == len(y)
}

func TestOwnContents(t *testing.T) {
	runOwnContentsCases(t, setupTestDB(t))
}

// TestOwnContentsConfined: with a visible root, only rows of the subtree count.
// The groups themselves are filtered by the caller's scope.
func TestOwnContentsConfined(t *testing.T) {
	db := setupTestDB(t)
	seedOwnContents(t, db)
	opts := TranslateOptions{VisibleRootID: 2, ScopeGroupID: 2}
	for _, c := range []struct{ query, want string }{
		{`type = group AND ownResources IS NOT EMPTY`, "Work"},
		{`type = group AND ownResources IS EMPTY`, "Sub-Work"},
		{`type = group ORDER BY ownResources.count DESC, name`, "Work,Sub-Work"},
	} {
		if got := mrqlRowNames(t, db, c.query, opts); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.query, got, c.want)
		}
	}
}

func TestOwnContentsErrors(t *testing.T) {
	for _, c := range []struct{ query, want string }{
		{`type = group ORDER BY ownResources`, "sort by ownResources.count"},
		{`type = group ORDER BY tags DESC`, "sort by tags.count"},
		{`type = group AND ownResources > 3`, "only supports =, !=, ~, !~"},
		{`type = group AND ownResources IS NULL`, `use "ownResources IS EMPTY"`},
		{`type = group AND ownResources.count IN (1, 2)`, "only supports comparison operators"},
		{`type = group COUNT(ownNotes)`, "COUNT(ownNotes.count)"},
		{`type = resource AND ownNotes IS EMPTY`, `unknown or invalid field "ownNotes"`},
		{`ownNotes IS EMPTY`, `unknown or invalid field "ownNotes"`},
	} {
		q, err := Parse(c.query)
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if err := Validate(q); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s\n got %v\nwant %s", c.query, err, c.want)
		}
	}
}

func TestRelatedNotOwnHints(t *testing.T) {
	for _, c := range []struct {
		query string
		want  []string
	}{
		{`type = group AND resources IS EMPTY`, []string{"resources looks at related resources only; for resources owned by the group use ownResources"}},
		{`type = group AND notes IS NOT EMPTY`, []string{"notes looks at related notes only; for notes owned by the group use ownNotes"}},
		{`type = group AND resources.count >= 100 ORDER BY resources.count DESC`, []string{"resources.count counts related resources only; for resources owned by the group use ownResources.count"}},
		{`type = group ORDER BY notes.count DESC`, []string{"notes.count counts related notes only; for notes owned by the group use ownNotes.count"}},
		{`type = group GROUP BY notes.count COUNT()`, []string{"notes.count counts related notes only; for notes owned by the group use ownNotes.count"}},
		{`type = group AVG(notes.count) COUNT_IF(resources IS EMPTY)`, []string{
			"notes.count counts related notes only; for notes owned by the group use ownNotes.count",
			"resources looks at related resources only; for resources owned by the group use ownResources"}},
		{`(type = group AND resources IS EMPTY) OR (type = note AND resources IS EMPTY)`, []string{"resources looks at related resources only; for resources owned by the group use ownResources"}},
		// Not a mistake: another entity, a named item, or both fields in use.
		{`type = note AND resources IS EMPTY`, nil},
		{`type = resource AND notes.count > 1`, nil},
		{`type = group AND resources = "a.pdf"`, nil},
		{`type = group AND ownResources IS EMPTY AND ownNotes.count = 0`, nil},
		{`type = group AND resources IS EMPTY AND ownResources IS EMPTY`, nil},
	} {
		hints := StaticHints(parseValidated(t, c.query))
		var got []string
		for _, h := range hints {
			got = append(got, h.Message)
			name, _, _ := strings.Cut(h.Message, " ")
			if at := c.query[h.Pos : h.Pos+h.Length]; at != name {
				t.Errorf("%s: hint %q points at %q", c.query, h.Message, at)
			}
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s\n got %q\nwant %q", c.query, got, c.want)
		}
	}

	// A list filter has no type in its text.
	q, err := ParseFilter(EntityGroup, `resources IS EMPTY`)
	if err != nil {
		t.Fatal(err)
	}
	if len(StaticHints(q)) != 1 {
		t.Error("no hint for a list filter")
	}
}

func TestCompleterLabelsOwnAndRelated(t *testing.T) {
	labels := map[string]string{}
	at := map[string]int{}
	query := `type = group AND `
	for i, s := range Complete(query, len(query)) {
		labels[s.Value], at[s.Value] = s.Label, i
	}
	for value, want := range map[string]string{
		"ownResources": "resources in this group", "ownNotes": "notes in this group",
		"resources": "related resources", "notes": "related notes",
		"ownResources.count": "number of resources in this group", "resources.count": "number of related resources",
	} {
		if labels[value] != want {
			t.Errorf("%s is labelled %q, want %q", value, labels[value], want)
		}
	}
	if at["ownResources"] > at["resources"] || at["ownNotes"] > at["notes"] {
		t.Error("the own fields must come before the related ones")
	}
}
