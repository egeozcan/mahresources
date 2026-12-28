package application_context

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
	"slices"
)

func (ctx *MahresourcesContext) MergeGroups(winnerId uint, loserIds []uint) error {
	if len(loserIds) == 0 {
		// Finding 92, group side: see MergeTags for why the phrasing keeps
		// "is required".
		return errors.New("at least one group to merge is required")
	}

	if winnerId == 0 {
		return errors.New("invalid winner ID")
	}

	for _, id := range loserIds {
		if id == 0 {
			return errors.New("invalid group ID")
		}
		if id == winnerId {
			return errors.New("winner cannot also be the loser")
		}
	}

	// A non-admin is refused a merge of any group that is someone's scope. Check
	// it before dispatching hooks so a refused merge usually fires none; the same
	// check is repeated under the lock below, which is the one that decides.
	if !ctx.Principal().IsAdmin() {
		for _, id := range loserIds {
			if err := rejectGroupDeletionIfUserScope(ctx.db, id); err != nil {
				return err
			}
		}
	}

	// before_group_delete runs BEFORE the transaction, as in DeleteGroup. The
	// transaction holds the user-management and tree advisory locks for its whole
	// length, and a hook that opens its own mah.db.transaction (a separate
	// connection) takes the same locks first thing and would wait on its caller.
	for _, id := range loserIds {
		if err := ctx.prepareGroupDelete(id); err != nil {
			return err
		}
	}

	var deleteEffects []groupDeleteEffect
	const maxConcreteLockRetries = 3
	var err error
	for attempt := 0; attempt < maxConcreteLockRetries; attempt++ {
		deleteEffects = nil
		err = ctx.WithTransaction(func(altCtx *MahresourcesContext) error {
			if err := altCtx.lockUserManagementMutation(altCtx.db); err != nil {
				return err
			}
			// A merge re-parents the losers' owned groups onto the winner, so it
			// extends ancestor chains exactly like an ordinary group update or the
			// mass edit's owner op — it joins the tree-mutation protocol, after the
			// user-management lock (the documented advisory order) and before any
			// group row is read or locked. See group_tree_lock.go.
			if err := altCtx.lockGroupTreeMutation(altCtx.db); err != nil {
				return err
			}
			// A merge pulls the losers' children and content under the winner, so
			// winner and losers must be inside the subtree as it is now, not as the
			// request's allow-list snapshot remembers it. After both locks, before
			// any group row is read. The account is re-read for every principal
			// (see rescopeTx).
			rescoped, rescopeErr := altCtx.rescopeTx(altCtx.db)
			if rescopeErr != nil {
				return rescopeErr
			}
			altCtx.db = rescoped

			// Step 2: Discover and lock the winner's Category FOR SHARE BEFORE
			// acquiring any Group row lock (universal lock order: Tree -> Carrier -> Groups).
			var preWinner struct{ CategoryId *uint }
			if preErr := altCtx.db.Model(&models.Group{}).Select("category_id").Where("id = ?", winnerId).Take(&preWinner).Error; preErr != nil && !errors.Is(preErr, gorm.ErrRecordNotFound) {
				return preErr
			}
			var lockedWinnerCats map[uint]carrierMetaSchema
			if preWinner.CategoryId != nil && *preWinner.CategoryId != 0 {
				var lockCatErr error
				lockedWinnerCats, lockCatErr = lockCarriersForShareTx(altCtx.db, models.TemplateCarrierCategory, []uint{*preWinner.CategoryId})
				if lockCatErr != nil {
					return lockCatErr
				}
			}

			// Group rows follow the shared security-boundary mutation lock. Lock the complete merge
			// set in ID order so concurrent merges agree with each other, and so scope
			// updates (which also lock their target group before users) cannot form the
			// former group-row/user-row deadlock cycle.
			lockIDs := append([]uint{winnerId}, loserIds...)
			sort.Slice(lockIDs, func(i, j int) bool { return lockIDs[i] < lockIDs[j] })
			lockedGroups := make(map[uint]*models.Group, len(lockIDs))
			for _, id := range lockIDs {
				if _, duplicate := lockedGroups[id]; duplicate {
					return fmt.Errorf("one or more loser groups not found")
				}
				group, lockErr := altCtx.lockScopeGroup(altCtx.db, id, "merge")
				if lockErr != nil {
					if id != winnerId && errors.Is(lockErr, gorm.ErrRecordNotFound) {
						return fmt.Errorf("one or more loser groups not found")
					}
					return lockErr
				}
				lockedGroups[id] = group
			}
			if !sameOptionalUint(lockedGroups[winnerId].CategoryId, preWinner.CategoryId) {
				return errConcreteLockDrift
			}

			// A merge moves every account scoped to a loser onto the winner
			// (transferUserScopeReferences below). Assigning a scope is admin-only,
			// so only an admin or the system may cause that move; anyone else gets
			// the refusal a delete of that group already gives. Checked here, under
			// the user-management lock and the loser row locks, and before any
			// transfer runs (the before_group_delete hooks already ran, outside the
			// locks; this check repeats the pre-dispatch one against current state).
			if !altCtx.Principal().IsAdmin() {
				for _, id := range loserIds {
					if err := rejectGroupDeletionIfUserScope(altCtx.db, id); err != nil {
						return err
					}
				}
			}

			winner := *lockedGroups[winnerId]
			losers := make([]*models.Group, 0, len(loserIds))
			for _, id := range loserIds {
				losers = append(losers, lockedGroups[id])
			}

			// Raw SQL below bypasses the GORM scope callbacks, so for a group-limited
			// principal every transferred association's far endpoint must be confined to
			// the subtree: a loser's association to an out-of-subtree group/note/resource
			// is left untouched rather than re-pointed at the (in-scope) winner. The
			// added filters are no-ops for an unscoped principal (admin/system/editor),
			// and fail-closed when the subtree could not be resolved (subtreeIDs empty →
			// IN () matches nothing). subtreeIDs are group IDs; notes/resources are
			// confined via their owner_id (the same column the read scope uses).
			subtreeIDs, scopedMerge, _ := altCtx.subtreeScopeIDs()
			// inSubtree confines col to subtreeIDs: inline (one parameter per id)
			// while a statement using it twice stays within the inline budget, one
			// JSON parameter past that, so a subtree of any size fits (#112).
			inSubtree := func(col string) (string, any) { return idSetCondition(altCtx.db, col, subtreeIDs, 2) }

			// Batch SQL transfers — tags (tags are global, never owner-scoped)
			if err := altCtx.db.Exec("INSERT INTO group_tags (group_id, tag_id) SELECT ?, tag_id FROM group_tags WHERE group_id IN ? ON CONFLICT DO NOTHING", winnerId, loserIds).Error; err != nil {
				return err
			}

			// Batch SQL transfers — related groups (both directions, exclude self-references).
			// Far endpoint is the other group: out-direction → related_group_id, in-direction → group_id.
			relGroupsOutFilter, relGroupsInFilter := "", ""
			relGroupsOutArgs := []any{winnerId, loserIds, winnerId}
			relGroupsInArgs := []any{winnerId, loserIds, winnerId}
			if scopedMerge {
				cond, arg := inSubtree("related_group_id")
				relGroupsOutFilter = " AND " + cond
				relGroupsOutArgs = append(relGroupsOutArgs, arg)
				cond, arg = inSubtree("group_id")
				relGroupsInFilter = " AND " + cond
				relGroupsInArgs = append(relGroupsInArgs, arg)
			}
			if err := altCtx.db.Exec("INSERT INTO group_related_groups (group_id, related_group_id) SELECT ?, related_group_id FROM group_related_groups WHERE group_id IN ? AND related_group_id != ?"+relGroupsOutFilter+" ON CONFLICT DO NOTHING", relGroupsOutArgs...).Error; err != nil {
				return err
			}
			if err := altCtx.db.Exec("INSERT INTO group_related_groups (group_id, related_group_id) SELECT group_id, ? FROM group_related_groups WHERE related_group_id IN ? AND group_id != ?"+relGroupsInFilter+" ON CONFLICT DO NOTHING", relGroupsInArgs...).Error; err != nil {
				return err
			}

			// Batch SQL transfers — related notes (far endpoint is a note; scope by note owner).
			relNotesFilter := ""
			relNotesArgs := []any{winnerId, loserIds}
			if scopedMerge {
				cond, arg := inSubtree("owner_id")
				relNotesFilter = " AND note_id IN (SELECT id FROM notes WHERE " + cond + ")"
				relNotesArgs = append(relNotesArgs, arg)
			}
			if err := altCtx.db.Exec("INSERT INTO groups_related_notes (group_id, note_id) SELECT ?, note_id FROM groups_related_notes WHERE group_id IN ?"+relNotesFilter+" ON CONFLICT DO NOTHING", relNotesArgs...).Error; err != nil {
				return err
			}

			// Batch SQL transfers — related resources (far endpoint is a resource; scope by resource owner).
			relResFilter := ""
			relResArgs := []any{winnerId, loserIds}
			if scopedMerge {
				cond, arg := inSubtree("owner_id")
				relResFilter = " AND resource_id IN (SELECT id FROM resources WHERE " + cond + ")"
				relResArgs = append(relResArgs, arg)
			}
			if err := altCtx.db.Exec("INSERT INTO groups_related_resources (group_id, resource_id) SELECT ?, resource_id FROM groups_related_resources WHERE group_id IN ?"+relResFilter+" ON CONFLICT DO NOTHING", relResArgs...).Error; err != nil {
				return err
			}

			// Batch SQL transfers — group_relations (both directions)
			// group_relations is a full entity with relation_type_id, name, description — transfer all columns.
			// Far endpoint: out-direction → to_group_id, in-direction → from_group_id.
			// Rows created by the merge are attributed to the operator running it
			// (created_by_user_id). The actor bind sits in the SELECT projection, so it
			// is the 2nd placeholder — before the WHERE binds. Nullable *uint → SQL NULL
			// when there is no actor; root under no-auth.
			mergeActor := altCtx.actingUserIDPtr()
			outFilter, inFilter := "", ""
			outArgs := []any{winnerId, mergeActor, loserIds, winnerId}
			inArgs := []any{winnerId, mergeActor, loserIds, winnerId}
			if scopedMerge {
				cond, arg := inSubtree("to_group_id")
				outFilter = " AND " + cond
				outArgs = append(outArgs, arg)
				cond, arg = inSubtree("from_group_id")
				inFilter = " AND " + cond
				inArgs = append(inArgs, arg)
			}
			if err := altCtx.db.Exec("INSERT INTO group_relations (from_group_id, created_by_user_id, to_group_id, relation_type_id, name, description, created_at, updated_at) SELECT ?, ?, to_group_id, relation_type_id, name, description, created_at, updated_at FROM group_relations WHERE from_group_id IN ? AND to_group_id != ?"+outFilter+" ON CONFLICT DO NOTHING", outArgs...).Error; err != nil {
				return err
			}
			if err := altCtx.db.Exec("INSERT INTO group_relations (from_group_id, to_group_id, created_by_user_id, relation_type_id, name, description, created_at, updated_at) SELECT from_group_id, ?, ?, relation_type_id, name, description, created_at, updated_at FROM group_relations WHERE to_group_id IN ? AND from_group_id != ?"+inFilter+" ON CONFLICT DO NOTHING", inArgs...).Error; err != nil {
				return err
			}

			// A winner below one of the losers ends up in an ownership cycle once
			// the losers' children move onto it, and the cycle is broken below by
			// detaching the winner. For a group-limited caller that would put the
			// winner, and everything just moved onto it, in nobody's subtree
			// (#104). The winner takes the place of the highest loser above it
			// instead: that loser's parent, read before any owner changes.
			var winnerHeir *uint
			if altCtx.isScopedPrincipal() {
				// A visited set, not a depth cap: a cap would stop below a higher
				// loser and pick a heir that the transfer below puts under the
				// winner, closing a new cycle. The walk ends at the scope root
				// (rows above it are filtered out) or at an owner it has seen.
				//
				// An ancestry that already loops (it reaches the winner again, or an
				// owner twice) cannot be repaired by choosing a heir: the heir can be
				// the winner itself, and the cycle break would then write
				// winner.owner_id = winner. Refuse it before anything is transferred.
				seen := map[uint]bool{}
				current := winner.OwnerId
				for current != nil {
					if *current == winnerId || seen[*current] {
						return fmt.Errorf("group %d has an ownership cycle in its ancestry; fix the ownership before merging", winnerId)
					}
					seen[*current] = true
					if loser, isLoser := lockedGroups[*current]; isLoser && *current != winnerId {
						winnerHeir = nil
						if loser.OwnerId != nil {
							parent := *loser.OwnerId
							winnerHeir = &parent
						}
					}
					var g models.Group
					if err := altCtx.db.Select("id", "owner_id").First(&g, *current).Error; err != nil {
						break // above the scope root, or gone
					}
					current = g.OwnerId
				}
			}

			if winnerHeir != nil && *winnerHeir == winnerId {
				return fmt.Errorf("group %d has an ownership cycle in its ancestry; fix the ownership before merging", winnerId)
			}

			// Batch SQL transfers — ownership updates
			if err := altCtx.db.Exec("UPDATE groups SET owner_id = ? WHERE owner_id IN ?", winnerId, loserIds).Error; err != nil {
				return err
			}
			if err := altCtx.db.Exec("UPDATE notes SET owner_id = ? WHERE owner_id IN ?", winnerId, loserIds).Error; err != nil {
				return err
			}
			if err := altCtx.db.Exec("UPDATE resources SET owner_id = ? WHERE owner_id IN ?", winnerId, loserIds).Error; err != nil {
				return err
			}

			// Re-read the winner — its owner_id may have changed if it was owned by a loser
			if err := altCtx.db.First(&winner, winnerId).Error; err != nil {
				return err
			}

			// Walk up the winner's ancestry chain to detect indirect ownership cycles
			// introduced by the batch ownership transfer above.
			visited := map[uint]bool{winnerId: true}
			current := winner.OwnerId
			for current != nil {
				if visited[*current] {
					if *current != winnerId {
						// A loop above the winner that does not pass through it
						// predates the merge (the merge only wrote owners that
						// point at the winner). It is not this merge's to repair,
						// and detaching *current would re-parent a group nobody
						// selected.
						break
					}
					// The merge closed a cycle through the winner. An unscoped
					// merge breaks it by detaching the winner; a scoped one moves
					// the winner to winnerHeir.
					if altCtx.isScopedPrincipal() {
						if winnerHeir == nil {
							return ErrScopedOwnerClear
						}
						if err := altCtx.db.Exec("UPDATE groups SET owner_id = ? WHERE id = ?", *winnerHeir, *current).Error; err != nil {
							return err
						}
					} else if err := altCtx.db.Exec("UPDATE groups SET owner_id = NULL WHERE id = ?", *current).Error; err != nil {
						return err
					}
					break
				}
				visited[*current] = true
				var g models.Group
				if err := altCtx.db.Select("id", "owner_id").First(&g, *current).Error; err != nil {
					break
				}
				current = g.OwnerId
			}

			backups := make(map[string]types.JSON)
			for _, loser := range losers {
				backupData, err := json.Marshal(loser)
				if err != nil {
					return err
				}
				backups[fmt.Sprintf("group_%v", loser.ID)] = backupData
			}

			// Merge all losers' meta into the winner in a single batched operation,
			// avoiding the previous N+1 (one UPDATE per loser). Winner keys always
			// win on conflict; among losers, the lowest-id loser wins, which is
			// deterministic and consistent across Postgres and SQLite.
			var err error
			switch altCtx.Config.DbType {
			case constants.DbTypePosgres:
				err = altCtx.db.Exec(`
				UPDATE groups SET meta = (
					SELECT coalesce(jsonb_object_agg(key, value), '{}'::jsonb)
					FROM (
						SELECT DISTINCT ON (key) key, value
						FROM (
							SELECT key, value, 1 AS priority, 0 AS ord
								FROM jsonb_each(coalesce(nullif(meta, 'null'::jsonb), '{}'::jsonb))
							UNION ALL
							SELECT key, value, 2 AS priority, g.id AS ord
								FROM groups g, jsonb_each(coalesce(nullif(g.meta, 'null'::jsonb), '{}'::jsonb))
								WHERE g.id IN ?
						) s
						ORDER BY key, priority ASC, ord ASC
					) t
				) WHERE id = ?`, loserIds, winnerId).Error
			case constants.DbTypeSqlite:
				// Aggregate loser meta in Go (lowest-id loser wins on conflict) and
				// apply with a single json_patch so the winner's keys take precedence.
				sortedLosers := make([]*models.Group, len(losers))
				copy(sortedLosers, losers)
				sort.Slice(sortedLosers, func(i, j int) bool { return sortedLosers[i].ID < sortedLosers[j].ID })

				mergedLosersMeta := make(map[string]any)
				for _, loser := range sortedLosers {
					var m map[string]any
					if uErr := json.Unmarshal(loser.Meta, &m); uErr == nil {
						for k, v := range m {
							if _, exists := mergedLosersMeta[k]; !exists {
								mergedLosersMeta[k] = v
							}
						}
					}
				}
				if len(mergedLosersMeta) > 0 {
					mergedMetaBytes, mErr := json.Marshal(mergedLosersMeta)
					if mErr != nil {
						return mErr
					}
					err = altCtx.db.Exec(`UPDATE groups SET meta = json_patch(?, coalesce(nullif(meta, 'null'), '{}')) WHERE id = ?`, string(mergedMetaBytes), winnerId).Error
				}
			default:
				err = errors.New("db doesn't support merging meta")
			}
			if err != nil {
				return err
			}

			for _, loser := range losers {
				// Moves rows only for an admin or system caller; any other caller
				// was refused above if a loser is someone's scope.
				if err := transferUserScopeReferences(altCtx.db, loser.ID, winner.ID); err != nil {
					return err
				}
				effect, err := altCtx.deleteGroupInTransaction(loser.ID)
				if err != nil {
					return err
				}
				deleteEffects = append(deleteEffects, effect)
			}

			// Save backups to winner's meta
			backupObj := make(map[string]any)
			backupObj["backups"] = backups
			backupsBytes, err := json.Marshal(&backupObj)
			if err != nil {
				return err
			}

			if ctx.Config.DbType == constants.DbTypePosgres {
				if err := altCtx.db.Exec("update groups set meta = COALESCE(nullif(meta, 'null'::jsonb), '{}'::jsonb) || ? where id = ?", backupsBytes, winner.ID).Error; err != nil {
					return err
				}
			} else if ctx.Config.DbType == constants.DbTypeSqlite {
				if err := altCtx.db.Exec("update groups set meta = json_patch(COALESCE(nullif(meta, 'null'), '{}'), ?) where id = ?", string(backupsBytes), winner.ID).Error; err != nil {
					return err
				}
			}

			// Validate the merged winner Meta (including backups under the shared
			// root-backups exemption) against the locked Category concrete subset.
			if winner.CategoryId != nil && *winner.CategoryId != 0 {
				if cat, ok := lockedWinnerCats[*winner.CategoryId]; ok {
					var mergedWinner struct{ Meta types.JSON }
					if err := altCtx.db.Model(&models.Group{}).Select("meta").Where("id = ?", winner.ID).Take(&mergedWinner).Error; err != nil {
						return err
					}
					if err := altCtx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, winner.ID, mergedWinner.Meta); err != nil {
						return err
					}
				}
			}

			// Clean up any self-referential group relations created during the merge.
			//
			// Scoped like every other raw-SQL statement in this closure, and for the
			// same reason: without the filter this is a database-wide DELETE issued on
			// behalf of a principal that may see one subtree. AddRelation refuses to
			// create a self-edge, so the rows actually reachable here are legacy or
			// imported ones, and one of those outside the subtree is not this caller's
			// to remove. Filtering either column is equivalent under the equality.
			selfEdgeFilter := ""
			selfEdgeArgs := []any{}
			if scopedMerge {
				cond, arg := inSubtree("from_group_id")
				selfEdgeFilter = " AND " + cond
				selfEdgeArgs = append(selfEdgeArgs, arg)
			}
			if err := altCtx.db.Exec(`DELETE FROM group_relations WHERE to_group_id = from_group_id`+selfEdgeFilter, selfEdgeArgs...).Error; err != nil {
				return err
			}

			// Step 6: Clear schema conflicts for the conforming winner and deleted losers.
			clearIDs := make([]uint, 0, 1+len(loserIds))
			clearIDs = append(clearIDs, winner.ID)
			clearIDs = append(clearIDs, loserIds...)
			if err := clearEntitySchemaConflictsTx(altCtx.db, models.SchemaEntityGroup, clearIDs); err != nil {
				return err
			}

			return nil
		})
		if !errors.Is(err, errConcreteLockDrift) {
			break
		}
	}
	if err != nil {
		return err
	}
	ctx.emitGroupDeleteEffects(deleteEffects)
	return nil
}

