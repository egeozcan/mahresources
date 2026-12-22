package mrql

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ResolveScope resolves a Query's Scope clause to a concrete group ID.
// Returns 0 if no scope is set (global/no filter).
// For numeric scope: verifies group exists (error if not).
// For string scope: case-insensitive lookup (error if not found or ambiguous).
func ResolveScope(q *Query, db *gorm.DB) (uint, error) {
	return resolveScope(q, db, 0)
}

// ResolveScopeWithin resolves a scope while hiding groups outside allowedRoot's
// ownership subtree. An out-of-subtree ID/name is indistinguishable from a
// nonexistent group, preventing scoped principals from enumerating global group
// metadata through SCOPE diagnostics.
func ResolveScopeWithin(q *Query, db *gorm.DB, allowedRoot uint) (uint, error) {
	return resolveScope(q, db, allowedRoot)
}

func resolveScope(q *Query, db *gorm.DB, allowedRoot uint) (uint, error) {
	if q.Scope == nil {
		return 0, nil
	}
	if err := CheckScopeLiteral(q); err != nil {
		return 0, err
	}
	if v, ok := q.Scope.Value.(*NumberLiteral); ok && v.Value == 0 {
		return 0, nil
	}
	lookup := NewScopeLookup(allowedRoot)
	if err := lookup.load(db, []Node{q.Scope.Value}); err != nil {
		return 0, err
	}
	return lookup.group(q.Scope.Value, "SCOPE <id>")
}

// scopeNotFound says a group does not exist. For a confined caller the message
// covers both reasons at once, so a group outside its subtree cannot be told
// from one that does not exist, and the reader still learns that the group may
// be there for others.
func scopeNotFound(group string, tok Token, allowedRoot uint) *ScopeError {
	message := "scope group not found: " + group
	if allowedRoot > 0 {
		message = "scope group not found, or outside your part of the archive: " + group
	}
	return &ScopeError{Message: message, Pos: tok.Pos, Length: tok.Length}
}

// CheckScopeLiteral checks the parts of a SCOPE clause that do not depend on
// stored groups: a numeric scope is a plain integer ID. Whether that group, or
// a group with a named scope, exists is decided only by ResolveScope.
func CheckScopeLiteral(q *Query) error {
	if q.Scope == nil {
		return nil
	}
	v, ok := q.Scope.Value.(*NumberLiteral)
	if !ok {
		return nil
	}
	if v.Unit != "" {
		return &ScopeError{
			Message: fmt.Sprintf("SCOPE does not accept unit suffixes, got %q", v.Token.Value),
			Pos:     v.Token.Pos,
			Length:  v.Token.Length,
		}
	}
	if v.Value != float64(int64(v.Value)) {
		return &ScopeError{
			Message: fmt.Sprintf("SCOPE requires an integer group ID, got %v", v.Value),
			Pos:     v.Token.Pos,
			Length:  v.Token.Length,
		}
	}
	return nil
}

// ScopeContains reports whether candidate is allowedRoot or one of its
// descendants, by the same definition of a subtree as query scoping.
func ScopeContains(db *gorm.DB, allowedRoot, candidate uint) (bool, error) {
	if allowedRoot == 0 || candidate == 0 {
		return false, nil
	}
	within, err := GroupsWithin(db, allowedRoot, []uint{candidate})
	return within[candidate], err
}

// UnresolvedScopeSentinel is a scope ID that guarantees empty results.
// Used when scope resolution fails for internal callers (ownerless entities).
const UnresolvedScopeSentinel = ^uint(0) >> 1

// ScopeError is returned when scope resolution fails.
type ScopeError struct {
	Message string
	Pos     int
	Length  int
	// MissingName is the group name that was not found, so that a caller who
	// can read the visible names may suggest one.
	MissingName string
}

func (e *ScopeError) Error() string { return e.Message }

