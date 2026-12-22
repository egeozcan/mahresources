package mrql

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// `category` and `noteType` are stored as the ID of a row in a small global
// table. A number compares that ID; a string compares the row's name, and a
// string of digits compares both. The name is always looked up in the named
// table: a text value is never bound beside the bigint column, which
// PostgreSQL refuses.

// lookupNameTables maps the column of such a field to the table that names it.
var lookupNameTables = map[string]string{
	"category_id":          "categories",
	"resource_category_id": "resource_categories",
	"note_type_id":         "note_types",
}

// namedIDField returns the field def when the field, or the leaf of a
// traversal, names a row of a lookup table (category, noteType).
func namedIDField(f *FieldExpr, entityType EntityType) (FieldDef, bool) {
	root := f.Parts[0].Value
	if len(f.Parts) > 1 {
		if !recursiveRoots[root] && !traversalFieldNames[root] {
			return FieldDef{}, false
		}
		for _, part := range f.Parts[1:] {
			if part.Value == "meta" {
				return FieldDef{}, false
			}
		}
		entityType = EntityGroup // every traversal ends at a group
	}
	fd, ok := LookupField(entityType, f.Parts[len(f.Parts)-1].Value)
	if !ok || lookupNameTables[fd.Column] == "" {
		return FieldDef{}, false
	}
	return fd, true
}

// validateLookupValue checks one value compared with a category or note type:
// a name or an ID. A name has no order, so ordering operators take an ID.
func validateLookupValue(f *FieldExpr, op Token, value Node) error {
	value = withParamText(value, op, FieldDef{Type: FieldString})
	switch value.(type) {
	case *NumberLiteral, *ParamRef:
		return nil
	case *StringLiteral:
		switch op.Type {
		case TokenGt, TokenGte, TokenLt, TokenLte:
			return &ValidationError{
				Message: fmt.Sprintf("%s has no order by name; use = or IN with a name, or an ID with %s", f.Name(), op.Value),
				Pos:     value.Pos(),
				Length:  valueToken(value).Length,
			}
		}
		return nil
	}
	return &ValidationError{
		Message: fmt.Sprintf("%s takes a name in quotes or a numeric ID", f.Name()),
		Pos:     value.Pos(),
		Length:  valueToken(value).Length,
	}
}

// matchesLookupName reports whether a comparison is answered by the name table
// rather than by the column alone: a string value, or any value with ~ / !~.
func matchesLookupName(fd FieldDef, op Token, val interface{}) bool {
	if lookupNameTables[fd.Column] == "" {
		return false
	}
	_, isString := val.(string)
	return isString || op.Type == TokenLike || op.Type == TokenNotLike
}

// lookupNameClause compares col, the ID column of fd, by name.
func (tc *translateContext) lookupNameClause(col string, fd FieldDef, op Token, val interface{}) (string, []interface{}) {
	switch op.Type {
	case TokenLike, TokenNotLike:
		name := "LOWER(ln.name) LIKE LOWER(?)"
		if tc.isPostgres() {
			name = "ln.name ILIKE ?"
		}
		return tc.lookupClause(col, fd, op.Type == TokenNotLike, name+" ESCAPE '\\'", []interface{}{tc.likePattern(val)}, nil, nil)
	case TokenEq, TokenNeq:
		return tc.lookupNamesClause(col, fd, op.Type == TokenNeq, []interface{}{val})
	default:
		return "1 = 0", nil // no order by name; the validator refuses it
	}
}

// lookupNamesClause tests col for membership in a list of names and IDs that
// holds at least one name.
func (tc *translateContext) lookupNamesClause(col string, fd FieldDef, negated bool, values []interface{}) (string, []interface{}) {
	names, ids := splitNamesAndIDs(values)
	var digits []uint
	for _, name := range names {
		if id, ok := digitsID(name.(string)); ok {
			digits = append(digits, uint(id))
		}
	}
	return tc.lookupClause(col, fd, negated, nameInList("ln.name", len(names)), names, digits, wholeNumbers(ids))
}

// lookupClause tests whether col names a row of the lookup table that match, a
// condition on the alias "ln", accepts, or is one of digits or ids. The clause
// is never NULL: a row without a category matches no name, so it is false for
// the positive operators and true for the negated ones and under NOT.
//
// The matching rows are read first when the caller can do so. The planner has
// no idea which category a subquery will name and assumes one of average size,
// so for a small or unknown one it would walk every row in sort order.
func (tc *translateContext) lookupClause(col string, fd FieldDef, negated bool, match string, vals []interface{}, digits []uint, ids []interface{}) (string, []interface{}) {
	rows := fmt.Sprintf("SELECT ln.id FROM %s ln WHERE %s", lookupNameTables[fd.Column], match)
	var tests []string
	if found, ok := tc.findIDs(rows, vals...); ok {
		tests, vals = append(tests, inIDs(col, append(found[:len(found):len(found)], digits...))), nil
	} else {
		tests = append(tests, col+" IN ("+rows+")")
		if len(digits) > 0 {
			tests = append(tests, inIDs(col, digits))
		}
	}
	if len(ids) > 0 {
		tests, vals = append(tests, col+" IN (?)"), append(vals, ids)
	}
	if negated {
		return "(" + col + " IS NULL OR NOT (" + strings.Join(tests, " OR ") + "))", vals
	}
	return "(" + col + " IS NOT NULL AND (" + strings.Join(tests, " OR ") + "))", vals
}

// digitsID is the ID a string of only digits stands for.
func digitsID(s string) (int64, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil
}

// splitNamesAndIDs sorts resolved values into strings and everything else.
func splitNamesAndIDs(values []interface{}) (names, ids []interface{}) {
	for _, v := range values {
		if _, isString := v.(string); isString {
			names = append(names, v)
		} else {
			ids = append(ids, v)
		}
	}
	return names, ids
}

// nameInList is a case-insensitive membership test of a name column with n
// placeholders. The database folds both sides: SQLite's LOWER leaves non-ASCII
// letters alone, so a value folded in Go would not match its own spelling.
func nameInList(col string, n int) string {
	return "LOWER(" + col + ") IN (" + strings.TrimSuffix(strings.Repeat("LOWER(?), ", n), ", ") + ")"
}

func hasNumericValue(values []interface{}) bool {
	return slices.ContainsFunc(values, isNumericValue)
}

func hasStringValue(values []interface{}) bool {
	for _, v := range values {
		if _, ok := v.(string); ok {
			return true
		}
	}
	return false
}

// scalarLeafClause is buildScalarClause for the leaf of a traversal, with
// categories compared by name when the value is one.
func (tc *translateContext) scalarLeafClause(col string, op Token, val interface{}, fd FieldDef) (string, []interface{}) {
	if matchesLookupName(fd, op, val) {
		return tc.lookupNameClause(col, fd, op, val)
	}
	return tc.buildScalarClause(col, op, val, fd)
}
