package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"
	"mahresources/models"
)

// The dispatcher's entry point and its operations. The operations are methods on
// appActor: they reach the database only through actor.ctx, which is bound to
// the principal appPrincipalFor chose. internal/arch/note_app_actor_test.go
// fails the build if a function here other than the entry point takes or
// receives a *MahresourcesContext, refers to a .db field, or builds a context.

// noteAppCallBudget is the whole call's limit, shorter than the share server's
// 15 s write timeout, so a slow call ends as timeout rather than a dropped
// connection.
const noteAppCallBudget = 12 * time.Second

// noteAppMaxArgsBytes is the largest call body the dispatcher accepts (the
// share route's own cap is the same).
const noteAppMaxArgsBytes = 64 << 10

// noteAppListPageSize is the entries a list call returns.
const noteAppListPageSize = 100

// noteAppMaxListPage bounds a list call's page.
const noteAppMaxListPage = 1000

// DispatchNoteAppCall runs one bridge call and returns the JSON object to send
// back, or the refusal.
//
// Published mode is a visitor on the share server: the note's current share
// token is required, the per-token and per-address budgets apply once the token
// and block resolve, and every grant must be enabled and approved for the
// published code. Preview mode is the owner's live run of the published code as
// the caller. Draft mode is the sample-data dispatcher.
func (ctx *MahresourcesContext) DispatchNoteAppCall(r context.Context, in NoteAppCallInput) (res NoteAppCallResult, nerr *NoteAppError) {
	// A bug or a panicking plugin hook ends this call as unavailable; it never
	// takes the share server's handler down with a half-written response.
	defer func() {
		if p := recover(); p != nil {
			res, nerr = NoteAppCallResult{}, errAppUnavailable(fmt.Sprintf("panic: %v", p))
		}
	}()
	if r == nil {
		r = context.Background()
	}
	r, cancel := context.WithTimeout(r, noteAppCallBudget)
	defer cancel()
	if len(in.Args) > noteAppMaxArgsBytes {
		return NoteAppCallResult{}, noteAppErr(NoteAppTooLarge, noteAppMsgTooLarge, "args")
	}

	switch in.Mode {
	case NoteAppModeDraft:
		return ctx.noteAppDraftCall(in)
	case NoteAppModePublished, NoteAppModePreview:
	default:
		return NoteAppCallResult{}, errAppInvalid(map[string]string{"mode": "Unknown mode."})
	}
	preview := in.Mode == NoteAppModePreview

	snap, e := ctx.noteAppCallSnapshot(ctx.unscopedDB(), in.NoteID, in.BlockID)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	var gp appGateParams
	if preview {
		if !ctx.NoteVisible(in.NoteID) {
			return NoteAppCallResult{}, errAppDeadToken("note is outside the caller's scope")
		}
	} else {
		gp = appGateParams{visitor: true, token: in.ShareToken, authOn: ctx.AuthEnabled()}
		if e := snap.tokenGate(gp); e != nil {
			return NoteAppCallResult{}, e
		}
		// The token and block resolved, so this request counts, unless the route
		// already counted it before it read the app.
		if !in.RateLimited {
			if e := ctx.SpendNoteAppCall(in.ShareToken, in.ClientIP, in.Op); e != nil {
				return NoteAppCallResult{}, e
			}
		}
		if e := snap.pauseGate(); e != nil {
			return NoteAppCallResult{}, e
		}
	}

	note := models.Note{ID: in.NoteID, ShareCreatedByUserId: snap.SharedBy}
	actor, e := ctx.appPrincipalFor(r, &note, preview)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	gp.sharerID = actor.sharerID
	return actor.dispatch(snap, gp, in)
}

func noteAppCallClassOf(op string) NoteAppCallClass {
	switch op {
	case "create", "update", "delete":
		return NoteAppCallWrite
	case "query":
		return NoteAppCallQuery
	}
	return NoteAppCallRead
}

