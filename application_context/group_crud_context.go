package application_context

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"gorm.io/gorm"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/mrql"
)

// ErrScopedOwnerClear refuses a write that would leave a group or note with no
// owner when the caller is group-limited. An owner-less row is in nobody's
// subtree, so the row (and, for a group, everything under it) would leave the
// caller's own view and that of every account scoped above it, and only an
// unscoped account could bring it back. An authorization answer (403).
var ErrScopedOwnerClear = errors.New("a group-limited account cannot remove an owner")

func (ctx *MahresourcesContext) CreateGroup(groupQuery *query_models.GroupCreator) (*models.Group, error) {
	if err := ctx.prepareGroupCreate(groupQuery); err != nil {
		return nil, err
	}
	return ctx.writeGroup(groupQuery)
}

// prepareGroupCreate is the part of CreateGroup that runs before its
// transaction: it checks the request and runs before_group_create, applying
// the hook's changes to groupQuery. writeGroup is the rest. A caller that
// creates a group inside a transaction of its own (CreateNoteApp) runs this
// first, outside it, so the hook never runs with that transaction open.
func (ctx *MahresourcesContext) prepareGroupCreate(groupQuery *query_models.GroupCreator) error {
	groupQuery.Name = strings.TrimSpace(groupQuery.Name)
	if groupQuery.Name == "" {
		return errors.New("group name needed")
	}

	if err := ValidateEntityName(groupQuery.Name, "group"); err != nil {
		return err
	}

	if groupQuery.Meta == "" {
		groupQuery.Meta = "{}"
	}

	if err := ValidateMeta(groupQuery.Meta); err != nil {
		return err
	}

	hookData := map[string]any{
		"id":          float64(0),
		"name":        groupQuery.Name,
		"description": groupQuery.Description,
		"meta":        groupQuery.Meta,
		"category_id": float64(groupQuery.CategoryId),
		"owner_id":    float64(groupQuery.OwnerId),
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_group_create", hookData)
	if hookErr != nil {
		return hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		groupQuery.Name = name
	}
	if desc, ok := hookData["description"].(string); ok {
		groupQuery.Description = desc
	}
	if hMeta, ok := hookData["meta"].(string); ok {
		groupQuery.Meta = hMeta
	}
	return nil
}

// writeGroup is the part of CreateGroup after its before-hook: the transaction,
// the log entry and after_group_create.
func (ctx *MahresourcesContext) writeGroup(groupQuery *query_models.GroupCreator) (*models.Group, error) {
	if groupQuery.Meta == "" {
		groupQuery.Meta = "{}"
	}
	if err := ValidateMeta(groupQuery.Meta); err != nil {
		return nil, err
	}
	var groupUrl *types.URL
	if groupQuery.URL != "" {
		parsedURL, err := url.Parse(groupQuery.URL)
		if err != nil {
			return nil, err
		}
		groupUrl = (*types.URL)(parsedURL)
	}

	group := models.Group{
		Name:        groupQuery.Name,
		Description: groupQuery.Description,
		CategoryId:  uintPtrOrNil(groupQuery.CategoryId),
		Meta:        []byte(groupQuery.Meta),
		URL:         groupUrl,
	}

	// db.Transaction rather than db.Begin: on a handle that is already inside a
	// transaction, Begin returns ErrInvalidTransaction (a *sql.Tx is neither a
	// TxBeginner nor a ConnPoolBeginner) while Transaction issues a SAVEPOINT.
	// mah.db.transaction is the caller that needs that.
	//
	// Panics are handled differently now, deliberately. The deferred recover
	// this replaces rolled back and then *swallowed* the panic, so the function
	// returned (nil, nil) — a create that reports neither a group nor an error,
	// which every caller then dereferences. db.Transaction rolls back and lets
	// the panic continue to the recovery middleware.
	if err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if groupQuery.CategoryId != 0 {
			lockedCats, err := lockCarriersForShareTx(tx, models.TemplateCarrierCategory, []uint{groupQuery.CategoryId})
			if err != nil {
				return err
			}
			cat, exists := lockedCats[groupQuery.CategoryId]
			if !exists {
				return errors.New("category not found")
			}
			if err := ctx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, 0, group.Meta); err != nil {
				return err
			}
		}

		if groupQuery.OwnerId != 0 {
			var ownerCheck models.Group
			if err := tx.Select("id").First(&ownerCheck, groupQuery.OwnerId).Error; err != nil {
				return errors.New("owner group not found")
			}
			group.OwnerId = &groupQuery.OwnerId
		}

		if err := tx.Create(&group).Error; err != nil {
			if isForeignKeyError(err) {
				return errors.New("referenced category or owner does not exist")
			}
			return err
		}

		// Reject self-ownership (can only check after Create assigns the ID)
		if group.OwnerId != nil && *group.OwnerId == group.ID {
			return errors.New("a group cannot be its own owner")
		}

		if len(groupQuery.Groups) > 0 {
			if err := ValidateAssociationIDs[models.Group](tx, groupQuery.Groups, "groups"); err != nil {
				return err
			}
			groups := BuildAssociationSlice(groupQuery.Groups, GroupFromID)

			if createGroupsErr := appendLinks(tx, &group, "RelatedGroups", &groups); createGroupsErr != nil {
				return createGroupsErr
			}
		}

		if len(groupQuery.Tags) > 0 {
			if err := ValidateAssociationIDs[models.Tag](tx, groupQuery.Tags, "tags"); err != nil {
				return err
			}
			tags := BuildAssociationSlice(groupQuery.Tags, TagFromID)

			if createTagsErr := appendLinks(tx, &group, "Tags", &tags); createTagsErr != nil {
				return createTagsErr
			}
		}

		return nil
	}); err != nil {
		return nil, err
	}

	ctx.syncMentionsForGroup(&group)

	ctx.Logger().Info(models.LogActionCreate, "group", &group.ID, group.Name, "Created group", nil)

	ctx.RunAfterPluginHooks("after_group_create", map[string]any{
		"id":          float64(group.ID),
		"name":        group.Name,
		"description": group.Description,
		"meta":        string(group.Meta),
		"category_id": hookID(group.CategoryId),
		"owner_id":    hookID(group.OwnerId),
	})

	ctx.InvalidateSearchCacheByType(EntityTypeGroup)
	return &group, nil
}

