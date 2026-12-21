package mrql

import (
	"testing"
	"time"

	"gorm.io/gorm"
)

// In a ~ / !~ pattern a backslash makes the next character literal, so the
// MRQL bar can turn a sidebar "contains" filter such as Name=*.jpg into an
// equivalent pattern (issue #239). These cases pin the escapes and the
// unchanged plain wildcards; TestPG_LikePatternEscapes runs them on Postgres.

func TestConvertMRQLWildcardsEscapes(t *testing.T) {
	cases := []struct{ in, want string }{
		{`*.jpg`, `%.jpg`},
		{`photo?album*`, `photo_album%`},
		{`sunset`, `%sunset%`},
		{`50%_off`, `%50\%\_off%`},
		{`*\*.jpg*`, `%*.jpg%`},
		{`what\?*`, `what?%`},
		{`\*`, `%*%`},
		{`back\\slash`, `%back\\slash%`},
		{`back\slash`, `%backslash%`},
		{`50\%*`, `50\%%`},
		{`a\_b`, `%a\_b%`},
		{`trail\`, `%trail\\%`},
		{`\`, `%\\%`},
		{`caf\é`, `%café%`},
	}
	for _, c := range cases {
		if got := convertMRQLWildcards(c.in); got != c.want {
			t.Errorf("convertMRQLWildcards(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLikePatternEscapes(t *testing.T) {
	runLikePatternEscapeCases(t, setupTestDB(t))
}

func runLikePatternEscapeCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now()
	for _, r := range []testResource{
		{ID: 101, Name: "star*name.jpg"},
		{ID: 102, Name: "starXname.jpg"},
		{ID: 103, Name: "what?.txt"},
		{ID: 104, Name: "whatX.txt"},
		{ID: 105, Name: `back\slash.txt`},
		{ID: 106, Name: "backslash.txt"},
		{ID: 107, Name: `trail\`},
		{ID: 108, Name: "50%off.txt"},
		{ID: 109, Name: `50\off.txt`},
	} {
		r.CreatedAt, r.UpdatedAt, r.Meta = now, now, `{}`
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("seed %q: %v", r.Name, err)
		}
	}
	for _, tag := range []testTag{{ID: 101, Name: "c*t"}, {ID: 102, Name: "cat"}} {
		if err := db.Create(&tag).Error; err != nil {
			t.Fatalf("seed tag %q: %v", tag.Name, err)
		}
	}
	if err := db.Exec("INSERT INTO resource_tags (resource_id, tag_id) VALUES (101, 101), (102, 102)").Error; err != nil {
		t.Fatalf("seed resource_tags: %v", err)
	}

	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{"literal star", `name ~ "*\\*name*"`, []string{"star*name.jpg"}},
		{"literal star only", `name ~ "\\*"`, []string{"star*name.jpg"}},
		{"plain star stays a wildcard", `name ~ "star*name*"`, []string{"star*name.jpg", "starXname.jpg"}},
		{"literal question mark", `name ~ "what\\?*"`, []string{"what?.txt"}},
		{"plain question mark stays a wildcard", `name ~ "what?.txt"`, []string{"what?.txt", "whatX.txt"}},
		{"literal backslash", `name ~ "*back\\\\slash*"`, []string{`back\slash.txt`}},
		{"other escape stays the escaped character", `name ~ "back\\slash*"`, []string{"backslash.txt"}},
		{"trailing backslash", `name ~ "trail\\"`, []string{`trail\`}},
		{"escaped percent", `name ~ "50\\%*"`, []string{"50%off.txt"}},
		{"negated literal star", `name !~ "*\\**" AND name ~ "star*"`, []string{"starXname.jpg"}},
		{"relation literal star", `tags ~ "c\\*t"`, []string{"star*name.jpg"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var resources []testResource
			if err := parseAndTranslate(t, tt.query, EntityResource, db).Find(&resources).Error; err != nil {
				t.Fatalf("query error: %v", err)
			}
			assertNames(t, namesOfResources(resources), tt.want)
		})
	}
}
