package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/models"
	"mahresources/models/types"
)

// Persistence helpers for the note-app tables. They take a *gorm.DB so a
// caller can run them inside its own transaction. None of them enforces who
// may call them: the writers that do (milestone 2 onwards) check the actor
// first. Postgres migrates with foreign keys disabled, so nothing here relies
// on a cascade; DeleteNoteAppRowsForBlock is the explicit cleanup.

// StoredAppGrant pairs a grant row with its parsed effective config.
type StoredAppGrant struct {
	Row   models.NoteAppGrant
	Grant AppGrant
}

// ListNoteAppGrants returns a block's grants in creation order.
func ListNoteAppGrants(db *gorm.DB, blockID uint) ([]StoredAppGrant, error) {
	var rows []models.NoteAppGrant
	if err := db.Where("block_id = ?", blockID).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]StoredAppGrant, 0, len(rows))
	for _, r := range rows {
		g, err := AppGrantFromStored(r.Name, r.Kind, r.Label, json.RawMessage(r.Config))
		if err != nil {
			return nil, err
		}
		out = append(out, StoredAppGrant{Row: r, Grant: g})
	}
	return out, nil
}

// ReplaceNoteAppGrants makes the block's stored grants equal grants. A grant
// whose kind, label and effective config are unchanged keeps its row, version
// and state. A label-only change is neutral: it keeps the row and the state and
// bumps the version. Any other changed grant keeps its id, gets version+1 and goes back to
// pending (whether a narrowing change may keep its state is the caller's
// decision: it follows with SetNoteAppGrantState). A new grant is inserted
// pending at version 1, and a grant that is no longer listed is deleted along
// with its entries' grant linkage rows.
func ReplaceNoteAppGrants(db *gorm.DB, blockID uint, grants []AppGrant) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var existing []models.NoteAppGrant
		if err := tx.Where("block_id = ?", blockID).Find(&existing).Error; err != nil {
			return err
		}
		byName := map[string]models.NoteAppGrant{}
		for _, e := range existing {
			byName[e.Name] = e
		}
		keep := map[string]bool{}
		for _, g := range grants {
			cfg, err := g.ConfigJSON()
			if err != nil {
				return err
			}
			keep[g.Name] = true
			old, found := byName[g.Name]
			switch {
			case !found:
				row := models.NoteAppGrant{BlockID: blockID, Name: g.Name, Kind: g.Kind, Label: g.Label,
					Config: types.JSON(cfg), State: models.NoteAppGrantPending, Version: 1}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			case old.Kind == g.Kind && old.Label == g.Label && sameJSON(old.Config, cfg):
			case old.Kind == g.Kind && sameJSON(old.Config, cfg):
				// Label only: neutral. The version goes up (an approval prepared
				// before it must see the new label) and the state is kept.
				if err := tx.Model(&models.NoteAppGrant{}).Where("id = ?", old.ID).Updates(map[string]any{
					"label": g.Label, "version": old.Version + 1,
				}).Error; err != nil {
					return err
				}
			default:
				if err := tx.Model(&models.NoteAppGrant{}).Where("id = ?", old.ID).Updates(map[string]any{
					"kind": g.Kind, "label": g.Label, "config": cfg,
					"state": models.NoteAppGrantPending, "version": old.Version + 1,
				}).Error; err != nil {
					return err
				}
			}
		}
		for _, e := range existing {
			if keep[e.Name] {
				continue
			}
			if err := tx.Where("grant_id = ?", e.ID).Delete(&models.AppEntry{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&models.NoteAppGrant{}, e.ID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// SetNoteAppGrantState sets a grant's state directly. Milestones 2 and 3 use
// it for the enable, disable and narrowing paths; tests use it to enable.
func SetNoteAppGrantState(db *gorm.DB, grantID uint, state string) error {
	switch state {
	case models.NoteAppGrantPending, models.NoteAppGrantEnabled, models.NoteAppGrantDisabled:
	default:
		return fmt.Errorf("unknown grant state %q", state)
	}
	res := db.Model(&models.NoteAppGrant{}).Where("id = ?", grantID).Update("state", state)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// DemoteNoteAppGrantToPending takes an enabled grant back to pending and raises
// its version, so an approval prepared before it sees the change. Used when
// something other than the grant's own save made it unsafe to serve. It writes
// only if the grant is still at the version the caller judged, and reports
// whether it did: the grant may belong to a block whose lock the caller does not
// hold, and a save that landed since has changed what was judged.
func DemoteNoteAppGrantToPending(db *gorm.DB, grantID, version uint) (bool, error) {
	res := db.Model(&models.NoteAppGrant{}).Where("id = ? AND version = ?", grantID, version).
		Updates(map[string]any{"state": models.NoteAppGrantPending, "version": version + 1})
	return res.RowsAffected == 1, res.Error
}

// NoteAppGrantRef names one grant row at one version: what an approval pins.
type NoteAppGrantRef struct {
	ID      uint `json:"id"`
	Version uint `json:"version"`
}

// ErrNoteAppGrantStale is returned when an approval's (id, version) no longer
// matches the stored row: the grant was widened, relabelled, removed or
// recreated since the person saw it.
var ErrNoteAppGrantStale = errors.New("a grant changed since it was reviewed")

// ApproveNoteAppGrantRows is the one write that turns grants on. Every ref is
// a conditional UPDATE (WHERE id = ? AND version = ? AND block_id = ?), and any
// row count other than 1 fails the whole call with ErrNoteAppGrantStale, so a
// widening save that lands between a reader's check and this write cannot slip
// through, on Postgres READ COMMITTED as on SQLite. Run it inside the caller's
// transaction so a failure rolls the earlier rows back.
//
// The approver is recorded as given: nil when sign-in is off, which never
// matches a sharer once it is turned on. approved_label is the grant's label at
// this moment, which is what visitors are shown.
func ApproveNoteAppGrantRows(db *gorm.DB, blockID uint, contentHash string, approver *uint, refs []NoteAppGrantRef) error {
	now := time.Now()
	for _, ref := range refs {
		res := db.Model(&models.NoteAppGrant{}).
			Where("id = ? AND version = ? AND block_id = ?", ref.ID, ref.Version, blockID).
			Updates(map[string]any{
				"state":                 models.NoteAppGrantEnabled,
				"approved_content_hash": contentHash,
				"approved_label":        gorm.Expr("label"),
				"approved_by_user_id":   approver,
				"approved_at":           now,
				"updated_at":            now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrNoteAppGrantStale
		}
	}
	return nil
}

// SeedEnableNoteAppGrants enables every grant of a block for the given
// published hash, as an approval by nobody (auth off). It exists for seeding:
// the browser specs that only need a working app behind a share link
// (e2e/helpers/seed-note-app) use it, through the same conditional write the
// owner's approve route makes. It checks no human gate and is not reachable from
// any route.
func SeedEnableNoteAppGrants(db *gorm.DB, blockID uint, contentHash string) error {
	var rows []models.NoteAppGrant
	if err := db.Where("block_id = ?", blockID).Find(&rows).Error; err != nil {
		return err
	}
	refs := make([]NoteAppGrantRef, 0, len(rows))
	for _, r := range rows {
		refs = append(refs, NoteAppGrantRef{ID: r.ID, Version: r.Version})
	}
	return ApproveNoteAppGrantRows(db, blockID, contentHash, nil, refs)
}

// DisableNoteAppGrants turns the named grants off at once. It returns how many
// rows it changed. The version goes up, so an approval prepared while the grant
// was on cannot turn it back on: a person must see the new state first.
func DisableNoteAppGrants(db *gorm.DB, blockID uint, names []string) (int64, error) {
	if len(names) == 0 {
		return 0, nil
	}
	res := db.Model(&models.NoteAppGrant{}).Where("block_id = ? AND name IN ?", blockID, names).
		Updates(map[string]any{"state": models.NoteAppGrantDisabled, "version": gorm.Expr("version + 1"), "updated_at": time.Now()})
	return res.RowsAffected, res.Error
}

// SetNoteAppGrantStateAtVersion sets a grant's state only while it is still at
// the version the caller wrote. A save that narrows a grant restores the old
// state after the replace; if anything changed the grant in between (a disable,
// an unshare), the version moved and the restore leaves that change alone.
func SetNoteAppGrantStateAtVersion(db *gorm.DB, grantID, version uint, state string) (bool, error) {
	res := db.Model(&models.NoteAppGrant{}).Where("id = ? AND version = ?", grantID, version).Update("state", state)
	return res.RowsAffected > 0, res.Error
}

// FirstEnabledNoteAppGrantBlock returns the id of the first app block of the
// note that holds an enabled grant, or 0 when it holds none. A non-nil approver
// narrows it to grants that account approved. The share gate asks it: a share
// (or a takeover of one) is what turns such a grant on for visitors.
func FirstEnabledNoteAppGrantBlock(db *gorm.DB, noteID uint, approver *uint) (uint, error) {
	q := db.Model(&models.NoteAppGrant{}).
		Joins("JOIN note_blocks ON note_blocks.id = note_app_grants.block_id").
		Where("note_blocks.note_id = ? AND note_blocks.type = ? AND note_app_grants.state = ?", noteID, "app", models.NoteAppGrantEnabled)
	if approver != nil {
		q = q.Where("note_app_grants.approved_by_user_id = ?", *approver)
	}
	var ids []uint
	if err := q.Order("note_app_grants.block_id").Limit(1).Pluck("note_app_grants.block_id", &ids).Error; err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}

// ResetNoteAppGrantsForNotes moves every enabled grant of the notes' app blocks
// to pending, keeping configs and published code. Stopping sharing calls it in
// the same transaction as the unshare, so sharing again exposes nothing until a
// person approves again. The version goes up, like a disable: an approval
// prepared before the unshare is stale.
func ResetNoteAppGrantsForNotes(db *gorm.DB, noteIDs []uint) error {
	if len(noteIDs) == 0 {
		return nil
	}
	sub := db.Model(&models.NoteBlock{}).Select("id").Where("note_id IN ? AND type = ?", noteIDs, "app")
	return db.Model(&models.NoteAppGrant{}).
		Where("state = ? AND block_id IN (?)", models.NoteAppGrantEnabled, sub).
		Updates(map[string]any{"state": models.NoteAppGrantPending, "version": gorm.Expr("version + 1"), "updated_at": time.Now()}).Error
}

// ResetNoteAppGrantsNotApprovedBy moves the note's enabled grants that the given
// account did not approve (or that no account approved) to pending. A sharer
// change calls it in the transaction that changes the sharer: with sign-in on a
// grant serves only while its approver is the sharer, so without the reset a
// later change back to the old sharer would bring the old approvals back to
// life without anybody approving anything.
func ResetNoteAppGrantsNotApprovedBy(db *gorm.DB, noteID uint, newSharer *uint) error {
	sub := db.Model(&models.NoteBlock{}).Select("id").Where("note_id = ? AND type = ?", noteID, "app")
	q := db.Model(&models.NoteAppGrant{}).Where("state = ? AND block_id IN (?)", models.NoteAppGrantEnabled, sub)
	if newSharer != nil {
		q = q.Where("(approved_by_user_id IS NULL OR approved_by_user_id <> ?)", *newSharer)
	}
	// The version goes up, like a disable: an approval prepared before the
	// takeover pins the old version and fails instead of turning the grant back
	// on. A person approving after the takeover re-reads the versions.
	return q.Updates(map[string]any{"state": models.NoteAppGrantPending, "version": gorm.Expr("version + 1"), "updated_at": time.Now()}).Error
}

// UpsertNoteAppCheck records the owner's draft preview's accessibility result
// for one version of the code.
func UpsertNoteAppCheck(db *gorm.DB, blockID uint, contentHash string, findings json.RawMessage) error {
	row := models.NoteAppCheck{BlockID: blockID, ContentHash: contentHash, Findings: types.JSON(findings), CheckedAt: time.Now()}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "block_id"}, {Name: "content_hash"}},
		DoUpdates: clause.AssignmentColumns([]string{"findings", "checked_at"}),
	}).Create(&row).Error
}

// GetNoteAppCheck returns the stored check for a version of the code, or nil.
func GetNoteAppCheck(db *gorm.DB, blockID uint, contentHash string) (*models.NoteAppCheck, error) {
	var row models.NoteAppCheck
	res := db.Where("block_id = ? AND content_hash = ?", blockID, contentHash).Limit(1).Find(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return nil, res.Error
	}
	return &row, nil
}

// UpsertNoteAppPublished records the content a human approved as the live app.
func UpsertNoteAppPublished(db *gorm.DB, blockID uint, contentHash string, content json.RawMessage, byUser *uint) error {
	row := models.NoteAppPublished{BlockID: blockID, ContentHash: contentHash, Content: types.JSON(content),
		PublishedByUserID: byUser, PublishedAt: time.Now()}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "block_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"content_hash", "content", "published_by_user_id", "published_at"}),
	}).Create(&row).Error
}

