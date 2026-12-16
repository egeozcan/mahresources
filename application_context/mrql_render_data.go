package application_context

import (
	"context"
	"sort"
	"sync"

	"mahresources/models"
	"mahresources/mrql"
)

// MRQLRenderScope contains the hierarchy values used by scoped shortcodes for a
// group. Unresolved values use mrql.UnresolvedScopeSentinel.
type MRQLRenderScope struct {
	ScopeGroupName     string
	ScopeCategoryName  string
	ParentGroupID      uint
	ParentGroupName    string
	ParentCategoryName string
	RootGroupID        uint
	RootGroupName      string
	RootCategoryName   string
}

// MRQLRenderData is the batch-loaded scalar data needed to render MRQL cards.
// Carrier associations are intentionally not preloaded.
type MRQLRenderData struct {
	ResourceCategories map[uint]*models.ResourceCategory
	NoteTypes          map[uint]*models.NoteType
	Categories         map[uint]*models.Category
	Scopes             map[uint]MRQLRenderScope
}

type mrqlRenderDataCacheKey struct{}

type mrqlRenderDataCache struct {
	mu sync.Mutex

	resourceCategories map[uint]*models.ResourceCategory
	noteTypes          map[uint]*models.NoteType
	categories         map[uint]*models.Category
	scopes             map[uint]MRQLRenderScope

	loadedResourceCategories map[uint]bool
	loadedNoteTypes          map[uint]bool
	loadedCategories         map[uint]bool
	loadedScopes             map[uint]bool
}

func newMRQLRenderDataCache() *mrqlRenderDataCache {
	return &mrqlRenderDataCache{
		resourceCategories:       make(map[uint]*models.ResourceCategory),
		noteTypes:                make(map[uint]*models.NoteType),
		categories:               make(map[uint]*models.Category),
		scopes:                   make(map[uint]MRQLRenderScope),
		loadedResourceCategories: make(map[uint]bool),
		loadedNoteTypes:          make(map[uint]bool),
		loadedCategories:         make(map[uint]bool),
		loadedScopes:             make(map[uint]bool),
	}
}

// WithMRQLRenderDataCache attaches a request-local carrier/ancestry cache.
func WithMRQLRenderDataCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, mrqlRenderDataCacheKey{}, newMRQLRenderDataCache())
}

func renderDataCacheFromContext(ctx context.Context) *mrqlRenderDataCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(mrqlRenderDataCacheKey{}).(*mrqlRenderDataCache)
	return cache
}

// LoadMRQLRenderData batch-loads distinct carrier and group IDs. The four ID
// slices may contain duplicates and zero values. When reqCtx carries a render
// cache, overlapping calls query only missing IDs.
func (ctx *MahresourcesContext) LoadMRQLRenderData(
	reqCtx context.Context,
	resourceCategoryIDs, noteTypeIDs, categoryIDs, scopeGroupIDs []uint,
) (*MRQLRenderData, error) {
	if err := reqCtx.Err(); err != nil {
		return nil, err
	}

	cache := renderDataCacheFromContext(reqCtx)
	if cache == nil {
		cache = newMRQLRenderDataCache()
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()

	resourceCategoryIDs = uniqueNonZeroIDs(resourceCategoryIDs)
	noteTypeIDs = uniqueNonZeroIDs(noteTypeIDs)
	categoryIDs = uniqueNonZeroIDs(categoryIDs)
	scopeGroupIDs = uniqueNonZeroIDs(scopeGroupIDs)

	if err := ctx.loadMRQLResourceCategories(reqCtx, cache, resourceCategoryIDs); err != nil {
		return nil, err
	}
	if err := ctx.loadMRQLNoteTypes(reqCtx, cache, noteTypeIDs); err != nil {
		return nil, err
	}
	if err := ctx.loadMRQLCategories(reqCtx, cache, categoryIDs); err != nil {
		return nil, err
	}
	if err := ctx.loadMRQLScopes(reqCtx, cache, scopeGroupIDs); err != nil {
		return nil, err
	}

	data := &MRQLRenderData{
		ResourceCategories: make(map[uint]*models.ResourceCategory, len(resourceCategoryIDs)),
		NoteTypes:          make(map[uint]*models.NoteType, len(noteTypeIDs)),
		Categories:         make(map[uint]*models.Category, len(categoryIDs)),
		Scopes:             make(map[uint]MRQLRenderScope, len(scopeGroupIDs)),
	}
	for _, id := range resourceCategoryIDs {
		if carrier := cache.resourceCategories[id]; carrier != nil {
			data.ResourceCategories[id] = carrier
		}
	}
	for _, id := range noteTypeIDs {
		if carrier := cache.noteTypes[id]; carrier != nil {
			data.NoteTypes[id] = carrier
		}
	}
	for _, id := range categoryIDs {
		if carrier := cache.categories[id]; carrier != nil {
			data.Categories[id] = carrier
		}
	}
	for _, id := range scopeGroupIDs {
		data.Scopes[id] = cache.scopes[id]
	}
	return data, nil
}

func uniqueNonZeroIDs(ids []uint) []uint {
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func unloadedIDs(ids []uint, loaded map[uint]bool) []uint {
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if !loaded[id] {
			out = append(out, id)
		}
	}
	return out
}

func (ctx *MahresourcesContext) loadMRQLResourceCategories(reqCtx context.Context, cache *mrqlRenderDataCache, ids []uint) error {
	missing := unloadedIDs(ids, cache.loadedResourceCategories)
	if len(missing) == 0 {
		return nil
	}
	var rows []models.ResourceCategory
	if err := ctx.db.WithContext(reqCtx).Where("id IN ?", missing).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		cache.resourceCategories[rows[i].ID] = &rows[i]
	}
	for _, id := range missing {
		cache.loadedResourceCategories[id] = true
	}
	return nil
}

