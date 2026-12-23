package mrql

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func scopeConditionOptions(db *gorm.DB, allowedRoot uint) TranslateOptions {
	return TranslateOptions{
		VisibleRootID: allowedRoot,
		ResolveScopeCondition: func(_ context.Context, _ *Query, cond *ScopeCondition) ([]uint, error) {
			return ResolveScopeCondition(cond, db, allowedRoot)
		},
	}
}

func TestScopeConditionRows(t *testing.T) { checkScopeConditionRows(t, setupTestDB(t)) }

// checkScopeConditionRows uses the seeded tree Vacation > (Work > Sub-Work,
// Photos), with Archive beside it, and resources 2 and 4 owned by no group.
func checkScopeConditionRows(t *testing.T, db *gorm.DB) {
	archive, subWork := uint(3), uint(4)
	if err := db.Create(&[]testResource{
		{ID: 5, Name: "old.txt", Meta: `{}`, OwnerID: &archive},
		{ID: 6, Name: "draft.txt", Meta: `{}`, OwnerID: &subWork},
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		query string
		root  uint
		want  []uint
	}{
		{`type = resource AND scope = "Vacation"`, 0, []uint{1, 3, 6}},
		{`type = resource AND scope = "vacation"`, 0, []uint{1, 3, 6}},
		{`type = resource AND scope = 2`, 0, []uint{3, 6}},
		// The exact complement: a resource without an owner is outside.
		{`type = resource AND scope != "Work"`, 0, []uint{1, 2, 4, 5}},
		{`type = resource AND NOT (scope = "Work")`, 0, []uint{1, 2, 4, 5}},
		{`type = resource AND NOT (scope != "Work")`, 0, []uint{3, 6}},
		{`type = resource AND scope IN ("Work", 3)`, 0, []uint{3, 5, 6}},
		{`type = resource AND scope NOT IN ("Work", 3)`, 0, []uint{1, 2, 4}},
		{`type = resource AND (scope = "Archive" OR name = "sunset.jpg")`, 0, []uint{1, 5}},
		{`type = resource AND scope != "Sub-Work" SCOPE "Vacation"`, 0, []uint{1, 3}},
		{`type = note AND scope = "Work"`, 0, []uint{2}},
		{`type = note AND scope != "Work"`, 0, []uint{1}},
		// A group is in its own tree.
		{`type = group AND scope = "Work"`, 0, []uint{2, 4}},
		{`type = group AND scope != "Work"`, 0, []uint{1, 3, 5}},
		{`type = group AND scope NOT IN ("Work", "Archive")`, 0, []uint{1, 5}},
		// Confined to Work: rows outside are cut off by the caller's own scope,
		// which this translation leaves out, so they match neither way.
		{`type = resource AND scope = "Sub-Work"`, 2, []uint{6}},
		{`type = resource AND scope != "Sub-Work"`, 2, []uint{3}},
		{`type = resource AND scope NOT IN ("Work", "Sub-Work")`, 2, []uint{}},
	} {
		q := parseValidated(t, c.query)
		opts := scopeConditionOptions(db, c.root)
		opts.ScopeGroupID = 0
		if q.Scope != nil {
			id, err := ResolveScope(q, db)
			if err != nil {
				t.Fatal(err)
			}
			opts.ScopeGroupID = id
		}
		built, err := TranslateWithOptions(q, db, opts)
		if err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		var got []uint
		if err := built.Order("id").Pluck("id", &got).Error; err != nil {
			t.Fatalf("%s: %v", c.query, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s (root %d) = %v, want %v", c.query, c.root, got, c.want)
		}
	}

	q := parseValidated(t, `type = resource COUNT() COUNT_IF(scope = "Work") COUNT_IF(scope != "Work") AS elsewhere`)
	q.EntityType = EntityResource
	built, err := BuildAggregatedGroupBy(q, db, scopeConditionOptions(db, 0))
	if err != nil {
		t.Fatal(err)
	}
	var row struct{ Count, CountIfScope, Elsewhere int }
	if err := built.Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Count != 6 || row.CountIfScope != 2 || row.Elsewhere != 4 {
		t.Errorf("summary = %+v, want 6 resources, 2 in Work, 4 elsewhere", row)
	}
}

func TestScopeConditionErrors(t *testing.T) {
	for _, c := range []struct{ query, at, message string }{
		{`type = resource AND scope = 0`, `0`, "scope = 0 is not a group; leave the condition out to search everywhere"},
		{`type = resource AND scope IN (3, 0)`, `0`, "scope = 0 is not a group; leave the condition out to search everywhere"},
		{`type = resource AND scope ~ "Work"`, `~`, "scope supports =, != and IN"},
		{`type = resource AND scope > 3`, `>`, "scope supports =, != and IN"},
		{`type = resource AND scope IS EMPTY`, `IS`, "scope supports =, != and IN"},
		{`type = resource AND scope BETWEEN 1 AND 2`, `BETWEEN`, "scope supports =, != and IN"},
		{`type = resource AND scope NOT BETWEEN 1 AND 2`, `NOT`, "scope supports =, != and IN"},
		{`type = resource AND scope = "  "`, `"  "`, "scope needs the name or ID of a group"},
		{`type = resource AND scope = 3kb`, `3kb`, "scope needs the name or ID of a group, got 3kb"},
		{`type = resource AND scope = 1.5`, `1.5`, "scope needs the name or ID of a group, got 1.5"},
		{`type = resource AND scope = -7d`, `-7d`, "scope needs the name or ID of a group"},
		{`type = resource SCOPE ("A", "B")`, `(`, `SCOPE takes one group; use scope IN ("A", "B")`},
		{`type = resource scope = "Work"`, `scope`, "a scope condition is part of the filter; write AND before it"},
	} {
		q, err := Parse(c.query)
		if err == nil {
			err = Validate(q)
		}
		var message string
		pos := -1
		var pe *ParseError
		var ve *ValidationError
		switch {
		case errors.As(err, &pe):
			message, pos = pe.Message, pe.Pos
		case errors.As(err, &ve):
			message, pos = ve.Message, ve.Pos
		}
		if message != c.message || pos != strings.LastIndex(c.query, c.at) {
			t.Errorf("%s: got %q at %d, want %q at %d", c.query, message, pos, c.message, strings.LastIndex(c.query, c.at))
		}
	}
}

func TestScopeConditionIsNotTheClause(t *testing.T) {
	for _, c := range []struct {
		query      string
		conditions int
		clause     bool
	}{
		{`scope = "Work"`, 1, false},
		{`SCOPE "Work"`, 0, true},
		{`SCOPE "Work" LIMIT 5`, 0, true},
		{`type = resource AND scope NOT IN ("Work") SCOPE 1 LIMIT 5`, 1, true},
		{`type = resource AND SCOPE != "Work" AND scope != 3`, 2, false},
	} {
		q := parseValidated(t, c.query)
		if got := countScopeConditions(q.Where); got != c.conditions || (q.Scope != nil) != c.clause {
			t.Errorf("%s: %d conditions, clause %v", c.query, got, q.Scope != nil)
		}
	}
}

func TestScopeConditionBindsParams(t *testing.T) {
	db := setupTestDB(t)
	for value, want := range map[any]string{"Work": "", float64(2): "", float64(0): "scope = 0 is not a group"} {
		q, err := Parse(`type = resource AND scope IN ($group)`)
		if err != nil {
			t.Fatal(err)
		}
		if err := BindParams(q, map[string]any{"group": value}); err != nil {
			t.Fatal(err)
		}
		err = Validate(q)
		if want != "" {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%v: got %v, want %q", value, err, want)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		ids, err := ResolveScopeCondition(q.Where.(*BinaryExpr).Right.(*ScopeCondition), db, 0)
		if err != nil || !reflect.DeepEqual(ids, []uint{2}) {
			t.Errorf("%v: resolved %v, %v", value, ids, err)
		}
	}
}

func TestScopeConditionInFilterExpression(t *testing.T) {
	if _, err := parseFilterAndValidate(t, EntityResource, `scope != "Work" AND tags = "a"`); err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		`scope = $group`:            "parameter placeholder $group",
		`tags = "a" scope = "Work"`: "write AND before it",
	} {
		if _, err := parseFilterAndValidate(t, EntityResource, input); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", input, err, want)
		}
	}
}

// A caller that forgets the resolver gets an error, and not a TranslateError,
// which a cross-entity query reads as "this entity does not fit".
func TestScopeConditionWithoutResolverFails(t *testing.T) {
	db := setupTestDB(t)
	for _, query := range []string{`type = resource AND scope = "Work"`, `type = resource AND (name = "x" OR scope != "Work")`} {
		_, err := Translate(parseValidated(t, query), db)
		var scopeErr *ScopeError
		var translateErr *TranslateError
		if !errors.As(err, &scopeErr) || errors.As(err, &translateErr) {
			t.Errorf("%s: got %T %v", query, err, err)
		}
	}
	q := parseValidated(t, `type = resource COUNT_IF(scope = "Work")`)
	q.EntityType = EntityResource
	if _, err := BuildAggregatedGroupBy(q, db, TranslateOptions{}); err == nil {
		t.Error("COUNT_IF(scope = ...) without a resolver did not fail")
	}
}

func TestScopeNotFoundMessages(t *testing.T) {
	db := setupTestDB(t)
	resolve := func(value Node, root uint) string {
		_, err := ResolveScopeCondition(&ScopeCondition{Values: []Node{value}}, db, root)
		if err == nil {
			t.Fatalf("%v resolved", value)
		}
		return err.Error()
	}
	for _, c := range []struct {
		value Node
		root  uint
		want  string
	}{
		{&StringLiteral{Value: "Nope"}, 0, `scope group not found: "Nope"`},
		{&NumberLiteral{Value: 99}, 0, `scope group not found: id 99`},
		{&StringLiteral{Value: "Root"}, 0, `scope group not found: "Root"; for the current root group use the attribute scope="root"`},
		// Confined to Work, group 3 "Archive" exists elsewhere.
		{&StringLiteral{Value: "Archive"}, 2, `scope group not found, or outside your part of the archive: "Archive"`},
		{&StringLiteral{Value: "Nope"}, 2, `scope group not found, or outside your part of the archive: "Nope"`},
		{&NumberLiteral{Value: 3}, 2, `scope group not found, or outside your part of the archive: id 3`},
		{&NumberLiteral{Value: 99}, 2, `scope group not found, or outside your part of the archive: id 99`},
	} {
		if got := resolve(c.value, c.root); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	db.Create(&testGroup{ID: 9, Name: "Work", Meta: `{}`})
	if got := resolve(&StringLiteral{Value: "Work"}, 0); !strings.HasSuffix(got, "Use scope = <id> to specify which group.") {
		t.Errorf("ambiguous name: %q", got)
	}
}

func TestInsertScopeClauseSkipsScopeConditions(t *testing.T) {
	for query, want := range map[string]string{
		`type = resource AND scope != "Trash" LIMIT 3`: `type = resource AND scope != "Trash" SCOPE 5 LIMIT 3`,
		`scope IN (1, 2)`: `scope IN (1, 2) SCOPE 5`,
		`type = note AND scope NOT IN ("a") SCOPE 9`:           `type = note AND scope NOT IN ("a") SCOPE 9`,
		`type = resource AND scope = 1 COUNT_IF(scope = 2)`:    `type = resource AND scope = 1 SCOPE 5 COUNT_IF(scope = 2)`,
		`type = resource SCOPE 9 COUNT_IF(scope = 2) LIMIT 10`: `type = resource SCOPE 9 COUNT_IF(scope = 2) LIMIT 10`,
	} {
		got := InsertScopeClause(query, 5)
		if got != want {
			t.Errorf("InsertScopeClause(%q) = %q, want %q", query, got, want)
		}
		if _, err := Parse(got); err != nil {
			t.Errorf("%q does not parse: %v", got, err)
		}
	}
}

func TestScopeConditionFingerprint(t *testing.T) {
	base := fingerprintQuery(t, `type = resource AND scope = "Work"`, ScopeShapeNone)
	if got := fingerprintQuery(t, `type = resource AND scope = "Home"`, ScopeShapeNone); got != base {
		t.Error("the group's name changed the shape")
	}
	for _, query := range []string{
		`type = resource AND scope != "Work"`, `type = resource AND scope IN ("Work", "Home")`,
		`type = resource SCOPE "Work"`, `type = resource AND name = "Work"`,
	} {
		if got := fingerprintQuery(t, query, ScopeShapeNone); got == base {
			t.Errorf("%s has the shape of scope = ...", query)
		}
	}
}

func TestCompleteScopeCondition(t *testing.T) {
	requireSuggestions(t, `type = resource AND `, "scope")
	requireSuggestions(t, `type = resource AND sco`, "scope")
	requireSuggestions(t, `type = resource AND scope`, "scope")
	requireSuggestions(t, `type = resource AND scope `, "=", "!=", "IN", "NOT IN")
	forbidSuggestions(t, `type = resource AND scope `, "~", ">", "IS EMPTY", `"group name"`)
	requireSuggestions(t, `scope `, "=", `"group name"`)
	forbidSuggestions(t, `type = resource SCOPE `, "=")
	requireSuggestions(t, `type = resource AND scope != `, `"group name"`)
	requireSuggestions(t, `type = resource AND scope NOT IN `, `"group name"`)
	requireSuggestions(t, `type = resource COUNT_IF(scope `, "=")
	requireSuggestions(t, `type = resource AND scope = "Work" `, "AND", "SCOPE")
	forbidSuggestions(t, `type = resource COUNT(`, "scope")
}

// A filter with a few scope conditions gives the planner the subtrees' IDs.
func TestScopeConditionInlinesSubtrees(t *testing.T) {
	db := setupTestDB(t)
	conditions := func(n int) string {
		return `type = resource AND (scope = "Work"` + strings.Repeat(` OR scope = "Work"`, n-1) + `)`
	}
	opts := scopeConditionOptions(db, 0)
	groups := []uint{2, 4}
	var asked [][]uint
	opts.ResolveSubtree = func(_ context.Context, roots []uint) ([]uint, bool) {
		asked = append(asked, roots)
		return groups, true
	}
	const list = "resources.owner_id IN (?,?)"
	for query, want := range map[string]int{
		`type = resource AND scope = "Work"`:                        1,
		`type = resource AND scope != "Work"`:                       0,
		`type = resource AND scope NOT IN ("Work", "Archive")`:      0,
		`type = resource AND scope IN ("Work", "Archive")`:          1,
		`type = resource AND (scope = "Work" OR scope = "Archive")`: 2,
		conditions(maxHintedScopeConditions):                        maxHintedScopeConditions,
		conditions(maxHintedScopeConditions + 1):                    0,
	} {
		sql := explainFlat(t, db, query, EntityResource, opts).SQL
		if got := strings.Count(sql, list); got != want {
			t.Errorf("%s: %d lists, want %d: %s", query, got, want, sql)
		}
		if !strings.Contains(sql, "WITH RECURSIVE") {
			t.Errorf("%s: the CTE must decide membership: %s", query, sql)
		}
	}

	// One read for the groups of one list.
	asked = nil
	explainFlat(t, db, `type = resource AND scope IN ("Work", "Archive")`, EntityResource, opts)
	if !reflect.DeepEqual(asked, [][]uint{{2, 3}}) {
		t.Errorf("asked for %v, want the subtrees of 2 and 3 together", asked)
	}

	// The statement as a whole names a bounded number of groups.
	groups = make([]uint, maxHintedScopeGroups/2)
	if got := len(explainFlat(t, db, conditions(3), EntityResource, opts).Vars); got > maxHintedScopeGroups+20 {
		t.Errorf("%d bind values", got)
	}
}

// PostgreSQL may test each row that a confined caller cannot see against the
// whole subtree, so a row without a visible owner must fail first. For a caller
// who sees all, a row without an owner is outside every scope.
func TestNegatedScopeConditionShape(t *testing.T) {
	db := setupTestDB(t)
	for _, c := range []struct {
		root uint
		et   EntityType
		want string
	}{
		{0, EntityResource, "(resources.owner_id IS NULL OR resources.owner_id NOT IN (WITH RECURSIVE"},
		{0, EntityNote, "(notes.owner_id IS NULL OR notes.owner_id NOT IN (WITH RECURSIVE"},
		{0, EntityGroup, "groups.id NOT IN (WITH RECURSIVE"},
		{1, EntityResource, " THEN resources.owner_id END) IS NOT NULL AND (CASE WHEN resources.owner_id IN ("},
		{1, EntityNote, " THEN notes.owner_id END) IS NOT NULL AND (CASE WHEN notes.owner_id IN ("},
		{1, EntityGroup, "groups.id NOT IN (WITH RECURSIVE"},
	} {
		for _, condition := range []string{`scope != "Work"`, `scope NOT IN ("Work", "Sub-Work")`} {
			sql := explainFlat(t, db, `type = `+c.et.String()+` AND `+condition, c.et, scopeConditionOptions(db, c.root)).SQL
			if !strings.Contains(sql, c.want) || (c.root != 0 && strings.Contains(sql, "IS NULL OR")) {
				t.Errorf("%s of a %s within %d: want %q in %s", condition, c.et, c.root, c.want, sql)
			}
		}
	}
}

// The list names the column itself for a confined caller too, whose owner_id is
// otherwise read through a CASE that no index serves.
func TestScopeConditionListUsesTheColumn(t *testing.T) {
	db := setupTestDB(t)
	opts := scopeConditionOptions(db, 1)
	opts.ResolveSubtree = func(context.Context, []uint) ([]uint, bool) { return []uint{2, 4}, true }
	for et, want := range map[EntityType]string{
		EntityResource: " AND resources.owner_id IN (?,?)",
		EntityNote:     " AND notes.owner_id IN (?,?)",
		EntityGroup:    " AND groups.id IN (?,?)",
	} {
		sql := explainFlat(t, db, `type = `+et.String()+` AND scope = "Work"`, et, opts).SQL
		if !strings.Contains(sql, want) {
			t.Errorf("%s: want %q in %s", et, want, sql)
		}
	}
}