func (ctx *MahresourcesContext) GroupMetaKeys() ([]contracts.MetaKey, error) {
	return metaKeys(ctx, "groups")
}

func (ctx *MahresourcesContext) BulkAddTagsToGroups(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one group ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one tag is required")
	}

	uniqueEditedIds := deduplicateUints(query.EditedId)
	uniqueGroupIds := deduplicateUints(query.ID)

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Verify all group IDs exist
		var groupCount int64
		if err := tx.Model(&models.Group{}).Where("id IN ?", uniqueGroupIds).Count(&groupCount).Error; err != nil {
			return err
		}
		if int(groupCount) != len(uniqueGroupIds) {
			return fmt.Errorf("one or more groups not found")
		}

		var tagCount int64
		if err := tx.Model(&models.Tag{}).Where("id IN ?", uniqueEditedIds).Count(&tagCount).Error; err != nil {
			return err
		}
		if int(tagCount) != len(uniqueEditedIds) {
			return fmt.Errorf("one or more tags not found")
		}

		for _, tagID := range uniqueEditedIds {
			if err := tx.Exec(
				"INSERT INTO group_tags (group_id, tag_id) SELECT id, ? FROM groups WHERE id IN ? ON CONFLICT DO NOTHING",
				tagID, query.ID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return ctx.invalidateAfterTagAssociation(EntityTypeGroup, err)
}

func (ctx *MahresourcesContext) BulkRemoveTagsFromGroups(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one group ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one tag is required")
	}

	uniqueGroupIds := deduplicateUints(query.ID)
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// RBAC: verify all group IDs are visible (scope callback filters this Count).
		var groupCount int64
		if err := tx.Model(&models.Group{}).Where("id IN ?", uniqueGroupIds).Count(&groupCount).Error; err != nil {
			return err
		}
		if int(groupCount) != len(uniqueGroupIds) {
			return fmt.Errorf("one or more groups not found")
		}
		return tx.Exec(
			"DELETE FROM group_tags WHERE group_id IN ? AND tag_id IN ?",
			query.ID, query.EditedId,
		).Error
	})
	return ctx.invalidateAfterTagAssociation(EntityTypeGroup, err)
}

