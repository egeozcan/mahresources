package application_context

import (
	"encoding/json"
	"errors"
	"fmt"

	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/models/types"
)

func (ctx *MahresourcesContext) MergeTags(winnerId uint, loserIds []uint) error {
	if len(loserIds) == 0 {
		// Finding 92: "losers" is merge-implementation vocabulary. The wording
		// keeps "is required" because api_handlers.statusCodeForError reads that
		// phrase to answer 400 rather than 500.
		return errors.New("at least one tag to merge is required")
	}

	for _, id := range loserIds {
		if id == 0 {
			return errors.New("invalid tag ID")
		}
		if id == winnerId {
			return errors.New("winner cannot also be the loser")
		}
	}

	if winnerId == 0 {
		return errors.New("invalid winner ID")
	}

	var deleteEffects []tagDeleteEffect

	err := ctx.WithTransaction(func(altCtx *MahresourcesContext) error {
		// Lock the losers (ascending) before their links are transferred and
		// cleaned, so a writer holding one of them FOR KEY SHARE commits its
		// link first and the transfer sees it. No-op on SQLite.
		if _, err := lockIDs(altCtx.db, &models.Tag{}, loserIds); err != nil {
			return err
		}
		var losers []*models.Tag
		if err := altCtx.db.Find(&losers, &loserIds).Error; err != nil {
			return err
		}
		if len(losers) != len(loserIds) {
			return errors.New("one or more loser tags not found")
		}

		var winner models.Tag
		if err := altCtx.db.First(&winner, winnerId).Error; err != nil {
			return err
		}

		// Transfer resource_tags
		if err := altCtx.db.Exec(
			"INSERT INTO resource_tags (resource_id, tag_id) SELECT resource_id, ? FROM resource_tags WHERE tag_id IN ? ON CONFLICT DO NOTHING",
			winnerId, loserIds,
		).Error; err != nil {
			return err
		}

		// Transfer note_tags
		if err := altCtx.db.Exec(
			"INSERT INTO note_tags (note_id, tag_id) SELECT note_id, ? FROM note_tags WHERE tag_id IN ? ON CONFLICT DO NOTHING",
			winnerId, loserIds,
		).Error; err != nil {
			return err
		}

		// Transfer group_tags
		if err := altCtx.db.Exec(
			"INSERT INTO group_tags (group_id, tag_id) SELECT group_id, ? FROM group_tags WHERE tag_id IN ? ON CONFLICT DO NOTHING",
			winnerId, loserIds,
		).Error; err != nil {
			return err
		}

		// Merge each loser's meta into winner (winner keys take precedence on conflict)
		for _, loser := range losers {
			switch altCtx.Config.DbType {
			case constants.DbTypePosgres:
				if err := altCtx.db.Exec(
					`UPDATE tags SET meta = coalesce(nullif((SELECT meta FROM tags WHERE id = ?), 'null'::jsonb), '{}'::jsonb) || coalesce(nullif(meta, 'null'::jsonb), '{}'::jsonb) WHERE id = ?`,
					loser.ID, winnerId,
				).Error; err != nil {
					return err
				}
			case constants.DbTypeSqlite:
				if err := altCtx.db.Exec(
					`UPDATE tags SET meta = json_patch(coalesce(nullif((SELECT meta FROM tags WHERE id = ?), 'null'), '{}'), coalesce(nullif(meta, 'null'), '{}')) WHERE id = ?`,
					loser.ID, winnerId,
				).Error; err != nil {
					return err
				}
			default:
				return errors.New("db doesn't support merging meta")
			}
		}

		// Build backup data
		backups := make(map[string]types.JSON)
		for _, loser := range losers {
			backupData, err := json.Marshal(loser)
			if err != nil {
				return err
			}
			backups[fmt.Sprintf("tag_%v", loser.ID)] = backupData
		}

		backupObj := map[string]any{"backups": backups}
		backupsBytes, err := json.Marshal(&backupObj)
		if err != nil {
			return err
		}

		// Save backups to winner's meta (DB-specific)
		switch altCtx.Config.DbType {
		case constants.DbTypePosgres:
			if err := altCtx.db.Exec(
				"UPDATE tags SET meta = COALESCE(nullif(meta, 'null'::jsonb), '{}'::jsonb) || ? WHERE id = ?",
				backupsBytes, winner.ID,
			).Error; err != nil {
				return err
			}
		case constants.DbTypeSqlite:
			if err := altCtx.db.Exec(
				"UPDATE tags SET meta = json_patch(COALESCE(nullif(meta, 'null'), '{}'), ?) WHERE id = ?",
				string(backupsBytes), winner.ID,
			).Error; err != nil {
				return err
			}
		default:
			return errors.New("db doesn't support merging meta")
		}

		// Log the merge operation
		altCtx.Logger().Info(models.LogActionUpdate, "tag", &winner.ID, winner.Name, fmt.Sprintf("Merged %d tags into this tag", len(losers)), nil)

		// Delete losers. Split like the group path so the after-hooks land past
		// the commit: DeleteTag would emit them from inside this transaction,
		// telling a plugin a tag is gone before the commit that might roll back.
		for _, loser := range losers {
			if err := altCtx.prepareTagDelete(loser.ID); err != nil {
				return err
			}
			effect, err := altCtx.deleteTagInTransaction(loser.ID)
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

	ctx.emitTagDeleteEffects(deleteEffects)
	ctx.InvalidateSearchCacheByType(EntityTypeTag)
	return nil
}

func (ctx *MahresourcesContext) BulkDeleteTags(query *query_models.BulkQuery) error {
	if err := requireIDs(query.ID, "tag"); err != nil {
		return err
	}

	var deleteEffects []tagDeleteEffect

	err := ctx.WithTransaction(func(altCtx *MahresourcesContext) error {
		// Ascending row locks up front: the loop below runs in request order.
		if _, err := lockIDs(altCtx.db, &models.Tag{}, query.ID); err != nil {
			return err
		}
		for _, id := range query.ID {
			if err := altCtx.prepareTagDelete(id); err != nil {
				return err
			}
			effect, err := altCtx.deleteTagInTransaction(id)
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

	ctx.emitTagDeleteEffects(deleteEffects)
	return nil
}
