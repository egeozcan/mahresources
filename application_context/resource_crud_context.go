package application_context

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/mrql"
	"mahresources/storedfile"
)

func (ctx *MahresourcesContext) GetResource(id uint) (*models.Resource, error) {
	var resource models.Resource

	return &resource, ctx.db.Preload(clause.Associations).
		Preload("Owner.Category").
		Preload("Notes.NoteType").
		Preload("Groups.Category").
		First(&resource, id).Error
}

// GetResourceByID returns a resource without preloading associations.
// Use this for internal operations that only need the resource entity itself.
func (ctx *MahresourcesContext) GetResourceByID(id uint) (*models.Resource, error) {
	var resource models.Resource
	return &resource, ctx.db.First(&resource, id).Error
}

func (ctx *MahresourcesContext) GetSimilarResources(id uint) ([]*models.Resource, error) {
	return ctx.getSimilarResourcesLimited(id, 0)
}

// maxSimilarityDistanceIDs bounds SimilarityDistancesTo's IN lists. [similar]
// asks for at most 24.
const maxSimilarityDistanceIDs = 100

// SimilarityDistancesTo returns the stored perceptual distance between targetID
// and each of ids that has a pair with it (COALESCE(p_distance,
// hamming_distance), the distance SIMILAR TO and the Similar Resources panel
// read). An ID with no stored pair is absent from the map.
//
// It is a Raw query, which runs no scope callback, and that is safe only
// because of what reaches it: the [similar] executor calls it with exactly the
// IDs a principal-scoped SIMILAR TO query just returned, and for a target the
// principal cannot see that query returns nothing, so this is never reached.
// It reads only pair rows (two IDs and a distance), never a resource.
// TestSimilarShortcode_HiddenTargetNeverReachesDistances pins that.
func (ctx *MahresourcesContext) SimilarityDistancesTo(reqCtx context.Context, targetID uint, ids []uint) (map[uint]int, error) {
	out := make(map[uint]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	if len(ids) > maxSimilarityDistanceIDs {
		return nil, fmt.Errorf("similarity distances: %d ids exceeds the limit of %d", len(ids), maxSimilarityDistanceIDs)
	}
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	distance := mrql.SimilarPairDistance("resource_similarities")
	query := fmt.Sprintf(`
		SELECT resource_id2 AS id, %s AS d FROM resource_similarities WHERE resource_id1 = ? AND resource_id2 IN ?
		UNION ALL
		SELECT resource_id1 AS id, %s AS d FROM resource_similarities WHERE resource_id2 = ? AND resource_id1 IN ?`,
		distance, distance)
	rows, err := ctx.db.WithContext(reqCtx).Raw(query, targetID, ids, targetID, ids).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint
		var d int
		if err := rows.Scan(&id, &d); err != nil {
			return nil, err
		}
		if prev, ok := out[id]; !ok || d < prev {
			out[id] = d
		}
	}
	return out, rows.Err()
}

