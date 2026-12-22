package mrql

import (
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A linked field, such as notes.noteType on a resource, tests a field of the
// items linked to a row. It takes one step (the link) and one field of the
// linked item. A condition holds when at least one linked item matches; a
// negated operator holds when none does, so a row without links matches it.

// linkedRoot describes the link a field name starts with.
type linkedRoot struct {
	entity EntityType // the type of the linked items
	table  string     // their table
	// junction is set for a many-to-many link; the linked rows of an
	// own-contents field name the row in their owner_id instead.
	junction *junctionRelation
}

// linkedRootNames are the relation names that can start a linked field on some
// entity type.
var linkedRootNames = map[string]bool{
	"resources": true, "notes": true, "groups": true, "group": true,
	"ownResources": true, "ownNotes": true,
}

var linkedEntities = map[string]EntityType{
	"resources": EntityResource, "notes": EntityNote, "groups": EntityGroup,
}

// lookupLinkedRoot resolves a relation name on an entity type.
func lookupLinkedRoot(entityType EntityType, name string) (linkedRoot, bool) {
	fd, ok := LookupField(entityType, name)
	if !ok || fd.Type != FieldRelation {
		return linkedRoot{}, false
	}
	if table, owned := ownedTables[fd.Column]; owned {
		return linkedRoot{entity: linkedEntities[table], table: table}, true
	}
	if rel, ok := lookupJunction(entityType, fd.Column); ok && linkedEntities[rel.relatedTable] != EntityUnspecified {
		return linkedRoot{entity: linkedEntities[rel.relatedTable], table: rel.relatedTable, junction: &rel}, true
	}
	return linkedRoot{}, false
}

// isLinkedField reports whether a field names a field of linked items. The
// <relation>.count pseudo-field is about the link itself.
func isLinkedField(f *FieldExpr) bool {
	if f == nil || len(f.Parts) < 2 || !linkedRootNames[f.Parts[0].Value] {
		return false
	}
	return len(f.Parts) > 2 || f.Parts[1].Value != "count"
}

// isLinkedFieldOnAnyEntity reports whether some entity type accepts f as a
// linked field.
func isLinkedFieldOnAnyEntity(f *FieldExpr) bool {
	for _, entityType := range []EntityType{EntityResource, EntityNote, EntityGroup} {
		if _, err := checkLinkedField(f, entityType); err == nil {
			return true
		}
	}
	return false
}

// linkedLeaf is the field on the linked item itself: notes.meta.due gives
// meta.due.
func linkedLeaf(f *FieldExpr) *FieldExpr {
	return &FieldExpr{Parts: f.Parts[1:]}
}

// ReadsLinkedRows reports whether a field tests rows other than the queried
// one through a link: what a group owns, or a field of a linked item. A
// note-app grant refuses these, because the answer describes rows the grant
// does not return.
func ReadsLinkedRows(f *FieldExpr) bool {
	if f == nil || len(f.Parts) == 0 {
		return false
	}
	if fd, ok := groupIndex[f.Parts[0].Value]; ok && ownedTables[fd.Column] != "" {
		return true
	}
	return isLinkedField(f)
}

func linkedFieldError(f *FieldExpr, format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...), Pos: f.Pos(), Length: len(f.Name())}
}