func (a appActor) dispatch(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	switch in.Op {
	case "info":
		return a.info(snap, gp, in)
	case "list":
		return a.list(snap, gp, in)
	case "create":
		return a.create(snap, gp, in)
	case "update":
		return a.update(snap, gp, in)
	case "delete":
		if a.preview {
			return NoteAppCallResult{}, noteAppErr(NoteAppForbidden, "Delete entries from the entries view.", "preview delete")
		}
		return a.remove(snap, gp, in)
	case "query":
		return a.query(snap, gp, in)
	}
	return NoteAppCallResult{}, errAppInvalid(map[string]string{"op": "Unknown operation."})
}

// grantFor finds the named grant, runs the gates and checks its kind.
func (a appActor) grantFor(snap *appSnapshot, gp appGateParams, in NoteAppCallInput, kind string) (*StoredAppGrant, *NoteAppError) {
	g := snap.findGrant(in.Grant)
	if e := snap.gateGrant(g, gp); e != nil {
		return nil, e
	}
	if g.Grant.Kind != kind {
		return nil, errAppPermRefused("grant is not a " + kind + " grant")
	}
	return g, nil
}

// collectionReady refuses a collection operation the sharer cannot carry out
// right now: its group is gone or outside the sharer's subtree, or (for a
// write) the sharer may not write there.
func (a appActor) collectionReady(c *AppCollectionConfig, write bool) *NoteAppError {
	env := a.ctx.NoteAppGrantEnv()
	var ok bool
	var err error
	if write {
		if !a.canWrite {
			return errAppUnavailable("sharer cannot write")
		}
		ok, err = env.CanWriteGroup(c.GroupID)
	} else {
		ok, err = env.CanSeeGroup(c.GroupID)
	}
	if err != nil || !ok {
		return errAppUnavailable("target group is gone or outside the sharer's reach")
	}
	return nil
}

// ---- info ------------------------------------------------------------------

func (a appActor) info(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	if _, e := decodeAppArgs(in.Args, nil); e != nil {
		return NoteAppCallResult{}, e
	}
	title, _ := snap.publishedTitle()
	grants := []any{}
	for i := range snap.Grants {
		g := &snap.Grants[i]
		if snap.gateGrant(g, gp) != nil {
			continue
		}
		grants = append(grants, appInfoGrant(g, false))
	}
	return NoteAppCallResult{Body: map[string]any{
		"title":        title,
		"grants":       grants,
		"visitorKnown": in.VisitorKnown,
	}}, nil
}

// ---- list ------------------------------------------------------------------

func (a appActor) list(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	g, e := a.grantFor(snap, gp, in, AppKindCollection)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	c := g.Grant.Collection
	if !c.Permits(AppPermList) {
		return NoteAppCallResult{}, errAppPermRefused("list not granted")
	}
	args, e := decodeAppArgs(in.Args, []string{"page", "where"})
	if e != nil {
		return NoteAppCallResult{}, e
	}
	page, fe := appPageArg(args, noteAppMaxListPage)
	if fe != nil {
		return NoteAppCallResult{}, errAppInvalid(fe)
	}
	where, fe := appWhereArg(c, args["where"])
	if fe != nil {
		return NoteAppCallResult{}, errAppInvalid(fe)
	}
	if e := a.collectionReady(c, false); e != nil {
		return NoteAppCallResult{}, e
	}

	own := c.ListScope != AppScopeAll && !a.preview
	if own && in.VisitorHash == "" {
		return NoteAppCallResult{Body: map[string]any{"entries": []any{}, "hasMore": false}}, nil
	}
	rows, err := a.ctx.noteAppListEntryRows(g.Row.ID, own, in.VisitorHash, where, (page-1)*noteAppListPageSize, noteAppListPageSize+1)
	if err != nil {
		return NoteAppCallResult{}, errAppUnavailable("entries read failed")
	}
	hasMore := len(rows) > noteAppListPageSize
	if hasMore {
		rows = rows[:noteAppListPageSize]
	}
	ids := make([]uint, len(rows))
	for i, r := range rows {
		ids[i] = r.NoteID
	}
	notes, err := a.ctx.noteAppLoadNotes(ids)
	if err != nil {
		return NoteAppCallResult{}, errAppUnavailable("notes read failed")
	}
	entries := []any{}
	for _, r := range rows {
		n, visible := notes[r.NoteID]
		if !visible {
			continue // the owner moved the note out of the sharer's subtree
		}
		mine := a.preview || noteAppSameVisitor(in.VisitorHash, r.VisitorHash)
		entries = append(entries, appEntryView(c, r.PublicID, &n, mine))
	}
	return NoteAppCallResult{Body: map[string]any{"entries": entries, "hasMore": hasMore}}, nil
}

