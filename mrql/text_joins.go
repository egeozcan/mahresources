package mrql

import (
	"fmt"
	"reflect"

	"gorm.io/gorm"
)

// textJoin holds the rows a word start in a COUNT_IF / PERCENT_IF condition
// finds, on PostgreSQL. The words of such a search are not stored with the row,
// so testing row by row reads the whole text of each, and an id list too long
// for a hash table in work_mem is read again for every row. A join does
// neither.
type textJoin struct {
	filter string
	args   []interface{}
}

// joinTextMatches adds a join for the rows of filter, or finds the one that is
// already there, and returns the test that a row is among them. It is never
// NULL.
func (tc *translateContext) joinTextMatches(filter string, args []interface{}) string {
	join := textJoin{filter, args}
	for i, have := range *tc.textJoins {
		if reflect.DeepEqual(have, join) {
			return textJoinColumn(i) + " IS NOT NULL"
		}
	}
	*tc.textJoins = append(*tc.textJoins, join)
	return textJoinColumn(len(*tc.textJoins)-1) + " IS NOT NULL"
}

// textJoinColumn is named so that it cannot be mistaken for a column of the
// entity.
func textJoinColumn(i int) string { return fmt.Sprintf("_mrql_text%d.text_match_id", i) }

// addTextJoins adds the joins that the aggregates of the query asked for. Each
// holds an ID once, so it adds no rows.
func (tc *translateContext) addTextJoins(db *gorm.DB) *gorm.DB {
	for i, join := range *tc.textJoins {
		db = db.Joins(fmt.Sprintf("LEFT JOIN (SELECT %[1]s.id AS text_match_id FROM %[1]s WHERE %[2]s) _mrql_text%[3]d ON %[4]s = %[1]s.id",
			tc.tableName, join.filter, i, textJoinColumn(i)), join.args...)
	}
	return db
}