// checkLinkedField resolves a linked field and refuses a shape that a filter
// cannot use. It returns the entity type the leaf is read on.
func checkLinkedField(f *FieldExpr, entityType EntityType) (EntityType, error) {
	root, leaf := f.Parts[0].Value, f.Parts[1].Value
	if entityType == EntityUnspecified {
		return EntityUnspecified, linkedFieldError(f, "%s requires an explicit entity type (e.g. type = \"resource\")", f.Name())
	}
	link, ok := lookupLinkedRoot(entityType, root)
	if !ok {
		return EntityUnspecified, linkedFieldError(f, "unknown or invalid field %q for entity type %s", root, entityType)
	}
	if leaf == "meta" {
		if len(f.Parts) == 2 {
			return EntityUnspecified, linkedFieldError(f, "%s.meta requires a key (e.g. %s.meta.mykey)", root, root)
		}
		return link.entity, nil
	}
	if len(f.Parts) > 2 {
		if leaf == "tags" {
			return EntityUnspecified, linkedFieldError(f, "tags match by name; use %s.tags = \"...\"", root)
		}
		return EntityUnspecified, linkedFieldError(f, "only one step is allowed after %s", root)
	}
	fd, ok := LookupField(link.entity, leaf)
	switch {
	case !ok:
		return EntityUnspecified, linkedFieldError(f, "unknown field %q in %q: a %s has no such field", leaf, f.Name(), link.entity)
	case fd.Column == shareTokenColumn:
		return EntityUnspecified, linkedFieldError(f, "%s is not supported; shared can only be tested on the note itself", f.Name())
	case fd.Type == FieldRelation && leaf != "tags":
		return EntityUnspecified, linkedFieldError(f, "%s is not supported; after %s use a plain field, tags or meta.<key>", f.Name(), root)
	}
	return link.entity, nil
}

// validateLinkedNode validates a condition on a linked field as the same
// condition on the linked item. handled is false for any other condition.
func validateLinkedNode(node Node, entityType EntityType) (handled bool, err error) {
	switch n := node.(type) {
	case *ComparisonExpr:
		if !isLinkedField(n.Field) {
			return false, nil
		}
		linked, err := checkLinkedField(n.Field, entityType)
		if err != nil {
			return true, err
		}
		inner := *n
		inner.Field = linkedLeaf(n.Field)
		return true, validateNode(&inner, linked)
	case *InExpr:
		if !isLinkedField(n.Field) {
			return false, nil
		}
		linked, err := checkLinkedField(n.Field, entityType)
		if err != nil {
			return true, err
		}
		inner := *n
		inner.Field = linkedLeaf(n.Field)
		return true, validateNode(&inner, linked)
	case *IsExpr:
		if !isLinkedField(n.Field) {
			return false, nil
		}
		if _, err := checkLinkedField(n.Field, entityType); err != nil {
			return true, err
		}
		root := n.Field.Parts[0].Value
		if n.Field.Parts[1].Value == "tags" {
			return true, linkedFieldError(n.Field, "%s.tags IS %s is not supported; use %s.tags = \"...\" for tag comparisons", root, isTestName(n), root)
		}
		if !n.IsNull {
			return true, linkedFieldError(n.Field, "%s does not support IS EMPTY; use %s IS EMPTY, %s IS NULL or %s = \"...\" instead", n.Field.Name(), root, n.Field.Name(), n.Field.Name())
		}
		return true, nil
	}
	return false, nil
}

func isTestName(n *IsExpr) string {
	if n.IsNull {
		return "NULL"
	}
	return "EMPTY"
}

// linkedFieldKeyError refuses a linked field as a sort key, a group key or an
// aggregate argument: a row can have many linked items, so there is no single
// value.
func linkedFieldKeyError(f *FieldExpr) error {
	root := f.Parts[0].Value
	return linkedFieldError(f, "%s can only be used in a filter; use %s.count to sort, group or aggregate by the number of linked items", f.Name(), root)
}