// ---- create ----------------------------------------------------------------

func (a appActor) create(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	g, e := a.grantFor(snap, gp, in, AppKindCollection)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	c := g.Grant.Collection
	if !c.Permits(AppPermCreate) {
		return NoteAppCallResult{}, errAppPermRefused("create not granted")
	}
	args, e := decodeAppArgs(in.Args, []string{"fields"})
	if e != nil {
		return NoteAppCallResult{}, e
	}
	if e := a.collectionReady(c, true); e != nil {
		return NoteAppCallResult{}, e
	}
	rawFields, ok := args["fields"]
	if !ok {
		return NoteAppCallResult{}, errAppInvalid(map[string]string{"fields": "Required."})
	}
	values, fe := decodeAppFieldValues(c, rawFields, true)
	if fe != nil {
		return NoteAppCallResult{}, errAppInvalid(fe)
	}
	meta := map[string]any{}
	for k, v := range values {
		if v != nil {
			meta[k] = v
		}
	}
	metaJSON, tooLarge := appMarshalMeta(meta)
	if tooLarge {
		return NoteAppCallResult{}, noteAppErr(NoteAppTooLarge, noteAppMsgTooLarge, "meta over 16 KiB")
	}
	editor := appEntryEditor(c, 0, metaJSON, appGeneratedDescription(c, meta), values[c.TitleField])

	hash, source := in.VisitorHash, models.AppEntrySourceVisitor
	if a.preview {
		hash, source = "", models.AppEntrySourcePreview
	}

	// 1. Reserve.
	resID, re := a.ctx.noteAppReserve(in.NoteID, in.BlockID, *g, c.MaxEntries, gp, hash, source)
	if re != nil {
		return NoteAppCallResult{}, re
	}
	// A panic past this point (a hook, a plugin) must not strand the
	// reservation or an unregistered note; the entry point turns it into
	// unavailable.
	var note *models.Note
	defer func() {
		if p := recover(); p != nil {
			if note != nil {
				a.compensate(resID, note, g, "panic during create")
			} else {
				a.releaseReservation(resID)
			}
			panic(p)
		}
	}()
	noteAppHook("create:reserved")

	// 2. Create, through the normal path with every side effect.
	var err error
	note, err = a.ctx.CreateOrUpdateNote(editor)
	if err != nil {
		a.releaseReservation(resID)
		return NoteAppCallResult{}, noteAppWriteError(err)
	}
	noteAppHook("create:created")

	// 3. Commit or release. A pause or revoke that landed mid-request deletes
	// the note again, and nothing lasting is left.
	if re := a.ctx.noteAppRecheck(in.NoteID, in.BlockID, *g, gp); re != nil {
		a.compensate(resID, note, g, "grant, token, pause or sharer changed during create")
		return NoteAppCallResult{}, re
	}
	publicID, err := a.ctx.noteAppCommitReservation(resID, g.Row.ID, note.ID, hash, source)
	if err != nil {
		a.compensate(resID, note, g, "entry row could not be written")
		return NoteAppCallResult{}, errAppUnavailable("entry commit failed")
	}
	a.logWrite(models.LogActionCreate, note, in, g, "Created entry through a note app")
	return NoteAppCallResult{Body: map[string]any{"entry": appEntryView(c, publicID, note, true)}}, nil
}

// releaseReservation deletes a reservation that did not become an entry, on a
// context the visitor's disconnect cannot cancel.
func (a appActor) releaseReservation(resID uint) {
	d, cancel := a.detached()
	defer cancel()
	_ = d.ctx.noteAppReleaseReservation(resID)
}

