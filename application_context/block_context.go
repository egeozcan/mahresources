package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	neturl "net/url"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/auth"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/query_models"
	"mahresources/models/types"
	"mahresources/ordering"
	"mahresources/plugin_system"
)

// maxICSFileSize is the maximum size for ICS calendar files (10MB).
// This prevents memory exhaustion from malicious or corrupted calendar URLs.
const maxICSFileSize = 10 * 1024 * 1024

// BlockTypeFilterSubject returns the two values a plugin block type's filters
// are matched against: the note's own type, and the Category of the group that
// owns it. Either may be nil (an untyped note, an unowned note, or an owner
// with no category), which a filter naming specific ids will not match.
//
// It is one query rather than GetNote's full preload: the write path calls it
// per block create, and the block-type listing calls it per page render.
func (ctx *MahresourcesContext) BlockTypeFilterSubject(noteID uint) (noteTypeID *uint, ownerCategoryID *uint, err error) {
	var row struct {
		NoteTypeId      *uint
		OwnerCategoryId *uint
	}
	err = ctx.db.Model(&models.Note{}).
		Select("notes.note_type_id AS note_type_id, groups.category_id AS owner_category_id").
		Joins("LEFT JOIN groups ON groups.id = notes.owner_id").
		Where("notes.id = ?", noteID).
		Take(&row).Error
	if err != nil {
		return nil, nil, err
	}
	return row.NoteTypeId, row.OwnerCategoryId, nil
}

// ErrBlockInvalid marks a block write refused for a reason the caller can fix
// (its type, content or the note's app block limit), as opposed to a failure
// of the server.
var ErrBlockInvalid = errors.New("block is invalid")

type blockInvalid struct{ msg string }

func (e blockInvalid) Error() string        { return e.msg }
func (e blockInvalid) Is(target error) bool { return target == ErrBlockInvalid }

func errBlockInvalid(msg string) error { return blockInvalid{msg} }

// pluginBlockTypeReachable reports whether the acting principal may reach the
// plugin behind bt, by the same auth.PluginAccessFor rule GET
// /v1/note/block/types lists with and the batch render refuses with. A built-in
// type is always reachable. A context with no principal reaches every type only
// with authentication off, the documented system case; with authentication on
// it has no claim to check a plugin's reach against, so a plugin type is
// refused. A closed plugin's type answers as an unknown one, so the write is no
// existence oracle (#161).
func (ctx *MahresourcesContext) pluginBlockTypeReachable(bt block_types.BlockType) bool {
	pbt, ok := bt.(*plugin_system.PluginBlockType)
	if !ok {
		return true
	}
	if ctx.principal == nil {
		return !ctx.AuthEnabled()
	}
	reach := auth.PluginAccessFor(auth.WithPrincipal(context.Background(), ctx.principal), ctx.PluginAllowsScopedPrincipals)
	return reach(pbt.PluginName)
}

// CreateBlock creates a new block in a note
func (ctx *MahresourcesContext) CreateBlock(editor *query_models.NoteBlockEditor) (*models.NoteBlock, error) {
	// Validate note exists
	var noteCheck models.Note
	if err := ctx.db.Select("id").First(&noteCheck, editor.NoteID).Error; err != nil {
		return nil, fmt.Errorf("note %d not found: %w", editor.NoteID, err)
	}

	// Validate block type
	bt := block_types.GetBlockType(editor.Type)
	if bt == nil || !ctx.pluginBlockTypeReachable(bt) {
		return nil, errBlockInvalid("unknown block type: " + editor.Type)
	}

	// Enforce plugin block type filters
	if pbt, ok := bt.(*plugin_system.PluginBlockType); ok {
		if len(pbt.Filters.NoteTypeIDs) > 0 || len(pbt.Filters.CategoryIDs) > 0 {
			noteTypeID, ownerCategoryID, err := ctx.BlockTypeFilterSubject(editor.NoteID)
			if err != nil {
				return nil, fmt.Errorf("cannot verify block type filters: %w", err)
			}
			if !pbt.Filters.Allows(noteTypeID, ownerCategoryID) {
				return nil, errBlockInvalid(fmt.Sprintf("block type %q is not available for this note", editor.Type))
			}
		}
	}

	// Validate content or use default
	if len(editor.Content) == 0 {
		editor.Content = bt.DefaultContent()
	} else if isNullJSON(editor.Content) {
		return nil, errBlockInvalid("block content cannot be null")
	} else if err := bt.ValidateContent(editor.Content); err != nil {
		return nil, err
	} else if err := ctx.checkBlockReferencesInScope(editor.Type, editor.Content); err != nil {
		return nil, err
	}
	if editor.Type == "app" {
		if err := ctx.lintAppBlock(editor.Content, 0); err != nil {
			return nil, err
		}
		// A cheap early refusal. The count that decides is the one inside the
		// transaction below, behind the note row's lock.
		var existing int64
		if err := ctx.unscopedDB().Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", editor.NoteID, "app").Count(&existing).Error; err != nil {
			return nil, err
		}
		if existing >= AppMaxBlocksPerNote {
			return nil, errBlockInvalid(fmt.Sprintf("a note can have at most %d app blocks", AppMaxBlocksPerNote))
		}
	}

	// Auto-assign position after all existing blocks if none provided
	if editor.Position == "" {
		var lastPos string
		ctx.db.Model(&models.NoteBlock{}).
			Where("note_id = ?", editor.NoteID).
			Order("position DESC").
			Limit(1).
			Pluck("position", &lastPos)
		if lastPos == "" {
			editor.Position = "n" // middle of alphabet for first block
		} else {
			editor.Position = ordering.PositionBetween(lastPos, "")
		}
	}

	// Seed the first text block from the note's existing description so that
	// adding an empty text block which becomes the FIRST text block migrates the
	// description into the block instead of wiping it. Runs after the position is
	// finalized, because "first" is decided by position: an empty block inserted
	// *before* the current first text block would otherwise clear the description
	// via the description<->first-text-block sync.
	if editor.Type == "text" {
		if err := seedFirstTextBlockFromDescription(ctx.db, editor); err != nil {
			return nil, err
		}
	}

	block := models.NoteBlock{
		NoteID:   editor.NoteID,
		Type:     editor.Type,
		Position: editor.Position,
		Content:  types.JSON(editor.Content),
		State:    types.JSON(bt.DefaultState()),
	}

	// Use transaction to ensure atomicity of block creation and description sync
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if editor.Type == "app" {
			// Two creates that both counted fewer than the cap must not both
			// insert: on Postgres a read does not stop the other transaction, so
			// the note row is locked first and the count is taken behind it.
			// (SQLite takes its writer lock at BEGIN.)
			var locked models.Note
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", editor.NoteID).Take(&locked).Error; err != nil {
				return err
			}
			var existing int64
			if err := tx.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", editor.NoteID, "app").Count(&existing).Error; err != nil {
				return err
			}
			noteAppHook("block:app-counted")
			if existing >= AppMaxBlocksPerNote {
				return errBlockInvalid(fmt.Sprintf("a note can have at most %d app blocks", AppMaxBlocksPerNote))
			}
		}
		if err := tx.Create(&block).Error; err != nil {
			return err
		}

		// Sync first text block to note description within the same transaction
		if editor.Type == "text" {
			if err := syncFirstTextBlockToDescriptionTx(tx, editor.NoteID); err != nil {
				log.Printf("Warning: failed to sync description for note %d: %v", editor.NoteID, err)
				// Don't fail the transaction for sync errors
			}
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	// Sync mention relations after block creation
	if editor.Type == "text" {
		var note models.Note
		if err := ctx.db.First(&note, editor.NoteID).Error; err == nil {
			ctx.syncMentionsForNote(&note)
		}
	}

	if ctx.maybeRebalanceBlockPositions(editor.NoteID) {
		// A rebalance rewrote every position; refresh the returned block so its
		// Position reflects the persisted value (API/CLI consumers read it).
		ctx.db.First(&block, block.ID)
	}

	return &block, nil
}

