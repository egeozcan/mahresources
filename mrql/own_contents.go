package mrql

import (
	"fmt"

	"gorm.io/gorm"
)

// ownResources and ownNotes are what a group holds: the resources and notes
// whose owner_id names it. `resources` and `notes` on a group are the related
// ones instead, linked through a junction table.

// ownedTables maps the relation column of an own-contents field to the table
// its rows live in.
var ownedTables = map[string]string{
	"own_resources": "resources",
	"own_notes":     "notes",
}

// ownedRows is the FROM and WHERE of a subquery over the rows the current
// group owns, under the alias "o". An item owned by a visible group is itself
// visible; visibleTable keeps the rule in one place all the same.
func (tc *translateContext) ownedRows(table string) string {
	return fmt.Sprintf("FROM %s o WHERE o.owner_id = %s.id", tc.visibleTable(table), tc.tableName)
}

// translateOwnedComparison tests the group's own rows by name or ID. A negated
// operator means that no owned row matches, so a group that owns nothing
// satisfies it.
func (tc *translateContext) translateOwnedComparison(db *gorm.DB, table string, op Token, val interface{}) *gorm.DB {
	exists := "EXISTS"
	if op.Type == TokenNeq || op.Type == TokenNotLike {
		exists = "NOT EXISTS"
	}
	match, bound := tc.relatedMatch("o", op, val)
	return db.Where(exists+" (SELECT 1 "+tc.ownedRows(table)+" AND "+match+")", bound)
}

// translateOwnedIn is translateOwnedComparison for a list of names and IDs.
func (tc *translateContext) translateOwnedIn(db *gorm.DB, table string, negated bool, values []interface{}) *gorm.DB {
	names, ids := splitNamesAndIDs(values)
	match, vals := "", names
	if len(names) > 0 {
		match = nameInList("o.name", len(names))
	}
	if len(ids) > 0 {
		if match != "" {
			match += " OR "
		}
		match += "o.id IN (?)"
		vals = append(vals, ids)
	}
	exists := "EXISTS"
	if negated {
		exists = "NOT EXISTS"
	}
	return db.Where(exists+" (SELECT 1 "+tc.ownedRows(table)+" AND ("+match+"))", vals...)
}

// ReadsLinkedRows reports whether a field tests rows other than the queried
// one through a link: what a group owns, or a field of an owned row. A
// note-app grant refuses these, because the answer describes rows the grant
// does not return.
func ReadsLinkedRows(f *FieldExpr) bool {
	if f == nil || len(f.Parts) == 0 {
		return false
	}
	fd, ok := groupIndex[f.Parts[0].Value]
	return ok && ownedTables[fd.Column] != ""
}
