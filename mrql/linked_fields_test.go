package mrql

import (
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// seedLinkedFields links report.pdf to both notes, so that two conditions can
// be met by different notes. sunset.jpg links Meeting notes; the other two
// resources link none. sunset.jpg is related to Vacation and report.pdf to
// Work, which also own them.
func seedLinkedFields(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedCategoryNames(t, db)
	for _, sql := range []string{
		`INSERT INTO resource_notes (resource_id, note_id) VALUES (3, 1)`,
		`UPDATE notes SET meta = '{"priority":"high","details":{"floor":2}}' WHERE id = 1`,
		`UPDATE notes SET owner_id = 1 WHERE id = 1`,
		`UPDATE notes SET owner_id = 2 WHERE id = 2`,
		`UPDATE resources SET owner_id = NULL WHERE id IN (2, 4)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

func runLinkedFieldCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedLinkedFields(t, db)
	const noNotes = "photo_album.png,untagged_file.txt"
	for _, c := range []struct{ query, want string }{
		{`type = resource AND notes.noteType = "Meeting"`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.noteType = 3`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.name = "todo LIST"`, "report.pdf"},
		{`type = resource AND notes.name ~ "meeting*"`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.tags = "document"`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.tags IN ("document", "video")`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.meta.priority = "low"`, "report.pdf"},
		{`type = resource AND notes.meta.details.floor = 2`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.meta.count > 5`, "report.pdf"},
		{`type = resource AND notes.created > -1d`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.noteType IN ("meeting", 2)`, "report.pdf,sunset.jpg"},
		{`type = resource AND groups.category = "Projects"`, "report.pdf"},
		{`type = resource AND group.name = "Vacation"`, "sunset.jpg"},

		// A negated condition: no linked item matches, and no link does too.
		{`type = resource AND notes.noteType != "Meeting"`, noNotes},
		{`type = resource AND NOT notes.noteType = "Meeting"`, noNotes},
		{`type = resource AND NOT notes.noteType != "Meeting"`, "report.pdf,sunset.jpg"},
		{`type = resource AND notes.name !~ "todo*"`, "photo_album.png,sunset.jpg,untagged_file.txt"},
		{`type = resource AND notes.tags != "document"`, noNotes},
		{`type = resource AND notes.meta.count != 7`, "photo_album.png,sunset.jpg,untagged_file.txt"},
		{`type = resource AND notes.noteType NOT IN ("meeting")`, noNotes},
		{`type = resource AND groups.category != "Projects"`, "photo_album.png,sunset.jpg,untagged_file.txt"},

		// Each condition looks for its own linked item.
		{`type = resource AND notes.noteType = "Meeting" AND notes.name = "Todo list"`, "report.pdf"},
		{`type = resource AND (notes.name = "Todo list" OR groups.name = "Vacation")`, "report.pdf,sunset.jpg"},

		// IS NULL also holds without a linked item, as for children.x.
		{`type = resource AND notes.noteType IS NULL`, "photo_album.png,report.pdf,untagged_file.txt"},
		{`type = resource AND notes.noteType IS NOT NULL`, "report.pdf,sunset.jpg"},
		{`type = resource AND NOT notes.noteType IS NULL`, "sunset.jpg"},
		{`type = resource AND notes.meta.count IS NOT NULL`, "report.pdf"},

		{`type = note AND resources.contentType ~ "image/*"`, "Meeting notes"},
		{`type = note AND resources.contentType !~ "image/*"`, "Todo list"},
		{`type = note AND resources.category = "Scans"`, "Meeting notes,Todo list"},
		{`type = note AND resources.fileSize >= 1000000`, "Meeting notes"},
		{`type = note AND groups.name = "work"`, "Todo list"},

		{`type = group AND notes.tags = "photo"`, "Vacation"},
		{`type = group AND resources.contentType = "application/pdf"`, "Work"},
		{`type = group AND ownResources.category = "Scans"`, "Work"},
		{`type = group AND ownResources.category != "Scans"`, "Archive,Photos,Sub-Work,Vacation"},
		// photo_album.png has no owner, which must not hide the groups.
		{`type = group AND ownResources.contentType !~ "image/*"`, "Archive,Photos,Sub-Work,Work"},
		{`type = group AND ownResources != "photo_album.png"`, "Archive,Photos,Sub-Work,Vacation,Work"},
		{`type = group AND ownNotes.noteType = 3`, "Vacation"},
		{`type = group AND ownNotes.noteType IS NULL`, "Archive,Photos,Sub-Work,Work"},
		{`type = group AND ownNotes.meta.priority = "low" ORDER BY ownNotes.count`, "Work"},
	} {
		if got := mrqlRowNames(t, db, c.query, TranslateOptions{}); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.query, got, c.want)
		}
	}

	res, err := TranslateGroupBy(parseValidated(t, `type = resource COUNT_IF(notes.noteType = "Meeting") AS n COUNT_IF(notes.noteType != "Meeting") AS other`), db, TranslateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rows, _ := json.Marshal(res.Rows); string(rows) != `[{"n":2,"other":2}]` {
		t.Errorf("COUNT_IF over a linked field: %s", rows)
	}
}

