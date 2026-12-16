package application_context

import (
	"strings"
	"testing"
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
	if cond, _ := sf.condition(db, "owner_id"); cond != "owner_id IN ?" {
		t.Errorf("allow-list within the budget: %q, want inline", cond)
	}
	sf = &scopeFilter{allowed: idRange(sqliteInlineIDBudget + 1)}
	if cond, _ := sf.condition(db, "owner_id"); !strings.Contains(cond, "json_each") {
		t.Errorf("allow-list past the budget: %q, want one JSON parameter", cond)
	}
}