// GetBlock retrieves a single block by ID
func (ctx *MahresourcesContext) GetBlock(id uint) (*models.NoteBlock, error) {
	var block models.NoteBlock
	if err := ctx.db.First(&block, id).Error; err != nil {
		return &block, err
	}
	// RBAC: a block is only visible if its owning note is in scope.
	if !ctx.NoteVisible(block.NoteID) {
		return nil, gorm.ErrRecordNotFound
	}
	return &block, nil
}

// GetBlocksForNote retrieves all blocks for a note, ordered by position
func (ctx *MahresourcesContext) GetBlocksForNote(noteID uint) ([]models.NoteBlock, error) {
	// RBAC: blocks are confined to notes the principal can see.
	if !ctx.NoteVisible(noteID) {
		return []models.NoteBlock{}, nil
	}
	var blocks []models.NoteBlock
	err := ctx.db.Where("note_id = ?", noteID).Order("position ASC, id ASC").Find(&blocks).Error
	return blocks, err
}

// UpdateBlockContent updates a block's content
func (ctx *MahresourcesContext) UpdateBlockContent(blockID uint, content json.RawMessage) (*models.NoteBlock, error) {
	var block models.NoteBlock
	if err := ctx.db.First(&block, blockID).Error; err != nil {
		return nil, err
	}
	// RBAC: blocks are only mutable when their owning note is in scope.
	if !ctx.NoteVisible(block.NoteID) {
		return nil, gorm.ErrRecordNotFound
	}

	// Reject empty or literal-null content before it can blank out a block.
	if len(bytes.TrimSpace(content)) == 0 || isNullJSON(content) {
		return nil, errBlockInvalid("block content cannot be null")
	}

	// Validate content against block type
	bt := block_types.GetBlockType(block.Type)
	if bt == nil || !ctx.pluginBlockTypeReachable(bt) {
		return nil, errBlockInvalid("unknown block type: " + block.Type)
	}
	if err := bt.ValidateContent(content); err != nil {
		return nil, err
	}
	if err := ctx.checkBlockReferencesInScope(block.Type, content); err != nil {
		return nil, err
	}
	if block.Type == "app" {
		if err := ctx.lintAppBlock(content, block.ID); err != nil {
			return nil, err
		}
	}

	block.Content = types.JSON(content)

	// Use transaction to ensure atomicity of content update and description sync
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		// Write the content column only: a whole-row Save would put back the
		// position read above over a reorder that committed since. A block
		// deleted since it was read matches no row and is not re-created: the
		// read-back below returns gorm.ErrRecordNotFound.
		if err := tx.Model(&block).Select("Content", "UpdatedAt").Updates(&block).Error; err != nil {
			return err
		}
		if err := tx.First(&block, block.ID).Error; err != nil {
			return err
		}

		// Sync first text block to note description within the same transaction
		if block.Type == "text" {
			if err := syncFirstTextBlockToDescriptionTx(tx, block.NoteID); err != nil {
				log.Printf("Warning: failed to sync description for note %d: %v", block.NoteID, err)
			}
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	// Sync mention relations after block content changes
	if block.Type == "text" {
		var note models.Note
		if err := ctx.db.First(&note, block.NoteID).Error; err == nil {
			ctx.syncMentionsForNote(&note)
		}
	}

	return &block, nil
}

// UpdateBlockState updates a block's state (for UI state like checked items)
func (ctx *MahresourcesContext) UpdateBlockState(blockID uint, state json.RawMessage) (*models.NoteBlock, error) {
	var block models.NoteBlock
	if err := ctx.db.First(&block, blockID).Error; err != nil {
		return nil, err
	}
	if !ctx.NoteVisible(block.NoteID) {
		return nil, gorm.ErrRecordNotFound
	}

	// Reject empty or literal-null state. This centralizes the guard that the
	// JSON API handler already applies so the anonymous share-server path (which
	// also reaches UpdateBlockState) cannot wipe saved state with `null`.
	if len(bytes.TrimSpace(state)) == 0 || isNullJSON(state) {
		return nil, errors.New("state field is required")
	}

	// Validate state against block type
	bt := block_types.GetBlockType(block.Type)
	if bt == nil || !ctx.pluginBlockTypeReachable(bt) {
		return nil, errors.New("unknown block type: " + block.Type)
	}
	if err := bt.ValidateState(state); err != nil {
		return nil, err
	}

	block.State = types.JSON(state)
	// The state column only, so a concurrent reorder keeps its position. A
	// block deleted since it was read is not re-created: the read-back returns
	// gorm.ErrRecordNotFound.
	//
	// The write comes first and the read-back after it, inside one transaction:
	// on SQLite a deferred transaction takes the writer lock at its first
	// statement, so there is no read snapshot to upgrade (SQLITE_BUSY_SNAPSHOT),
	// and the returned block carries the stored content, not the copy read above.
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&block).Select("State", "UpdatedAt").Updates(&block).Error; err != nil {
			return err
		}
		return tx.First(&block, block.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &block, nil
}

// unshareWhenLastAppGone stops sharing a note that no longer has an app block.
// DeleteNoteAppRowsForBlock already holds the note row lock, so the share read
// here cannot change before the unshare.
func (ctx *MahresourcesContext) unshareWhenLastAppGone(noteID uint) error {
	var note models.Note
	if err := ctx.unscopedDB().First(&note, noteID).Error; err != nil {
		return err
	}
	if note.ShareToken == nil {
		return nil
	}
	var apps int64
	if err := ctx.unscopedDB().Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", noteID, "app").Count(&apps).Error; err != nil {
		return err
	}
	if apps > 0 {
		return nil
	}
	return ctx.unshareNoteInTx(&note)
}

