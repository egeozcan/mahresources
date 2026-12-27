package application_context

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/types"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type EntityWriter[T contracts.BasicEntityReader] struct {
	ctx *MahresourcesContext
}

func NewEntityWriter[T contracts.BasicEntityReader](ctx *MahresourcesContext) *EntityWriter[T] {
	return &EntityWriter[T]{ctx: ctx}
}

// Exists reports whether the entity is visible to this context, which for a
// principal-scoped context applies its subtree confinement. It returns
// gorm.ErrRecordNotFound when it is not.
func (w *EntityWriter[T]) Exists(id uint) error {
	var count int64
	if err := w.ctx.db.Model(new(T)).Where("id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (w *EntityWriter[T]) UpdateName(id uint, name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("name must not be empty")
	}
	if err := ValidateEntityName(name, "entity"); err != nil {
		return err
	}
	entity := new(T)
	result := w.ctx.db.Model(entity).Where("id = ?", id).Update("name", name)
	if result.Error != nil {
		// The inline rename editor shows this text to the user, so the driver's
		// "UNIQUE constraint failed: tags.name" must not be what it gets.
		return friendlyUniqueNameError(modelLabel(w.ctx.db, entity), name, result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (w *EntityWriter[T]) UpdateDescription(id uint, description string) error {
	entity := new(T)

	// Detect table name for entity-specific behavior
	stmt := &gorm.Statement{DB: w.ctx.db}
	_ = stmt.Parse(entity)
	tableName := stmt.Table

	err := w.ctx.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(entity).Where("id = ?", id).Update("description", description)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}

		// If this is a Note, sync description to the text block it mirrors (the
		// first one with text, descriptionSourceTextBlockTx) so that subsequent
		// block operations (which sync block -> description) don't overwrite the
		// new description with stale block content.
		if tableName == "notes" {
			source, _, err := descriptionSourceTextBlockTx(tx, id)
			if err != nil {
				return err
			}
			if source != nil {
				content, _ := json.Marshal(map[string]string{"text": description})
				if err := tx.Table("note_blocks").Where("id = ?", source.ID).
					Update("content", content).Error; err != nil {
					return err
				}
				// Cleared, the block stops being the source: the description follows
				// the next text block with text, as the next block save would make it.
				if err := syncFirstTextBlockToDescriptionTx(tx, id); err != nil {
					return err
				}
			}
		}

		return nil
	})

	if err != nil {
		return err
	}

	// Sync @-mentions after successful commit
	switch tableName {
	case "notes":
		var note models.Note
		if e := w.ctx.db.First(&note, id).Error; e == nil {
			w.ctx.syncMentionsForNote(&note)
		}
	case "groups":
		var group models.Group
		if e := w.ctx.db.First(&group, id).Error; e == nil {
			w.ctx.syncMentionsForGroup(&group)
		}
	case "resources":
		var resource models.Resource
		if e := w.ctx.db.First(&resource, id).Error; e == nil {
			w.ctx.syncMentionsForResource(&resource)
		}
	}

	return nil
}

