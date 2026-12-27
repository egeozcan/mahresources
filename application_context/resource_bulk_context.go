package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/mrql"
	"mahresources/schemaconcrete"
	"path"
	"sort"
	"strings"

	"github.com/spf13/afero"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// deleteResourceAfterBackup is a test seam for the gap between filesystem
// backup and the transaction that locks/revalidates the Resource. Production
// leaves it nil.
var deleteResourceAfterBackup func()

// deleteResourceBeforeCommit is a test seam for the end of the delete's
// transaction, where its row is gone but not yet committed. Production leaves
// it nil.
var deleteResourceBeforeCommit func()

func (ctx *MahresourcesContext) DeleteResource(resourceId uint) error {
	_, hookErr := ctx.RunBeforePluginHooks("before_resource_delete", map[string]any{"id": float64(resourceId)})
	if hookErr != nil {
		return hookErr
	}

	var resource models.Resource
	if err := ctx.db.Select(resourceDeleteColumns).First(&resource, resourceId).Error; err != nil {
		return err
	}

	fs, backupPath, err := ctx.backupResourceForDeletion(&resource)
	if err != nil {
		return err
	}
	if deleteResourceAfterBackup != nil {
		deleteResourceAfterBackup()
	}

	// Wrap all DB writes in a single transaction to avoid multiple short write locks
	// that cause SQLite "database is locked" errors under concurrent access.
	//
	// Series metadata writers lock Series before Resource. Deletion must join the
	// same order or an edit can hold Series while waiting for Resource as delete
	// holds Resource while waiting to auto-delete Series. The membership snapshot
	// was read before this transaction; if it changed while we waited for its old
	// Series lock, roll back and retry from the freshly locked Resource snapshot.
	for attempt := 0; attempt < 5; attempt++ {
		err = ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
			// A delete removes the resource from wherever it is now, so it is
			// judged against the current subtree rather than the request's
			// allow-list snapshot: the locked read below then refuses a
			// resource that has left it. The account is re-read for every
			// principal (see rescopeTx).
			rescoped, rescopeErr := txCtx.rescopeTx(txCtx.db)
			if rescopeErr != nil {
				return rescopeErr
			}
			txCtx.db = rescoped
			if resource.SeriesID != nil {
				if lockErr := lockSeriesIDsForWrite(txCtx.db, *resource.SeriesID); lockErr != nil {
					if !errors.Is(lockErr, gorm.ErrRecordNotFound) {
						return lockErr
					}
					// Explicit removal can detach the Resource and delete its old
					// Series while this deletion waits. Refresh to distinguish that
					// drift from a genuinely corrupt missing Series reference.
					var current models.Resource
					if readErr := txCtx.db.Select(resourceDeleteColumns).First(&current, resourceId).Error; readErr != nil {
						return readErr
					}
					if sameOptionalUint(resource.SeriesID, current.SeriesID) {
						return lockErr
					}
					contentChanged := !sameResourceContent(&resource, &current)
					resource = current
					if contentChanged {
						return errResourceContentChanged
					}
					return errResourceSeriesChanged
				}
			}
			var lockedResource models.Resource
			if err := txCtx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Select(resourceDeleteColumns).First(&lockedResource, resourceId).Error; err != nil {
				return err
			}
			sameSeries := sameOptionalUint(resource.SeriesID, lockedResource.SeriesID)
			contentChanged := !sameResourceContent(&resource, &lockedResource)
			resource = lockedResource
			if contentChanged {
				return errResourceContentChanged
			}
			if !sameSeries {
				return errResourceSeriesChanged
			}

			// Stage the id, clear the version reference, delete the children in bounded
			// chunks and then the row, walk the affected Reduction Clusters, scrub the
			// note blocks (BH-020), and only then drop the staged id.
			op := newDeleteOp()
			if err := txCtx.deleteResourcesDBOnly([]models.Resource{resource}, op, false, true); err != nil {
				return err
			}
			if err := finishResourceDeletion(txCtx.db, op); err != nil {
				return err
			}
			if deleteResourceBeforeCommit != nil {
				deleteResourceBeforeCommit()
			}
			return nil
		})
		if errors.Is(err, errResourceContentChanged) {
			if backupPath != "" {
				_ = ctx.fs.Remove(backupPath)
			}
			newFS, newBackupPath, backupErr := ctx.backupResourceForDeletion(&resource)
			if backupErr != nil {
				err = backupErr
				break
			}
			fs, backupPath = newFS, newBackupPath
			// Keep the sentinel until a later transaction actually commits. If
			// all bounded attempts observe drift, nil here would falsely report a
			// deletion that never happened.
			err = errResourceContentChanged
			continue
		}
		if !errors.Is(err, errResourceSeriesChanged) {
			break
		}
	}
	if errors.Is(err, errResourceSeriesChanged) || errors.Is(err, errResourceContentChanged) {
		if backupPath != "" {
			_ = ctx.fs.Remove(backupPath)
		}
		err = fmt.Errorf("resource kept changing during deletion: %w", err)
	}

	if err != nil {
		return err
	}

	// File operations after successful commit (no DB lock held). Whether the
	// file is still needed is counted then, not inside the transaction: see
	// removeIfUnreferenced.
	ctx.removeIfUnreferenced(resource.Hash, resource.StorageLocation, resource.GetCleanLocation(), func() {
		_ = fs.Remove(resource.GetCleanLocation())
	})

	ctx.RunAfterPluginHooks("after_resource_delete", map[string]any{"id": float64(resourceId), "name": resource.Name, "resource_category_id": float64(resource.ResourceCategoryId), "owner_id": hookID(resource.OwnerId)})

	ctx.InvalidateSearchCacheByType(EntityTypeResource)
	return nil
}

func sameResourceContent(a, b *models.Resource) bool {
	if a.Hash != b.Hash || a.GetCleanLocation() != b.GetCleanLocation() {
		return false
	}
	if a.StorageLocation == nil || b.StorageLocation == nil {
		return a.StorageLocation == nil && b.StorageLocation == nil
	}
	return *a.StorageLocation == *b.StorageLocation
}