// DeleteBlock removes a block. Deleting a shared note's last app block also
// stops sharing the note.
func (ctx *MahresourcesContext) DeleteBlock(blockID uint) error {
	var block models.NoteBlock
	if err := ctx.db.First(&block, blockID).Error; err != nil {
		return err
	}
	if !ctx.NoteVisible(block.NoteID) {
		return gorm.ErrRecordNotFound
	}

	noteID := block.NoteID
	isText := block.Type == "text"

	// Use transaction to ensure atomicity of deletion and description sync
	var strippedNoteIDs []uint
	err := ctx.WithTransaction(func(txCtx *MahresourcesContext) error {
		tx := txCtx.db
		if block.Type == "app" {
			// Explicit, not a cascade: Postgres migrates with foreign keys
			// disabled. The entry notes themselves stay.
			var stripErr error
			strippedNoteIDs, stripErr = DeleteNoteAppRowsForBlock(tx, block.ID)
			if stripErr != nil {
				return stripErr
			}
		}
		if err := tx.Delete(&block).Error; err != nil {
			return err
		}
		if block.Type == "app" {
			// SharedNoteExposure shows the whole note when no app block is left, so
			// the link that served only the app would start serving everything.
			// Fail closed: the same transaction stops sharing the note.
			if err := txCtx.unshareWhenLastAppGone(noteID); err != nil {
				return err
			}
		}

		// Sync first text block to note description within the same transaction
		if isText {
			if err := syncFirstTextBlockToDescriptionTx(tx, noteID); err != nil {
				log.Printf("Warning: failed to sync description for note %d: %v", noteID, err)
			}
		}
		return nil
	})

	if err != nil {
		return err
	}
	if len(strippedNoteIDs) > 0 {
		ctx.reevaluateStrippedNotesAfterCommit(strippedNoteIDs)
	}

	// Sync mention relations after block deletion
	if isText {
		var note models.Note
		if e := ctx.db.First(&note, noteID).Error; e == nil {
			ctx.syncMentionsForNote(&note)
		}
	}

	return nil
}

// ReorderBlocks updates positions for multiple blocks in a single transaction
func (ctx *MahresourcesContext) ReorderBlocks(noteID uint, positions map[uint]string) error {
	if len(positions) == 0 {
		return nil
	}
	// RBAC: only reorder blocks of an in-scope note.
	if !ctx.NoteVisible(noteID) {
		return gorm.ErrRecordNotFound
	}

	// Check for empty or duplicate position values. An empty position sorts before
	// every real position and can silently steal "first text block" status,
	// wiping the note description through the description sync.
	seen := make(map[string]bool, len(positions))
	for _, pos := range positions {
		if pos == "" {
			return errors.New("position must not be empty")
		}
		if seen[pos] {
			return errors.New("duplicate position values are not allowed")
		}
		seen[pos] = true
	}

	// Collect block IDs for validation
	blockIDs := make([]uint, 0, len(positions))
	for blockID := range positions {
		blockIDs = append(blockIDs, blockID)
	}

	// Verify all blocks belong to the specified note
	var count int64
	if err := ctx.db.Model(&models.NoteBlock{}).Where("id IN ? AND note_id = ?", blockIDs, noteID).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(positions) {
		return errors.New("one or more block IDs do not belong to the specified note")
	}

	// Reject positions that collide with blocks of the same note that are NOT part
	// of this (possibly partial) reorder. There is no unique DB index on
	// (note_id, position), so without this a partial map can place two blocks at
	// the same position, producing a non-deterministic order and an ambiguous
	// first text block.
	var otherPositions []string
	if err := ctx.db.Model(&models.NoteBlock{}).
		Where("note_id = ? AND id NOT IN ?", noteID, blockIDs).
		Pluck("position", &otherPositions).Error; err != nil {
		return err
	}
	for _, pos := range otherPositions {
		if seen[pos] {
			return errors.New("position collides with an existing block not included in the reorder")
		}
	}

	hasTextBlock := false

	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		for blockID, position := range positions {
			if err := tx.Model(&models.NoteBlock{}).Where("id = ? AND note_id = ?", blockID, noteID).
				Update("position", position).Error; err != nil {
				return err
			}
			if !hasTextBlock {
				var block models.NoteBlock
				if err := tx.Select("type").First(&block, blockID).Error; err == nil && block.Type == "text" {
					hasTextBlock = true
				}
			}
		}

		// Sync description if any text blocks were reordered (the first text block may have changed)
		if hasTextBlock {
			if err := syncFirstTextBlockToDescriptionTx(tx, noteID); err != nil {
				log.Printf("Warning: failed to sync description for note %d after reorder: %v", noteID, err)
			}
		}

		return nil
	})

	if err != nil {
		return err
	}

	// Sync mention relations after reorder
	if hasTextBlock {
		var note models.Note
		if e := ctx.db.First(&note, noteID).Error; e == nil {
			ctx.syncMentionsForNote(&note)
		}
	}

	ctx.maybeRebalanceBlockPositions(noteID)

	return nil
}

