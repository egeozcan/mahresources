package mrql

import (
	"fmt"
	"strings"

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
		if err := validateLinkedPattern(n.Field, n.Operator, linked); err != nil {
			return true, err
		}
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
		if err := validateNode(&inner, linked); err != nil {
			return true, err
		}
		for _, v := range n.Values {
			if err := validateLinkedItem(n.Field, v, linked); err != nil {
				return true, err
			}
		}
		return true, nil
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

// A field of the entity's own row also accepts what the next two functions
// refuse, because it has results on SQLite. PostgreSQL has no such comparison.

// validateLinkedPattern refuses ~ and !~ on a linked number or date.
func validateLinkedPattern(f *FieldExpr, op Token, linked EntityType) error {
	fd, ok := comparedField(linkedLeaf(f), linked)
	if !ok || op.Type != TokenLike && op.Type != TokenNotLike || lookupNameTables[fd.Column] != "" ||
		fd.Type != FieldNumber && fd.Type != FieldDateTime {
		return nil
	}
	return &ValidationError{
		Message: fmt.Sprintf("%s compares text, but %q is %s; use =, !=, <, <=, >, >=, BETWEEN or IN", op.Value, f.Name(), fieldTypeName(fd.Type)),
		Pos:     op.Pos,
		Length:  op.Length,
	}
}

// validateLinkedItem refuses an item of a list that = would refuse, and text
// that is no date.
func validateLinkedItem(f *FieldExpr, value Node, linked EntityType) error {
	fd, ok := comparedField(linkedLeaf(f), linked)
	if !ok || lookupNameTables[fd.Column] != "" {
		return nil // a category or note type takes a name too
	}
	if text, isText := value.(*StringLiteral); isText && fd.Type == FieldDateTime && text.Value != "" {
		_, period, _ := parseTypedPeriod(text.Value)
		if _, _, _, moment := parseTypedTime(text.Value); !period && !moment {
			return &ValidationError{Message: notADateText(text.Value), Pos: value.Pos(), Length: text.Token.Length}
		}
	}
	return validateValueType(linkedLeaf(f), value, linked)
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

	key, from := tc.linkedRows(link)
	return db.Where(clause.Expr{
		SQL:  tc.namedByRow(negated, tc.tableName+".id", key, from, "(?)"),
		Vars: []interface{}{match},
	}), nil
}

// namedByRow tests whether the column key of some row in from, a FROM list,
// holds base; where, when not empty, limits those rows. A NULL key names
// nothing. With negated it tests that no row does.
//
// The two databases need different forms. PostgreSQL runs EXISTS, negated and
// under NOT or OR too, as a join or an index lookup per row. A NOT IN there
// needs a hash table with one entry per row of from, and when that outgrows
// work_mem PostgreSQL reads the whole list again for each outer row. SQLite
// reads an IN list once and keeps it, but always runs EXISTS per outer row, and
// after ANALYZE it can choose the index of where for that, which reads every
// match again for each outer row.
//
// base stands inside the EXISTS, so its table alias must differ from those of
// from.
func (tc *translateContext) namedByRow(negated bool, base, key, from, where string) string {
	if where != "" {
		if tc.inAggregate && tc.isPostgres() {
			// An EXISTS inside COUNT_IF is always run per row. IS TRUE keeps it
			// on the index of key: that of where would read every match again.
			where = "(" + where + ") IS TRUE"
		}
		where = " AND " + where
	}
	not := ""
	if negated {
		not = "NOT "
	}
	if tc.isPostgres() {
		return fmt.Sprintf("%sEXISTS (SELECT 1 FROM %s WHERE %s = %s%s)", not, from, key, base, where)
	}
	return fmt.Sprintf("%s %sIN (SELECT %s FROM %s WHERE %s IS NOT NULL%s)", base, not, key, from, key, where)
}

// linkedMatch translates a condition on a row of another type, or on another
// row of this one, that a subquery reads under tc.linkedAlias(). f is the whole
// field, for an error message.
func (tc *translateContext) linkedMatch(entityType EntityType, f *FieldExpr, leaf Node) (clause.Expression, error) {
	inner := *tc
	inner.entityType = entityType
	inner.tableName = tc.linkedAlias()
	match, err := inner.translateNode(tc.db.Session(&gorm.Session{NewDB: true}), leaf)
	if err != nil {
		return nil, err
	}
	where, ok := whereOf(match)
	if !ok {
		return nil, &TranslateError{Message: fmt.Sprintf("cannot translate %s", f.Name()), Pos: f.Pos()}
	}
	return where, nil
}

// whereOf is the condition a translated query holds, to build into another
// statement. ok is false for a query without one.
func whereOf(db *gorm.DB) (where clause.Expression, ok bool) {
	w, ok := db.Statement.Clauses["WHERE"].Expression.(clause.Where)
	if !ok {
		return nil, false
	}
	return clause.And(w.Exprs...), true
}

// linkedAlias is the SQL alias of the linked item in the subqueries below: "l",
// "ll" in a subquery of that one, and so on.
func (tc *translateContext) linkedAlias() string {
	if strings.Trim(tc.tableName, "l") == "" {
		return tc.tableName + "l"
	}
	return "l"
}

// linkedRows is the FROM list of the linked items the caller can see, and the
// column in it that holds the ID of the row they are linked to.
func (tc *translateContext) linkedRows(link linkedRoot) (key, from string) {
	l, visible := tc.linkedAlias(), tc.visibleTable(link.table)
	if j := link.junction; j != nil {
		return "jt." + j.entityCol, fmt.Sprintf("%s jt JOIN %s %s ON %s.id = jt.%s", j.junctionTable, visible, l, l, j.relatedCol)
	}
	return l + ".owner_id", visible + " " + l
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
	key, from := tc.linkedRows(link)
	none := tc.namedByRow(true, tc.tableName+".id", key, from, "")
	return db.Where(tc.db.Session(&gorm.Session{NewDB: true}).Where(found).Or(none)), nil
}
