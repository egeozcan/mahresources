package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/query_models"
	"mahresources/noteapplint"
	"mahresources/schemaconcrete"
)

// The owner surface of note apps (docs/plans/2026-12-14-note-apps.md, "Owner
// surface"): every operation here runs as the signed-in caller on the primary
// server, and every one requires the right to edit the note, reads included,
// because the entries view shows private fields and the panel shows grant
// internals. Writes to the note-app tables go through note_app_store.go.

// NoteAppsBrowserApprovalNeedsSignIn is the text the settings page shows beside
// the disabled strict-mode control while sign-in is off.
const NoteAppsBrowserApprovalNeedsSignIn = "Needs sign-in to be on"

// AppMaxBlocksPerNote is how many app blocks one note may hold.
const AppMaxBlocksPerNote = 10

// noteAppEntriesPageSize is the entries view's page.
const noteAppEntriesPageSize = 50

// ---- Errors -----------------------------------------------------------------

// NoteAppOwnerError is a refusal on an owner route. Err is what the response's
// "error" holds: a code for the refusals a client acts on ("a11y_problems",
// "stale"), a sentence otherwise. Extra keys are merged into the body.
type NoteAppOwnerError struct {
	Status  int
	Err     string
	Message string
	Extra   map[string]any
}

func (e *NoteAppOwnerError) Error() string {
	if e.Message != "" {
		return e.Err + ": " + e.Message
	}
	return e.Err
}

// Body is the JSON the route sends.
func (e *NoteAppOwnerError) Body() map[string]any {
	b := map[string]any{"error": e.Err}
	if e.Message != "" {
		b["message"] = e.Message
	}
	for k, v := range e.Extra {
		b[k] = v
	}
	return b
}

func ownerErr(status int, err, message string, extra ...any) *NoteAppOwnerError {
	e := &NoteAppOwnerError{Status: status, Err: err, Message: message}
	for i := 0; i+1 < len(extra); i += 2 {
		if e.Extra == nil {
			e.Extra = map[string]any{}
		}
		e.Extra[extra[i].(string)] = extra[i+1]
	}
	return e
}

func ownerBadRequest(msg string) *NoteAppOwnerError { return ownerErr(http.StatusBadRequest, msg, "") }
func ownerNotFound() *NoteAppOwnerError             { return ownerErr(http.StatusNotFound, "not found", "") }
func ownerStale(msg string, extra ...any) *NoteAppOwnerError {
	return ownerErr(http.StatusConflict, "stale", msg, extra...)
}

// ownerInternal is a 500. The cause goes to the server log: a driver error can
// carry a DSN fragment, a table or column name, or another caller's data, and an
// owner route's response is read by agents and browsers.
func ownerInternal(err error) *NoteAppOwnerError {
	log.Printf("note app: internal error: %v", err)
	return ownerErr(http.StatusInternalServerError, "internal error", "the server could not complete this request; the cause is in the server log")
}

// ErrNoteNotEditable is returned for a caller who can see a note but not edit it.
var ErrNoteNotEditable = errors.New("you cannot edit this note")

// RequireNoteEditable is the check every owner route starts with: the note must
// be inside the caller's subtree (a missing note and an outside note both give
// gorm.ErrRecordNotFound), and the caller must be able to write at all, which
// refuses guests and any other read-only principal with ErrNoteNotEditable.
func (ctx *MahresourcesContext) RequireNoteEditable(noteID uint) error {
	if err := ctx.requireNoteInScope(noteID); err != nil {
		return err
	}
	p := ctx.principal
	if p == nil {
		if ctx.AuthEnabled() {
			return ErrNoteNotEditable
		}
		return nil
	}
	if !p.CanWrite() {
		return ErrNoteNotEditable
	}
	return nil
}

func ownerFromGuard(err error) *NoteAppOwnerError {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ownerNotFound()
	case errors.Is(err, ErrNoteNotEditable):
		return ownerErr(http.StatusForbidden, "you cannot edit this note", "")
	}
	return ownerInternal(err)
}

// noteAppOwnerBlock resolves an app block the caller may manage and returns its
// row with the draft content.
func (ctx *MahresourcesContext) noteAppOwnerBlock(blockID uint) (*models.NoteBlock, *NoteAppOwnerError) {
	if blockID == 0 {
		return nil, ownerBadRequest("blockId is required")
	}
	var b models.NoteBlock
	res := ctx.unscopedDB().Where("id = ? AND type = ?", blockID, "app").Limit(1).Find(&b)
	if res.Error != nil {
		return nil, ownerInternal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, ownerNotFound()
	}
	if e := ownerFromGuard(ctx.RequireNoteEditable(b.NoteID)); e != nil {
		return nil, e
	}
	return &b, nil
}

// NoteAppApproveURL is the note page's deep link that opens the Approve dialog
// with the pending grants selected.
func NoteAppApproveURL(noteID, blockID uint) string {
	return "/note?id=" + strconv.FormatUint(uint64(noteID), 10) + "&appApprove=" + strconv.FormatUint(uint64(blockID), 10)
}

// NoteAppNotePageURL is the note page, where the Resume button is.
func NoteAppNotePageURL(noteID uint) string {
	return "/note?id=" + strconv.FormatUint(uint64(noteID), 10)
}

// NoteAppsBrowserApproval is the strict mode in effect: the stored setting, and
// only while sign-in is on (with it off there are no sessions to tell apart).
func (ctx *MahresourcesContext) NoteAppsBrowserApproval() bool {
	if !ctx.AuthEnabled() {
		return false
	}
	if ctx.settings != nil {
		return ctx.settings.NoteAppsBrowserApproval()
	}
	return ctx.Config != nil && ctx.Config.NoteAppsBrowserApproval
}

// noteAppActingUser is the account recorded as approver, publisher or pauser:
// the caller's id with sign-in on, nil with it off, where no id could ever match
// a sharer once sign-in is turned on (the root admin the middleware binds would
// otherwise be recorded and then trusted).
func (ctx *MahresourcesContext) noteAppActingUser() *uint {
	if !ctx.AuthEnabled() {
		return nil
	}
	return sharerID(ctx.principal)
}

// requireHumanApproval is the gate on enabling grants and resuming an app. With
// sign-in on it admits exactly two kinds of request: a cookie browser session
// (a person at the page, with CSRF already applied), and an MCP dispatch whose
// form-elicitation confirmation succeeded (auth.HumanConfirmed). Strict mode
// drops the second. Anything else, a bearer token on the REST API included, is
// refused with the note page's address. With sign-in off every request is the
// implicit administrator and the gate is open: the documented exception.
func (ctx *MahresourcesContext) requireHumanApproval(req context.Context, noteID, blockID uint, resume bool) *NoteAppOwnerError {
	open, strict := ctx.humanGateOpen(req)
	if open {
		return nil
	}
	u := NoteAppApproveURL(noteID, blockID)
	msg := "approve this on the note page: " + u
	if strict {
		msg = "this server accepts approval only in the browser: open " + u
	}
	if resume {
		// Resuming has no Approve dialog: it is the Resume button on the note page.
		page := NoteAppNotePageURL(noteID)
		msg = "resume this on the note page: open the note page and press Resume: " + page
		if strict {
			msg = "this server accepts resuming only in the browser: open the note page and press Resume: " + page
		}
	}
	return ownerErr(http.StatusForbidden, msg, "", "approveUrl", u, "browserOnly", strict)
}

