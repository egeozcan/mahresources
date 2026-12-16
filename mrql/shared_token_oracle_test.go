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

	// Forms the validator rejects (shared is a string-typed field, so MIN/MAX
	// are not allowed on it) must keep failing.
	for _, input := range []string{
		`type = note MIN(shared)`,
		`type = note MAX(shared)`,
		`type = note GROUP BY name MIN(shared) MAX(shared)`,
	} {
		if _, err := runNoteMRQL(db, input); err == nil {
			t.Errorf("%s: want a validation error, got none", input)
		}
	}
}

// TestSharedAggregatesOnMixedFixture pins the supported aggregate and key forms
// of `shared` on a fixture with two shared notes (different tokens) and at
// least one unshared note: each must succeed with the exact result, and none may
// return a token. Two distinct tokens make COUNT(shared) = 2 and
// COUNT(DISTINCT shared) = 1 apart, which a count of tokens would not be.
func TestSharedAggregatesOnMixedFixture(t *testing.T) {
	db := setupSharedTokenDB(t)
	const secondToken = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"
	if err := db.Exec("UPDATE notes SET share_token = ? WHERE id = 2", secondToken).Error; err != nil {
		t.Fatalf("share note 2: %v", err)
	}
	if err := db.Exec("INSERT INTO notes (id, name, meta, created_at, updated_at) VALUES (98, 'unshared', '{}', datetime('now'), datetime('now'))").Error; err != nil {
		t.Fatalf("add unshared note: %v", err)
	}
	var total int64
	if err := db.Raw("SELECT COUNT(*) FROM notes").Scan(&total).Error; err != nil {
		t.Fatal(err)
	}
	if total < 3 {
		t.Fatalf("fixture needs unshared notes, have %d notes", total)
	}
	var num func(v any) int64
	num = func(v any) int64 {
		switch n := v.(type) {
		case *any:
			return num(*n)
		case int64:
			return n
		case int:
			return int64(n)
		case float64:
			return int64(n)
		}
		t.Fatalf("not a number: %#v", v)
		return 0
	}
	noToken := func(input string, rows []map[string]any) {
		s := strings.ToLower(fmt.Sprint(rows))
		for _, tok := range []string{sharedTestToken, secondToken} {
			if strings.Contains(s, strings.ToLower(tok)) {
				t.Errorf("%s returned the share token: %s", input, s)
			}
		}
	}

	// COUNT(shared) counts shared notes (COUNT skips NULL, as the raw token
	// column did), not every row. COUNT(DISTINCT shared) is 1 when any note in
	// the group is shared, however many tokens exist.
	for input, want := range map[string]int64{
		`type = note COUNT(shared)`:                                2,
		`type = note COUNT(DISTINCT shared)`:                       1,
		`type = note AND name = "unshared" COUNT(shared)`:          0,
		`type = note AND name = "unshared" COUNT(DISTINCT shared)`: 0,
	} {
		rows, err := runNoteMRQL(db, input)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if len(rows) != 1 || len(rows[0]) != 1 {
			t.Fatalf("%s: want one single-value row, got %v", input, rows)
		}
		for _, v := range rows[0] {
			if got := num(v); got != want {
				t.Errorf("%s = %d, want %d (two shared notes of %d)", input, got, want, total)
			}
		}
		noToken(input, rows)
	}

	// GROUP BY shared: key 1 holds the two shared notes, key 0 the rest.
	for _, input := range []string{`type = note GROUP BY shared COUNT()`, `type = note GROUP BY shared COUNT(shared)`} {
		rows, err := runNoteMRQL(db, input)
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if len(rows) != 2 {
			t.Fatalf("%s: want two groups, got %v", input, rows)
		}
		for _, r := range rows {
			key := num(r["shared"])
			var count int64
			for k, v := range r {
				if k != "shared" {
					count = num(v)
				}
			}
			want := map[int64]int64{1: 2, 0: total - 2}[key]
			if strings.Contains(input, "COUNT(shared)") && key == 0 {
				want = 0
			}
			if count != want {
				t.Errorf("%s: group %v has count %d, want %d", input, r, count, want)
			}
		}
		noToken(input, rows)
	}

	rows, err := runNoteMRQL(db, `type = note GROUP BY shared`)
	if err != nil {
		t.Fatalf("GROUP BY shared: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("GROUP BY shared: want two keys, got %v", rows)
	}
	noToken("GROUP BY shared", rows)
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

// translateParsedNoteMRQL translates input with an already-parsed AST and no
// Validate call, so only the translator's own refusal is under test.
func translateParsedNoteMRQL(t *testing.T, db *gorm.DB, input string) error {
	t.Helper()
	q, err := Parse(input)
	if err != nil {
		t.Fatalf("parse %q: %v", input, err)
	}
	q.EntityType = EntityNote
	_, err = Translate(q, db)
	return err
}

// TestSharedTranslatorRefusesUnsupportedFormsWithoutValidate (#167): the
// translator refuses IN/NOT IN and every non-boolean or non-equality comparison
// of `shared` on its own, whatever the validator does.
func TestSharedTranslatorRefusesUnsupportedFormsWithoutValidate(t *testing.T) {
	db := setupSharedTokenDB(t)
	for _, input := range []string{
		`shared IN (true)`,
		`shared NOT IN (true, false)`,
		`shared IN ("` + sharedTestToken + `")`,
		`shared > true`,
		`shared = "yes"`,
		`shared = 1`,
		`shared ~ "a"`,
	} {
		err := translateParsedNoteMRQL(t, db, input)
		if err == nil || !strings.Contains(err.Error(), sharedOperatorMessage) {
			t.Errorf("%s: want %q from the translator, got %v", input, sharedOperatorMessage, err)
		}
	}
	for _, input := range []string{`shared = true`, `shared != false`, `shared IS EMPTY`, `shared IS NOT NULL`} {
		if err := translateParsedNoteMRQL(t, db, input); err != nil {
			t.Errorf("%s: %v", input, err)
		}
	}
}

// TestSharedOperatorPolicyAgreesAcrossValidatorAndTranslator (#167): the
// validator accepts exactly what the translator runs.
func TestSharedOperatorPolicyAgreesAcrossValidatorAndTranslator(t *testing.T) {
	db := setupSharedTokenDB(t)
	for _, input := range []string{
		`shared = true`, `shared != false`, `shared IS EMPTY`, `shared IS NOT EMPTY`, `shared IS NULL`, `shared IS NOT NULL`,
		`shared > true`, `shared >= true`, `shared < false`, `shared = "yes"`, `shared != 1`,
		`shared ~ "x"`, `shared IN (true)`, `shared NOT IN (false)`, `shared BETWEEN false AND true`,
	} {
		q, err := Parse(input)
		if err != nil {
			t.Fatalf("parse %q: %v", input, err)
		}
		q.EntityType = EntityNote
		verr := Validate(q)
		_, terr := Translate(q, db)
		if (verr == nil) != (terr == nil) {
			t.Errorf("%s: validator %v, translator %v", input, verr, terr)
		}
	}
}

// TestSharedBoundParamMustBeBoolean (#167): a parameter is checked after
// binding, with the same message. BindParams turns every supplied value into a
// string or number literal (a Go bool becomes the string "true"), never a
// BooleanLiteral, so no bound value runs; write the literal true or false.
func TestSharedBoundParamMustBeBoolean(t *testing.T) {
	db := setupSharedTokenDB(t)
	for _, tc := range []struct {
		val any
		ok  bool
	}{{true, false}, {"yes", false}, {float64(1), false}} {
		q, err := Parse(`type = note AND shared = $s`)
		if err != nil {
			t.Fatal(err)
		}
		if err := Validate(q); err != nil {
			t.Fatalf("unbound param must validate: %v", err)
		}
		if err := BindParams(q, map[string]any{"s": tc.val}); err != nil {
			t.Fatalf("bind %v: %v", tc.val, err)
		}
		_, verr := Translate(q, db)
		if tc.ok && verr != nil {
			t.Errorf("%v: %v", tc.val, verr)
		}
		if !tc.ok && (verr == nil || !strings.Contains(verr.Error(), sharedOperatorMessage)) {
			t.Errorf("%v: want %q, got %v", tc.val, sharedOperatorMessage, verr)
		}
	}
}

// TestCompleteSharedOffersOnlySupportedOperators (#167).
func TestCompleteSharedOffersOnlySupportedOperators(t *testing.T) {
	got := sharedOperatorSuggestions(operators)
	var vals []string
	for _, s := range got {
		vals = append(vals, s.Value)
	}
	if strings.Join(vals, ",") != "=,!=,IS" {
		t.Errorf("shared operators = %v", vals)
	}
	for _, s := range Complete(`type = note AND shared `, len(`type = note AND shared `)) {
		switch s.Value {
		case "IN", "NOT IN", ">", "<", ">=", "<=", "~", "!~", "BETWEEN", "~*", "!~*":
			t.Errorf("completion offers %q for shared", s.Value)
		}
	}
}
