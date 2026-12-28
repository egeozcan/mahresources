package application_context

import (
	"errors"
	"fmt"
	"strings"

	"mahresources/hash_worker"
	"mahresources/models"
	"mahresources/models/types"
)

// ForkVersion creates a new resource from one version of an existing resource.
// The source resource is not changed.
//
// The fork gets a single version holding the chosen version's file, and copies
// the source's name, description, meta, original name and location, categories,
// owner, tags, groups and notes. It does not join the source's Series, so its
// OwnMeta starts empty, and it gets no previews or image hash of its own until
// the workers produce them.
//
// The file is shared, not copied: countHashReferences counts every resource and
// version row per hash and storage location, so the file stays while either side
// still points at it. That is also why the fork does not go through AddResource,
// whose hash deduplication would merge it back into the source.
//
// Groups and notes are read through the caller's scoped handle, so a
// group-limited caller's fork keeps only the ones inside its subtree.
func (ctx *MahresourcesContext) ForkVersion(resourceID, versionID uint) (*models.Resource, error) {
	version, err := ctx.GetVersion(versionID)
	if err != nil {
		return nil, fmt.Errorf("version not found: %w", err)
	}
	if version.ResourceID != resourceID {
		return nil, errors.New("version does not belong to this resource")
	}

	var source models.Resource
	if err := ctx.db.Preload("Tags").Preload("Groups").Preload("Notes").First(&source, resourceID).Error; err != nil {
		return nil, fmt.Errorf("resource not found: %w", err)
	}

	hookData, hookErr := ctx.RunBeforePluginHooks("before_resource_create", map[string]any{
		"id":                   float64(0),
		"name":                 source.Name,
		"description":          source.Description,
		"meta":                 string(source.Meta),
		"resource_category_id": float64(source.ResourceCategoryId),
		"owner_id":             hookID(source.OwnerId),
	})
	if hookErr != nil {
		return nil, hookErr
	}
	name, description, meta := source.Name, source.Description, source.Meta
	if hName, ok := hookData["name"].(string); ok {
		name = hName
	}
	if hDesc, ok := hookData["description"].(string); ok {
		description = hDesc
	}
	if hMeta, ok := hookData["meta"].(string); ok && hMeta != string(meta) {
		if err := ValidateMeta(hMeta); err != nil {
			return nil, err
		}
		meta = types.JSON(hMeta)
	}
	if err := ValidateEntityName(name, "resource"); err != nil {
		return nil, err
	}
	if len(meta) == 0 {
		meta = types.JSON("{}")
	}

	groupIDs := make([]uint, 0, len(source.Groups))
	for _, g := range source.Groups {
		groupIDs = append(groupIDs, g.ID)
	}
	noteIDs := make([]uint, 0, len(source.Notes))
	for _, n := range source.Notes {
		noteIDs = append(noteIDs, n.ID)
	}
	tagIDs := make([]uint, 0, len(source.Tags))
	for _, t := range source.Tags {
		tagIDs = append(tagIDs, t.ID)
	}

	// Held to the commit, as AddResource holds it. A delete of the last other
	// row over this file counts references under the same lock after its
	// commit, so it either sees the fork or commits first, and then the
	// transaction's re-read finds the version gone.
	ctx.locks.ResourceHashLock.Acquire(version.Hash)
	locked := true
	unlock := func() {
		if locked {
			locked = false
			ctx.locks.ResourceHashLock.Release(version.Hash)
		}
	}
	defer unlock()

	comment := fmt.Sprintf("Forked from resource #%d version %d", resourceID, version.VersionNumber)
	var res *models.Resource
	if err := ctx.withUploadTxRetry(func() error {
		res = &models.Resource{
			Name:               name,
			Description:        description,
			Meta:               meta,
			OwnMeta:            types.JSON("{}"),
			OriginalName:       source.OriginalName,
			OriginalLocation:   source.OriginalLocation,
			Category:           source.Category,
			ContentCategory:    source.ContentCategory,
			ResourceCategoryId: source.ResourceCategoryId,
			OwnerId:            source.OwnerId,
			Hash:               version.Hash,
			HashType:           version.HashType,
			Location:           version.Location,
			StorageLocation:    version.StorageLocation,
			ContentType:        version.ContentType,
			Width:              version.Width,
			Height:             version.Height,
			FileSize:           version.FileSize,
		}
		return ctx.insertForkedResource(res, resourceID, versionID, groupIDs, noteIDs, tagIDs, comment)
	}); err != nil {
		return nil, err
	}
	unlock()

	ctx.syncMentionsForResource(res)

	ctx.Logger().Info(models.LogActionCreate, "resource", &res.ID, res.Name, comment, nil)

	ctx.RunAfterPluginHooks("after_resource_create", map[string]any{
		"id":                   float64(res.ID),
		"name":                 res.Name,
		"description":          res.Description,
		"meta":                 string(res.Meta),
		"resource_category_id": float64(res.ResourceCategoryId),
		"owner_id":             hookID(res.OwnerId),
	})

	ctx.InvalidateSearchCacheByType(EntityTypeResource)

	if hash_worker.IsHashable(res.ContentType) {
		ctx.QueueForHashing(res.ID)
	}
	if strings.HasPrefix(res.ContentType, "video/") {
		ctx.QueueForThumbnailing(res.ID)
	}

	return res, nil
}

