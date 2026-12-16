package application_context

import (
	"strings"
	"testing"

	"gorm.io/gorm"
)

func idRange(n int) []uint {
	ids := make([]uint, n)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	return ids
}

// A set stays inline while the statement's uses of it fit the engine's inline
// budget, so subtrees that fit before keep the plans SQLite chooses for an id
// list it can count; past the budget it is one JSON parameter (#112).
func TestScopeSetInlinesWithinTheBudget(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	db := ctx.db
	for _, c := range []struct {
		n, uses int
		inline  bool
	}{
		{sqliteInlineIDBudget, 1, true},
		{sqliteInlineIDBudget + 1, 1, false},
		{sqliteInlineIDBudget / 6, 6, true},
		{sqliteInlineIDBudget/6 + 1, 6, false},
	} {
		cond, arg := idSetCondition(db, "owner_id", idRange(c.n), c.uses)
		_, isList := arg.([]uint)
		if isList != c.inline || strings.Contains(cond, "json_each") == c.inline {
			t.Errorf("%d ids used %d times: %q (inline %v), want inline %v", c.n, c.uses, cond, isList, c.inline)
		}
	}
	sf := &scopeFilter{allowed: idRange(sqliteInlineIDBudget)}
	if cond, _ := sf.condition(db, "owner_id", 1); cond != "owner_id IN ?" {
		t.Errorf("allow-list within the budget: %q, want inline", cond)
	}
	sf = &scopeFilter{allowed: idRange(sqliteInlineIDBudget + 1)}
	if cond, _ := sf.condition(db, "owner_id", 1); !strings.Contains(cond, "json_each") {
		t.Errorf("allow-list past the budget: %q, want one JSON parameter", cond)
	}
}

// postgresNamed reports the postgres dialect over another dialector, enough
// for the inline/JSON choice, which reads only the dialect name.
type postgresNamed struct{ gorm.Dialector }

func (postgresNamed) Name() string { return "postgres" }

// Postgres has its own, larger inline budget, divided by uses the same way.
func TestScopeSetInlinesWithinThePostgresBudget(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	db := &gorm.DB{Config: &gorm.Config{Dialector: postgresNamed{ctx.db.Dialector}}}
	for _, c := range []struct {
		n, uses int
		inline  bool
	}{
		{postgresInlineIDBudget, 1, true},
		{postgresInlineIDBudget + 1, 1, false},
		{postgresInlineIDBudget / 4, 4, true},
		{postgresInlineIDBudget/4 + 1, 4, false},
	} {
		cond, arg := idSetCondition(db, "owner_id", idRange(c.n), c.uses)
		_, isList := arg.([]uint)
		if isList != c.inline || strings.Contains(cond, "jsonb_array_elements_text") == c.inline {
			t.Errorf("%d ids used %d times: %q (inline %v), want inline %v", c.n, c.uses, cond, isList, c.inline)
		}
	}
}
