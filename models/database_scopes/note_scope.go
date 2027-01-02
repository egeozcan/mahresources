package database_scopes

import (
	"fmt"

	"gorm.io/gorm"
	"mahresources/models/query_models"
)

// NoteQuery builds the note list filter. vis confines the rows its subqueries
// read besides the listed note itself (see Visibility).
func NoteQuery(query *query_models.NoteQuery, ignoreSort bool, originalDB *gorm.DB, vis Visibility) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		likeOperator := GetLikeOperator(db)
		dbQuery := db

		if !ignoreSort {
			dbQuery = ApplySortColumns(dbQuery, query.SortBy, "", "created_at desc")
		}

		if len(query.Tags) > 0 {
			tags := deduplicateUints(query.Tags)
			subQuery := originalDB.
				Table("note_tags nt").
				Where("nt.tag_id IN ?", tags).
				Group("nt.note_id").
				Having("count(*) = ?", len(tags)).
				Select("nt.note_id")

			dbQuery = dbQuery.Where("notes.id IN (?)", subQuery)
		}

		if len(query.Ids) > 0 {
			dbQuery = dbQuery.Where("notes.id IN (?)", query.Ids)
		}

		if len(query.Groups) > 0 {
			groups := deduplicateUints(query.Groups)
			related := and("grn.group_id IN ?", vis.groupVisible("grn.group_id"))
			page := sqliteMembershipPage(dbQuery)
			switch {
			case page && len(groups) == 1:
				dbQuery = dbQuery.Where(`(notes.owner_id = ? OR EXISTS (
					SELECT 1 FROM groups_related_notes grn
					WHERE grn.note_id = notes.id AND `+related+`
				))`, groups[0], groups)
			case page:
				dbQuery = dbQuery.Where(`(
					SELECT count(*) FROM groups_related_notes grn
					WHERE grn.note_id = notes.id AND `+related+`
					AND (notes.owner_id IS NULL OR notes.owner_id <> grn.group_id)
				) + CASE WHEN notes.owner_id IN ? THEN 1 ELSE 0 END = ?`, groups, groups, len(groups))
			case len(groups) > 1:
				// A note has at most one owner, so matching multiple groups
				// requires a link to a non-owner. Start at those links even
				// when one group owns every note. Each pair is unique.
				dbQuery = dbQuery.Where(`
					notes.id IN (
						SELECT grn.note_id FROM groups_related_notes grn
						JOIN notes n ON n.id = grn.note_id
						WHERE `+related+` AND (n.owner_id IS NULL OR n.owner_id <> grn.group_id)
						GROUP BY grn.note_id, n.owner_id
						HAVING count(*) + CASE WHEN n.owner_id IN ? THEN 1 ELSE 0 END = ?
					)`, groups, groups, len(groups))
			case db.Dialector.Name() == "sqlite":
				// SQLite can combine both indexes for this OR, avoiding a sort
				// of every match when one group owns most of the library.
				dbQuery = dbQuery.Where(`(notes.owner_id = ? OR notes.id IN (
					SELECT grn.note_id FROM groups_related_notes grn WHERE `+related+`
				))`, groups[0], groups)
			default:
				dbQuery = dbQuery.Where(`
					notes.id IN (
						SELECT grn.note_id FROM groups_related_notes grn WHERE `+related+`
						UNION ALL
						SELECT id FROM notes WHERE owner_id = ?
					)`, groups, groups[0])
			}
		}

		if query.Name != "" {
			p, esc := LikePattern(query.Name)
			dbQuery = dbQuery.Where("notes.name "+likeOperator+" ?"+esc, p)
		}

		if query.ExactName != "" {
			dbQuery = dbQuery.Where("LOWER(notes.name) = LOWER(?)", query.ExactName)
		}

		if query.Description != "" {
			p, esc := LikePattern(query.Description)
			dbQuery = dbQuery.Where("notes.description "+likeOperator+" ?"+esc, p)
		}

		if query.OwnerId != 0 {
			dbQuery = dbQuery.Where("owner_id = ?", query.OwnerId)
		}

		dbQuery = ApplyDateRange(dbQuery, "notes.", query.CreatedBefore, query.CreatedAfter)
		dbQuery = ApplyUpdatedDateRange(dbQuery, "notes.", query.UpdatedBefore, query.UpdatedAfter)
		dbQuery = ApplyTimelineBucket(dbQuery, "notes.", query.TimelineBucket, query.TimelineBucketStart, query.TimelineBucketEnd)
		dbQuery = ApplyCalendarDay(dbQuery, "notes", query.CalendarDate, query.CalendarDay)

		if query.StartDateBefore != "" {
			if !ValidateDateString(query.StartDateBefore) {
				_ = dbQuery.AddError(fmt.Errorf("%w: startDateBefore=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, query.StartDateBefore))
				return dbQuery
			}
			dbQuery = dbQuery.Where("start_date <= ?", query.StartDateBefore)
		}

		if query.StartDateAfter != "" {
			if !ValidateDateString(query.StartDateAfter) {
				_ = dbQuery.AddError(fmt.Errorf("%w: startDateAfter=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, query.StartDateAfter))
				return dbQuery
			}
			dbQuery = dbQuery.Where("start_date >= ?", query.StartDateAfter)
		}

		if query.EndDateBefore != "" {
			if !ValidateDateString(query.EndDateBefore) {
				_ = dbQuery.AddError(fmt.Errorf("%w: endDateBefore=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, query.EndDateBefore))
				return dbQuery
			}
			dbQuery = dbQuery.Where("end_date <= ?", query.EndDateBefore)
		}

		if query.EndDateAfter != "" {
			if !ValidateDateString(query.EndDateAfter) {
				_ = dbQuery.AddError(fmt.Errorf("%w: endDateAfter=%q is not a valid date (expected YYYY-MM-DD or RFC 3339)", ErrInvalidDateFilter, query.EndDateAfter))
				return dbQuery
			}
			dbQuery = dbQuery.Where("end_date >= ?", query.EndDateAfter)
		}

		if query.NoteTypeId != 0 {
			dbQuery = dbQuery.Where("note_type_id = ?", query.NoteTypeId)
		}

		if len(query.NoteTypeIds) > 0 {
			dbQuery = dbQuery.Where("notes.note_type_id IN ?", query.NoteTypeIds)
		}

		dbQuery = ApplyMetaQuery(dbQuery, query.MetaQuery, "notes.meta")

		if query.Shared != nil {
			if *query.Shared {
				dbQuery = dbQuery.Where("share_token IS NOT NULL")
			} else {
				dbQuery = dbQuery.Where("share_token IS NULL")
			}
		}

		if query.HasSchemaConflict {
			dbQuery = dbQuery.Where("EXISTS (SELECT 1 FROM schema_conflicts sc WHERE sc.entity_type = 'note' AND sc.entity_id = notes.id)")
		}

		return dbQuery
	}
}

func NoteTypeQuery(query *query_models.NoteTypeQuery) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		dbQuery := db
		likeOperator := GetLikeOperator(db)
		if query.Name != "" {
			p, esc := LikePattern(query.Name)
			dbQuery = dbQuery.Where("name "+likeOperator+" ?"+esc, p)
		}
		if query.Description != "" {
			p, esc := LikePattern(query.Description)
			dbQuery = dbQuery.Where("description "+likeOperator+" ?"+esc, p)
		}
		return dbQuery
	}
}