func (ctx *MahresourcesContext) UpdateGroup(groupQuery *query_models.GroupEditor) (*models.Group, error) {
	if groupQuery.Name == "" {
		return nil, errors.New("group name needed")
	}

	if err := ValidateEntityName(groupQuery.Name, "group"); err != nil {
		return nil, err
	}

	// The scoped UPDATE below matches no rows for a group outside the subtree,
	// but RowsAffected is never consulted, and the relation cleanup that follows
	// is keyed on groupQuery.ID rather than on what was actually updated. Without
	// this check a group-limited caller — reaching here through mah.db.update_group
	// from a hook — deletes the constrained edges incident to a group it cannot
	// see, controlling NEITHER endpoint. That is a different and worse case than
	// re-categorising a group it does own, which is listed as known-open.
	//
	// Checked before the hook fires, so a refused update does not run
	// before_group_update either, matching DeleteCategory. visibleGroupIDs reads
	// the allow-list already on the db context and issues no query.
	if !ctx.visibleGroupIDs([]uint{groupQuery.ID})[groupQuery.ID] {
		return nil, gorm.ErrRecordNotFound
	}

	hookData := map[string]any{
		"id":          float64(groupQuery.ID),
		"name":        groupQuery.Name,
		"description": groupQuery.Description,
		"meta":        groupQuery.Meta,
		"category_id": float64(groupQuery.CategoryId),
		"owner_id":    float64(groupQuery.OwnerId),
	}
	hookData, hookErr := ctx.RunBeforePluginHooks("before_group_update", hookData)
	if hookErr != nil {
		return nil, hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		groupQuery.Name = name
	}
	if desc, ok := hookData["description"].(string); ok {
		groupQuery.Description = desc
	}
	if hMeta, ok := hookData["meta"].(string); ok {
		groupQuery.Meta = hMeta
	}

	groups := BuildAssociationSlicePtr(groupQuery.Groups, GroupPtrFromID)
	tags := BuildAssociationSlicePtr(groupQuery.Tags, TagPtrFromID)

	if groupQuery.Meta == "" {
		groupQuery.Meta = "{}"
	}

	if err := ValidateMeta(groupQuery.Meta); err != nil {
		return nil, err
	}

	group := &models.Group{
		ID:          groupQuery.ID,
		Name:        groupQuery.Name,
		Description: groupQuery.Description,
		CategoryId:  uintPtrOrNil(groupQuery.CategoryId),
		Meta:        []byte(groupQuery.Meta),
	}

	if groupQuery.URL != "" {
		parsedURL, err := url.Parse(groupQuery.URL)

		if groupQuery.URL != "" && err != nil {
			return nil, err
		}

		groupUrl := (*types.URL)(parsedURL)
		group.URL = groupUrl
	} else {
		group.URL = nil
	}

	// See CreateGroup: db.Transaction so this path savepoint-nests inside a
	// transaction the caller already opened.
	if err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// The check before the hook read the request's allow-list, a snapshot
		// that can predate an admin moving this group out of the subtree. Ask
		// the current tree and run everything below against it. The explicit
		// refusal matters: on a stale target the UPDATE would merely match no
		// row, while the id-keyed tag and relation writes after it would still
		// run. The account itself is re-read for every principal: one bound
		// while unscoped and confined since must not write unconfined.
		//
		// The stored owner is read without the scope filter: the scope root's
		// parent is outside the subtree, so a scoped read of it fails, and a
		// save that leaves the owner as it is must not need to see it (#104).
		// An unchanged owner is neither validated nor written.
		base := tx
		var current struct{ OwnerId *uint }
		readState := func() error {
			var err error
			if tx, err = ctx.rescopeTx(base); err != nil {
				return err
			}
			if ctx.isScopedPrincipal() {
				var n int64
				if err := tx.Model(&models.Group{}).Where("id = ?", groupQuery.ID).Limit(1).Count(&n).Error; err != nil {
					return err
				}
				if n == 0 {
					return gorm.ErrRecordNotFound
				}
			}
			current.OwnerId = nil
			return tx.Raw("SELECT owner_id FROM groups WHERE id = ?", groupQuery.ID).Scan(&current).Error
		}
		// A group-limited principal can neither see nor move its scope root's
		// placement: GetGroup presents the root as ownerless, so a partial
		// update carries no OwnerId. The scope root's stored owner is kept
		// whatever the request says, and not echoed, decided by the root's id
		// alone: branching on the stored owner would answer differently for a
		// root with a hidden parent and a truly ownerless one. Any other group
		// whose stored owner lies outside the subtree (the snapshot predates a
		// re-parent) is kept too.
		ownerHidden := func() bool {
			sf := scopeFromContext(tx.Statement.Context)
			if sf == nil {
				return false
			}
			if scopeRoot, forced, _ := ctx.principalForcedScope(); forced && groupQuery.ID == scopeRoot {
				return true
			}
			return current.OwnerId != nil && !sf.containsGroup(*current.OwnerId)
		}
		sameOwner := func() bool {
			return ownerHidden() ||
				(current.OwnerId == nil && groupQuery.OwnerId == 0) ||
				(current.OwnerId != nil && *current.OwnerId == groupQuery.OwnerId)
		}
		if err := readState(); err != nil {
			return err
		}
		ownerUnchanged := sameOwner()
		if !ownerUnchanged {
			// A re-parent (clearing the owner is one, to the root) serialises
			// against every other re-parent: the cycle walk below reads an
			// ancestor CHAIN that a concurrent re-parent could extend between
			// the walk and the write, and row locks cannot freeze a chain. The
			// reads above took no row lock, so the advisory lock still comes
			// before any row lock (see group_tree_lock.go). A save that keeps
			// the owner writes no owner column and takes no tree lock, so a
			// rename never queues behind a long delete or merge, and the wait
			// for a move is bounded (ErrGroupTreeBusy). The state is read again
			// under the lock: the tree may have changed while this waited.
			if err := ctx.lockGroupTreeMutationBounded(base); err != nil {
				return err
			}
			if err := readState(); err != nil {
				return err
			}
			ownerUnchanged = sameOwner()
		}
		// Step 2 (Carrier FOR SHARE) MUST happen BEFORE Association("Owner").Clear()
		// or any Group row lock/write, preserving global lock order:
		// Group Tree -> Carrier -> Entities -> SchemaConflict.
		if groupQuery.CategoryId != 0 {
			lockedCats, err := lockCarriersForShareTx(tx, models.TemplateCarrierCategory, []uint{groupQuery.CategoryId})
			if err != nil {
				return err
			}
			cat, exists := lockedCats[groupQuery.CategoryId]
			if !exists {
				return errors.New("category not found")
			}
			if err := ctx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, group.ID, group.Meta); err != nil {
				return err
			}
		}

		if ownerUnchanged {
			if current.OwnerId != nil && !ownerHidden() {
				owner := *current.OwnerId
				group.OwnerId = &owner
				// The response carries the id-only owner it always did; the
				// owner columns are not written (see columns below).
				group.Owner = &models.Group{ID: owner}
			}
		} else if groupQuery.OwnerId != 0 {
			if groupQuery.OwnerId == groupQuery.ID {
				return errors.New("a group cannot be its own owner")
			}
			// The proposed owner must be visible to the caller (tx carries its
			// scope). Its ancestry is a structural fact, so the cycle walk reads
			// it unscoped and bounded by a visited set, failing closed on a
			// read error or a loop, as the mass edit's walk does: a depth cap
			// that passes silently let a chain deeper than the cap close a cycle.
			var proposed models.Group
			if err := tx.Select("id", "owner_id").First(&proposed, groupQuery.OwnerId).Error; err != nil {
				return errors.New("owner group not found")
			}
			walk := unscopedTx(tx)
			seen := map[uint]bool{proposed.ID: true}
			next := proposed.OwnerId
			for next != nil {
				if *next == groupQuery.ID {
					return errors.New("setting this owner would create an ownership cycle")
				}
				if seen[*next] {
					return errors.New("the proposed owner's ancestry already loops")
				}
				seen[*next] = true
				var ancestor models.Group
				err := walk.Select("id", "owner_id").Where("id = ?", *next).Take(&ancestor).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					break // the chain ends at a row that is gone
				}
				if err != nil {
					return fmt.Errorf("checking group ancestry: %w", err)
				}
				next = ancestor.OwnerId
			}
			group.OwnerId = &groupQuery.OwnerId
			group.Owner = &models.Group{ID: groupQuery.OwnerId}
		} else if ctx.isScopedPrincipal() {
			return ErrScopedOwnerClear
		} else if err := tx.Model(group).Association("Owner").Clear(); err != nil {
			return err
		}

		columns := []string{"Name", "Description", "Meta", "URL", "CategoryId"}
		if !ownerUnchanged {
			columns = append(columns, "OwnerId", "Owner")
		}
		if err := tx.Model(group).Select(columns).Updates(group).Error; err != nil {
			if isForeignKeyError(err) {
				return errors.New("referenced category or owner does not exist")
			}
			return err
		}
		if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityGroup, []uint{group.ID}); err != nil {
			return err
		}

		// Clean up GroupRelation records that become invalid after category change.
		// A relation is invalid if the group's new category doesn't match what
		// the relation type requires for that position (from or to).
		//
		// Item 4.1. These four DELETEs were keyed only on group.ID, and
		// group_relations is not in scopeColumn, so no callback confined the far
		// endpoint: a group-limited caller re-categorising a group inside its own
		// subtree destroyed edges reaching groups it cannot see, created by an
		// operator it cannot be. The edge is spared now. What is left behind is a
		// row whose category no longer matches its relation type -- a create-time
		// constraint only, never enforced at read time, and one that MergeGroups
		// already produces routinely by copying edges with no revalidation. A
		// spared inconsistent row is repairable by an editor; a deleted edge is
		// not.
		//
		// The caller's own view does not change either way: scopeRelationQuery
		// and GetGroup's relCond already hide out-of-subtree edges from it, so it
		// never saw these and still cannot.
		//
		// Deliberately not the shape the roadmap card proposed. Appending an
		// `IN (<subtree ids>)` predicate is the construction visibleGroupIDs'
		// own comment rejects -- it can trip SQLITE_MAX_VARIABLE_NUMBER and
		// Postgres's parameter ceiling, and subtreeScopeIDs re-runs the recursive
		// group-tree CTE per call. Selecting the handful of edges incident to one
		// group and filtering them in Go bounds the id list by the group's own
		// degree instead, and reads an allow-list that is already materialised.
		newCategoryId := groupQuery.CategoryId
		if newCategoryId == 0 {
			// Category cleared: delete all relations where this group occupies a position
			// that has a non-NULL category constraint on the relation type.
			if err := ctx.deleteRelationsSparingUnseen(tx, group.ID,
				"from_group_id = ? AND relation_type_id IN (SELECT id FROM group_relation_types WHERE from_category_id IS NOT NULL)",
				group.ID,
			); err != nil {
				return err
			}
			if err := ctx.deleteRelationsSparingUnseen(tx, group.ID,
				"to_group_id = ? AND relation_type_id IN (SELECT id FROM group_relation_types WHERE to_category_id IS NOT NULL)",
				group.ID,
			); err != nil {
				return err
			}
		} else {
			// Category changed to a specific value: delete relations where the relation
			// type's category constraint for this group's position doesn't match.
			if err := ctx.deleteRelationsSparingUnseen(tx, group.ID,
				"from_group_id = ? AND relation_type_id IN (SELECT id FROM group_relation_types WHERE from_category_id IS NOT NULL AND from_category_id != ?)",
				group.ID, newCategoryId,
			); err != nil {
				return err
			}
			if err := ctx.deleteRelationsSparingUnseen(tx, group.ID,
				"to_group_id = ? AND relation_type_id IN (SELECT id FROM group_relation_types WHERE to_category_id IS NOT NULL AND to_category_id != ?)",
				group.ID, newCategoryId,
			); err != nil {
				return err
			}
		}

		// The ids are checked without a lock, and the writes below go through
		// appendLinks and an Omit on the tag Replace, which write join rows
		// only: a row deleted after the check is never recreated (#124).
		if len(groupQuery.Groups) > 0 {
			if err := ValidateAssociationIDs[models.Group](tx, groupQuery.Groups, "groups"); err != nil {
				return err
			}
		}

		if len(groupQuery.Tags) > 0 {
			if err := ValidateAssociationIDs[models.Tag](tx, groupQuery.Tags, "tags"); err != nil {
				return err
			}
		}

		if err := tx.Model(group).Omit("Tags.*").Association("Tags").Replace(tags); err != nil {
			return err
		}

		// The list comes from the caller's scoped view, so related groups it
		// cannot see keep their links (see clearLinks).
		if err := ctx.clearLinks(tx, group, "RelatedGroups", groupRelatedLink, group.ID); err != nil {
			return err
		}
		if len(groups) > 0 {
			if err := appendLinks(tx, group, "RelatedGroups", groups); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		return nil, err
	}

	ctx.syncMentionsForGroup(group)

	ctx.Logger().Info(models.LogActionUpdate, "group", &group.ID, group.Name, "Updated group", nil)

	ctx.RunAfterPluginHooks("after_group_update", map[string]any{
		"id":          float64(group.ID),
		"name":        group.Name,
		"description": group.Description,
		"meta":        string(group.Meta),
		"category_id": hookID(group.CategoryId),
		"owner_id":    hookID(group.OwnerId),
	})

	ctx.InvalidateSearchCacheByType(EntityTypeGroup)
	return group, nil
}