// GetNoteAppPublished returns the published snapshot, or nil when none exists.
func GetNoteAppPublished(db *gorm.DB, blockID uint) (*models.NoteAppPublished, error) {
	var row models.NoteAppPublished
	res := db.Where("block_id = ?", blockID).Limit(1).Find(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return nil, res.Error
	}
	return &row, nil
}

// getNoteAppPublishedHead is GetNoteAppPublished without the code: the hash and
// who published it, when only the hash is compared.
func getNoteAppPublishedHead(db *gorm.DB, blockID uint) (*models.NoteAppPublished, error) {
	var row models.NoteAppPublished
	res := db.Select("block_id, content_hash, published_by_user_id, published_at").Where("block_id = ?", blockID).Limit(1).Find(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return nil, res.Error
	}
	return &row, nil
}

// NoteAppPaused reports the block's kill switch; a block with no control row is not paused.
func NoteAppPaused(db *gorm.DB, blockID uint) (bool, error) {
	var row models.NoteAppControl
	res := db.Where("block_id = ?", blockID).Limit(1).Find(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return false, res.Error
	}
	return row.Paused, nil
}

// SetNoteAppPaused sets the kill switch.
func SetNoteAppPaused(db *gorm.DB, blockID uint, paused bool, byUser *uint) error {
	now := time.Now()
	row := models.NoteAppControl{BlockID: blockID, Paused: paused, PausedByUserID: byUser, PausedAt: &now}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "block_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"paused", "paused_by_user_id", "paused_at"}),
	}).Create(&row).Error
}