func (ctx *MahresourcesContext) backupResourceForDeletion(resource *models.Resource) (afero.Fs, string, error) {
	fs, err := ctx.GetFsForStorageLocation(resource.StorageLocation)
	if err != nil {
		return nil, "", err
	}

	subFolder := "deleted"
	if resource.StorageLocation != nil && *resource.StorageLocation != "" {
		subFolder = *resource.StorageLocation
	}
	folder := fmt.Sprintf("/deleted/%v/", subFolder)
	if err := ctx.fs.MkdirAll(folder, 0777); err != nil {
		return nil, "", err
	}

	ownerID := "nil"
	if resource.OwnerId != nil {
		ownerID = fmt.Sprintf("%v", *resource.OwnerId)
	}
	backupPath := path.Join(folder, fmt.Sprintf("%v__%v__%v___%v",
		resource.Hash, resource.ID, ownerID,
		strings.ReplaceAll(path.Clean(path.Base(resource.GetCleanLocation())), "\\", "_")))

	file, openErr := fs.Open(resource.GetCleanLocation())
	if openErr != nil {
		return fs, backupPath, nil
	}
	defer file.Close()

	backup, err := ctx.fs.Create(backupPath)
	if err != nil {
		return nil, "", err
	}
	if _, err := io.Copy(backup, file); err != nil {
		_ = backup.Close()
		_ = ctx.fs.Remove(backupPath)
		return nil, "", err
	}
	if err := backup.Close(); err != nil {
		_ = ctx.fs.Remove(backupPath)
		return nil, "", err
	}
	return fs, backupPath, nil
}

func (ctx *MahresourcesContext) ResourceMetaKeys() ([]contracts.MetaKey, error) {
	return metaKeys(ctx, "resources")
}

func (ctx *MahresourcesContext) BulkRemoveTagsFromResources(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one resource ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one tag is required")
	}

	uniqueResourceIds := deduplicateUints(query.ID)
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// RBAC: verify target resources are visible (scope callback filters this Count).
		var resourceCount int64
		if err := tx.Model(&models.Resource{}).Where("id IN ?", uniqueResourceIds).Count(&resourceCount).Error; err != nil {
			return err
		}
		if int(resourceCount) != len(uniqueResourceIds) {
			return fmt.Errorf("one or more resources not found")
		}
		return tx.Exec(
			"DELETE FROM resource_tags WHERE resource_id IN ? AND tag_id IN ?",
			query.ID, query.EditedId,
		).Error
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionUpdate, "resource", nil, "", "Bulk removed tags from resources", map[string]interface{}{
			"resourceIds": query.ID,
			"tagIds":      query.EditedId,
		})
	}

	return ctx.invalidateAfterTagAssociation(EntityTypeResource, err)
}

func (ctx *MahresourcesContext) BulkReplaceTagsFromResources(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one resource ID is required")
	}

	uniqueEditedIds := deduplicateUints(query.EditedId)
	uniqueResourceIds := deduplicateUints(query.ID)

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// RBAC: verify all resource IDs are visible (scope callback filters this
		// Count) so a group-limited principal cannot replace tags on out-of-subtree
		// resources via the raw DELETE/INSERT below.
		var resourceCount int64
		if err := tx.Model(&models.Resource{}).Where("id IN ?", uniqueResourceIds).Count(&resourceCount).Error; err != nil {
			return err
		}
		if int(resourceCount) != len(uniqueResourceIds) {
			return fmt.Errorf("one or more resources not found")
		}

		// Validate all tags exist
		if len(uniqueEditedIds) > 0 {
			var tagCount int64
			if err := tx.Model(&models.Tag{}).Where("id IN ?", uniqueEditedIds).Count(&tagCount).Error; err != nil {
				return err
			}
			if int(tagCount) != len(uniqueEditedIds) {
				return fmt.Errorf("one or more tags not found")
			}
		}

		// Remove all existing tags for these resources
		if err := tx.Exec("DELETE FROM resource_tags WHERE resource_id IN ?", query.ID).Error; err != nil {
			return err
		}

		// Add the new tags
		for _, tagID := range uniqueEditedIds {
			if err := tx.Exec(
				"INSERT INTO resource_tags (resource_id, tag_id) SELECT id, ? FROM resources WHERE id IN ? ON CONFLICT DO NOTHING",
				tagID, query.ID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionUpdate, "resource", nil, "", "Bulk replaced tags on resources", map[string]interface{}{
			"resourceIds": query.ID,
			"tagIds":      query.EditedId,
		})
	}

	return ctx.invalidateAfterTagAssociation(EntityTypeResource, err)
}

