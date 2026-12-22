package mrql

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A recursive CTE in the scope filter hides the subtree's size from the
// planner. Postgres guessed 121 groups and walked created_at backwards through
// 1.9M resources to find 12 images of a two-group subtree (2.5 s); the same
// query with the two IDs inline used the owner index (4 ms). A resolver lets the
// executor hand the translator the subtree's IDs; the CTE stays beside them as
// the authority, evaluated in the statement's own snapshot.

func TestScope_ResolvedSubtreeIsInlinedBesideTheCTE(t *testing.T) {
	db := setupTestDB(t)
	var asked []uint
	opts := TranslateOptions{
		ScopeGroupID: 1,
		ResolveSubtree: func(_ context.Context, roots []uint) ([]uint, bool) {
			asked = roots
			return []uint{1, 7}, true
		},
	}
	for _, et := range []EntityType{EntityResource, EntityNote, EntityGroup} {
		st := explainFlat(t, db, `type = "`+et.String()+`"`, et, opts)
		up := strings.ToUpper(st.SQL)
		if !strings.Contains(up, "RECURSIVE") {
			t.Errorf("%s: the CTE must still decide membership: %s", et, st.SQL)
		}
		col := entityTableName(et) + ".owner_id IN (?,?)"
		if et == EntityGroup {
			col = "groups.id IN (?,?)"
		}
		if !strings.Contains(st.SQL, col) {
			t.Errorf("%s: want %q in %s", et, col, st.SQL)
		}
	}
	if !reflect.DeepEqual(asked, []uint{1}) {
		t.Errorf("resolver asked for roots %v, want 1", asked)
	}
}

func TestScope_UnresolvedSubtreeKeepsTheCTE(t *testing.T) {
	db := setupTestDB(t)
	opts := TranslateOptions{
		ScopeGroupID:   1,
		ResolveSubtree: func(context.Context, []uint) ([]uint, bool) { return nil, false },
	}
	st := explainFlat(t, db, `type = "resource"`, EntityResource, opts)
	if !strings.Contains(strings.ToUpper(st.SQL), "RECURSIVE") || strings.Contains(st.SQL, "owner_id IN ?") || strings.Contains(st.SQL, "owner_id IN (?") {
		t.Errorf("a resolver that declines should leave the CTE alone: %s", st.SQL)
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
		ResolveSubtree: func(context.Context, []uint) ([]uint, bool) { return []uint{}, true },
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

// The IDs are read before the query runs, so a group can leave the subtree in
// between. A stale list must not widen the result: the CTE, evaluated in the
// query's own snapshot, still decides.
func TestScope_StaleResolvedSubtreeCannotWidenTheScope(t *testing.T) {
	db := setupTestDB(t)
	// Group 3 (Archive) is outside group 1's subtree; give it a resource.
	if err := db.Table("resources").Where("id = ?", 2).Update("owner_id", 3).Error; err != nil {
		t.Fatal(err)
	}
	var outside int64
	if err := db.Table("resources").Where("owner_id = ?", 3).Count(&outside).Error; err != nil {
		t.Fatal(err)
	}
	if outside == 0 {
		t.Fatal("fixture: expected a resource owned by group 3")
	}
	q, err := Parse(`type = "resource"`)
	if err != nil {
		t.Fatal(err)
	}
	q.EntityType = EntityResource
	built, err := TranslateWithOptions(q, db, TranslateOptions{
		ScopeGroupID:   1,
		ResolveSubtree: func(context.Context, []uint) ([]uint, bool) { return []uint{1, 2, 3, 4, 5}, true },
	})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := built.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("expected in-scope rows")
	}
	for _, r := range rows {
		if fmt.Sprint(r["owner_id"]) == "3" {
			t.Errorf("row owned by out-of-scope group 3 leaked: %v", r)
		}
	}
}