// isNullJSON reports whether raw is the literal JSON null token (ignoring
// surrounding whitespace).
func isNullJSON(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

// seedFirstTextBlockFromDescription copies the note's existing Description into
// editor.Content when the new block will be the note's FIRST text block (by
// position) and its text is empty. This preserves the description through the
// bidirectional description<->first-text-block sync instead of overwriting it
// with empty text. editor.Position must be finalized before this is called.
func seedFirstTextBlockFromDescription(db *gorm.DB, editor *query_models.NoteBlockEditor) error {
	var content struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(editor.Content, &content); err != nil {
		// Content was already validated by the caller; nothing to seed.
		return nil
	}
	if content.Text != "" {
		return nil
	}

	// Only a note with no text block yet migrates its description into the new
	// one. When text blocks exist, the description already mirrors one of them
	// (descriptionSourceTextBlockTx), and an empty block inserted above it is not
	// the source, so it neither clears the description nor needs a copy of it: a
	// copy would show the same text twice.
	var textBlocks int64
	if err := db.Model(&models.NoteBlock{}).
		Where("note_id = ? AND type = ?", editor.NoteID, "text").
		Count(&textBlocks).Error; err != nil {
		return err
	}
	if textBlocks > 0 {
		return nil
	}

	var note models.Note
	if err := db.Select("description").First(&note, editor.NoteID).Error; err != nil {
		return err
	}
	if note.Description == "" {
		return nil
	}

	seeded, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: note.Description})
	if err != nil {
		return err
	}
	editor.Content = seeded
	return nil
}

// descriptionSourceTextBlockTx returns the text block the note's Description
// mirrors, and its text: the first text block (by position) whose text is not
// empty, or the first text block when all are empty. Skipping empty blocks is
// what lets the editor insert an empty text block above the first one without
// clearing the description or copying it. Returns nil when the note has no
// text block.
func descriptionSourceTextBlockTx(tx *gorm.DB, noteID uint) (*models.NoteBlock, string, error) {
	source, text, _, err := scanDescriptionSourceTx(tx, noteID)
	return source, text, err
}

// scanDescriptionSourceTx streams the note's text blocks in order and stops at
// the first one with text, so a save on a long note does not load every block.
// parsed reports whether any text block's content parsed: when none did, there
// is no text to mirror. The returned block carries only its ID and Content.
func scanDescriptionSourceTx(tx *gorm.DB, noteID uint) (source *models.NoteBlock, text string, parsed bool, err error) {
	rows, err := tx.Model(&models.NoteBlock{}).Select("id", "content").
		Where("note_id = ? AND type = ?", noteID, "text").
		Order("position ASC, id ASC").Rows()
	if err != nil {
		return nil, "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var block models.NoteBlock
		if err := rows.Scan(&block.ID, &block.Content); err != nil {
			return nil, "", false, err
		}
		if source == nil {
			first := block
			source = &first
		}
		var content struct {
			Text string `json:"text"`
		}
		// A block whose content doesn't parse can't be the source; skipping it keeps
		// the description following the blocks that do, instead of failing the sync.
		if json.Unmarshal(block.Content, &content) != nil {
			continue
		}
		parsed = true
		if content.Text != "" {
			return &block, content.Text, true, nil
		}
	}
	return source, "", parsed, rows.Err()
}

// syncFirstTextBlockToDescriptionTx syncs the description source block's text
// (descriptionSourceTextBlockTx) to the note's Description within an existing
// transaction. This ensures atomicity between block operations and description sync.
func syncFirstTextBlockToDescriptionTx(tx *gorm.DB, noteID uint) error {
	source, text, parsed, err := scanDescriptionSourceTx(tx, noteID)
	if err != nil {
		return err
	}
	// Text blocks whose content does not parse carry no text: keep the description.
	if source != nil && !parsed {
		return nil
	}
	return tx.Model(&models.Note{}).Where("id = ?", noteID).Update("description", text).Error
}

// rebalanceThreshold is the maximum position-string length tolerated before a
// note's block positions are auto-rebalanced. Kept well under the size:64
// Position column cap so growth never reaches the hard varchar(64) insert
// failure on Postgres (SQLite would otherwise silently keep growing).
const rebalanceThreshold = 8

