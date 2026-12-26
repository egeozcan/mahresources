package database_scopes

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"mahresources/models/query_models"
)

// validMostUsedEntities are the entity types that have _tags junction tables.
var validMostUsedEntities = map[string]bool{
	"resource": true,
	"note":     true,
	"group":    true,
}

// TagQuery filters and sorts tags. The most_used_<entity> orderings count
// junction rows; the count is raw SQL the scope callback never sees, so vis
// confines it to the rows the caller can see (resources and notes owned inside
// the subtree, groups inside it). A deny-all caller can see none, so the usage
// ordering is skipped rather than ordering by an all-zero count.
func TagQuery(query *query_models.TagQuery, ignoreSort bool, vis Visibility) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		likeOperator := GetLikeOperator(db)
		dbQuery := db

		if !ignoreSort {
			joinedUsage := map[string]bool{}
			mostUsedPrefix := "most_used_"
			for _, sort := range query.SortBy {
				sort = strings.TrimSpace(sort)

				// Handle most_used_ prefix for sorting by tag usage count
				if strings.HasPrefix(sort, mostUsedPrefix) {
					remainder := strings.TrimPrefix(sort, mostUsedPrefix)
					// Extract entity name (first word), ignoring any direction suffix
					parts := strings.Fields(remainder)
					if len(parts) == 0 {
						continue
					}
					entityName := parts[0]
					// Validate against known junction tables (also prevents SQL injection)
					if !validMostUsedEntities[entityName] {
						continue
					}
					direction := "desc"
					if len(parts) > 1 && parts[1] == "asc" {
						direction = "asc"
					}
					if vis.Confined && vis.RootID == 0 {
						continue
					}
					tableName := fmt.Sprintf("%v_tags", entityName)
					if vis.Confined && db.Dialector.Name() == "postgres" {
						alias := "usage_" + entityName
						if !joinedUsage[alias] {
							joinedUsage[alias] = true
							dbQuery = dbQuery.Joins(fmt.Sprintf("LEFT JOIN (%s) %s ON %s.tag_id = tags.id",
								confinedUsageCounts(vis, entityName), alias, alias), tagCandidates(db, query))
						}
						dbQuery = dbQuery.Order(fmt.Sprintf("COALESCE(%s.c, 0) %s", alias, direction))
						continue
					}
					visible := tagUsageVisible(vis, entityName)
					dbQuery = dbQuery.Order(fmt.Sprintf("(SELECT count(*) FROM %v jt WHERE %s) %s", tableName, and("jt.tag_id = tags.id", visible), direction))
					continue
				}

				// Handle standard sort columns
				if ValidateSortColumn(sort) {
					dbQuery = dbQuery.Order(sort)
				}
			}
			dbQuery = dbQuery.Order("created_at desc")
		}

		if query.Name != "" {
			p, esc := LikePattern(query.Name)
			dbQuery = dbQuery.Where("name "+likeOperator+" ?"+esc, p)
		}

		if query.ExactName != "" {
			dbQuery = dbQuery.Where("LOWER(tags.name) = LOWER(?)", query.ExactName)
		}

		if query.Description != "" {
			p, esc := LikePattern(query.Description)
			dbQuery = dbQuery.Where("description "+likeOperator+" ?"+esc, p)
		}

		dbQuery = ApplyDateRange(dbQuery, "", query.CreatedBefore, query.CreatedAfter)
		dbQuery = ApplyUpdatedDateRange(dbQuery, "", query.UpdatedBefore, query.UpdatedAfter)
		dbQuery = ApplyTimelineBucket(dbQuery, "", query.TimelineBucket, query.TimelineBucketStart, query.TimelineBucketEnd)

		return dbQuery
	}
}

// tagUsageVisible is the predicate a junction row (alias jt) of the given
// entity must meet to be counted for a confined caller, or "" when unconfined.
//
// A resource or note is checked by a scalar lookup of its owner by primary
// key, tested against the subtree: not "jt.resource_id IN (SELECT id ... WHERE
// owner_id IN (subtree))", which lets SQLite drive each per-tag count from the
// visible resource ids and probe the junction once per candidate tag (minutes
// on a large library), and not a correlated EXISTS, which Postgres flattens into
// a hash semi-join that rebuilds the visible-resource hash for every candidate
// tag (seconds for ten tags over a broad subtree). The scalar form leaves both
// planners to start at the junction's tag_id index and look up only that tag's
// rows. On Postgres this form builds the subtree's hash once per candidate
// tag, which spills past work_mem for a subtree of hundreds of thousands of
// groups, so a confined caller there counts through confinedUsageCounts.
func tagUsageVisible(vis Visibility, entity string) string {
	if entity == "group" {
		// The unary plus keeps SQLite from using group_id's index for the IN,
		// which would drive the count from the subtree. It is a no-op on
		// Postgres, where the planner already starts from the tag_id index.
		return vis.groupVisible("+jt.group_id")
	}
	return vis.groupVisible("(SELECT v.owner_id FROM " + entity + "s v WHERE v.id = jt." + entity + "_id)")
}

// confinedUsageCounts is the Postgres usage count for a confined caller,
// joined to the tag list: the junction rows of the candidate tags (the
// statement's one bind, tagCandidates) with each row's owning group, read once
// and fenced (MATERIALIZED), then counted where that group is visible. A scalar
// count per tag made Postgres build the subtree's hash once per candidate tag,
// which spilled past work_mem for a broad subtree: 4.1 s for 50 tags over a
// 250,001-group subtree with 1M resources, against 0.17 s this way. The fence
// and the = ANY(ARRAY(...)) keep the plan starting at the junction's tag_id
// index: without them Postgres misjudges the candidate rows and scans every
// resource (0.1 s instead of 9 ms for a one-group scope). SQLite keeps the
// scalar form, whose plan starts at that index (see tagUsageVisible).
func confinedUsageCounts(vis Visibility, entity string) string {
	owner := "jt.group_id"
	if entity != "group" {
		owner = "(SELECT v.owner_id FROM " + entity + "s v WHERE v.id = jt." + entity + "_id)"
	}
	return "WITH usage_rows AS MATERIALIZED (SELECT jt.tag_id, " + owner + " AS owner_id FROM " + entity +
		"_tags jt WHERE jt.tag_id = ANY(ARRAY(?))) SELECT tag_id, count(*) AS c FROM usage_rows WHERE " +
		vis.groupVisible("owner_id") + " GROUP BY tag_id"
}

// tagCandidates selects the ids of the tags the query's own filters admit, so
// confinedUsageCounts counts only rows of tags the list can return. Filters a
// caller adds outside TagQuery narrow the list further; counting a superset
// is still exact for every tag listed.
func tagCandidates(db *gorm.DB, query *query_models.TagQuery) *gorm.DB {
	q := db.Session(&gorm.Session{NewDB: true}).Table("tags").Select("tags.id")
	likeOperator := GetLikeOperator(db)
	if query.Name != "" {
		p, esc := LikePattern(query.Name)
		q = q.Where("tags.name "+likeOperator+" ?"+esc, p)
	}
	if query.Description != "" {
		p, esc := LikePattern(query.Description)
		q = q.Where("tags.description "+likeOperator+" ?"+esc, p)
	}
	q = ApplyDateRange(q, "tags.", query.CreatedBefore, query.CreatedAfter)
	return ApplyUpdatedDateRange(q, "tags.", query.UpdatedBefore, query.UpdatedAfter)
}