// humanGateOpen reports whether the request may pass a human gate, and whether
// strict mode is in effect (for the refusal's wording).
func (ctx *MahresourcesContext) humanGateOpen(req context.Context) (open, strict bool) {
	if !ctx.AuthEnabled() {
		return true, false
	}
	if auth.AuthenticationMechanismFromContext(req) == auth.AuthenticationMechanismCookie {
		return true, false
	}
	strict = ctx.NoteAppsBrowserApproval()
	return auth.HumanConfirmed(req) && !strict, strict
}

// requireHumanToShare is the gate on putting a note on its share link when that
// turns app grants on for visitors: sharing an unshared note whose app holds an
// enabled grant, and rotating a link that makes the caller the sharer of grants
// the caller approved. Without it a bearer token could finish an approval made
// with share off. A note with nothing enabled shares as it always did. The
// refusal names the note page, where the Share button is, in both modes.
func (ctx *MahresourcesContext) requireHumanToShare(req context.Context, noteID, blockID uint, what string) *NoteAppOwnerError {
	open, strict := ctx.humanGateOpen(req)
	if open {
		return nil
	}
	page := NoteAppNotePageURL(noteID)
	msg := what + " turns on this note's approved app grants, so it needs a person: open the note page and use it there: " + page
	if strict {
		msg = what + " turns on this note's approved app grants, and this server accepts that only in the browser: open the note page and use it there: " + page
	}
	return ownerErr(http.StatusForbidden, msg, "", "approveUrl", page, "browserOnly", strict, "blockId", blockID)
}

// RequireHumanToShareNote is ShareNote's human gate for the share route. It
// binds only when sharing would actually mint a link (an already shared note
// returns its link and changes nothing) and the note holds an enabled app grant.
func (ctx *MahresourcesContext) RequireHumanToShareNote(req context.Context, noteID uint) error {
	if !ctx.AuthEnabled() {
		return nil
	}
	// Scope and editability first, as RotateNoteShare does: the gate's refusal
	// names the note page, so it must not answer for a note the caller cannot
	// see. A note outside the subtree is ShareNote's to report as not found.
	if err := ctx.RequireNoteEditable(noteID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return ownerFromGuard(err)
	}
	var note models.Note
	if err := ctx.unscopedDB().Select("id, share_token").Where("id = ?", noteID).Take(&note).Error; err != nil || note.ShareToken != nil {
		return nil // a missing note is ShareNote's to report
	}
	blockID, err := FirstEnabledNoteAppGrantBlock(ctx.unscopedDB(), noteID, nil)
	if err != nil {
		return ownerInternal(err)
	}
	if blockID == 0 {
		return nil
	}
	if e := ctx.requireHumanToShare(req, noteID, blockID, "sharing"); e != nil {
		return e
	}
	return nil
}

// requireBrowserSession admits a cookie browser session, and with sign-in off
// anyone. It guards routes whose input an agent could forge for itself.
func (ctx *MahresourcesContext) requireBrowserSession(req context.Context) *NoteAppOwnerError {
	if !ctx.AuthEnabled() || auth.AuthenticationMechanismFromContext(req) == auth.AuthenticationMechanismCookie {
		return nil
	}
	return ownerErr(http.StatusForbidden, "only a browser session may do this", "")
}

// ErrStrictModeNeedsBrowser is returned when a change that would turn the
// note-app strict mode off does not come from a cookie browser session.
var ErrStrictModeNeedsBrowser = errors.New("turning off browser-only approval needs a signed-in browser session: change it on the settings page")

// GuardNoteAppsStrictMode admits a settings change unless it would turn strict
// mode off (set to anything but 1, or reset) and the caller is not a cookie
// browser session. Strict mode exists to keep an agent from approving its own
// app, so a bearer token, an MCP call included, may tighten it and never loosen
// it. With sign-in off there are no sessions to tell apart and the guard is open.
func (ctx *MahresourcesContext) GuardNoteAppsStrictMode(req context.Context, values map[string]string, reset []string) error {
	if !ctx.AuthEnabled() || auth.AuthenticationMechanismFromContext(req) == auth.AuthenticationMechanismCookie {
		return nil
	}
	for _, k := range reset {
		if k == KeyNoteAppsBrowserApproval {
			return ErrStrictModeNeedsBrowser
		}
	}
	if v, ok := values[KeyNoteAppsBrowserApproval]; ok {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err != nil || n != 1 {
			return ErrStrictModeNeedsBrowser
		}
	}
	return nil
}

// ---- Views ------------------------------------------------------------------

// NoteAppSummaryLineView is one line of a grant's summary.
type NoteAppSummaryLineView struct {
	Text   string `json:"text"`
	Strong bool   `json:"strong,omitempty"`
}

// NoteAppSummaryView is a grant's plain-language summary as the panel and the
// confirmation show it.
type NoteAppSummaryView struct {
	FirstLine string                   `json:"firstLine"`
	Brief     string                   `json:"brief"`
	Lines     []NoteAppSummaryLineView `json:"lines"`
	MRQL      string                   `json:"mrql,omitempty"`
	Text      string                   `json:"text"`
}

func noteAppSummaryView(g AppGrant, names AppSummaryNames) NoteAppSummaryView {
	s := SummarizeAppGrant(g, names)
	v := NoteAppSummaryView{FirstLine: s.FirstLine(), Brief: s.Brief, MRQL: s.MRQL, Text: s.Text(), Lines: make([]NoteAppSummaryLineView, 0, len(s.Lines))}
	for _, l := range s.Lines {
		v.Lines = append(v.Lines, NoteAppSummaryLineView(l))
	}
	return v
}

// noteAppSummaryNames resolves the ids the grants mention to names, through this
// context, so an id outside a scoped caller's subtree stays "group 42".
func (ctx *MahresourcesContext) noteAppSummaryNames(blockID uint, grants []AppGrant) AppSummaryNames {
	names := AppSummaryNames{Groups: map[uint]string{}, NoteTypes: map[uint]string{}, Tags: map[uint]string{}}
	names.OwnReach = ctx.noteAppOwnReach(blockID, grants)
	var groups, types, tags []uint
	for _, rs := range names.OwnReach {
		for _, r := range rs {
			groups = append(groups, r.GroupID)
		}
	}
	for _, g := range grants {
		if c := g.Collection; c != nil {
			if c.GroupID != 0 {
				groups = append(groups, c.GroupID)
			}
			if c.NoteTypeID != 0 {
				types = append(types, c.NoteTypeID)
			}
			tags = append(tags, c.Tags...)
		}
		if q := g.Query; q != nil && q.ScopeGroupID != 0 {
			groups = append(groups, q.ScopeGroupID)
		}
	}
	fill := func(dst map[uint]string, model any, ids []uint) {
		if len(ids) == 0 {
			return
		}
		var rows []struct {
			ID   uint
			Name string
		}
		if err := ctx.db.Model(model).Select("id, name").Where("id IN ?", ids).Find(&rows).Error; err == nil {
			for _, r := range rows {
				dst[r.ID] = r.Name
			}
		}
	}
	fill(names.Groups, &models.Group{}, groups)
	fill(names.NoteTypes, &models.NoteType{}, types)
	fill(names.Tags, &models.Tag{}, tags)
	return names
}