// UpdateMetaAtPath sets a single value at a dot-notation path in the entity's
// Meta column, creating intermediate objects as needed and preserving sibling
// fields at every level. Uses a transaction with row-level locking (Postgres
// FOR UPDATE, SQLite implicit write lock) to prevent concurrent clobber.
// Behavior is identical on both databases — null stores JSON null, intermediate
// scalars/arrays are overwritten to objects.
func (w *EntityWriter[T]) UpdateMetaAtPath(id uint, path string, value json.RawMessage) (json.RawMessage, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("path must not be empty")
	}
	parts := strings.Split(path, ".")
	for _, p := range parts {
		if p == "" {
			return nil, fmt.Errorf("invalid path %q: empty segment", path)
		}
	}
	if !json.Valid(value) {
		return nil, fmt.Errorf("value is not valid JSON")
	}

	entity := new(T)
	stmt := &gorm.Statement{DB: w.ctx.db}
	_ = stmt.Parse(entity)
	tableName := stmt.Table

	var newVal any
	valDec := json.NewDecoder(bytes.NewReader(value))
	valDec.UseNumber()
	if err := valDec.Decode(&newVal); err != nil {
		return nil, fmt.Errorf("invalid value JSON: %w", err)
	}

	carrierType, entityType := metaTargetCarrierAndEntity(tableName)
	isPG := w.ctx.db.Dialector.Name() == "postgres"

	// Serialize concurrent writes to the same row while obeying the global
	// Postgres lock order (Carrier FOR SHARE -> Series FOR UPDATE -> Entity FOR UPDATE -> SchemaConflict).
	// Postgres: GORM transaction with outer drift-retry loop.
	// SQLite: dedicated connection with BEGIN IMMEDIATE to acquire the write lock up front.
	// Both run on w.ctx.db's handle, so its subtree scope travels with them,
	// without request cancellation (preventing a leaked SQLite write lock).
	db := w.ctx.db.WithContext(context.WithoutCancel(w.ctx.db.Statement.Context))

	if !isPG {
		// SQLite path: use GORM Transaction so nested saves/deletes (and nested
		// mah.db.transaction calls) participate cleanly via savepoints rather
		// than colliding with GORM's default single-statement transaction.
		// Production SQLite handles open with models.SQLiteDriverName which
		// already begins write transactions with BEGIN IMMEDIATE.
		var updatedJSON json.RawMessage
		err := db.Transaction(func(tx *gorm.DB) error {
			var txErr error
			updatedJSON, txErr = w.lockedMetaPathWrite(tx, tableName, carrierType, entityType, id, parts, newVal, false, nil, nil)
			return txErr
		})
		if err != nil {
			return nil, err
		}
		return updatedJSON, nil
	}

	// Postgres path: outer drift-retry loop with scoped GORM pre-tx discovery.
	for attempt := 0; attempt < 4; attempt++ {
		candCarrierID, candSeriesID, discErr := discoverMetaTargetCandidates[T](db, tableName, id)
		if discErr != nil {
			return nil, discErr
		}
		var updatedJSON json.RawMessage
		err := db.Transaction(func(tx *gorm.DB) error {
			var txErr error
			updatedJSON, txErr = w.lockedMetaPathWrite(tx, tableName, carrierType, entityType, id, parts, newVal, true, candCarrierID, candSeriesID)
			return txErr
		})
		if errors.Is(err, errConcreteLockDrift) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return updatedJSON, nil
	}
	return nil, errConcreteLockDrift
}

func metaTargetCarrierAndEntity(tableName string) (carrierType, entityType string) {
	switch tableName {
	case "groups":
		return models.TemplateCarrierCategory, models.SchemaEntityGroup
	case "resources":
		return models.TemplateCarrierResourceCategory, models.SchemaEntityResource
	case "notes":
		return models.TemplateCarrierNoteType, models.SchemaEntityNote
	default:
		return "", ""
	}
}

// discoverMetaTargetCandidates reads an entity's current carrier and series IDs
// through GORM (so the subtree scope callback confines out-of-subtree rows!).
func discoverMetaTargetCandidates[T contracts.BasicEntityReader](db *gorm.DB, tableName string, id uint) (*uint, *uint, error) {
	switch tableName {
	case "groups":
		var rows []models.Group
		if err := db.Model(new(T)).Select("id", "category_id").Where("id = ?", id).Find(&rows).Error; err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			return nil, nil, gorm.ErrRecordNotFound
		}
		return rows[0].CategoryId, nil, nil
	case "resources":
		var rows []models.Resource
		if err := db.Model(new(T)).Select("id", "resource_category_id", "series_id").Where("id = ?", id).Find(&rows).Error; err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			return nil, nil, gorm.ErrRecordNotFound
		}
		rcID := rows[0].ResourceCategoryId
		return &rcID, rows[0].SeriesID, nil
	case "notes":
		var rows []models.Note
		if err := db.Model(new(T)).Select("id", "note_type_id").Where("id = ?", id).Find(&rows).Error; err != nil {
			return nil, nil, err
		}
		if len(rows) == 0 {
			return nil, nil, gorm.ErrRecordNotFound
		}
		return rows[0].NoteTypeId, nil, nil
	default:
		return nil, nil, nil
	}
}

