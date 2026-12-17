package mrql

import (
	"strings"
	"testing"
)

func TestResolveScopeNil(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{}
	id, err := ResolveScope(q, db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 0 {
		t.Errorf("expected 0 for nil scope, got %d", id)
	}
}

func TestResolveScopeNumericExists(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{
		Scope: &ScopeClause{
			Value: &NumberLiteral{Value: 1},
		},
	}
	id, err := ResolveScope(q, db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 1 {
		t.Errorf("expected 1, got %d", id)
	}
}

func TestResolveScopeNumericNotFound(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{
		Scope: &ScopeClause{
			Value: &NumberLiteral{Value: 9999},
		},
	}
	_, err := ResolveScope(q, db)
	if err == nil {
		t.Fatal("expected error for nonexistent group ID")
	}
}

func TestResolveScopeStringExists(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{
		Scope: &ScopeClause{
			Value: &StringLiteral{Value: "Vacation"},
		},
	}
	id, err := ResolveScope(q, db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 1 {
		t.Errorf("expected 1, got %d", id)
	}
}

func TestResolveScopeCaseInsensitive(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{
		Scope: &ScopeClause{
			Value: &StringLiteral{Value: "vacation"},
		},
	}
	id, err := ResolveScope(q, db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 1 {
		t.Errorf("expected 1, got %d", id)
	}
}

func TestResolveScopeStringNotFound(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{
		Scope: &ScopeClause{
			Value: &StringLiteral{Value: "Nonexistent"},
		},
	}
	_, err := ResolveScope(q, db)
	if err == nil {
		t.Fatal("expected error for nonexistent group name")
	}
}

func TestResolveScopeAmbiguousName(t *testing.T) {
	db := setupTestDB(t)
	db.Create(&testGroup{ID: 100, Name: "vacation", Meta: `{}`})
	q := &Query{
		Scope: &ScopeClause{
			Value: &StringLiteral{Value: "Vacation"},
		},
	}
	_, err := ResolveScope(q, db)
	if err == nil {
		t.Fatal("expected error for ambiguous group name")
	}
}

func TestResolveScopeWithinSubtree(t *testing.T) {
	db := setupTestDB(t)
	inside := &Query{Scope: &ScopeClause{Value: &StringLiteral{Value: "Work"}}}
	id, err := ResolveScopeWithin(inside, db, 1)
	if err != nil || id != 2 {
		t.Fatalf("resolve in-scope group = %d, %v; want 2", id, err)
	}

	for _, outside := range []Node{
		&NumberLiteral{Value: 3},
		&StringLiteral{Value: "Archive"},
	} {
		q := &Query{Scope: &ScopeClause{Value: outside}}
		if _, err := ResolveScopeWithin(q, db, 1); err == nil {
			t.Fatalf("expected out-of-scope value %#v to be hidden", outside)
		}
	}
	allowed, err := ScopeContains(db, 1, 4)
	if err != nil || !allowed {
		t.Fatalf("nested group should be in scope: allowed=%v err=%v", allowed, err)
	}
	allowed, err = ScopeContains(db, 1, 3)
	if err != nil || allowed {
		t.Fatalf("sibling root should be out of scope: allowed=%v err=%v", allowed, err)
	}
}

func TestResolveScopeZero(t *testing.T) {
	db := setupTestDB(t)
	q := &Query{
		Scope: &ScopeClause{
			Value: &NumberLiteral{Value: 0},
		},
	}
	id, err := ResolveScope(q, db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id != 0 {
		t.Errorf("expected 0 for SCOPE 0, got %d", id)
	}
}

func TestApplyScopeCTEResourceSubtree(t *testing.T) {
	db := setupTestDB(t)
	result := db.Table("resources")
	result = ApplyScopeCTE(result, EntityResource, 1)
	var resources []testResource
	if err := result.Find(&resources).Error; err != nil {
		t.Fatalf("query error: %v", err)
	}
	if len(resources) != 2 {
		t.Errorf("expected 2, got %d", len(resources))
	}
}

func TestApplyScopeCTEGroupInclusive(t *testing.T) {
	db := setupTestDB(t)
	result := db.Table("groups")
	result = ApplyScopeCTE(result, EntityGroup, 1)
	var groups []testGroup
	if err := result.Find(&groups).Error; err != nil {
		t.Fatalf("query error: %v", err)
	}
	if len(groups) != 4 {
		t.Errorf("expected 4, got %d", len(groups))
	}
}

func TestApplyScopeCTENonexistentIDEmpty(t *testing.T) {
	db := setupTestDB(t)
	result := db.Table("resources")
	result = ApplyScopeCTE(result, EntityResource, 99999)
	var resources []testResource
	if err := result.Find(&resources).Error; err != nil {
		t.Fatalf("query error: %v", err)
	}
	if len(resources) != 0 {
		t.Errorf("expected 0 for nonexistent scope, got %d", len(resources))
	}
}

// An ambiguous named scope lists each match's parent, but a confined caller's
// scope root has a parent outside the subtree: its id must not appear (#158).
// A visible parent is still listed, and an unconfined caller sees all of them.
func TestResolveScopeWithinAmbiguityHidesTheRootsParent(t *testing.T) {
	db := setupTestDB(t)
	hidden := uint(9000)
	root := uint(9001)
	db.Create(&testGroup{ID: hidden, Name: "hidden parent", Meta: `{}`})
	db.Create(&testGroup{ID: root, Name: "Twin", Meta: `{}`, OwnerID: &hidden})
	db.Create(&testGroup{ID: 9002, Name: "twin", Meta: `{}`, OwnerID: &root})
	q := &Query{Scope: &ScopeClause{Value: &StringLiteral{Value: "twin"}}}

	_, err := ResolveScopeWithin(q, db, root)
	if err == nil {
		t.Fatal("expected an ambiguity error")
	}
	if strings.Contains(err.Error(), "parentId=9000") {
		t.Fatalf("scoped ambiguity diagnostic leaks the scope root's hidden parent: %s", err)
	}
	if !strings.Contains(err.Error(), "parentId=9001") {
		t.Fatalf("scoped ambiguity diagnostic lost a visible parent: %s", err)
	}

	_, err = ResolveScope(q, db)
	if err == nil || !strings.Contains(err.Error(), "parentId=9000") {
		t.Fatalf("unconfined ambiguity diagnostic = %v, want the real parent listed", err)
	}
}
