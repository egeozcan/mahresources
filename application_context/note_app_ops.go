package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/types"
	"mahresources/mrql"
)

// Reads for the note-app dispatcher. These are methods on *MahresourcesContext
// so the dispatch operations (methods on appActor, note_app_dispatch.go) can
// reach the database only by calling them on actor.ctx. Writes are in
// note_app_store.go.

// appSnapshot is everything a call needs to know about an app block and the
// note around it, read at one moment.
type appSnapshot struct {
	Block      models.NoteBlock
	ShareToken *string
	SharedBy   *uint
	Paused     bool
	Published  *models.NoteAppPublished
	Grants     []StoredAppGrant
	// Title is the draft's title (draft mode only).
	Title string
	// db is kept by a call snapshot, whose Published lacks its Content until
	// publishedTitle reads it.
	db *gorm.DB
}

// noteAppSnapshot reads the block (it must be an app block of noteID), the
// note's share state, the pause flag, the published code and the grants, all
// through db. A missing block or note is not_found; a read failure unavailable.
func (ctx *MahresourcesContext) noteAppSnapshot(db *gorm.DB, noteID, blockID uint, withDraft bool) (*appSnapshot, *NoteAppError) {
	return ctx.readNoteAppSnapshot(db, noteID, blockID, withDraft, false)
}

// noteAppCallSnapshot is noteAppSnapshot for a call, which gates on the
// published hash and rarely needs the published code (up to 512 KiB): that is
// read only when a call asks for the title (publishedTitle).
func (ctx *MahresourcesContext) noteAppCallSnapshot(db *gorm.DB, noteID, blockID uint) (*appSnapshot, *NoteAppError) {
	return ctx.readNoteAppSnapshot(db, noteID, blockID, false, true)
}

func (ctx *MahresourcesContext) readNoteAppSnapshot(db *gorm.DB, noteID, blockID uint, withDraft, publishedHead bool) (*appSnapshot, *NoteAppError) {
	var s appSnapshot
	if publishedHead {
		s.db = db
	}
	cols := "id, note_id, type"
	if withDraft {
		cols += ", content"
	}
	res := db.Model(&models.NoteBlock{}).Select(cols).
		Where("id = ? AND note_id = ? AND type = ?", blockID, noteID, "app").Limit(1).Find(&s.Block)
	if res.Error != nil {
		return nil, errAppUnavailable("block read failed")
	}
	if res.RowsAffected == 0 {
		return nil, errAppDeadToken("no such app block")
	}
	var note models.Note
	res = db.Model(&models.Note{}).Select("id, share_token, share_created_by_user_id").Where("id = ?", noteID).Limit(1).Find(&note)
	if res.Error != nil {
		return nil, errAppUnavailable("note read failed")
	}
	if res.RowsAffected == 0 {
		return nil, errAppDeadToken("no such note")
	}
	s.ShareToken, s.SharedBy = note.ShareToken, note.ShareCreatedByUserId

	var err error
	if s.Paused, err = NoteAppPaused(db, blockID); err != nil {
		return nil, errAppUnavailable("pause read failed")
	}
	if publishedHead {
		s.Published, err = getNoteAppPublishedHead(db, blockID)
	} else {
		s.Published, err = GetNoteAppPublished(db, blockID)
	}
	if err != nil {
		return nil, errAppUnavailable("published read failed")
	}
	if s.Grants, err = ListNoteAppGrants(db, blockID); err != nil {
		return nil, errAppUnavailable("grants read failed")
	}
	if withDraft {
		if c, err := block_types.ParseAppContent(json.RawMessage(s.Block.Content)); err == nil {
			s.Title = c.Title
		}
	}
	return &s, nil
}

// gateParams are the facts a grant gate compares against.
type appGateParams struct {
	visitor  bool
	token    string
	authOn   bool
	sharerID *uint
}

// visitorGate is the checks that apply to a share-server call before any grant
// is looked at: the token is the note's current one, and the app is not paused.
func (s *appSnapshot) visitorGate(p appGateParams) *NoteAppError {
	if s.ShareToken == nil || !noteAppTokenEqual(*s.ShareToken, p.token) {
		return errAppDeadToken("token is not current")
	}
	if s.Paused {
		return errAppGrantRefused("paused")
	}
	return nil
}

// findGrant returns the stored grant with the name.
func (s *appSnapshot) findGrant(name string) *StoredAppGrant {
	for i := range s.Grants {
		if s.Grants[i].Row.Name == name {
			return &s.Grants[i]
		}
	}
	return nil
}

