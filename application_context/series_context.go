package application_context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	errResourceSeriesChanged  = errors.New("resource series changed while waiting for canonical locks")
	errResourceContentChanged = errors.New("resource content changed after deletion backup")
)

func sameOptionalUint(a, b *uint) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (ctx *MahresourcesContext) withResourceSeriesRetry(operation string, fn func(*MahresourcesContext) error) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		err = ctx.WithTransaction(fn)
		if !errors.Is(err, errResourceSeriesChanged) {
			return err
		}
	}
	return fmt.Errorf("resource series kept changing during %s: %w", operation, err)
}

// GetSeries retrieves a series by ID with preloaded resources.
func (ctx *MahresourcesContext) GetSeries(id uint) (*models.Series, error) {
	var series models.Series
	return &series, ctx.db.Preload("Resources", pageLimit).
		Preload("Resources.ResourceCategory").
		First(&series, id).Error
}

// GetSeriesCount returns the total count of series.
func (ctx *MahresourcesContext) GetSeriesCount() (int64, error) {
	var count int64
	return count, ctx.db.Model(&models.Series{}).Count(&count).Error
}

// GetSeriesBySlug retrieves a series by its unique slug.
func (ctx *MahresourcesContext) GetSeriesBySlug(slug string) (*models.Series, error) {
	var series models.Series
	return &series, ctx.db.Where("slug = ?", slug).Preload("Resources", pageLimit).First(&series).Error
}

// CreateSeries creates an explicit series. Unlike the resource-upload
// find-or-create path, an explicit series owns its metadata before any resource
// joins it.
func (ctx *MahresourcesContext) CreateSeries(creator *query_models.SeriesCreator) (*models.Series, error) {
	if err := ctx.requireEditorRole("create a series"); err != nil {
		return nil, err
	}
	_, writer := ctx.SeriesCRUD()
	return writer.Create(creator)
}