func (ctx *MahresourcesContext) loadMRQLNoteTypes(reqCtx context.Context, cache *mrqlRenderDataCache, ids []uint) error {
	missing := unloadedIDs(ids, cache.loadedNoteTypes)
	if len(missing) == 0 {
		return nil
	}
	var rows []models.NoteType
	if err := ctx.db.WithContext(reqCtx).Where("id IN ?", missing).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		cache.noteTypes[rows[i].ID] = &rows[i]
	}
	for _, id := range missing {
		cache.loadedNoteTypes[id] = true
	}
	return nil
}

func (ctx *MahresourcesContext) loadMRQLCategories(reqCtx context.Context, cache *mrqlRenderDataCache, ids []uint) error {
	missing := unloadedIDs(ids, cache.loadedCategories)
	if len(missing) == 0 {
		return nil
	}
	var rows []models.Category
	if err := ctx.db.WithContext(reqCtx).Where("id IN ?", missing).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		cache.categories[rows[i].ID] = &rows[i]
	}
	for _, id := range missing {
		cache.loadedCategories[id] = true
	}
	return nil
}

func (ctx *MahresourcesContext) loadMRQLScopes(reqCtx context.Context, cache *mrqlRenderDataCache, ids []uint) error {
	missing := unloadedIDs(ids, cache.loadedScopes)
	if len(missing) == 0 {
		return nil
	}

	// A group-limited principal may not learn anything above its scope root
	// (#122). This asks the principal, not the handle's allow-list, because a
	// WithMRQLPrincipal handle carries none.
	sentinel := mrql.UnresolvedScopeSentinel
	if scopeRoot, forced, deny := ctx.principalForcedScope(); deny || forced {
		for _, id := range missing {
			cache.scopes[id] = MRQLRenderScope{ParentGroupID: sentinel, RootGroupID: sentinel}
		}
		if forced {
			if err := ctx.loadScopedMRQLScopes(reqCtx, cache, missing, scopeRoot); err != nil {
				return err
			}
		}
		for _, id := range missing {
			cache.loadedScopes[id] = true
		}
		return nil
	}

	type ancestryRow struct {
		StartID      uint   `gorm:"column:start_id"`
		ID           uint   `gorm:"column:id"`
		OwnerID      *uint  `gorm:"column:owner_id"`
		Name         string `gorm:"column:name"`
		CategoryName string `gorm:"column:category_name"`
		Depth        int    `gorm:"column:depth"`
	}
	var rows []ancestryRow
	err := ctx.db.WithContext(reqCtx).Raw(`
		WITH RECURSIVE mrql_ancestry(start_id, id, owner_id, depth) AS (
			SELECT id, id, owner_id, 0 FROM groups WHERE id IN ?
			UNION ALL
			SELECT a.start_id, g.id, g.owner_id, a.depth + 1
			FROM mrql_ancestry a
			JOIN groups g ON g.id = a.owner_id
			WHERE a.depth < 50
		)
		SELECT a.start_id, a.id, a.owner_id, g.name,
			COALESCE(c.name, '') AS category_name, a.depth
		FROM mrql_ancestry a
		JOIN groups g ON g.id = a.id
		LEFT JOIN categories c ON c.id = g.category_id
		ORDER BY start_id, depth
	`, missing).Scan(&rows).Error
	if err != nil {
		if reqErr := reqCtx.Err(); reqErr != nil {
			return reqErr
		}
		return err
	}

	for _, id := range missing {
		cache.scopes[id] = MRQLRenderScope{ParentGroupID: sentinel, RootGroupID: sentinel}
	}
	for _, row := range rows {
		scope := cache.scopes[row.StartID]
		if row.Depth == 0 {
			scope.ScopeGroupName = row.Name
			scope.ScopeCategoryName = row.CategoryName
			if row.OwnerID != nil && *row.OwnerID > 0 {
				scope.ParentGroupID = *row.OwnerID
			}
		}
		if row.Depth == 1 {
			scope.ParentGroupName = row.Name
			scope.ParentCategoryName = row.CategoryName
		}
		// Rows are depth ordered; the deepest existing ancestor is the root, or
		// the same bounded fallback returned by ResolveRootScopeID for a cycle.
		scope.RootGroupID = row.ID
		scope.RootGroupName = row.Name
		scope.RootCategoryName = row.CategoryName
		cache.scopes[row.StartID] = scope
	}
	for _, id := range missing {
		cache.loadedScopes[id] = true
	}
	return nil
}

