package application_context

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/auth"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/mrql"
)

func (ctx *MahresourcesContext) CreateOrUpdateNote(noteQuery *query_models.NoteEditor) (*models.Note, error) {
	prepared, err := ctx.prepareNoteWrite(noteQuery)
	if err != nil {
		return nil, err
	}
	return ctx.writeNote(noteQuery, prepared)
}

// noteWrite is what prepareNoteWrite resolved for writeNote.
type noteWrite struct{ noteTypeId, ownerId *uint }

// prepareNoteWrite is the part of CreateOrUpdateNote that runs before its
// transaction: it checks the request and runs before_note_create or
// before_note_update, applying the hook's changes to noteQuery. writeNote is
// the rest. A caller that writes the note inside a transaction of its own
// (CreateNoteApp) runs this first, outside it, so the hook never runs with that
// transaction open.
func (ctx *MahresourcesContext) prepareNoteWrite(noteQuery *query_models.NoteEditor) (noteWrite, error) {
	noteQuery.Name = strings.TrimSpace(noteQuery.Name)
	if noteQuery.Name == "" {
		return noteWrite{}, errors.New("note name needed")
	}

	if err := ValidateEntityName(noteQuery.Name, "note"); err != nil {
		return noteWrite{}, err
	}

	if noteQuery.Meta == "" {
		noteQuery.Meta = "{}"
	}

	if err := ValidateMeta(noteQuery.Meta); err != nil {
		return noteWrite{}, err
	}

	var noteTypeId *uint
	if noteQuery.NoteTypeId != 0 {
		var ntCheck models.NoteType
		if err := ctx.db.Select("id").First(&ntCheck, noteQuery.NoteTypeId).Error; err != nil {
			return noteWrite{}, errors.New("note type not found")
		}
		noteTypeId = &noteQuery.NoteTypeId
	}

	var ownerId *uint
	if noteQuery.OwnerId != 0 {
		if err := checkOwnerGroupExists(ctx.db, noteQuery.OwnerId); err != nil {
			return noteWrite{}, err
		}
		ownerId = &noteQuery.OwnerId
	}

	// A note a group-limited caller can see always has an owner inside its
	// subtree, so no owner on an update means clearing it, which would put
	// the note in nobody's subtree (#104).
	if noteQuery.ID != 0 && ownerId == nil && ctx.isScopedPrincipal() {
		return noteWrite{}, ErrScopedOwnerClear
	}

	// Determine hook event based on whether an ID was supplied.
	// Note: ID != 0 is treated as an update, but if the caller passes a
	// non-existent ID the DB lookup will fail later — the hook event may
	// not reflect the actual outcome.
	hookEvent := "before_note_create"
	if noteQuery.ID != 0 {
		hookEvent = "before_note_update"
	}
	hookData := map[string]any{
		"id":           float64(noteQuery.ID),
		"name":         noteQuery.Name,
		"description":  noteQuery.Description,
		"meta":         noteQuery.Meta,
		"note_type_id": float64(noteQuery.NoteTypeId),
		"owner_id":     float64(noteQuery.OwnerId),
	}
	hookData, hookErr := ctx.RunBeforePluginHooks(hookEvent, hookData)
	if hookErr != nil {
		return noteWrite{}, hookErr
	}
	if name, ok := hookData["name"].(string); ok {
		noteQuery.Name = name
	}
	if desc, ok := hookData["description"].(string); ok {
		noteQuery.Description = desc
	}
	if hMeta, ok := hookData["meta"].(string); ok {
		noteQuery.Meta = hMeta
	}
	return noteWrite{noteTypeId: noteTypeId, ownerId: ownerId}, nil
}