// translateLinked builds the condition on a linked field from the translation
// of the same condition on the linked item. negated is true for an operator
// that asks for no matching linked item; leaf is then its positive form.
func (tc *translateContext) translateLinked(db *gorm.DB, f *FieldExpr, negated bool, leaf Node) (*gorm.DB, error) {
	link, ok := lookupLinkedRoot(tc.entityType, f.Parts[0].Value)
	if !ok {
		// The field belongs to another entity type's branch of an OR.
		if isLinkedFieldOnAnyEntity(f) {
			return db.Where("1 = 0"), nil
		}
		return nil, unknownFieldError(f.Name(), f.Pos())
	}
	if _, err := checkLinkedField(f, tc.entityType); err != nil {
		return nil, &TranslateError{Message: err.(*ValidationError).Message, Pos: f.Pos()}
	}

	match, err := tc.linkedMatch(link.entity, f, leaf)
	if err != nil {
		return nil, err
	}

	in := "IN"
	if negated {
		in = "NOT IN"
	}
	return db.Where(clause.Expr{
		SQL:  fmt.Sprintf("%s.id %s (%s AND (?))", tc.tableName, in, tc.linkedRows(link)),
		Vars: []interface{}{match},
	}), nil
}

// linkedMatch translates a condition on a row of another type, or on another
// row of this one, that a subquery reads under linkedAlias. f is the whole
// field, for an error message.
func (tc *translateContext) linkedMatch(entityType EntityType, f *FieldExpr, leaf Node) (clause.Expression, error) {
	inner := *tc
	inner.entityType = entityType
	inner.tableName = linkedAlias
	match, err := inner.translateNode(tc.db.Session(&gorm.Session{NewDB: true}), leaf)
	if err != nil {
		return nil, err
	}
	where, ok := match.Statement.Clauses["WHERE"].Expression.(clause.Where)
	if !ok {
		return nil, &TranslateError{Message: fmt.Sprintf("cannot translate %s", f.Name()), Pos: f.Pos()}
	}
	return clause.And(where.Exprs...), nil
}

// linkedAlias is the SQL alias of the linked item in the subqueries below.
const linkedAlias = "l"

// linkedRows selects the IDs of the rows that have a linked item the caller
// can see. A condition on that item can be added with AND.
func (tc *translateContext) linkedRows(link linkedRoot) string {
	visible := tc.visibleTable(link.table)
	if j := link.junction; j != nil {
		return fmt.Sprintf("SELECT jt.%s FROM %s jt JOIN %s l ON l.id = jt.%s WHERE jt.%s IS NOT NULL",
			j.entityCol, j.junctionTable, visible, j.relatedCol, j.entityCol)
	}
	return fmt.Sprintf("SELECT l.owner_id FROM %s l WHERE l.owner_id IS NOT NULL", visible)
}

func (tc *translateContext) translateLinkedComparison(db *gorm.DB, expr *ComparisonExpr) (*gorm.DB, error) {
	inner := *expr
	inner.Field = linkedLeaf(expr.Field)
	inner.Operator = tc.flipOperator(expr.Operator)
	return tc.translateLinked(db, expr.Field, inner.Operator.Type != expr.Operator.Type, &inner)
}

func (tc *translateContext) translateLinkedIn(db *gorm.DB, expr *InExpr) (*gorm.DB, error) {
	inner := *expr
	inner.Field = linkedLeaf(expr.Field)
	inner.Negated = false
	return tc.translateLinked(db, expr.Field, expr.Negated, &inner)
}

// translateLinkedIsNull reads like children.x IS NULL: some linked item has no
// value, or there is no linked item. IS NOT NULL holds when some linked item
// has a value.
func (tc *translateContext) translateLinkedIsNull(db *gorm.DB, expr *IsExpr) (*gorm.DB, error) {
	inner := *expr
	inner.Field = linkedLeaf(expr.Field)
	found, err := tc.translateLinked(tc.db.Session(&gorm.Session{NewDB: true}), expr.Field, false, &inner)
	if err != nil {
		return nil, err
	}
	link, ok := lookupLinkedRoot(tc.entityType, expr.Field.Parts[0].Value)
	if expr.Negated || !ok {
		return db.Where(found), nil
	}
	none := fmt.Sprintf("%s.id NOT IN (%s)", tc.tableName, tc.linkedRows(link))
	return db.Where(tc.db.Session(&gorm.Session{NewDB: true}).Where(found).Or(none)), nil
}