// UpdateSeries updates a series name and/or meta.
// When meta changes, recomputes effective Meta for all resources in the series
// and enforces their ResourceCategory concrete schemas atomically.
func (ctx *MahresourcesContext) UpdateSeries(editor *query_models.SeriesEditor) (*models.Series, error) {
	if err := ctx.requireEditorRole("update a series"); err != nil {
		return nil, err
	}
	if editor.Name != "" && strings.TrimSpace(editor.Name) == "" {
		return nil, errors.New("series name must be non-empty")
	}
	normalizedMeta := ""
	if editor.Meta != "" {
		normalizedMeta = strings.TrimSpace(editor.Meta)
		if normalizedMeta == "" {
			normalizedMeta = "{}"
		}
		if err := ValidateMeta(normalizedMeta); err != nil {
			return nil, err
		}
	}

	var series models.Series
	const maxConcreteLockRetries = 5
	var err error
	for attempt := 0; attempt < maxConcreteLockRetries; attempt++ {
		err = ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
			tx := txCtx.db

			// Step 0 & Step 2: Only lock member ResourceCategories FOR SHARE when
			// meta is actually changing. Guard against TOCTOU flip after locking Series.
			preMetaChanged := false
			var lockedCats map[uint]carrierMetaSchema
			if editor.Meta != "" {
				var preSeries struct{ Meta types.JSON }
				if preErr := tx.Model(&models.Series{}).Select("meta").Where("id = ?", editor.ID).Take(&preSeries).Error; preErr != nil {
					return preErr
				}
				preMetaChanged = string(preSeries.Meta) != normalizedMeta
				if preMetaChanged {
					var catIDs []uint
					if err := unscopedTx(tx).Model(&models.Resource{}).
						Where("series_id = ? AND resource_category_id != 0", editor.ID).
						Distinct().
						Pluck("resource_category_id", &catIDs).Error; err != nil {
						return err
					}
					var lockErr error
					lockedCats, lockErr = lockCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, catIDs)
					if lockErr != nil {
						return lockErr
					}
				}
			}

			// Step 4: Lock Series FOR UPDATE.
			series = models.Series{}
			if err := seriesWriteQuery(tx).First(&series, editor.ID).Error; err != nil {
				return err
			}

			oldMeta := series.Meta
			if editor.Name != "" {
				series.Name = strings.TrimSpace(editor.Name)
			}

			metaChanged := false
			if editor.Meta != "" {
				series.Meta = types.JSON(normalizedMeta)
				metaChanged = string(oldMeta) != normalizedMeta
			}

			// TOCTOU guard: if series.Meta changed concurrently between the unlocked
			// pre-read and Series FOR UPDATE so metaChanged flipped from false to true,
			// roll back and retry so member categories are locked at Step 2.
			if metaChanged && !preMetaChanged {
				return errConcreteLockDrift
			}

			// Never save the Resources association with the Series row: a concurrent
			// membership move is governed by the shared row lock and its own write.
			if err := saveExisting(tx.Omit("Resources"), &series); err != nil {
				return err
			}

			// Recompute effective Meta for all resources if meta changed.
			if metaChanged {
				// Step 5: Lock member Resources FOR UPDATE in ascending ID order.
				q := unscopedTx(tx).Where("series_id = ?", series.ID).Order("id ASC")
				if tx.Dialector.Name() == "postgres" {
					q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
				}
				var members []models.Resource
				if err := q.Find(&members).Error; err != nil {
					return err
				}
				// Verify every member's category was locked at Step 2.
				for i := range members {
					cid := members[i].ResourceCategoryId
					if cid != 0 {
						if _, ok := lockedCats[cid]; !ok {
							return errConcreteLockDrift
						}
					}
				}

				var entityViolations []schemaconcrete.EntityViolation
				updatedIDs := make([]uint, 0, len(members))
				for i := range members {
					resource := &members[i]
					effectiveMeta, err := mergeMeta(series.Meta, resource.OwnMeta)
					if err != nil {
						return err
					}
					if resource.ResourceCategoryId != 0 {
						if cat, ok := lockedCats[resource.ResourceCategoryId]; ok {
							if vErr := txCtx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, resource.ID, effectiveMeta); vErr != nil {
								var ve *schemaconcrete.ViolationError
								if errors.As(vErr, &ve) {
									entityViolations = append(entityViolations, schemaconcrete.EntityViolation{
										EntityType: models.SchemaEntityResource,
										EntityID:   resource.ID,
										EntityName: resource.Name,
										Violations: ve.Violations,
									})
									continue
								}
								return vErr
							}
						}
					}
					if err := unscopedTx(tx).Model(resource).Update("meta", effectiveMeta).Error; err != nil {
						return err
					}
					updatedIDs = append(updatedIDs, resource.ID)
				}
				if len(entityViolations) > 0 {
					return &schemaconcrete.ViolationError{
						EntityType:       models.SchemaEntityResource,
						EntityViolations: entityViolations,
					}
				}
				// Step 6: Clear conflicts for all conforming updated members.
				if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityResource, updatedIDs); err != nil {
					return err
				}
			}

			return nil
		})
		if !errors.Is(err, errConcreteLockDrift) {
			break
		}
	}

	if err != nil {
		return nil, err
	}

	ctx.Logger().Info(models.LogActionUpdate, "series", &series.ID, series.Name, "Updated series", nil)
	return &series, nil
}