func (ctx *MahresourcesContext) GetGroup(id uint) (*models.Group, error) {
	var group models.Group

	// group_relations is not an owner-scoped table, so a group-limited principal
	// viewing an in-scope group could otherwise read its relations to (and the
	// IDs of) out-of-subtree groups. Confine each preloaded relation's far
	// endpoint to the subtree. A subtree that could not be read is an error, not
	// a group shown without its edges; a principal that sees nothing gets none.
	ids, scoped, deny, scopeErr := ctx.subtreeScopeIDsChecked()
	if scopeErr != nil {
		return nil, scopeErr
	}
	relCond := func(farCol string) func(*gorm.DB) *gorm.DB {
		return func(tx *gorm.DB) *gorm.DB {
			switch {
			case deny:
				return tx.Where("1 = 0")
			case scoped:
				cond, arg := idSetCondition(tx, farCol, ids, 1)
				return tx.Where(cond, arg)
			default:
				return tx
			}
		}
	}

	err := ctx.db.
		Preload("OwnGroups", pageLimit).
		Preload("OwnGroups.Category").
		Preload("OwnResources", pageLimitCustom(5)).
		Preload("OwnResources.ResourceCategory").
		Preload("OwnNotes", pageLimit).
		Preload("OwnNotes.NoteType").
		Preload("OwnNotes.Owner.Category").
		Preload("OwnNotes.Owner.Owner").
		Preload("OwnNotes.Owner.Owner.Category").
		Preload("RelatedResources", pageLimitCustom(5)).
		Preload("RelatedResources.ResourceCategory").
		Preload("RelatedNotes", pageLimit).
		Preload("RelatedNotes.NoteType").
		Preload("RelatedNotes.Owner.Category").
		Preload("RelatedNotes.Owner.Owner").
		Preload("RelatedNotes.Owner.Owner.Category").
		Preload("RelatedGroups", pageLimit).
		Preload("RelatedGroups.Category").
		Preload("Tags").
		Preload("Owner").
		Preload("Owner.Category").
		Preload("Owner.Owner").
		Preload("Owner.Owner.Category").
		Preload("Category", pageLimit).
		Preload("Relationships", relCond("to_group_id")).
		Preload("Relationships.ToGroup").
		Preload("Relationships.ToGroup.Category").
		Preload("Relationships.RelationType").
		Preload("BackRelations", relCond("from_group_id")).
		Preload("BackRelations.FromGroup").
		Preload("BackRelations.FromGroup.Category").
		Preload("BackRelations.RelationType").
		First(&group, id).Error

	return &group, err
}