// writeNote is the part of CreateOrUpdateNote after its before-hook: the
// transaction, the log entry and the after-hook.
func (ctx *MahresourcesContext) writeNote(noteQuery *query_models.NoteEditor, prepared noteWrite) (*models.Note, error) {
	if noteQuery.Meta == "" {
		noteQuery.Meta = "{}"
	}
	if err := ValidateMeta(noteQuery.Meta); err != nil {
		return nil, err
	}
	var note models.Note
	noteTypeId, ownerId := prepared.noteTypeId, prepared.ownerId

	// db.Transaction rather than db.Begin: Begin returns ErrInvalidTransaction on
	// a handle that is already inside one, while Transaction issues a SAVEPOINT.
	// mah.db.transaction is the caller that needs this path to nest. See
	// CreateGroup for the one deliberate behaviour change — a panic now
	// propagates instead of being swallowed into a (nil, nil) return.
	if err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Placing a note in a group (a create with an owner, or an update that
		// changes or clears it) takes the group tree lock in shared mode, so a
		// group move, merge or delete in flight commits first and the checks
		// below see the tree it leaves. The stored owner is read without a row
		// lock, so the lock still comes before any row lock (see
		// group_tree_lock.go), and read again under it. A save that keeps the
		// owner takes no lock and writes no owner column, so it neither queues
		// behind a long delete or merge nor undoes the re-own one does. The
		// wait is bounded (ErrGroupTreeBusy).
		base := tx
		storedOwner := func() (*uint, error) {
			if noteQuery.ID == 0 {
				return nil, nil
			}
			var current struct{ OwnerId *uint }
			err := base.Raw("SELECT owner_id FROM notes WHERE id = ?", noteQuery.ID).Scan(&current).Error
			return current.OwnerId, err
		}
		stored, err := storedOwner()
		if err != nil {
			return err
		}
		ownerChanged := !sameOptionalUint(stored, ownerId)
		if ownerChanged {
			if err := ctx.lockGroupTreeSharedBounded(base); err != nil {
				return err
			}
			if stored, err = storedOwner(); err != nil {
				return err
			}
			ownerChanged = !sameOptionalUint(stored, ownerId)
		}

		// Judge the note and a new owner against the current tree, not the
		// request's allow-list snapshot, which can predate an admin moving
		// either out of the subtree. The owner check above ran on that
		// snapshot and before the lock, so it is repeated here for every
		// account: a group deleted while this waited is gone for an admin too,
		// and Postgres has no foreign key to refuse the dangling owner_id. The
		// account is re-read for every principal (see rescopeTx).
		if tx, err = ctx.rescopeTx(base); err != nil {
			return err
		}
		if ownerChanged && ownerId != nil {
			if err := checkOwnerGroupExists(tx, *ownerId); err != nil {
				return err
			}
		}
		// Step 2: Lock NoteType FOR SHARE and validate Meta against its concrete
		// schema BEFORE acquiring any Note row lock/write (universal lock order).
		if noteTypeId != nil && *noteTypeId != 0 {
			lockedTypes, err := lockCarriersForShareTx(tx, models.TemplateCarrierNoteType, []uint{*noteTypeId})
			if err != nil {
				return err
			}
			nt, exists := lockedTypes[*noteTypeId]
			if !exists {
				return errors.New("note type not found")
			}
			if err := ctx.validateMetaAgainstLockedCarrier(nt, models.TemplateCarrierNoteType, models.SchemaEntityNote, noteQuery.ID, []byte(noteQuery.Meta)); err != nil {
				return err
			}
		}
		if noteQuery.ID == 0 {

			note = models.Note{
				Name:        noteQuery.Name,
				Description: noteQuery.Description,
				Meta:        []byte(noteQuery.Meta),
				OwnerId:     ownerId,
				StartDate:   parseHTMLTime(noteQuery.StartDate),
				EndDate:     parseHTMLTime(noteQuery.EndDate),
				NoteTypeId:  noteTypeId,
			}

			if err := tx.Create(&note).Error; err != nil {
				if isForeignKeyError(err) {
					return errors.New("referenced note type or owner does not exist")
				}
				return err
			}

		} else {
			if err := tx.First(&note, noteQuery.ID).Error; err != nil {
				return err
			}

			note.Name = noteQuery.Name
			note.Description = noteQuery.Description
			note.Meta = []byte(noteQuery.Meta)
			note.StartDate = parseHTMLTime(noteQuery.StartDate)
			note.EndDate = parseHTMLTime(noteQuery.EndDate)
			note.NoteTypeId = noteTypeId

			save := tx
			if ownerChanged {
				note.OwnerId = ownerId
			} else {
				save = tx.Omit("OwnerId")
			}
			if err := saveExisting(save, &note); err != nil {
				if isForeignKeyError(err) {
					return errors.New("referenced note type or owner does not exist")
				}
				return err
			}
			if !ownerChanged {
				// The owner was read before the save, which may have waited on
				// the row behind a group delete that re-owned the note. The
				// save now holds the row, so read the owner it kept: the note
				// returned and the after-update hook report that one.
				var kept struct{ OwnerId *uint }
				if err := tx.Raw("SELECT owner_id FROM notes WHERE id = ?", note.ID).Scan(&kept).Error; err != nil {
					return err
				}
				note.OwnerId = kept.OwnerId
			}

			// The lists below come from the caller's scoped view, so groups and
			// resources it cannot see keep their links (see clearLinks).
			if err := ctx.clearLinks(tx, &note, "Groups", noteGroupsLink, note.ID); err != nil {
				return err
			}

			if err := tx.Model(&note).Association("Tags").Clear(); err != nil {
				return err
			}

			if err := ctx.clearLinks(tx, &note, "Resources", noteResourcesLink, note.ID); err != nil {
				return err
			}
		}

		if len(noteQuery.Groups) > 0 {
			if err := ValidateAssociationIDs[models.Group](tx, noteQuery.Groups, "groups"); err != nil {
				return err
			}
			groups := BuildAssociationSlice(noteQuery.Groups, GroupFromID)

			if createGroupsErr := appendLinks(tx, &note, "Groups", &groups); createGroupsErr != nil {
				return createGroupsErr
			}
		}

		if len(noteQuery.Resources) > 0 {
			if err := ValidateAssociationIDs[models.Resource](tx, noteQuery.Resources, "resources"); err != nil {
				return err
			}
			resources := BuildAssociationSlice(noteQuery.Resources, ResourceFromID)

			if createResourcesErr := appendLinks(tx, &note, "Resources", &resources); createResourcesErr != nil {
				return createResourcesErr
			}
		}

		if len(noteQuery.Tags) > 0 {
			if err := ValidateAssociationIDs[models.Tag](tx, noteQuery.Tags, "tags"); err != nil {
				return err
			}
			tags := BuildAssociationSlice(noteQuery.Tags, TagFromID)

			if createTagsErr := appendLinks(tx, &note, "Tags", &tags); createTagsErr != nil {
				return createTagsErr
			}
		}

		// Sync description to the text block it mirrors, if blocks exist (backward
		// compatibility): the first non-empty text block (descriptionSourceTextBlockTx).
		if noteQuery.ID != 0 {
			if source, _, err := descriptionSourceTextBlockTx(tx, note.ID); err == nil && source != nil {
				blocks := []models.NoteBlock{*source}
				content, _ := json.Marshal(map[string]string{"text": noteQuery.Description})
				// The error is logged rather than returned, keeping the existing
				// behaviour: this is a backward-compatibility sync, and failing a
				// note update because of it would be a worse answer. Logged
				// rather than discarded because of where this now runs — inside a
				// caller's transaction, a failed statement poisons the whole
				// transaction on Postgres, and the rollback that follows would
				// otherwise report only that the transaction could not commit,
				// with nothing anywhere naming the statement that broke it.
				if err := tx.Model(&blocks[0]).Update("content", content).Error; err != nil {
					log.Printf("[note] syncing description to the first text block of note %d failed: %v", note.ID, err)
				} else if err := syncFirstTextBlockToDescriptionTx(tx, note.ID); err != nil {
					// Cleared, the block stops being the source: the description
					// follows the next text block with text, as the next block save
					// would make it, so saving this form again cannot blank that block.
					log.Printf("[note] re-syncing the description of note %d failed: %v", note.ID, err)
				} else if err := tx.Model(&models.Note{}).Select("description").Where("id = ?", note.ID).Scan(&note.Description).Error; err != nil {
					log.Printf("[note] reading back the description of note %d failed: %v", note.ID, err)
				}
			}
		}

		// Step 6: Clear any existing concrete schema conflict once the note update succeeds.
		if noteQuery.ID != 0 {
			if err := clearEntitySchemaConflictsTx(tx, models.SchemaEntityNote, []uint{note.ID}); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		return nil, err
	}

	ctx.syncMentionsForNote(&note)

	if noteQuery.ID == 0 {
		ctx.Logger().Info(models.LogActionCreate, "note", &note.ID, note.Name, "Created note", nil)
	} else {
		ctx.Logger().Info(models.LogActionUpdate, "note", &note.ID, note.Name, "Updated note", nil)
	}

	afterEvent := "after_note_create"
	if noteQuery.ID != 0 {
		afterEvent = "after_note_update"
	}
	ctx.RunAfterPluginHooks(afterEvent, map[string]any{
		"id":           float64(note.ID),
		"name":         note.Name,
		"description":  note.Description,
		"meta":         string(note.Meta),
		"note_type_id": hookID(note.NoteTypeId),
		"owner_id":     hookID(note.OwnerId),
	})

	ctx.InvalidateSearchCacheByType(EntityTypeNote)
	return &note, nil
}

// checkOwnerGroupExists answers "owner group not found" when no group has id,
// and returns any other failure of the lookup as itself. An id above
// math.MaxInt64 fits a uint but no BIGINT column, so no group can have it; it
// is not queried, because Postgres would fail to encode it.
func checkOwnerGroupExists(db *gorm.DB, id uint) error {
	if uint64(id) > math.MaxInt64 {
		return errors.New("owner group not found")
	}
	var ownerCheck models.Group
	if err := db.Select("id").First(&ownerCheck, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("owner group not found")
		}
		return err
	}
	return nil
}