// NoteAppGrantView is one grant as the panel and an agent read it. Config is
// the stored effective configuration, in the same shape a PUT accepts.
type NoteAppGrantView struct {
	ID      uint               `json:"id"`
	Name    string             `json:"name"`
	Kind    string             `json:"kind"`
	Label   string             `json:"label"`
	Version uint               `json:"version"`
	State   string             `json:"state"`
	Config  json.RawMessage    `json:"config"`
	Summary NoteAppSummaryView `json:"summary"`
	// EntryCount is a collection grant's live entries; OverCap says the count is
	// above maxEntries (new entries are refused until deletes bring it under).
	EntryCount *int64 `json:"entryCount,omitempty"`
	OverCap    bool   `json:"overCap,omitempty"`
	// Problem says why an enabled grant is inert right now.
	Problem          string `json:"problem,omitempty"`
	ApprovedByUserID *uint  `json:"approvedByUserId,omitempty"`
	// ApprovedByName is that account's username, when it still exists.
	ApprovedByName string     `json:"approvedByName,omitempty"`
	ApprovedAt     *time.Time `json:"approvedAt,omitempty"`
	// ApprovedForPublished is true while the grant's approval is pinned to the
	// published code.
	ApprovedForPublished bool `json:"approvedForPublished"`
	// LabelChangedSinceApproval is true while the label visitors see (the
	// approved one) differs from the current one.
	LabelChangedSinceApproval bool `json:"labelChangedSinceApproval,omitempty"`
}

// NoteAppLintView is the lint of the draft.
type NoteAppLintView struct {
	Errors   []noteapplint.Finding `json:"errors"`
	Warnings []noteapplint.Finding `json:"warnings"`
}

// NoteAppCheckFinding is one runtime accessibility finding the owner's draft
// preview reported. Structural findings (a control, image or button with no
// accessible name) block publishing until acknowledged; contrast ones are
// heuristic warnings.
type NoteAppCheckFinding struct {
	Rule    string `json:"rule"`
	Kind    string `json:"kind"`
	Message string `json:"message,omitempty"`
	Line    int    `json:"line,omitempty"`
	Count   int    `json:"count,omitempty"`
}

// NoteAppCheckView is the stored check for the draft's current hash.
type NoteAppCheckView struct {
	ContentHash string                `json:"contentHash"`
	Findings    []NoteAppCheckFinding `json:"findings"`
	Structural  int                   `json:"structural"`
	CheckedAt   time.Time             `json:"checkedAt"`
}

// NoteAppHealthView is what visitors' browsers reported. It is untrusted: any
// visitor can send it.
type NoteAppHealthView struct {
	Counters                json.RawMessage `json:"counters"`
	RecentErrors            json.RawMessage `json:"recentErrors"`
	WindowStartedAt         time.Time       `json:"windowStartedAt"`
	UntrustedVisitorReports bool            `json:"untrustedVisitorReports"`
}

// NoteAppExposureItem is one thing the share page leaves out while the note has
// an app: Kind is "description", "header", "footer", "block" or "resource".
type NoteAppExposureItem struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// NoteAppExposureView is what the share page shows for this note, from
// SharedNoteExposure, the function the share renderer decides by.
type NoteAppExposureView struct {
	AppOnly   bool                  `json:"appOnly"`
	NotShared []NoteAppExposureItem `json:"notShared"`
	// NoteHookPlugins names the enabled plugins with a hook on note create,
	// update or delete. A visitor's entry is an ordinary note write, so they see
	// what visitors submit.
	NoteHookPlugins []string `json:"noteHookPlugins"`
}

// NoteAppContentView is an app's code.
type NoteAppContentView struct {
	Title string `json:"title"`
	Lang  string `json:"lang"`
	HTML  string `json:"html"`
}

// NoteAppView is GET /v1/note/app.
type NoteAppView struct {
	BlockID uint   `json:"blockId"`
	NoteID  uint   `json:"noteId"`
	Title   string `json:"title"`
	Lang    string `json:"lang"`
	// HTML is the draft's fragment.
	HTML                 string     `json:"html"`
	Shared               bool       `json:"shared"`
	ShareURL             string     `json:"shareUrl,omitempty"`
	Paused               bool       `json:"paused"`
	DraftContentHash     string     `json:"draftContentHash"`
	PublishedContentHash string     `json:"publishedContentHash"`
	PublishedAt          *time.Time `json:"publishedAt,omitempty"`
	// DraftDiffersFromPublished is true when visitors run something other than
	// the draft.
	DraftDiffersFromPublished bool `json:"draftDiffersFromPublished"`
	// PrivateEntryCount is how many live entries (of the groups the caller can
	// see) hold private fields. Deleting this block removes those fields from
	// their entry notes, which stay; a confirmation says so.
	PrivateEntryCount int64              `json:"privateEntryCount"`
	Grants            []NoteAppGrantView `json:"grants"`
	Lint              NoteAppLintView    `json:"lint"`
	// Render is a static description of what the draft's code does: its controls
	// and their accessible names, buttons, headings and mah calls.
	Render noteapplint.Report `json:"render"`
	Check  *NoteAppCheckView  `json:"check"`
	Health *NoteAppHealthView `json:"health"`
	// Exposure is what visitors see of the whole note, and what they do not.
	Exposure   NoteAppExposureView `json:"exposure"`
	ApproveURL string              `json:"approveUrl"`
	NextSteps  []string            `json:"nextSteps"`
	// ActingUserID is the account the caller's approvals are recorded under;
	// absent with sign-in off. SharerName and ApprovingTakesOverShare say who
	// visitors act as now and whether approving with share would change it, so a
	// confirmation can state the takeover without a second read.
	ActingUserID            *uint  `json:"actingUserId,omitempty"`
	SharerName              string `json:"sharerName,omitempty"`
	ApprovingTakesOverShare bool   `json:"approvingTakesOverShare"`
	// Published is the published code, only with include=diff.
	Published *NoteAppContentView `json:"published,omitempty"`
}

// noteAppRender describes html against the block's stored grants.
func noteAppRender(html string, grants []StoredAppGrant) noteapplint.Report {
	rg := make([]noteapplint.RenderGrant, 0, len(grants))
	for _, g := range grants {
		ops := []string{}
		switch {
		case g.Grant.Collection != nil:
			ops = append(ops, g.Grant.Collection.Permissions...)
		case g.Grant.Query != nil:
			ops = append(ops, "query")
		}
		rg = append(rg, noteapplint.RenderGrant{Name: g.Row.Name, Kind: g.Row.Kind, Ops: ops})
	}
	return noteapplint.Describe(html, rg)
}

func noteAppContentFromBlock(b *models.NoteBlock) (block_types.AppContent, error) {
	return block_types.ParseAppContent(json.RawMessage(b.Content))
}

// noteAppCheckFor reads the stored check for a hash, normalized.
func (ctx *MahresourcesContext) noteAppCheckFor(blockID uint, hash string) (*NoteAppCheckView, error) {
	row, err := GetNoteAppCheck(ctx.unscopedDB(), blockID, hash)
	if err != nil || row == nil {
		return nil, err
	}
	var findings []NoteAppCheckFinding
	_ = json.Unmarshal(row.Findings, &findings)
	if findings == nil {
		findings = []NoteAppCheckFinding{}
	}
	v := &NoteAppCheckView{ContentHash: row.ContentHash, Findings: findings, CheckedAt: row.CheckedAt}
	for _, f := range findings {
		if f.Kind == "structural" {
			v.Structural++
		}
	}
	return v, nil
}

