package mrql

import (
	"strings"
	"testing"
)

// A recursive CTE in the scope filter hides the subtree's size from the
// planner. Postgres guessed 121 groups and walked created_at backwards through
// 1.9M resources to find 12 images of a two-group subtree (2.5 s); the same
// query with the two IDs inline used the owner index (4 ms). A resolver lets the
// executor hand the translator the subtree's IDs.

func TestScope_ResolvedSubtreeIsInlined(t *testing.T) {
	db := setupTestDB(t)
	var asked uint
	opts := TranslateOptions{
		ScopeGroupID: 1,
		ResolveSubtree: func(root uint) ([]uint, bool) {
			asked = root
			return []uint{1, 7}, true
		},
	}
	for _, et := range []EntityType{EntityResource, EntityNote, EntityGroup} {
		st := explainFlat(t, db, `type = "`+et.String()+`"`, et, opts)
		up := strings.ToUpper(st.SQL)
		if strings.Contains(up, "RECURSIVE") {
			t.Errorf("%s: resolved scope should not use the CTE: %s", et, st.SQL)
		}
		col := entityTableName(et) + ".owner_id IN (?,?)"
		if et == EntityGroup {
			col = "groups.id IN (?,?)"
		}
		if !strings.Contains(st.SQL, col) {
			t.Errorf("%s: want %q in %s", et, col, st.SQL)
		}
	}
	if asked != 1 {
		t.Errorf("resolver asked for root %d, want 1", asked)
	}
}

func TestScope_UnresolvedSubtreeKeepsTheCTE(t *testing.T) {
	db := setupTestDB(t)
	opts := TranslateOptions{
		ScopeGroupID:   1,
		ResolveSubtree: func(uint) ([]uint, bool) { return nil, false },
	}
	st := explainFlat(t, db, `type = "resource"`, EntityResource, opts)
	if !strings.Contains(strings.ToUpper(st.SQL), "RECURSIVE") {
		t.Errorf("a resolver that declines should leave the CTE: %s", st.SQL)
	}
}

func TestScope_EmptyResolvedSubtreeMatchesNothing(t *testing.T) {
	db := setupTestDB(t)
	q, err := Parse(`type = "resource"`)
	if err != nil {
		t.Fatal(err)
	}
	q.EntityType = EntityResource
	built, err := TranslateWithOptions(q, db, TranslateOptions{
		ScopeGroupID:   1,
		ResolveSubtree: func(uint) ([]uint, bool) { return []uint{}, true },
	})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := built.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("an empty subtree (missing scope group) must match nothing, got %d rows", len(rows))
	}
}