func TestLinkedFields(t *testing.T) {
	db := setupTestDB(t)
	runLinkedFieldCases(t, db)

	// A field of another entity's branch of an OR matches nothing and does not
	// fail the entity it is not read on.
	q := parseValidated(t, `(type = resource AND notes.name = "Todo list") OR (type = note AND resources.name = "sunset.jpg") OR (type = group AND ownNotes.name NOT IN ("Todo list"))`)
	for entity, want := range map[EntityType]string{EntityResource: "report.pdf", EntityNote: "Meeting notes", EntityGroup: "Archive,Photos,Sub-Work,Vacation"} {
		q.EntityType = entity
		built, err := Translate(q, db)
		if err != nil {
			t.Fatalf("%s: %v", entity, err)
		}
		var names []string
		if err := built.Order("name").Pluck("name", &names).Error; err != nil {
			t.Fatalf("%s: %v", entity, err)
		}
		if got := strings.Join(names, ","); got != want {
			t.Errorf("%s: got %s, want %s", entity, got, want)
		}
	}
}

func TestLinkedFieldTakesAParameter(t *testing.T) {
	db := setupTestDB(t)
	seedLinkedFields(t, db)
	q := parseValidated(t, `type = resource AND notes.name = $note`)
	if err := BindParams(q, map[string]interface{}{"note": "Todo list"}); err != nil {
		t.Fatal(err)
	}
	built, err := Translate(q, db)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := built.Pluck("name", &names).Error; err != nil || strings.Join(names, ",") != "report.pdf" {
		t.Errorf("got %v, %v", names, err)
	}
}