// GetNoteApp is GET /v1/note/app: the draft with its html, the published
// hashes, every grant with its summary, entry count and problem, the lint, the
// stored check, the visitors' health report and what to do next.
func (ctx *MahresourcesContext) GetNoteApp(blockID uint, includeDiff bool) (*NoteAppView, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return nil, e
	}
	snap, nerr := ctx.noteAppSnapshot(ctx.unscopedDB(), block.NoteID, block.ID, true)
	if nerr != nil {
		return nil, ownerErr(http.StatusServiceUnavailable, nerr.Message, "")
	}
	content, err := noteAppContentFromBlock(block)
	if err != nil {
		return nil, ownerInternal(err)
	}
	v := &NoteAppView{
		BlockID: block.ID, NoteID: block.NoteID, Title: content.Title, Lang: content.Lang, HTML: content.HTML,
		Shared: snap.ShareToken != nil, Paused: snap.Paused, DraftContentHash: content.Hash(),
		Grants: []NoteAppGrantView{}, ApproveURL: NoteAppApproveURL(block.NoteID, block.ID),
	}
	// The link goes through the same disclosure rule as GET /v1/note (#156): a
	// group-limited caller gets it only as the recorded sharer.
	if snap.ShareToken != nil {
		if tok := ctx.ShareTokenFor(&models.Note{ID: block.NoteID, ShareToken: snap.ShareToken, ShareCreatedByUserId: snap.SharedBy}); tok != nil {
			v.ShareURL = "/s/" + *tok
		}
	}
	if snap.Published != nil {
		v.PublishedContentHash = snap.Published.ContentHash
		at := snap.Published.PublishedAt
		v.PublishedAt = &at
		if includeDiff {
			if pc, perr := block_types.ParseAppContent(json.RawMessage(snap.Published.Content)); perr == nil {
				v.Published = &NoteAppContentView{Title: pc.Title, Lang: pc.Lang, HTML: pc.HTML}
			}
		}
	}
	v.DraftDiffersFromPublished = v.PublishedContentHash != v.DraftContentHash
	if acting := ctx.noteAppActingUser(); acting != nil {
		v.ActingUserID = acting
		if snap.ShareToken != nil && (snap.SharedBy == nil || *snap.SharedBy != *acting) {
			v.ApprovingTakesOverShare = true
			v.SharerName = "someone else"
			if snap.SharedBy != nil {
				var u models.User
				if res := ctx.unscopedDB().Select("id, username").Where("id = ?", *snap.SharedBy).Limit(1).Find(&u); res.Error == nil && res.RowsAffected > 0 {
					v.SharerName = u.Username
				}
			}
		}
	}

	grants := make([]AppGrant, 0, len(snap.Grants))
	for _, g := range snap.Grants {
		grants = append(grants, g.Grant)
	}
	names := ctx.noteAppSummaryNames(block.ID, grants)
	problems := ctx.noteAppGrantProblems(snap, block.NoteID)
	approvers := ctx.noteAppApproverNames(snap.Grants)
	for _, g := range snap.Grants {
		gv := NoteAppGrantView{
			ID: g.Row.ID, Name: g.Row.Name, Kind: g.Row.Kind, Label: g.Row.Label, Version: g.Row.Version,
			State: g.Row.State, Config: json.RawMessage(g.Row.Config), Summary: noteAppSummaryView(g.Grant, names),
			Problem: problems[g.Row.ID], ApprovedByUserID: g.Row.ApprovedByUserID, ApprovedAt: g.Row.ApprovedAt,
			ApprovedByName:       approvers[g.Row.ID],
			ApprovedForPublished: snap.Published != nil && g.Row.ApprovedContentHash == snap.Published.ContentHash,
		}
		if g.Row.State == models.NoteAppGrantEnabled && g.Row.ApprovedLabel != "" && g.Row.ApprovedLabel != g.Row.Label {
			gv.LabelChangedSinceApproval = true
		}
		if g.Grant.Collection != nil {
			// The entries live in the grant's group: a caller who cannot see it
			// gets no count either.
			visible, err := ctx.NoteAppGrantEnv().CanSeeGroup(g.Grant.Collection.GroupID)
			if err != nil {
				return nil, ownerInternal(err)
			}
			if visible {
				n, err := CountLiveNoteAppEntries(ctx.unscopedDB(), g.Row.ID, "")
				if err != nil {
					return nil, ownerInternal(err)
				}
				gv.EntryCount = &n
				if len(g.Grant.Collection.PrivateFieldNames()) > 0 {
					v.PrivateEntryCount += n
				}
				gv.OverCap = n > int64(g.Grant.Collection.MaxEntries)
			}
		}
		v.Grants = append(v.Grants, gv)
	}

	names2 := make([]string, 0, len(snap.Grants))
	write := false
	for _, g := range snap.Grants {
		names2 = append(names2, g.Row.Name)
		if g.Grant.Collection != nil && (g.Grant.Collection.Permits(AppPermCreate) || g.Grant.Collection.Permits(AppPermUpdate)) {
			write = true
		}
	}
	if res, lerr := LintNoteAppContent(json.RawMessage(block.Content), names2, write); lerr == nil {
		v.Lint = NoteAppLintView{Errors: nonNilFindings(res.Errors), Warnings: nonNilFindings(res.Warnings)}
	} else {
		v.Lint = NoteAppLintView{Errors: []noteapplint.Finding{}, Warnings: []noteapplint.Finding{}}
	}
	v.Render = noteAppRender(content.HTML, snap.Grants)
	if v.Check, err = ctx.noteAppCheckFor(block.ID, v.DraftContentHash); err != nil {
		return nil, ownerInternal(err)
	}
	// A never-reported app still has a health: empty counters, so a reader can
	// tell "nobody has reported" from "this field does not exist".
	v.Health = &NoteAppHealthView{Counters: json.RawMessage(`{}`), RecentErrors: json.RawMessage(`[]`), UntrustedVisitorReports: true}
	var health models.NoteAppHealth
	if res := ctx.unscopedDB().Where("block_id = ?", block.ID).Limit(1).Find(&health); res.Error == nil && res.RowsAffected > 0 {
		v.Health = &NoteAppHealthView{Counters: json.RawMessage(health.Counters), RecentErrors: json.RawMessage(health.RecentErrors),
			WindowStartedAt: health.WindowStartedAt, UntrustedVisitorReports: true}
	}
	v.Exposure = ctx.noteAppExposure(block.NoteID)
	v.NextSteps = noteAppNextSteps(v)
	return v, nil
}

// noteAppApproverNames maps each grant's id to its approver's username.
func (ctx *MahresourcesContext) noteAppApproverNames(grants []StoredAppGrant) map[uint]string {
	ids := []uint{}
	for _, g := range grants {
		if g.Row.ApprovedByUserID != nil {
			ids = append(ids, *g.Row.ApprovedByUserID)
		}
	}
	out := map[uint]string{}
	if len(ids) == 0 {
		return out
	}
	var users []models.User
	if err := ctx.unscopedDB().Select("id, username").Where("id IN ?", ids).Find(&users).Error; err != nil {
		return out
	}
	byID := map[uint]string{}
	for _, u := range users {
		byID[u.ID] = u.Username
	}
	for _, g := range grants {
		if g.Row.ApprovedByUserID != nil {
			out[g.Row.ID] = byID[*g.Row.ApprovedByUserID]
		}
	}
	return out
}