func (ctx *MahresourcesContext) BulkAddMetaToResources(query *query_models.BulkEditMetaQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one resource ID is required")
	}

	if strings.TrimSpace(query.Meta) == "" {
		return nil
	}

	if err := ValidateMeta(query.Meta); err != nil {
		return err
	}

	uniqueIDs := deduplicateUints(query.ID)
	sort.Slice(uniqueIDs, func(i, j int) bool { return uniqueIDs[i] < uniqueIDs[j] })

	var metaExpr, ownMetaExpr clause.Expr
	if ctx.Config.DbType == constants.DbTypePosgres {
		metaExpr = gorm.Expr("COALESCE(NULLIF(meta,'null'::jsonb),'{}'::jsonb) || ?", query.Meta)
		ownMetaExpr = gorm.Expr("COALESCE(NULLIF(own_meta,'null'::jsonb),'{}'::jsonb) || ?", query.Meta)
	} else {
		metaExpr = gorm.Expr("json_patch(COALESCE(NULLIF(meta,'null'),'{}'), ?)", query.Meta)
		ownMetaExpr = gorm.Expr("json_patch(COALESCE(NULLIF(own_meta,'null'),'{}'), ?)", query.Meta)
	}

	// Universal lock order: Carrier FOR SHARE (Step 2) -> Series FOR UPDATE (Step 4)
	// -> Resources FOR UPDATE (Step 5) -> SchemaConflict (Step 6).
	err := ctx.withResourceSeriesRetry("bulk add meta", func(txCtx *MahresourcesContext) error {
		tx := txCtx.db
		type resDiscRow struct {
			ID                 uint
			Name               string
			ResourceCategoryId uint
			SeriesID           *uint
			Meta               types.JSON
		}
		var discovered []resDiscRow
		for _, chunk := range chunkUints(uniqueIDs, resourceSeriesLockChunkSize) {
			var rows []resDiscRow
			if err := tx.Model(&models.Resource{}).Select("id", "resource_category_id", "series_id").Where("id IN ?", chunk).Order("id ASC").Find(&rows).Error; err != nil {
				return err
			}
			discovered = append(discovered, rows...)
		}
		if len(discovered) != len(uniqueIDs) {
			return fmt.Errorf("one or more resources not found")
		}
		discByID := make(map[uint]resDiscRow, len(discovered))
		catIDs := make([]uint, 0, len(discovered))
		seriesIDs := make([]uint, 0, len(discovered))
		for _, r := range discovered {
			discByID[r.ID] = r
			if r.ResourceCategoryId != 0 {
				catIDs = append(catIDs, r.ResourceCategoryId)
			}
			if r.SeriesID != nil && *r.SeriesID != 0 {
				seriesIDs = append(seriesIDs, *r.SeriesID)
			}
		}

		// Step 2: Lock ResourceCategories FOR SHARE ascending.
		lockedCats, err := lockCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, catIDs)
		if err != nil {
			return err
		}

		// Step 4: Lock Series FOR UPDATE ascending.
		seriesIDs = deduplicateUints(seriesIDs)
		sort.Slice(seriesIDs, func(i, j int) bool { return seriesIDs[i] < seriesIDs[j] })
		for _, chunk := range chunkUints(seriesIDs, resourceSeriesLockChunkSize) {
			if err := lockSeriesIDsForWrite(tx, chunk...); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errResourceSeriesChanged
				}
				return err
			}
		}

		// Step 5: Lock target Resources FOR UPDATE ascending on Postgres and check drift.
		var lockedCount int
		for _, chunk := range chunkUints(uniqueIDs, resourceSeriesLockChunkSize) {
			q := tx.Model(&models.Resource{}).Select("id", "resource_category_id", "series_id").Where("id IN ?", chunk).Order("id ASC")
			if tx.Dialector.Name() == "postgres" {
				q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
			}
			var rows []resDiscRow
			if err := q.Find(&rows).Error; err != nil {
				return err
			}
			lockedCount += len(rows)
			for _, r := range rows {
				orig := discByID[r.ID]
				if r.ResourceCategoryId != orig.ResourceCategoryId || !sameOptionalUint(r.SeriesID, orig.SeriesID) {
					return errResourceSeriesChanged
				}
			}
		}
		if lockedCount != len(uniqueIDs) {
			return fmt.Errorf("one or more resources not found")
		}

		for _, chunk := range chunkUints(uniqueIDs, massEditChunkSize) {
			if err := tx.
				Model(&models.Resource{}).
				Where("id IN ?", chunk).
				Updates(map[string]interface{}{
					"Meta":    metaExpr,
					"OwnMeta": ownMetaExpr,
				}).Error; err != nil {
				return err
			}
		}

		// For resources in a series, json_patch (SQLite) / jsonb || (Postgres)
		// removes null-valued keys from OwnMeta instead of storing them. We need
		// explicit null entries in OwnMeta so that mergeMeta knows to suppress
		// series-inherited keys.
		nullKeys := nullValuedMetaKeys(query.Meta)
		if len(nullKeys) > 0 {
			for _, chunk := range chunkUints(uniqueIDs, massEditChunkSize) {
				if err := applySeriesNullOverrides(txCtx, chunk, nullKeys); err != nil {
					return err
				}
			}
		}

		// Post-UPDATE read-back validation against locked concrete schemas.
		if len(lockedCats) > 0 {
			var entityViolations []schemaconcrete.EntityViolation
			for _, chunk := range chunkUints(uniqueIDs, massEditChunkSize) {
				var updated []resDiscRow
				if err := tx.Model(&models.Resource{}).Select("id", "name", "resource_category_id", "meta").Where("id IN ?", chunk).Order("id ASC").Find(&updated).Error; err != nil {
					return err
				}
				for _, row := range updated {
					if row.ResourceCategoryId == 0 {
						continue
					}
					cat, ok := lockedCats[row.ResourceCategoryId]
					if !ok {
						continue
					}
					if vErr := txCtx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, row.ID, row.Meta); vErr != nil {
						var ve *schemaconcrete.ViolationError
						if errors.As(vErr, &ve) {
							entityViolations = append(entityViolations, schemaconcrete.EntityViolation{
								EntityType: models.SchemaEntityResource,
								EntityID:   row.ID,
								EntityName: row.Name,
								Violations: ve.Violations,
							})
							continue
						}
						return vErr
					}
				}
			}
			if len(entityViolations) > 0 {
				return &schemaconcrete.ViolationError{
					EntityType:       models.SchemaEntityResource,
					EntityViolations: entityViolations,
				}
			}
		}

		// Step 6: Clear schema conflicts for all conforming updated resources.
		return clearEntitySchemaConflictsTx(tx, models.SchemaEntityResource, uniqueIDs)
	})

	if err != nil {
		return err
	}

	ctx.Logger().Info(models.LogActionUpdate, "resource", nil, "", "Bulk added meta to resources", map[string]interface{}{
		"resourceIds": query.ID,
	})

	return nil
}