// compensate deletes the entry note a refused create made and releases its
// reservation. When the delete fails, the orphan note is logged so the owner can
// find it.
func (a appActor) compensate(resID uint, note *models.Note, g *StoredAppGrant, why string) {
	d, cancel := a.detached()
	defer cancel()
	_ = d.ctx.noteAppReleaseReservation(resID)
	if err := d.ctx.DeleteNote(note.ID); err != nil {
		id := note.ID
		d.ctx.Logger().Warning(models.LogActionSystem, "note", &id, note.Name,
			"A note app could not delete an entry it refused: "+why,
			map[string]interface{}{"via": "note-app-cleanup-failed", "grant": g.Row.Name, "error": err.Error()})
	}
}

// logWrite adds the activity-log line that names the app. The share token is
// never logged.
func (a appActor) logWrite(action string, note *models.Note, in NoteAppCallInput, g *StoredAppGrant, msg string) {
	id := note.ID
	a.ctx.Logger().Info(action, "note", &id, note.Name, msg, map[string]interface{}{
		"via": a.via(), "appNoteId": in.NoteID, "blockId": in.BlockID, "grant": g.Row.Name,
	})
}

// via is the activity log's "via" value: the owner's preview writes are told
// apart from a visitor's.
func (a appActor) via() string {
	if a.preview {
		return "note-app-preview"
	}
	return "note-app"
}

// ---- update ----------------------------------------------------------------

func (a appActor) update(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	g, e := a.grantFor(snap, gp, in, AppKindCollection)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	c := g.Grant.Collection
	if !c.Permits(AppPermUpdate) {
		return NoteAppCallResult{}, errAppPermRefused("update not granted")
	}
	args, e := decodeAppArgs(in.Args, []string{"id", "fields"})
	if e != nil {
		return NoteAppCallResult{}, e
	}
	if e := a.collectionReady(c, true); e != nil {
		return NoteAppCallResult{}, e
	}
	entry, e := a.ownedEntry(g, c, args["id"], in)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	rawFields, ok := args["fields"]
	if !ok {
		return NoteAppCallResult{}, errAppInvalid(map[string]string{"fields": "Required."})
	}
	values, fe := decodeAppFieldValues(c, rawFields, false)
	if fe != nil {
		return NoteAppCallResult{}, errAppInvalid(fe)
	}
	if len(values) == 0 {
		return NoteAppCallResult{}, errAppInvalid(map[string]string{"fields": "Nothing to change."})
	}

	// Visitor updates to one entry are serialized in this process, so two
	// visitors changing different keys both land. The note is re-read while the
	// lock is held.
	unlock, err := a.ctx.noteAppLockEntry(a.r, entry.NoteID)
	if err != nil {
		return NoteAppCallResult{}, noteAppWriteError(err)
	}
	defer unlock()

	note, err := a.ctx.GetNote(entry.NoteID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NoteAppCallResult{}, errAppEntryNotFound()
		}
		return NoteAppCallResult{}, errAppUnavailable("entry note read failed")
	}
	meta := appMergeMeta(note.Meta, values)
	metaJSON, tooLarge := appMarshalMeta(meta)
	if tooLarge {
		return NoteAppCallResult{}, noteAppErr(NoteAppTooLarge, noteAppMsgTooLarge, "meta over 16 KiB")
	}
	editor := appUpdateEditor(note, metaJSON)
	// The note is named from the title field, by the same sanitizing as create.
	if v := values[c.TitleField]; v != nil {
		if name := appTitleFromValue(v); name != "" {
			editor.Name = name
		}
	}
	if appHasSearchable(c) {
		editor.Description = appGeneratedDescription(c, meta)
	}

	noteAppHook("update:before-write")
	if re := a.ctx.noteAppRecheck(in.NoteID, in.BlockID, *g, gp); re != nil {
		return NoteAppCallResult{}, re
	}
	updated, err := a.ctx.CreateOrUpdateNote(editor)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NoteAppCallResult{}, errAppEntryNotFound() // deleted since it was read
		}
		return NoteAppCallResult{}, noteAppWriteError(err)
	}
	a.logWrite(models.LogActionUpdate, updated, in, g, "Updated entry through a note app")
	return NoteAppCallResult{Body: map[string]any{"entry": appEntryView(c, entry.PublicID, updated, true)}}, nil
}