// noteAppExposure loads the note the way the share server does and asks
// SharedNoteExposure what its page shows and what it leaves out.
func (ctx *MahresourcesContext) noteAppExposure(noteID uint) NoteAppExposureView {
	v := NoteAppExposureView{NotShared: []NoteAppExposureItem{}, NoteHookPlugins: []string{}}
	if pm := ctx.pluginManager; pm != nil {
		v.NoteHookPlugins = pm.HookPluginNames("before_note_create", "after_note_create",
			"before_note_update", "after_note_update", "before_note_delete", "after_note_delete")
	}
	var note models.Note
	err := ctx.unscopedDB().
		Preload("Blocks", func(db *gorm.DB) *gorm.DB { return db.Order("position ASC, id ASC") }).
		Preload("Resources").Preload("NoteType").
		Where("id = ?", noteID).Limit(1).Find(&note).Error
	if err != nil || note.ID == 0 {
		return v
	}
	e := SharedNoteExposure(&note)
	v.AppOnly = e.AppOnly
	for _, i := range e.NotShared {
		v.NotShared = append(v.NotShared, NoteAppExposureItem{Kind: i.Kind, Label: i.Label})
	}
	return v
}

func nonNilFindings(f []noteapplint.Finding) []noteapplint.Finding {
	if f == nil {
		return []noteapplint.Finding{}
	}
	return f
}

// noteAppNextSteps says in words what stands between this app and visitors.
func noteAppNextSteps(v *NoteAppView) []string {
	var steps []string
	if v.PublishedContentHash == "" {
		steps = append(steps, "The app is not published yet: a person must approve it on the note page ("+v.ApproveURL+"), or confirm approve_app_grants over MCP.")
	} else if v.DraftDiffersFromPublished {
		steps = append(steps, "Visitors run the version published on "+v.PublishedAt.Format("2006-01-02")+", not this draft. A person publishes the draft by approving it ("+v.ApproveURL+").")
	}
	pending := 0
	for _, g := range v.Grants {
		if g.State == models.NoteAppGrantPending {
			pending++
		}
	}
	if pending > 0 {
		steps = append(steps, fmt.Sprintf("%d grant(s) are pending and expose nothing until a person approves them.", pending))
	}
	if !v.Shared {
		steps = append(steps, "The note is not shared. Approving with share set to true also shares it and returns the link.")
	}
	if v.Paused {
		steps = append(steps, "The app is paused: visitors are refused until a person resumes it.")
	}
	if v.Check == nil {
		steps = append(steps, "Runtime behaviour is unverified: nobody has opened this draft in a browser yet, so the accessibility check has not run. It runs when a person opens the note page ("+v.ApproveURL+").")
	}
	return steps
}

// ---- Problems ---------------------------------------------------------------

// noteAppGrantProblems explains, per enabled grant, why visitors would be
// refused right now. A grant with no problem is absent from the map.
func (ctx *MahresourcesContext) noteAppGrantProblems(s *appSnapshot, noteID uint) map[uint]string {
	out := map[uint]string{}
	authOn := ctx.AuthEnabled()
	shared := s.ShareToken != nil

	var actor *appActor
	var actorErr *NoteAppError
	if !authOn || shared {
		note := models.Note{ID: noteID, ShareCreatedByUserId: s.SharedBy}
		a, e := ctx.appPrincipalFor(context.Background(), &note, false)
		if e != nil {
			actorErr = e
		} else {
			actor = &a
		}
	}
	userName := func(id *uint) string {
		if id == nil {
			return "nobody"
		}
		if u, err := ctx.GetUser(*id); err == nil && u != nil {
			return u.Username
		}
		return "account " + strconv.FormatUint(uint64(*id), 10)
	}

	for i := range s.Grants {
		g := &s.Grants[i]
		if g.Grant.Query != nil && g.Row.State != models.NoteAppGrantDisabled {
			// A private key can become reachable after a query was saved, so this
			// is read on every view, for pending grants as well as enabled ones.
			if msg := ctx.noteAppQueryPrivateProblem(noteID, s.Block.ID, g.Grant.Query); msg != "" {
				out[g.Row.ID] = msg
				continue
			}
		}
		if g.Row.State != models.NoteAppGrantEnabled {
			continue
		}
		set := func(msg string) { out[g.Row.ID] = msg }

		switch {
		case s.Published == nil:
			set("This app has not been published: approve it to publish the code.")
			continue
		case g.Row.ApprovedContentHash != s.Published.ContentHash:
			set("Approved for older code: approve again to run the published version.")
			continue
		}
		if authOn && shared {
			switch {
			case s.SharedBy == nil:
				set("Legacy share with no recorded sharer: re-share to activate this app.")
				continue
			case g.Row.ApprovedByUserID == nil:
				set("Approved before sign-in was enabled: approve again.")
				continue
			case *g.Row.ApprovedByUserID != *s.SharedBy:
				set(fmt.Sprintf("Shared by %s but approved by %s: approve again to run as %s.",
					userName(s.SharedBy), userName(g.Row.ApprovedByUserID), userName(s.SharedBy)))
				continue
			}
		}
		if actor == nil {
			if actorErr != nil {
				set("The account that shared this note is unavailable: it was deleted or disabled, or its scope could not be read.")
			}
			continue
		}
		switch g.Grant.Kind {
		case AppKindCollection:
			c := g.Grant.Collection
			env := actor.ctx.NoteAppGrantEnv()
			exists, err := env.GroupExists(c.GroupID)
			switch {
			case err != nil:
				set("The target group could not be checked.")
			case !exists:
				set("The target group no longer exists.")
			default:
				writes := c.Permits(AppPermCreate) || c.Permits(AppPermUpdate) || c.Permits(AppPermDelete)
				if writes && !actor.canWrite {
					set("The account visitors run as is read-only and cannot write.")
				} else if writes {
					if ok, err := env.CanWriteGroup(c.GroupID); err == nil && !ok {
						set(fmt.Sprintf("The sharer cannot write to group '%s'.", ctx.noteAppGroupName(c.GroupID)))
					}
				} else if ok, err := env.CanSeeGroup(c.GroupID); err == nil && !ok {
					set(fmt.Sprintf("The sharer cannot see group '%s'.", ctx.noteAppGroupName(c.GroupID)))
				}
			}
		case AppKindQuery:
			q := g.Grant.Query
			if params, fe := decodeAppQueryParams(q, nil); fe != nil {
				set("The query has a parameter with no default.")
			} else if _, err := prepareAppQuery(q, params, 1); err != nil {
				set("The query no longer validates: " + oneLine(err.Error()))
			} else if _, e := actor.queryContext(q); e != nil {
				set("The query's scope is no longer reachable by the sharer.")
			}
		}
	}
	return out
}

func (ctx *MahresourcesContext) noteAppGroupName(id uint) string {
	// Through the caller's scoped handle: a group outside their subtree is
	// "group N", not its name.
	var g models.Group
	if res := ctx.db.Select("id, name").Where("id = ?", id).Limit(1).Find(&g); res.Error == nil && res.RowsAffected > 0 {
		return g.Name
	}
	return "group " + strconv.FormatUint(uint64(id), 10)
}

// ---- Create -----------------------------------------------------------------

// CreateNoteAppInput is POST /v1/note/app.
type CreateNoteAppInput struct {
	NoteID  uint
	Name    string
	OwnerID uint
	Title   string
	HTML    string
	Lang    *string
	// Grants is the raw JSON array of proposed grants (always saved pending).
	Grants json.RawMessage
}

// NoteAppGrantResult is one grant's outcome in a create or save response.
type NoteAppGrantResult struct {
	ID      uint               `json:"id"`
	Name    string             `json:"name"`
	State   string             `json:"state"`
	Version uint               `json:"version"`
	Change  string             `json:"change"`
	Summary NoteAppSummaryView `json:"summary"`
	// WillCreateGroup is the name of the group a dry run would create for
	// "groupId": "new".
	WillCreateGroup string `json:"willCreateGroup,omitempty"`
	// Sample is a query grant's first rows, run as the caller.
	Sample any `json:"sample,omitempty"`
}

