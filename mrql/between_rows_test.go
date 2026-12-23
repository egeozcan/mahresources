package mrql

import (
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"
)

// seedRanges builds the groups 1 > (2, 3), 4 > 5 > 6 and 7. The notes and the
// children of row 1 lie on either side of 2024 to 2026 and none is inside; one
// of row 4 is.
func seedRanges(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"resource_notes", "resources", "notes", "groups"} {
		if err := db.Exec("DELETE FROM " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	year := func(y int) time.Time { return time.Date(y, 6, 1, 12, 0, 0, 0, time.UTC) }
	id := func(n uint) *uint { return &n }
	for _, g := range []testGroup{
		{ID: 1, Name: "outside", CreatedAt: year(2020), Meta: `{"size":1}`},
		{ID: 2, Name: "early", OwnerID: id(1), CreatedAt: year(2023), Meta: `{"size":3}`},
		{ID: 3, Name: "late", OwnerID: id(1), CreatedAt: year(2027), Meta: `{"size":30}`},
		{ID: 4, Name: "inside", CreatedAt: year(2020), Meta: `{"size":1}`},
		{ID: 5, Name: "middle", OwnerID: id(4), CreatedAt: year(2025), Meta: `{"size":10}`},
		{ID: 6, Name: "deep", OwnerID: id(5), CreatedAt: year(2030), Meta: `{"size":99}`},
		{ID: 7, Name: "alone", CreatedAt: year(2020), Meta: `{"size":1}`},
	} {
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
	}
	for noteID, start := range map[uint]time.Time{1: year(2023), 2: year(2027), 3: year(2025)} {
		n := testNote{ID: noteID, OwnerID: id(1), CreatedAt: year(2020), StartDate: &start, Meta: `{}`}
		if noteID == 3 {
			n.OwnerID = id(4)
		}
		if err := db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Resource 1 links the notes around the range, 2 also the one inside, 3 none.
	for _, r := range []testResource{
		{ID: 1, OwnerID: id(1), Meta: `{}`}, {ID: 2, OwnerID: id(6), Meta: `{}`}, {ID: 3, Meta: `{}`},
	} {
		r.CreatedAt = year(2020)
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range [][2]int{{1, 1}, {1, 2}, {2, 1}, {2, 2}, {2, 3}} {
		if err := db.Exec("INSERT INTO resource_notes (resource_id, note_id) VALUES (?, ?)", link[0], link[1]).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// Both bounds of a BETWEEN hold for one linked item, child or relative.
func runBetweenOnSeveralRows(t *testing.T, db *gorm.DB) {
	seedRanges(t, db)
	const inRange = ` BETWEEN "2024" AND "2026"`
	const notInRange = ` NOT BETWEEN "2024" AND "2026"`
	for _, c := range []struct {
		query string
		want  []uint
	}{
		{`type = resource AND notes.startDate` + inRange, []uint{2}},
		{`type = resource AND notes.startDate` + notInRange, []uint{1, 3}},
		{`type = resource AND NOT notes.startDate` + notInRange, []uint{2}},
		{`type = resource AND (notes.startDate` + inRange + ` OR id = 3)`, []uint{2, 3}},
		{`type = resource AND notes.id BETWEEN 3 AND 3`, []uint{2}},
		{`type = group AND ownNotes.startDate` + inRange, []uint{4}},
		{`type = group AND ownNotes.startDate` + notInRange, []uint{1, 2, 3, 5, 6, 7}},
		// Two conditions still look for a row each.
		{`type = resource AND notes.startDate >= "2024" AND notes.startDate <= "2026"`, []uint{1, 2}},

		{`type = group AND children.created` + inRange, []uint{4}},
		{`type = group AND children.created` + notInRange, []uint{1, 2, 3, 5, 6, 7}},
		{`type = group AND children.meta.size BETWEEN 5 AND 20`, []uint{4}},
		{`type = group AND children.children.created BETWEEN "2029" AND "2031"`, []uint{4}},
		{`type = group AND children.count BETWEEN 1 AND 1`, []uint{4, 5}},
		{`type = group AND descendants.created` + inRange, []uint{4}},
		{`type = group AND descendants.created` + notInRange, []uint{1, 2, 3, 5, 6, 7}},
		{`type = group AND descendants.meta.size BETWEEN 5 AND 20`, []uint{4}},
		{`type = group AND ancestors.created` + inRange, []uint{6}},
		{`type = resource AND ancestors.created BETWEEN "2021" AND "2026"`, []uint{2}},
		{`type = resource AND ancestors.created BETWEEN "2031" AND "2040"`, nil},
		{`type = resource AND ancestors.created NOT BETWEEN "2031" AND "2040"`, []uint{1, 2, 3}},
		{`type = resource AND owner.children.created` + inRange, nil},
		{`type = resource AND owner.children.created BETWEEN "2021" AND "2024"`, []uint{1}},
		{`type = resource AND owner.created BETWEEN "2029" AND "2031"`, []uint{2}},
	} {
		if got := dateIDs(t, db, mustParse(t, c.query), TranslateOptions{}); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.query, got, c.want)
		}
	}

	rows := dateRows(t, db, `type = resource COUNT_IF(notes.startDate`+inRange+`) AS n`, TranslateOptions{})
	if len(rows) != 1 || asFloat(t, rows[0]["n"]) != 1 {
		t.Errorf("COUNT_IF: got %v, want 1", rows)
	}

	q := mustParse(t, `type = resource AND notes.startDate BETWEEN $from AND $to`)
	if err := BindParams(q, map[string]any{"from": "2024", "to": "2026"}); err != nil {
		t.Fatal(err)
	}
	if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, []uint{2}) {
		t.Errorf("parameters: got %v, want [2]", got)
	}

	// A confined user sees nothing of a match outside the subtree.
	confined := TranslateOptions{VisibleRootID: 5, ScopeGroupID: 5}
	for query, want := range map[string][]uint{
		`type = resource AND notes.startDate` + inRange:                nil,
		`type = resource AND notes.startDate` + notInRange:             {2},
		`type = resource AND ancestors.created` + inRange:              {2},
		`type = group AND children.created BETWEEN "2029" AND "2031"`:  {5},
		`type = group AND ancestors.created BETWEEN "2019" AND "2021"`: nil,
	} {
		if got := dateIDs(t, db, mustParse(t, query), confined); !slices.Equal(got, want) {
			t.Errorf("confined, %s: got %v, want %v", query, got, want)
		}
	}
}

func TestBetweenOnSeveralRows(t *testing.T) { runBetweenOnSeveralRows(t, setupTestDB(t)) }

// The two spellings read different rows on a linked field, and the same rows
// on a field of the row itself.
func TestBetweenFingerprint(t *testing.T) {
	shape := func(filter string) string {
		return QueryShapeFingerprint(shapesQuery(t, "type = resource AND "+filter), ScopeShapeNone)
	}
	if shape(`created BETWEEN "2024" AND "2026"`) != shape(`(created >= "2024" AND created <= "2026")`) {
		t.Error("BETWEEN on an own field has a shape of its own")
	}
	if shape(`notes.created BETWEEN "2024" AND "2026"`) == shape(`(notes.created >= "2024" AND notes.created <= "2026")`) {
		t.Error("BETWEEN on a linked field shares its shape with two conditions")
	}
}