// RelatedGroupIDs answers every group a group is related to that this account can see.
// GetGroup reads only the first of them, and UpdateGroup takes its list as all of them.
func (ctx *MahresourcesContext) RelatedGroupIDs(id uint) ([]uint, error) {
	var ids []uint
	return ids, ctx.db.Model(&models.Group{}).Where("id IN (SELECT related_group_id FROM group_related_groups WHERE group_id = ?)", id).Order("id").Pluck("id", &ids).Error
}

// GetGroupByID returns a group without preloading associations.
// Use this for internal operations that only need the group entity itself.
func (ctx *MahresourcesContext) GetGroupByID(id uint) (*models.Group, error) {
	var group models.Group
	return &group, ctx.db.First(&group, id).Error
}

func (ctx *MahresourcesContext) GetGroups(offset, maxResults int, query *query_models.GroupQuery) ([]models.Group, error) {
	return withMRQLFilterBound(ctx, mrql.EntityGroup, query.MRQL, func(ctx *MahresourcesContext) ([]models.Group, error) {
		return ctx.getGroups(offset, maxResults, query)
	})
}

func (ctx *MahresourcesContext) getGroups(offset, maxResults int, query *query_models.GroupQuery) ([]models.Group, error) {
	var groups []models.Group
	groupScope := database_scopes.GroupQuery(query, false, ctx.db, ctx.listVisibility())

	db := ctx.db.Scopes(groupScope)
	db, err := ctx.applyMRQLFilter(db, mrql.EntityGroup, query.MRQL)
	if err != nil {
		return nil, err
	}

	err = db.Limit(maxResults).
		Offset(offset).
		Preload("Tags").
		Preload("Category").
		Preload("Owner.Category").
		Preload("Owner.Owner").
		Preload("Owner.Owner.Category").
		Find(&groups).Error

	return groups, err
}

