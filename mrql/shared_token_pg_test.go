//go:build postgres

package mrql

import (
	"testing"
)

// TestPG_SharedAggregatesCountPresence (#167): COUNT(shared) and
// COUNT(DISTINCT shared) count presence, not tokens, on PostgreSQL too,
// including 0 for a group that holds only unshared notes.
func TestPG_SharedAggregatesCountPresence(t *testing.T) {
	db := setupPostgresTestDB(t)
	if err := db.Exec("ALTER TABLE notes ADD COLUMN share_token TEXT").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE notes SET share_token = 'aaaa' WHERE id = 1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE notes SET share_token = 'bbbb' WHERE id = 2").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO notes (id, name, meta, created_at, updated_at) VALUES (98, 'unshared-only', '{}', now(), now())").Error; err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]int64{
		`type = note COUNT(shared)`:                                     2,
		`type = note COUNT(DISTINCT shared)`:                            1,
		`type = note AND name = "unshared-only" COUNT(shared)`:          0,
		`type = note AND name = "unshared-only" COUNT(DISTINCT shared)`: 0,
	} {
		q, err := Parse(input)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		q.EntityType = EntityNote
		if err := Validate(q); err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		res, err := TranslateGroupBy(q, db, TranslateOptions{})
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if len(res.Rows) != 1 {
			t.Fatalf("%s: rows %v", input, res.Rows)
		}
		for _, v := range res.Rows[0] {
			var got int64
			switch n := v.(type) {
			case int64:
				got = n
			case int32:
				got = int64(n)
			case float64:
				got = int64(n)
			default:
				t.Fatalf("%s: not a number %#v", input, v)
			}
			if got != want {
				t.Errorf("%s = %d, want %d", input, got, want)
			}
		}
	}
}