func (ctx *MahresourcesContext) BulkAddTagsToResources(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one resource ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one tag is required")
	}

	uniqueEditedIds := deduplicateUints(query.EditedId)
	uniqueResourceIds := deduplicateUints(query.ID)

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Verify all resource IDs exist
		var resourceCount int64
		if err := tx.Model(&models.Resource{}).Where("id IN ?", uniqueResourceIds).Count(&resourceCount).Error; err != nil {
			return err
		}
		if int(resourceCount) != len(uniqueResourceIds) {
			return fmt.Errorf("one or more resources not found")
		}

		// Validate all tags exist (single query, no preloads)
		var tagCount int64
		if err := tx.Model(&models.Tag{}).Where("id IN ?", uniqueEditedIds).Count(&tagCount).Error; err != nil {
			return err
		}
		if int(tagCount) != len(uniqueEditedIds) {
			return fmt.Errorf("one or more tags not found")
		}

		// Batch insert: one INSERT per tag, skip conflicts
		for _, tagID := range uniqueEditedIds {
			if err := tx.Exec(
				"INSERT INTO resource_tags (resource_id, tag_id) SELECT id, ? FROM resources WHERE id IN ? ON CONFLICT DO NOTHING",
				tagID, query.ID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionUpdate, "resource", nil, "", "Bulk added tags to resources", map[string]interface{}{
			"resourceIds": query.ID,
			"tagIds":      uniqueEditedIds,
		})
	}

	return ctx.invalidateAfterTagAssociation(EntityTypeResource, err)
}

func (ctx *MahresourcesContext) BulkAddGroupsToResources(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one resource ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one group ID is required")
	}

	uniqueEditedIds := deduplicateUints(query.EditedId)
	uniqueResourceIds := deduplicateUints(query.ID)

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// RBAC: verify target resources are visible (scope callback filters this Count).
		var resourceCount int64
		if err := tx.Model(&models.Resource{}).Where("id IN ?", uniqueResourceIds).Count(&resourceCount).Error; err != nil {
			return err
		}
		if int(resourceCount) != len(uniqueResourceIds) {
			return fmt.Errorf("one or more resources not found")
		}

		var groupCount int64
		if err := tx.Model(&models.Group{}).Where("id IN ?", uniqueEditedIds).Count(&groupCount).Error; err != nil {
			return err
		}
		if int(groupCount) != len(uniqueEditedIds) {
			return fmt.Errorf("one or more groups not found")
		}

		for _, groupID := range uniqueEditedIds {
			if err := tx.Exec(
				"INSERT INTO groups_related_resources (resource_id, group_id) SELECT id, ? FROM resources WHERE id IN ? ON CONFLICT DO NOTHING",
				groupID, query.ID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})

	if err == nil {
		ctx.Logger().Info(models.LogActionUpdate, "resource", nil, "", "Bulk added groups to resources", map[string]interface{}{
			"resourceIds": query.ID,
			"groupIds":    query.EditedId,
		})
	}

	return err
}

// metaBackupsKey is the meta key holding snapshots of merged-away losers. Every
// site that reads, writes or strips it derives the name from here, including the
// engine-specific SQL, which would otherwise carry two more spellings that could
// stop stripping without failing.
const metaBackupsKey = "backups"

// metaWithoutBackups returns meta with the backups key removed. Unparseable or
// empty meta is returned untouched: this is a hygiene step on a bookkeeping blob,
// never a reason to fail a merge.
func metaWithoutBackups(meta types.JSON) types.JSON {
	if len(meta) == 0 {
		return meta
	}
	var decoded map[string]any
	if err := json.Unmarshal(meta, &decoded); err != nil || decoded == nil {
		return meta
	}
	if _, ok := decoded[metaBackupsKey]; !ok {
		return meta
	}
	delete(decoded, metaBackupsKey)
	stripped, err := json.Marshal(decoded)
	if err != nil {
		return meta
	}
	return stripped
}

// prepareResourceDelete runs the before-delete hook, giving a plugin its veto.
// Bulk and merge run every veto before opening their transaction: plugin writes
// use a separately bound handle, so calling one after participant locks would
// invert locks on PostgreSQL and stale a read transaction on SQLite. No
// destructive work starts until every veto has accepted the batch.
func (ctx *MahresourcesContext) prepareResourceDelete(resourceID uint) error {
	_, err := ctx.RunBeforePluginHooks("before_resource_delete", map[string]any{"id": float64(resourceID)})
	return err
}

// resourceSeriesLockChunkSize keeps request-controlled IN lists below both
// database engines' placeholder ceilings. It is a var so tests can force
// multiple chunks with a small fixture.
var resourceSeriesLockChunkSize = 500

// lockResourcesAfterSeries discovers every target's current membership, locks
// the complete Series set in ascending order, then locks the Resource rows in
// ascending order. A membership change while waiting invalidates the discovery;
// callers must roll back and retry rather than acquire a newly discovered Series
// after any Resource lock.
func lockResourcesAfterSeries(tx *gorm.DB, ids []uint) (map[uint]*models.Resource, error) {
	return lockResourcesAfterSeriesWith(tx, ids, nil)
}

// requireAllPresent is gorm.ErrRecordNotFound unless every wanted id that is not
// optional was found. The count test is the fast path every caller used before.
func requireAllPresent(wanted []uint, optional map[uint]bool, found int, each func(yield func(uint))) error {
	if found == len(wanted) {
		return nil
	}
	present := make(map[uint]bool, found)
	each(func(id uint) { present[id] = true })
	for _, id := range wanted {
		if !present[id] && !optional[id] {
			return gorm.ErrRecordNotFound
		}
	}
	return nil
}