func (ctx *MahresourcesContext) GetGroupsWithIds(ids *[]uint) ([]*models.Group, error) {
	var groups []*models.Group

	if len(*ids) == 0 {
		return groups, nil
	}

	return groups, ctx.db.Preload("Category").Find(&groups, ids).Error
}

func (ctx *MahresourcesContext) GetGroupsCount(query *query_models.GroupQuery) (int64, error) {
	return withMRQLFilterBound(ctx, mrql.EntityGroup, query.MRQL, func(ctx *MahresourcesContext) (int64, error) {
		return ctx.getGroupsCount(query)
	})
}

func (ctx *MahresourcesContext) getGroupsCount(query *query_models.GroupQuery) (int64, error) {
	var group models.Group
	var count int64

	db := ctx.db.Scopes(database_scopes.GroupQuery(query, true, ctx.db, ctx.listVisibility())).Model(&group)
	db, err := ctx.applyMRQLFilter(db, mrql.EntityGroup, query.MRQL)
	if err != nil {
		return 0, err
	}

	return count, db.Count(&count).Error
}

func (ctx *MahresourcesContext) GetPopularGroupTags(query *query_models.GroupQuery) ([]PopularTag, error) {
	return withMRQLFilterBound(ctx, mrql.EntityGroup, query.MRQL, func(ctx *MahresourcesContext) ([]PopularTag, error) {
		return ctx.getPopularGroupTags(query)
	})
}