// maybeRebalanceBlockPositions auto-rebalances a note's block positions when any
// position string has grown past rebalanceThreshold. Best-effort and called
// after a create/reorder commits; failures are logged, not propagated. Returns
// true if a rebalance actually ran (so callers can refresh stale in-memory rows).
func (ctx *MahresourcesContext) maybeRebalanceBlockPositions(noteID uint) bool {
	var positions []string
	if err := ctx.db.Model(&models.NoteBlock{}).
		Where("note_id = ?", noteID).
		Pluck("position", &positions).Error; err != nil {
		log.Printf("Warning: failed to read positions for rebalance check on note %d: %v", noteID, err)
		return false
	}
	if !ordering.NeedsRebalancing(positions, rebalanceThreshold) {
		return false
	}
	if err := ctx.RebalanceBlockPositions(noteID); err != nil {
		log.Printf("Warning: auto-rebalance failed for note %d: %v", noteID, err)
		return false
	}
	return true
}

// RebalanceBlockPositions normalizes block positions for a note to prevent position string growth.
// This reassigns positions using evenly distributed values (e.g., "d", "h", "l", "p", "t").
// Call this periodically or when positions become too long.
func (ctx *MahresourcesContext) RebalanceBlockPositions(noteID uint) error {
	if !ctx.NoteVisible(noteID) {
		return gorm.ErrRecordNotFound
	}
	var blocks []models.NoteBlock
	if err := ctx.db.Where("note_id = ?", noteID).Order("position ASC, id ASC").Find(&blocks).Error; err != nil {
		return err
	}

	if len(blocks) == 0 {
		return nil
	}

	// Generate evenly distributed positions
	newPositions := ordering.GenerateEvenPositions(len(blocks))

	return ctx.db.Transaction(func(tx *gorm.DB) error {
		for i, block := range blocks {
			if err := tx.Model(&models.NoteBlock{}).Where("id = ?", block.ID).
				Update("position", newPositions[i]).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateBlockStateFromRequest decodes a block state update from an HTTP request body
// and applies it using UpdateBlockState. This is used by the share server for
// allowing anonymous visitors to update todo checkboxes on shared notes.
//
// The caller must cap r.Body (the share server uses http.MaxBytesReader). The
// submitted state is normalised before it is stored: only the block's own item
// IDs survive, as {"checked": [...]}, so the client cannot persist arbitrary
// JSON. The block must be a todos block; the share allowlist is todos-only and
// this is a second check on that.
func (ctx *MahresourcesContext) UpdateBlockStateFromRequest(blockId uint, r *http.Request) error {
	var stateUpdate json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&stateUpdate); err != nil {
		return err
	}
	if isNullJSON(stateUpdate) {
		return errors.New("state field is required")
	}

	var block models.NoteBlock
	if err := ctx.db.First(&block, blockId).Error; err != nil {
		return err
	}
	if block.Type != "todos" {
		return errors.New("block type does not accept share-token state writes")
	}

	normalised, err := block_types.NormalizeTodosState(json.RawMessage(block.Content), stateUpdate)
	if err != nil {
		return err
	}

	_, err = ctx.UpdateBlockState(blockId, normalised)
	return err
}

// GetCalendarEvents fetches and parses calendar events for a calendar block.
// It supports both URL-based and resource-based calendar sources.
//
// ## Caching Strategy (Backend Tier)
//
// URL-based calendars use a two-layer caching approach:
//   - LRU cache (ICSCache) stores fetched ICS content with configurable TTL (default 30 min)
//   - Conditional HTTP requests (ETag/Last-Modified) minimize bandwidth when refreshing
//   - Stale cache entries are returned if conditional fetch fails (resilience)
//
// Resource-based calendars read directly from storage (no HTTP caching needed).
//
// The frontend (blockCalendar.js) has its own shorter cache (5 min stale threshold)
// for instant UI feedback. This tiered approach balances responsiveness with efficiency.
//
// ## Limitations
//
// This parser does not support recurring events (RRULE). Events with RRULE will
// only show their first occurrence. Full RRULE expansion would require significant
// complexity to handle all recurrence patterns correctly.
func (ctx *MahresourcesContext) GetCalendarEvents(blockID uint, start, end time.Time) (*contracts.CalendarEventsResponse, error) {
	// Get the block
	block, err := ctx.GetBlock(blockID)
	if err != nil {
		return nil, err
	}

	// Verify block type
	if block.Type != "calendar" {
		return nil, errors.New("block is not a calendar type")
	}

	// Read the calendar sources with the exact-key reader the write- and
	// share-time scope checks use, so the source fetched is the source checked
	// however the stored content has since been re-serialized (issue #89).
	sources, err := block_types.ReadCalendarSources(json.RawMessage(block.Content))
	if err != nil {
		return nil, fmt.Errorf("failed to parse block content: %w", err)
	}

	var allEvents []contracts.CalendarEvent
	var calendars []contracts.CalendarInfo
	var calendarErrors []contracts.CalendarError
	var cachedAt time.Time

	// Fetch events from each calendar source
	for _, cal := range sources {
		var icsContent []byte
		var fetchTime time.Time
		var fetchErr error

		switch cal.Source.Type {
		case "url":
			icsContent, fetchTime, fetchErr = ctx.fetchICSFromURL(cal.Source.URL)
		case "resource":
			if cal.Source.ResourceID == nil {
				calendarErrors = append(calendarErrors, contracts.CalendarError{
					CalendarID: cal.ID,
					Error:      "resource source missing resourceId",
				})
				log.Printf("Calendar %s: resource source missing resourceId", cal.ID)
				continue
			}
			icsContent, fetchTime, fetchErr = ctx.fetchICSFromResource(*cal.Source.ResourceID)
		default:
			calendarErrors = append(calendarErrors, contracts.CalendarError{
				CalendarID: cal.ID,
				Error:      "unknown source type",
			})
			log.Printf("Calendar %s: unknown source type %s", cal.ID, cal.Source.Type)
			continue
		}

		if fetchErr != nil {
			calendarErrors = append(calendarErrors, contracts.CalendarError{
				CalendarID: cal.ID,
				Error:      fmt.Sprintf("failed to fetch: %v", fetchErr),
			})
			log.Printf("Calendar %s: failed to fetch ICS: %s", cal.ID, classifyICSFetchFailure(fetchErr))
			continue
		}

		// Track the most recent cache time
		if fetchTime.After(cachedAt) {
			cachedAt = fetchTime
		}

		// Parse events from ICS content
		events, parseErr := ParseICSEvents(icsContent, cal.ID, start, end)
		if parseErr != nil {
			calendarErrors = append(calendarErrors, contracts.CalendarError{
				CalendarID: cal.ID,
				Error:      calendarFeedInvalidMessage,
			})
			// The parser's text can quote feed-supplied names, so neither the
			// guest-visible error nor the operator log carries it.
			log.Printf("Calendar %s: failed to parse ICS: malformed feed", cal.ID)
			continue
		}

		allEvents = append(allEvents, events...)

		// Add calendar info
		calendars = append(calendars, contracts.CalendarInfo{
			ID:    cal.ID,
			Name:  cal.Name,
			Color: cal.Color,
		})
	}

	// Parse and merge custom events from block state
	if len(block.State) > 0 {
		customEvents, hasCustom := ctx.parseCustomEventsFromState(block.State, start, end)
		if len(customEvents) > 0 {
			allEvents = append(allEvents, customEvents...)
		}
		// Add "custom" calendar info if there are any custom events defined
		if hasCustom {
			calendars = append(calendars, contracts.CalendarInfo{
				ID:    "custom",
				Name:  "My Events",
				Color: "#6366f1", // Indigo - distinct from the palette
			})
		}
	}

	// Sort events by start time
	sort.Slice(allEvents, func(i, j int) bool {
		return allEvents[i].Start.Before(allEvents[j].Start)
	})

	// Use current time if no calendars were fetched
	if cachedAt.IsZero() {
		cachedAt = time.Now()
	}

	return &contracts.CalendarEventsResponse{
		Events:    allEvents,
		Calendars: calendars,
		Errors:    calendarErrors,
		CachedAt:  cachedAt.UTC().Format(time.RFC3339),
	}, nil
}

// fetchICSFromURL fetches ICS content from a URL with caching support.
// Concurrent misses or stale refreshes for the same URL are coalesced so
// bursts of visitors cannot amplify outbound HTTP fetches.
// Returns the content, the time it was fetched, and any error.
func (ctx *MahresourcesContext) fetchICSFromURL(url string) ([]byte, time.Time, error) {
	// Get configured TTL or default
	cacheTTL := ctx.Config.ICSCacheTTL
	if cacheTTL == 0 {
		cacheTTL = 30 * time.Minute
	}

	// Fast path: fresh cache hit without waiting on any in-flight work.
	if entry, ok := ctx.icsCache.Get(url); ok && entry.IsFresh(cacheTTL) {
		return entry.Content, entry.FetchedAt, nil
	}

	return ctx.icsCache.FetchOnce(url, func() ([]byte, time.Time, error) {
		// Re-check cache in case another caller just refreshed it before we acquired the slot.
		if entry, ok := ctx.icsCache.Get(url); ok {
			if entry.IsFresh(cacheTTL) {
				return entry.Content, entry.FetchedAt, nil
			}
			// Entry exists but is stale - try conditional fetch
			content, fetchTime, err := ctx.fetchAndCacheICS(url, entry)
			if err != nil {
				// If conditional fetch fails, return stale data
				log.Printf("Conditional fetch of %s failed (%s), using cached data", icsFeedWhere(url), classifyICSFetchFailure(err))
				return entry.Content, entry.FetchedAt, nil
			}
			return content, fetchTime, nil
		}

		// No cache entry - fetch fresh
		return ctx.fetchAndCacheICS(url, nil)
	})
}

// allowedICSScheme reports whether rawURL uses an http(s) scheme. Restricting
// the scheme (and re-validating redirect targets) limits the calendar fetch from
// being used as an SSRF primitive against non-http internal services (e.g.
// file://, gopher://).
//
// Private-address filtering used to be left off here on the grounds that
// internal calendar servers are a real use case. They are — which is why the
// answer is an opt-in that names them (-allow-private-fetch) rather than a hole
// that admits every internal service along with them. fetchAndCacheICS applies
// the host policy below.
func allowedICSScheme(rawURL string) bool {
	u, err := neturl.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// calendarFeedUnreachable is the error a calendar block shows for a feed the
// server could not reach. Its text is fixed: the cause names the URL, and the
// block's error text reaches every reader of the note (#164). The cause stays
// reachable through errors.Is and goes to the log.
type calendarFeedUnreachable struct{ cause error }

func (e calendarFeedUnreachable) Error() string { return "calendar feed unreachable" }
func (e calendarFeedUnreachable) Unwrap() error { return e.cause }

// icsFeedWhere names a feed for a log or audit line: scheme and host only. The
// feed URL is a credential (userinfo password, signed path, query token).
func icsFeedWhere(feedURL string) string {
	if u, perr := neturl.Parse(feedURL); perr == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return "(unparseable URL)"
}

// calendarFeedRefused is the error for a fetch the egress policy refused. Its
// text is fixed: the policy's own refusal message can carry a redirect target
// verbatim, which for a private feed is secret URL material (#164). The cause
// stays reachable for the operator log.
type calendarFeedRefused struct{ cause error }

func (e calendarFeedRefused) Error() string { return "calendar feed refused by the egress policy" }
func (e calendarFeedRefused) Unwrap() error { return e.cause }

// calendarFileNotFound is the error for a resource-backed feed that cannot be
// read. Its text is fixed: the underlying error quotes the storage path (#164).
type calendarFileNotFound struct{ cause error }

func (e calendarFileNotFound) Error() string { return "calendar file not found" }
func (e calendarFileNotFound) Unwrap() error { return e.cause }

// icsStatusError is a non-200 response from a feed.
type icsStatusError struct{ code int }

func (e icsStatusError) Error() string { return fmt.Sprintf("unexpected status code: %d", e.code) }

// calendarFeedInvalidMessage is the fixed guest-visible error for a feed that
// was fetched but does not parse as iCalendar.
const calendarFeedInvalidMessage = "calendar feed is invalid"

// classifyICSFetchFailure reduces a fetch error to a fixed reason. It never
// returns err's text: a *url.Error quotes the request URL, and Go's redirect
// errors can quote a Location value, so only the error's type picks the reason.
func classifyICSFetchFailure(err error) string {
	var refused calendarFeedRefused
	if errors.As(err, &refused) {
		return "egress refused"
	}
	var missing calendarFileNotFound
	if errors.As(err, &missing) {
		return "file not found"
	}
	if _, blocked := plugin_system.HostFetchRefusal(err); blocked {
		return "egress refused"
	}
	if errors.Is(err, errICSRedirectBlocked) {
		return "redirect refused"
	}
	var st icsStatusError
	if errors.As(err, &st) {
		return fmt.Sprintf("HTTP status %d", st.code)
	}
	var ue *neturl.Error
	if errors.As(err, &ue) && ue.Op == "parse" {
		return "bad URL"
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return "timeout"
	}
	return "transport error"
}

// logICSFetchFailure writes the operator's copy of a failed calendar fetch: the
// feed's scheme and host and a classified reason, never the URL or the raw
// error text (#164).
func logICSFetchFailure(feedURL string, err error) {
	log.Printf("Calendar fetch of %s failed: %s", icsFeedWhere(feedURL), classifyICSFetchFailure(err))
}

// errICSRedirectBlocked refuses a redirect to a scheme other than http(s).
var errICSRedirectBlocked = errors.New("redirect to non-http(s) URL blocked")

// fetchAndCacheICS performs the actual HTTP fetch with optional conditional headers.
func (ctx *MahresourcesContext) fetchAndCacheICS(url string, existingEntry *ICSCacheEntry) ([]byte, time.Time, error) {
	if !allowedICSScheme(url) {
		return nil, time.Time{}, fmt.Errorf("calendar URL must use http or https")
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		// The parse error quotes the URL; see calendarFeedUnreachable.
		logICSFetchFailure(url, err)
		return nil, time.Time{}, calendarFeedUnreachable{err}
	}

	// The same User-Agent as the other host fetches. A calendar endpoint that
	// refuses Go's default is the same refusal the download path exists to
	// avoid, and there is nothing about an .ics that makes it exempt.
	req.Header.Set("User-Agent", ctx.RemoteUserAgent())

	// Add conditional headers if we have a previous entry
	if existingEntry != nil {
		if existingEntry.ETag != "" {
			req.Header.Set("If-None-Match", existingEntry.ETag)
		}
		if existingEntry.LastModified != "" {
			req.Header.Set("If-Modified-Since", existingEntry.LastModified)
		}
	}

	// Use configured timeouts. Re-validate every redirect target so a permitted
	// initial http(s) URL cannot redirect into a non-http(s) scheme.
	//
	// The transport is explicit. This client used to leave it nil and inherit
	// http.DefaultTransport; once the egress policy is applied that is no longer
	// what happens, because ApplyEgressPolicy finds no *http.Transport to
	// decorate and installs a bare one — with no idle-connection bound on a
	// transport discarded after every fetch, and no HTTP/2.
	//
	// The timeouts match createRemoteResourceHTTPClient. ForceAttemptHTTP2 does
	// not: that function and the download queue's client both leave it unset,
	// and both keep a non-nil DialContext after decoration, so those two stay
	// HTTP/1.1. This path is the only policed host fetch that negotiates HTTP/2.
	// Stated rather than quietly aligned because a calendar feed is a small GET
	// where h2 costs nothing, while changing the two transfer paths is a
	// behaviour change that belongs in its own commit.
	//
	// Proxy stays nil, deliberately and unlike DefaultTransport: through a proxy
	// the dialler connects to the proxy, so the dial-time address check would
	// inspect the proxy and pass everything — including the metadata endpoint.
	// See egress.go. A deployment whose only outbound route is a proxy will find
	// calendar feeds blocked rather than silently unpoliced.
	timeout := ctx.Config.RemoteResourceConnectTimeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSHandshakeTimeout:   timeout / 2,
			ResponseHeaderTimeout: timeout,
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			if !allowedICSScheme(r.URL.String()) {
				return errICSRedirectBlocked
			}
			return nil
		},
	}
	// The scheme check above stops file:// and gopher://; it never stopped
	// http://169.254.169.254/. The host policy does, and this is the third of
	// the three operator fetch paths it covers — a calendar URL is user-supplied
	// and fetched server-side like any other.
	schemeRedirect := client.CheckRedirect
	client = plugin_system.ApplyEgressPolicy(client, ctx.hostFetchPolicy, timeout)
	// ApplyEgressPolicy installs its own CheckRedirect — the same 10-hop bound,
	// plus the policy's host re-check — which replaces the one built above
	// rather than adding to it. Compose them: the scheme rule is about what this
	// fetcher accepts at all, the policy about where the server may go.
	egressRedirect := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if schemeRedirect != nil {
			if err := schemeRedirect(r, via); err != nil {
				return err
			}
		}
		if egressRedirect != nil {
			return egressRedirect(r, via)
		}
		return nil
	}

	resp, err := client.Do(req)
	if err != nil {
		// Sanitized: a calendar block's error text is rendered on the page, so
		// the resolved address must not travel with it. The audit entry carries
		// the feed's scheme and host and the reason only: the err text quotes
		// the feed URL, which is a credential (#164).
		if _, blocked := plugin_system.HostFetchRefusal(err); blocked {
			// The resolved address is the operator's diagnostic; it comes from
			// the typed refusal, never from the URL or the wrapped error text.
			where := icsFeedWhere(url)
			if addr := plugin_system.HostFetchRefusedAddress(err); addr != "" {
				where = fmt.Sprintf("%s (resolved %s)", where, addr)
			}
			ctx.Logger().Warning(models.LogActionUpdate, "note_block", nil, "Calendar fetch refused",
				fmt.Sprintf("%s: %s", where, classifyICSFetchFailure(err)), nil)
			return nil, time.Time{}, calendarFeedRefused{err}
		}
		// A transport error is a *url.Error quoting the request URL: userinfo
		// name (Go redacts only the password), path and query, which for a
		// private feed are its secret (#164). The operator's copy is this log.
		logICSFetchFailure(url, err)
		return nil, time.Time{}, calendarFeedUnreachable{err}
	}
	defer resp.Body.Close()

	// Handle 304 Not Modified
	if resp.StatusCode == http.StatusNotModified && existingEntry != nil {
		// Refresh the cache entry timestamp
		ctx.icsCache.Set(url, existingEntry.Content, existingEntry.ETag, existingEntry.LastModified)
		return existingEntry.Content, time.Now(), nil
	}

	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, icsStatusError{resp.StatusCode}
	}

	// Limit read size to prevent memory exhaustion from large responses.
	// Read one extra byte beyond maxICSFileSize to distinguish "exactly max size" from "too large".
	content, err := io.ReadAll(io.LimitReader(resp.Body, maxICSFileSize+1))
	if err != nil {
		// A body read error can quote the request URL; see calendarFeedUnreachable.
		logICSFetchFailure(url, err)
		return nil, time.Time{}, calendarFeedUnreachable{err}
	}

	// Check if we exceeded the size limit
	if int64(len(content)) > maxICSFileSize {
		return nil, time.Time{}, fmt.Errorf("ICS file exceeds maximum size of %d bytes", maxICSFileSize)
	}

	// Cache the result
	etag := resp.Header.Get("ETag")
	lastModified := resp.Header.Get("Last-Modified")
	ctx.icsCache.Set(url, content, etag, lastModified)

	return content, time.Now(), nil
}

