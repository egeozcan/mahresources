package mrql

import (
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// Text that reads as a date is a date only where the field holds dates.
func runDateLikeTextCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	texts := []string{"TODAY()", "+3m", "-7d", "now()", "START_OF_WEEK()", "Today()"}
	for _, sql := range []string{
		`CREATE TABLE resource_categories (id BIGINT PRIMARY KEY, name TEXT)`,
		`INSERT INTO resource_categories (id, name) VALUES (5, 'TODAY()'), (6, '+3m'), (7, '-7d'), (8, 'now()'), (9, 'START_OF_WEEK()')`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, text := range texts {
		id := uint(20 + i)
		if err := db.Create(&testResource{ID: id, Name: "a " + text, OriginalName: text, ResourceCategoryID: uint(5 + i%5), Meta: `{"x":"` + text + `"}`}).Error; err != nil {
			t.Fatal(err)
		}
		if i < 5 {
			if err := db.Create(&testTag{ID: id, Name: text}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`INSERT INTO resource_tags (resource_id, tag_id) VALUES (?, ?)`, id, id).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, text := range texts[:5] {
		same := []uint{uint(20 + i)}
		if i == 0 {
			same = []uint{20, 25} // "Today()" too
		}
		for _, c := range []struct {
			filter string
			want   []uint
		}{
			{`originalName = $V`, same},
			{`originalName IN ("x", $V)`, same},
			{`name ~ $V`, same},
			{`originalName = $V AND name ~ $V`, same},
			{`tags = $V`, []uint{uint(20 + i)}},
			{`tags IN ($V)`, []uint{uint(20 + i)}},
			{`category = $V`, same},
			{`category IN ($V)`, same},
			{`meta.x ~ $V`, same},
		} {
			q := bindAll(t, `type = resource AND `+strings.ReplaceAll(c.filter, "$V", "$v"), nil, map[string]any{"v": text})
			if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, c.want) {
				t.Errorf("%s with %q: got %v, want %v", c.filter, text, got, c.want)
			}
			q = bindAll(t, `type = resource AND `+strings.ReplaceAll(c.filter, "$V", "$this.meta.v"), map[string]any{"meta.v": text}, nil)
			if got := dateIDs(t, db, q, TranslateOptions{}); !slices.Equal(got, c.want) {
				t.Errorf("%s with $this %q: got %v, want %v", c.filter, text, got, c.want)
			}
		}
	}
}

func TestDateLikeText(t *testing.T) { runDateLikeTextCases(t, setupTestDB(t)) }

func TestDateLikeTextErrors(t *testing.T) {
	for filter, want := range map[string]string{
		`name = TODAY()`:     "TODAY() is a date",
		`tags = TODAY()`:     "TODAY() is a date",
		`meta.x ~ TODAY()`:   "cannot take a date",
		`category = TODAY()`: "takes a name in quotes",
		`id = $v`:            "is numeric",
		`created ~ $v`:       "cannot take a date",
		`created >= $v`:      "",
		`meta.x = $v`:        "",
		`name ~* $v`:         "",
	} {
		q := mustParse(t, `type = resource AND `+filter)
		if len(ListParams(q)) > 0 {
			if err := BindParams(q, map[string]any{"v": "TODAY()"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := Validate(q); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", filter, err, want)
		}
	}
}