func (ctx *MahresourcesContext) getPopularGroupTags(query *query_models.GroupQuery) ([]PopularTag, error) {
	var res []PopularTag

	db := ctx.db.Model(&models.Group{}).
		Scopes(database_scopes.GroupQuery(query, true, ctx.db, ctx.listVisibility())).
		Joins("INNER JOIN group_tags pt ON pt.group_id = groups.id").
		Joins("INNER JOIN tags t ON t.id = pt.tag_id").
		Select("t.id AS id, t.name AS name, count(*) AS count").
		Group("t.id, t.name").
		Order("count DESC").
		Limit(20)

	db, err := ctx.applyMRQLFilter(db, mrql.EntityGroup, query.MRQL)
	if err != nil {
		return nil, err
	}

	// Model and Find, not Table and Scan: Scan runs GORM's Row chain, and Find into
	// PopularTag without a Model names the table popular_tags. Either way the
	// subtree scope callback never matched, so a scoped user saw tags from
	// outside their subtree.
	return res, db.Find(&res).Error
}

type groupDeleteEffect struct {
	TaxonomyID, OwnerID float64
	ID                  uint
	Name                string
}

type groupDeleteEffectSink interface {
	LogDeleted(*MahresourcesContext, groupDeleteEffect)
	RunAfterHook(*MahresourcesContext, groupDeleteEffect)
	InvalidateCache(*MahresourcesContext, groupDeleteEffect)
}

type defaultGroupDeleteEffectSink struct{}