// CreateNoteAppResult is the create response.
type CreateNoteAppResult struct {
	NoteID      uint                 `json:"noteId"`
	BlockID     uint                 `json:"blockId"`
	ContentHash string               `json:"contentHash"`
	Grants      []NoteAppGrantResult `json:"grants"`
	Lint        NoteAppLintView      `json:"lint"`
	Render      noteapplint.Report   `json:"render"`
	ApproveURL  string               `json:"approveUrl"`
}

// grantErrorsToOwner turns validator errors into the 422 (or 403) response.
func grantErrorsToOwner(errs AppGrantErrors) *NoteAppOwnerError {
	status := http.StatusUnprocessableEntity
	if errs.Forbidden() {
		status = http.StatusForbidden
	}
	return ownerErr(status, "invalid", "the grants did not validate", "errors", []AppGrantError(errs))
}

// CreateNoteApp creates the note when none is named and appends the app block,
// with any proposed grants (always pending), in one transaction: a refusal at
// any step leaves none of the note, block, dedicated groups or grants behind.
// What a before-hook wrote through mah.db is the hook's own and survives a
// later refusal (the hooks run before the transaction; see below).
//
// The plugin hooks the steps fire run outside that transaction, as on every
// other entity path. The before-hooks (before_note_create, and
// before_group_create for each group a grant asks to have created) run first,
// with nothing open: a hook may write through mah.db, call out, or veto,
// exactly as it may for any other create. The transaction then writes with the
// hooks' changes applied, and its after-hooks wait for the commit
// (deferredPluginHooks) and are dropped on a rollback, so no plugin hears of a
// note or group that was never committed. No hook therefore runs while the
// transaction holds a lock: neither the group tree lock (a hook that moves or
// deletes a group would wait on its own caller, #226) nor, on SQLite, the
// writer lock.
//
// The transaction takes the group tree lock in shared mode first and
// re-derives the caller's scope under it, so the note (an existing one, or the
// new one's owner) and the grants' groups are judged against the tree that
// holds when it commits, and validates the grants again there: a before-hook,
// or anyone else, may have changed what they name.
func (ctx *MahresourcesContext) CreateNoteApp(in CreateNoteAppInput) (*CreateNoteAppResult, *NoteAppOwnerError) {
	// It commits its own transaction and dispatches after-hooks once that has
	// committed, and runs its before-hooks with nothing open; nested in a
	// caller's transaction it could do neither.
	if _, inTransaction := ctx.db.Statement.ConnPool.(gorm.TxCommitter); inTransaction {
		return nil, ownerInternal(errNoteAppCreateInTransaction)
	}
	if !ctx.AuthEnabled() || ctx.principal != nil {
		if p := ctx.principal; p != nil && !p.CanWrite() {
			return nil, ownerFromGuard(ErrNoteNotEditable)
		}
	} else {
		return nil, ownerFromGuard(ErrNoteNotEditable)
	}
	content := map[string]string{"title": in.Title, "html": in.HTML}
	if in.Lang != nil {
		content["lang"] = *in.Lang
	}
	contentJSON, _ := json.Marshal(content)
	parsed, err := block_types.ParseAppContent(contentJSON)
	if err != nil {
		return nil, appContentError(err)
	}
	validateGrants := func(c *MahresourcesContext, noteID uint) ([]AppGrant, *NoteAppOwnerError) {
		if len(in.Grants) == 0 || string(in.Grants) == "null" {
			return nil, nil
		}
		grants, verrs := ValidateAppGrants(c.NoteAppGrantEnv(), AppGrantValidation{NoteID: noteID, AllowNewGroup: true}, in.Grants)
		if len(verrs) > 0 {
			return nil, grantErrorsToOwner(verrs)
		}
		return grants, nil
	}

	// Before the transaction: everything that can be refused is refused before
	// a hook runs, then the before-hooks. A new note has no other blocks, so
	// validating its grants against note 0 loses nothing.
	var noteName string
	var noteOwner *uint
	if in.NoteID != 0 {
		if e := ownerFromGuard(ctx.RequireNoteEditable(in.NoteID)); e != nil {
			return nil, e
		}
		var note models.Note
		if err := ctx.db.First(&note, in.NoteID).Error; err != nil {
			return nil, noteLookupError(err)
		}
		noteName, noteOwner = noteNameOf(&note), note.OwnerId
		if e := noteAppBlockCapError(ctx.unscopedDB(), in.NoteID); e != nil {
			return nil, e
		}
	}
	// The block is new on both paths, so it has no grants of its own yet.
	if err := ctx.lintAppBlock(contentJSON, 0); err != nil {
		return nil, appContentError(err)
	}
	grants, refusal := validateGrants(ctx, in.NoteID)
	if refusal != nil {
		return nil, refusal
	}
	var noteQuery query_models.NoteEditor
	var preparedNote noteWrite
	if in.NoteID == 0 && in.OwnerID == 0 && ctx.isScopedPrincipal() {
		// The note's insert would be refused (a group-limited account places a
		// new row inside its subtree); refuse before any hook runs.
		return nil, ownerErr(http.StatusForbidden, "a group-limited account must choose the group a new note goes in", "")
	}
	if in.NoteID == 0 {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = parsed.Title
		}
		noteQuery = query_models.NoteEditor{NoteCreator: query_models.NoteCreator{Name: name, OwnerId: in.OwnerID}}
		if preparedNote, err = ctx.prepareNoteWrite(&noteQuery); err != nil {
			return nil, ownerCreateError(err)
		}
		noteName, noteOwner = noteQuery.Name, preparedNote.ownerId
	}
	// The groups grants asked to have created, by grant name, with their
	// before_group_create already run.
	newGroups := map[string]*query_models.GroupCreator{}
	for _, g := range grants {
		if !g.NewGroup || g.Collection == nil {
			continue
		}
		var owner uint
		if noteOwner != nil {
			owner = *noteOwner
		}
		gq := &query_models.GroupCreator{Name: noteAppDedicatedGroupName(noteName, g), OwnerId: owner}
		if err := ctx.prepareGroupCreate(gq); err != nil {
			return nil, ownerCreateError(fmt.Errorf("could not create the group for grant %q: %w", g.Name, err))
		}
		newGroups[g.Name] = gq
	}

	var result *CreateNoteAppResult
	afterHooks := &deferredPluginHooks{}
	txErr := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		if err := tx.lockGroupTreeSharedBounded(tx.db); err != nil {
			refusal = ownerCreateError(err)
			return errNoteAppRefusal
		}
		tx.deferredHooks = afterHooks
		scoped, err := tx.rescopeTx(tx.db)
		if err != nil {
			refusal = ownerCreateError(err)
			return errNoteAppRefusal
		}
		tx.db = scoped

		noteID := in.NoteID
		var note models.Note
		if noteID == 0 {
			n, err := tx.writeNote(&noteQuery, preparedNote)
			if err != nil {
				refusal = ownerCreateError(err)
				return errNoteAppRefusal
			}
			note, noteID = *n, n.ID
		} else {
			if e := ownerFromGuard(tx.RequireNoteEditable(noteID)); e != nil {
				refusal = e
				return errNoteAppRefusal
			}
			// Locked, so the owner and name the dedicated groups were prepared
			// with (and their before_group_create saw) hold until the commit.
			lookup := tx.db
			if tx.Config.DbType == constants.DbTypePosgres {
				lookup = lookup.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			if err := lookup.First(&note, noteID).Error; err != nil {
				refusal = noteLookupError(err)
				return errNoteAppRefusal
			}
			if len(newGroups) > 0 && (!sameOptionalUint(note.OwnerId, noteOwner) || noteNameOf(&note) != noteName) {
				refusal = ownerErr(http.StatusConflict, "the note was moved or renamed while the app was being created; try again", "")
				return errNoteAppRefusal
			}
			if e := noteAppBlockCapError(tx.unscopedDB(), noteID); e != nil {
				refusal = e
				return errNoteAppRefusal
			}
		}
		current, e := validateGrants(tx, in.NoteID)
		if e != nil {
			refusal = e
			return errNoteAppRefusal
		}

		block, err := tx.CreateBlock(&query_models.NoteBlockEditor{NoteID: noteID, Type: "app", Content: contentJSON})
		if err != nil {
			refusal = appContentError(err)
			return errNoteAppRefusal
		}
		for i := range current {
			g := &current[i]
			if !g.NewGroup || g.Collection == nil {
				continue
			}
			gq, ok := newGroups[g.Name]
			if !ok {
				return fmt.Errorf("grant %q asks for a new group, which it did not before the transaction", g.Name)
			}
			grp, err := tx.writeGroup(gq)
			if err != nil {
				refusal = ownerCreateError(fmt.Errorf("could not create the group for grant %q: %w", g.Name, err))
				return errNoteAppRefusal
			}
			g.Collection.GroupID = grp.ID
			g.NewGroup = false
		}
		if len(current) > 0 {
			if err := ReplaceNoteAppGrants(tx.unscopedDB(), block.ID, current); err != nil {
				return err
			}
		}
		stored, err := ListNoteAppGrants(tx.unscopedDB(), block.ID)
		if err != nil {
			return err
		}
		names := tx.noteAppSummaryNames(block.ID, grantsOf(stored))
		out := &CreateNoteAppResult{NoteID: noteID, BlockID: block.ID, ContentHash: parsed.Hash(), Grants: []NoteAppGrantResult{},
			ApproveURL: NoteAppApproveURL(noteID, block.ID)}
		gnames := []string{}
		write := false
		for _, g := range stored {
			out.Grants = append(out.Grants, NoteAppGrantResult{ID: g.Row.ID, Name: g.Row.Name, State: g.Row.State,
				Version: g.Row.Version, Change: "added", Summary: noteAppSummaryView(g.Grant, names)})
			gnames = append(gnames, g.Row.Name)
			if g.Grant.Collection != nil && (g.Grant.Collection.Permits(AppPermCreate) || g.Grant.Collection.Permits(AppPermUpdate)) {
				write = true
			}
		}
		res, lerr := LintNoteAppContent(contentJSON, gnames, write)
		if lerr != nil {
			return lerr
		}
		out.Lint = NoteAppLintView{Errors: nonNilFindings(res.Errors), Warnings: nonNilFindings(res.Warnings)}
		out.Render = noteAppRender(parsed.HTML, stored)
		result = out
		return nil
	})
	if refusal != nil {
		return nil, refusal
	}
	if txErr != nil {
		return nil, ownerInternal(txErr)
	}
	// Each write cleared its search cache entries before the commit, where a
	// concurrent search could repopulate them from the old state (see
	// runBoundTransaction); clear them again now that it has committed.
	ctx.ClearSearchCache()
	afterHooks.drain(ctx)
	d := map[string]interface{}{"blockId": result.BlockID, "contentHash": result.ContentHash, "grants": grantNamesOf(result.Grants)}
	id := result.NoteID
	ctx.Logger().Info(models.LogActionCreate, "note", &id, "", "Created a note app", d)
	return result, nil
}