// DeleteSeries merges meta back into all resources, then deletes the series.
func (ctx *MahresourcesContext) DeleteSeries(id uint) error {
	const maxConcreteLockRetries = 5
	var err error
	for attempt := 0; attempt < maxConcreteLockRetries; attempt++ {
		err = ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
			tx := txCtx.db

			// Step 2: Lock distinct member ResourceCategories FOR SHARE ascending
			// before Series FOR UPDATE so any member whose effective Meta actually
			// changes during detach can be validated without lock-order inversion.
			var catIDs []uint
			if err := unscopedTx(tx).Model(&models.Resource{}).
				Where("series_id = ? AND resource_category_id != 0", id).
				Distinct().
				Pluck("resource_category_id", &catIDs).Error; err != nil {
				return err
			}
			lockedCats, err := lockCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, catIDs)
			if err != nil {
				return err
			}

			// Step 4: Lock Series FOR UPDATE.
			var series models.Series
			if err := seriesWriteQuery(tx).First(&series, id).Error; err != nil {
				return err
			}

			// Step 5: Lock member Resources FOR UPDATE in ascending ID order.
			q := unscopedTx(tx).Where("series_id = ?", series.ID).Order("id ASC")
			if tx.Dialector.Name() == "postgres" {
				q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
			}
			var members []models.Resource
			if err := q.Find(&members).Error; err != nil {
				return err
			}
			for i := range members {
				if cid := members[i].ResourceCategoryId; cid != 0 {
					if _, ok := lockedCats[cid]; !ok {
						return errConcreteLockDrift
					}
				}
			}

			// Merge meta back into each resource (resource wins). Only validate
			// when effectiveMeta actually differs from stored resource.Meta, and
			// only clear conflicts for members validated as conforming.
			var entityViolations []schemaconcrete.EntityViolation
			validatedClearIDs := make([]uint, 0, len(members))
			for i := range members {
				resource := &members[i]
				effectiveMeta, err := mergeMeta(series.Meta, resource.OwnMeta)
				if err != nil {
					return err
				}
				metaChanged := !jsonBytesSemanticallyEqual(resource.Meta, effectiveMeta)
				if metaChanged && resource.ResourceCategoryId != 0 {
					if cat, ok := lockedCats[resource.ResourceCategoryId]; ok {
						if vErr := txCtx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, resource.ID, effectiveMeta); vErr != nil {
							var ve *schemaconcrete.ViolationError
							if errors.As(vErr, &ve) {
								entityViolations = append(entityViolations, schemaconcrete.EntityViolation{
									EntityType: models.SchemaEntityResource,
									EntityID:   resource.ID,
									EntityName: resource.Name,
									Violations: ve.Violations,
								})
								continue
							}
							return vErr
						}
						validatedClearIDs = append(validatedClearIDs, resource.ID)
					}
				}
				if err := unscopedTx(tx).Model(resource).Updates(map[string]interface{}{
					"meta":      effectiveMeta,
					"own_meta":  types.JSON("{}"),
					"series_id": nil,
				}).Error; err != nil {
					return err
				}
			}
			if len(entityViolations) > 0 {
				return &schemaconcrete.ViolationError{
					EntityType:       models.SchemaEntityResource,
					EntityViolations: entityViolations,
				}
			}

			if err := tx.Delete(&series).Error; err != nil {
				return err
			}

			// Step 6: Clear conflicts for members whose changed meta validated cleanly.
			if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityResource, validatedClearIDs); err != nil {
				return err
			}

			txCtx.Logger().Info(models.LogActionDelete, "series", &id, series.Name, "Deleted series", nil)
			return nil
		})
		if !errors.Is(err, errConcreteLockDrift) {
			break
		}
	}
	return err
}

func jsonBytesSemanticallyEqual(a, b []byte) bool {
	if bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b)) {
		return true
	}
	var va, vb any
	decA := json.NewDecoder(bytes.NewReader(a))
	decA.UseNumber()
	decB := json.NewDecoder(bytes.NewReader(b))
	decB.UseNumber()
	if err := decA.Decode(&va); err != nil {
		return false
	}
	if err := decB.Decode(&vb); err != nil {
		return false
	}
	na, errA := json.Marshal(va)
	nb, errB := json.Marshal(vb)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(na, nb)
}

// deleteSeriesIfEmpty deletes the Series when no Resource belongs to it and
// reports whether it did. Emptiness is decided by a NOT EXISTS subquery inside
// the DELETE rather than a Count on resources: the subtree scope callback
// appends the caller's owner filter to a Count, so a group-limited principal
// would read every member outside its subtree as absent and delete a Series
// those members still belong to (#91). The series table has no scope column, so
// nothing rewrites this statement, and every member counts whoever is asking.
// Callers hold the Series row lock (lockSeriesRowsForWrite), so no concurrent
// join can slip in between the check and the delete.
func deleteSeriesIfEmpty(tx *gorm.DB, seriesID uint) (bool, error) {
	result := tx.Where("id = ? AND NOT EXISTS (SELECT 1 FROM resources WHERE series_id = ?)", seriesID, seriesID).
		Delete(&models.Series{})
	return result.RowsAffected > 0, result.Error
}