// CountNoteAppEntries counts a grant's entries (reservations included).
func CountNoteAppEntries(db *gorm.DB, grantID uint) (int64, error) {
	var n int64
	err := db.Model(&models.AppEntry{}).Where("grant_id = ?", grantID).Count(&n).Error
	return n, err
}

// LockNoteRow takes the note's row lock for the rest of the transaction. An
// approval that read the note's share and an unshare of the same note must not
// interleave on Postgres, where a read does not stop the other transaction: the
// note would end unshared with a grant left enabled, and sharing it again would
// bring that approval back to life. Both lock the note row first, in this order
// (note, then block and grants). SQLite takes its writer lock at BEGIN, so there
// it is a plain read.
func LockNoteRow(tx *gorm.DB, noteID uint) error {
	var locked models.Note
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", noteID).Take(&locked).Error
}

// lockNoteRowThenWrite is LockNoteRow for a transaction whose next statement is
// a write. The lock is a no-op write of the row: Postgres takes the same row
// lock, and a SQLite handle that begins deferred (a test fixture; the server's
// own driver begins IMMEDIATE) takes its writer lock before it reads anything,
// instead of failing a later write with SQLITE_BUSY_SNAPSHOT when another writer
// committed in between.
func lockNoteRowThenWrite(tx *gorm.DB, noteID uint) error {
	if err := tx.Exec("UPDATE notes SET id = id WHERE id = ?", noteID).Error; err != nil {
		return err
	}
	return LockNoteRow(tx, noteID)
}