func (ctx *MahresourcesContext) BulkAddMetaToGroups(query *query_models.BulkEditMetaQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one group ID is required")
	}

	if strings.TrimSpace(query.Meta) == "" {
		return nil
	}

	if err := ValidateMeta(query.Meta); err != nil {
		return err
	}

	uniqueIDs := deduplicateUints(query.ID)
	sort.Slice(uniqueIDs, func(i, j int) bool { return uniqueIDs[i] < uniqueIDs[j] })

	const maxConcreteLockRetries = 3
	var err error
	for attempt := 0; attempt < maxConcreteLockRetries; attempt++ {
		err = ctx.db.Transaction(func(tx *gorm.DB) error {
			// Step 0: Discover target groups and their categories (respects scope).
			type groupCatRow struct {
				ID         uint
				Name       string
				CategoryId *uint
				Meta       types.JSON
			}
			var discovered []groupCatRow
			if err := tx.Model(&models.Group{}).Select("id", "category_id").Where("id IN ?", uniqueIDs).Order("id ASC").Find(&discovered).Error; err != nil {
				return err
			}
			if len(discovered) != len(uniqueIDs) {
				return fmt.Errorf("one or more groups not found")
			}
			discoveredCat := make(map[uint]*uint, len(discovered))
			catIDs := make([]uint, 0, len(discovered))
			for _, row := range discovered {
				discoveredCat[row.ID] = row.CategoryId
				if row.CategoryId != nil && *row.CategoryId != 0 {
					catIDs = append(catIDs, *row.CategoryId)
				}
			}

			// Step 2: Lock distinct Categories FOR SHARE ascending before locking Groups.
			lockedCats, err := lockCarriersForShareTx(tx, models.TemplateCarrierCategory, catIDs)
			if err != nil {
				return err
			}

			// Step 5: Lock target Groups FOR UPDATE ascending on Postgres and verify no carrier drift.
			q := tx.Model(&models.Group{}).Select("id", "category_id").Where("id IN ?", uniqueIDs).Order("id ASC")
			if tx.Dialector.Name() == "postgres" {
				q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
			}
			var locked []groupCatRow
			if err := q.Find(&locked).Error; err != nil {
				return err
			}
			if len(locked) != len(uniqueIDs) {
				return fmt.Errorf("one or more groups not found")
			}
			for _, row := range locked {
				if !sameOptionalUint(row.CategoryId, discoveredCat[row.ID]) {
					return errConcreteLockDrift
				}
			}

			isPG := ctx.Config.DbType == constants.DbTypePosgres
			mergeSQL, extra := metaMergeExpr(isPG, "meta", nullValuedMetaKeys(query.Meta))
			args := append([]any{query.Meta}, extra...)
			if err := tx.Model(&models.Group{}).Where("id IN ?", uniqueIDs).Update("Meta", gorm.Expr(mergeSQL, args...)).Error; err != nil {
				return err
			}

			// Post-UPDATE read-back validation against locked concrete schemas.
			if len(lockedCats) > 0 {
				var updated []groupCatRow
				if err := tx.Model(&models.Group{}).Select("id", "name", "category_id", "meta").Where("id IN ?", uniqueIDs).Order("id ASC").Find(&updated).Error; err != nil {
					return err
				}
				var entityViolations []schemaconcrete.EntityViolation
				for _, row := range updated {
					if row.CategoryId == nil || *row.CategoryId == 0 {
						continue
					}
					cat, ok := lockedCats[*row.CategoryId]
					if !ok {
						continue
					}
					if vErr := ctx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, row.ID, row.Meta); vErr != nil {
						var ve *schemaconcrete.ViolationError
						if errors.As(vErr, &ve) {
							entityViolations = append(entityViolations, schemaconcrete.EntityViolation{
								EntityType: models.SchemaEntityGroup,
								EntityID:   row.ID,
								EntityName: row.Name,
								Violations: ve.Violations,
							})
							continue
						}
						return vErr
					}
				}
				if len(entityViolations) > 0 {
					return &schemaconcrete.ViolationError{
						EntityType:       models.SchemaEntityGroup,
						EntityViolations: entityViolations,
					}
				}
			}

			// Step 6: Clear schema conflicts for all updated groups.
			return clearEntitySchemaConflictsTx(tx, models.SchemaEntityGroup, uniqueIDs)
		})
		if !errors.Is(err, errConcreteLockDrift) {
			break
		}
	}
	return err
}