// RemoveResourceFromSeries detaches a resource from its series,
// merging series meta back (resource wins). Auto-deletes empty series.
func (ctx *MahresourcesContext) RemoveResourceFromSeries(resourceID uint) error {
	return ctx.withResourceSeriesRetry("series removal", func(txCtx *MahresourcesContext) error {
		tx := txCtx.db

		var resource models.Resource
		if err := tx.First(&resource, resourceID).Error; err != nil {
			return err
		}
		if resource.SeriesID == nil {
			return errors.New("resource is not in a series")
		}
		seriesID := *resource.SeriesID
		preCategoryID := resource.ResourceCategoryId

		// Step 2: Lock ResourceCategory FOR SHARE BEFORE Series FOR UPDATE.
		var lockedCats map[uint]carrierMetaSchema
		if preCategoryID != 0 {
			var lockErr error
			lockedCats, lockErr = lockCarriersForShareTx(tx, models.TemplateCarrierResourceCategory, []uint{preCategoryID})
			if lockErr != nil {
				return lockErr
			}
		}

		lockedSeries, err := lockSeriesRowsForWrite(tx, seriesID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				var current models.Resource
				if readErr := tx.First(&current, resourceID).Error; readErr != nil {
					return readErr
				}
				if !sameOptionalUint(resource.SeriesID, current.SeriesID) {
					return errResourceSeriesChanged
				}
			}
			return err
		}
		series := lockedSeries[seriesID]

		resourceQuery := tx
		if tx.Dialector.Name() == "postgres" {
			resourceQuery = resourceQuery.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var lockedResource models.Resource
		if err := resourceQuery.First(&lockedResource, resourceID).Error; err != nil {
			return err
		}
		if !sameOptionalUint(resource.SeriesID, lockedResource.SeriesID) || lockedResource.ResourceCategoryId != preCategoryID {
			return errResourceSeriesChanged
		}
		resource = lockedResource

		// Merge meta back (resource wins): series meta as base, OwnMeta on top.
		effectiveMeta, err := mergeMeta(series.Meta, resource.OwnMeta)
		if err != nil {
			return err
		}

		metaChanged := !jsonBytesSemanticallyEqual(resource.Meta, effectiveMeta)
		if metaChanged && resource.ResourceCategoryId != 0 {
			if cat, ok := lockedCats[resource.ResourceCategoryId]; ok {
				if err := txCtx.validateMetaAgainstLockedCarrier(cat, models.TemplateCarrierResourceCategory, models.SchemaEntityResource, resource.ID, effectiveMeta); err != nil {
					return err
				}
			}
		}

		if err := tx.Model(&models.Resource{}).Where("id = ?", resourceID).Updates(map[string]interface{}{
			"meta":      effectiveMeta,
			"own_meta":  types.JSON("{}"),
			"series_id": nil,
		}).Error; err != nil {
			return err
		}

		// Auto-delete series if now empty
		deleted, err := deleteSeriesIfEmpty(tx, seriesID)
		if err != nil {
			return err
		}
		if deleted {
			txCtx.Logger().Info(models.LogActionDelete, "series", &seriesID, "", "Auto-deleted empty series", nil)
		}

		// Step 6: Clear conflict only if meta actually changed and validated cleanly.
		if metaChanged {
			if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityResource, []uint{resourceID}); err != nil {
				return err
			}
		}

		txCtx.Logger().Info(models.LogActionUpdate, "resource", &resourceID, resource.Name, "Removed from series", nil)
		return nil
	})
}