// getSimilarResourcesLimited is GetSimilarResources with an optional cap on how many
// similar resources are actually loaded. A limit <= 0 means no cap (the public
// GetSimilarResources behaviour). The cap is applied to the Hamming-sorted similarity
// id list BEFORE the resource+tag preload, so a resource in a large near-duplicate
// cluster does not force loading — and tag-preloading — every similar row. Callers that
// only aggregate a bounded window of the nearest matches (suggested tags) pass a limit
// so the cap bounds the database work, not just the downstream in-memory scoring.
func (ctx *MahresourcesContext) getSimilarResourcesLimited(id uint, limit int) ([]*models.Resource, error) {
	var resources []*models.Resource

	// Find all resource IDs similar to this one from pre-computed similarities
	var similarIDs []uint
	distanceByID := make(map[uint]int)

	// Read-time thresholds (image similarity v2): the write path stores v2 pairs up
	// to MaxStoredPDistance (11) unconditionally, so filtering happens here and a
	// threshold change applies instantly with no recompute. The effective distance
	// is COALESCE(p_distance, hamming_distance): the v2 pHash distance when present,
	// else the legacy dHash distance for old pairs.
	pThreshold, aThreshold := ctx.similarityThresholds()

	// Query both directions using UNION ALL for better index utilization.
	// We store with ResourceID1 < ResourceID2, so we need to check both columns.
	// When bounded, push LIMIT into the query so the similarity scan itself is capped
	// (not just the resource+tag preload below) — this matters for a resource in a very
	// large near-duplicate cluster. ORDER BY + LIMIT apply to the whole compound query in
	// both SQLite and Postgres.
	//
	// The same predicate SIMILAR TO and a Reduction's Near-Identical tier apply,
	// aHash guard included (mrql.SimilarPairPredicate).
	filter := mrql.SimilarPairPredicate("resource_similarities", pThreshold, aThreshold)
	distance := mrql.SimilarPairDistance("resource_similarities")
	query := fmt.Sprintf(`
		SELECT similar_id, dist FROM (
		SELECT resource_id2 as similar_id, %s as dist FROM resource_similarities WHERE resource_id1 = ? AND %s
		UNION ALL
		SELECT resource_id1 as similar_id, %s as dist FROM resource_similarities WHERE resource_id2 = ? AND %s
		) matches JOIN resources ON resources.id = matches.similar_id
		WHERE resources.id <> ?`, distance, filter, distance, filter)
	queryArgs := []interface{}{id, id, id}
	// Raw SQL bypasses scope callbacks. Filter before LIMIT so inaccessible
	// neighbors cannot consume the bounded caller's evidence window.
	if sf := scopeFromContext(ctx.db.Statement.Context); sf != nil {
		if len(sf.allowed) == 0 {
			query += " AND 1 = 0"
		} else {
			cond, arg := sf.condition(ctx.db, "resources.owner_id", 1)
			query += " AND " + cond
			queryArgs = append(queryArgs, arg)
		}
	}
	query += " ORDER BY dist ASC, similar_id ASC"
	if limit > 0 {
		query += "\n\t\tLIMIT ?"
		queryArgs = append(queryArgs, limit)
	}
	rows, err := ctx.db.Raw(query, queryArgs...).Rows()

	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var similarID uint
		var distance int
		if err := rows.Scan(&similarID, &distance); err != nil {
			return nil, err
		}
		similarIDs = append(similarIDs, similarID)
		if _, seen := distanceByID[similarID]; !seen {
			distanceByID[similarID] = distance
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// The query already applies LIMIT when bounded; this is a defensive secondary cap so the
	// resource + tag preload below can never exceed `limit` regardless of driver quirks.
	if limit > 0 && len(similarIDs) > limit {
		similarIDs = similarIDs[:limit]
	}

	if len(similarIDs) == 0 {
		// Fall back to exact hash match for resources not yet processed by worker
		hashQuery := ctx.db.Table("image_hashes rootHash").
			Select("d_hash").
			Where("rootHash.resource_id = ?", id).
			Limit(1)

		sameHashIdsQuery := ctx.db.Table("image_hashes").
			Select("resource_id").
			Group("resource_id").
			Where("d_hash = (?)", hashQuery)

		fallback := ctx.db.
			Preload("Tags").
			Preload("ResourceCategory").
			Joins("Owner").
			Where("resources.id IN (?)", sameHashIdsQuery).
			Where("resources.id <> ?", id).
			Order("resources.id ASC")
		if limit > 0 {
			fallback = fallback.Limit(limit)
		}

		return resources, fallback.Find(&resources).Error
	}

	// Fetch resources
	if err := ctx.db.
		Preload("Tags").
		Preload("ResourceCategory").
		Joins("Owner").
		Where("resources.id IN ?", similarIDs).
		Find(&resources).Error; err != nil {
		return nil, err
	}

	// Preserve order from similarity query (sorted by distance ASC) and attach the
	// perceptual distance so the UI can surface a confidence tier.
	idToIndex := make(map[uint]int, len(similarIDs))
	for i, id := range similarIDs {
		idToIndex[id] = i
	}

	sortedResources := make([]*models.Resource, len(similarIDs))
	for i := range resources {
		r := resources[i]
		if d, ok := distanceByID[r.ID]; ok {
			dist := d
			r.SimilarityDistance = &dist
		}
		sortedResources[idToIndex[r.ID]] = r
	}

	// Filter out any nil entries (in case of missing resources)
	result := make([]*models.Resource, 0, len(sortedResources))
	for _, r := range sortedResources {
		if r != nil {
			result = append(result, r)
		}
	}

	return result, nil
}

// similarityThresholds returns the read-time perceptual-similarity thresholds:
// the max effective distance (COALESCE p_distance/hamming_distance) and the max
// aHash distance (0 disables the aHash filter). Falls back to sane defaults when
// runtime settings are not wired (e.g. in isolated unit tests).
func (ctx *MahresourcesContext) similarityThresholds() (int, uint64) {
	if ctx.settings != nil {
		return ctx.settings.HashSimilarityThreshold(), ctx.settings.HashAHashThreshold()
	}
	return 10, 0
}

func (ctx *MahresourcesContext) GetResourceCount(query *query_models.ResourceSearchQuery) (int64, error) {
	return withMRQLFilterBound(ctx, mrql.EntityResource, query.MRQL, func(ctx *MahresourcesContext) (int64, error) {
		return ctx.getResourceCount(query)
	})
}

func (ctx *MahresourcesContext) getResourceCount(query *query_models.ResourceSearchQuery) (int64, error) {
	var resource models.Resource
	var count int64

	db := ctx.db.Scopes(database_scopes.ResourceQuery(query, true, ctx.db, ctx.listVisibility())).Model(&resource)
	db, err := ctx.applyMRQLFilter(db, mrql.EntityResource, query.MRQL)
	if err != nil {
		return 0, err
	}

	return count, db.Count(&count).Error
}

const (
	// namePrefixMinRecentWindow and namePrefixMaxRecentWindow bound the
	// recent-chronological fast path of NamePrefix page queries on PostgreSQL
	// and SQLite. Scanning at most this many newest rows in
	// (created_at DESC, id DESC) order lets broad prefixes like "/" stop after
	// ~O(offset+limit) rows (smoothly across deep pages well past 10,000, up to
	// 100,000 / 2,000 pages of 50) while capping chronological probe work for
	// selective or skewed prefixes before falling through to the
	// optimization-fenced prefix scan in the same single SQL statement.
	namePrefixMinRecentWindow    = 2000
	namePrefixSmallNeedThreshold = 2500
	namePrefixMaxRecentWindow    = 100000

	// namePrefixDualBranchBindHeadroom reserves bind-parameter slots for the
	// dual-branch wrapper (recentWindow, need, resLimit, effectiveOffset, and
	// fallback gates) so two copies of the filter subquery stay safely under
	// the engine's parameter ceiling (65,535 on PostgreSQL, 32,766 on SQLite).
	namePrefixDualBranchBindHeadroom = 32
)

// namePrefixRecentWindow computes the bounded chronological probe size for
// need = offset + limit (up to namePrefixMaxRecentWindow). Early pages keep a
// small probe (4x need with a 2,000 floor), while deeper pages grow gently
// (1.25x need, monotonically non-decreasing across the transition) so broad
// prefixes have no work cliff at offset 10,000 while selective probes remain
// bounded.
func namePrefixRecentWindow(need int) int {
	w := need * 4
	if w < namePrefixMinRecentWindow {
		w = namePrefixMinRecentWindow
	}
	if need > namePrefixSmallNeedThreshold {
		const midCap = namePrefixSmallNeedThreshold * 4 // 10,000
		gentle := need + need/4
		if gentle < midCap {
			w = midCap
		} else {
			w = gentle
		}
	}
	if w > namePrefixMaxRecentWindow {
		w = namePrefixMaxRecentWindow
	}
	return w
}

// exceedsNamePrefixDualBranchBindBudget inspects the actual bound parameter
// count of one filter branch (including GORM scope callbacks, MRQL, Ids, etc.)
// via DryRun on a cloned session and reports whether duplicating that branch
// in the dual-branch CTE query would exceed the engine's bind limit.
func exceedsNamePrefixDualBranchBindBudget(db *gorm.DB, singleBranch *gorm.DB) (bool, error) {
	dryRun := singleBranch.Session(&gorm.Session{DryRun: true}).Find(&[]models.Resource{})
	if dryRun.Error != nil {
		return false, dryRun.Error
	}
	maxSingleBranchVars := (scopeBindCeiling(db) - namePrefixDualBranchBindHeadroom) / 2
	return len(dryRun.Statement.Vars) > maxSingleBranchVars, nil
}

// isDefaultResourceCreatedAtDescSort reports whether query.SortBy produces the
// default (created_at DESC, id DESC) ordering served by idx_resources_created_at_id.
func isDefaultResourceCreatedAtDescSort(sortBy []string) bool {
	var valid []string
	for _, raw := range sortBy {
		s := strings.TrimSpace(raw)
		if !database_scopes.ValidateSortColumn(s) {
			continue
		}
		valid = append(valid, strings.Join(strings.Fields(strings.ToLower(s)), " "))
	}
	switch len(valid) {
	case 0:
		return true
	case 1:
		return valid[0] == "created_at desc"
	case 2:
		return valid[0] == "created_at desc" && valid[1] == "id desc"
	default:
		return false
	}
}

// buildPostgresNamePrefixPageQuery builds a single-statement PostgreSQL query
// for NamePrefix-filtered resource pages ordered by (created_at DESC, id DESC).
//
// Running in one SQL statement guarantees a single MVCC snapshot under
// READ COMMITTED (and inside caller transactions), while combining:
//  1. A bounded recent-window fast path (`recent_hits`) that pulls at most
//     recentWindow newest rows from idx_resources_created_at_id and stops as
//     soon as offset+limit matching rows are found (fast for broad prefixes
//     like "/").
//  2. An optimization-fenced fallback (`OFFSET 0`) gated by
//     `(SELECT count(*) FROM recent_hits) < need` that hides ORDER BY/LIMIT
//     from the inner scan so PostgreSQL plans the prefix/filter scan directly
//     (using idx_resources_name_prefix or combined indexes) even under
//     force_generic_plan or skewed distributions with >5,000 old matches, and
//     is never executed when the fast path already filled the page.
//
// When duplicating the filter subquery would exceed PostgreSQL's 65,535 bind
// parameter ceiling (for example, large Ids lists combined with scope binds),
// it falls back to the single fenced query so the request still succeeds.
func (ctx *MahresourcesContext) buildPostgresNamePrefixPageQuery(offset, resLimit int, query *query_models.ResourceSearchQuery) (*gorm.DB, error) {
	sf := ctx.groupScopeFilter()
	if sf != nil && sf.err != nil {
		return nil, sf.err
	}

	parsedMRQL, err := ctx.prepareMRQLFilter(mrql.EntityResource, query.MRQL)
	if err != nil {
		return nil, err
	}
	vis := ctx.listVisibility()
	preparedIDs := database_scopes.PrepareResourceIDFilter(query.Ids)
	branchIDs := preparedIDs.WithCTE("requested_ids")

	applyFilters := func(db *gorm.DB, q *query_models.ResourceSearchQuery) (*gorm.DB, error) {
		// Invoke ResourceQueryWithIDFilter eagerly (not via lazy db.Scopes) so
		// validation errors such as ErrInvalidDateFilter surface before Raw()
		// expands the subquery into the parent statement, while reusing the
		// single pre-deduplicated/pre-serialized ID filter across branches.
		db = database_scopes.ResourceQueryWithIDFilter(q, true, ctx.db, vis, branchIDs)(db)
		if db.Error != nil {
			return nil, db.Error
		}
		if parsedMRQL != nil {
			var err error
			db, err = ctx.applyPreparedMRQLFilter(db, parsedMRQL)
			if err != nil {
				return nil, err
			}
		}
		if db.Error != nil {
			return nil, db.Error
		}
		return db, nil
	}

	fallbackSub, err := applyFilters(
		ctx.db.Session(&gorm.Session{NewDB: true}).
			Model(&models.Resource{}).
			Select("resources.id, resources.created_at"),
		query,
	)
	if err != nil {
		return nil, err
	}
	if preparedIDs.Empty() {
		// All supplied IDs exceed math.MaxInt64; applyFilters above already
		// validated date and MRQL filters, so short-circuit cleanly.
		return ctx.db.Model(&models.Resource{}).Where("1 = 0"), nil
	}

	requestedIDsCTE := ""
	var requestedIDsArgs []any
	if preparedIDs.UseJSON() {
		requestedIDsCTE = `requested_ids AS MATERIALIZED (
				SELECT (value)::bigint AS id
				FROM jsonb_array_elements_text(?::jsonb) AS value
			),
			`
		requestedIDsArgs = []any{preparedIDs.EncodedJSON()}
	}

	effectiveOffset := offset
	if effectiveOffset < 0 {
		effectiveOffset = 0
	}

	useRecentWindow := effectiveOffset <= math.MaxInt-resLimit && effectiveOffset+resLimit <= namePrefixMaxRecentWindow
	directOwnerFilter := query.OwnerId != 0 && !query.IncludeSubgroups
	if (sf != nil && (len(sf.allowed) == 0 || query.ShowWithoutOwner || (directOwnerFilter && !sf.containsGroup(query.OwnerId)))) ||
		(query.OwnerId != 0 && query.ShowWithoutOwner) {
		// Contradictory owner filters (owner_id = ? / IN (...) combined with
		// owner_id IS NULL), deny-all scoped principal, or requested owner
		// outside the principal's subtree: skip recent_window and let
		// fallbackSub short-circuit.
		useRecentWindow = false
	}
	if useRecentWindow {
		exceeds, err := exceedsNamePrefixDualBranchBindBudget(ctx.db, fallbackSub)
		if err != nil {
			return nil, err
		}
		if exceeds {
			useRecentWindow = false
		}
	}
	if !useRecentWindow {
		singleArgs := append(append([]any(nil), requestedIDsArgs...), fallbackSub, resLimit, effectiveOffset)
		rawDB := ctx.db.Model(&models.Resource{}).Raw(`
			WITH `+requestedIDsCTE+`page_ids AS (
				SELECT fenced.id, fenced.created_at FROM (
					? OFFSET 0
				) AS fenced
				ORDER BY fenced.created_at DESC, fenced.id DESC
				LIMIT ? OFFSET ?
			)
			SELECT resources.*
			FROM page_ids
			JOIN resources ON resources.id = page_ids.id
			ORDER BY page_ids.created_at DESC, page_ids.id DESC`,
			singleArgs...,
		)
		if fallbackSub.Error != nil {
			return nil, fallbackSub.Error
		}
		if rawDB.Error != nil {
			return nil, rawDB.Error
		}
		return rawDB, nil
	}

	need := effectiveOffset + resLimit
	recentWindow := namePrefixRecentWindow(need)

	// Push a single-owner (or unowned owner_id IS NULL) restriction into the
	// chronological recent_window subquery so PostgreSQL can seek
	// idx_resources_owner_created_id for a historical owner or unowned slice
	// (including tied created_at timestamps) instead of scanning newer rows
	// from other owners. When directOwnerFilter or ShowWithoutOwner already
	// enforces owner_id inside the inner subquery, omit the duplicate outer
	// owner_id predicate so PostgreSQL does not square owner_id selectivity
	// across the LIMIT boundary; full applyFilters (including scopeReadCallback
	// and MRQL) still runs on the outer recentHitsSub so zero out-of-subtree
	// rows can ever leak.
	recentBase := ctx.db.Session(&gorm.Session{NewDB: true}).
		Model(&models.Resource{})
	recentQuery := query
	recentOrder := "resources.created_at DESC, resources.id DESC"
	switch {
	case directOwnerFilter:
		recentBase = recentBase.Table(
			"(SELECT resources.* FROM resources WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?) AS resources",
			query.OwnerId, recentWindow,
		)
		qCopy := *query
		qCopy.OwnerId = 0
		recentQuery = &qCopy
	case query.OwnerId == 0 && sf != nil && len(sf.allowed) == 1:
		recentBase = recentBase.Table(
			"(SELECT resources.* FROM resources WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?) AS resources",
			sf.allowed[0], recentWindow,
		)
	case sf == nil && query.OwnerId == 0 && query.ShowWithoutOwner:
		// PostgreSQL does not derive an EquivalenceClass constant from
		// `owner_id IS NULL`, so `ORDER BY created_at DESC, id DESC` alone does
		// not match the backward pathkey of idx_resources_owner_created_id
		// (owner_id, created_at, id). Prefixing `owner_id DESC NULLS FIRST` on
		// both the inner window and outer recentHitsSub leaves the row order
		// identical (all rows have owner_id IS NULL) while matching the index's
		// exact backward order with zero sort, early stop at `need`, and zero
		// scan of owned rows.
		recentBase = recentBase.Table(
			"(SELECT resources.* FROM resources WHERE owner_id IS NULL ORDER BY owner_id DESC NULLS FIRST, created_at DESC, id DESC LIMIT ?) AS resources",
			recentWindow,
		)
		recentOrder = "resources.owner_id DESC NULLS FIRST, resources.created_at DESC, resources.id DESC"
		qCopy := *query
		qCopy.ShowWithoutOwner = false
		recentQuery = &qCopy
	default:
		recentBase = recentBase.Table(
			"(SELECT resources.* FROM resources ORDER BY created_at DESC, id DESC LIMIT ?) AS resources",
			recentWindow,
		)
	}
	recentHitsSub, err := applyFilters(
		recentBase.Select("resources.id, resources.created_at"),
		recentQuery,
	)
	if err != nil {
		return nil, err
	}
	recentHitsSub = recentHitsSub.
		Order(recentOrder).
		Limit(need)

	dualArgs := append(append([]any(nil), requestedIDsArgs...),
		recentHitsSub,
		need, resLimit, effectiveOffset,
		fallbackSub,
		need, resLimit, effectiveOffset,
	)
	rawDB := ctx.db.Model(&models.Resource{}).Raw(`
		WITH `+requestedIDsCTE+`recent_hits AS MATERIALIZED (
			?
		),
		page_ids AS (
			SELECT id, created_at FROM (
				SELECT id, created_at FROM recent_hits
				WHERE (SELECT count(*) FROM recent_hits) >= ?
				ORDER BY created_at DESC, id DESC
				LIMIT ? OFFSET ?
			) AS fast_page
			UNION ALL
			SELECT id, created_at FROM (
				SELECT fenced.id, fenced.created_at FROM (
					? OFFSET 0
				) AS fenced
				WHERE (SELECT count(*) FROM recent_hits) < ?
				ORDER BY fenced.created_at DESC, fenced.id DESC
				LIMIT ? OFFSET ?
			) AS slow_page
		)
		SELECT resources.*
		FROM page_ids
		JOIN resources ON resources.id = page_ids.id
		ORDER BY page_ids.created_at DESC, page_ids.id DESC`,
		dualArgs...,
	)
	if recentHitsSub.Error != nil {
		return nil, recentHitsSub.Error
	}
	if fallbackSub.Error != nil {
		return nil, fallbackSub.Error
	}
	if rawDB.Error != nil {
		return nil, rawDB.Error
	}
	return rawDB, nil
}

// buildSQLiteNamePrefixPageQuery builds a single-statement SQLite query for
// NamePrefix-filtered resource pages ordered by (created_at DESC, id DESC).
//
// Without fencing, SQLite can choose idx_resources_owner_created (or
// idx_resources_created_at_id) to satisfy ORDER BY created_at DESC LIMIT N,
// walking hundreds of thousands of non-matching rows for a selective prefix
// like /old/.
//
// This query combines:
//  1. `recent_window AS MATERIALIZED`: reads at most recentWindow newest IDs
//     from the covering idx_resources_owner_created (when a single OwnerId is
//     requested, or when a scoped principal has a single allowed group) or
//     idx_resources_created_at_id globally.
//  2. `recent_hits AS MATERIALIZED`: applies all filters (including scope
//     callbacks and MRQL) to recent_window and keeps the top need (id,
//     created_at) tuples. When recent_hits fills the page OR recent_window saw
//     fewer than recentWindow rows (meaning every candidate row was already
//     checked), the fast branch answers the page directly.
//  3. `need_fallback AS MATERIALIZED` + `fallback_ids AS MATERIALIZED`:
//     `need_fallback` emits 1 row iff
//     `(SELECT count(*) FROM recent_hits) < need AND (SELECT count(*) FROM recent_window) >= recentWindow`
//     (0 rows otherwise). `fallback_ids` drives `resources` via
//     `need_fallback CROSS JOIN resources` and applies
//     `ORDER BY +resources.created_at DESC, +resources.id DESC LIMIT ? OFFSET ?`
//     directly inside the CTE: the unary `+` disqualifies chronological indexes
//     (`idx_resources_created_at_id` / `idx_resources_owner_created`) so SQLite
//     still seeks COVERING INDEX `idx_resources_owner_name_prefix` /
//     `idx_resources_name_prefix`, while the co-located `LIMIT ? OFFSET ?`
//     lets SQLite keep a bounded top-N temp B-tree (at most `resLimit +
//     effectiveOffset` entries) and materialize at most `resLimit` rows in
//     `fallback_ids` instead of materializing all historical matches. When
//     `need_fallback` is empty SQLite exits on Rewind with zero seeks on the
//     prefix indexes.
//  4. `page_ids` keeps at most resLimit winning (id, created_at) pairs, and the
//     final JOIN fetches full `resources.*` rows by primary key in the same
//     single statement.
func (ctx *MahresourcesContext) buildSQLiteNamePrefixPageQuery(offset, resLimit int, query *query_models.ResourceSearchQuery) (*gorm.DB, error) {
	sf := ctx.groupScopeFilter()
	if sf != nil && sf.err != nil {
		return nil, sf.err
	}

	parsedMRQL, err := ctx.prepareMRQLFilter(mrql.EntityResource, query.MRQL)
	if err != nil {
		return nil, err
	}
	vis := ctx.listVisibility()
	preparedIDs := database_scopes.PrepareResourceIDFilter(query.Ids)
	branchIDs := preparedIDs.WithCTE("requested_ids")

	applyFilters := func(db *gorm.DB, q *query_models.ResourceSearchQuery) (*gorm.DB, error) {
		db = database_scopes.ResourceQueryWithIDFilter(q, true, ctx.db, vis, branchIDs)(db)
		if db.Error != nil {
			return nil, db.Error
		}
		if parsedMRQL != nil {
			var err error
			db, err = ctx.applyPreparedMRQLFilter(db, parsedMRQL)
			if err != nil {
				return nil, err
			}
		}
		if db.Error != nil {
			return nil, db.Error
		}
		return db, nil
	}

	baseSub, err := applyFilters(
		ctx.db.Session(&gorm.Session{NewDB: true}).
			Model(&models.Resource{}).
			Select("resources.id, resources.created_at"),
		query,
	)
	if err != nil {
		return nil, err
	}
	if preparedIDs.Empty() {
		// All supplied IDs exceed math.MaxInt64; applyFilters above already
		// validated date and MRQL filters, so short-circuit cleanly.
		return ctx.db.Model(&models.Resource{}).Where("1 = 0"), nil
	}

	requestedIDsCTE := ""
	var requestedIDsArgs []any
	if preparedIDs.UseJSON() {
		requestedIDsCTE = `requested_ids AS MATERIALIZED (
				SELECT CAST(value AS INTEGER) AS id
				FROM json_each(?)
			),
			`
		requestedIDsArgs = []any{preparedIDs.EncodedJSON()}
	}

	effectiveOffset := offset
	if effectiveOffset < 0 {
		effectiveOffset = 0
	}

	useRecentWindow := effectiveOffset <= math.MaxInt-resLimit && effectiveOffset+resLimit <= namePrefixMaxRecentWindow
	directOwnerFilter := query.OwnerId != 0 && !query.IncludeSubgroups
	if (sf != nil && (len(sf.allowed) == 0 || query.ShowWithoutOwner || (directOwnerFilter && !sf.containsGroup(query.OwnerId)))) ||
		(query.OwnerId != 0 && query.ShowWithoutOwner) {
		// Contradictory owner filters (owner_id = ? / IN (...) combined with
		// owner_id IS NULL), deny-all scoped principal, or requested owner
		// outside the principal's subtree: skip recent_window and let
		// fallback_ids short-circuit.
		useRecentWindow = false
	}
	if useRecentWindow {
		exceeds, err := exceedsNamePrefixDualBranchBindBudget(ctx.db, baseSub)
		if err != nil {
			return nil, err
		}
		if exceeds {
			useRecentWindow = false
		}
	}
	if !useRecentWindow {
		singleArgs := append(append([]any(nil), requestedIDsArgs...), baseSub, resLimit, effectiveOffset)
		rawDB := ctx.db.Model(&models.Resource{}).Raw(`
			WITH `+requestedIDsCTE+`fallback_ids AS MATERIALIZED (
				?
				ORDER BY +resources.created_at DESC, +resources.id DESC
				LIMIT ? OFFSET ?
			)
			SELECT resources.*
			FROM fallback_ids
			JOIN resources ON resources.id = fallback_ids.id
			ORDER BY fallback_ids.created_at DESC, fallback_ids.id DESC`,
			singleArgs...,
		)
		if baseSub.Error != nil {
			return nil, baseSub.Error
		}
		if rawDB.Error != nil {
			return nil, rawDB.Error
		}
		return rawDB, nil
	}

	need := effectiveOffset + resLimit
	recentWindow := namePrefixRecentWindow(need)

	// Build recent_window as raw SQL selecting only rw_id from the covering
	// chronological index (avoiding copying wide columns into the CTE and
	// avoiding scopeReadCallback duplicating a multi-group IN list here). Both
	// recentHitsSub and fallbackSub run scopeReadCallback unconditionally, so
	// no out-of-subtree row can ever escape.
	var recentWindowSQL string
	rawArgs := append([]any(nil), requestedIDsArgs...)
	switch {
	case directOwnerFilter:
		recentWindowSQL = "SELECT id AS rw_id FROM resources WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?"
		rawArgs = append(rawArgs, query.OwnerId, recentWindow)
	case query.OwnerId == 0 && sf != nil && len(sf.allowed) == 1:
		recentWindowSQL = "SELECT id AS rw_id FROM resources WHERE owner_id = ? ORDER BY created_at DESC, id DESC LIMIT ?"
		rawArgs = append(rawArgs, sf.allowed[0], recentWindow)
	case sf == nil && query.OwnerId == 0 && query.ShowWithoutOwner:
		recentWindowSQL = "SELECT id AS rw_id FROM resources WHERE owner_id IS NULL ORDER BY created_at DESC, id DESC LIMIT ?"
		rawArgs = append(rawArgs, recentWindow)
	default:
		recentWindowSQL = "SELECT id AS rw_id FROM resources ORDER BY created_at DESC, id DESC LIMIT ?"
		rawArgs = append(rawArgs, recentWindow)
	}

	recentHitsSub, err := applyFilters(
		ctx.db.Session(&gorm.Session{NewDB: true}).
			Model(&models.Resource{}).
			Table("recent_window CROSS JOIN resources").
			Where("resources.id = recent_window.rw_id").
			Select("resources.id, resources.created_at"),
		query,
	)
	if err != nil {
		return nil, err
	}
	recentHitsSub = recentHitsSub.
		Order("resources.created_at DESC, resources.id DESC").
		Limit(need)

	// Use `need_fallback CROSS JOIN resources` so SQLite is guaranteed to drive
	// fallback_ids from the 0-or-1-row `need_fallback` CTE. When recent_hits
	// already filled the page (or recent_window exhausted the table/owner),
	// `need_fallback` has 0 rows and SQLite exits fallback_ids on Rewind with
	// zero seeks on idx_resources_name_prefix / idx_resources_owner_name_prefix.
	fallbackSub, err := applyFilters(
		ctx.db.Session(&gorm.Session{NewDB: true}).
			Model(&models.Resource{}).
			Table("need_fallback CROSS JOIN resources").
			Select("resources.id, resources.created_at"),
		query,
	)
	if err != nil {
		return nil, err
	}

	rawArgs = append(rawArgs,
		recentHitsSub,
		need, recentWindow,
		fallbackSub, resLimit, effectiveOffset,
		need, recentWindow, resLimit, effectiveOffset,
	)
	rawDB := ctx.db.Model(&models.Resource{}).Raw(`
		WITH `+requestedIDsCTE+`recent_window AS MATERIALIZED (
			`+recentWindowSQL+`
		),
		recent_hits AS MATERIALIZED (
			?
		),
		need_fallback AS MATERIALIZED (
			SELECT 1 AS nf_flag
			WHERE (SELECT count(*) FROM recent_hits) < ?
			  AND (SELECT count(*) FROM recent_window) >= ?
		),
		fallback_ids AS MATERIALIZED (
			?
			ORDER BY +resources.created_at DESC, +resources.id DESC
			LIMIT ? OFFSET ?
		),
		page_ids AS (
			SELECT id, created_at FROM (
				SELECT id, created_at FROM recent_hits
				WHERE (SELECT count(*) FROM recent_hits) >= ?
				   OR (SELECT count(*) FROM recent_window) < ?
				ORDER BY created_at DESC, id DESC
				LIMIT ? OFFSET ?
			)
			UNION ALL
			SELECT id, created_at FROM fallback_ids
		)
		SELECT resources.*
		FROM page_ids
		JOIN resources ON resources.id = page_ids.id
		ORDER BY page_ids.created_at DESC, page_ids.id DESC`,
		rawArgs...,
	)
	if recentHitsSub.Error != nil {
		return nil, recentHitsSub.Error
	}
	if fallbackSub.Error != nil {
		return nil, fallbackSub.Error
	}
	if rawDB.Error != nil {
		return nil, rawDB.Error
	}
	return rawDB, nil
}

func (ctx *MahresourcesContext) buildResourceListQuery(offset, resLimit int, query *query_models.ResourceSearchQuery) (*gorm.DB, error) {
	if query.NamePrefix != "" &&
		!database_scopes.LikeTermIsUnmatchable(query.NamePrefix) &&
		resLimit > 0 &&
		isDefaultResourceCreatedAtDescSort(query.SortBy) {
		switch ctx.db.Dialector.Name() {
		case "postgres":
			if database_scopes.PostgresSupportsBinaryUTF8Prefix(ctx.db) {
				return ctx.buildPostgresNamePrefixPageQuery(offset, resLimit, query)
			}
		case "sqlite":
			if database_scopes.SQLiteSupportsBinaryUTF8Prefix(ctx.db) {
				return ctx.buildSQLiteNamePrefixPageQuery(offset, resLimit, query)
			}
		}
	}

	db := ctx.db.Scopes(database_scopes.ResourceQuery(query, false, ctx.db, ctx.listVisibility()))
	db, err := ctx.applyMRQLFilter(db, mrql.EntityResource, query.MRQL)
	if err != nil {
		return nil, err
	}
	return db.Limit(resLimit).Offset(offset), nil
}

func (ctx *MahresourcesContext) GetResources(offset, maxResults int, query *query_models.ResourceSearchQuery) ([]models.Resource, error) {
	return withMRQLFilterBound(ctx, mrql.EntityResource, query.MRQL, func(ctx *MahresourcesContext) ([]models.Resource, error) {
		return ctx.getResources(offset, maxResults, query)
	})
}

func (ctx *MahresourcesContext) getResources(offset, maxResults int, query *query_models.ResourceSearchQuery) ([]models.Resource, error) {
	var resources []models.Resource
	resLimit := maxResults

	if query.MaxResults > 0 {
		resLimit = int(query.MaxResults)
	}

	db, err := ctx.buildResourceListQuery(offset, resLimit, query)
	if err != nil {
		return nil, err
	}

	return resources, db.
		Preload("Tags").
		Preload("Owner.Category").
		Preload("ResourceCategory").
		Preload("Series").
		Find(&resources).
		Error
}

func (ctx *MahresourcesContext) GetResourcesWithIds(ids *[]uint) ([]*models.Resource, error) {
	var resources []*models.Resource

	if len(*ids) == 0 {
		return resources, nil
	}

	return resources, ctx.db.Preload("Tags").Find(&resources, ids).Error
}

func (ctx *MahresourcesContext) EditResource(resourceQuery *query_models.ResourceEditor) (*models.Resource, error) {
	if err := ValidateEntityName(resourceQuery.Name, "resource"); err != nil {
		return nil, err
	}

	patching := resourceQuery.PatchFields != nil
	fieldProvided := func(name string) bool {
		return !patching || resourceQuery.PatchFields[name]
	}
	markHookChange := func(name string) {
		if patching {
			resourceQuery.PatchFields[name] = true
		}
	}
	hookName, hookDescription, hookMeta := resourceQuery.Name, resourceQuery.Description, resourceQuery.Meta
	hookData := map[string]any{
		"id":                   float64(resourceQuery.ID),
		"name":                 resourceQuery.Name,
		"description":          resourceQuery.Description,
		"meta":                 resourceQuery.Meta,
		"resource_category_id": float64(resourceQuery.ResourceCategoryId),
		"owner_id":             float64(resourceQuery.OwnerId),
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_resource_update", hookData)
	if hookErr != nil {
		return nil, hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		resourceQuery.Name = name
		if name != hookName {
			markHookChange("name")
		}
	}
	if desc, ok := hookData["description"].(string); ok {
		resourceQuery.Description = desc
		if desc != hookDescription {
			markHookChange("description")
		}
	}
	if hMeta, ok := hookData["meta"].(string); ok {
		resourceQuery.Meta = hMeta
		if hMeta != hookMeta {
			markHookChange("meta")
		}
	}

	var resource models.Resource
	err := ctx.withResourceSeriesRetry("edit", func(altCtx *MahresourcesContext) error {
		// A re-own is a containment change, so for a group-limited principal
		// the resource and its new owner are judged against the current tree
		// rather than the request's allow-list snapshot, which can predate an
		// admin moving the resource's group out of the subtree. The account is
		// re-read for every principal (see rescopeTx).
		//
		// An owner change (a clear included) first takes the group tree lock in
		// shared mode, as CreateOrUpdateNote does, so a group move, merge or
		// delete in flight commits before the tree is read; the stored owner is
		// read without a row lock and again under the lock. A save that keeps
		// the owner takes no lock and writes no owner column (see the Save
		// below). The wait is bounded (ErrGroupTreeBusy).
		//
		// The first read goes through the caller's scope (First runs the
		// scope callback; Raw does not), so a resource outside its subtree is
		// not found, as a missing one is, before the clear refusal below can
		// tell the two apart.
		ownerChanged := false
		if fieldProvided("owner_id") {
			base := altCtx.db
			requested := uintPtrOrNil(resourceQuery.OwnerId)
			var visible models.Resource
			err := base.Select("owner_id").First(&visible, resourceQuery.ID).Error
			if err != nil {
				return err
			}
			stored := visible.OwnerId
			storedOwner := func() (*uint, error) {
				var current struct{ OwnerId *uint }
				err := base.Raw("SELECT owner_id FROM resources WHERE id = ?", resourceQuery.ID).Scan(&current).Error
				return current.OwnerId, err
			}
			ownerChanged = !sameOptionalUint(stored, requested)
			if ownerChanged && requested == nil && altCtx.isScopedPrincipal() {
				// Refused below as well; refused here so the 403 does not
				// wait behind the lock.
				return ErrScopedOwnerClear
			}
			if ownerChanged {
				if err := altCtx.lockGroupTreeSharedBounded(base); err != nil {
					return err
				}
				if stored, err = storedOwner(); err != nil {
					return err
				}
				ownerChanged = !sameOptionalUint(stored, requested)
			}
			rescoped, err := altCtx.rescopeTx(base)
			if err != nil {
				return err
			}
			altCtx.db = rescoped
		}
		tx := altCtx.db

		// Step 2: Lock ResourceCategory FOR SHARE BEFORE any Series or Resource lock.
		// When changing category, lock the requested category. When keeping the
		// existing category on a write that can affect effective Meta or category
		// (full edit or PATCH touching meta / resource_category_id / series_id /
		// series_slug), discover and lock the current category so concurrent schema
		// tightening cannot race with validation.
		validatesConcrete := !patching ||
			fieldProvided("meta") ||
			fieldProvided("resource_category_id") ||
			fieldProvided("series_id") ||
			fieldProvided("series_slug")
		var newCategory *models.ResourceCategory
		var lockedCarrier carrierMetaSchema
		var hasLockedCarrier bool
		var preCategoryID uint
		if fieldProvided("resource_category_id") && !resourceQuery.KeepResourceCategory {
			categoryID := ctx.resourceCategoryIdOrDefault(resourceQuery.ResourceCategoryId)
			if uint64(categoryID) > math.MaxInt64 {
				return errors.New("resource category not found")
			}
			categoryQuery := tx
			if tx.Dialector.Name() == "postgres" {
				categoryQuery = categoryQuery.Clauses(clause.Locking{Strength: "SHARE"})
			}
			var category models.ResourceCategory
			if err := categoryQuery.First(&category, categoryID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errors.New("resource category not found")
				}
				return err
			}
			newCategory = &category
			lockedCarrier = carrierMetaSchema{ID: category.ID, Name: category.Name, MetaSchema: category.MetaSchema}
			hasLockedCarrier = true
		} else if validatesConcrete {
			var preRow struct{ ResourceCategoryId uint }
			if preErr := tx.Model(&models.Resource{}).Select("resource_category_id").Where("id = ?", resourceQuery.ID).Take(&preRow).Error; preErr != nil && !errors.Is(preErr, gorm.ErrRecordNotFound) {
				return preErr
			}
			preCategoryID = preRow.ResourceCategoryId
			if preCategoryID != 0 {
				lockedCats, lockErr := lockCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, []uint{preCategoryID})
				if lockErr != nil {
					return lockErr
				}
				if cat, ok := lockedCats[preCategoryID]; ok {
					lockedCarrier = cat
					hasLockedCarrier = true
				}
			}
		}

		if err := tx.Preload(clause.Associations, pageLimit).First(&resource, resourceQuery.ID).Error; err != nil {
			return err
		}

		// Resolve the requested membership before taking any Series lock, then
		// lock the old and destination rows together in ascending id order. A
		// destination-first lock deadlocks reciprocal moves; locking only the
		// destination lets a metadata patch update this Resource after it moved.
		var oldSeriesID *uint
		if resource.SeriesID != nil {
			oldID := *resource.SeriesID
			oldSeriesID = &oldID
		}
		newSeriesID := uint(0)
		if oldSeriesID != nil {
			newSeriesID = *oldSeriesID
		}
		membershipRequested := !patching
		if patching {
			switch {
			case resourceQuery.PatchFields["series_id"] && resourceQuery.SeriesId > 0:
				membershipRequested = true
				newSeriesID = resourceQuery.SeriesId
			case resourceQuery.PatchFields["series_slug"] && resourceQuery.SeriesSlug != "":
				membershipRequested = true
				newSeriesID = 0
			case resourceQuery.PatchFields["series_id"]:
				membershipRequested = true
				newSeriesID = 0
			}
		} else {
			newSeriesID = resourceQuery.SeriesId
		}

		seriesCreator := false
		if membershipRequested && newSeriesID == 0 && resourceQuery.SeriesSlug != "" {
			series, created, err := ctx.ensureSeriesForResource(tx, resourceQuery.SeriesSlug)
			if err != nil {
				return fmt.Errorf("series slug %q: %w", resourceQuery.SeriesSlug, err)
			}
			newSeriesID = series.ID
			seriesCreator = created
		}
		seriesChanged := membershipRequested && !sameOptionalUint(oldSeriesID, uintPtrOrNil(newSeriesID))

		lockIDs := []uint{newSeriesID}
		if oldSeriesID != nil {
			lockIDs = append(lockIDs, *oldSeriesID)
		}
		lockedSeries, err := lockSeriesRowsForWrite(tx, lockIDs...)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				var current models.Resource
				if readErr := tx.First(&current, resourceQuery.ID).Error; readErr != nil {
					return readErr
				}
				if !sameOptionalUint(oldSeriesID, current.SeriesID) {
					resource = current
					return errResourceSeriesChanged
				}
			}
			return fmt.Errorf("lock resource series membership: %w", err)
		}

		// The first read exists only to discover the source Series for canonical
		// locking. A Series patch or another move may commit while this edit waits
		// for those locks, so lock and refresh the Resource before deriving or
		// preserving any field. If membership moved, roll back and resolve the new
		// source in a fresh transaction rather than taking another Series lock out
		// of order.
		var lockedResource models.Resource
		lockedResourceQuery := tx
		if tx.Dialector.Name() == "postgres" {
			lockedResourceQuery = lockedResourceQuery.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := lockedResourceQuery.Preload(clause.Associations, pageLimit).
			First(&lockedResource, resourceQuery.ID).Error; err != nil {
			return err
		}
		if !sameOptionalUint(oldSeriesID, lockedResource.SeriesID) {
			resource = lockedResource
			return errResourceSeriesChanged
		}
		if newCategory == nil && validatesConcrete && lockedResource.ResourceCategoryId != preCategoryID {
			return errResourceSeriesChanged
		}
		resource = lockedResource
		if oldSeriesID != nil {
			resource.Series = lockedSeries[*oldSeriesID]
		}

		if fieldProvided("groups") {
			// The list comes from the caller's scoped view; links it cannot
			// see are kept (see clearLinks).
			if err := ctx.clearLinks(tx, &resource, "Groups", resourceGroupsLink, resource.ID); err != nil {
				return err
			}
			if len(resourceQuery.Groups) > 0 {
				if err := ValidateAssociationIDs[models.Group](tx, resourceQuery.Groups, "groups"); err != nil {
					return err
				}
			}
			groups := BuildAssociationSlice(resourceQuery.Groups, GroupFromID)
			if err := appendLinks(tx, &resource, "Groups", &groups); err != nil {
				return err
			}
		}
		if fieldProvided("notes") {
			// The list comes from the caller's scoped view; links it cannot
			// see are kept (see clearLinks).
			if err := ctx.clearLinks(tx, &resource, "Notes", resourceNotesLink, resource.ID); err != nil {
				return err
			}
			if len(resourceQuery.Notes) > 0 {
				if err := ValidateAssociationIDs[models.Note](tx, resourceQuery.Notes, "notes"); err != nil {
					return err
				}
			}
			notes := BuildAssociationSlice(resourceQuery.Notes, NoteFromID)
			if err := appendLinks(tx, &resource, "Notes", &notes); err != nil {
				return err
			}
		}
		if fieldProvided("tags") {
			if err := tx.Model(&resource).Association("Tags").Clear(); err != nil {
				return err
			}
			if len(resourceQuery.Tags) > 0 {
				if err := ValidateAssociationIDs[models.Tag](tx, resourceQuery.Tags, "tags"); err != nil {
					return err
				}
			}
			tags := BuildAssociationSlice(resourceQuery.Tags, TagFromID)
			if err := appendLinks(tx, &resource, "Tags", &tags); err != nil {
				return err
			}
		}

		if fieldProvided("name") {
			resource.Name = resourceQuery.Name
		}
		if fieldProvided("meta") && resourceQuery.Meta != "" {
			if err := ValidateMeta(resourceQuery.Meta); err != nil {
				return err
			}
			resource.Meta = []byte(resourceQuery.Meta)
			// Recompute OwnMeta if the resource is in a series
			if resource.SeriesID != nil && resource.Series != nil {
				ownMeta, err := computeOwnMeta(resource.Meta, resource.Series.Meta, true)
				if err != nil {
					return err
				}
				resource.OwnMeta = ownMeta
			}
		}
		if fieldProvided("description") {
			resource.Description = resourceQuery.Description
		}
		if fieldProvided("original_filename") {
			resource.OriginalName = resourceQuery.OriginalName
		}
		if fieldProvided("original_location") {
			resource.OriginalLocation = resourceQuery.OriginalLocation
		}
		if fieldProvided("category") {
			resource.Category = resourceQuery.Category
		}
		if fieldProvided("content_category") {
			resource.ContentCategory = resourceQuery.ContentCategory
		}
		if newCategory != nil {
			// Replace the preloaded category too: the caller serializes the
			// returned resource, and the save below omits the association.
			resource.ResourceCategoryId = newCategory.ID
			resource.ResourceCategory = newCategory
		}
		if fieldProvided("width") && resourceQuery.Width != 0 {
			resource.Width = resourceQuery.Width
		}
		if fieldProvided("height") && resourceQuery.Height != 0 {
			resource.Height = resourceQuery.Height
		}
		// Validate the (possibly changed) owner against the caller's scope. The
		// scope UPDATE callback only matches the row by its *current* owner, so
		// without this a group-limited principal could relocate a resource it owns
		// into another subtree (or orphan it). Mirror CreateOrUpdateNote: the new
		// owner must resolve through the (scoped) transaction db, and a scoped
		// principal may not clear the owner. No-op for admins / unscoped users /
		// the auth-off system. Use the transaction's db (tx), never the outer
		// ctx.db — a non-transaction query here would need a second connection and
		// deadlock under a single-connection pool. An unchanged owner is neither
		// validated nor written.
		if ownerChanged {
			if resourceQuery.OwnerId != 0 {
				if err := checkOwnerGroupExists(tx, resourceQuery.OwnerId); err != nil {
					return err
				}
			} else if altCtx.isScopedPrincipal() {
				return ErrScopedOwnerClear
			}

			resource.OwnerId = uintPtrOrNil(resourceQuery.OwnerId)
			if resourceQuery.OwnerId != 0 {
				resource.Owner = &models.Group{ID: resourceQuery.OwnerId}
			} else {
				resource.Owner = nil
			}
		}

		if seriesChanged {
			if newSeriesID > 0 {
				newSeries := lockedSeries[newSeriesID]
				if seriesCreator {
					if err := ctx.AssignResourceToSeries(tx, &resource, newSeries, true); err != nil {
						return err
					}
				} else {
					ownMeta, err := computeOwnMeta(resource.Meta, newSeries.Meta)
					if err != nil {
						return err
					}
					resource.OwnMeta = ownMeta
					effectiveMeta, err := mergeMeta(newSeries.Meta, ownMeta)
					if err != nil {
						return err
					}
					resource.Meta = effectiveMeta
					resource.SeriesID = &newSeries.ID
				}
				resource.Series = newSeries
			} else {
				// Removing from series keeps the last effective metadata as the
				// Resource's independent value.
				resource.OwnMeta = types.JSON("{}")
				resource.SeriesID = nil
				resource.Series = nil
			}
		}

		// Validate final effective Meta (after any series merge or re-categorization)
		// against the locked ResourceCategory's concrete schema subset.
		if validatesConcrete && resource.ResourceCategoryId != 0 && hasLockedCarrier && lockedCarrier.ID == resource.ResourceCategoryId {
			if err := altCtx.validateMetaAgainstLockedCarrier(lockedCarrier, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, resource.ID, resource.Meta); err != nil {
				return err
			}
		}

		// Every association is omitted, and the foreign key columns
		// (owner_id, series_id, resource_category_id, current_version_id) are
		// still written. The preload (clause.Associations above) loads them
		// all, and saving them would upsert each loaded row: the stub Owner
		// group would fire the scope create-callback and refuse a group-limited
		// principal's edit; Groups, Notes and Tags, written above through
		// appendLinks, would have their rows upserted (#124) and join rows
		// re-inserted; the preloaded category would write its id back over the
		// edit's resource_category_id; and previews and versions deleted since
		// the preload would come back. When the owner does not change, the
		// owner_id column is omitted too: this save took no tree lock, and
		// writing back the owner it read would undo a group delete's re-own
		// that committed while it waited on the row.
		omit := []string{clause.Associations}
		if !ownerChanged {
			omit = append(omit, "OwnerId")
		}
		if err := saveExisting(tx.Omit(omit...), &resource); err != nil {
			return err
		}

		// Save omits the Series association so it cannot upsert a stale
		// preloaded Series. Omitting it does not omit series_id: the save
		// above already wrote resource.SeriesID, as it wrote
		// resource_category_id. This update writes membership and OwnMeta
		// once more by id, so they do not depend on how Save treats the JSON
		// column or the omitted association (it began as a guard for OwnMeta,
		// which Save was once not trusted to write).
		if resource.SeriesID != nil || seriesChanged {
			updates := map[string]any{"own_meta": resource.OwnMeta}
			if seriesChanged {
				if newSeriesID > 0 {
					updates["series_id"] = newSeriesID
				} else {
					updates["series_id"] = nil
				}
			}
			if err := tx.Model(&models.Resource{}).
				Where("id = ?", resource.ID).
				Updates(updates).Error; err != nil {
				return err
			}
			// GORM may write through a non-nil pointer on the model while applying
			// map updates. Restore the intended membership on the returned value.
			if seriesChanged {
				resource.SeriesID = uintPtrOrNil(newSeriesID)
			}
		}

		// Explicit removal keeps the established auto-delete behavior. A move
		// deliberately does not delete its old Series here: a reciprocal move may
		// already be waiting to use it as a destination, and PostgreSQL cannot see
		// that transaction's uncommitted membership yet.
		if seriesChanged && oldSeriesID != nil && newSeriesID == 0 {
			if _, err := deleteSeriesIfEmpty(tx, *oldSeriesID); err != nil {
				return err
			}
		}

		// Step 6: Clear any existing concrete schema conflict once a write that
		// checked Meta/category/series succeeds. Non-meta PATCHes leave existing
		// conflicts untouched.
		if validatesConcrete {
			if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityResource, []uint{resource.ID}); err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	ctx.syncMentionsForResource(&resource)

	ctx.Logger().Info(models.LogActionUpdate, "resource", &resource.ID, resource.Name, "Updated resource", nil)

	ctx.RunAfterPluginHooks("after_resource_update", map[string]any{
		"id":                   float64(resource.ID),
		"name":                 resource.Name,
		"description":          resource.Description,
		"meta":                 string(resource.Meta),
		"resource_category_id": float64(resource.ResourceCategoryId),
		"owner_id":             hookID(resource.OwnerId),
	})

	ctx.InvalidateSearchCacheByType(EntityTypeResource)
	return &resource, nil
}

// GetSeriesSiblings returns other resources in the same series, ordered by created_at.
func (ctx *MahresourcesContext) GetSeriesSiblings(resourceID uint, seriesID uint) ([]*models.Resource, error) {
	var resources []*models.Resource
	return resources, ctx.db.
		Where("series_id = ? AND id != ?", seriesID, resourceID).
		Order("created_at ASC").
		Preload("ResourceCategory").
		Find(&resources).Error
}

// GetResourceByHash retrieves a resource by its content hash.
// This is useful for serving resources in contexts where only the hash is known,
// such as shared note resource serving.
func (ctx *MahresourcesContext) GetResourceByHash(hash string) (*models.Resource, error) {
	var resource models.Resource
	if err := ctx.db.Where("hash = ?", hash).First(&resource).Error; err != nil {
		return nil, err
	}
	return &resource, nil
}

// ServeResourceByHash serves a resource file by its content hash.
// Prefer ServeResource when the caller has already resolved the exact resource
// row (e.g. a shared note's attached or gallery resource), so deduplicated rows
// sharing a hash cannot leak another resource's filename or content type.
func (ctx *MahresourcesContext) ServeResourceByHash(w http.ResponseWriter, r *http.Request, hash string) {
	resource, err := ctx.GetResourceByHash(hash)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	ctx.ServeResource(w, r, resource)
}

// ServeResource serves a specific already-authorized resource file with stored
// file safety headers.
func (ctx *MahresourcesContext) ServeResource(w http.ResponseWriter, r *http.Request, resource *models.Resource) {
	if resource == nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	// Get the appropriate filesystem for this resource
	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		http.Error(w, "Storage not found", http.StatusNotFound)
		return
	}

	file, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", resource.ContentType)
	// The stored type is whatever was uploaded or sniffed. The share origin's CSP
	// allows inline script, so an HTML or SVG file must not render in it.
	storedfile.ApplyStoredFileSafety(w.Header(), resource.ContentType, resource.Name, true)
	http.ServeContent(w, r, resource.Name, resource.UpdatedAt, file)
}

func uintPtrOrNil(v uint) *uint {
	if v == 0 {
		return nil
	}
	return &v
}

func (ctx *MahresourcesContext) resourceCategoryIdOrDefault(v uint) uint {
	if v == 0 {
		return ctx.DefaultResourceCategoryID
	}
	return v
}

// resolveResourceCategory determines the category for a resource.
// If v == 0 (not specified), runs auto-detection. Otherwise uses v as-is.
func (ctx *MahresourcesContext) resolveResourceCategory(v uint, contentType string, width, height uint, fileSize int64) uint {
	if v != 0 {
		return v
	}
	return ctx.detectResourceCategory(contentType, width, height, fileSize)
}