// lockResourcesAfterSeriesWith is lockResourcesAfterSeries for a caller that also
// wants some rows held if they exist: an id in optional that is gone is skipped
// rather than failing the lock, and every id in ids must still be there.
func lockResourcesAfterSeriesWith(tx *gorm.DB, ids, optional []uint) (map[uint]*models.Resource, error) {
	isOptional := make(map[uint]bool, len(optional))
	for _, id := range optional {
		isOptional[id] = true
	}
	ordered := deduplicateUints(append(append([]uint(nil), ids...), optional...))
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	if len(ordered) == 0 {
		return map[uint]*models.Resource{}, nil
	}

	var observed []models.Resource
	for _, chunk := range chunkUints(ordered, resourceSeriesLockChunkSize) {
		var rows []models.Resource
		if err := tx.Select("id", "series_id").Where("id IN ?", chunk).Order("id ASC").Find(&rows).Error; err != nil {
			return nil, err
		}
		observed = append(observed, rows...)
	}
	if err := requireAllPresent(ordered, isOptional, len(observed), func(yield func(uint)) {
		for i := range observed {
			yield(observed[i].ID)
		}
	}); err != nil {
		return nil, err
	}
	seriesIDs := make([]uint, 0, len(observed))
	for i := range observed {
		if observed[i].SeriesID != nil {
			seriesIDs = append(seriesIDs, *observed[i].SeriesID)
		}
	}
	seriesIDs = deduplicateUints(seriesIDs)
	sort.Slice(seriesIDs, func(i, j int) bool { return seriesIDs[i] < seriesIDs[j] })
	for _, chunk := range chunkUints(seriesIDs, resourceSeriesLockChunkSize) {
		if err := lockSeriesIDsForWrite(tx, chunk...); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errResourceSeriesChanged
			}
			return nil, err
		}
	}

	var locked []models.Resource
	for _, chunk := range chunkUints(ordered, resourceSeriesLockChunkSize) {
		resourceQuery := tx
		if tx.Dialector.Name() == "postgres" {
			resourceQuery = resourceQuery.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var rows []models.Resource
		if err := resourceQuery.Select(lockResourceColumns).Where("id IN ?", chunk).Order("id ASC").Find(&rows).Error; err != nil {
			return nil, err
		}
		locked = append(locked, rows...)
	}
	if err := requireAllPresent(ordered, isOptional, len(locked), func(yield func(uint)) {
		for i := range locked {
			yield(locked[i].ID)
		}
	}); err != nil {
		return nil, err
	}

	if err := fillLockedNames(tx, locked); err != nil {
		return nil, err
	}

	observedByID := make(map[uint]*uint, len(observed))
	for i := range observed {
		observedByID[observed[i].ID] = observed[i].SeriesID
	}
	result := make(map[uint]*models.Resource, len(locked))
	for i := range locked {
		if !sameOptionalUint(observedByID[locked[i].ID], locked[i].SeriesID) {
			return nil, errResourceSeriesChanged
		}
		result[locked[i].ID] = &locked[i]
	}
	return result, nil
}

func (ctx *MahresourcesContext) BulkDeleteResources(query *query_models.BulkQuery) error {
	if len(query.ID) > MaxBulkDeleteResources {
		return fmt.Errorf("%w: %d resources named, at most %d", ErrTooManyResources, len(query.ID), MaxBulkDeleteResources)
	}
	ids := deduplicateUints(query.ID)

	// Plugin hooks execute through their bound context, not this transaction's
	// handle. Run every veto before taking the read snapshot/row locks so a hook
	// write cannot make SQLite promote a stale read transaction or deadlock a
	// PostgreSQL row the hook itself needs.
	for _, id := range ids {
		if err := ctx.prepareResourceDelete(id); err != nil {
			return err
		}
	}

	var op string
	err := ctx.withResourceSeriesRetry("bulk deletion", func(altCtx *MahresourcesContext) error {
		// As in DeleteResource: judge every target against the current subtree.
		rescoped, err := altCtx.rescopeTx(altCtx.db)
		if err != nil {
			return err
		}
		altCtx.db = rescoped
		locked, err := lockResourcesAfterSeries(altCtx.db, ids)
		if err != nil {
			return err
		}
		// What an attempt stages is committed with it or rolled back with it.
		op = newDeleteOp()
		if err := altCtx.deleteResourcesDBOnly(resourceRowsFromLocked(locked, ids), op, true, false); err != nil {
			return err
		}
		// Hook walk, one scrub of the note blocks, then the staged ids go.
		return finishResourceDeletion(altCtx.db, op)
	})

	if err != nil {
		return err // Transaction rolled back, no file operations and no after-hooks
	}

	// Phase 2, after the commit and in chunks: the files, then each Resource's hook,
	// as single-item DeleteResource has always bracketed its hook, so a hook observes
	// a delete that is finished, files included.
	if len(ids) > 0 {
		ctx.drainResourceDeleteManifest(op)
	}
	return nil
}

func (ctx *MahresourcesContext) GetPopularResourceTags(query *query_models.ResourceSearchQuery) ([]PopularTag, error) {
	return withMRQLFilterBound(ctx, mrql.EntityResource, query.MRQL, func(ctx *MahresourcesContext) ([]PopularTag, error) {
		return ctx.getPopularResourceTags(query)
	})
}

func (ctx *MahresourcesContext) getPopularResourceTags(query *query_models.ResourceSearchQuery) ([]PopularTag, error) {
	var res []PopularTag

	db := ctx.db.Model(&models.Resource{}).
		Scopes(database_scopes.ResourceQuery(query, true, ctx.db, ctx.listVisibility())).
		Joins("INNER JOIN resource_tags pt ON pt.resource_id = resources.id").
		Joins("INNER JOIN tags t ON t.id = pt.tag_id").
		Select("t.id AS id, t.name AS name, count(*) AS count").
		Group("t.id, t.name").
		Order("count DESC").
		Limit(20)

	// The tag sidebar must reflect the same MRQL filter as the list, or it
	// silently lies about which tags are present in the filtered set.
	db, err := ctx.applyMRQLFilter(db, mrql.EntityResource, query.MRQL)
	if err != nil {
		return nil, err
	}

	// Model and Find, not Table and Scan: Scan runs GORM's Row chain, and Find into
	// PopularTag without a Model names the table popular_tags. Either way the
	// subtree scope callback never matched, so a scoped user saw tags from
	// outside their subtree.
	return res, db.Find(&res).Error
}

func (ctx *MahresourcesContext) MergeResources(winnerId uint, loserIds []uint, keepAsVersion bool) error {
	return ctx.MergeResourcesExpecting(winnerId, loserIds, keepAsVersion, nil)
}

// ErrMergeContentChanged refuses a merge whose participants no longer hold the
// bytes the caller checked them for.
var ErrMergeContentChanged = errors.New("the content of a resource in this merge changed since it was checked")

// ErrMergePairGone refuses a merge whose perceptual justification has been
// removed since the caller checked it. Distinct from ErrMergeContentChanged
// because the two ask different things of whoever sees them.
var ErrMergePairGone = errors.New("the perceptual match this merge rests on no longer exists")