// SubtreeCTE selects every group ID in the subtree rooted at its one bind
// value, the root included, at any depth. It is the one definition of a
// subtree: SCOPE, the MRQL visibility of a confined principal, and the
// principal's own allow-list (application_context collectSubtreeGroupIDs) all
// use it, so they cannot disagree. UNION, not UNION ALL, deduplicates inside
// the recursion, so a group-tree cycle (which write-time guards prevent, but
// a direct DB edit or an import could introduce) terminates.
const SubtreeCTE = SubtreeCTEDefinition + ` SELECT id FROM scope_tree`

// SubtreeCTEDefinition is SubtreeCTE's WITH clause alone, for a statement that
// names the subtree more than once and wants it bound once: put it first,
// reference `(SELECT id FROM scope_tree)` wherever the subtree is needed.
const SubtreeCTEDefinition = `WITH RECURSIVE scope_tree(id) AS (
	SELECT id FROM groups WHERE id = ?
	UNION
	SELECT g.id FROM groups g
	INNER JOIN scope_tree st ON g.owner_id = st.id
)`

const scopeCTE = SubtreeCTE

// ApplyScopeCTE injects an inline recursive CTE into a GORM query.
// For EntityGroup: WHERE groups.id IN (CTE) — includes the scoped group itself.
// For other types: WHERE <table>.owner_id IN (CTE) — entities owned by subtree
// groups. The column is qualified with the entity's table: a GROUP BY over a
// relation joins groups (or another table with an id), and an unqualified
// column there is ambiguous.
// When scopeGroupID doesn't exist, the CTE returns zero rows = no results.
func ApplyScopeCTE(db *gorm.DB, entityType EntityType, scopeGroupID uint) *gorm.DB {
	return db.Where(fmt.Sprintf("%s IN (%s)", scopeOwnerColumn(entityType), scopeCTE), scopeGroupID)
}

// ApplyScopeCTEToListed is ApplyScopeCTE for a statement that lists the rows it
// reads, or the rows they are linked to. SQLite cannot count the subtree, so it
// may start from every entity in it and look for the listed ones there. The
// unary + takes the scope out of its choice of index and keeps it on the list.
func ApplyScopeCTEToListed(db *gorm.DB, entityType EntityType, scopeGroupID uint) *gorm.DB {
	column := scopeOwnerColumn(entityType)
	if db.Dialector.Name() != "postgres" {
		column = "+" + column
	}
	return db.Where(fmt.Sprintf("%s IN (%s)", column, scopeCTE), scopeGroupID)
}

// scopeOwnerColumn is the column that places an entity in the group tree.
func scopeOwnerColumn(entityType EntityType) string {
	if entityType == EntityGroup {
		return "groups.id"
	}
	return entityTableName(entityType) + ".owner_id"
}

// SubtreeResolver returns the IDs of the groups in the subtrees of roots, roots
// included. ok=false means "no hint": the CTE alone filters. An empty list with
// ok=true means that no root exists, which matches nothing, as the CTE
// would.
type SubtreeResolver func(ctx context.Context, roots []uint) (ids []uint, ok bool)

// applyScope restricts db to the scope subtree with ApplyScopeCTE and, when
// opts.ResolveSubtree supplies the subtree's group IDs, also names them inline.
// The CTE stays the authority: it is evaluated in the statement's own
// snapshot, so a group moved out of the subtree after the IDs were read is
// still excluded. The inline list is a planner hint: behind the CTE alone
// Postgres assumes ~121 groups and can walk a whole created_at index to fill a
// small LIMIT, while the list lets it estimate from the owners' real row
// counts.
func applyScope(db *gorm.DB, entityType EntityType, opts TranslateOptions) *gorm.DB {
	scoped := ApplyScopeCTE(db, entityType, opts.ScopeGroupID)
	if opts.ResolveSubtree == nil {
		return scoped
	}
	ctx := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		ctx = db.Statement.Context
	}
	ids, ok := opts.ResolveSubtree(ctx, []uint{opts.ScopeGroupID})
	if !ok {
		return scoped
	}
	if len(ids) == 0 {
		return scoped.Where("1 = 0")
	}
	if entityType == EntityGroup {
		return scoped.Where("groups.id IN ?", ids)
	}
	return scoped.Where(fmt.Sprintf("%s.owner_id IN ?", entityTableName(entityType)), ids)
}