func (s *appSnapshot) findGrantID(id uint) *StoredAppGrant {
	for i := range s.Grants {
		if s.Grants[i].Row.ID == id {
			return &s.Grants[i]
		}
	}
	return nil
}

// gateGrant refuses a grant that does not serve right now: it must be enabled,
// approved for the code that is published, and (auth on, share-server calls)
// approved by the account the visitor runs as.
func (s *appSnapshot) gateGrant(g *StoredAppGrant, p appGateParams) *NoteAppError {
	if g == nil {
		return errAppGrantRefused("no such grant")
	}
	if g.Row.State != models.NoteAppGrantEnabled {
		return errAppGrantRefused("grant is " + g.Row.State)
	}
	if s.Published == nil || g.Row.ApprovedContentHash != s.Published.ContentHash {
		return errAppGrantRefused("grant is not approved for the published code")
	}
	if p.visitor && p.authOn {
		if s.SharedBy == nil || p.sharerID == nil || *s.SharedBy != *p.sharerID {
			return errAppGrantRefused("the sharer changed")
		}
		if g.Row.ApprovedByUserID == nil || *g.Row.ApprovedByUserID != *p.sharerID {
			return errAppGrantRefused("approved by a different account than the sharer")
		}
	}
	return nil
}

// noteAppRecheckGrant re-reads the snapshot through db and runs the gates again
// for the grant a request started with: still the same config, still enabled and
// approved for the published code, the token still current, not paused, and the
// sharer still the approver. It runs under the reserve step's grant lock, and
// again after the entry is created and immediately before an update or delete.
func (ctx *MahresourcesContext) noteAppRecheckGrant(db *gorm.DB, noteID, blockID uint, started StoredAppGrant, p appGateParams) *NoteAppError {
	s, e := ctx.noteAppCallSnapshot(db, noteID, blockID)
	if e != nil {
		return e
	}
	if p.visitor {
		if e := s.visitorGate(p); e != nil {
			return e
		}
	}
	g := s.findGrantID(started.Row.ID)
	if g != nil && !sameJSON(g.Row.Config, started.Row.Config) {
		return errAppGrantRefused("grant changed during the request")
	}
	return s.gateGrant(g, p)
}

// ---- Entries ---------------------------------------------------------------

// noteAppEntryRow is an app_entries row joined to a live note.
type noteAppEntryRow struct {
	PublicID    string
	NoteID      uint
	VisitorHash string
}