func (ctx *MahresourcesContext) GetNote(id uint) (*models.Note, error) {
	var note models.Note

	return &note, ctx.db.Preload(clause.Associations).
		Preload("Groups.Category").
		Preload("Resources.ResourceCategory").
		Preload("Owner.Category").
		Preload("Owner.Owner").
		Preload("Owner.Owner.Category").
		Preload("Blocks", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC, id ASC")
		}).
		First(&note, id).Error
}

func (ctx *MahresourcesContext) GetNotes(offset, maxResults int, query *query_models.NoteQuery) ([]models.Note, error) {
	return withMRQLFilterBound(ctx, mrql.EntityNote, query.MRQL, func(ctx *MahresourcesContext) ([]models.Note, error) {
		return ctx.getNotes(offset, maxResults, query)
	})
}

func (ctx *MahresourcesContext) getNotes(offset, maxResults int, query *query_models.NoteQuery) ([]models.Note, error) {
	var notes []models.Note
	noteScope := database_scopes.NoteQuery(query, false, ctx.db, ctx.listVisibility())

	db := ctx.db.Scopes(noteScope)
	db, err := ctx.applyMRQLFilter(db, mrql.EntityNote, query.MRQL)
	if err != nil {
		return nil, err
	}

	return notes, db.Limit(maxResults).Offset(offset).
		Preload("Tags").
		Preload("NoteType").
		Preload("Owner.Category").
		Preload("Owner.Owner").
		Preload("Owner.Owner.Category").
		Find(&notes).Error
}

func (ctx *MahresourcesContext) GetNotesWithIds(ids *[]uint) ([]*models.Note, error) {
	var notes []*models.Note

	if len(*ids) == 0 {
		return notes, nil
	}

	return notes, ctx.db.Find(&notes, ids).Error
}

func (ctx *MahresourcesContext) GetNoteCount(query *query_models.NoteQuery) (int64, error) {
	return withMRQLFilterBound(ctx, mrql.EntityNote, query.MRQL, func(ctx *MahresourcesContext) (int64, error) {
		return ctx.getNoteCount(query)
	})
}

func (ctx *MahresourcesContext) getNoteCount(query *query_models.NoteQuery) (int64, error) {
	var note models.Note
	var count int64

	db := ctx.db.Scopes(database_scopes.NoteQuery(query, true, ctx.db, ctx.listVisibility())).Model(&note)
	db, err := ctx.applyMRQLFilter(db, mrql.EntityNote, query.MRQL)
	if err != nil {
		return 0, err
	}

	return count, db.Count(&count).Error
}

