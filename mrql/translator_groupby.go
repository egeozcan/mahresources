package mrql

import (
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// MaxBuckets is the maximum number of distinct group keys allowed in bucketed mode.
const MaxBuckets = 1000

// TranslateGroupByKeys executes a SELECT DISTINCT query to get unique bucket keys.
// Returns a slice of maps, each containing the group-by field values for one bucket.
func TranslateGroupByKeys(q *Query, db *gorm.DB, opts TranslateOptions) ([]map[string]any, error) {
	result, err := BuildGroupByKeys(q, db, opts)
	if err != nil {
		return nil, err
	}

	var keys []map[string]any
	if err := result.Find(&keys).Error; err != nil {
		return nil, err
	}

	// Strip internal _gbid_ keys from the public key maps — they're used
	// internally by TranslateGroupByBucket but shouldn't appear in API responses.
	// Note: we keep them in the maps so the caller (executeBucketedQuery) passes
	// them through to TranslateGroupByBucket. The execution layer strips them
	// from the MRQLBucket.Key before serialization.
	return keys, nil
}

// BuildGroupByKeys composes the bucket-key discovery query (SELECT DISTINCT the
// group-by columns) as a *gorm.DB without executing it. Used by EXPLAIN.
func BuildGroupByKeys(q *Query, db *gorm.DB, opts TranslateOptions) (*gorm.DB, error) {
	if q.GroupBy == nil || len(q.GroupBy.Aggregates) > 0 {
		return nil, &TranslateError{Message: "BuildGroupByKeys requires GROUP BY without aggregates", Pos: 0}
	}

	entityType := q.EntityType
	if entityType == EntityUnspecified {
		entityType = ExtractEntityType(q)
	}
	if entityType == EntityUnspecified {
		return nil, &TranslateError{Message: "entity type is required for GROUP BY", Pos: 0}
	}

	tc := newTranslateContext(db, entityType, q, opts)

	result := db.Table(tc.tableName)

	// Apply WHERE clause
	if q.Where != nil {
		var err error
		result, err = tc.translateNode(result, q.Where)
		if err != nil {
			return nil, err
		}
	}

	// Apply scope filter: the recursive CTE, plus the resolved subtree inline
	if opts.ScopeGroupID > 0 {
		result = applyScope(result, entityType, opts)
	}

	// Add JOINs for relation fields
	var relationExprs map[string]groupByRelExpr
	result, relationExprs = tc.groupByRelationJoins(result, joinKeys(q.GroupBy.Fields))

	// Build SELECT DISTINCT for group-by fields.
	// For relation fields with non-unique names (owner, groups), we SELECT both
	// the display name and the identity (FK/ID) so bucket filtering can match by ID.
	var selectCols []string
	var groupCols []string
	var groupRaw []bool // a select-list ordinal, for BIN and .count keys
	for _, f := range q.GroupBy.Fields {
		fieldName := f.Name()
		expr, ok, err := tc.statKeyExpr(f)
		if err != nil {
			return nil, err
		}
		if ok {
			selectCols = append(selectCols, expr+` AS "`+GroupKeyAlias(f)+`"`)
			groupCols = append(groupCols, strconv.Itoa(len(selectCols)))
			groupRaw = append(groupRaw, true)
			continue
		}
		if rel, ok := relationExprs[fieldName]; ok {
			if rel.selectExpr != rel.groupExpr {
				// PostgreSQL: wrap display column in MAX() since it's not in GROUP BY
				selectCols = append(selectCols, "MAX("+rel.selectExpr+`) AS "`+fieldName+`"`)
				selectCols = append(selectCols, rel.groupExpr+` AS "_gbid_`+fieldName+`"`)
			} else {
				selectCols = append(selectCols, rel.selectExpr+` AS "`+fieldName+`"`)
			}
			groupCols = append(groupCols, rel.groupExpr)
		} else {
			selectExpr, groupExpr, err := tc.groupByFieldExprs(fieldName, f.Pos())
			if err != nil {
				return nil, err
			}
			selectCols = append(selectCols, selectExpr+` AS "`+fieldName+`"`)
			groupCols = append(groupCols, groupExpr)
		}
		groupRaw = append(groupRaw, false)
	}

	result = result.Select(strings.Join(selectCols, ", "))
	for i, gc := range groupCols {
		if groupRaw[i] {
			result = ordinalGroupBy(result, gc)
		} else {
			result = result.Group(gc)
		}
	}

	// Deterministic ORDER BY on group columns so paged key queries are stable.
	// This is safe on PostgreSQL because we only order by expressions already
	// in the GROUP BY clause. A BIN or .count key orders by its ordinal, NULLs
	// last on both dialects.
	for i, gc := range groupCols {
		if groupRaw[i] {
			result = result.Order(gc + " ASC NULLS LAST")
		} else {
			result = result.Order(gc)
		}
	}

	// Always fetch all keys up to MaxBuckets+1. Pagination (OFFSET/BucketLimit)
	// is handled in the execution layer so the item cap and page slicing interact
	// correctly — DB-level OFFSET would skip keys that the item cap might need.
	result = result.Limit(MaxBuckets + 1)

	return result, nil
}

// TranslateGroupByBucket returns a GORM DB scoped to a specific bucket.
// The key map contains group-by field names mapped to their values.
// The caller should use the returned DB to Find entities and apply LIMIT.
func TranslateGroupByBucket(q *Query, db *gorm.DB, key map[string]any, opts TranslateOptions) (*gorm.DB, error) {
	entityType := q.EntityType
	if entityType == EntityUnspecified {
		entityType = ExtractEntityType(q)
	}
	if entityType == EntityUnspecified {
		return nil, &TranslateError{Message: "entity type is required for GROUP BY", Pos: 0}
	}

	tc := newTranslateContext(db, entityType, q, opts)

	result := db.Table(tc.tableName)

	// Apply WHERE clause from the original query
	if q.Where != nil {
		var err error
		result, err = tc.translateNode(result, q.Where)
		if err != nil {
			return nil, err
		}
	}

	// Apply scope filter: the recursive CTE, plus the resolved subtree inline
	if opts.ScopeGroupID > 0 {
		result = applyScope(result, entityType, opts)
	}

	// Add JOINs for relation fields
	var relationExprs map[string]groupByRelExpr
	result, relationExprs = tc.groupByRelationJoins(result, joinKeys(q.GroupBy.Fields))

	// Add bucket key constraints. For relation fields with separate identity
	// expressions (owner, groups), prefer the _gbid_ key for filtering to avoid
	// ambiguity when multiple groups share the same display name.
	for _, f := range q.GroupBy.Fields {
		fieldName := f.Name()
		var expr string
		var val any
		statExpr, ok, err := tc.statKeyExpr(f)
		if err != nil {
			return nil, err
		}
		if ok {
			// The key was discovered under its output alias.
			expr = statExpr
			val = key[GroupKeyAlias(f)]
		} else if rel, ok := relationExprs[fieldName]; ok {
			if rel.selectExpr != rel.groupExpr {
				// Use the identity (FK/ID) for filtering
				expr = rel.groupExpr
				val = key["_gbid_"+fieldName]
			} else {
				expr = rel.selectExpr
				val = key[fieldName]
			}
		} else {
			var err error
			_, expr, err = tc.groupByFieldExprs(fieldName, f.Pos())
			if err != nil {
				return nil, err
			}
			val = key[fieldName]
		}

		if val == nil {
			result = result.Where(expr + " IS NULL")
		} else {
			result = result.Where(expr+" = ?", val)
		}
	}

	// Deduplicate via GROUP BY on primary key — safer than DISTINCT
	// because PostgreSQL allows ORDER BY on expressions not in SELECT
	// when they're functionally dependent on the GROUP BY key.
	result = result.Group(tc.tableName + ".id")

	// Apply per-bucket LIMIT
	if q.Limit >= 0 {
		result = result.Limit(q.Limit)
	}

	// Apply ORDER BY (within bucket). RANDOM()/RANK are rejected with GROUP BY
	// at validation, so they never reach here.
	for _, ob := range q.OrderBy {
		if ob.Random {
			continue
		}
		col, err := tc.resolveOrderByColumn(ob.Field)
		if err != nil {
			return nil, err
		}
		direction := "ASC"
		if !ob.Ascending {
			direction = "DESC"
		}
		result = result.Order(fmt.Sprintf("%s %s", col, direction))
	}

	return result, nil
}