func TestLinkedFieldInAListFilter(t *testing.T) {
	db := setupTestDB(t)
	seedLinkedFields(t, db)
	q, err := ParseFilter(EntityResource, `notes.noteType = "Meeting"`)
	if err != nil {
		t.Fatal(err)
	}
	built, err := ApplyFilterWithOptions(q, db.Table("resources").Where("resources.id > ?", 1), TranslateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := built.Pluck("name", &names).Error; err != nil || strings.Join(names, ",") != "report.pdf" {
		t.Errorf("got %v, %v", names, err)
	}
}

func TestLinkedFieldErrors(t *testing.T) {
	for _, c := range []struct{ query, want string }{
		{`type = resource AND groups.owner.name = "x"`, "only one step is allowed after groups"},
		{`type = resource AND notes.owner.name = "x"`, "only one step is allowed after notes"},
		{`type = resource AND notes.tags.name = "x"`, `use notes.tags = "..."`},
		{`type = resource AND tags.name = "x"`, `use tags = "x"`},
		{`type = note AND tags.name ~ "x*"`, `use tags = "x"`},
		{`type = group AND tags.name IS NULL`, `use tags = "x"`},
		{`type = resource AND notes.owner = "x"`, "notes.owner is not supported"},
		{`type = resource AND groups.children = "x"`, "groups.children is not supported"},
		{`type = resource AND notes.shared = true`, "shared can only be tested on the note itself"},
		{`type = group AND ownNotes.shared IS NOT NULL`, "shared can only be tested on the note itself"},
		{`type = resource AND notes.shared IN ("a")`, "shared can only be tested on the note itself"},
		{`type = resource AND notes.category = 1`, `unknown field "category" in "notes.category": a note has no such field`},
		{`type = resource AND notes.type = "note"`, `unknown field "type"`},
		{`type = resource AND notes.meta = 1`, "notes.meta requires a key"},
		{`type = note AND resources.fileSize > "big"`, `field "fileSize" is numeric`},
		{`type = resource AND notes.noteType > "Meeting"`, "noteType"},
		{`type = resource AND notes.name IS EMPTY`, "use notes IS EMPTY, notes.name IS NULL"},
		{`type = resource AND notes.tags IS NULL`, "notes.tags IS NULL is not supported"},
		{`type = resource AND notes.tags > 1`, "only supports =, !=, ~, !~"},
		{`type = resource ORDER BY notes.name`, "can only be used in a filter; use notes.count"},
		{`type = resource GROUP BY notes.name COUNT()`, "can only be used in a filter; use notes.count"},
		{`type = group GROUP BY BIN(ownResources.fileSize, 10) COUNT()`, "not \"ownResources.fileSize\""},
		{`type = group SUM(ownResources.fileSize)`, "can only be used in a filter; use ownResources.count"},
		{`type = group AND groups.name = "x"`, `unknown or invalid field "groups"`},
		{`type = note AND ownNotes.name = "x"`, `unknown or invalid field "ownNotes"`},
		{`notes.name = "x"`, "notes.name requires an explicit entity type"},
		{`type = resource AND owner.notes.name = "x"`, "owner.notes.name"},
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

// TestLinkedSharedIsRefusedWithoutValidation: a caller that skips Validate must
// not reach the raw share token through a link.
func TestLinkedSharedIsRefusedWithoutValidation(t *testing.T) {
	db := setupTestDB(t)
	for _, query := range []string{
		`type = resource AND notes.shared = true`,
		`type = resource AND notes.shared IN ("a")`,
		`type = resource AND notes.shared IS NULL`,
		`type = resource AND notes.share_token = "a"`,
		`type = group AND ownNotes.share_token ~ "a*"`,
	} {
		q, err := Parse(query)
		if err != nil {
			t.Fatal(err)
		}
		q.EntityType = ExtractEntityType(q)
		if _, err := Translate(q, db); err == nil {
			t.Errorf("%s was translated", query)
		}
	}
}

func TestLinkedFieldHints(t *testing.T) {
	for _, c := range []struct{ query, want string }{
		{`type = group AND notes.name = "x"`, "notes.name looks at related notes; for notes in this group use ownNotes.name"},
		{`type = group AND NOT resources.category IN ("Photos")`, "resources.category looks at related resources; for resources in this group use ownResources.category"},
		{`type = group AND notes.name = "x" AND ownNotes.name = "x"`, ""},
		{`type = group AND ownNotes.name = "x"`, ""},
		{`type = resource AND notes.name = "x"`, ""},
	} {
		var got []string
		for _, h := range StaticHints(parseValidated(t, c.query)) {
			got = append(got, h.Message)
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s\n got %q\nwant %q", c.query, got, c.want)
		}
	}
}

func TestReadsLinkedRows(t *testing.T) {
	for name, want := range map[string]bool{
		"ownResources": true, "ownNotes": true, "ownNotes.count": true, "ownNotes.name": true,
		"notes.name": true, "resources.meta.k": true, "groups.tags": true, "group.category": true, "notes.count.x": true,
		"notes": false, "notes.count": false, "tags": false, "category": false, "owner.name": false,
		"meta.notes": false, "children.name": false,
	} {
		f := &FieldExpr{}
		for _, part := range strings.Split(name, ".") {
			f.Parts = append(f.Parts, Token{Type: TokenIdentifier, Value: part})
		}
		if got := ReadsLinkedRows(f); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	if ReadsLinkedRows(nil) {
		t.Error("nil field")
	}
}

func TestCompleterOffersLinkedFields(t *testing.T) {
	// The suggestions are whole paths; the lists below name the part after the dot.
	complete := func(query string) map[string]bool {
		values := map[string]bool{}
		for _, s := range Complete(query, len(query)) {
			values[s.Value[strings.IndexByte(s.Value, '.')+1:]] = true
		}
		return values
	}
	for _, c := range []struct {
		query      string
		want, deny []string
	}{
		{`type = resource AND notes.`, []string{"noteType", "name", "tags", "count", "meta."}, []string{"shared", "owner", "resources", "category"}},
		{`type = group AND ownResources.`, []string{"fileSize", "category", "tags", "count"}, []string{"notes", "similarImages"}},
		{`type = note AND groups.`, []string{"category", "url", "count"}, []string{"parent", "ownNotes"}},
		{`type = resource COUNT_IF(notes.`, []string{"noteType", "count"}, nil},
		{`type = resource GROUP BY notes.`, []string{"count"}, []string{"noteType", "name"}},
		{`type = resource ORDER BY notes.`, []string{"count"}, []string{"noteType", "name"}},
		{`type = resource AVG(notes.`, []string{"count"}, []string{"noteType", "name"}},
		{`type = resource AND tags.`, []string{"count"}, []string{"name"}},
	} {
		got := complete(c.query)
		for _, v := range c.want {
			if !got[v] {
				t.Errorf("%s: %s is not offered", c.query, v)
			}
		}
		for _, v := range c.deny {
			if got[v] {
				t.Errorf("%s: %s is offered", c.query, v)
			}
		}
	}
}
