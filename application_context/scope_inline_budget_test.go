package application_context

import (
	"errors"
	"strings"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"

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

// A counted statement (every use of the set and every other bind known) inlines
// up to the whole parameter ceiling, as the base commit did, so the dashboard
// keeps its date-index plan for every subtree it could serve before (#112).
func TestCountedScopeSetInlinesUpToTheCeiling(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	limit := (32766 - dashboardOtherBinds) / 6
	if _, arg := idSetConditionCounted(ctx.db, "owner_id", idRange(limit), 6, dashboardOtherBinds); func() bool { _, ok := arg.([]uint); return !ok }() {
		t.Fatalf("%d ids used 6 times should stay inline on SQLite", limit)
	}
	if cond, _ := idSetConditionCounted(ctx.db, "owner_id", idRange(limit+1), 6, dashboardOtherBinds); !strings.Contains(cond, "json_each") {
		t.Fatalf("%d ids used 6 times should bind one JSON parameter: %q", limit+1, cond)
	}
}

// A subtree past the materialisation ceiling is an error, not a truncated
// allow-list that answers reads with part of what the principal may see.
func TestSubtreePastTheCeilingIsAnError(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	root := models.Group{Name: "ceiling-root"}
	if err := ctx.db.Create(&root).Error; err != nil {
		t.Fatalf("create root: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := ctx.db.Create(&models.Group{Name: "ceiling-child", OwnerId: &root.ID}).Error; err != nil {
			t.Fatalf("create child: %v", err)
		}
	}
	defer func(old int) { maxSubtreeGroupIDs = old }(maxSubtreeGroupIDs)
	maxSubtreeGroupIDs = 3
	if ids, err := ctx.collectSubtreeGroupIDs(root.ID); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("collectSubtreeGroupIDs = %d ids, %v; want errSubtreeTooLarge", len(ids), err)
	}
	maxSubtreeGroupIDs = 4
	if ids, err := ctx.collectSubtreeGroupIDs(root.ID); err != nil || len(ids) != 4 {
		t.Fatalf("collectSubtreeGroupIDs at the ceiling = %d ids, %v; want all 4", len(ids), err)
	}
}

// A scoped principal whose subtree cannot be read gets an error from its
// reads, not an empty answer that looks like "you can see nothing"; a
// principal with no scope group still gets the quiet empty answer.
func TestUnreadableSubtreeFailsScopedReads(t *testing.T) {
	ctx := createTestContextWithPlugins(t, "")
	root := models.Group{Name: "unreadable-root"}
	if err := ctx.db.Create(&root).Error; err != nil {
		t.Fatalf("create root: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := ctx.db.Create(&models.Group{Name: "unreadable-child", OwnerId: &root.ID}).Error; err != nil {
			t.Fatalf("create child: %v", err)
		}
	}
	if err := ctx.db.Create(&models.Note{Name: "unreadable-note", OwnerId: &root.ID}).Error; err != nil {
		t.Fatalf("create note: %v", err)
	}
	defer func(old int) { maxSubtreeGroupIDs = old }(maxSubtreeGroupIDs)

	// Bound while the subtree was readable, then its live lookup fails: the
	// group detail read fails rather than show the group without its edges.
	bound := ctx.WithPrincipal(scopedGuest(root.ID))
	maxSubtreeGroupIDs = 2
	if g, err := bound.GetGroup(root.ID); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("GetGroup after a failed live lookup = %v, %v; want errSubtreeTooLarge", g, err)
	}

	scoped := ctx.WithPrincipal(scopedGuest(root.ID))
	if notes, err := scoped.GetNotes(0, 10, &query_models.NoteQuery{}); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("scoped GetNotes = %d notes, %v; want errSubtreeTooLarge", len(notes), err)
	}
	if res, err := scoped.GlobalSearch(&query_models.GlobalSearchQuery{Query: "unreadable", Limit: 10}); err == nil && res != nil && res.Total == 0 {
		t.Fatalf("scoped GlobalSearch answered an empty success for an unreadable subtree")
	}
	if _, err := scoped.GetRecentActivity(10); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("scoped activity feed error = %v; want errSubtreeTooLarge", err)
	}
	if _, err := scoped.NoteMetaKeys(); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("scoped note meta keys error = %v; want errSubtreeTooLarge", err)
	}
	if _, err := scoped.GetRelations(0, 10, &query_models.GroupRelationshipQuery{}); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("scoped relations error = %v; want errSubtreeTooLarge", err)
	}
	if _, err := scoped.GetRelationsCount(&query_models.GroupRelationshipQuery{}); !errors.Is(err, errSubtreeTooLarge) {
		t.Fatalf("scoped relation count error = %v; want errSubtreeTooLarge", err)
	}
	var marked interface{ ScopeUnavailable() bool }
	if _, err := scoped.GetNotes(0, 10, &query_models.NoteQuery{}); !errors.As(err, &marked) {
		t.Fatalf("scoped GetNotes error %v is not marked for the HTTP layer", err)
	}

	noScope := ctx.WithPrincipal(&auth.Principal{UserID: 43, Role: models.RoleGuest})
	if notes, err := noScope.GetNotes(0, 10, &query_models.NoteQuery{}); err != nil || len(notes) != 0 {
		t.Fatalf("no-scope guest GetNotes = %d notes, %v; want empty and nil", len(notes), err)
	}
	if feed, err := noScope.GetRecentActivity(10); err != nil || len(feed) != 0 {
		t.Fatalf("no-scope guest activity = %d entries, %v; want empty and nil", len(feed), err)
	}
	if keys, err := noScope.NoteMetaKeys(); err != nil || len(keys) != 0 {
		t.Fatalf("no-scope guest meta keys = %v, %v; want empty and nil", keys, err)
	}
	if n, err := noScope.GetRelationsCount(&query_models.GroupRelationshipQuery{}); err != nil || n != 0 {
		t.Fatalf("no-scope guest relation count = %d, %v; want 0 and nil", n, err)
	}
}