func (ctx *MahresourcesContext) BulkDeleteGroups(query *query_models.BulkQuery) error {
	groupIDs := deduplicateUints(query.ID)
	sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })
	// Hooks first, outside the transaction and its advisory locks (see
	// MergeGroups and DeleteGroup).
	for _, id := range groupIDs {
		if err := ctx.prepareGroupDelete(id); err != nil {
			return err
		}
	}
	var deleteEffects []groupDeleteEffect
	err := ctx.WithTransaction(func(altCtx *MahresourcesContext) error {
		if err := altCtx.lockUserManagementMutation(altCtx.db); err != nil {
			return err
		}
		// As in DeleteGroup: the tree lock, then every target judged against
		// the current subtree.
		if err := altCtx.lockGroupTreeMutation(altCtx.db); err != nil {
			return err
		}
		rescoped, err := altCtx.rescopeTx(altCtx.db)
		if err != nil {
			return err
		}
		altCtx.db = rescoped
		for _, id := range groupIDs {
			effect, err := altCtx.deleteGroupInTransaction(id)
			if err != nil {
				return err
			}
			deleteEffects = append(deleteEffects, effect)
		}
		if err := clearEntitySchemaConflictsTx(altCtx.db, models.SchemaEntityGroup, groupIDs); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	ctx.emitGroupDeleteEffects(deleteEffects)
	return nil
}

func (ctx *MahresourcesContext) FindParentsOfGroup(id uint) ([]models.Group, error) {
	var results []models.Group
	var ids []uint

	findIdErr := ctx.db.Raw(`
		WITH RECURSIVE cte AS (
			SELECT id, owner_id, 1 AS level FROM groups WHERE id = ?
			UNION ALL
			SELECT g.id, g.owner_id, cte.level + 1 AS level FROM groups g
			INNER JOIN cte ON cte.owner_id = g.id
			WHERE cte.level < 20
		)
		SELECT id
		FROM cte
		ORDER BY level;
	`, id).Scan(&ids).Error

	if findIdErr != nil {
		return nil, findIdErr
	}

	if len(ids) == 0 {
		return results, nil
	}

	findIdErr = ctx.db.Find(&results, ids).Error

	if findIdErr != nil {
		return nil, findIdErr
	}

	sort.Slice(results, func(i, j int) bool {
		return slices.Index(ids, results[i].ID) > slices.Index(ids, results[j].ID)
	})

	return results, nil
}

func (ctx *MahresourcesContext) DuplicateGroup(id uint) (*models.Group, error) {
	var result *models.Group
	var original models.Group

	if err := ctx.db.Preload(clause.Associations).First(&original, id).Error; err != nil {
		return nil, err
	}

	// A scoped read presents a hidden owner as null (scope_group_projection.go),
	// and the copy is written back, so take the stored owner. A raw read skips
	// the query callbacks.
	if scopeFromContext(ctx.db.Statement.Context) != nil {
		var stored sql.NullInt64
		if err := ctx.db.Raw("SELECT owner_id FROM groups WHERE id = ?", id).Row().Scan(&stored); err != nil {
			return nil, err
		}
		original.OwnerId = nil
		if stored.Valid {
			owner := uint(stored.Int64)
			original.OwnerId = &owner
		}
	}

	// Copy slices to avoid shared references with the original
	relatedResources := make([]*models.Resource, len(original.RelatedResources))
	copy(relatedResources, original.RelatedResources)

	relatedNotes := make([]*models.Note, len(original.RelatedNotes))
	copy(relatedNotes, original.RelatedNotes)

	relatedGroups := make([]*models.Group, len(original.RelatedGroups))
	copy(relatedGroups, original.RelatedGroups)

	tags := make([]*models.Tag, len(original.Tags))
	copy(tags, original.Tags)

	result = &models.Group{
		Name:             original.Name,
		Description:      original.Description,
		URL:              original.URL,
		Meta:             original.Meta,
		OwnerId:          original.OwnerId,
		RelatedResources: relatedResources,
		RelatedNotes:     relatedNotes,
		RelatedGroups:    relatedGroups,
		Tags:             tags,
		CategoryId:       original.CategoryId,
	}

	// Omit the association targets: Save would otherwise upsert every preloaded
	// tag, note, resource and group, recreating one deleted since the preload
	// as a blank stub on Postgres (#124). Only the join rows are written.
	// Lock Category FOR SHARE (Step 2) and validate Meta before creating the clone.
	if err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if result.CategoryId != nil && *result.CategoryId != 0 {
			lockedCats, err := lockCarriersForShareTx(tx, models.TemplateCarrierCategory, []uint{*result.CategoryId})
			if err != nil {
				return err
			}
			cat, exists := lockedCats[*result.CategoryId]
			if !exists {
				return errors.New("category not found")
			}
			if err := ctx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierCategory, models.SchemaEntityGroup, 0, result.Meta); err != nil {
				return err
			}
		}
		return tx.Omit("Tags.*", "RelatedNotes.*", "RelatedResources.*", "RelatedGroups.*").Create(result).Error
	}); err != nil {
		return nil, err
	}

	// For a group-limited principal, only copy relations whose far endpoint is
	// inside the subtree, so cloning an in-scope group (which an admin may have
	// linked to an external group) does not mint new relations referencing groups
	// outside the caller's scope. inSubtree is true-for-all when unscoped.
	subtreeIDs, scopedClone, denyClone := ctx.subtreeScopeIDs()
	allowed := make(map[uint]struct{}, len(subtreeIDs))
	for _, gid := range subtreeIDs {
		allowed[gid] = struct{}{}
	}
	inSubtree := func(gid *uint) bool {
		if !scopedClone {
			return true
		}
		if denyClone || gid == nil {
			return false
		}
		_, ok := allowed[*gid]
		return ok
	}

	// Copy outgoing relationships (original is FromGroup)
	for _, rel := range original.Relationships {
		if !inSubtree(rel.ToGroupId) {
			continue
		}
		newRel := models.GroupRelation{
			FromGroupId:    &result.ID,
			ToGroupId:      rel.ToGroupId,
			RelationTypeId: rel.RelationTypeId,
			Name:           rel.Name,
			Description:    rel.Description,
		}
		// Ignore conflicts (unique index on from_group_id, to_group_id, relation_type_id)
		ctx.db.Create(&newRel)
	}

	// Copy incoming relationships (original is ToGroup)
	for _, rel := range original.BackRelations {
		if !inSubtree(rel.FromGroupId) {
			continue
		}
		newRel := models.GroupRelation{
			FromGroupId:    rel.FromGroupId,
			ToGroupId:      &result.ID,
			RelationTypeId: rel.RelationTypeId,
			Name:           rel.Name,
			Description:    rel.Description,
		}
		ctx.db.Create(&newRel)
	}

	return result, nil
}