func (defaultGroupDeleteEffectSink) LogDeleted(ctx *MahresourcesContext, event groupDeleteEffect) {
	ctx.Logger().Info(models.LogActionDelete, "group", &event.ID, event.Name, "Deleted group", nil)
}
func (defaultGroupDeleteEffectSink) RunAfterHook(ctx *MahresourcesContext, event groupDeleteEffect) {
	ctx.RunAfterPluginHooks("after_group_delete", map[string]any{"id": float64(event.ID), "name": event.Name, "category_id": event.TaxonomyID, "owner_id": event.OwnerID})
}
func (defaultGroupDeleteEffectSink) InvalidateCache(ctx *MahresourcesContext, _ groupDeleteEffect) {
	ctx.InvalidateSearchCacheByType(EntityTypeGroup)
}

func (ctx *MahresourcesContext) emitGroupDeleteEffects(events []groupDeleteEffect) {
	sink := ctx.groupDeleteEffectSink
	if sink == nil {
		sink = defaultGroupDeleteEffectSink{}
	}
	for _, event := range events {
		sink.LogDeleted(ctx, event)
		sink.RunAfterHook(ctx, event)
		sink.InvalidateCache(ctx, event)
	}
}

func (ctx *MahresourcesContext) prepareGroupDelete(groupID uint) error {
	_, err := ctx.RunBeforePluginHooks("before_group_delete", map[string]any{"id": float64(groupID)})
	return err
}

// deleteGroupInTransaction performs only database work and returns the effect
// payload to emit after the owning transaction commits.
func (ctx *MahresourcesContext) deleteGroupInTransaction(groupID uint) (groupDeleteEffect, error) {
	group, err := ctx.lockScopeGroup(ctx.db, groupID, "delete")
	if err != nil {
		return groupDeleteEffect{}, err
	}
	ctx.EnsureForeignKeysActive(ctx.db)
	if err := rejectGroupDeletionIfUserScope(ctx.db, groupID); err != nil {
		return groupDeleteEffect{}, err
	}

	// The deleted group's children and content lose their owner. For a
	// group-limited caller that would put them in nobody's subtree, out of the
	// caller's reach for good (#104), so they go to the deleted group's parent
	// instead. That parent is inside the subtree: the caller can see the group,
	// and its own scope group cannot be deleted (rejectGroupDeletionIfUserScope).
	var heir *uint
	if ctx.isScopedPrincipal() {
		if group.OwnerId == nil {
			return groupDeleteEffect{}, ErrScopedOwnerClear
		}
		parent := *group.OwnerId
		if err := refuseHeirInsideDeletedSubtree(unscopedTx(ctx.db), groupID, parent); err != nil {
			return groupDeleteEffect{}, err
		}
		heir = &parent
	}
	if err := ctx.db.Model(&models.Group{}).Where("owner_id = ?", groupID).Update("owner_id", heir).Error; err != nil {
		return groupDeleteEffect{}, err
	}
	if err := ctx.db.Model(&models.Note{}).Where("owner_id = ?", groupID).Update("owner_id", heir).Error; err != nil {
		return groupDeleteEffect{}, err
	}
	if err := ctx.db.Model(&models.Resource{}).Where("owner_id = ?", groupID).Update("owner_id", heir).Error; err != nil {
		return groupDeleteEffect{}, err
	}
	if err := ctx.db.Exec("DELETE FROM group_related_groups WHERE related_group_id = ?", groupID).Error; err != nil {
		return groupDeleteEffect{}, err
	}
	if err := ctx.db.
		Select("RelatedResources", "RelatedNotes", "RelatedGroups", "Relationships", "BackRelations", "Tags").
		Delete(group).Error; err != nil {
		return groupDeleteEffect{}, err
	}
	if err := ScrubGroupFromBlocks(ctx.db, groupID); err != nil {
		return groupDeleteEffect{}, err
	}
	return groupDeleteEffect{ID: groupID, Name: group.Name, TaxonomyID: hookID(group.CategoryId), OwnerID: hookID(group.OwnerId)}, nil
}

// ErrScopedDeleteCycle refuses a group-limited delete whose heir sits at or
// below the deleted group: re-owning the deleted group's children to that heir
// would make the heir its own owner or keep an ownership cycle alive.
var ErrScopedDeleteCycle = errors.New("the group's parent is part of an ownership cycle through this group, so it cannot be deleted by a group-limited account")

