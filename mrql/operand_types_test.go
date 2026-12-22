package mrql

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// bindAll binds $this values and parameters the way the executor does.
func bindAll(t *testing.T, query string, this, params map[string]any) *Query {
	t.Helper()
	q := mustParse(t, query)
	if err := BindThis(q, this); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	used := map[string]any{}
	for _, name := range ListParams(q) {
		used[name] = params[name]
	}
	if err := BindParams(q, used); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return q
}

func TestNumbersAndBooleansAgainstText(t *testing.T) { runNumbersAgainstText(t, setupTestDB(t)) }

// A text field compared with a number or a boolean compares the text, on both
// databases and wherever the value comes from.
func runNumbersAgainstText(t *testing.T, db *gorm.DB) {
	db = db.Session(&gorm.Session{NewDB: true})
	for _, table := range []string{"resource_tags", "group_tags", "resources", "tags"} {
		if err := db.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	owner, child := uint(3), uint(5)
	for _, stmt := range []string{
		`UPDATE groups SET name = '2026' WHERE id = 3`,
		`UPDATE groups SET owner_id = 3 WHERE id = 5`,
		`INSERT INTO tags (id, name) VALUES (1, '2026'), (2, 'true'), (3, 'plain')`,
		`INSERT INTO group_tags (group_id, tag_id) VALUES (3, 1)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []testResource{
		{ID: 1, Name: "2026", Hash: "7", Meta: `{"n":9,"s":"2026"}`, OwnerID: &owner},
		{ID: 2, Name: "true", Hash: "007", Meta: `{"n":10}`, OwnerID: &child},
		{ID: 3, Name: "1.5", Hash: "x", Meta: `{"n":"none"}`},
	} {
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO resource_tags (resource_id, tag_id) VALUES (1, 1), (2, 2), (3, 3)`).Error; err != nil {
		t.Fatal(err)
	}
	this := map[string]any{"id": uint(7), "meta.year": 2026.0, "meta.yes": true, "meta.half": 1.5, "meta.ten": 10.0}
	params := map[string]any{"year": 2026, "text": "007", "yes": true}
	for _, c := range []struct {
		filter string
		want   []uint
	}{
		{`name = 2026`, []uint{1}},
		{`name = true`, []uint{2}},
		{`name = 1.5`, []uint{3}},
		{`name != 2026`, []uint{2, 3}},
		{`name IN (2026, true)`, []uint{1, 2}},
		{`name NOT IN (2026, true)`, []uint{3}},
		{`name ~ 2026`, []uint{1}},
		{`name = $this.meta.year`, []uint{1}},
		{`name = $this.meta.yes`, []uint{2}},
		{`name = $this.meta.half`, []uint{3}},
		{`name != $this.meta.year`, []uint{2, 3}},
		{`name = $year`, []uint{1}},
		{`name = $yes`, []uint{2}},
		{`hash = $this.id`, []uint{1}},
		{`hash = $text`, []uint{2}},
		{`tags = true`, []uint{2}},
		{`tags = $this.meta.yes`, []uint{2}},
		{`tags != $this.meta.yes`, []uint{1, 3}},
		{`owner = $this.meta.yes`, []uint{}},
		{`owner.name = 2026`, []uint{1}},
		{`owner.name = $this.meta.year`, []uint{1}},
		{`owner.tags = 2026`, []uint{1}},
		{`owner.tags = $this.meta.year`, []uint{1}},
		{`meta.n IN (9, 10)`, []uint{1, 2}},
		{`meta.n IN ($this.meta.ten)`, []uint{2}},
		{`meta.n NOT IN (9)`, []uint{2, 3}},
		{`ancestors.tags = $this.meta.year`, []uint{2}},
		{`ancestors.name = $this.meta.year`, []uint{2}},
	} {
		q := bindAll(t, `type = resource AND `+c.filter, this, params)
		if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.filter, got, c.want)
		}
	}
	for having, want := range map[string]int{
		`MAX(meta.n) > 9`:                1,
		`MIN(meta.n) <= 10`:              2,
		`COUNT(DISTINCT name) > 0`:       3,
		`COUNT(name) >= $this.meta.ten`:  0,
		`COUNT(DISTINCT created) < 2000`: 3,
		`MAX(meta.s) = "2026"`:           1,
	} {
		q := bindAll(t, `type = resource GROUP BY id COUNT() HAVING `+having, this, nil)
		if err := Validate(q); err != nil {
			t.Fatalf("%s: %v", having, err)
		}
		q.EntityType = ExtractEntityType(q)
		result, err := TranslateGroupBy(q, db.Session(&gorm.Session{NewDB: true}), TranslateOptions{})
		if err != nil {
			t.Fatalf("%s: %v", having, err)
		}
		if len(result.Rows) != want {
			t.Errorf("HAVING %s: got %v, want %d rows", having, result.Rows, want)
		}
	}
}

