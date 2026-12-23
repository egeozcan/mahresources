package mrql

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// MergeRow is one row of a MergeOrder statement.
type MergeRow struct {
	Entity EntityType
	ID     uint
}

// MergeOrder builds the statement that puts rows of several entity types, each
// fetched in the order of q, into one order. The database sorts them by the
// same expressions the fetches used, because it alone knows its collation and
// how it stores a time: a sort in Go with other rules would put a row of one
// page on another as well. Ties go by entity type, then by ID. A RANDOM() key
// ends the order.
//
// ids holds the fetched IDs of each type. A nil statement means q has no key to
// sort by, and the types follow each other.
func MergeOrder(q *Query, db *gorm.DB, opts TranslateOptions, ids map[EntityType][]uint) (*gorm.DB, error) {
	var order []string
	keys := 0
	for _, ob := range q.OrderBy {
		if ob.Random {
			order = append(order, "RANDOM()")
			break
		}
		direction := "ASC"
		if !ob.Ascending {
			direction = "DESC"
		}
		order = append(order, fmt.Sprintf("k%d %s", keys, direction))
		keys++
	}
	if keys == 0 {
		return nil, nil
	}
	order = append(order, "entity", "id")

	var branches []string
	var vals []any
	for _, entityType := range []EntityType{EntityResource, EntityNote, EntityGroup} {
		if len(ids[entityType]) == 0 {
			continue
		}
		tc := newTranslateContext(db, entityType, q, opts)
		cols := []string{fmt.Sprintf("%d AS entity", entityType), tc.tableName + ".id AS id"}
		for i := range keys {
			col, err := tc.resolveOrderByColumn(q.OrderBy[i].Field)
			if err != nil {
				return nil, err
			}
			if col == "" {
				return nil, errors.New("internal error: a sort key of one entity type only")
			}
			cols = append(cols, fmt.Sprintf("%s AS k%d", col, i))
		}
		// One bound value whatever the number of IDs.
		list, err := json.Marshal(ids[entityType])
		if err != nil {
			return nil, err
		}
		in := "SELECT value FROM json_each(?)"
		if tc.isPostgres() {
			in = "SELECT CAST(json_array_elements_text(CAST(? AS json)) AS bigint)"
		}
		branches = append(branches, fmt.Sprintf("SELECT %s FROM %s WHERE %s.id IN (%s)", strings.Join(cols, ", "), tc.tableName, tc.tableName, in))
		vals = append(vals, string(list))
	}
	sql := "SELECT entity, id FROM (" + strings.Join(branches, " UNION ALL ") + ") merged ORDER BY " + strings.Join(order, ", ")
	return db.Session(&gorm.Session{NewDB: true}).Raw(sql, vals...), nil
}
