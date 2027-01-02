package database_scopes

import (
	"strconv"
	"strings"

	"gorm.io/gorm"
	"mahresources/models/query_models"
)

// On SQLite an ordered page can stop at its limit by walking the date or
// primary key index and testing each row. Materializing all matching IDs
// first makes a broad filter sort the entire collection for every page.
// The popular-tag aggregate also has a LIMIT, but needs every matching row.
func sqliteMembershipPage(db *gorm.DB) bool {
	_, limited := db.Statement.Clauses["LIMIT"]
	_, grouped := db.Statement.Clauses["GROUP BY"]
	return limited && !grouped && db.Dialector.Name() == "sqlite"
}

// groupsWithMembers requires every selected note or resource, counting
// ownership and a related link to the same group only once. The two callers
// supply literal table and column names. A dangling link never qualifies.
func groupsWithMembers(db *gorm.DB, vis Visibility, table, column string, ids []uint) *gorm.DB {
	ids = deduplicateUints(ids)
	visible := vis.groupVisible("m.owner_id")
	if sqliteMembershipPage(db) {
		// Probe the two indexes by group. Starting from the selected IDs
		// here would visit every member for each group on the way to LIMIT.
		return db.Where(`(
			SELECT count(*) FROM groups_related_`+table+` link
			JOIN `+table+` m ON m.id = link.`+column+`
			WHERE link.group_id = groups.id AND `+and("m.id IN ?", visible)+`
			AND (m.owner_id IS NULL OR m.owner_id <> link.group_id)
		) + (
			SELECT count(*) FROM `+table+` WHERE owner_id = groups.id AND id IN ?
		) = ?`, ids, ids, len(ids))
	}
	return db.Where(`
		groups.id IN (
			WITH memberships AS (
				SELECT link.group_id, m.id AS member_id FROM groups_related_`+table+` link
				JOIN `+table+` m ON m.id = link.`+column+`
				WHERE `+and("m.id IN ?", visible)+`
				UNION ALL
				SELECT owner_id, id FROM `+table+` WHERE id IN ?
			)
			SELECT group_id FROM memberships GROUP BY group_id HAVING count(DISTINCT member_id) = ?
		)`, ids, ids, len(ids))
}