// loadScopedMRQLScopes fills the presentation scope of each id for a principal
// confined to scopeRoot's subtree. Membership walks UP from the requested ids
// and stops at the scope root, so it costs the ids' depth, not the subtree's
// size. The walk carries no start id, so ids that share a chain share its rows
// and a batch costs the distinct ancestors once, not each id's depth again;
// UNION drops a row already seen, so a cycle ends the walk. Each id is then
// placed by following owner links in memory: one that reaches the scope root
// resolves, one that runs off the top or into a cycle stays unresolved. Inside,
// the scope root is the root of every chain, a group's parent is its owner, and
// the scope root's own parent stays unresolved. Two statements: the walk, and
// the names of the resolved ids, their parents and the root.
func (ctx *MahresourcesContext) loadScopedMRQLScopes(reqCtx context.Context, cache *mrqlRenderDataCache, ids []uint, scopeRoot uint) error {
	db := ctx.db.WithContext(reqCtx)
	wrap := func(err error) error {
		if reqErr := reqCtx.Err(); reqErr != nil {
			return reqErr
		}
		return err
	}
	type link struct {
		ID      uint  `gorm:"column:id"`
		OwnerID *uint `gorm:"column:owner_id"`
	}
	inIDs, idsArg := idSetCondition(db, "g.id", ids, 1)
	var links []link
	if err := db.Raw(`WITH RECURSIVE scope_up(id, owner_id) AS (
			SELECT g.id, g.owner_id FROM groups g WHERE `+inIDs+`
			UNION
			SELECT g.id, g.owner_id FROM groups g
			JOIN scope_up u ON g.id = u.owner_id
			WHERE u.id <> ?
		)
		SELECT id, owner_id FROM scope_up`, idsArg, scopeRoot).Scan(&links).Error; err != nil {
		return wrap(err)
	}
	owner := make(map[uint]uint, len(links))
	for _, l := range links {
		if l.OwnerID != nil {
			owner[l.ID] = *l.OwnerID
		} else if _, seen := owner[l.ID]; !seen {
			owner[l.ID] = 0
		}
	}
	// inside memoises each walked node: true below or at the scope root.
	inside := map[uint]bool{scopeRoot: true}
	var resolve func(id uint) bool
	resolve = func(id uint) bool {
		var path []uint
		onPath := map[uint]bool{}
		cur := id
		result := false
		for {
			if v, done := inside[cur]; done {
				result = v
				break
			}
			parent, known := owner[cur]
			if !known || parent == 0 || onPath[cur] {
				break // off the top, not reached, or a cycle: outside
			}
			onPath[cur] = true
			path = append(path, cur)
			cur = parent
		}
		for _, n := range path {
			inside[n] = result
		}
		return result
	}
	var visible []uint
	nameIDs := []uint{scopeRoot}
	for _, id := range ids {
		if _, known := owner[id]; !known || !resolve(id) {
			continue
		}
		visible = append(visible, id)
		nameIDs = append(nameIDs, id)
		if id != scopeRoot && owner[id] != 0 {
			nameIDs = append(nameIDs, owner[id])
		}
	}
	if len(visible) == 0 {
		return nil
	}
	type named struct {
		ID           uint   `gorm:"column:id"`
		Name         string `gorm:"column:name"`
		CategoryName string `gorm:"column:category_name"`
	}
	inNames, namesArg := idSetCondition(db, "g.id", nameIDs, 1)
	var rows []named
	if err := db.Raw(`SELECT g.id, g.name, COALESCE(c.name, '') AS category_name
		FROM groups g LEFT JOIN categories c ON c.id = g.category_id
		WHERE `+inNames, namesArg).Scan(&rows).Error; err != nil {
		return wrap(err)
	}
	names := make(map[uint]named, len(rows))
	for _, r := range rows {
		names[r.ID] = r
	}
	root := names[scopeRoot]
	for _, id := range visible {
		self := names[id]
		scope := MRQLRenderScope{
			ScopeGroupName:    self.Name,
			ScopeCategoryName: self.CategoryName,
			ParentGroupID:     mrql.UnresolvedScopeSentinel,
			RootGroupID:       scopeRoot,
			RootGroupName:     root.Name,
			RootCategoryName:  root.CategoryName,
		}
		if parent := owner[id]; id != scopeRoot && parent != 0 {
			scope.ParentGroupID = parent
			scope.ParentGroupName = names[parent].Name
			scope.ParentCategoryName = names[parent].CategoryName
		}
		cache.scopes[id] = scope
	}
	return nil
}
