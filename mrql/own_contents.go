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
	match, vals := tc.relatedMatch("o", op, val)
	return db.Where(tc.ownsMatching(table, op.Type == TokenNeq || op.Type == TokenNotLike, match), vals...)
}

// translateOwnedIn is translateOwnedComparison for a list of names and IDs.
func (tc *translateContext) translateOwnedIn(db *gorm.DB, table string, negated bool, values []interface{}) *gorm.DB {
	match, vals := relatedInList("o", values)
	return db.Where(tc.ownsMatching(table, negated, match), vals...)
}

// ownsMatching tests whether the group owns a row that match, a condition on
// the alias "o", accepts.
func (tc *translateContext) ownsMatching(table string, negated bool, match string) string {
	return tc.namedByRow(negated, tc.tableName+".id", "o.owner_id", tc.visibleTable(table)+" o", "("+match+")")
}

// relatedInList is the test of a related row, under alias a, against a list of
// names and IDs.
func relatedInList(a string, values []interface{}) (string, []interface{}) {
	names, ids := splitNamesAndIDs(values)
	match, vals := "", names
	if len(names) > 0 {
		match = nameInList(a+".name", len(names))
	}
	if len(ids) > 0 {
		if match != "" {
			match += " OR "
		}
		match += a + ".id IN (?)"
		vals = append(vals, ids)
	}
	return match, vals
}