func (ctx *MahresourcesContext) GetPopularNoteTags(query *query_models.NoteQuery) ([]PopularTag, error) {
	return withMRQLFilterBound(ctx, mrql.EntityNote, query.MRQL, func(ctx *MahresourcesContext) ([]PopularTag, error) {
		return ctx.getPopularNoteTags(query)
	})
}

func (ctx *MahresourcesContext) getPopularNoteTags(query *query_models.NoteQuery) ([]PopularTag, error) {
	var res []PopularTag

	db := ctx.db.Model(&models.Note{}).
		Scopes(database_scopes.NoteQuery(query, true, ctx.db, ctx.listVisibility())).
		Joins("INNER JOIN note_tags pt ON pt.note_id = notes.id").
		Joins("INNER JOIN tags t ON t.id = pt.tag_id").
		Select("t.id AS id, t.name AS name, count(*) AS count").
		Group("t.id, t.name").
		Order("count DESC").
		Limit(20)

	db, err := ctx.applyMRQLFilter(db, mrql.EntityNote, query.MRQL)
	if err != nil {
		return nil, err
	}

	// Model and Find, not Table and Scan: Scan runs GORM's Row chain, and Find into
	// PopularTag without a Model names the table popular_tags. Either way the
	// subtree scope callback never matched, so a scoped user saw tags from
	// outside their subtree.
	return res, db.Find(&res).Error
}

// noteDeleteEffect is the after-commit payload for one deleted note, mirroring
// groupDeleteEffect.
type noteDeleteEffect struct {
	TaxonomyID, OwnerID float64
	ID                  uint
	Name                string
	StrippedNoteIDs     []uint
}

// prepareNoteDelete runs the before-delete hook, giving a plugin its veto.
func (ctx *MahresourcesContext) prepareNoteDelete(noteID uint) error {
	_, err := ctx.RunBeforePluginHooks("before_note_delete", map[string]any{"id": float64(noteID)})
	return err
}

// deleteNoteInTransaction performs only the database work and returns the effect
// payload to emit once the owning transaction has committed.
func (ctx *MahresourcesContext) deleteNoteInTransaction(noteID uint) (noteDeleteEffect, error) {
	// Load note name before deletion for audit log
	var note models.Note
	if err := ctx.db.First(&note, noteID).Error; err != nil {
		return noteDeleteEffect{}, err
	}
	// Explicit, not a cascade: Postgres migrates with foreign keys disabled. An
	// entry note's app_entries row and the app rows of any app block the note
	// owns go in the same transaction as the note.
	strippedNoteIDs, err := ctx.deleteNoteAppRowsForNote(ctx.db, noteID)
	if err != nil {
		return noteDeleteEffect{}, err
	}
	if err := ctx.db.Select(clause.Associations).Delete(&note).Error; err != nil {
		return noteDeleteEffect{}, err
	}
	return noteDeleteEffect{ID: noteID, Name: note.Name, TaxonomyID: hookID(note.NoteTypeId), OwnerID: hookID(note.OwnerId), StrippedNoteIDs: strippedNoteIDs}, nil
}

// emitNoteDeleteEffects runs the log line, after-hook and cache invalidation for
// a committed batch.
//
// Bulk delete used to reach these through the single-item DeleteNote from inside
// its transaction, so a plugin was told a note had been deleted before the
// commit that might roll it back. Groups already did this correctly; this is the
// same shape.
func (ctx *MahresourcesContext) emitNoteDeleteEffects(events []noteDeleteEffect) {
	var allStripped []uint
	for _, event := range events {
		id := event.ID
		ctx.Logger().Info(models.LogActionDelete, "note", &id, event.Name, "Deleted note", nil)
		ctx.RunAfterPluginHooks("after_note_delete", map[string]any{"id": float64(event.ID), "name": event.Name, "note_type_id": event.TaxonomyID, "owner_id": event.OwnerID})
		ctx.InvalidateSearchCacheByType(EntityTypeNote)
		allStripped = append(allStripped, event.StrippedNoteIDs...)
	}
	if len(allStripped) > 0 {
		ctx.reevaluateStrippedNotesAfterCommit(allStripped)
	}
}

func (ctx *MahresourcesContext) DeleteNote(noteId uint) error {
	if err := ctx.prepareNoteDelete(noteId); err != nil {
		return err
	}

	// A delete removes the note from wherever it is now, so it is judged
	// against the current subtree rather than the request's allow-list
	// snapshot. The account is re-read for every principal (see rescopeTx).
	// WithTransaction nests as a SAVEPOINT under mah.db.transaction.
	var effect noteDeleteEffect
	err := ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		rescoped, err := txCtx.rescopeTx(txCtx.db)
		if err != nil {
			return err
		}
		txCtx.db = rescoped
		effect, err = txCtx.deleteNoteInTransaction(noteId)
		if err != nil {
			return err
		}
		return clearEntitySchemaConflictsTx(txCtx.db, models.SchemaEntityNote, []uint{noteId})
	})
	if err != nil {
		return err
	}

	ctx.emitNoteDeleteEffects([]noteDeleteEffect{effect})
	return nil
}