func (w *EntityWriter[T]) lockedMetaPathWrite(
	h *gorm.DB,
	tableName, carrierType, entityType string,
	id uint,
	parts []string,
	newVal any,
	isPG bool,
	candCarrierID *uint,
	candSeriesID *uint,
) (json.RawMessage, error) {
	// Step 2: on Postgres, lock candidate carrier FOR SHARE before Series/Entity.
	var lockedCarriers map[uint]carrierMetaSchema
	if isPG && carrierType != "" && candCarrierID != nil && *candCarrierID != 0 {
		var err error
		lockedCarriers, err = lockCarriersForShareTx(h, carrierType, []uint{*candCarrierID})
		if err != nil {
			return nil, err
		}
	}

	// Step 4: on Postgres, lock candidate Series FOR UPDATE before Entity.
	var lockedSeries map[uint]*models.Series
	if isPG && tableName == "resources" && candSeriesID != nil && *candSeriesID != 0 {
		var err error
		lockedSeries, err = lockSeriesRowsForWrite(h, *candSeriesID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	// Step 5: read & lock Entity FOR UPDATE through GORM (enforces subtree scope).
	var metaStr *string
	var liveCarrierID uint
	var liveSeriesID *uint
	q := h.Model(new(T)).Where("id = ?", id)
	if isPG {
		q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
	}
	switch tableName {
	case "groups":
		var rows []models.Group
		if err := q.Select("id", "category_id", "meta").Find(&rows).Error; err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, gorm.ErrRecordNotFound
		}
		if rows[0].CategoryId != nil {
			liveCarrierID = *rows[0].CategoryId
		}
		if len(rows[0].Meta) > 0 {
			s := string(rows[0].Meta)
			metaStr = &s
		}
	case "resources":
		var rows []models.Resource
		if err := q.Select("id", "resource_category_id", "series_id", "meta").Find(&rows).Error; err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, gorm.ErrRecordNotFound
		}
		liveCarrierID = rows[0].ResourceCategoryId
		liveSeriesID = rows[0].SeriesID
		if len(rows[0].Meta) > 0 {
			s := string(rows[0].Meta)
			metaStr = &s
		}
	case "notes":
		var rows []models.Note
		if err := q.Select("id", "note_type_id", "meta").Find(&rows).Error; err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, gorm.ErrRecordNotFound
		}
		if rows[0].NoteTypeId != nil {
			liveCarrierID = *rows[0].NoteTypeId
		}
		if len(rows[0].Meta) > 0 {
			s := string(rows[0].Meta)
			metaStr = &s
		}
	default:
		var metas []sql.NullString
		if err := q.Pluck("meta", &metas).Error; err != nil {
			return nil, err
		}
		if len(metas) == 0 {
			return nil, gorm.ErrRecordNotFound
		}
		if metas[0].Valid {
			metaStr = &metas[0].String
		}
	}

	// Verify carrier & series didn't drift on Postgres; on SQLite load carrier/series directly.
	var carrier carrierMetaSchema
	hasCarrier := false
	if carrierType != "" && liveCarrierID != 0 {
		if isPG {
			c, ok := lockedCarriers[liveCarrierID]
			if !ok {
				return nil, errConcreteLockDrift
			}
			carrier = c
			hasCarrier = true
		} else {
			lc, err := lockCarriersForShareTx(h, carrierType, []uint{liveCarrierID})
			if err != nil {
				return nil, err
			}
			if c, ok := lc[liveCarrierID]; ok {
				carrier = c
				hasCarrier = true
			}
		}
	}

	var seriesRow *models.Series
	if tableName == "resources" && liveSeriesID != nil && *liveSeriesID != 0 {
		if isPG {
			s, ok := lockedSeries[*liveSeriesID]
			if !ok {
				return nil, errConcreteLockDrift
			}
			seriesRow = s
		} else {
			var s models.Series
			if err := unscopedTx(h).First(&s, *liveSeriesID).Error; err == nil {
				seriesRow = &s
			}
		}
	}

	encoded, err := buildMergedMetaJSON(parts, newVal, metaStr)
	if err != nil {
		return nil, err
	}

	if hasCarrier {
		if err := w.ctx.validateMetaAgainstLockedCarrier(carrier, carrierType, entityType, id, encoded); err != nil {
			return nil, err
		}
	}

	now := time.Now()
	if tableName == "resources" && seriesRow != nil {
		ownMeta, err := computeOwnMeta(types.JSON(encoded), seriesRow.Meta, true)
		if err != nil {
			return nil, err
		}
		res := h.Exec("UPDATE resources SET meta = ?, own_meta = ?, updated_at = ? WHERE id = ?", string(encoded), string(ownMeta), now, id)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			return nil, gorm.ErrRecordNotFound
		}
	} else {
		res := h.Exec("UPDATE "+tableName+" SET meta = ?, updated_at = ? WHERE id = ?", string(encoded), now, id)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			return nil, gorm.ErrRecordNotFound
		}
	}

	// Step 6: clear any active schema conflict row on conforming update.
	if entityType != "" {
		if err := clearEntitySchemaConflictsTx(h, entityType, []uint{id}); err != nil {
			return nil, err
		}
	}
	return encoded, nil
}