// noteLookupError maps a failed read of the carrier note: 404 when it is gone
// (or outside the caller's scope), otherwise a server failure.
func noteLookupError(err error) *NoteAppOwnerError {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ownerNotFound()
	}
	return ownerInternal(err)
}

// noteAppBlockCapError refuses a note that already has AppMaxBlocksPerNote app
// blocks (CreateBlock counts again, under its lock).
func noteAppBlockCapError(db *gorm.DB, noteID uint) *NoteAppOwnerError {
	var existing int64
	if err := db.Model(&models.NoteBlock{}).Where("note_id = ? AND type = ?", noteID, "app").Count(&existing).Error; err != nil {
		return ownerInternal(err)
	}
	if existing >= AppMaxBlocksPerNote {
		return ownerErr(http.StatusUnprocessableEntity, fmt.Sprintf("a note can have at most %d app blocks", AppMaxBlocksPerNote), "")
	}
	return nil
}

// errNoteAppCreateInTransaction refuses a CreateNoteApp on a context bound to
// a transaction.
var errNoteAppCreateInTransaction = errors.New("a note app is created in a transaction of its own and cannot be created inside one")

// errNoteAppRefusal rolls a transaction back when the refusal is already held in
// a closure variable.
var errNoteAppRefusal = errors.New("note app refusal")

func grantsOf(stored []StoredAppGrant) []AppGrant {
	out := make([]AppGrant, 0, len(stored))
	for _, g := range stored {
		out = append(out, g.Grant)
	}
	return out
}

func grantNamesOf(rs []NoteAppGrantResult) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Name)
	}
	return out
}

// appContentError maps a refused app content to its status: 413 for an oversize
// fragment, 422 for the lint's errors and for content or a block the caller can
// fix, 403 for a reference outside their scope and 404 for a missing row.
// Anything else is a server failure: a generic 500, the cause only in the log.
func appContentError(err error) *NoteAppOwnerError {
	var lint *NoteAppLintError
	switch {
	case errors.Is(err, block_types.ErrAppContentTooLarge):
		return ownerErr(http.StatusRequestEntityTooLarge, "the app is too large", err.Error())
	case errors.As(err, &lint):
		return ownerErr(http.StatusUnprocessableEntity, "lint", lint.Error(), "errors", lint.Errors)
	case errors.Is(err, ErrBlockReferenceOutOfScope):
		return ownerErr(http.StatusForbidden, err.Error(), "")
	case errors.Is(err, block_types.ErrAppContentInvalid), errors.Is(err, ErrBlockInvalid):
		return ownerErr(http.StatusUnprocessableEntity, err.Error(), "")
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ownerNotFound()
	}
	return ownerInternal(err)
}

// noteAppDedicatedGroupName is the name a "groupId": "new" group gets.
func noteAppDedicatedGroupName(noteName string, g AppGrant) string {
	name := strings.TrimSpace(g.Label)
	if noteName != "" {
		name = noteName + ": " + name
	}
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return name
}

// noteAppCreateNewGroups creates the dedicated group of every grant that asked
// for "groupId": "new" and fills the group id in. The group is created inside
// the note's own owner group when it has one, so a confined account can create
// it.
func (ctx *MahresourcesContext) noteAppCreateNewGroups(grants []AppGrant, note *models.Note) error {
	for i := range grants {
		g := &grants[i]
		if !g.NewGroup || g.Collection == nil {
			continue
		}
		var owner uint
		if note != nil && note.OwnerId != nil {
			owner = *note.OwnerId
		}
		grp, err := ctx.CreateGroup(&query_models.GroupCreator{Name: noteAppDedicatedGroupName(noteNameOf(note), *g), OwnerId: owner})
		if err != nil {
			return fmt.Errorf("could not create the group for grant %q: %w", g.Name, err)
		}
		g.Collection.GroupID = grp.ID
		g.NewGroup = false
	}
	return nil
}

