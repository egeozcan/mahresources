package application_context

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/schemaconcrete"
)

func (ctx *MahresourcesContext) BulkAddTagsToNotes(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one note ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one tag is required")
	}

	uniqueEditedIds := deduplicateUints(query.EditedId)

	uniqueNoteIds := deduplicateUints(query.ID)

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Verify all note IDs exist
		var noteCount int64
		if err := tx.Model(&models.Note{}).Where("id IN ?", uniqueNoteIds).Count(&noteCount).Error; err != nil {
			return err
		}
		if int(noteCount) != len(uniqueNoteIds) {
			return fmt.Errorf("one or more notes not found")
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
				"INSERT INTO note_tags (note_id, tag_id) SELECT id, ? FROM notes WHERE id IN ? ON CONFLICT DO NOTHING",
				tagID, query.ID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return ctx.invalidateAfterTagAssociation(EntityTypeNote, err)
}

func (ctx *MahresourcesContext) BulkRemoveTagsFromNotes(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one note ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one tag is required")
	}

	uniqueNoteIds := deduplicateUints(query.ID)
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// RBAC: verify all note IDs are visible (the scope callback filters this
		// Count) so a group-limited principal cannot strip tags from out-of-subtree
		// notes via the raw DELETE below.
		var noteCount int64
		if err := tx.Model(&models.Note{}).Where("id IN ?", uniqueNoteIds).Count(&noteCount).Error; err != nil {
			return err
		}
		if int(noteCount) != len(uniqueNoteIds) {
			return fmt.Errorf("one or more notes not found")
		}
		return tx.Exec(
			"DELETE FROM note_tags WHERE note_id IN ? AND tag_id IN ?",
			query.ID, query.EditedId,
		).Error
	})
	return ctx.invalidateAfterTagAssociation(EntityTypeNote, err)
}

func (ctx *MahresourcesContext) BulkAddGroupsToNotes(query *query_models.BulkEditQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one note ID is required")
	}
	if len(query.EditedId) == 0 {
		return fmt.Errorf("at least one group ID is required")
	}

	uniqueEditedIds := deduplicateUints(query.EditedId)
	uniqueNoteIds := deduplicateUints(query.ID)

	return ctx.db.Transaction(func(tx *gorm.DB) error {
		// RBAC: verify target notes are visible (scope callback filters this Count).
		var noteCount int64
		if err := tx.Model(&models.Note{}).Where("id IN ?", uniqueNoteIds).Count(&noteCount).Error; err != nil {
			return err
		}
		if int(noteCount) != len(uniqueNoteIds) {
			return fmt.Errorf("one or more notes not found")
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
				"INSERT INTO groups_related_notes (note_id, group_id) SELECT id, ? FROM notes WHERE id IN ? ON CONFLICT DO NOTHING",
				groupID, query.ID,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (ctx *MahresourcesContext) BulkAddMetaToNotes(query *query_models.BulkEditMetaQuery) error {
	if len(query.ID) == 0 {
		return fmt.Errorf("at least one note ID is required")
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
			type noteTypeRow struct {
				ID         uint
				Name       string
				NoteTypeId *uint
				Meta       types.JSON
			}
			var discovered []noteTypeRow
			if err := tx.Model(&models.Note{}).Select("id", "note_type_id").Where("id IN ?", uniqueIDs).Order("id ASC").Find(&discovered).Error; err != nil {
				return err
			}
			if len(discovered) != len(uniqueIDs) {
				return fmt.Errorf("one or more notes not found")
			}
			discoveredNT := make(map[uint]*uint, len(discovered))
			ntIDs := make([]uint, 0, len(discovered))
			for _, row := range discovered {
				discoveredNT[row.ID] = row.NoteTypeId
				if row.NoteTypeId != nil && *row.NoteTypeId != 0 {
					ntIDs = append(ntIDs, *row.NoteTypeId)
				}
			}

			// Step 2: Lock distinct NoteTypes FOR SHARE ascending before locking Notes.
			lockedTypes, err := lockCarriersForShareTx(tx, models.TemplateCarrierNoteType, ntIDs)
			if err != nil {
				return err
			}

			// Step 5: Lock target Notes FOR UPDATE ascending on Postgres and verify no carrier drift.
			q := tx.Model(&models.Note{}).Select("id", "note_type_id").Where("id IN ?", uniqueIDs).Order("id ASC")
			if tx.Dialector.Name() == "postgres" {
				q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
			}
			var locked []noteTypeRow
			if err := q.Find(&locked).Error; err != nil {
				return err
			}
			if len(locked) != len(uniqueIDs) {
				return fmt.Errorf("one or more notes not found")
			}
			for _, row := range locked {
				if !sameOptionalUint(row.NoteTypeId, discoveredNT[row.ID]) {
					return errConcreteLockDrift
				}
			}

			isPG := ctx.Config.DbType == constants.DbTypePosgres
			mergeSQL, extra := metaMergeExpr(isPG, "meta", nullValuedMetaKeys(query.Meta))
			args := append([]any{query.Meta}, extra...)
			if err := tx.Model(&models.Note{}).Where("id IN ?", uniqueIDs).Update("Meta", gorm.Expr(mergeSQL, args...)).Error; err != nil {
				return err
			}

			if len(lockedTypes) > 0 {
				var updated []noteTypeRow
				if err := tx.Model(&models.Note{}).Select("id", "name", "note_type_id", "meta").Where("id IN ?", uniqueIDs).Order("id ASC").Find(&updated).Error; err != nil {
					return err
				}
				var entityViolations []schemaconcrete.EntityViolation
				for _, row := range updated {
					if row.NoteTypeId == nil || *row.NoteTypeId == 0 {
						continue
					}
					nt, ok := lockedTypes[*row.NoteTypeId]
					if !ok {
						continue
					}
					if vErr := ctx.validateMetaAgainstLockedCarrier(nt, models.TemplateCarrierNoteType, models.SchemaEntityNote, row.ID, row.Meta); vErr != nil {
						var ve *schemaconcrete.ViolationError
						if errors.As(vErr, &ve) {
							entityViolations = append(entityViolations, schemaconcrete.EntityViolation{
								EntityType: models.SchemaEntityNote,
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
						EntityType:       models.SchemaEntityNote,
						EntityViolations: entityViolations,
					}
				}
			}

			// Step 6: Clear schema conflicts for all updated notes.
			return clearEntitySchemaConflictsTx(tx, models.SchemaEntityNote, uniqueIDs)
		})
		if !errors.Is(err, errConcreteLockDrift) {
			break
		}
	}
	return err
}

func (ctx *MahresourcesContext) BulkDeleteNotes(query *query_models.BulkQuery) error {
	var deleteEffects []noteDeleteEffect

	err := ctx.WithTransaction(func(altCtx *MahresourcesContext) error {
		// As in DeleteNote: judge every target against the current subtree.
		rescoped, err := altCtx.rescopeTx(altCtx.db)
		if err != nil {
			return err
		}
		altCtx.db = rescoped
		for _, id := range query.ID {
			if err := altCtx.prepareNoteDelete(id); err != nil {
				return err
			}
			effect, err := altCtx.deleteNoteInTransaction(id)
			if err != nil {
				return err
			}
			deleteEffects = append(deleteEffects, effect)
		}
		if err := clearEntitySchemaConflictsTx(altCtx.db, models.SchemaEntityNote, query.ID); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}

	ctx.emitNoteDeleteEffects(deleteEffects)
	return nil
}