// lockNoteAppBlockRows takes the row locks of a block's note and then of the
// block itself, for the rest of the transaction. A block that is already gone
// has nothing to lock.
func lockNoteAppBlockRows(tx *gorm.DB, blockID uint) error {
	var blk struct{ NoteID uint }
	res := tx.Model(&models.NoteBlock{}).Select("note_id").Where("id = ?", blockID).Limit(1).Find(&blk)
	if res.Error != nil || res.RowsAffected == 0 {
		return res.Error
	}
	if err := LockNoteRow(tx, blk.NoteID); err != nil {
		return err
	}
	var locked models.NoteBlock
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", blockID).Take(&locked).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

// unscopedTx lifts the principal's subtree filter from a handle.
func unscopedTx(tx *gorm.DB) *gorm.DB {
	if tx.Statement != nil && scopeFromContext(tx.Statement.Context) != nil {
		return tx.WithContext(context.WithValue(tx.Statement.Context, scopeCtxKey{}, (*scopeFilter)(nil)))
	}
	return tx
}

// DeleteNoteAppRowsForBlock removes every note-app row that hangs off a block.
// The entry notes stay, but the private keys of a collection grant's entries are
// removed from them first: the grant's config is the only marker saying which
// keys are private, and it goes with the grant. Every path that drops an app
// block (block delete, note delete, a replace import) reaches this function.
func DeleteNoteAppRowsForBlock(db *gorm.DB, blockID uint) ([]uint, error) {
	var strippedNoteIDs []uint
	err := db.Transaction(func(tx *gorm.DB) error {
		// The lock order every note app write follows: the note row, the block
		// row, then the grant rows. An approval holds the first two before it
		// touches a grant, so a delete that took grants first would deadlock
		// with it on Postgres. The locks ignore the caller's subtree: the delete
		// was already authorised against the note.
		if err := lockNoteAppBlockRows(unscopedTx(tx), blockID); err != nil {
			return err
		}
		var ids []uint
		if err := tx.Model(&models.NoteAppGrant{}).Where("block_id = ?", blockID).Pluck("id", &ids).Error; err != nil {
			return err
		}
		stored, err := ListNoteAppGrants(tx, blockID)
		if err != nil {
			return err
		}
		// The entry notes may sit in a group the deleting principal cannot see.
		wide := unscopedTx(tx)
		for _, g := range stored {
			if c := g.Grant.Collection; c != nil && len(c.PrivateFieldNames()) > 0 {
				stripped, err := StripNoteAppEntryMetaKeys(wide, g.Row.ID, c.PrivateFieldNames())
				if err != nil {
					return err
				}
				strippedNoteIDs = append(strippedNoteIDs, stripped...)
			}
		}
		if len(ids) > 0 {
			if err := tx.Where("grant_id IN ?", ids).Delete(&models.AppEntry{}).Error; err != nil {
				return err
			}
		}
		for _, m := range []any{&models.NoteAppGrant{}, &models.NoteAppPublished{}, &models.NoteAppControl{},
			&models.NoteAppHealth{}, &models.NoteAppCheck{}} {
			if err := tx.Where("block_id = ?", blockID).Delete(m).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return strippedNoteIDs, nil
}

// noteAppGrantEnv adapts a MahresourcesContext to AppGrantEnv. It answers for
// the context's principal, so build it from the saver's request context.
type noteAppGrantEnv struct{ ctx *MahresourcesContext }

// NoteAppGrantEnv returns the validator's view of the system for this context.
func (ctx *MahresourcesContext) NoteAppGrantEnv() AppGrantEnv { return noteAppGrantEnv{ctx} }

func (e noteAppGrantEnv) exists(model any, id uint) (bool, error) {
	var n int64
	if err := e.ctx.unscopedDB().Model(model).Where("id = ?", id).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (e noteAppGrantEnv) GroupExists(id uint) (bool, error) { return e.exists(&models.Group{}, id) }

func (e noteAppGrantEnv) NoteTypeExists(id uint) (bool, error) {
	return e.exists(&models.NoteType{}, id)
}

func (e noteAppGrantEnv) CanSeeGroup(id uint) (bool, error) {
	if !e.ctx.isScopedPrincipal() {
		return e.GroupExists(id)
	}
	return e.ctx.entityVisibleChecked(&models.Group{}, id)
}

func (e noteAppGrantEnv) CanWriteGroup(id uint) (bool, error) {
	p := e.ctx.principal
	if p != nil && !p.CanWrite() {
		return false, nil
	}
	return e.CanSeeGroup(id)
}

func (e noteAppGrantEnv) MissingTags(ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var found []uint
	if err := e.ctx.unscopedDB().Model(&models.Tag{}).Where("id IN ?", ids).Pluck("id", &found).Error; err != nil {
		return nil, err
	}
	have := map[uint]bool{}
	for _, id := range found {
		have[id] = true
	}
	var missing []uint
	for _, id := range ids {
		if !have[id] {
			missing = append(missing, id)
		}
	}
	return missing, nil
}

func (e noteAppGrantEnv) Unconfined() bool {
	p := e.ctx.principal
	return p == nil || !(p.IsGroupLimited())
}

func (e noteAppGrantEnv) GroupInSubtree(group, root uint) (bool, error) {
	ids, err := e.ctx.collectSubtreeGroupIDs(root)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if id == group {
			return true, nil
		}
	}
	return false, nil
}

func (e noteAppGrantEnv) PrivateFieldsElsewhere(noteID, blockID, scopeGroupID uint, everything bool) ([]AppPrivateField, error) {
	type row struct {
		models.NoteAppGrant
		NoteID uint
	}
	var rows []row
	err := e.ctx.unscopedDB().Table("note_app_grants AS g").
		Select("g.*, b.note_id AS note_id").
		Joins("JOIN note_blocks AS b ON b.id = g.block_id").
		Where("g.kind = ? AND g.block_id <> ?", models.NoteAppGrantKindCollection, blockID).
		Order("g.id ASC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	inScope := map[uint]bool{}
	if !everything && scopeGroupID != 0 {
		ids, err := e.ctx.collectSubtreeGroupIDs(scopeGroupID)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			inScope[id] = true
		}
	}
	var out []AppPrivateField
	for _, r := range rows {
		g, err := AppGrantFromStored(r.Name, r.Kind, r.Label, json.RawMessage(r.Config))
		if err != nil || g.Collection == nil {
			continue
		}
		reach := everything || r.NoteID == noteID || inScope[g.Collection.GroupID]
		if !reach {
			continue
		}
		for _, f := range g.Collection.PrivateFieldNames() {
			out = append(out, AppPrivateField{Grant: g.Label, Field: f})
		}
	}
	return out, nil
}

// noteAppOwnReach finds, for each query grant among grants (a block's grants,
// as stored or as a save would leave them), the collection grants whose visitors
// list only their own entries but whose group the query's scope reaches: the
// grants of the same block among grants, and the stored ones of every other
// app. Keyed like AppSummaryNames.OwnReach. A lookup that fails yields nothing
// for the summary rather than failing the read.
func (ctx *MahresourcesContext) noteAppOwnReach(blockID uint, grants []AppGrant) map[uint][]AppOwnReach {
	var queries []*AppQueryConfig
	var cands []AppOwnReach
	for _, g := range grants {
		switch {
		case g.Query != nil:
			queries = append(queries, g.Query)
		case g.Collection != nil && g.Collection.GroupID != 0 && ownScopedLister(g.Collection):
			cands = append(cands, AppOwnReach{GroupID: g.Collection.GroupID, Grant: g.Label})
		}
	}
	if len(queries) == 0 {
		return nil
	}
	var rows []models.NoteAppGrant
	if err := ctx.unscopedDB().Where("kind = ? AND block_id <> ?", models.NoteAppGrantKindCollection, blockID).
		Order("id ASC").Find(&rows).Error; err != nil {
		return nil
	}
	for _, r := range rows {
		g, err := AppGrantFromStored(r.Name, r.Kind, r.Label, json.RawMessage(r.Config))
		if err == nil && g.Collection != nil && g.Collection.GroupID != 0 && ownScopedLister(g.Collection) {
			cands = append(cands, AppOwnReach{GroupID: g.Collection.GroupID, Grant: g.Label})
		}
	}
	out := map[uint][]AppOwnReach{}
	for _, q := range queries {
		key := ownReachKey(q)
		if _, done := out[key]; done {
			continue
		}
		inScope := map[uint]bool{}
		if q.Scope != AppScopeEverything {
			ids, err := ctx.collectSubtreeGroupIDs(q.ScopeGroupID)
			if err != nil {
				continue
			}
			for _, id := range ids {
				inScope[id] = true
			}
		}
		seen := map[AppOwnReach]bool{}
		for _, c := range cands {
			if (q.Scope == AppScopeEverything || inScope[c.GroupID]) && !seen[c] {
				seen[c] = true
				out[key] = append(out[key], c)
			}
		}
	}
	return out
}

// ownScopedLister is a collection grant that lets visitors list, but only the
// entries made in their own browser.
func ownScopedLister(c *AppCollectionConfig) bool {
	return c.Permits(AppPermList) && c.ListScope != AppScopeAll
}

// sameJSON compares two JSON documents by value: Postgres jsonb reorders keys
// and drops whitespace, so a byte comparison would see a change in every
// stored grant.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// ---- Entry reservations ----------------------------------------------------

// noteAppReservationTTL is how long a reservation (an app_entries row with no
// note yet) counts toward maxEntries. A var so a test can shorten it.
var noteAppReservationTTL = 5 * time.Minute

// noteAppReserve is the create path's first step. In one transaction on the
// transaction's own handle (never a second connection) it takes the grant's row
// lock with a write-first UPDATE, re-reads and re-checks everything the call
// depends on, drops orphan and stale rows, counts what is live, and either
// inserts a reservation or reports limit_reached.
//
// The write-first form is the project's SQLite convention too: on SQLite the
// IMMEDIATE transaction already serializes writers, and on Postgres the row lock
// makes each create's count run after every earlier create's reservation
// committed (READ COMMITTED).
//
// The count runs on the unscoped transaction handle, so an entry the owner
// moved out of the sharer's subtree still counts.
func (ctx *MahresourcesContext) noteAppReserve(noteID, blockID uint, g StoredAppGrant, maxEntries int, gp appGateParams, visitorHash, source string) (uint, *NoteAppError) {
	var resID uint
	var refusal *NoteAppError
	err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		db := tx.unscopedDB()
		if err := db.Model(&models.NoteAppGrant{}).Where("id = ?", g.Row.ID).Update("updated_at", time.Now()).Error; err != nil {
			return err
		}
		if e := tx.noteAppRecheckGrant(db, noteID, blockID, g, gp); e != nil {
			refusal = e
			return nil
		}
		// Orphans (the note was deleted by any path) never count and are removed.
		if err := db.Exec("DELETE FROM app_entries WHERE grant_id = ? AND note_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM notes WHERE notes.id = app_entries.note_id)", g.Row.ID).Error; err != nil {
			return err
		}
		var reservations []models.AppEntry
		if err := db.Where("grant_id = ? AND note_id IS NULL", g.Row.ID).Find(&reservations).Error; err != nil {
			return err
		}
		fresh := 0
		cutoff := time.Now().Add(-noteAppReservationTTL)
		for _, r := range reservations {
			if r.CreatedAt.Before(cutoff) {
				if err := db.Delete(&models.AppEntry{}, r.ID).Error; err != nil {
					return err
				}
				continue
			}
			fresh++
		}
		var live int64
		if err := db.Model(&models.AppEntry{}).Where("grant_id = ? AND note_id IS NOT NULL", g.Row.ID).Count(&live).Error; err != nil {
			return err
		}
		if int(live)+fresh >= maxEntries {
			refusal = noteAppErr(NoteAppLimitReached, noteAppMsgLimitReached, "maxEntries")
			return nil
		}
		pid, err := models.NewAppEntryPublicID()
		if err != nil {
			return err
		}
		row := models.AppEntry{GrantID: g.Row.ID, PublicID: pid, VisitorHash: visitorHash, Source: source}
		if err := db.Create(&row).Error; err != nil {
			return err
		}
		resID = row.ID
		return nil
	})
	if err != nil {
		return 0, errAppUnavailable("reserve failed")
	}
	if refusal != nil {
		return 0, refusal
	}
	return resID, nil
}

// noteAppCommitReservation links the created note to its reservation. When the
// reservation is gone (a plugin hook ran past the TTL and the next reserve
// swept it), the entry row is inserted afresh so the note is never orphaned;
// maxEntries can then be exceeded by at most the number of such over-long
// creates. It returns the entry's public id.
func (ctx *MahresourcesContext) noteAppCommitReservation(resID, grantID, noteID uint, visitorHash, source string) (string, error) {
	db := ctx.unscopedDB()
	var row models.AppEntry
	res := db.Where("id = ? AND note_id IS NULL", resID).Limit(1).Find(&row)
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected > 0 {
		upd := db.Model(&models.AppEntry{}).Where("id = ? AND note_id IS NULL", resID).
			Updates(map[string]any{"note_id": noteID, "visitor_hash": visitorHash, "updated_at": time.Now()})
		if upd.Error != nil {
			return "", upd.Error
		}
		if upd.RowsAffected > 0 {
			return row.PublicID, nil
		}
	}
	pid, err := models.NewAppEntryPublicID()
	if err != nil {
		return "", err
	}
	n := noteID
	fresh := models.AppEntry{GrantID: grantID, NoteID: &n, PublicID: pid, VisitorHash: visitorHash, Source: source}
	if err := db.Create(&fresh).Error; err != nil {
		return "", err
	}
	return pid, nil
}

// noteAppReleaseReservation deletes a reservation that did not become an entry.
func (ctx *MahresourcesContext) noteAppReleaseReservation(resID uint) error {
	return ctx.unscopedDB().Where("id = ? AND note_id IS NULL", resID).Delete(&models.AppEntry{}).Error
}

// ---- Cleanup on deletion ---------------------------------------------------

// deleteNoteAppRowsForNote is the explicit cleanup a note's deletion runs inside
// its transaction (Postgres migrates with foreign keys disabled, so nothing
// cascades): the app_entries row that points at the note, and every note-app
// row of the app blocks the note owns.
//
// A database without the tables (a focused test fixture; a real deployment
// always migrates them) has no entries to remove, and on Postgres a statement
// against a missing table would abort the surrounding transaction, so the
// catalog is asked first. A positive answer is remembered.
func (ctx *MahresourcesContext) deleteNoteAppRowsForNote(db *gorm.DB, noteID uint) ([]uint, error) {
	if ctx.noteAppTables == nil || !ctx.noteAppTables.Load() {
		if !db.Migrator().HasTable(&models.AppEntry{}) {
			return nil, nil
		}
		if ctx.noteAppTables != nil {
			ctx.noteAppTables.Store(true)
		}
	}
	// The note row first, as every note app write takes it (see LockNoteRow).
	if err := LockNoteRow(unscopedTx(db), noteID); err != nil {
		return nil, err
	}
	if err := db.Where("note_id = ?", noteID).Delete(&models.AppEntry{}).Error; err != nil {
		return nil, err
	}
	return ctx.deleteNoteAppBlockRows(db, noteID)
}

// deleteNoteAppBlockRows removes the note-app rows that hang off the note's app
// blocks (grants, published code, pause, health, checks and their entry rows),
// for a path that deletes the blocks without deleting the note: a replace import
// does. The entry notes stay. Returns the IDs of entry notes whose private meta
// keys were stripped so callers can re-evaluate concrete conflicts post-commit.
func (ctx *MahresourcesContext) deleteNoteAppBlockRows(db *gorm.DB, noteID uint) ([]uint, error) {
	if ctx.noteAppTables == nil || !ctx.noteAppTables.Load() {
		if !db.Migrator().HasTable(&models.AppEntry{}) {
			return nil, nil
		}
		if ctx.noteAppTables != nil {
			ctx.noteAppTables.Store(true)
		}
	}
	var blockIDs []uint
	if err := db.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", noteID, "app").Order("id ASC").Pluck("id", &blockIDs).Error; err != nil {
		return nil, err
	}
	var strippedNoteIDs []uint
	for _, id := range blockIDs {
		stripped, err := DeleteNoteAppRowsForBlock(db, id)
		if err != nil {
			return nil, err
		}
		strippedNoteIDs = append(strippedNoteIDs, stripped...)
	}
	return strippedNoteIDs, nil
}

// NoteAppEntryRow is one entry with its note, for the owner's entries view.
type NoteAppEntryRow struct {
	PublicID  string
	Source    string
	CreatedAt time.Time
	NoteID    uint
	NoteName  string
	Meta      []byte
}

// noteAppEntryScope joins a grant's entries to their live notes, optionally
// only those of one source (visitor or preview).
func noteAppEntryScope(db *gorm.DB, grantID uint, source string) *gorm.DB {
	q := db.Model(&models.AppEntry{}).
		Joins("JOIN notes ON notes.id = app_entries.note_id").
		Where("app_entries.grant_id = ?", grantID)
	if source != "" {
		q = q.Where("app_entries.source = ?", source)
	}
	return q
}

// CountLiveNoteAppEntries counts a grant's entries whose note still exists,
// optionally only those of one source.
func CountLiveNoteAppEntries(db *gorm.DB, grantID uint, source string) (int64, error) {
	var n int64
	err := noteAppEntryScope(db, grantID, source).Count(&n).Error
	return n, err
}

// ListNoteAppEntryNoteIDs returns the note ids of a grant's live entries,
// optionally only those of one source: what a bulk cleanup deletes.
func ListNoteAppEntryNoteIDs(db *gorm.DB, grantID uint, source string) ([]uint, error) {
	ids := []uint{}
	err := noteAppEntryScope(db, grantID, source).Order("app_entries.id DESC").Pluck("notes.id", &ids).Error
	return ids, err
}

// StripNoteAppEntryMetaKeys removes the given meta keys from the notes of a
// grant's live entries. Removing a collection grant calls it when the owner asked
// for the grant's private fields to go with it: once the grant is gone nothing
// marks those keys private, so they must not stay on notes a query can read. It
// reads and writes in batches by note id, on db (the caller's transaction).
func StripNoteAppEntryMetaKeys(db *gorm.DB, grantID uint, keys []string) ([]uint, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	var strippedIDs []uint
	var after uint
	for {
		var rows []struct {
			ID   uint
			Meta []byte
		}
		if err := noteAppEntryScope(db, grantID, "").
			Select("notes.id AS id, notes.meta AS meta").Where("notes.id > ?", after).
			Order("notes.id ASC").Limit(appDescriptionBatch).Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			after = r.ID
			meta := appMetaMap(r.Meta)
			changed := false
			for _, k := range keys {
				if _, ok := meta[k]; ok {
					delete(meta, k)
					changed = true
				}
			}
			if !changed {
				continue
			}
			raw, err := json.Marshal(meta)
			if err != nil {
				return nil, err
			}
			if err := db.Model(&models.Note{}).Where("id = ?", r.ID).Update("meta", types.JSON(raw)).Error; err != nil {
				return nil, err
			}
			strippedIDs = append(strippedIDs, r.ID)
		}
		if len(rows) < appDescriptionBatch {
			return strippedIDs, nil
		}
	}
}

