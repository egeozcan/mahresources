package mrql

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// sharedTestToken is note 1's share token in these tests. Mixed case, so a
// case-insensitive comparison would match its lower-cased guess.
const sharedTestToken = "AbCdEf0123456789abcdef0123456789"

// setupSharedTokenDB is setupTestDB plus a share_token column, with note 1
// shared.
func setupSharedTokenDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupTestDB(t)
	if err := db.Exec("ALTER TABLE notes ADD COLUMN share_token TEXT").Error; err != nil {
		t.Fatalf("add share_token: %v", err)
	}
	if err := db.Exec("UPDATE notes SET share_token = ? WHERE id = 1", sharedTestToken).Error; err != nil {
		t.Fatalf("set share_token: %v", err)
	}
	return db
}

// runNoteMRQL runs input against notes the way the executor does, returning
// every row (as maps) or the first parse, validation or translation error.
func runNoteMRQL(db *gorm.DB, input string) ([]map[string]any, error) {
	q, err := Parse(input)
	if err != nil {
		return nil, err
	}
	q.EntityType = EntityNote
	if err := Validate(q); err != nil {
		return nil, err
	}
	if q.GroupBy != nil && len(q.GroupBy.Aggregates) > 0 {
		res, err := TranslateGroupBy(q, db, TranslateOptions{})
		if err != nil {
			return nil, err
		}
		return res.Rows, nil
	}
	if q.GroupBy != nil {
		return TranslateGroupByKeys(q, db, TranslateOptions{})
	}
	built, err := Translate(q, db)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := built.Select("notes.id").Order("notes.id").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// TestSharedNeverExposesShareToken (#167): `shared` is a derived boolean, and
// no MRQL form may compare, aggregate or return the raw share token. A query
// either fails or gives the same answer whatever token value it names, and the
// token never appears in a result row.
func TestSharedNeverExposesShareToken(t *testing.T) {
	db := setupSharedTokenDB(t)

	guesses := []string{sharedTestToken, strings.ToLower(sharedTestToken), "ffffffffffffffffffffffffffffffff"}
	templates := []string{
		`shared IN ("%s")`,
		`shared NOT IN ("%s")`,
		`shared IN (true, "%s")`,
		`shared BETWEEN "%s" AND "zzzz"`,
		`shared NOT BETWEEN "%s" AND "zzzz"`,
		`type = note GROUP BY name COUNT() HAVING MAX(shared) >= "%s"`,
		`type = note GROUP BY name COUNT() HAVING MIN(shared) = "%s"`,
		`type = note GROUP BY name COUNT_IF(shared IN ("%s"))`,
		`type = note GROUP BY name COUNT() PERCENT_IF(shared IN ("%s"))`,
		`type = note COUNT_IF(shared IN ("%s"))`,
	}
	for _, tmpl := range templates {
		var first []map[string]any
		var firstErr error
		for i, guess := range guesses {
			rows, err := runNoteMRQL(db, fmt.Sprintf(tmpl, guess))
			if i == 0 {
				first, firstErr = rows, err
				continue
			}
			if (err == nil) != (firstErr == nil) || !reflect.DeepEqual(rows, first) {
				t.Errorf("%s: answer depends on the guessed token: %v (%v) vs %v (%v)", tmpl, first, firstErr, rows, err)
			}
		}
	}

	// Aggregates and keys must not hand back the token itself.
	for _, input := range []string{
		`type = note MIN(shared)`,
		`type = note MAX(shared)`,
		`type = note GROUP BY name MIN(shared) MAX(shared)`,
		`type = note GROUP BY shared COUNT()`,
		`type = note GROUP BY shared`,
		`type = note COUNT(DISTINCT shared)`,
	} {
		rows, err := runNoteMRQL(db, input)
		if err != nil {
			continue
		}
		if s := fmt.Sprint(rows); strings.Contains(strings.ToLower(s), strings.ToLower(sharedTestToken)) {
			t.Errorf("%s returned the share token: %s", input, s)
		}
	}
}

// TestSharedPresenceFormsStillWork pins the documented boolean forms of
// `shared` (mrql-reference.md), which must keep answering presence.
func TestSharedPresenceFormsStillWork(t *testing.T) {
	db := setupSharedTokenDB(t)
	ids := func(input string) []any {
		t.Helper()
		rows, err := runNoteMRQL(db, input)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		var out []any
		for _, r := range rows {
			out = append(out, r["id"])
		}
		return out
	}
	shared := ids(`shared = true`)
	if len(shared) != 1 || fmt.Sprint(shared[0]) != "1" {
		t.Fatalf("shared = true: %v", shared)
	}
	for _, input := range []string{`shared != false`, `shared IS NOT EMPTY`} {
		if got := ids(input); !reflect.DeepEqual(got, shared) {
			t.Errorf("%s = %v, want %v", input, got, shared)
		}
	}
	notShared := ids(`shared = false`)
	for _, input := range []string{`shared != true`, `shared IS EMPTY`} {
		if got := ids(input); !reflect.DeepEqual(got, notShared) {
			t.Errorf("%s = %v, want %v", input, got, notShared)
		}
	}
}