// noteAppFindEntry returns the grant's entry with the public id, only while its
// note exists. nil means no such entry for that grant.
func (ctx *MahresourcesContext) noteAppFindEntry(grantID uint, publicID string) (*noteAppEntryRow, error) {
	if !models.IsAppEntryPublicID(publicID) {
		return nil, nil
	}
	var rows []noteAppEntryRow
	err := ctx.unscopedDB().Table("app_entries").
		Select("app_entries.public_id AS public_id, app_entries.note_id AS note_id, app_entries.visitor_hash AS visitor_hash").
		Joins("JOIN notes ON notes.id = app_entries.note_id").
		Where("app_entries.grant_id = ? AND app_entries.public_id = ?", grantID, publicID).
		Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// noteAppWhere is the optional exact match of a list call.
type noteAppWhere struct {
	field string
	value any
}

// noteAppListEntryRows returns a page of the grant's entries that have a live
// note, newest first. ownerHash non-empty restricts to that visitor's entries.
// The page is read on the unscoped handle (the three note-app tables have no
// owner column); the caller loads the notes through the scoped actor, so an
// entry whose note left the sharer's subtree drops out.
func (ctx *MahresourcesContext) noteAppListEntryRows(grantID uint, ownOnly bool, ownerHash string, where *noteAppWhere, offset, limit int) ([]noteAppEntryRow, error) {
	q := ctx.unscopedDB().Table("app_entries").
		Select("app_entries.public_id AS public_id, app_entries.note_id AS note_id, app_entries.visitor_hash AS visitor_hash").
		Joins("JOIN notes ON notes.id = app_entries.note_id").
		Where("app_entries.grant_id = ?", grantID)
	if ownOnly {
		q = q.Where("app_entries.visitor_hash = ?", ownerHash)
	}
	if where != nil {
		q = q.Where(types.JSONQuery("notes.meta").Operation(types.OperatorEquals, where.value, where.field))
	}
	var rows []noteAppEntryRow
	err := q.Order("notes.created_at DESC, notes.id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, err
}

// noteAppLoadNotes reads notes by id through this context, so a scoped actor
// sees only notes inside its subtree.
func (ctx *MahresourcesContext) noteAppLoadNotes(ids []uint) (map[uint]models.Note, error) {
	out := map[uint]models.Note{}
	if len(ids) == 0 {
		return out, nil
	}
	var notes []models.Note
	if err := ctx.db.Where("id IN ?", ids).Find(&notes).Error; err != nil {
		return nil, err
	}
	for _, n := range notes {
		out[n.ID] = n
	}
	return out, nil
}

// noteAppEntryNoteIDs returns which of the notes are app entries.
func (ctx *MahresourcesContext) noteAppEntryNoteIDs(ids []uint) (map[uint]bool, error) {
	out := map[uint]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	var found []uint
	if err := ctx.unscopedDB().Model(&models.AppEntry{}).Where("note_id IN ?", ids).Pluck("note_id", &found).Error; err != nil {
		return nil, err
	}
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}

// noteAppPrivateMetaKeys returns the meta keys that are private in an enabled
// collection grant whose group lies inside the query's scope (all of them for
// "everything"). It is computed on every call from the small grants table, so
// a group moved into the scope after both grants were approved still hides the
// key from the query.
func (ctx *MahresourcesContext) noteAppPrivateMetaKeys(scopeGroupID uint, everything bool) (map[string]bool, error) {
	var rows []models.NoteAppGrant
	if err := ctx.unscopedDB().Where("kind = ? AND state = ?", models.NoteAppGrantKindCollection, models.NoteAppGrantEnabled).
		Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	var inScope map[uint]bool
	keys := map[string]bool{}
	for _, r := range rows {
		g, err := AppGrantFromStored(r.Name, r.Kind, r.Label, json.RawMessage(r.Config))
		if err != nil || g.Collection == nil {
			continue
		}
		private := g.Collection.PrivateFieldNames()
		if len(private) == 0 {
			continue
		}
		if !everything {
			if inScope == nil {
				inScope = map[uint]bool{}
				ids, err := ctx.collectSubtreeGroupIDs(scopeGroupID)
				if err != nil {
					return nil, err
				}
				for _, id := range ids {
					inScope[id] = true
				}
			}
			if !inScope[g.Collection.GroupID] {
				continue
			}
		}
		for _, k := range private {
			keys[k] = true
		}
	}
	return keys, nil
}

// noteAppLoadTags reads tag names for the page's entities, by entity kind.
func (ctx *MahresourcesContext) noteAppLoadTags(kind string, ids []uint) (map[uint][]string, error) {
	out := map[uint][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var join, col string
	switch kind {
	case "note":
		join, col = "note_tags", "note_id"
	case "resource":
		join, col = "resource_tags", "resource_id"
	case "group":
		join, col = "group_tags", "group_id"
	default:
		return out, nil
	}
	var rows []struct {
		EntityID uint
		Name     string
	}
	err := ctx.db.Table(join).
		Select(join+"."+col+" AS entity_id, tags.name AS name").
		Joins("JOIN tags ON tags.id = "+join+".tag_id").
		Where(join+"."+col+" IN ?", ids).
		Order("tags.name ASC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.EntityID] = append(out[r.EntityID], r.Name)
	}
	return out, nil
}

// CountMRQLParsed returns how many rows a parsed, bound and validated
// single-entity query matches, ignoring ORDER BY, LIMIT and OFFSET. It is the
// count countCrossEntity makes for the [mrql] shortcode, with the principal's
// scope translation and the same timeout.
func (ctx *MahresourcesContext) CountMRQLParsed(reqCtx context.Context, parsed *mrql.Query) (int64, error) {
	opts, deny, err := ctx.mrqlQueryTranslateOptions(parsed)
	if err != nil {
		return 0, err
	}
	if deny {
		return 0, nil
	}
	et := mrql.ExtractEntityType(parsed)
	if et == mrql.EntityUnspecified {
		return 0, errors.New("a counted query must target one entity")
	}
	return ctx.countCrossEntity(reqCtx, parsed, opts, et)
}

var appEntityNumRE = regexp.MustCompile(`&#(\d{1,7});`)

// decodeAppDescription undoes the numeric-entity encoding a generated entry
// description carries (the encoding exists only for the markdown render path),
// so a query that projects description returns the stored text.
func decodeAppDescription(s string) string {
	return appEntityNumRE.ReplaceAllStringFunc(s, func(m string) string {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(m, "&#"), ";"))
		if err != nil || n <= 0 || n > 0x10FFFF {
			return m
		}
		return string(rune(n))
	})
}
