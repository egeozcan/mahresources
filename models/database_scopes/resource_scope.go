package database_scopes

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"

	"gorm.io/gorm"
	"mahresources/models/query_models"
	"mahresources/models/types"
)

// maxInlineResourceIDs is the largest query.Ids list bound as inline SQL
// parameters. Above this threshold, the deduplicated IDs are passed as a single
// JSON array parameter so arbitrary-sized ID filters never trip SQLite's
// 32,766 or PostgreSQL's 65,535 bind-variable ceilings.
const maxInlineResourceIDs = 500

var safeResourceIDCTEName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// PreparedResourceIDFilter holds the pre-validated, deduplicated representation
// of a ResourceSearchQuery.Ids filter so multi-branch queries can compute it
// once instead of re-deduplicating and re-marshaling JSON on every branch.
type PreparedResourceIDFilter struct {
	active      bool
	empty       bool
	useJSON     bool
	validIDs    []int64
	encodedJSON string
	cteName     string
}

// PrepareResourceIDFilter deduplicates ids, drops values exceeding
// math.MaxInt64 (which cannot match SQLite INTEGER or PostgreSQL bigint primary
// keys), and pre-serializes the JSON array once when the count exceeds
// maxInlineResourceIDs.
func PrepareResourceIDFilter(ids []uint) PreparedResourceIDFilter {
	if len(ids) == 0 {
		return PreparedResourceIDFilter{}
	}
	dedup := deduplicateUints(ids)
	validIDs := make([]int64, 0, len(dedup))
	for _, id := range dedup {
		if uint64(id) <= math.MaxInt64 {
			validIDs = append(validIDs, int64(id))
		}
	}
	if len(validIDs) == 0 {
		return PreparedResourceIDFilter{
			active: true,
			empty:  true,
		}
	}
	if len(validIDs) <= maxInlineResourceIDs {
		return PreparedResourceIDFilter{
			active:   true,
			validIDs: validIDs,
		}
	}
	encoded, _ := json.Marshal(validIDs) // []int64 always encodes
	return PreparedResourceIDFilter{
		active:      true,
		useJSON:     true,
		validIDs:    validIDs,
		encodedJSON: string(encoded),
	}
}

// Active reports whether any IDs were supplied in the original filter.
func (f PreparedResourceIDFilter) Active() bool { return f.active }

// Empty reports whether IDs were supplied but none fit in a signed 64-bit
// primary key (all exceeded math.MaxInt64), so the query can short-circuit.
func (f PreparedResourceIDFilter) Empty() bool { return f.empty }

// UseJSON reports whether the filter exceeds maxInlineResourceIDs and uses a
// JSON array parameter.
func (f PreparedResourceIDFilter) UseJSON() bool { return f.useJSON }

// EncodedJSON returns the pre-marshaled JSON array when UseJSON is true.
func (f PreparedResourceIDFilter) EncodedJSON() string { return f.encodedJSON }

// ValidIDs returns the deduplicated signed 64-bit IDs.
func (f PreparedResourceIDFilter) ValidIDs() []int64 { return f.validIDs }

// WithCTE returns a copy of f that filters via `resources.id IN (SELECT id FROM
// <cteName>)` when UseJSON is true, letting multi-branch queries bind and parse
// EncodedJSON once in a shared CTE instead of per branch.
func (f PreparedResourceIDFilter) WithCTE(cteName string) PreparedResourceIDFilter {
	if f.useJSON && safeResourceIDCTEName.MatchString(cteName) {
		f.cteName = cteName
	}
	return f
}

func applyPreparedResourceIDFilter(db *gorm.DB, prepared PreparedResourceIDFilter) *gorm.DB {
	if !prepared.active {
		return db
	}
	switch {
	case prepared.empty:
		return db.Where("1 = 0")
	case !prepared.useJSON:
		return db.Where("resources.id IN (?)", prepared.validIDs)
	case prepared.cteName != "":
		return db.Where("resources.id IN (SELECT id FROM " + prepared.cteName + ")")
	default:
		if db.Config.Dialector.Name() == "postgres" {
			return db.Where("resources.id IN (SELECT (value)::bigint FROM jsonb_array_elements_text(?::jsonb) AS value)", prepared.encodedJSON)
		}
		return db.Where("resources.id IN (SELECT CAST(value AS INTEGER) FROM json_each(?))", prepared.encodedJSON)
	}
}

