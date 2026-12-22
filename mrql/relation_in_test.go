package mrql

import (
	"testing"

	"gorm.io/gorm"
)

// A list reads each value as = does: a number is an ID, a text a name.
func runRelationInCases(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, sql := range []string{
		`INSERT INTO tags (id, name, created_at, updated_at) VALUES (90, '1', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), (91, 'Ünit', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO resource_tags (resource_id, tag_id) VALUES (4, 90), (4, 91)`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, c := range []struct{ list, same string }{
		{`type = resource AND tags IN (1)`, `type = resource AND tags = 1`},
		{`type = resource AND tags IN ("1")`, `type = resource AND tags = "1"`},
		{`type = resource AND tags IN (1, "1")`, `type = resource AND (tags = 1 OR tags = "1")`},
		{`type = resource AND tags IN ("Ünit", 2)`, `type = resource AND (tags = "Ünit" OR tags = 2)`},
		{`type = resource AND tags NOT IN (1, "1")`, `type = resource AND tags != 1 AND tags != "1"`},
		{`type = resource AND NOT tags IN (1)`, `type = resource AND tags != 1`},
		{`type = resource AND groups IN (1, 2)`, `type = resource AND (groups = 1 OR groups = 2)`},
		{`type = resource AND groups NOT IN (1, "work")`, `type = resource AND groups != 1 AND groups != "Work"`},
		{`type = resource AND notes IN (1)`, `type = resource AND notes = 1`},
		{`type = note AND resources IN (1, 2)`, `type = note AND (resources = 1 OR resources = 2)`},
		{`type = note AND groups.tags IN (1)`, `type = note AND groups.tags = 1`},
		{`type = group AND resources NOT IN (3)`, `type = group AND resources != 3`},
		{`type = group AND ownResources IN (3, "sunset.jpg")`, `type = group AND (ownResources = 3 OR ownResources = "sunset.jpg")`},
	} {
		got, want := mrqlRowNames(t, db, c.list, TranslateOptions{}), mrqlRowNames(t, db, c.same, TranslateOptions{})
		if got != want {
			t.Errorf("%s\n got %s\nwant %s", c.list, got, want)
		}
	}
	if got := mrqlRowNames(t, db, `type = resource AND tags IN (1)`, TranslateOptions{}); got == "" {
		t.Error("tag 1 has no resource, so the comparisons above prove nothing")
	}
	// Neither an ID nor an error.
	for _, query := range []string{`type = resource AND tags IN (1.5)`, `type = resource AND tags IN (true)`} {
		if got := mrqlRowNames(t, db, query, TranslateOptions{}); got != "" {
			t.Errorf("%s: got %s, want nothing", query, got)
		}
	}
}

func TestRelationIn(t *testing.T) {
	db := setupTestDB(t)
	seedOwnContents(t, db)
	runRelationInCases(t, db)
}