// fetchICSFromResource reads ICS content from a stored resource file.
// Like URL fetches, this enforces maxICSFileSize to prevent memory exhaustion.
func (ctx *MahresourcesContext) fetchICSFromResource(resourceID uint) ([]byte, time.Time, error) {
	resource, err := ctx.GetResource(resourceID)
	if err != nil {
		log.Printf("Calendar resource %d: lookup failed: %v", resourceID, err)
		return nil, time.Time{}, calendarFileNotFound{err}
	}

	// Determine which filesystem to use
	var fs = ctx.fs
	if resource.StorageLocation != nil && *resource.StorageLocation != "" {
		if altFs, ok := ctx.altFileSystems[*resource.StorageLocation]; ok {
			fs = altFs
		}
	}

	// Open and read the file with size limit (consistent with URL fetch)
	f, err := fs.Open(resource.GetCleanLocation())
	if err != nil {
		// The error quotes the storage path; the operator's copy is this log.
		log.Printf("Calendar resource %d: open failed: %v", resourceID, err)
		return nil, time.Time{}, calendarFileNotFound{err}
	}
	defer f.Close()

	content, err := io.ReadAll(io.LimitReader(f, maxICSFileSize+1))
	if err != nil {
		log.Printf("Calendar resource %d: read failed: %v", resourceID, err)
		return nil, time.Time{}, calendarFileNotFound{err}
	}

	// Check if we exceeded the size limit
	if int64(len(content)) > maxICSFileSize {
		return nil, time.Time{}, fmt.Errorf("ICS resource file exceeds maximum size of %d bytes", maxICSFileSize)
	}

	// Use the resource's updated time as the fetch time
	return content, resource.UpdatedAt, nil
}

