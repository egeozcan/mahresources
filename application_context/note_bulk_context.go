package application_context

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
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

	// Verify all note IDs exist
	var count int64
	if err := ctx.db.Model(&models.Note{}).Where("id IN ?", query.ID).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(deduplicateUints(query.ID)) {
		return fmt.Errorf("one or more notes not found")
	}

	var note models.Note
	var expr clause.Expr

	if ctx.Config.DbType == constants.DbTypePosgres {
		expr = gorm.Expr("meta || ?", query.Meta)
	} else {
		expr = gorm.Expr("json_patch(meta, ?)", query.Meta)
	}

	return ctx.db.
		Model(&note).
		Where("id in ?", query.ID).
		Update("Meta", expr).Error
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
		// Ascending row locks up front: the loop below runs in request order.
		if _, err := lockIDs(altCtx.db, &models.Note{}, query.ID); err != nil {
			return err
		}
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
		return nil
	})
	if err != nil {
		return err
	}

	ctx.emitNoteDeleteEffects(deleteEffects)
	return nil
}