// ownedEntry resolves the entry id of an update or delete: it must have an
// app_entries row for this grant and a live note, and with editScope own the
// visitor must hold the creating cookie. Every miss is the same not_found.
func (a appActor) ownedEntry(g *StoredAppGrant, c *AppCollectionConfig, rawID json.RawMessage, in NoteAppCallInput) (*noteAppEntryRow, *NoteAppError) {
	var id string
	if len(rawID) == 0 || json.Unmarshal(rawID, &id) != nil {
		return nil, errAppInvalid(map[string]string{"id": "Required."})
	}
	entry, err := a.ctx.noteAppFindEntry(g.Row.ID, id)
	if err != nil {
		return nil, errAppUnavailable("entry read failed")
	}
	if entry == nil {
		return nil, errAppEntryNotFound()
	}
	if c.EditScope != AppScopeAll && !a.preview && !noteAppSameVisitor(in.VisitorHash, entry.VisitorHash) {
		return nil, errAppEntryNotFound()
	}
	return entry, nil
}

// ---- delete ----------------------------------------------------------------

func (a appActor) remove(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	g, e := a.grantFor(snap, gp, in, AppKindCollection)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	c := g.Grant.Collection
	if !c.Permits(AppPermDelete) {
		return NoteAppCallResult{}, errAppPermRefused("delete not granted")
	}
	args, e := decodeAppArgs(in.Args, []string{"id"})
	if e != nil {
		return NoteAppCallResult{}, e
	}
	if e := a.collectionReady(c, true); e != nil {
		return NoteAppCallResult{}, e
	}
	entry, e := a.ownedEntry(g, c, args["id"], in)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	if re := a.ctx.noteAppRecheck(in.NoteID, in.BlockID, *g, gp); re != nil {
		return NoteAppCallResult{}, re
	}
	if err := a.ctx.DeleteNote(entry.NoteID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return NoteAppCallResult{}, errAppEntryNotFound()
		}
		return NoteAppCallResult{}, noteAppWriteError(err)
	}
	id := entry.NoteID
	a.ctx.Logger().Info(models.LogActionDelete, "note", &id, "", "Deleted entry through a note app", map[string]interface{}{
		"via": a.via(), "appNoteId": in.NoteID, "blockId": in.BlockID, "grant": g.Row.Name,
	})
	return NoteAppCallResult{Body: map[string]any{}}, nil
}

// ---- query -----------------------------------------------------------------

func (a appActor) query(snap *appSnapshot, gp appGateParams, in NoteAppCallInput) (NoteAppCallResult, *NoteAppError) {
	g, e := a.grantFor(snap, gp, in, AppKindQuery)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	q := g.Grant.Query
	args, e := decodeAppArgs(in.Args, []string{"params", "page"})
	if e != nil {
		return NoteAppCallResult{}, e
	}
	page, fe := appPageArg(args, AppMaxQueryPages)
	if fe != nil {
		return NoteAppCallResult{}, errAppInvalid(fe)
	}
	params, fe := decodeAppQueryParams(q, args["params"])
	if fe != nil {
		return NoteAppCallResult{}, errAppInvalid(fe)
	}

	slotKey := in.ShareToken
	if a.preview {
		slotKey = "preview:" + strconv.FormatUint(uint64(in.BlockID), 10)
	}
	release, ok := noteAppQuerySlotsDefault.acquire(slotKey)
	if !ok {
		return NoteAppCallResult{}, &NoteAppError{Code: NoteAppRateLimited, RetryAfter: 1,
			Message: "Too many requests from your connection. Try again in 1 seconds.", Reason: "concurrent queries"}
	}
	defer release()

	qctx, e := a.queryContext(q)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	body, e := qctx.noteAppRunQuery(a.r, q, params, page)
	if e != nil {
		return NoteAppCallResult{}, e
	}
	return NoteAppCallResult{Body: body}, nil
}
