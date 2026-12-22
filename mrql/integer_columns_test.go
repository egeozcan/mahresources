package mrql

import (
	"math"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// seedIntegerColumns adds to the linked field data an owner and a category with
// the ID 2 beside the ones with 1 and 3, so that a fraction cut to 2 shows.
func seedIntegerColumns(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedLinkedFields(t, db)
	for _, sql := range []string{
		`UPDATE resources SET resource_category_id = 2, file_size = 2 WHERE id = 2`,
		`UPDATE resources SET file_size = 3 WHERE id = 3`,
		`UPDATE resources SET resource_category_id = NULL WHERE id = 4`,
		`INSERT INTO resource_notes (resource_id, note_id) VALUES (2, 2)`,
		`INSERT INTO tags (id, name, created_at, updated_at) VALUES (40, '2.5', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO resource_tags (resource_id, tag_id) VALUES (4, 40)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

// The seeded resources: 1 has category 5, 1024000 bytes, owner 1 and note 1;
// 2 category 2, 2 bytes and note 2; 3 category 6, 3 bytes, owner 2 and both
// notes; 4 no category, 100 bytes and no note.
func runIntegerColumnCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	seedIntegerColumns(t, db)
	params := map[string]any{"half": 2.5, "huge": 1e30, "neg": -1e30, "big": 9223372036854775807.0, "date": "-7d"}
	this := map[string]any{"meta.half": 2.5}
	none, all := []uint(nil), []uint{1, 2, 3, 4}
	for _, c := range []struct {
		filter string
		want   []uint
	}{
		{`category = 2.5`, none},
		{`category = 2`, []uint{2}},
		{`category = $half`, none},
		{`category = $this.meta.half`, none},
		{`category != 2.5`, []uint{1, 2, 3}}, // a row without a category stays out
		{`NOT category = 2.5`, []uint{1, 2, 3}},
		{`NOT category != 2.5`, none},
		{`category < 2.5`, []uint{2}},
		{`category <= 2.5`, []uint{2}},
		{`category > 2.5`, []uint{1, 3}},
		{`category >= 2.5`, []uint{1, 3}},
		{`category BETWEEN 1.5 AND 2.5`, []uint{2}},
		{`category = 99999999999999999999`, none},
		{`category != $huge`, []uint{1, 2, 3}},
		{`category < $huge`, []uint{1, 2, 3}},
		{`category > $huge`, none},
		{`category > $neg`, []uint{1, 2, 3}},
		{`category <= $neg`, none},
		{`category < $big`, []uint{1, 2, 3}},
		{`category IN (2.5)`, none},
		{`category IN (2.5, 5)`, []uint{1}},
		{`category IN (2.5, "Scans")`, []uint{3}},
		{`category IN ($huge, "Scans")`, []uint{3}},
		{`category NOT IN (2.5)`, []uint{1, 2, 3}},
		{`category NOT IN ($huge, "Scans")`, []uint{1, 2, 4}},
		{`fileSize = 2.5`, none},
		{`fileSize < 2.5`, []uint{2}},
		{`fileSize >= 2.5`, []uint{1, 3, 4}},
		{`fileSize IN (2.5, 3)`, []uint{3}},
		{`fileSize NOT IN (2.5, 3)`, []uint{1, 2, 4}},
		{`fileSize NOT IN ($huge)`, all},
		{`owner = 2.5`, none},
		{`owner = $huge`, none},
		{`owner != 2.5`, []uint{1, 3}},
		{`owner ~ 2`, []uint{3}},
		{`owner !~ 2`, []uint{1}},
		{`owner !~ 2.5`, []uint{1, 3}},
		{`owner.id = 2.5`, none},
		{`owner.id < 2.5`, []uint{1, 3}},
		{`owner.id > 1.5`, []uint{3}},
		{`notes = 2.5`, none},
		{`notes = $huge`, none},
		{`notes != 2.5`, all},
		{`notes.id = 2.5`, none},
		{`notes.id = $huge`, none},
		{`notes.id != 2.5`, all},
		{`notes.id < 2.5`, []uint{1, 2, 3}},
		{`notes.id > 1.5`, []uint{2, 3}},
		{`notes.id IN (2.5, $huge)`, none},
		{`notes.id NOT IN (2.5)`, all},
		{`notes.id IN (2.5, 2)`, []uint{2, 3}},
		// A number that is no ID is a name in a list.
		{`tags IN (99999999999999999999)`, none},
		{`tags IN ($huge)`, none},
		{`tags IN (2.5)`, []uint{4}},
		{`tags NOT IN ($huge)`, all},
		// Text in a list of the entity's own number.
		{`id IN ("1", " 2 ", "3.0")`, []uint{1, 2, 3}},
		{`id IN ("x", "2.5", "", 4)`, []uint{4}},
		{`id IN ("x")`, none},
		{`id NOT IN ("x")`, all},
		{`id NOT IN ("x", "1")`, []uint{2, 3, 4}},
		{`id IN (true)`, []uint{1}},
		{`id IN (NOW())`, none},
		{`id NOT IN ($date)`, all},
		{`owner.id = "2"`, []uint{3}},
		{`owner.id = "x"`, none},
		{`owner.id < "x"`, []uint{1, 3}},
		// A pattern reads the entity's own number or date as text.
		{`fileSize ~ 2`, []uint{1, 2}},
		{`fileSize !~ 2`, []uint{3, 4}},
		{`owner.id ~ "2*"`, []uint{3}},
		{`created ~ "20*"`, all},
		{`owner.created !~ "20*"`, []uint{2, 4}},
	} {
		q := bindAll(t, `type = resource AND `+c.filter, this, params)
		if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.filter, got, c.want)
		}
	}
	for having, want := range map[string]int{
		`COUNT() = 2.5`: 0, `COUNT() < 1.5`: 4, `COUNT() > 0.5`: 4, `MIN(fileSize) < 2.5`: 1, `SUM(fileSize) >= $huge`: 0,
	} {
		q := bindAll(t, `type = resource GROUP BY id COUNT() HAVING `+having, nil, params)
		if err := Validate(q); err != nil {
			t.Fatalf("%s: %v", having, err)
		}
		q.EntityType = EntityResource
		result, err := TranslateGroupBy(q, db.Session(&gorm.Session{NewDB: true}), TranslateOptions{})
		if err != nil {
			t.Fatalf("%s: %v", having, err)
		}
		if len(result.Rows) != want {
			t.Errorf("HAVING %s: got %v, want %d rows", having, result.Rows, want)
		}
	}
}

func TestIntegerColumns(t *testing.T) { runIntegerColumnCases(t, setupTestDB(t)) }

// The same for the relations between groups.
func runIntegerParentCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	for filter, want := range map[string]string{
		`parent = 1.5`:                                    "",
		`parent != 1.5`:                                   "Photos,Sub-Work,Work",
		`children = 2.5`:                                  "",
		`children.id < 4.5`:                               "Vacation,Work",
		`descendants.id = 4.5`:                            "",
		`descendants.id > 4.5`:                            "Vacation",
		`ownResources = 1.5`:                              "",
		`ownResources.fileSize = 0.5`:                     "",
		`ownResources.fileSize > 0.5`:                     "Vacation,Work",
		`ownResources.width IN (0.5)`:                     "",
		`ownResources != 99999999999999999999 AND id = 1`: "Vacation",
	} {
		if got := mrqlRowNames(t, db, `type = group AND `+filter, TranslateOptions{}); got != want {
			t.Errorf("%s: got %q, want %q", filter, got, want)
		}
	}
}

func TestIntegerParents(t *testing.T) { runIntegerParentCases(t, setupTestDB(t)) }

func TestIntegerPlace(t *testing.T) {
	for _, c := range []struct {
		val   any
		n     int64
		exact bool
	}{
		{int64(7), 7, true}, {5.0, 5, true}, {-2.5, -3, false}, {0.5, 0, false},
		{math.Ldexp(1, 63), math.MaxInt64, false}, {-math.Ldexp(1, 63), math.MinInt64, true}, {-1e30, math.MinInt64, false},
		{"9007199254740993", 9007199254740993, true}, {"1e2", 100, true}, {"0x1p4", math.MaxInt64, false}, {"inf", math.MaxInt64, false}, {"nan", math.MaxInt64, false},
		{true, 1, true}, {false, 0, true},
	} {
		if n, exact := integerPlace(c.val); n != c.n || exact != c.exact {
			t.Errorf("%#v: got %d, %v", c.val, n, exact)
		}
	}
}

// A linked field takes in a list what it takes with =, and no pattern on a
// number or a date.
func TestLinkedFieldKinds(t *testing.T) {
	for _, c := range []struct{ filter, want string }{
		{`notes.id IN ("x")`, `field "id" is numeric`},
		{`notes.id IN (1, "2")`, `field "id" is numeric`},
		{`notes.id NOT IN (true)`, `field "id" is numeric`},
		{`notes.id IN ($p)`, `field "id" is numeric`},
		{`groups.id IN (NOW())`, `field "id" is numeric`},
		{`notes.startDate IN ("soon")`, `"soon" is not a date`},
		{`notes.startDate IN (5)`, "is a datetime"},
		{`notes.startDate ~ "soon"`, `~ compares text, but "notes.startDate" is a datetime field; use =`},
		{`notes.id !~ 5`, `!~ compares text, but "notes.id" is a numeric field; use =`},
		{`notes.id ~ $p`, `"notes.id" is a numeric field`},
		{`notes.id ~ $unbound`, `"notes.id" is a numeric field`},
		{`notes.id IN (1, 2.5)`, ""},
		{`notes.startDate IN ("2026", "2026-03-04T10:00", TODAY(), -7d, $empty)`, ""},
		{`notes.noteType IN ("Meeting", 1)`, ""},
		{`notes.noteType ~ "Meet*"`, ""},
		{`notes.name ~ 5`, ""},
		{`notes.meta.x ~ 5`, ""},
		{`notes.meta.x IN (1, "a", true)`, ""},
		{`fileSize ~ 5`, ""},
		{`id IN ("x")`, ""},
	} {
		q := mustParse(t, `type = resource AND `+c.filter)
		if !strings.Contains(c.filter, "$unbound") {
			used := map[string]any{}
			for _, name := range ListParams(q) {
				used[name] = map[string]any{"p": "many", "empty": ""}[name]
			}
			if err := BindParams(q, used); err != nil {
				t.Fatal(err)
			}
		}
		err := Validate(q)
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", c.filter, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %s", c.filter, err, c.want)
		}
	}
	if err := Validate(mustParse(t, `type = group AND ownResources.fileSize !~ "1*"`)); err == nil || !strings.Contains(err.Error(), "ownResources.fileSize") {
		t.Errorf("own contents: %v", err)
	}
}

// A number in a list of meta values is compared as = compares it.
func runMetaNumberInCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"resource_tags", "resource_notes", "groups_related_resources", "resources"} {
		if err := db.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	owner := uint(1)
	for i, x := range []string{`5`, `5.0`, `"5"`, `true`, `"A"`, `1`, `null`, `"2026-03-04"`} {
		if err := db.Create(&testResource{ID: uint(i + 1), Meta: `{"x":` + x + `}`, OwnerID: &owner}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&testResource{ID: 9, Meta: `{}`}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO resource_notes (resource_id, note_id) VALUES (1, 1)`).Error; err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"five": 5, "text": "5", "half": 5.5}
	for _, c := range []struct {
		filter string
		want   []uint
	}{
		{`meta.x = 5`, []uint{1, 2}},
		{`meta.x IN (5)`, []uint{1, 2}},
		{`meta.x IN (5.0, 7)`, []uint{1, 2}},
		{`meta.x IN ($five)`, []uint{1, 2}},
		{`meta.x IN ($text)`, []uint{1, 2}},
		{`meta.x IN ($half)`, nil},
		{`meta.x IN (1)`, []uint{6}},
		{`meta.x IN (5, "a")`, []uint{1, 2, 5}},
		{`meta.x IN (1, "2026-03-04", TODAY())`, []uint{6, 8}},
		{`meta.x IN (7, true)`, []uint{4}},
		{`meta.x IN (1, true, "a")`, []uint{4, 5, 6}},
		{`meta.x NOT IN (7, true)`, []uint{1, 2, 3, 5, 6, 8}},
		{`meta.x NOT IN (5)`, []uint{3, 4, 5, 6, 8}},
		{`meta.x NOT IN (5, "a")`, []uint{3, 4, 6, 8}},
		{`NOT meta.x IN (5)`, []uint{3, 4, 5, 6, 8}},
		{`NOT meta.x NOT IN (5, "a")`, []uint{1, 2, 5}},
	} {
		if db.Name() == "postgres" { // the text "5" is a number there
			c.want = slices.DeleteFunc(c.want, func(id uint) bool { return id == 3 })
			if at := slices.Index(c.want, 2); at >= 0 {
				c.want = slices.Insert(c.want, at+1, 3)
			}
		}
		q := bindAll(t, `type = resource AND `+c.filter, nil, params)
		if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.filter, got, c.want)
		}
	}
	if got := mrqlRowNames(t, db, `type = resource AND notes.meta.details.floor IN (2, "a")`, TranslateOptions{}); got != "" {
		t.Errorf("a linked note: %q", got) // resource 1 has an empty name
	}
	if got := mrqlRowNames(t, db, `type = note AND resources.meta.x IN (5.0)`, TranslateOptions{}); got != "Meeting notes" {
		t.Errorf("a linked resource: %q", got)
	}
}

func TestMetaNumberIn(t *testing.T) { runMetaNumberInCases(t, setupTestDB(t)) }