// MergePrecondition is a caller's check, run inside the merge's own transaction
// after its participants have been read and — on Postgres — locked.
//
// The context it receives is the transaction's, so anything it reads through it
// is read under the same lock the delete will hold. Reading through any other
// handle defeats the point.
type MergePrecondition func(txCtx *MahresourcesContext) error

// MergeResourcesExpecting is MergeResources with a precondition verified inside
// the transaction that performs the deletion.
//
// Checking beforehand is not the same thing, and the difference is destructive. A
// Resource Reduction validates a Cluster — the reviewed content hashes, and on the
// perceptual tier the stored Winner-to-Loser pair — and then calls this. Anything
// landing between those two moments (a version upload, a similarity recompute)
// leaves the merge deleting content or dissolving a match nobody reviewed. The
// window is small, and the entire promise of the review is that it cannot happen.
//
// The participants are locked before the precondition runs, which is what makes
// the check hold rather than merely be timed well: on Postgres a plain read under
// READ COMMITTED sees a committed change the instant it lands, so validating
// without a row lock closes nothing. SQLite serializes writers already and rejects
// the clause.
//
// nil means no precondition, which is what every existing caller passes: the
// resource-detail merge form and `mr resources merge` are a person naming a winner
// they are looking at, with no earlier snapshot to be stale against.
func (ctx *MahresourcesContext) MergeResourcesExpecting(winnerId uint, loserIds []uint, keepAsVersion bool, precondition MergePrecondition) error {
	return ctx.MergeResourcesLocking(winnerId, loserIds, keepAsVersion, nil, false, MergeHooks{Precondition: precondition})
}

// MergeHooks are a caller's steps inside the merge's own transaction.
//
// BeforeLocks runs first, before any Series or Resource lock: it is where a caller
// that keeps its own row consistent with the merge takes that row's lock, so the
// order is always its row, then the Series, then the Resources. Precondition runs
// after the participants are locked. InTx runs after everything is deleted and
// written, still before the commit, so what it writes commits with the merge or
// not at all.
type MergeHooks struct {
	BeforeLocks  func(txCtx *MahresourcesContext) error
	Precondition MergePrecondition
	InTx         func(txCtx *MahresourcesContext) error
	// Renew runs between the merge's work units, inside its transaction, so a merge
	// longer than the caller's lease keeps the lease it is judged by. An error
	// stops the merge and rolls it back.
	Renew func(txCtx *MahresourcesContext) error
	// BeforeDelete runs before each Loser's before-delete plugin hook, outside any
	// transaction: a Cluster of many Losers with slow hooks may outlast the caller's
	// lease before the merge transaction begins. An error stops the merge before
	// anything is destroyed.
	BeforeDelete func() error
}

// ErrMergeParticipantUnavailable is the lock pass finding a participant missing or,
// for a scoped caller judged against the subtree as it is now, not theirs.
var ErrMergeParticipantUnavailable = errors.New("a Resource in this merge is gone or no longer visible")