func (ctx *MahresourcesContext) ShareNote(noteId uint) (string, error) {
	var note models.Note
	if err := ctx.db.First(&note, noteId).Error; err != nil {
		return "", err
	}

	// If already shared, return the existing token, but only to a principal
	// that may be handed it (#156): the share server resolves the note as the
	// recorded sharer, so a group-limited caller who is not that sharer would
	// otherwise get a token that reaches past its own scope.
	if note.ShareToken != nil {
		if ctx.ShareTokenFor(&note) == nil {
			return "", ErrShareTokenWithheld
		}
		return *note.ShareToken, nil
	}

	// Issue #89: a group-limited caller may not publish a note whose blocks
	// reference what that caller cannot see, whoever wrote those blocks. The
	// share server then resolves the note as this caller (ShareReaderFor), so
	// the block references are the whole of what the link can reach.
	if ctx.isScopedPrincipal() {
		var blocks []models.NoteBlock
		if err := ctx.db.Where("note_id = ?", noteId).Find(&blocks).Error; err != nil {
			return "", err
		}
		for _, block := range blocks {
			if err := ctx.checkBlockReferencesInScope(block.Type, json.RawMessage(block.Content)); err != nil {
				return "", err
			}
		}
	}

	token := auth.GenerateShareToken()
	// BH-035: record when this token was minted so the admin /admin/shares
	// dashboard can sort by age and operators have an audit trail. Kept in
	// the same Updates call so either both persist or neither does. The sharer
	// is recorded alongside: the share server resolves block references as that
	// account (ShareReaderFor).
	now := time.Now()
	if err := ctx.db.Model(&note).Updates(map[string]any{
		"share_token":              token,
		"share_created_at":         now,
		"share_created_by_user_id": sharerID(ctx.principal),
	}).Error; err != nil {
		return "", err
	}

	ctx.Logger().Info(models.LogActionUpdate, "note", &noteId, note.Name, "Created share token", nil)
	return token, nil
}

// ErrShareTokenWithheld refuses a group-limited principal the token of a note
// that another account shared (#156). POST /v1/note/share answers it with 403.
var ErrShareTokenWithheld = errors.New("this note is shared by another account; its link is not available to a group-limited account")

// ShareTokenFor returns note's existing share token if this context's principal
// may be handed it, or nil. The caller still requires write capability (#107).
// The share server resolves the note as the account that shared it
// (ShareReaderFor), so the token is that account's reach (#156): it is disclosed
// to a principal that is not group-limited, and to the recorded sharer
// (note.ShareCreatedByUserId). A group-limited principal that is not the sharer
// gets nil, and so does one asking about a share with no recorded sharer.
func (ctx *MahresourcesContext) ShareTokenFor(note *models.Note) *string {
	if note == nil || note.ShareToken == nil {
		return nil
	}
	if !ctx.principal.IsGroupLimited() {
		return note.ShareToken
	}
	if sharer := sharerID(ctx.principal); sharer != nil && note.ShareCreatedByUserId != nil && *note.ShareCreatedByUserId == *sharer {
		return note.ShareToken
	}
	return nil
}

// noteAppResetHook lets a test fail the unshare after the share fields are
// cleared and before the note apps' grants are reset, to prove the two are one
// transaction.
var noteAppResetHook func() error

// unshareNoteInTx clears the note's share fields and sends every enabled note
// app grant on it back to pending, inside the transaction tx belongs to. It
// takes the note row lock first (see LockNoteRow), so a caller that already holds
// it only re-enters. UnshareNote and the delete of a shared note's last app block
// both end here.
func (tx *MahresourcesContext) unshareNoteInTx(note *models.Note) error {
	// Serialize with an approval that read this note's share (see LockNoteRow).
	if err := LockNoteRow(tx.unscopedDB(), note.ID); err != nil {
		return err
	}
	// BH-035: clear the ShareCreatedAt timestamp alongside the token so the
	// admin dashboard doesn't show stale "created" dates for unshared notes.
	if err := tx.db.Model(note).Updates(map[string]any{
		"share_token":              nil,
		"share_created_at":         nil,
		"share_created_by_user_id": nil,
	}).Error; err != nil {
		return err
	}
	if noteAppResetHook != nil {
		if err := noteAppResetHook(); err != nil {
			return err
		}
	}
	return ResetNoteAppGrantsForNotes(tx.unscopedDB(), []uint{note.ID})
}

// UnshareNote revokes the note's share token. The share fields and the reset of
// every enabled note app grant on the note (back to pending, so sharing again
// never reactivates an old approval) happen in one transaction: a failure in
// either leaves the note shared, with its approvals intact.
func (ctx *MahresourcesContext) UnshareNote(noteId uint) error {
	var note models.Note
	if err := ctx.db.First(&note, noteId).Error; err != nil {
		return err
	}

	err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		return tx.unshareNoteInTx(&note)
	})
	if err != nil {
		return err
	}

	ctx.Logger().Info(models.LogActionUpdate, "note", &noteId, note.Name, "Removed share token", nil)
	return nil
}

// GetSharedNotes returns every note currently holding a share token, ordered
// by ShareCreatedAt DESC with NULLs (legacy rows minted before BH-035) last.
// Used by the /admin/shares dashboard. Does NOT preload Blocks or Resources —
// the dashboard only needs Name, ID, ShareToken, ShareCreatedAt.
func (ctx *MahresourcesContext) GetSharedNotes() ([]models.Note, error) {
	var notes []models.Note
	err := ctx.db.
		Where("share_token IS NOT NULL").
		Order("share_created_at DESC NULLS LAST, id DESC").
		Find(&notes).Error
	return notes, err
}