// GroupQuery builds the group list filter. vis confines the rows its subqueries
// read besides the listed group itself (see Visibility).
//
// For a confined caller the parent branches (SearchParentsForName,
// SearchParentsForTags, parent.* MetaQuery) and the OwnerId filter skip the
// scope root, whose parent is the one parent outside the subtree, so that
// parent behaves as if it did not exist, as with MRQL's VisibleRootID. The
// OwnerId the root's own row carries is cleared by the scope projection
// callback (application_context/scope_group_projection.go), and the owner_id
// sort treats the root as ownerless. The child branches need no guard: a
// visible group's children are all visible, since the subtree is closed
// downward. Do not instead route these subqueries through Model(&Group{}) so
// the scope callback confines them: it appends `"groups".id IN (...)`, which
// binds to the OUTER row, and it binds the whole allow-list a second time.
func GroupQuery(query *query_models.GroupQuery, ignoreSort bool, originalDB *gorm.DB, vis Visibility) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		likeOperator := GetLikeOperator(db)
		dbQuery := db
		parentGuard := vis.parentGuard()

		if !ignoreSort {
			// Ordering by owner_id would place the scope root by its hidden
			// parent's id, so a confined caller sorts it as ownerless.
			var rewrite func(string) (string, bool)
			if vis.Confined {
				rewrite = func(col string) (string, bool) {
					if col != "owner_id" {
						return "", false
					}
					return "CASE WHEN groups.id = " + strconv.FormatUint(uint64(vis.RootID), 10) + " THEN NULL ELSE groups.owner_id END", true
				}
			}
			dbQuery = applySortColumns(dbQuery, query.SortBy, "groups.", "groups.created_at desc", rewrite)
		}

		if len(query.Ids) > 0 {
			dbQuery = dbQuery.Where("groups.id IN (?)", query.Ids)
		}

		if len(query.Tags) > 0 {
			tags := deduplicateUints(query.Tags)
			// Build group_id match conditions using subqueries (no JOINs needed)
			groupIDConditions := []string{"gt.group_id = groups.id"}

			if query.SearchParentsForTags {
				groupIDConditions = append(groupIDConditions, and("gt.group_id = groups.owner_id", parentGuard))
			}

			if query.SearchChildrenForTags {
				groupIDConditions = append(groupIDConditions,
					"gt.group_id IN (SELECT c.id FROM groups c WHERE c.owner_id = groups.id)")
			}

			subSelect := originalDB.
				Table("group_tags gt").
				Select("count(distinct tag_id)").
				Where("gt.tag_id IN ?", tags).
				Where(strings.Join(groupIDConditions, " OR "))

			dbQuery = dbQuery.Where("(?) = ?", subSelect, len(tags))
		}

		if len(query.Notes) > 0 {
			dbQuery = groupsWithMembers(dbQuery, vis, "notes", "note_id", query.Notes)
		}

		if len(query.Resources) > 0 {
			dbQuery = groupsWithMembers(dbQuery, vis, "resources", "resource_id", query.Resources)
		}

		if len(query.Groups) > 0 {
			groups := deduplicateUints(query.Groups)
			dbQuery = dbQuery.Where(`
				groups.id IN (
					WITH cte AS (
					  SELECT grg.related_group_id AS grp_id, grg.group_id AS src_group
					  FROM group_related_groups grg
					  WHERE grg.group_id IN ?
					  UNION ALL
					  SELECT id AS grp_id, owner_id AS src_group FROM groups WHERE owner_id IN ?
					)
					SELECT grp_id FROM cte`+where(vis.groupVisible("src_group"))+` GROUP BY grp_id HAVING count(DISTINCT src_group) = ?
				)`,
				groups,
				groups,
				len(groups),
			)
		}

		if query.RelationTypeId != 0 {
			relationSubquery := originalDB.
				Table("group_relation_types grt").
				Where("grt.id = ?", query.RelationTypeId)

			if query.RelationSide == 0 {
				relationSubquery = relationSubquery.Select("grt.from_category_id")
			} else {
				relationSubquery = relationSubquery.Select("grt.to_category_id")
			}

			dbQuery = dbQuery.Where("groups.category_id = (?)", relationSubquery)
		}

		if query.ExactName != "" {
			dbQuery = dbQuery.Where("LOWER(groups.name) = LOWER(?)", query.ExactName)
		}

		if query.Name != "" {
			var operator = likeOperator
			name, likeEsc := LikePattern(query.Name)

			if len(query.Name) >= 2 && strings.HasPrefix(query.Name, "\"") && strings.HasSuffix(query.Name, "\"") {
				operator = "="
				likeEsc = ""
				name = strings.ReplaceAll(query.Name[1:len(query.Name)-1], "\\\"", "\"")
			}

			conditions := []string{"groups.name " + operator + " ?" + likeEsc}
			params := []interface{}{name}

			// Use EXISTS subqueries instead of JOINs to avoid row multiplication
			// and the need for DISTINCT (which breaks .Count())
			if query.SearchParentsForName {
				conditions = append(conditions,
					and("EXISTS (SELECT 1 FROM groups p WHERE p.id = groups.owner_id AND p.name "+operator+" ?"+likeEsc+")", parentGuard))
				params = append(params, name)
			}

			if query.SearchChildrenForName {
				conditions = append(conditions,
					"EXISTS (SELECT 1 FROM groups c WHERE c.owner_id = groups.id AND c.name "+operator+" ?"+likeEsc+")")
				params = append(params, name)
			}

			conditionString := strings.Join(conditions, " OR ")

			dbQuery = dbQuery.Where(conditionString, params...)
		}

		if query.Description != "" {
			p, esc := LikePattern(query.Description)
			dbQuery = dbQuery.Where("groups.description "+likeOperator+" ?"+esc, p)
		}

		if query.URL != "" {
			p, esc := LikePattern(query.URL)
			dbQuery = dbQuery.Where("groups.url "+likeOperator+" ?"+esc, p)
		}

		dbQuery = ApplyDateRange(dbQuery, "groups.", query.CreatedBefore, query.CreatedAfter)
		dbQuery = ApplyUpdatedDateRange(dbQuery, "groups.", query.UpdatedBefore, query.UpdatedAfter)
		dbQuery = ApplyTimelineBucket(dbQuery, "groups.", query.TimelineBucket, query.TimelineBucketStart, query.TimelineBucketEnd)
		dbQuery = ApplyCalendarDay(dbQuery, "groups", query.CalendarDate, query.CalendarDay)

		if query.CategoryId != 0 {
			dbQuery = dbQuery.Where("groups.category_id = ?", query.CategoryId)
		}

		if query.OwnerId != 0 {
			// The scope root's owner is outside the subtree, so the filter
			// must not confirm a guess at its id.
			dbQuery = dbQuery.Where(and("groups.owner_id = ?", parentGuard), query.OwnerId)
		}

		if len(query.Categories) != 0 {
			dbQuery = dbQuery.Where("groups.category_id IN ?", query.Categories)
		}

		if len(query.MetaQuery) > 0 {
			// Separate parent/child prefixed entries from regular entries.
			// Same-stripped-key EQ entries within each prefix are OR'd (multi-select enum),
			// matching the behavior of ApplyMetaQuery for regular keys.
			var parentMeta, childMeta, regularMeta []query_models.ColumnMeta

			for _, v := range query.MetaQuery {
				if v.Key == "" {
					continue
				}
				if strings.HasPrefix(v.Key, "parent.") {
					parentMeta = append(parentMeta, query_models.ColumnMeta{
						Key: strings.TrimPrefix(v.Key, "parent."), Operation: v.Operation, Value: v.Value,
					})
				} else if strings.HasPrefix(v.Key, "child.") {
					childMeta = append(childMeta, query_models.ColumnMeta{
						Key: strings.TrimPrefix(v.Key, "child."), Operation: v.Operation, Value: v.Value,
					})
				} else {
					regularMeta = append(regularMeta, v)
				}
			}

			// Apply parent-prefixed entries with OR grouping for same-key EQ
			dbQuery = ApplyPrefixedMetaQuery(dbQuery, originalDB, parentMeta, and("groups.owner_id = p.id", parentGuard), "= 1")
			// Apply child-prefixed entries with OR grouping for same-key EQ
			dbQuery = ApplyPrefixedMetaQuery(dbQuery, originalDB, childMeta, "groups.id = p.owner_id", ">= 1")
			// Apply regular entries
			dbQuery = ApplyMetaQuery(dbQuery, regularMeta, "groups.meta")
		}

		if query.HasSchemaConflict {
			dbQuery = dbQuery.Where("EXISTS (SELECT 1 FROM schema_conflicts sc WHERE sc.entity_type = 'group' AND sc.entity_id = groups.id)")
		}

		return dbQuery
	}
}