func TestZonedDates(t *testing.T) { runZonedDates(t, setupTestDB(t)) }

// A typed time with a zone is that moment for created and updated, however it
// is written and whoever wrote it.
func runZonedDates(t *testing.T, db *gorm.DB) {
	for _, zone := range []string{"UTC", "Europe/Berlin", "America/New_York"} {
		server, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		runZonedDatesOn(t, db.Session(&gorm.Session{NewDB: true}), server)
	}
}

// runZonedDatesOn stores the times as a server in the zone does.
func runZonedDatesOn(t *testing.T, db *gorm.DB, server *time.Location) {
	for _, table := range []string{"resource_notes", "resources", "notes"} {
		if err := db.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, at := range []string{"2026-03-04T23:29:59Z", "2026-03-04T23:30:00Z", "2026-03-05T04:29:59Z", "2026-03-05T04:30:00Z", "2026-03-05T04:30:01Z"} {
		moment, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		id, moment := uint(i+1), moment.In(server)
		if err := db.Create(&testResource{ID: id, CreatedAt: moment, UpdatedAt: moment, Meta: `{}`}).Error; err != nil {
			t.Fatal(err)
		}
	}
	opts := TranslateOptions{Now: time.Date(2026, 3, 5, 12, 0, 0, 0, server)}
	const zoned = "2026-03-04T23:30:00-05:00"
	this, params := map[string]any{"meta.due": zoned}, map[string]any{"due": zoned}
	for _, c := range []struct {
		filter string
		want   []uint
	}{
		{`created < "` + zoned + `"`, []uint{1, 2, 3}},
		{`created = "` + zoned + `"`, []uint{4}},
		{`created != "` + zoned + `"`, []uint{1, 2, 3, 5}},
		{`created > $this.meta.due`, []uint{5}},
		{`updated <= $this.meta.due`, []uint{1, 2, 3, 4}},
		{`created >= $due`, []uint{4, 5}},
		{`created IN ("2026-03-04T23:29:59Z", $due)`, []uint{1, 4}},
		{`created BETWEEN "2026-03-04T23:30:00Z" AND $this.meta.due`, []uint{2, 3, 4}},
		{`created = "2026-03-05 05:30:00+01"`, []uint{4}},
		{`created = "2026-03-05T05:30+0100"`, []uint{4}},
		{`created < "2026-03-04T23:30Z"`, []uint{1}},
		{`created < "2026-03-04T23:30:00.500Z"`, []uint{1, 2}},
	} {
		q := bindAll(t, `type = resource AND `+c.filter, this, params)
		if got := dateIDs(t, db, q, opts); !slices.Equal(got, c.want) {
			t.Errorf("%s: %s: got %v, want %v", server, c.filter, got, c.want)
		}
	}
	q := bindAll(t, `type = resource GROUP BY id COUNT() HAVING MAX(created) >= $this.meta.due`, this, nil)
	if err := Validate(q); err != nil {
		t.Fatal(err)
	}
	q.EntityType = EntityResource
	result, err := TranslateGroupBy(q, db.Session(&gorm.Session{NewDB: true}), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 2 {
		t.Errorf("HAVING with a zone: %v", result.Rows)
	}
}

// Text from an entity or a parameter that a field cannot take is an error of
// the query, before a database sees it.
func TestBoundValuesThatDoNotFit(t *testing.T) {
	for _, c := range []struct{ filter, value, want string }{
		{`created > $V`, "soon", `"soon" is not a date`},
		{`created > $V`, "2026-13-40T10:00", `is not a date`},
		{`updated = $V`, "2026-03-04 and more", `is not a date`},
		{`created IN ("2026", $V)`, "soon", `"soon" is not a date`},
		{`owner.created > $V`, "soon", `"soon" is not a date`},
		{`id = $V`, "many", "is numeric"},
		{`id IN (1, $V)`, "many", "is numeric"},
		{`owner.id = $V`, "many", "is numeric"},
		{`tags.count > $V`, "many", "must be compared to a non-negative integer"},
	} {
		for _, name := range []string{"$this.meta.v", "$v"} {
			q := bindAll(t, `type = resource AND `+strings.ReplaceAll(c.filter, "$V", name), map[string]any{"meta.v": c.value}, map[string]any{"v": c.value})
			if err := Validate(q); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s with %q: %v", c.filter, c.value, err)
			}
		}
	}
	// An entity's text is never an offset or a function; a parameter's is.
	for _, value := range []string{"-7d", "NOW()"} {
		q := bindAll(t, `type = resource AND created > $this.meta.v`, map[string]any{"meta.v": value}, nil)
		if err := Validate(q); err == nil || !strings.Contains(err.Error(), "is not a date") {
			t.Errorf("$this %q: %v", value, err)
		}
		if err := Validate(bindAll(t, `type = resource AND created > $v`, nil, map[string]any{"v": value})); err != nil {
			t.Errorf("$v %q: %v", value, err)
		}
	}
}

func TestNumericTextFromAnEntity(t *testing.T) { runNumericTextFromAnEntity(t, setupTestDB(t)) }

func runNumericTextFromAnEntity(t *testing.T, db *gorm.DB) {
	this := map[string]any{"meta.v": "1", "meta.size": "600kb", "meta.name": "1"}
	for _, c := range []struct {
		filter string
		want   []uint
	}{
		{`id = $this.meta.v`, []uint{1}},
		{`id IN ($this.meta.v, 2)`, []uint{1, 2}},
		{`owner.id = $this.meta.v`, []uint{1}},
		{`tags.count = $this.meta.v`, []uint{1}},
		{`fileSize > $this.meta.size`, []uint{1, 2}},
		{`owner = $this.meta.v`, []uint{}}, // a name, as an entity's text always is
	} {
		q := bindAll(t, `type = resource AND `+c.filter, this, nil)
		if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.filter, got, c.want)
		}
		text, ok := InlineThis(`type = resource AND `+c.filter, this)
		if !ok {
			t.Errorf("%s has no link", c.filter)
			continue
		}
		if got := dateIDs(t, db, mustParse(t, text), TranslateOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("%s links to %s: got %v, want %v", c.filter, text, got, c.want)
		}
	}
	// Dates take no numbers, wherever they are compared.
	for _, query := range []string{
		`type = resource AND created IN (5)`, `type = resource AND owner.created > 5`, `type = resource AND created IN (true)`,
		`type = resource GROUP BY name COUNT() HAVING MAX(created) > 5`,
	} {
		if err := Validate(mustParse(t, query)); err == nil || !strings.Contains(err.Error(), "is a datetime") {
			t.Errorf("%s: %v", query, err)
		}
	}
	q := bindAll(t, `type = resource GROUP BY contentType COUNT() HAVING COUNT() >= $this.meta.v`, this, nil)
	if err := Validate(q); err != nil {
		t.Errorf("HAVING: %v", err)
	}
}