// seriesWriteQuery serializes every operation that derives state from a Series
// row and then writes either that row or one of its Resources. Without the shared
// lock, a metadata patch can preload its old members while a concurrent upload
// derives effective metadata from the old Series value; whichever commits last
// leaves the newly assigned Resource permanently inconsistent.
//
// SQLite rejects FOR UPDATE and already serializes writers, so the clause is
// PostgreSQL-only.
func seriesWriteQuery(tx *gorm.DB) *gorm.DB {
	if tx.Dialector.Name() == "postgres" {
		return tx.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return tx
}

// lockSeriesRowsForWrite takes every named Series row in ascending id order and
// returns fresh snapshots from inside the lock. Multi-Series moves must never
// acquire destination then source: reciprocal moves would take opposite orders
// and deadlock.
func lockSeriesRowsForWrite(tx *gorm.DB, ids ...uint) (map[uint]*models.Series, error) {
	return lockSeriesRows(tx, nil, ids...)
}

// lockSeriesIDsForWrite is lockSeriesRowsForWrite for a caller that needs only the
// lock: it reads the id and nothing else, so a Series with a large meta never
// crosses the wire (design D13).
func lockSeriesIDsForWrite(tx *gorm.DB, ids ...uint) error {
	_, err := lockSeriesRows(tx, []string{"id"}, ids...)
	return err
}

func lockSeriesRows(tx *gorm.DB, columns []string, ids ...uint) (map[uint]*models.Series, error) {
	unique := make(map[uint]struct{}, len(ids))
	ordered := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, exists := unique[id]; exists {
			continue
		}
		unique[id] = struct{}{}
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	if len(ordered) == 0 {
		return map[uint]*models.Series{}, nil
	}

	locked := make(map[uint]*models.Series, len(ordered))
	for _, chunk := range chunkUints(ordered, massEditChunkSize) {
		var rows []models.Series
		query := seriesWriteQuery(tx)
		if len(columns) > 0 {
			query = query.Select(columns)
		}
		if err := query.Where("id IN ?", chunk).Order("id ASC").Find(&rows).Error; err != nil {
			return nil, err
		}
		for i := range rows {
			row := rows[i]
			locked[row.ID] = &row
		}
	}
	if len(locked) != len(ordered) {
		return nil, gorm.ErrRecordNotFound
	}
	return locked, nil
}

// ensureSeriesForResource resolves the id and creator result without retaining
// a row lock. Callers that already belong to another Series need the id first so
// they can lock source and destination together in canonical order.
func (ctx *MahresourcesContext) ensureSeriesForResource(tx *gorm.DB, slug string) (*models.Series, bool, error) {
	actor := ctx.actingUserIDPtr()
	var insertResult *gorm.DB
	switch ctx.Config.DbType {
	case constants.DbTypePosgres:
		insertResult = tx.Exec("INSERT INTO series (name, slug, meta, created_by_user_id, created_at, updated_at) VALUES (?, ?, '{}', ?, NOW(), NOW()) ON CONFLICT (slug) DO NOTHING", slug, slug, actor)
	default:
		insertResult = tx.Exec("INSERT OR IGNORE INTO series (name, slug, meta, created_by_user_id, created_at, updated_at) VALUES (?, ?, '{}', ?, datetime('now'), datetime('now'))", slug, slug, actor)
	}
	if insertResult.Error != nil {
		return nil, false, fmt.Errorf("failed to insert series: %w", insertResult.Error)
	}
	var series models.Series
	if err := tx.Where("slug = ?", slug).First(&series).Error; err != nil {
		return nil, false, fmt.Errorf("failed to fetch series with slug %q: %w", slug, err)
	}
	return &series, insertResult.RowsAffected > 0, nil
}

// GetOrCreateSeriesForResource handles the concurrent-safe series assignment
// during resource creation. Returns the series and whether this resource is
// the series creator (should donate all meta to series).
func (ctx *MahresourcesContext) GetOrCreateSeriesForResource(tx *gorm.DB, slug string) (*models.Series, bool, error) {
	series, isCreator, err := ctx.ensureSeriesForResource(tx, slug)
	if err != nil {
		return nil, false, err
	}
	locked, err := lockSeriesRowsForWrite(tx, series.ID)
	if err != nil {
		return nil, false, fmt.Errorf("failed to lock series with slug %q: %w", slug, err)
	}
	return locked[series.ID], isCreator, nil
}

// AssignResourceToSeries assigns a resource to a series during creation.
// If isCreator is true, the resource donates all its meta to the series.
// If false, it computes OwnMeta as the diff from series meta.
func (ctx *MahresourcesContext) AssignResourceToSeries(tx *gorm.DB, resource *models.Resource, series *models.Series, isCreator bool) error {
	if isCreator {
		// Optimistic update: only claim creator if meta is still empty.
		// This prevents two concurrent requests from both becoming "creator"
		// and overwriting each other's meta.
		result := tx.Model(&models.Series{}).
			Where("id = ? AND (meta = '{}' OR meta IS NULL OR meta = 'null')", series.ID).
			Update("meta", resource.Meta)
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected > 0 {
			// Successfully claimed creator role
			series.Meta = resource.Meta
			resource.OwnMeta = types.JSON("{}")
		} else {
			// Another request already claimed creator; refetch under the same lock
			// used by metadata patches and act as joiner.
			if err := seriesWriteQuery(tx).First(series, series.ID).Error; err != nil {
				return err
			}
			isCreator = false
		}
	}

	if !isCreator {
		// Compute OwnMeta from what the resource submitted, then persist the
		// effective value immediately. A resource joining a series with {} must
		// inherit the series metadata now, not only after a later series edit.
		ownMeta, err := computeOwnMeta(resource.Meta, series.Meta)
		if err != nil {
			return err
		}
		resource.OwnMeta = ownMeta
		effectiveMeta, err := mergeMeta(series.Meta, ownMeta)
		if err != nil {
			return err
		}
		resource.Meta = effectiveMeta
	}

	seriesID := series.ID
	result := tx.Model(&models.Resource{}).
		Where("id = ?", resource.ID).
		Updates(map[string]interface{}{
			"series_id": seriesID,
			"own_meta":  resource.OwnMeta,
			"meta":      resource.Meta,
		})
	if result.Error != nil {
		return result.Error
	}
	// Update through a detached model: callers editing an existing Resource may
	// still carry its preloaded old Series, and GORM's association callbacks can
	// otherwise replay that stale foreign key over the requested membership.
	resource.SeriesID = &seriesID
	resource.Series = series
	return nil
}

// mergeMeta merges base (series) meta with overlay (resource own) meta.
// Overlay values win on conflict. Returns the merged JSON.
func mergeMeta(base, overlay types.JSON) (types.JSON, error) {
	baseMap := make(map[string]interface{})
	overlayMap := make(map[string]interface{})

	if len(base) > 0 && string(base) != "null" {
		if err := json.Unmarshal(base, &baseMap); err != nil {
			return nil, fmt.Errorf("failed to unmarshal base meta: %w", err)
		}
	}

	if len(overlay) > 0 && string(overlay) != "null" {
		if err := json.Unmarshal(overlay, &overlayMap); err != nil {
			return nil, fmt.Errorf("failed to unmarshal overlay meta: %w", err)
		}
	}

	// Merge: start with base, overlay wins.
	// A nil value in overlay means "remove this key" (explicit null override).
	for k, v := range overlayMap {
		if v == nil {
			delete(baseMap, k)
		} else {
			baseMap[k] = v
		}
	}

	result, err := json.Marshal(baseMap)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal merged meta: %w", err)
	}

	return types.JSON(result), nil
}