// BulkUnshareNotes revokes share tokens for every note in the ids slice.
// Non-existent IDs are silently skipped; the return value is the count of
// notes actually unshared. BH-035 — used by POST /v1/admin/shares/bulk-revoke.
func (ctx *MahresourcesContext) BulkUnshareNotes(ids []uint) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var revoked int
	for _, id := range ids {
		if err := ctx.UnshareNote(id); err == nil {
			revoked++
		}
		// gorm.ErrRecordNotFound for non-existent IDs is expected; we don't
		// surface it because the caller is a bulk form action and partial
		// success is the desired semantic.
	}
	return revoked, nil
}

// maxShareTokenLen caps the token accepted by share-token lookups before
// hitting the database (minted tokens are 32 hex chars).
const maxShareTokenLen = 128

func (ctx *MahresourcesContext) GetNoteByShareToken(token string) (*models.Note, error) {
	if token == "" || len(token) > maxShareTokenLen {
		return nil, errors.New("share token required")
	}

	var note models.Note
	err := ctx.db.
		Preload("Blocks", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC, id ASC")
		}).
		Preload("Resources").
		Preload("NoteType").
		Where("share_token = ?", token).
		First(&note).Error

	if err != nil {
		return nil, err
	}
	if note.ShareToken == nil || subtle.ConstantTimeCompare([]byte(*note.ShareToken), []byte(token)) != 1 {
		return nil, gorm.ErrRecordNotFound
	}

	return &note, nil
}

func (ctx *MahresourcesContext) NoteMetaKeys() ([]contracts.MetaKey, error) {
	return metaKeys(ctx, "notes")
}

func (ctx *MahresourcesContext) GetNoteType(id uint) (*models.NoteType, error) {
	var noteType models.NoteType
	return &noteType, ctx.db.Preload(clause.Associations).First(&noteType, id).Error
}

func (ctx *MahresourcesContext) GetNoteTypes(query *query_models.NoteTypeQuery, offset, maxResults int) ([]models.NoteType, error) {
	var noteTypes []models.NoteType
	err := ctx.db.Scopes(database_scopes.NoteTypeQuery(query)).Limit(maxResults).Offset(offset).Find(&noteTypes).Error
	return noteTypes, err
}

func (ctx *MahresourcesContext) GetNoteTypesWithIds(ids []uint) ([]models.NoteType, error) {
	var noteTypes []models.NoteType
	if len(ids) == 0 || (len(ids) == 1 && ids[0] == 0) {
		return noteTypes, nil
	}
	return noteTypes, ctx.db.Find(&noteTypes, ids).Error
}

func (ctx *MahresourcesContext) GetNoteTypesCount(query *query_models.NoteTypeQuery) (int64, error) {
	var noteType models.NoteType
	var count int64
	return count, ctx.db.Scopes(database_scopes.NoteTypeQuery(query)).Model(&noteType).Count(&count).Error
}

func (ctx *MahresourcesContext) CreateOrUpdateNoteType(query *query_models.NoteTypeEditor) (*models.NoteType, error) {
	if err := ctx.requireEditorRole("saving a note type"); err != nil {
		return nil, err
	}
	// Findings 17/93: a note type's Meta JSON Schema had no validation either.
	if err := validateCategoryMetadataIndexes(query.MetadataIndexes, "note"); err != nil {
		return nil, err
	}
	if err := ValidateMetaSchema(query.MetaSchema); err != nil {
		return nil, err
	}
	if err := ValidateSectionConfig(query.SectionConfig); err != nil {
		return nil, err
	}

	isNew := query.ID == 0
	if isNew && strings.TrimSpace(query.Name) == "" {
		return nil, errors.New("note type name must be non-empty")
	}
	if strings.TrimSpace(query.Name) != "" {
		if err := ValidateEntityName(query.Name, "note type"); err != nil {
			return nil, err
		}
	}

	var noteType models.NoteType
	var checkPlan carrierCheckPlan
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		kind := models.RevisionKindCreate
		var before models.TemplateSnapshot
		oldMetaSchema := ""
		if !isNew {
			// Lock first, then read the pre-save state under the lock.
			if err := lockTemplateCarrier(tx, &noteType, query.ID); err != nil {
				return err
			}
			oldMetaSchema = noteType.MetaSchema
			kind = models.RevisionKindUpdate
			before = models.NewTemplateSnapshot(models.TemplateCarrierNoteType, &noteType)
		}
		applyNoteTypeEditor(&noteType, query)
		var err error
		if isNew {
			err = tx.Create(&noteType).Error
		} else {
			err = saveExisting(tx, &noteType)
		}
		if err != nil {
			return err
		}
		if !isNew {
			plan, err := ctx.prepareCarrierSchemaCheckTx(tx, models.TemplateCarrierNoteType, noteType.ID, noteType.Name, oldMetaSchema, noteType.MetaSchema, false)
			if err != nil {
				return err
			}
			checkPlan = plan
		}
		_, err = ctx.recordTemplateRevision(tx, kind, models.TemplateCarrierNoteType, noteType.ID,
			before, models.NewTemplateSnapshot(models.TemplateCarrierNoteType, &noteType), query.RevisionApplied)
		return err
	})
	if err != nil {
		return nil, err
	}

	ctx.scheduleCarrierSchemaCheck(checkPlan)

	if isNew {
		ctx.Logger().Info(models.LogActionCreate, "noteType", &noteType.ID, noteType.Name, "Created note type", nil)
	} else {
		ctx.Logger().Info(models.LogActionUpdate, "noteType", &noteType.ID, noteType.Name, "Updated note type", nil)
	}

	ctx.InvalidateSearchCacheByType(EntityTypeNoteType)
	return &noteType, nil
}