// ResourceQuery builds the resource list filter. vis confines the rows its
// subqueries read besides the listed resource itself (see Visibility): a
// related group or note, a duplicate image hash, the root of an OwnerId
// subtree. That root must be visible too: a hidden ancestor's subtree holds
// the caller's whole subtree, so it would list the caller's rows where any
// other hidden or missing id lists none, revealing the scope root's ancestry.
func ResourceQuery(query *query_models.ResourceSearchQuery, ignoreSort bool, originalDb *gorm.DB, vis Visibility) func(db *gorm.DB) *gorm.DB {
	return ResourceQueryWithIDFilter(query, ignoreSort, originalDb, vis, PrepareResourceIDFilter(query.Ids))
}

// ResourceQueryWithIDFilter is ResourceQuery accepting a precomputed
// PreparedResourceIDFilter so callers that invoke the filter across multiple
// query branches deduplicate and JSON-marshal query.Ids at most once.
func ResourceQueryWithIDFilter(query *query_models.ResourceSearchQuery, ignoreSort bool, originalDb *gorm.DB, vis Visibility, preparedIDs PreparedResourceIDFilter) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		likeOperator := GetLikeOperator(db)
		dbQuery := db

		if !ignoreSort {
			dbQuery = ApplySortColumns(dbQuery, query.SortBy, "", "created_at desc, id desc")
		}

		dbQuery = applyPreparedResourceIDFilter(dbQuery, preparedIDs)

		if len(query.Tags) > 0 {
			tags := deduplicateUints(query.Tags)
			subQuery := originalDb.
				Table("resource_tags rt").
				Where("rt.tag_id IN ?", tags).
				Group("rt.resource_id").
				Having("count(*) = ?", len(tags)).
				Select("rt.resource_id")

			dbQuery = dbQuery.Where(
				"resources.id IN (?)",
				subQuery,
			)
		}

		if len(query.Groups) > 0 {
			groups := deduplicateUints(query.Groups)
			dbQuery = dbQuery.Where(`
				resources.id IN (
					WITH cte AS (
					  SELECT "grr".resource_id res_id, "grr".group_id src_group
					  FROM groups_related_resources grr
					  WHERE grr.group_id IN ?
					  UNION ALL
					  SELECT id AS res_id, owner_id AS src_group FROM resources WHERE owner_id IN ?
					)
					SELECT res_id FROM cte`+where(vis.groupVisible("src_group"))+` GROUP BY res_id HAVING count(DISTINCT src_group) = ?
				)`,
				groups,
				groups,
				len(groups),
			)
		}

		if len(query.Notes) > 0 {
			notes := deduplicateUints(query.Notes)
			subQuery := originalDb.
				Table("resource_notes rn").
				Where(and("rn.note_id IN ?", vis.ownedRowVisible("rn.note_id", "notes")), notes).
				Group("rn.resource_id").
				Having("count(*) = ?", len(notes)).
				Select("rn.resource_id")

			dbQuery = dbQuery.Where("resources.id IN (?)", subQuery)
		}

		if query.ShowWithSimilar {
			findDifferentHashToCurrent := originalDb.
				Table("image_hashes i").
				Where("ih.d_hash = i.d_hash").
				// Only a duplicate the caller can see counts.
				Where(and("ih.id <> i.id", vis.ownedRowVisible("i.resource_id", "resources"))).
				Select("1")

			hashAndHashDuplicateExists := originalDb.
				Table("image_hashes ih").
				Where("resources.id = ih.resource_id").
				Where("EXISTS (?)", findDifferentHashToCurrent).
				Select("1")

			dbQuery = dbQuery.Where("EXISTS (?)", hashAndHashDuplicateExists)
		}

		// BH-037: surface BH-018-style solid-colour images — resources whose
		// perceptual DHash is exactly zero. Matches against the int column
		// (migrated hashes) and the old hex string column (pre-migration).
		if query.ShowDhashZero {
			dhashZeroSubquery := originalDb.
				Table("image_hashes ih").
				Where("resources.id = ih.resource_id").
				Where("(ih.d_hash_int = 0 OR ih.d_hash = '0000000000000000')").
				Select("1")
			dbQuery = dbQuery.Where("EXISTS (?)", dhashZeroSubquery)
		}

		if query.Untagged {
			untaggedSubquery := originalDb.
				Table("resource_tags rt").
				Where("rt.resource_id = resources.id").
				Select("1")
			dbQuery = dbQuery.Where("NOT EXISTS (?)", untaggedSubquery)
		}

		if query.Name != "" {
			p, esc := LikePattern(query.Name)
			dbQuery = dbQuery.Where("resources.name "+likeOperator+" ?"+esc, p)
		}

		if query.NamePrefix != "" {
			if query.OwnerId != 0 || query.ShowWithoutOwner || vis.Confined {
				dbQuery = ApplyOwnerPrefixFilter(dbQuery, "resources.name", query.NamePrefix)
			} else {
				dbQuery = ApplyPrefixFilter(dbQuery, "resources.name", query.NamePrefix)
			}
		}

		if query.ExactName != "" {
			dbQuery = dbQuery.Where("LOWER(resources.name) = LOWER(?)", query.ExactName)
		}

		if query.Description != "" {
			p, esc := LikePattern(query.Description)
			dbQuery = dbQuery.Where("resources.description "+likeOperator+" ?"+esc, p)
		}

		if query.ContentType != "" {
			p, esc := LikePattern(query.ContentType)
			dbQuery = dbQuery.Where("resources.content_type "+likeOperator+" ?"+esc, p)
		}

		if len(query.ContentTypes) > 0 {
			dbQuery = dbQuery.Where("resources.content_type IN ?", query.ContentTypes)
		}

		if query.OriginalName != "" {
			p, esc := LikePattern(query.OriginalName)
			dbQuery = dbQuery.Where("resources.original_name "+likeOperator+" ?"+esc, p)
		}

		if query.OriginalLocation != "" {
			p, esc := LikePattern(query.OriginalLocation)
			dbQuery = dbQuery.Where("resources.original_location "+likeOperator+" ?"+esc, p)
		}

		if query.OwnerId != 0 {
			if query.IncludeSubgroups {
				// The root is inlined so the guard binds nothing (see Visibility).
				rootVisible := vis.groupVisible(strconv.FormatUint(uint64(query.OwnerId), 10))
				dbQuery = dbQuery.Where(and("resources.owner_id IN ("+groupSubtreeCTE+")", rootVisible), query.OwnerId)
			} else {
				dbQuery = dbQuery.Where("resources.owner_id = ?", query.OwnerId)
			}
		}

		if query.ResourceCategoryId != 0 {
			dbQuery = dbQuery.Where("resources.resource_category_id = ?", query.ResourceCategoryId)
		}

		if query.SeriesId != 0 {
			dbQuery = dbQuery.Where("resources.series_id = ?", query.SeriesId)
		}

		if query.Hash != "" {
			dbQuery = dbQuery.Where("resources.hash = ?", query.Hash)
		}

		dbQuery = ApplyDateRange(dbQuery, "resources.", query.CreatedBefore, query.CreatedAfter)
		dbQuery = ApplyUpdatedDateRange(dbQuery, "resources.", query.UpdatedBefore, query.UpdatedAfter)
		dbQuery = ApplyTimelineBucket(dbQuery, "resources.", query.TimelineBucket, query.TimelineBucketStart, query.TimelineBucketEnd)
		dbQuery = ApplyCalendarDay(dbQuery, "resources", query.CalendarDate, query.CalendarDay)

		if query.ShowWithoutOwner {
			dbQuery = dbQuery.Where("resources.owner_id IS NULL")
		}

		if query.MinWidth > 0 {
			dbQuery = dbQuery.Where("resources.width >= ?", query.MinWidth)
		}

		if query.MaxWidth > 0 {
			dbQuery = dbQuery.Where("resources.width <= ?", query.MaxWidth)
		}

		if query.MinHeight > 0 {
			dbQuery = dbQuery.Where("resources.height >= ?", query.MinHeight)
		}

		if query.MaxHeight > 0 {
			dbQuery = dbQuery.Where("resources.height <= ?", query.MaxHeight)
		}

		dbQuery = ApplyMetaQuery(dbQuery, query.MetaQuery, "resources.meta")

		if query.HasSchemaConflict {
			dbQuery = dbQuery.Where("EXISTS (SELECT 1 FROM schema_conflicts sc WHERE sc.entity_type = 'resource' AND sc.entity_id = resources.id)")
		}

		return dbQuery
	}
}

func getOperationType(operationStr string) types.JsonOperation {
	switch operationStr {
	case "EQ":
		return types.OperatorEquals
	case "LI":
		return types.OperatorLike
	case "NE":
		return types.OperatorNotEquals
	case "NL":
		return types.OperatorNotLike
	case "GT":
		return types.OperatorGreaterThan
	case "GE":
		return types.OperatorGreaterThanOrEquals
	case "LT":
		return types.OperatorLessThan
	case "LE":
		return types.OperatorLessThanOrEquals
	}
	return types.OperatorLike
}