func buildMergedMetaJSON(parts []string, newVal any, metaStr *string) (json.RawMessage, error) {
	var meta map[string]any
	if metaStr != nil && *metaStr != "" {
		dec := json.NewDecoder(strings.NewReader(*metaStr))
		dec.UseNumber()
		if err := dec.Decode(&meta); err != nil {
			return nil, fmt.Errorf("existing meta is corrupt JSON: %w", err)
		}
	}
	if meta == nil {
		meta = make(map[string]any)
	}

	setNestedValue(meta, parts, newVal)

	encoded, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

// mergeAndWrite parses the current meta, applies setNestedValue, and executes
// the caller-provided UPDATE statement with the encoded JSON, the new
// updated_at stamp, and the entity ID — in that parameter order.
func mergeAndWrite(exec func(string, ...any) (int64, error), updateSQL string, parts []string, newVal any, metaStr *string, id uint) (json.RawMessage, error) {
	encoded, err := buildMergedMetaJSON(parts, newVal, metaStr)
	if err != nil {
		return nil, err
	}

	// Stamp updated_at from Go's clock rather than SQL's CURRENT_TIMESTAMP.
	// SQLite renders that as whole-second UTC, while every other write path
	// stores GORM's nanosecond value — so a row edited in the same second it
	// was written came back with an UpdatedAt *earlier* than before. Anything
	// ordering by that column believed the edit was the older state; the
	// [reload] shortcode used it to discard freshly rendered content as stale.
	rows, err := exec(updateSQL, string(encoded), time.Now(), id)
	if err != nil {
		return nil, err
	}
	if rows == 0 {
		return nil, gorm.ErrRecordNotFound
	}

	return encoded, nil
}

// setNestedValue sets a value at a dot-notation path in a map,
// creating intermediate objects as needed and preserving siblings.
// If an intermediate key exists as a non-object (scalar, array), it is
// overwritten with an empty object so the deeper path can be created.
func setNestedValue(m map[string]any, parts []string, value any) {
	current := m
	for i, part := range parts {
		if i == len(parts)-1 {
			current[part] = value
			return
		}
		next, ok := current[part].(map[string]any)
		if !ok {
			next = make(map[string]any)
			current[part] = next
		}
		current = next
	}
}