// MergeResourcesLocking is MergeResourcesExpecting for a caller whose precondition
// reads further rows (extraLockIDs) that must hold still for the merge. They are
// locked in the same canonical pass as the participants, after the Series locks, so
// two merges whose row sets cross cannot lock them in opposite orders. They are
// locked only; nothing is done to them.
func (ctx *MahresourcesContext) MergeResourcesLocking(winnerId uint, loserIds []uint, keepAsVersion bool, extraLockIDs []uint, extrasOptional bool, hooks MergeHooks) error {
	precondition := hooks.Precondition
	if len(loserIds) == 0 || winnerId == 0 {
		return errors.New("incorrect parameters")
	}
	// Whatever its caller, the merge takes at most a Cluster's worth of Losers (D14b).
	if len(loserIds) > reductionMemberCap-1 {
		return fmt.Errorf("%w: %d losers named, at most %d", ErrTooManyResources, len(loserIds), reductionMemberCap-1)
	}

	namedLosers := make(map[uint]bool, len(loserIds))
	for i, id := range loserIds {
		if id == 0 {
			return fmt.Errorf("loser number %v has 0 id", i+1)
		}

		if id == winnerId {
			return errors.New("winner cannot be one of the losers")
		}
		// One delete, one version: a repeated Loser would be versioned twice.
		if namedLosers[id] {
			return fmt.Errorf("loser %d is named more than once", id)
		}
		namedLosers[id] = true
	}

	// Two-phase approach: DB operations in transaction, file I/O after commit.
	// Run plugin vetoes before participant row locks for the same cross-handle
	// lock-order reason as BulkDeleteResources.
	var deleteOp string
	for _, id := range loserIds {
		if hooks.BeforeDelete != nil {
			if err := hooks.BeforeDelete(); err != nil {
				return err
			}
		}
		if err := ctx.prepareResourceDelete(id); err != nil {
			return err
		}
	}

	merge := func(transactionCtx *MahresourcesContext) error {
		tx := transactionCtx.db
		// What an attempt stages is acted on only if that attempt commits.
		deleteOp = ""
		// The caller's lease renewal, between work units: a merge of many Losers may
		// outlast the window it started with.
		renew := func() error {
			if hooks.Renew == nil {
				return nil
			}
			return hooks.Renew(transactionCtx)
		}

		// On SQLite the transaction's first statement is a no-op write, which takes the
		// writer lock before anything is read. The merge reads its participants and then
		// writes; read first, and a commit from another connection in between (the hash
		// worker, a thumbnail, a Job's bookkeeping) fails the first write at once with
		// SQLITE_BUSY_SNAPSHOT, which never reaches the busy handler. Postgres has no such
		// failure, and it orders its row locks in lockResourcesAfterSeries (Series before
		// Resources), which a lock taken here would invert.
		if transactionCtx.Config.DbType == constants.DbTypeSqlite {
			if err := tx.Exec("UPDATE resources SET id = id WHERE id = ?", winnerId).Error; err != nil {
				return err
			}
		}

		// A merge carries each loser's file, versions, tags, notes and related
		// groups onto the winner and deletes the loser, so winner and losers
		// are judged against the subtree as it is now, not the request's
		// allow-list snapshot. After the SQLite writer-lock write above (this
		// reads), before any participant is read. The account is re-read for
		// every principal (see rescopeTx).
		rescoped, err := transactionCtx.rescopeTx(tx)
		if err != nil {
			return err
		}
		transactionCtx.db, tx = rescoped, rescoped

		participantIDs := append(append(make([]uint, 0, len(loserIds)+1+len(extraLockIDs)), loserIds...), winnerId)
		var optionalIDs []uint
		if extrasOptional {
			optionalIDs = extraLockIDs
		} else {
			participantIDs = append(participantIDs, extraLockIDs...)
		}
		if hooks.BeforeLocks != nil {
			if err := hooks.BeforeLocks(transactionCtx); err != nil {
				return err
			}
		}
		// Step 2: Discover and lock the winner's ResourceCategory FOR SHARE AFTER
		// hooks.BeforeLocks (Step 1) and BEFORE lockResourcesAfterSeriesWith (Steps 4-5).
		var preWinner struct{ ResourceCategoryId uint }
		if preErr := tx.Model(&models.Resource{}).Select("resource_category_id").Where("id = ?", winnerId).Take(&preWinner).Error; preErr != nil && !errors.Is(preErr, gorm.ErrRecordNotFound) {
			return preErr
		}
		var lockedWinnerCats map[uint]carrierMetaSchema
		if preWinner.ResourceCategoryId != 0 {
			var lockCatErr error
			lockedWinnerCats, lockCatErr = lockCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, []uint{preWinner.ResourceCategoryId})
			if lockCatErr != nil {
				return lockCatErr
			}
		}
		participants, err := lockResourcesAfterSeriesWith(tx, participantIDs, optionalIDs)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = fmt.Errorf("%w: %w", ErrMergeParticipantUnavailable, err)
		}
		if err != nil {
			return err
		}
		losers := make([]*models.Resource, 0, len(loserIds))
		for _, id := range loserIds {
			loser := participants[id]
			if loser == nil {
				return fmt.Errorf("one or more loser resources not found")
			}
			losers = append(losers, loser)
		}
		winnerRow := participants[winnerId]
		if winnerRow == nil {
			return gorm.ErrRecordNotFound
		}
		winner := *winnerRow
		if winner.ResourceCategoryId != preWinner.ResourceCategoryId {
			return errResourceSeriesChanged
		}

		// The caller's check, here and not before the call: these are the rows the
		// merge is about to delete, read inside the transaction that deletes them
		// and behind the lock taken above.
		if precondition != nil {
			if err := precondition(transactionCtx); err != nil {
				return err
			}
		}

		// Transfer associations in keyset chunks of 500: a Loser with millions of
		// them is merged by bounded statements.
		for _, a := range [][2]string{{"resource_tags", "tag_id"}, {"resource_notes", "note_id"}, {"groups_related_resources", "group_id"}} {
			if err := renew(); err != nil {
				return err
			}
			if err := transferAssociation(tx, a[0], a[1], winnerId, loserIds, renew); err != nil {
				return err
			}
		}
		// Also add losers' owners as related groups
		if err := tx.Exec("INSERT INTO groups_related_resources (resource_id, group_id) SELECT ?, owner_id FROM resources WHERE id IN ? AND owner_id IS NOT NULL ON CONFLICT DO NOTHING", winnerId, loserIds).Error; err != nil {
			return err
		}

		// If keepAsVersion is true, create a version from each loser's resource-level file
		if keepAsVersion {
			var currentMax int
			if err := tx.Model(&models.ResourceVersion{}).
				Where("resource_id = ?", winnerId).
				Select("COALESCE(MAX(version_number), 0)").
				Scan(&currentMax).Error; err != nil {
				return err
			}

			created := 0
			for _, loser := range losers {
				if loser.Hash == "" || loser.Location == "" {
					continue
				}
				version := models.ResourceVersion{
					ResourceID:      winnerId,
					VersionNumber:   currentMax + created + 1,
					Hash:            loser.Hash,
					HashType:        loser.HashType,
					FileSize:        loser.FileSize,
					ContentType:     loser.ContentType,
					Width:           loser.Width,
					Height:          loser.Height,
					Location:        loser.Location,
					StorageLocation: loser.StorageLocation,
					Comment:         fmt.Sprintf("Merged from: %s", loser.Name),
				}
				if err := tx.Create(&version).Error; err != nil {
					return err
				}
				created++
			}
		}

		// Transfer versions: re-assign loser versions to winner with renumbered version_number
		// to avoid conflicts, starting from the winner's current max version number + 1.
		var maxVersion int
		if err := tx.Model(&models.ResourceVersion{}).
			Where("resource_id = ?", winnerId).
			Select("COALESCE(MAX(version_number), 0)").
			Scan(&maxVersion).Error; err != nil {
			return err
		}
		// Loser versions move to the Winner with consecutive numbers after its own, in id
		// order, one set-based UPDATE per chunk of 500.
		moved := 0
		for {
			if err := renew(); err != nil {
				return err
			}
			var versionIDs []uint
			if err := tx.Model(&models.ResourceVersion{}).
				Where("resource_id IN ?", loserIds).
				Order("id ASC").Limit(deleteStageChunk).
				Pluck("id", &versionIDs).Error; err != nil {
				return err
			}
			if len(versionIDs) == 0 {
				break
			}
			if err := tx.Exec("UPDATE resource_versions SET resource_id = ?, version_number = ? + n.rn FROM (SELECT id, row_number() OVER (ORDER BY id) AS rn FROM resource_versions WHERE id IN ?) n WHERE resource_versions.id = n.id",
				winnerId, maxVersion+moved, versionIDs).Error; err != nil {
				return err
			}
			moved += len(versionIDs)
		}

		for _, loser := range losers {
			if err := renew(); err != nil {
				return err
			}
			// Merge meta, minus the loser's own backups key: that key records merges
			// the loser itself absorbed, and carrying it across nests backups one
			// merge deeper each time.
			//
			// Only SQLite needs the removal. json_patch merges objects recursively,
			// so the backups write at the end of this function merges into whatever
			// came across here and both generations survive; Postgres's `||` is a
			// shallow merge that replaces the whole key. The Postgres branch strips
			// anyway so the two cannot come to mean different things.
			switch transactionCtx.Config.DbType {
			case constants.DbTypePosgres:
				err = tx.Exec(fmt.Sprintf(`UPDATE resources SET meta = (coalesce(nullif((SELECT meta FROM resources WHERE id = ?), 'null'::jsonb), '{}'::jsonb) - '%s') || coalesce(nullif(meta, 'null'::jsonb), '{}'::jsonb) WHERE id = ?`, metaBackupsKey), loser.ID, winnerId).Error
			case constants.DbTypeSqlite:
				err = tx.Exec(fmt.Sprintf(`UPDATE resources SET meta = json_patch(json_remove(coalesce(nullif((SELECT meta FROM resources WHERE id = ?), 'null'), '{}'), '$.%s'), coalesce(nullif(meta, 'null'), '{}')) WHERE id = ?`, metaBackupsKey), loser.ID, winnerId).Error
			default:
				err = errors.New("db doesn't support merging meta")
			}
			if err != nil {
				return err
			}

		}

		// Every Loser's snapshot, built in SQL from the rows as they are now, is
		// appended to the Winner's backups in one UPDATE; earlier snapshots stay. Neither
		// the Winner's nor a Loser's backup history enters Go.
		if transactionCtx.Config.DbType != constants.DbTypePosgres && transactionCtx.Config.DbType != constants.DbTypeSqlite {
			return errors.New("db doesn't support merging meta")
		}
		if err := tx.Exec(mergeBackupsUpdateSQL(tx.Dialector.Name()), loserIds, winner.ID).Error; err != nil {
			return err
		}

		// Validate the merged winner Meta (including backups under the shared
		// root-backups exemption) against the locked ResourceCategory concrete subset.
		if winner.ResourceCategoryId != 0 {
			if cat, ok := lockedWinnerCats[winner.ResourceCategoryId]; ok {
				var mergedWinner struct{ Meta types.JSON }
				if err := tx.Model(&models.Resource{}).Select("meta").Where("id = ?", winner.ID).Take(&mergedWinner).Error; err != nil {
					return err
				}
				if err := transactionCtx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, winner.ID, mergedWinner.Meta); err != nil {
					return err
				}
			}
		}

		// Delete the Losers in chunks, walk the affected Reduction Clusters once, scrub
		// the note blocks once, drop the staged ids. All before InTx, so a claimed
		// Cluster InTx writes is locked in the hook's ascending order.
		if err := renew(); err != nil {
			return err
		}
		deleteOp = newDeleteOp()
		if err := transactionCtx.deleteResourcesDBOnly(resourceRowsFromLocked(participants, loserIds), deleteOp, true, false, renew); err != nil {
			return err
		}
		if err := finishResourceDeletion(tx, deleteOp, renew); err != nil {
			return err
		}

		// Step 6: Clear any existing concrete schema conflict on the conforming winner
		// (loser conflicts were cleared inside finishResourceDeletion).
		if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityResource, []uint{winner.ID}); err != nil {
			return err
		}

		if err := renew(); err != nil {
			return err
		}
		if hooks.InTx != nil {
			if err := hooks.InTx(transactionCtx); err != nil {
				return err
			}
		}

		transactionCtx.Logger().Info(models.LogActionUpdate, "resource", &winnerId, winner.Name, "Merged resources", map[string]interface{}{
			"winnerId": winnerId,
			"loserIds": loserIds,
		})

		return nil
	}
	// Retried on the residue that order does not remove. Each attempt rolls back whole
	// before the next, and the file work and hooks below run only for the one that
	// commits.
	err := retryOnLockContention(mergeWriteAttempts, func() error {
		return ctx.withResourceSeriesRetry("merge", merge)
	})

	if err != nil {
		return err
	}

	// Phase 2, after the commit: the files and then the hooks, in chunks, from the
	// manifest the transaction wrote (see BulkDeleteResources).
	ctx.drainResourceDeleteManifest(deleteOp)

	return nil
}