// CountNoteAppGroupNotesOutsideEntries counts the notes owned by a group that
// are not entries of the given grant.
func CountNoteAppGroupNotesOutsideEntries(db *gorm.DB, groupID, grantID uint) (int64, error) {
	var n int64
	err := db.Model(&models.Note{}).
		Where("owner_id = ?", groupID).
		Where("id NOT IN (?)", db.Model(&models.AppEntry{}).Select("note_id").Where("grant_id = ? AND note_id IS NOT NULL", grantID)).
		Count(&n).Error
	return n, err
}

// ListNoteAppEntryRows pages a grant's live entries, newest first, optionally
// only those of one source. Meta carries every field, the private ones
// included: this is the owner's view.
func ListNoteAppEntryRows(db *gorm.DB, grantID uint, source string, offset, limit int) ([]NoteAppEntryRow, error) {
	var rows []NoteAppEntryRow
	err := noteAppEntryScope(db, grantID, source).
		Select("app_entries.public_id AS public_id, app_entries.source AS source, app_entries.created_at AS created_at, notes.id AS note_id, notes.name AS note_name, notes.meta AS meta").
		Order("app_entries.id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, err
}

// appDescriptionBatch is how many entry notes one regeneration step reads.
const appDescriptionBatch = 500

// noteAppRegenerateEntryDescriptions rewrites the generated description of every
// entry note of a collection grant from its current meta and the given config,
// an empty description included: after a field stopped being searchable the
// stale text must go, not be left as it is. Entries are read in id order, in
// batches, on db (the caller's transaction).
func noteAppRegenerateEntryDescriptions(db *gorm.DB, grantID uint, c *AppCollectionConfig) error {
	var after uint
	for {
		var rows []struct {
			ID          uint
			NoteID      uint
			Meta        []byte
			Description string
		}
		if err := db.Model(&models.AppEntry{}).
			Joins("JOIN notes ON notes.id = app_entries.note_id").
			Select("app_entries.id AS id, notes.id AS note_id, notes.meta AS meta, notes.description AS description").
			Where("app_entries.grant_id = ? AND app_entries.id > ?", grantID, after).
			Order("app_entries.id ASC").Limit(appDescriptionBatch).Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			after = r.ID
			desc := appGeneratedDescription(c, appMetaMap(r.Meta))
			if desc == r.Description {
				continue
			}
			if err := db.Model(&models.Note{}).Where("id = ?", r.NoteID).Update("description", desc).Error; err != nil {
				return err
			}
		}
		if len(rows) < appDescriptionBatch {
			return nil
		}
	}
}