// refuseHeirInsideDeletedSubtree fails when the heir's ownership chain (read
// unscoped, under the tree lock) reaches the deleted group. Only a legacy
// cycle can make that so: the heir is the deleted group's own parent. One
// recursive query walks the chain; UNION drops a row it has already produced,
// so a chain that loops elsewhere ends instead of recursing forever.
func refuseHeirInsideDeletedSubtree(walk *gorm.DB, deleted, heir uint) error {
	var reaches bool
	err := walk.Raw(`WITH RECURSIVE chain(id, owner_id) AS (
		SELECT id, owner_id FROM groups WHERE id = ?
		UNION
		SELECT g.id, g.owner_id FROM groups g JOIN chain c ON g.id = c.owner_id
	)
	SELECT EXISTS (SELECT 1 FROM chain WHERE owner_id = ?)`, heir, deleted).Scan(&reaches).Error
	if err != nil {
		return fmt.Errorf("checking group ancestry: %w", err)
	}
	if reaches {
		return ErrScopedDeleteCycle
	}
	return nil
}

func (ctx *MahresourcesContext) DeleteGroup(groupID uint) error {
	if err := ctx.prepareGroupDelete(groupID); err != nil {
		return err
	}
	var event groupDeleteEffect
	err := ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		if err := txCtx.lockUserManagementMutation(txCtx.db); err != nil {
			return err
		}
		// Re-owning the children is a re-parent, so it joins the tree-mutation
		// protocol after the user-management lock (see group_tree_lock.go);
		// otherwise a stale scoped re-parent queued on a child's row overwrites
		// the delete's change on Postgres (#113).
		if err := txCtx.lockGroupTreeMutation(txCtx.db); err != nil {
			return err
		}
		// A delete re-owns the group's children and content to the root, so the
		// group is judged against the subtree as it is now, not the request's
		// allow-list snapshot. The account is re-read for every principal (see
		// rescopeTx).
		rescoped, err := txCtx.rescopeTx(txCtx.db)
		if err != nil {
			return err
		}
		txCtx.db = rescoped
		event, err = txCtx.deleteGroupInTransaction(groupID)
		if err != nil {
			return err
		}
		return clearEntitySchemaConflictsTx(txCtx.db, models.SchemaEntityGroup, []uint{groupID})
	})
	if err != nil {
		return err
	}
	ctx.emitGroupDeleteEffects([]groupDeleteEffect{event})
	return nil
}

// deleteRelationsSparingUnseen deletes the edges `query` selects, except any
// whose far endpoint the caller cannot see.
//
// nearGroupID is the endpoint the caller is acting on; the other column is the
// far one. tx must be the caller's rescoped transaction (see rescopeTx). For an unscoped principal visibleGroupIDs reports every id visible,
// so every selected edge is deleted and behaviour is unchanged.
//
// Selecting first and deleting by id, rather than appending a subtree predicate
// to the DELETE, keeps the bound parameter list the size of one group's edge
// degree instead of the size of its subtree.
func (ctx *MahresourcesContext) deleteRelationsSparingUnseen(tx *gorm.DB, nearGroupID uint, query string, args ...any) error {
	var edges []models.GroupRelation
	if err := tx.Where(query, args...).Find(&edges).Error; err != nil {
		return err
	}
	if len(edges) == 0 {
		return nil
	}

	endpoints := make([]uint, 0, len(edges)*2)
	for _, edge := range edges {
		if edge.FromGroupId != nil {
			endpoints = append(endpoints, *edge.FromGroupId)
		}
		if edge.ToGroupId != nil {
			endpoints = append(endpoints, *edge.ToGroupId)
		}
	}
	// Visibility is read from tx, which UpdateGroup has rescoped to the tree
	// as it is now. ctx.db still carries the allow-list bound when the request
	// started, which can predate an admin moving the far endpoint out of the
	// subtree (#159).
	// Visible now (tx) and when the request was bound (ctx.db): an edge to a
	// group that left the subtree is not the caller's to delete, and neither
	// is one to a group that joined it after binding, which the caller never
	// saw (#159).
	onTx := *ctx
	onTx.db = narrowToBoundAllowList(ctx.db, tx)
	visible := onTx.visibleGroupIDs(endpoints)

	deletable := make([]uint, 0, len(edges))
	for _, edge := range edges {
		far := edge.ToGroupId
		if far != nil && *far == nearGroupID {
			far = edge.FromGroupId
		}
		// A dangling endpoint is not a group the caller is being protected
		// from; treat it as deletable so cleanup still collects the row.
		if far == nil || visible[*far] {
			deletable = append(deletable, edge.ID)
		}
	}
	if len(deletable) == 0 {
		return nil
	}

	return tx.Where("id IN ?", deletable).Delete(&models.GroupRelation{}).Error
}