// transferAssociation copies every row of a join table that names a Loser onto the
// Winner, 500 distinct counterparts at a time in keyset order, skipping the ones the
// Winner already has.
func transferAssociation(tx *gorm.DB, table, column string, winnerID uint, loserIDs []uint, between func() error) error {
	var after uint
	for {
		if err := between(); err != nil {
			return err
		}
		var others []uint
		if err := tx.Raw(fmt.Sprintf("SELECT DISTINCT %s FROM %s WHERE resource_id IN ? AND %s > ? ORDER BY %s LIMIT ?", column, table, column, column),
			loserIDs, after, deleteStageChunk).Scan(&others).Error; err != nil {
			return err
		}
		if len(others) == 0 {
			return nil
		}
		placeholders := make([]string, len(others))
		args := make([]any, 0, 2*len(others))
		for i, o := range others {
			placeholders[i] = "(?, ?)"
			args = append(args, winnerID, o)
		}
		if err := tx.Exec(fmt.Sprintf("INSERT INTO %s (resource_id, %s) VALUES %s ON CONFLICT DO NOTHING", table, column, strings.Join(placeholders, ", ")), args...).Error; err != nil {
			return err
		}
		after = others[len(others)-1]
	}
}

// RemoveGroupsFromResource removes group associations from a single resource.
func (ctx *MahresourcesContext) RemoveGroupsFromResource(resourceId uint, groupIds []uint) error {
	// Same shape as the note association writers: the stub below never touches
	// `resources`, and groups_related_resources is not in scopeColumn, so
	// nothing confines this without an explicit scoped read. See
	// requireNoteInScope.
	var scoped models.Resource
	if err := ctx.db.Select("id").First(&scoped, resourceId).Error; err != nil {
		return err
	}
	if len(groupIds) == 0 {
		return nil
	}
	resource := models.Resource{ID: resourceId}
	groups := BuildAssociationSlice(groupIds, GroupFromID)
	return ctx.db.Model(&resource).Association("Groups").Delete(&groups)
}