// applyNoteTypeEditor maps editor input onto the loaded note type. An empty
// SectionConfig means "keep the current one", which is why a restore does not
// use it: it applies an exact target state instead.
func applyNoteTypeEditor(noteType *models.NoteType, query *query_models.NoteTypeEditor) {
	if strings.TrimSpace(query.Name) != "" {
		noteType.Name = query.Name
	}
	noteType.Description = query.Description
	noteType.CustomHeader = query.CustomHeader
	noteType.CustomHeaderCSS = query.CustomHeaderCSS
	noteType.CustomSidebar = query.CustomSidebar
	noteType.CustomSidebarCSS = query.CustomSidebarCSS
	noteType.CustomSummary = query.CustomSummary
	noteType.CustomSummaryCSS = query.CustomSummaryCSS
	noteType.CustomAvatar = query.CustomAvatar
	noteType.CustomAvatarCSS = query.CustomAvatarCSS
	noteType.CustomListHeader = query.CustomListHeader
	noteType.CustomListHeaderCSS = query.CustomListHeaderCSS
	noteType.CustomDetailFooter = query.CustomDetailFooter
	noteType.CustomDetailFooterCSS = query.CustomDetailFooterCSS
	noteType.CustomListFooter = query.CustomListFooter
	noteType.CustomListFooterCSS = query.CustomListFooterCSS
	noteType.CustomHoverCard = query.CustomHoverCard
	noteType.CustomHoverCardCSS = query.CustomHoverCardCSS
	noteType.CustomPanelSummary = query.CustomPanelSummary
	noteType.CustomPanelSummaryCSS = query.CustomPanelSummaryCSS
	noteType.CustomDetailBody = query.CustomDetailBody
	noteType.CustomDetailBodyCSS = query.CustomDetailBodyCSS
	noteType.CustomRelatedEntities = query.CustomRelatedEntities
	noteType.CustomRelatedEntitiesCSS = query.CustomRelatedEntitiesCSS
	noteType.CustomSidebarFooter = query.CustomSidebarFooter
	noteType.CustomSidebarFooterCSS = query.CustomSidebarFooterCSS
	noteType.CustomCardFooter = query.CustomCardFooter
	noteType.CustomCardFooterCSS = query.CustomCardFooterCSS
	noteType.CustomCalendarEntry = query.CustomCalendarEntry
	noteType.CustomCalendarEntryCSS = query.CustomCalendarEntryCSS
	noteType.CustomListEmpty = query.CustomListEmpty
	noteType.CustomListEmptyCSS = query.CustomListEmptyCSS
	noteType.CustomFormGuide = query.CustomFormGuide
	noteType.CustomFormGuideCSS = query.CustomFormGuideCSS
	noteType.CustomShareHeader = query.CustomShareHeader
	noteType.CustomShareHeaderCSS = query.CustomShareHeaderCSS
	noteType.CustomShareFooter = query.CustomShareFooter
	noteType.CustomShareFooterCSS = query.CustomShareFooterCSS
	noteType.CustomDetailTitle = query.CustomDetailTitle
	noteType.CustomDetailTitleCSS = query.CustomDetailTitleCSS
	noteType.CustomDetailDescription = query.CustomDetailDescription
	noteType.CustomDetailDescriptionCSS = query.CustomDetailDescriptionCSS
	noteType.CustomCardTitle = query.CustomCardTitle
	noteType.CustomCardTitleCSS = query.CustomCardTitleCSS
	noteType.CustomCardDescription = query.CustomCardDescription
	noteType.CustomCardDescriptionCSS = query.CustomCardDescriptionCSS
	noteType.ApplyTemplatesToShares = query.ApplyTemplatesToShares
	noteType.CustomMRQLResult = query.CustomMRQLResult
	noteType.CustomMRQLResultCSS = query.CustomMRQLResultCSS
	noteType.CustomEntityPickerResult = query.CustomEntityPickerResult
	noteType.CustomEntityPickerResultCSS = query.CustomEntityPickerResultCSS
	noteType.CustomCSS = query.CustomCSS
	noteType.MetaSchema = query.MetaSchema
	if query.MetadataIndexes != nil {
		noteType.MetadataIndexes = *query.MetadataIndexes
	}
	if query.SectionConfig != "" {
		noteType.SectionConfig = types.JSON(query.SectionConfig)
	}
}