// computeOwnMeta computes the resource's own meta: keys where the resource
// value differs from the series, plus keys not present in the series.
// When recordRemovals is true, series keys absent from the resource are
// recorded as explicit nil (null) overrides so that mergeMeta will delete
// them. This should only be set when the caller knows the resource meta
// was explicitly authored by the user (e.g. an edit), not when computing
// a delta during a series assignment or move.
func computeOwnMeta(resourceMeta, seriesMeta types.JSON, recordRemovals ...bool) (types.JSON, error) {
	resourceMap := make(map[string]interface{})
	seriesMap := make(map[string]interface{})

	if len(resourceMeta) > 0 && string(resourceMeta) != "null" {
		if err := json.Unmarshal(resourceMeta, &resourceMap); err != nil {
			return nil, fmt.Errorf("failed to unmarshal resource meta: %w", err)
		}
	}

	if len(seriesMeta) > 0 && string(seriesMeta) != "null" {
		if err := json.Unmarshal(seriesMeta, &seriesMap); err != nil {
			return nil, fmt.Errorf("failed to unmarshal series meta: %w", err)
		}
	}

	ownMap := make(map[string]interface{})
	for k, v := range resourceMap {
		seriesVal, exists := seriesMap[k]
		if !exists {
			ownMap[k] = v
			continue
		}
		// Compare via JSON marshaling for deep equality
		vJSON, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal resource meta value for key %q: %w", k, err)
		}
		sJSON, err := json.Marshal(seriesVal)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal series meta value for key %q: %w", k, err)
		}
		if string(vJSON) != string(sJSON) {
			ownMap[k] = v
		}
	}

	// Record explicit null overrides for series keys that were
	// intentionally removed from the resource (present in series but
	// absent from resource). Only when the caller signals that the
	// resource meta was explicitly authored by the user.
	if len(recordRemovals) > 0 && recordRemovals[0] {
		for k := range seriesMap {
			if _, inResource := resourceMap[k]; !inResource {
				ownMap[k] = nil
			}
		}
	}

	result, err := json.Marshal(ownMap)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal own meta: %w", err)
	}

	return types.JSON(result), nil
}