// insertForkedResource is ForkVersion's write transaction: the resource row,
// its associations and its single version. Associations are locked in the same
// order as the upload path (lockUploadAssociations).
//
// It first re-reads the source version, locked on Postgres, so a delete that
// committed since ForkVersion read it fails the fork instead of leaving it
// pointing at a removed file, and a delete that comes later waits for this
// commit and then counts the fork's row. The version must still belong to
// resourceID: a merge moves a loser's versions to the winner without changing
// their ids.
func (ctx *MahresourcesContext) insertForkedResource(res *models.Resource, resourceID, versionID uint, groupIDs, noteIDs, tagIDs []uint, comment string) (err error) {
	tx := ctx.db.Begin()
	// Named return: a bare recover would report a rolled-back fork as success.
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
			err = fmt.Errorf("panic while writing the forked resource: %v", r)
		}
	}()

	// Step 2: Lock ResourceCategory FOR SHARE and validate Meta BEFORE locking
	// ResourceVersion or inserting the forked Resource (universal lock order).
	// If the inherited category was concurrently deleted, fall back to
	// DefaultResourceCategoryID (matching lockUploadResourceCategoryTx).
	if res.ResourceCategoryId != 0 {
		lockedCat, catErr := ctx.lockUploadResourceCategoryTx(tx, res, false)
		if catErr != nil {
			tx.Rollback()
			return catErr
		}
		if lockedCat.ID != 0 {
			if err := ctx.validateMetaAgainstLockedCarrier(lockedCat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, 0, res.Meta); err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	if found, err := lockIDs(tx, &models.ResourceVersion{}, []uint{versionID}); err != nil {
		tx.Rollback()
		return err
	} else if len(found) == 0 {
		tx.Rollback()
		return errors.New("version not found")
	}
	var owners []uint
	if err := tx.Model(&models.ResourceVersion{}).Where("id = ?", versionID).Pluck("resource_id", &owners).Error; err != nil {
		tx.Rollback()
		return err
	}
	if len(owners) != 1 || owners[0] != resourceID {
		tx.Rollback()
		return errors.New("version not found: it no longer belongs to this resource")
	}

	if err := tx.Create(res).Error; err != nil {
		tx.Rollback()
		return err
	}

	if err := lockUploadAssociations(tx, groupIDs, noteIDs, tagIDs); err != nil {
		tx.Rollback()
		return err
	}
	if len(groupIDs) > 0 {
		groups := BuildAssociationSlice(groupIDs, GroupFromID)
		if err := tx.Model(res).Association("Groups").Append(&groups); err != nil {
			tx.Rollback()
			return err
		}
	}
	if len(noteIDs) > 0 {
		notes := BuildAssociationSlice(noteIDs, NoteFromID)
		if err := tx.Model(res).Association("Notes").Append(&notes); err != nil {
			tx.Rollback()
			return err
		}
	}
	if len(tagIDs) > 0 {
		tags := BuildAssociationSlice(tagIDs, TagFromID)
		if err := tx.Model(res).Association("Tags").Append(&tags); err != nil {
			tx.Rollback()
			return err
		}
	}

	version := &models.ResourceVersion{
		ResourceID:      res.ID,
		VersionNumber:   1,
		Hash:            res.Hash,
		HashType:        res.HashType,
		FileSize:        res.FileSize,
		ContentType:     res.ContentType,
		Width:           res.Width,
		Height:          res.Height,
		Location:        res.Location,
		StorageLocation: res.StorageLocation,
		Comment:         comment,
	}
	if err := tx.Create(version).Error; err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Model(&models.Resource{}).Where("id = ?", res.ID).Update("current_version_id", version.ID).Error; err != nil {
		tx.Rollback()
		return err
	}
	res.CurrentVersionID = &version.ID

	return tx.Commit().Error
}