func (ctx *MahresourcesContext) DeleteNoteType(noteTypeId uint) error {
	if err := ctx.requireEditorRole("deleting a note type"); err != nil {
		return err
	}
	// Load note type name before deletion for audit log
	var noteType models.NoteType
	if err := ctx.db.First(&noteType, noteTypeId).Error; err != nil {
		return err
	}
	noteTypeName := noteType.Name

	// Do NOT use Select(clause.Associations) here — NoteType's only association
	// is Notes, and deleting a type must SET NULL on notes (not cascade-delete them).
	// Explicitly clear NoteTypeId since SQLite's PRAGMA foreign_keys is a no-op
	// inside transactions, so FK constraints (OnDelete:SET NULL) don't fire reliably.
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Step 2: Take the carrier lock first, like a save does.
		var locked models.NoteType
		if err := lockTemplateCarrier(tx, &locked, noteTypeId); err != nil {
			return err
		}
		// Step 3: Delete SchemaCheckState before touching notes.
		if err := deleteCarrierSchemaCheckStateTx(tx, models.TemplateCarrierNoteType, noteTypeId); err != nil {
			return err
		}
		// Step 5: Clear NoteTypeId on notes.
		if err := tx.Model(&models.Note{}).Where("note_type_id = ?", noteTypeId).Update("note_type_id", nil).Error; err != nil {
			return err
		}
		// Step 6: Clear SchemaConflict rows after entity updates.
		if err := clearCarrierSchemaConflictsTx(tx, models.TemplateCarrierNoteType, noteTypeId); err != nil {
			return err
		}
		if err := models.DeleteTemplateRevisions(tx, models.TemplateCarrierNoteType, noteTypeId); err != nil {
			return err
		}
		return tx.Delete(&noteType).Error
	})
	if err == nil {
		ctx.Logger().Info(models.LogActionDelete, "noteType", &noteTypeId, noteTypeName, "Deleted note type", nil)
		ctx.InvalidateSearchCacheByType(EntityTypeNoteType)
	}
	return err
}

// requireNoteInScope loads the note through the scoped handle so that the
// association writers below cannot act on a note the principal may not see.
//
// They need it because they hand GORM a bare stub — models.Note{ID: n} — and
// the Association API then emits ONLY join-table SQL. No statement touches
// `notes`, so scopeReadCallback never fires; and note_tags,
// groups_related_notes and resource_notes are not in scopeColumn either, so
// nothing narrows and nothing errors. Without this the call succeeded silently
// against a note outside the subtree, reachable from a plugin hook through
// mah.db.add_tags / remove_tags / add_groups / remove_groups /
// add_resources_to_note / remove_resources_from_note.
//
// Select("id") because only existence-under-scope matters; the error is
// gorm.ErrRecordNotFound, the same answer a scoped read already gives.
func (ctx *MahresourcesContext) requireNoteInScope(noteId uint) error {
	var note models.Note
	return ctx.db.Select("id").First(&note, noteId).Error
}

// AddTagsToNote appends tags to a note by ID.
func (ctx *MahresourcesContext) AddTagsToNote(noteId uint, tagIds []uint) error {
	if err := ctx.requireNoteInScope(noteId); err != nil {
		return err
	}
	// One transaction; a nested call savepoints inside the caller's. The
	// validation locks nothing: appendLinks writes the join rows only, so a
	// delete that commits in between cannot resurrect a tag (#124). Only the
	// upload path locks its validated endpoints (ValidateAndLockAssociationIDs).
	note := models.Note{ID: noteId}
	tags := BuildAssociationSlice(tagIds, TagFromID)
	return ctx.invalidateAfterTagAssociation(EntityTypeNote, ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := ValidateAssociationIDs[models.Tag](tx, tagIds, "tags"); err != nil {
			return err
		}
		return appendLinks(tx, &note, "Tags", &tags)
	}))
}

// RemoveTagsFromNote removes tags from a note by ID.
func (ctx *MahresourcesContext) RemoveTagsFromNote(noteId uint, tagIds []uint) error {
	if err := ctx.requireNoteInScope(noteId); err != nil {
		return err
	}
	note := models.Note{ID: noteId}
	tags := BuildAssociationSlice(tagIds, TagFromID)
	return ctx.invalidateAfterTagAssociation(EntityTypeNote, ctx.db.Model(&note).Association("Tags").Delete(&tags))
}

// AddGroupsToNote appends groups to a note by ID.
func (ctx *MahresourcesContext) AddGroupsToNote(noteId uint, groupIds []uint) error {
	if err := ctx.requireNoteInScope(noteId); err != nil {
		return err
	}
	note := models.Note{ID: noteId}
	groups := BuildAssociationSlice(groupIds, GroupFromID)
	return ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := ValidateAssociationIDs[models.Group](tx, groupIds, "groups"); err != nil {
			return err
		}
		return appendLinks(tx, &note, "Groups", &groups)
	})
}

// RemoveGroupsFromNote removes groups from a note by ID.
func (ctx *MahresourcesContext) RemoveGroupsFromNote(noteId uint, groupIds []uint) error {
	if err := ctx.requireNoteInScope(noteId); err != nil {
		return err
	}
	note := models.Note{ID: noteId}
	groups := BuildAssociationSlice(groupIds, GroupFromID)
	return ctx.db.Model(&note).Association("Groups").Delete(&groups)
}

// AddResourcesToNote appends resources to a note by ID.
func (ctx *MahresourcesContext) AddResourcesToNote(noteId uint, resourceIds []uint) error {
	if err := ctx.requireNoteInScope(noteId); err != nil {
		return err
	}
	note := models.Note{ID: noteId}
	resources := BuildAssociationSlice(resourceIds, ResourceFromID)
	return ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := ValidateAssociationIDs[models.Resource](tx, resourceIds, "resources"); err != nil {
			return err
		}
		return appendLinks(tx, &note, "Resources", &resources)
	})
}

// RemoveResourcesFromNote removes resources from a note by ID.
func (ctx *MahresourcesContext) RemoveResourcesFromNote(noteId uint, resourceIds []uint) error {
	if err := ctx.requireNoteInScope(noteId); err != nil {
		return err
	}
	note := models.Note{ID: noteId}
	resources := BuildAssociationSlice(resourceIds, ResourceFromID)
	return ctx.db.Model(&note).Association("Resources").Delete(&resources)
}