// noteAppCreateErrors are the messages of the errors creating a note or a group
// returns for input the caller can fix. Any other error is a server failure.
var noteAppCreateErrors = map[string]bool{
	"note name needed":                             true,
	"note type not found":                          true,
	"owner group not found":                        true,
	"referenced note type or owner does not exist": true,
	"group name needed":                            true,
}

// ownerCreateError maps an error from creating the note or the dedicated group
// of a grant: 422 with its own words when the caller can fix it (anything in the
// chain is one of noteAppCreateErrors), 403 and 404 for a reference outside
// their scope or a missing row, 403 for an account changed since the request
// was bound (ErrAccountChanged, matched before the not-found it wraps), 503
// for an owner change that gave up waiting for the group tree lock
// (ErrGroupTreeBusy), and otherwise the generic 500, the cause only in the server log: a driver error
// can carry a DSN fragment or another caller's data.
func ownerCreateError(err error) *NoteAppOwnerError {
	var ve *schemaconcrete.ViolationError
	switch {
	case errors.Is(err, ErrBlockReferenceOutOfScope), errors.Is(err, ErrAccountChanged):
		return ownerErr(http.StatusForbidden, err.Error(), "")
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ownerNotFound()
	case errors.Is(err, ErrGroupTreeBusy):
		return ownerErr(http.StatusServiceUnavailable, err.Error(), "")
	case errors.As(err, &ve):
		return ownerErr(http.StatusUnprocessableEntity, err.Error(), "")
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if noteAppCreateErrors[e.Error()] {
			return ownerErr(http.StatusUnprocessableEntity, err.Error(), "")
		}
	}
	return ownerInternal(err)
}

func noteNameOf(n *models.Note) string {
	if n == nil {
		return ""
	}
	return n.Name
}

// ---- Content ----------------------------------------------------------------

// UpdateNoteAppContentInput is PUT /v1/note/app/content: a partial update.
type UpdateNoteAppContentInput struct {
	BlockID uint
	Title   *string
	HTML    *string
	Lang    *string
	// BaseHash is the draft hash the caller read. When present and not the current
	// draft hash, the save is refused with a 409 instead of overwriting a change
	// made elsewhere. Absent keeps last-write-wins.
	BaseHash *string
}

// UpdateNoteAppContentResult is its response.
type UpdateNoteAppContentResult struct {
	BlockID     uint               `json:"blockId"`
	NoteID      uint               `json:"noteId"`
	ContentHash string             `json:"contentHash"`
	Lint        NoteAppLintView    `json:"lint"`
	Render      noteapplint.Report `json:"render"`
}

// UpdateNoteAppContent changes the draft. It never changes what visitors run:
// they keep the published version until a person publishes this one.
func (ctx *MahresourcesContext) UpdateNoteAppContent(in UpdateNoteAppContentInput) (*UpdateNoteAppContentResult, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(in.BlockID)
	if e != nil {
		return nil, e
	}
	// The hash check and the write run behind the block lock approve and the
	// grant save take (a write to the block row first), so two saves that read
	// the same draft cannot both pass the check, and an approval cannot publish
	// code this save is replacing.
	var contentJSON []byte
	var refusal *NoteAppOwnerError
	err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		db := tx.unscopedDB()
		if err := db.Model(&models.NoteBlock{}).Where("id = ?", block.ID).Update("updated_at", time.Now()).Error; err != nil {
			return err
		}
		var locked models.NoteBlock
		if err := db.Where("id = ?", block.ID).Take(&locked).Error; err != nil {
			return err
		}
		cur, err := noteAppContentFromBlock(&locked)
		if err != nil {
			refusal = ownerInternal(err)
			return errNoteAppRefusal
		}
		if in.BaseHash != nil && *in.BaseHash != cur.Hash() {
			refusal = ownerStale("the app's code changed after you opened it, so this save was not applied", "draftContentHash", cur.Hash())
			return errNoteAppRefusal
		}
		noteAppHook("content:checked")
		next := map[string]string{"title": cur.Title, "html": cur.HTML}
		if in.Title != nil {
			next["title"] = *in.Title
		}
		if in.HTML != nil {
			next["html"] = *in.HTML
		}
		// lang is kept only when the content already names one or the caller does.
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(locked.Content, &raw)
		if _, has := raw["lang"]; has {
			next["lang"] = cur.Lang
		}
		if in.Lang != nil {
			next["lang"] = *in.Lang
		}
		contentJSON, _ = json.Marshal(next)
		if _, err := tx.UpdateBlockContent(block.ID, contentJSON); err != nil {
			refusal = appContentError(err)
			return errNoteAppRefusal
		}
		return nil
	})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, ownerInternal(err)
	}
	parsed, _ := block_types.ParseAppContent(contentJSON)
	grants, _ := ListNoteAppGrants(ctx.unscopedDB(), block.ID)
	gnames := []string{}
	write := false
	for _, g := range grants {
		gnames = append(gnames, g.Row.Name)
		if g.Grant.Collection != nil && (g.Grant.Collection.Permits(AppPermCreate) || g.Grant.Collection.Permits(AppPermUpdate)) {
			write = true
		}
	}
	res, _ := LintNoteAppContent(contentJSON, gnames, write)
	out := &UpdateNoteAppContentResult{BlockID: block.ID, NoteID: block.NoteID, ContentHash: parsed.Hash(),
		Lint:   NoteAppLintView{Errors: nonNilFindings(res.Errors), Warnings: nonNilFindings(res.Warnings)},
		Render: noteAppRender(parsed.HTML, grants)}
	id := block.NoteID
	ctx.Logger().Info(models.LogActionUpdate, "note", &id, "", "Edited a note app's draft", map[string]interface{}{
		"blockId": block.ID, "contentHash": out.ContentHash})
	return out, nil
}

// NoteAppShareBadge is what /admin/shares shows for a shared note that holds
// apps: how many grants are serving visitors right now, and whether any of them
// lets a visitor write.
type NoteAppShareBadge struct {
	LiveGrants   int
	CollectsData bool
}

// NoteAppShareBadges summarises the shared notes' apps. A grant counts as live
// under the dispatcher's own gate (enabled, approved for the published code, the
// sharer still the approver with sign-in on), and a paused app has none.
// Notes without an app block are absent from the map.
func (ctx *MahresourcesContext) NoteAppShareBadges(noteIDs []uint) map[uint]NoteAppShareBadge {
	out := map[uint]NoteAppShareBadge{}
	if len(noteIDs) == 0 {
		return out
	}
	var blocks []models.NoteBlock
	if err := ctx.unscopedDB().Model(&models.NoteBlock{}).Select("id, note_id").
		Where("type = ? AND note_id IN ?", "app", noteIDs).Find(&blocks).Error; err != nil {
		return out
	}
	authOn := ctx.AuthEnabled()
	for _, b := range blocks {
		s, e := ctx.noteAppSnapshot(ctx.unscopedDB(), b.NoteID, b.ID, false)
		if e != nil {
			continue
		}
		badge := out[b.NoteID]
		if !s.Paused {
			p := appGateParams{visitor: true, authOn: authOn, sharerID: s.SharedBy}
			for i := range s.Grants {
				g := &s.Grants[i]
				if s.gateGrant(g, p) != nil {
					continue
				}
				badge.LiveGrants++
				if g.Grant.Collection != nil {
					for _, perm := range g.Grant.Collection.Permissions {
						if perm == AppPermCreate || perm == AppPermUpdate {
							badge.CollectsData = true
						}
					}
				}
			}
		}
		out[b.NoteID] = badge
	}
	return out
}
