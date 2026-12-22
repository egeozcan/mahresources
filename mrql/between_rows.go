package mrql

import (
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A BETWEEN on a field that reads several rows (notes.startDate,
// children.created, descendants.meta.size) holds when one of those rows lies
// between both bounds. Its negation holds when none does.

// severalRowsBetween returns the field of a BETWEEN that reads several rows,
// and nil for any other node.
func severalRowsBetween(expr *BinaryExpr) *FieldExpr {
	if !expr.Between {
		return nil
	}
	lo, ok := expr.Left.(*ComparisonExpr)
	if !ok || lo.Field == nil {
		return nil
	}
	parts := lo.Field.Parts
	if isLinkedField(lo.Field) || len(parts) >= 2 && recursiveRoots[parts[0].Value] {
		return lo.Field
	}
	if _, fk := traversalRoots[parts[0].Value]; !fk || len(parts) == 2 && parts[1].Value == "count" {
		return nil
	}
	for _, p := range parts[:len(parts)-1] {
		switch p.Value {
		case "children":
			return lo.Field
		case "meta":
			return nil
		}
	}
	return nil
}

// translateSeveralRowsBetween moves the whole BETWEEN one step along f, into
// one subquery over the rows that step reads.
func (tc *translateContext) translateSeveralRowsBetween(db *gorm.DB, f *FieldExpr, expr *BinaryExpr) (*gorm.DB, error) {
	leaf := &FieldExpr{Parts: f.Parts[1:]}
	lo, loOK := expr.Left.(*ComparisonExpr)
	hi, hiOK := expr.Right.(*ComparisonExpr)
	if !loOK || !hiOK {
		return nil, &TranslateError{Message: "malformed BETWEEN", Pos: expr.Pos()}
	}
	lower, upper, inner := *lo, *hi, *expr
	lower.Field, upper.Field = leaf, leaf
	inner.Left, inner.Right = &lower, &upper
	if isLinkedField(f) {
		return tc.translateLinked(db, f, false, &inner)
	}

	match, err := tc.linkedMatch(EntityGroup, f, &inner)
	if err != nil {
		return nil, err
	}
	base := tc.groupFK(tc.tableName + ".owner_id")
	if tc.entityType == EntityGroup {
		base = tc.tableName + ".id"
	}
	matching := fmt.Sprintf("SELECT %s.%%s FROM %s %s WHERE (?)", linkedAlias, tc.visibleTable("groups"), linkedAlias)
	var set string
	switch root := f.Parts[0].Value; {
	case recursiveRoots[root]:
		set = recursiveSet(root, fmt.Sprintf(matching, "id"))
	case root == "children":
		base = tc.tableName + ".id"
		set = fmt.Sprintf(matching, "owner_id") + " AND " + linkedAlias + ".owner_id IS NOT NULL"
	default: // owner and parent
		base = tc.groupFK(tc.tableName + ".owner_id")
		set = fmt.Sprintf(matching, "id")
	}
	// Without the NULL test, NOT would leave out a row that has no owner.
	return db.Where(clause.Expr{
		SQL:  fmt.Sprintf("(%s IS NOT NULL AND %s IN (%s))", base, base, set),
		Vars: []interface{}{match},
	}), nil
}