// parseCustomEventsFromState parses custom events from block state and filters to the date range.
// Returns the filtered events and whether any custom events exist in the state (for calendar info).
func (ctx *MahresourcesContext) parseCustomEventsFromState(stateJSON []byte, start, end time.Time) ([]contracts.CalendarEvent, bool) {
	var state struct {
		CustomEvents []block_types.CustomCalendarEvent `json:"customEvents"`
	}
	if err := json.Unmarshal(stateJSON, &state); err != nil {
		log.Printf("Failed to parse custom events from state: %v", err)
		return nil, false
	}

	if len(state.CustomEvents) == 0 {
		return nil, false
	}

	var filtered []contracts.CalendarEvent
	for _, ce := range state.CustomEvents {
		eventStart, err := time.Parse(time.RFC3339, ce.Start)
		if err != nil {
			log.Printf("Custom event %s: failed to parse start time: %v", ce.ID, err)
			continue
		}
		eventEnd, err := time.Parse(time.RFC3339, ce.End)
		if err != nil {
			log.Printf("Custom event %s: failed to parse end time: %v", ce.ID, err)
			continue
		}

		// Filter to date range (same logic as ICS events)
		if eventStart.Before(end) && eventEnd.After(start) {
			filtered = append(filtered, contracts.CalendarEvent{
				ID:          ce.ID,
				CalendarID:  ce.CalendarID, // "custom"
				Title:       ce.Title,
				Start:       eventStart,
				End:         eventEnd,
				AllDay:      ce.AllDay,
				Location:    ce.Location,
				Description: ce.Description,
			})
		}
	}

	return filtered, true
}
