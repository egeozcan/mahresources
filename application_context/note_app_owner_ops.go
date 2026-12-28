package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/noteapplint"
)

// noteAppTestFail lets a test fail an owner operation at a named point inside
// its transaction, to prove the whole operation rolls back.
var noteAppTestFail func(point string) error

func noteAppFailAt(point string) error {
	if noteAppTestFail != nil {
		return noteAppTestFail(point)
	}
	return nil
}

// ---- PUT grants -------------------------------------------------------------

// PutNoteAppGrantsInput is PUT /v1/note/app/grants: the complete list of the
// block's grants, the versions the caller read, and whether to only preview.
type PutNoteAppGrantsInput struct {
	BlockID uint
	Grants  json.RawMessage
	// ExpectedVersions maps every existing grant's name to the version the
	// caller read. A missing or different one is a 409.
	ExpectedVersions map[string]uint
	DryRun           bool
	// StripPrivateFields lets a save remove a collection grant that has entries
	// with private fields: the private keys are removed from those entry notes.
	// Without it such a removal is refused, because with the grant gone nothing
	// marks those keys private any more.
	StripPrivateFields bool
	// DropEntries lets a save remove (or rename, which is a removal and an
	// addition) a grant whose entries are live. The entry notes stay, but they
	// lose their link to the app: the owner's entries view, a visitor editing
	// their own entry and maxEntries stop seeing them. Without it such a save is
	// refused with 409 grant_has_entries.
	DropEntries bool
}

// PutNoteAppGrantsResult is its response.
type PutNoteAppGrantsResult struct {
	DryRun  bool                 `json:"dryRun"`
	Grants  []NoteAppGrantResult `json:"grants"`
	Removed []string             `json:"removed"`
	// TakenOffline names the previously enabled grants this save widened, which
	// stop serving visitors until a person approves them again.
	TakenOffline []string        `json:"takenOffline"`
	Lint         NoteAppLintView `json:"lint"`
	// DemotedElsewhere names enabled query grants in other blocks that this save
	// moved to pending: they project a field that is now private.
	DemotedElsewhere []string `json:"demotedElsewhere,omitempty"`
	// Strips lists, per grant, the private keys this save removes from entry
	// notes and how many entries lose them. With DryRun it is what a save with
	// stripPrivateFields would do; it is empty when nothing is stripped.
	Strips []NoteAppStripResult `json:"strips,omitempty"`
	// Drops lists, per removed grant, how many live entries lose their link to
	// the app. With DryRun it is what a save with dropEntries would do.
	Drops []NoteAppDropResult `json:"drops,omitempty"`
}

// NoteAppDropResult is one removed grant's share of a dropEntries save.
type NoteAppDropResult struct {
	Grant   string `json:"grant"`
	Entries int64  `json:"entries"`
}

// NoteAppStripResult is one grant's share of a stripPrivateFields save.
type NoteAppStripResult struct {
	Grant   string   `json:"grant"`
	Keys    []string `json:"keys"`
	Entries int64    `json:"entries"`
}

func (ctx *MahresourcesContext) noteAppSubtreeFunc() AppSubtreeFunc {
	env := ctx.NoteAppGrantEnv()
	return func(child, ancestor uint) bool {
		if child == ancestor {
			return false
		}
		ok, err := env.GroupInSubtree(child, ancestor)
		return err == nil && ok
	}
}

// PutNoteAppGrants replaces the block's grants. A change that only narrows what
// visitors can do keeps an enabled grant enabled; any other changed grant goes
// back to pending; a label-only change keeps the state. With DryRun nothing is
// written and no group is created: the answer says what would happen.
func (ctx *MahresourcesContext) PutNoteAppGrants(in PutNoteAppGrantsInput) (*PutNoteAppGrantsResult, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(in.BlockID)
	if e != nil {
		return nil, e
	}
	if len(in.Grants) == 0 || string(in.Grants) == "null" {
		return nil, ownerBadRequest("grants is required (an empty list removes every grant)")
	}
	var note noteRef
	if err := ctx.unscopedDB().Table("notes").Select("id, name, owner_id").Where("id = ?", block.NoteID).Take(&note).Error; err != nil {
		return nil, ownerInternal(err)
	}

	var out *PutNoteAppGrantsResult
	var refusal *NoteAppOwnerError
	work := func(tx *MahresourcesContext) error {
		if !in.DryRun {
			// The note row, then the block row, then the grants: the order every note
			// app write takes. A disable or an unshare of this note waits here, so the
			// state this save writes back below cannot undo it (see LockNoteRow).
			if err := lockNoteRowThenWrite(tx.unscopedDB(), block.NoteID); err != nil {
				return err
			}
			// Write first: the lock every approve and save takes.
			if err := tx.unscopedDB().Model(&models.NoteBlock{}).Where("id = ?", block.ID).Update("updated_at", time.Now()).Error; err != nil {
				return err
			}
		}
		stored, err := ListNoteAppGrants(tx.unscopedDB(), block.ID)
		if err != nil {
			return err
		}
		for _, g := range stored {
			v, ok := in.ExpectedVersions[g.Row.Name]
			if !ok || v != g.Row.Version {
				current := map[string]uint{}
				for _, s := range stored {
					current[s.Row.Name] = s.Row.Version
				}
				refusal = ownerStale("the grants changed since you read them; read them again", "versions", current)
				return errNoteAppRefusal
			}
		}
		for name := range in.ExpectedVersions {
			found := false
			for _, g := range stored {
				found = found || g.Row.Name == name
			}
			if !found {
				refusal = ownerStale("a grant you listed no longer exists: " + name)
				return errNoteAppRefusal
			}
		}
		grants, verrs := ValidateAppGrants(tx.NoteAppGrantEnv(), AppGrantValidation{NoteID: block.NoteID, BlockID: block.ID, AllowNewGroup: true}, in.Grants)
		if len(verrs) > 0 {
			refusal = grantErrorsToOwner(verrs)
			return errNoteAppRefusal
		}

		old := map[string]StoredAppGrant{}
		for _, g := range stored {
			old[g.Row.Name] = g
		}
		// A collection grant that is removed, becomes a query grant, or stops
		// declaring one of its private fields takes with it the marker that says
		// which keys of its entry notes are private. A field that is still
		// declared stays covered: making it public is a widening the owner
		// re-approves.
		type stripJob struct {
			grantID uint
			keys    []string
		}
		var strips []stripJob
		var stripped []NoteAppStripResult
		var stripNames, stripKeys []string
		var stripEntries int64
		for _, g := range stored {
			c := g.Grant.Collection
			if c == nil || len(c.PrivateFieldNames()) == 0 {
				continue
			}
			var next *AppCollectionConfig
			for _, ng := range grants {
				if ng.Name == g.Row.Name {
					next = ng.Collection
				}
			}
			var lost []string
			for _, k := range c.PrivateFieldNames() {
				if next == nil || next.Field(k) == nil {
					lost = append(lost, k)
				}
			}
			if len(lost) == 0 {
				continue
			}
			n, err := CountLiveNoteAppEntries(tx.unscopedDB(), g.Row.ID, "")
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			strips = append(strips, stripJob{grantID: g.Row.ID, keys: lost})
			stripped = append(stripped, NoteAppStripResult{Grant: g.Row.Name, Keys: append([]string(nil), lost...), Entries: n})
			stripNames = append(stripNames, g.Row.Name)
			stripKeys = append(stripKeys, lost...)
			stripEntries += n
		}
		if len(strips) > 0 && !in.StripPrivateFields {
			sort.Strings(stripKeys)
			noun := "notes"
			if stripEntries == 1 {
				noun = "note"
			}
			refusal = ownerErr(http.StatusConflict, "private_entries",
				fmt.Sprintf("saving %s would leave %d entry %s holding private fields (%s) with nothing marking them private. Send stripPrivateFields true to remove those fields from the entry notes as part of the save, or keep the grant",
					strings.Join(stripNames, ", "), stripEntries, noun, strings.Join(stripKeys, ", ")),
				"grants", stripNames, "entries", stripEntries)
			return errNoteAppRefusal
		}
		// A removed grant takes its app_entries rows with it, which is what ties
		// an entry note to the app. Refuse unless the owner said to drop them.
		var drops []NoteAppDropResult
		var dropNames []string
		var dropEntries int64
		keptNames := map[string]bool{}
		for _, g := range grants {
			keptNames[g.Name] = true
		}
		for _, g := range stored {
			if keptNames[g.Row.Name] {
				continue
			}
			n, err := CountLiveNoteAppEntries(tx.unscopedDB(), g.Row.ID, "")
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			drops = append(drops, NoteAppDropResult{Grant: g.Row.Name, Entries: n})
			dropNames = append(dropNames, g.Row.Name)
			dropEntries += n
		}
		if len(drops) > 0 && !in.DropEntries {
			parts := make([]string, len(drops))
			for i, d := range drops {
				parts[i] = fmt.Sprintf("%s (%d)", d.Grant, d.Entries)
			}
			refusal = ownerErr(http.StatusConflict, "grant_has_entries",
				fmt.Sprintf("saving would remove grants that hold entries: %s. The entry notes stay, but they lose their link to the app: they no longer show in the owner's entries view, visitors can no longer edit their own, and they stop counting toward maxEntries. Send dropEntries true to remove the grants anyway, or keep them (renaming a grant is a removal)",
					strings.Join(parts, ", ")),
				"grants", dropNames, "entries", dropEntries)
			return errNoteAppRefusal
		}
		inSubtree := tx.noteAppSubtreeFunc()
		type decision struct {
			grant  AppGrant
			change string
			prev   *StoredAppGrant
			group  string
		}
		decisions := make([]decision, 0, len(grants))
		kept := map[string]bool{}
		res := &PutNoteAppGrantsResult{DryRun: in.DryRun, Grants: []NoteAppGrantResult{}, Removed: []string{}, TakenOffline: []string{}, Strips: stripped, Drops: drops}
		for _, g := range grants {
			kept[g.Name] = true
			d := decision{grant: g}
			if p, ok := old[g.Name]; ok {
				pp := p
				d.prev = &pp
				d.change = string(ClassifyAppGrantChange(p.Grant, g, inSubtree))
				if d.change == string(AppChangeWidened) && p.Row.State == models.NoteAppGrantEnabled {
					res.TakenOffline = append(res.TakenOffline, g.Name)
				}
			} else {
				d.change = "added"
			}
			if g.NewGroup {
				d.group = noteAppDedicatedGroupName(note.Name, g)
			}
			decisions = append(decisions, d)
		}
		for _, g := range stored {
			if !kept[g.Row.Name] {
				res.Removed = append(res.Removed, g.Row.Name)
			}
		}
		sort.Strings(res.Removed)

		if in.DryRun {
			names := tx.noteAppSummaryNames(block.ID, grants)
			for _, d := range decisions {
				r := NoteAppGrantResult{Name: d.grant.Name, State: models.NoteAppGrantPending, Change: d.change,
					Summary: noteAppSummaryView(d.grant, names), WillCreateGroup: d.group}
				if d.prev != nil {
					r.ID, r.Version = d.prev.Row.ID, d.prev.Row.Version
					r.State = predictedGrantState(d.change, d.prev.Row.State)
					if d.change != string(AppChangeUnchanged) {
						r.Version++
					}
				}
				if d.grant.Query != nil {
					r.Sample = tx.noteAppSampleQuery(block.NoteID, d.grant.Query)
				}
				res.Grants = append(res.Grants, r)
			}
			res.Grants = append(res.Grants, removedGrantResults(stored, kept)...)
			out = res
			return nil
		}

		var nn models.Note
		nn.ID, nn.Name = note.ID, note.Name
		nn.OwnerId = note.OwnerID
		if err := tx.noteAppCreateNewGroups(grants, &nn); err != nil {
			refusal = ownerCreateError(err)
			return errNoteAppRefusal
		}
		var strippedNoteIDs []uint
		for _, s := range strips {
			stripped, err := StripNoteAppEntryMetaKeys(tx.unscopedDB(), s.grantID, s.keys)
			if err != nil {
				return err
			}
			strippedNoteIDs = append(strippedNoteIDs, stripped...)
		}
		if len(strippedNoteIDs) > 0 {
			tx.reevaluateStrippedNotesAfterCommit(strippedNoteIDs)
		}
		noteAppHook("put-grants:before-write")
		if err := ReplaceNoteAppGrants(tx.unscopedDB(), block.ID, grants); err != nil {
			return err
		}
		after, err := ListNoteAppGrants(tx.unscopedDB(), block.ID)
		if err != nil {
			return err
		}
		for _, a := range after {
			for _, d := range decisions {
				if d.grant.Name == a.Row.Name && d.prev != nil && d.change == string(AppChangeNarrowed) && a.Row.State != d.prev.Row.State {
					// Conditional on the version just written: a change made since then
					// keeps its state instead of being overwritten.
					if _, err := SetNoteAppGrantStateAtVersion(tx.unscopedDB(), a.Row.ID, a.Row.Version, d.prev.Row.State); err != nil {
						return err
					}
				}
			}
		}
		// A field that stopped being searchable (or became private, or was
		// removed) still sits in its entries' descriptions, which a query grant
		// can project. Rewrite them in this save, whatever state the grant ends
		// in.
		for _, a := range after {
			for _, d := range decisions {
				if d.grant.Name == a.Row.Name && d.prev != nil && d.prev.Grant.Collection != nil && d.grant.Collection != nil &&
					appDescriptionFieldsDropped(d.prev.Grant.Collection, d.grant.Collection) {
					if err := noteAppRegenerateEntryDescriptions(tx.unscopedDB(), a.Row.ID, d.grant.Collection); err != nil {
						return err
					}
				}
			}
		}
		if err := noteAppFailAt("put-grants:after-write"); err != nil {
			return err
		}
		demoted, err := tx.noteAppDemoteConflictingQueries(tx.unscopedDB(), block.ID)
		if err != nil {
			return err
		}
		res.DemotedElsewhere = demoted
		after, err = ListNoteAppGrants(tx.unscopedDB(), block.ID)
		if err != nil {
			return err
		}
		names := tx.noteAppSummaryNames(block.ID, grantsOf(after))
		changeOf := map[string]string{}
		for _, d := range decisions {
			changeOf[d.grant.Name] = d.change
		}
		for _, a := range after {
			res.Grants = append(res.Grants, NoteAppGrantResult{ID: a.Row.ID, Name: a.Row.Name, State: a.Row.State,
				Version: a.Row.Version, Change: changeOf[a.Row.Name], Summary: noteAppSummaryView(a.Grant, names)})
		}
		res.Grants = append(res.Grants, removedGrantResults(stored, kept)...)
		out = res
		return nil
	}

	var err error
	if in.DryRun {
		err = work(ctx)
	} else {
		err = ctx.WithTransaction(work)
	}
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, ownerInternal(err)
	}

	gnames := []string{}
	write := false
	for _, g := range out.Grants {
		gnames = append(gnames, g.Name)
	}
	if list, lerr := ListNoteAppGrants(ctx.unscopedDB(), block.ID); lerr == nil && !in.DryRun {
		for _, g := range list {
			if g.Grant.Collection != nil && (g.Grant.Collection.Permits(AppPermCreate) || g.Grant.Collection.Permits(AppPermUpdate)) {
				write = true
			}
		}
	}
	if res, lerr := LintNoteAppContent(json.RawMessage(block.Content), gnames, write); lerr == nil {
		out.Lint = NoteAppLintView{Errors: nonNilFindings(res.Errors), Warnings: nonNilFindings(res.Warnings)}
	} else {
		out.Lint = NoteAppLintView{Errors: []noteapplint.Finding{}, Warnings: []noteapplint.Finding{}}
	}
	if !in.DryRun {
		id := block.NoteID
		ctx.Logger().Info(models.LogActionUpdate, "note", &id, "", "Saved a note app's grants", map[string]interface{}{
			"blockId": block.ID, "grants": gnames, "removed": out.Removed, "takenOffline": out.TakenOffline})
	}
	return out, nil
}

type noteRef struct {
	ID      uint
	Name    string
	OwnerID *uint
}

func predictedGrantState(change, prev string) string {
	switch change {
	case string(AppChangeUnchanged), string(AppChangeNeutral), string(AppChangeNarrowed):
		return prev
	}
	return models.NoteAppGrantPending
}

// noteAppSampleQuery runs a query grant as the caller (the preview principal),
// so the owner sees what the grant would return. Failures yield nil.
func (ctx *MahresourcesContext) noteAppSampleQuery(noteID uint, q *AppQueryConfig) any {
	note := models.Note{ID: noteID}
	actor, e := ctx.appPrincipalFor(ctx.requestContext(), &note, true)
	if e != nil {
		return nil
	}
	params, fe := decodeAppQueryParams(q, nil)
	if fe != nil {
		return map[string]any{"error": "a parameter has no default, so the query was not run"}
	}
	qctx, e := actor.queryContext(q)
	if e != nil {
		return map[string]any{"error": e.Message}
	}
	body, e := qctx.noteAppRunQuery(actor.r, q, params, 1)
	if e != nil {
		return map[string]any{"error": e.Message}
	}
	if items, ok := body["items"].([]map[string]any); ok && len(items) > 5 {
		body["items"] = items[:5]
	} else if items, ok := body["items"].([]any); ok && len(items) > 5 {
		body["items"] = items[:5]
	}
	return body
}

func (ctx *MahresourcesContext) requestContext() context.Context {
	if ctx.currentRequest != nil {
		return ctx.currentRequest.Context()
	}
	return context.Background()
}

// ---- Approve / disable / pause / resume -------------------------------------

// ApproveNoteAppInput is POST /v1/note/app/grant/enable.
type ApproveNoteAppInput struct {
	BlockID uint
	// ContentHash is the draft hash the person was shown.
	ContentHash string
	Grants      []NoteAppGrantRef
	// AcknowledgeCheck is "problems" to publish despite structural findings.
	AcknowledgeCheck string
	// Share also shares the note (or takes the share over) in the same step.
	Share bool
}

// ApproveNoteAppResult is its response.
type ApproveNoteAppResult struct {
	BlockID     uint                 `json:"blockId"`
	NoteID      uint                 `json:"noteId"`
	ContentHash string               `json:"contentHash"`
	Published   bool                 `json:"published"`
	Grants      []NoteAppGrantResult `json:"grants"`
	Shared      bool                 `json:"shared"`
	ShareToken  string               `json:"shareToken,omitempty"`
	ShareURL    string               `json:"shareUrl,omitempty"`
}

// ApproveNoteApp publishes the draft and enables the named grants, each pinned
// at the version the person saw, in one transaction. reqCtx is the request's
// context: it carries how the request authenticated, which the human gate reads.
func (ctx *MahresourcesContext) ApproveNoteApp(reqCtx context.Context, in ApproveNoteAppInput) (*ApproveNoteAppResult, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(in.BlockID)
	if e != nil {
		return nil, e
	}
	if e := ctx.requireHumanApproval(reqCtx, block.NoteID, block.ID, false); e != nil {
		return nil, e
	}
	if in.ContentHash == "" {
		return nil, ownerBadRequest("contentHash is required: the hash of the draft you reviewed")
	}
	// An empty list is allowed: it publishes the code and enables nothing.
	if in.AcknowledgeCheck != "" && in.AcknowledgeCheck != "problems" {
		return nil, ownerBadRequest(`acknowledgeCheck must be "problems" or omitted`)
	}
	approver := ctx.noteAppActingUser()

	var out *ApproveNoteAppResult
	var refusal *NoteAppOwnerError
	err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		db := tx.unscopedDB()
		if err := LockNoteRow(db, block.NoteID); err != nil {
			return err
		}
		if err := db.Model(&models.NoteBlock{}).Where("id = ?", block.ID).Update("updated_at", time.Now()).Error; err != nil {
			return err
		}
		noteAppHook("approve:locked")

		var cur models.NoteBlock
		if err := db.Where("id = ?", block.ID).Take(&cur).Error; err != nil {
			return err
		}
		hash, err := block_types.AppContentHashFromJSON(json.RawMessage(cur.Content))
		if err != nil {
			refusal = appContentError(err)
			return errNoteAppRefusal
		}
		if hash != in.ContentHash {
			refusal = ownerStale("the draft changed after you reviewed it", "contentHash", hash)
			return errNoteAppRefusal
		}
		stored, err := ListNoteAppGrants(db, block.ID)
		if err != nil {
			return err
		}
		byID := map[uint]StoredAppGrant{}
		for _, g := range stored {
			byID[g.Row.ID] = g
		}
		chosen := make([]StoredAppGrant, 0, len(in.Grants))
		for _, ref := range in.Grants {
			g, ok := byID[ref.ID]
			if !ok || g.Row.Version != ref.Version {
				refusal = ownerStale("a grant changed after you reviewed it", "grantId", ref.ID)
				return errNoteAppRefusal
			}
			chosen = append(chosen, g)
		}
		names := make([]string, 0, len(stored))
		write := false
		for _, g := range stored {
			names = append(names, g.Row.Name)
			if g.Grant.Collection != nil && (g.Grant.Collection.Permits(AppPermCreate) || g.Grant.Collection.Permits(AppPermUpdate)) {
				write = true
			}
		}
		if lint, lerr := LintNoteAppContent(json.RawMessage(cur.Content), names, write); lerr == nil && len(lint.Errors) > 0 {
			refusal = ownerErr(http.StatusUnprocessableEntity, "lint", "the draft has errors that block publishing", "errors", lint.Errors)
			return errNoteAppRefusal
		}
		check, err := tx.noteAppCheckFor(block.ID, hash)
		if err != nil {
			return err
		}
		if check != nil && check.Structural > 0 && in.AcknowledgeCheck != "problems" {
			refusal = ownerErr(http.StatusConflict, "a11y_problems", "the draft preview reported accessibility problems; fix them or send acknowledgeCheck \"problems\"",
				"findings", check.Findings)
			return errNoteAppRefusal
		}
		env := tx.NoteAppGrantEnv()
		for _, g := range chosen {
			if c := g.Grant.Collection; c != nil {
				writes := c.Permits(AppPermCreate) || c.Permits(AppPermUpdate) || c.Permits(AppPermDelete)
				ok, cerr := env.CanSeeGroup(c.GroupID)
				if writes {
					ok, cerr = env.CanWriteGroup(c.GroupID)
				}
				if cerr != nil {
					return cerr
				}
				if !ok {
					verb := "see"
					if writes {
						verb = "write to"
					}
					refusal = ownerErr(http.StatusForbidden, fmt.Sprintf("you cannot %s group '%s', so you cannot approve grant %s", verb, tx.noteAppGroupName(c.GroupID), g.Row.Name), "")
					return errNoteAppRefusal
				}
			}
			if q := g.Grant.Query; q != nil {
				// Saving checked the query against the private fields that
				// existed then; a collection approved or moved since can have
				// made it read one.
				if msg := tx.noteAppQueryPrivateProblem(block.NoteID, block.ID, q); msg != "" {
					refusal = ownerErr(http.StatusUnprocessableEntity, "private_field", "grant "+g.Row.Name+": "+msg, "grant", g.Row.Name)
					return errNoteAppRefusal
				}
				ok := true
				var cerr error
				if q.Scope == AppScopeEverything {
					ok = env.Unconfined()
				} else if q.ScopeGroupID != 0 {
					ok, cerr = env.CanSeeGroup(q.ScopeGroupID)
				}
				if cerr != nil {
					return cerr
				}
				if !ok {
					refusal = ownerErr(http.StatusForbidden, "you cannot run the query of grant "+g.Row.Name+", so you cannot approve it", "")
					return errNoteAppRefusal
				}
			}
		}

		if err := UpsertNoteAppPublished(db, block.ID, hash, json.RawMessage(cur.Content), approver); err != nil {
			return err
		}
		if err := ApproveNoteAppGrantRows(db, block.ID, hash, approver, in.Grants); err != nil {
			if errors.Is(err, ErrNoteAppGrantStale) {
				refusal = ownerStale("a grant changed after you reviewed it")
				return errNoteAppRefusal
			}
			return err
		}
		res := &ApproveNoteAppResult{BlockID: block.ID, NoteID: block.NoteID, ContentHash: hash, Published: true, Grants: []NoteAppGrantResult{}}
		if in.Share {
			var note models.Note
			if err := db.Where("id = ?", block.NoteID).Take(&note).Error; err != nil {
				return err
			}
			token := ""
			if note.ShareToken == nil {
				t, err := tx.ShareNote(block.NoteID)
				if err != nil {
					return err
				}
				token = t
			} else {
				takeOver := tx.AuthEnabled() && approver != nil && (note.ShareCreatedByUserId == nil || *note.ShareCreatedByUserId != *approver)
				if !takeOver {
					// The share keeps resolving as its recorded sharer, so the
					// token is that account's reach: hand it back only to a
					// principal ShareTokenFor would disclose it to (#156). This
					// stops a group-limited principal with no user id, for whom
					// no takeover can be recorded, from reading it.
					tp := tx.ShareTokenFor(&note)
					if tp == nil {
						refusal = ownerErr(http.StatusForbidden, ErrShareTokenWithheld.Error(), "")
						return errNoteAppRefusal
					}
					token = *tp
				} else {
					// The approver takes the share over in this transaction, so
					// the token resolves under the approver's own scope (#156).
					token = *note.ShareToken
					if err := db.Model(&models.Note{}).Where("id = ?", block.NoteID).Update("share_created_by_user_id", *approver).Error; err != nil {
						return err
					}
					// The grants approved in this call carry the approver; the
					// others on the note were approved by the previous sharer.
					if err := ResetNoteAppGrantsNotApprovedBy(db, block.NoteID, approver); err != nil {
						return err
					}
				}
			}
			res.Shared, res.ShareToken, res.ShareURL = true, token, "/s/"+token
		}
		if err := noteAppFailAt("approve:after-share"); err != nil {
			return err
		}
		if _, err := tx.noteAppDemoteConflictingQueries(db, block.ID); err != nil {
			return err
		}
		after, err := ListNoteAppGrants(db, block.ID)
		if err != nil {
			return err
		}
		sn := tx.noteAppSummaryNames(block.ID, grantsOf(after))
		for _, g := range after {
			res.Grants = append(res.Grants, NoteAppGrantResult{ID: g.Row.ID, Name: g.Row.Name, State: g.Row.State,
				Version: g.Row.Version, Summary: noteAppSummaryView(g.Grant, sn)})
		}
		out = res
		return nil
	})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, ownerInternal(err)
	}
	id := block.NoteID
	details := map[string]interface{}{"blockId": block.ID, "contentHash": out.ContentHash, "grants": grantNamesOf(out.Grants), "shared": out.Shared}
	if approver != nil {
		details["approvedByUserId"] = *approver
	}
	// How the approval was made: the person's browser session, an MCP call the
	// person confirmed, or (sign-in off, where the gate is open) any other request.
	switch {
	case auth.AuthenticationMechanismFromContext(reqCtx) == auth.AuthenticationMechanismCookie:
		details["approvalChannel"] = "browser"
	case auth.HumanConfirmed(reqCtx):
		details["approvalChannel"] = "mcp-confirmation"
	default:
		details["approvalChannel"] = "api"
	}
	ctx.Logger().Info(models.LogActionUpdate, "note", &id, "", "Approved a note app", details)
	return out, nil
}

// DisableNoteAppGrants turns the named grants off. Visitors lose them at once.
func (ctx *MahresourcesContext) DisableNoteAppGrantsByName(blockID uint, names []string) ([]string, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return nil, e
	}
	if len(names) == 0 {
		return nil, ownerBadRequest("names is required: the names of the grants to disable")
	}
	stored, err := ListNoteAppGrants(ctx.unscopedDB(), block.ID)
	if err != nil {
		return nil, ownerInternal(err)
	}
	have := map[string]bool{}
	for _, g := range stored {
		have[g.Row.Name] = true
	}
	for _, n := range names {
		if !have[n] {
			return nil, ownerErr(http.StatusNotFound, "no such grant: "+n, "")
		}
	}
	// The note row and the block row first, like every note app write, so a save
	// that is about to write a grant's old state back cannot do it after this.
	if err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		if err := lockNoteRowThenWrite(tx.unscopedDB(), block.NoteID); err != nil {
			return err
		}
		if err := lockNoteAppBlockRows(tx.unscopedDB(), block.ID); err != nil {
			return err
		}
		_, err := DisableNoteAppGrants(tx.unscopedDB(), block.ID, names)
		return err
	}); err != nil {
		return nil, ownerInternal(err)
	}
	id := block.NoteID
	ctx.Logger().Info(models.LogActionUpdate, "note", &id, "", "Disabled note app grants", map[string]interface{}{"blockId": block.ID, "grants": names})
	return names, nil
}

// PauseNoteApp refuses every visitor call until the app is resumed. Anyone who
// can edit the note may pause: it only removes access.
func (ctx *MahresourcesContext) PauseNoteApp(blockID uint) *NoteAppOwnerError {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return e
	}
	if err := SetNoteAppPaused(ctx.unscopedDB(), block.ID, true, ctx.noteAppActingUser()); err != nil {
		return ownerInternal(err)
	}
	id := block.NoteID
	ctx.Logger().Info(models.LogActionUpdate, "note", &id, "", "Paused a note app", map[string]interface{}{"blockId": block.ID})
	return nil
}

// ResumeNoteApp lifts a pause. It restores access, so it passes the same human
// gate as enabling.
func (ctx *MahresourcesContext) ResumeNoteApp(reqCtx context.Context, blockID uint) *NoteAppOwnerError {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return e
	}
	if e := ctx.requireHumanApproval(reqCtx, block.NoteID, block.ID, true); e != nil {
		return e
	}
	if err := SetNoteAppPaused(ctx.unscopedDB(), block.ID, false, ctx.noteAppActingUser()); err != nil {
		return ownerInternal(err)
	}
	id := block.NoteID
	ctx.Logger().Info(models.LogActionUpdate, "note", &id, "", "Resumed a note app", map[string]interface{}{"blockId": block.ID})
	return nil
}

// ---- Check ------------------------------------------------------------------

const (
	noteAppMaxCheckFindings = 50
	noteAppMaxCheckBytes    = 16 << 10
)

// RecordNoteAppCheck stores the accessibility result of the owner's draft
// preview. Only a browser session may send it: the findings gate publishing, and
// an agent could otherwise record an empty result for itself.
func (ctx *MahresourcesContext) RecordNoteAppCheck(reqCtx context.Context, blockID uint, hash string, findings []NoteAppCheckFinding) *NoteAppOwnerError {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return e
	}
	if e := ctx.requireBrowserSession(reqCtx); e != nil {
		return e
	}
	content, err := noteAppContentFromBlock(block)
	if err != nil {
		return ownerInternal(err)
	}
	if hash == "" || hash != content.Hash() {
		return ownerStale("the draft changed since this check ran", "contentHash", content.Hash())
	}
	if len(findings) > noteAppMaxCheckFindings {
		return ownerBadRequest(fmt.Sprintf("at most %d findings", noteAppMaxCheckFindings))
	}
	for i := range findings {
		f := &findings[i]
		if f.Kind != "structural" && f.Kind != "contrast" {
			return ownerBadRequest(`finding kind must be "structural" or "contrast"`)
		}
		if f.Rule == "" {
			return ownerBadRequest("finding rule is required")
		}
		f.Message = appTruncateRunes(f.Message, 300)
		f.Rule = appTruncateRunes(f.Rule, 80)
	}
	if findings == nil {
		findings = []NoteAppCheckFinding{}
	}
	raw, _ := json.Marshal(findings)
	if len(raw) > noteAppMaxCheckBytes {
		return ownerBadRequest("the findings are too large")
	}
	if err := UpsertNoteAppCheck(ctx.unscopedDB(), block.ID, hash, raw); err != nil {
		return ownerInternal(err)
	}
	return nil
}

// ---- Rotate -----------------------------------------------------------------

// RotateNoteShareResult is the rotate response.
type RotateNoteShareResult struct {
	ShareToken string `json:"shareToken"`
	ShareURL   string `json:"shareUrl"`
}

// RotateNoteShare replaces the note's share token. The old link stops working at
// once; the grants stay as they are. The swap is a compare-and-set on the token
// read first, so two concurrent rotations cannot both succeed. The new token
// is a public link, not an account credential, and is never logged.
func (ctx *MahresourcesContext) RotateNoteShare(reqCtx context.Context, noteID uint) (*RotateNoteShareResult, *NoteAppOwnerError) {
	if e := ownerFromGuard(ctx.RequireNoteEditable(noteID)); e != nil {
		return nil, e
	}
	var note models.Note
	if err := ctx.unscopedDB().Select("id, name, share_token").Where("id = ?", noteID).Take(&note).Error; err != nil {
		return nil, ownerNotFound()
	}
	if note.ShareToken == nil {
		return nil, ownerErr(http.StatusConflict, "this note is not shared", "")
	}
	if err := noteAppFailAt("rotate:before-tx"); err != nil {
		return nil, ownerInternal(err)
	}
	token := auth.GenerateShareToken()
	var lost bool
	var refusal *NoteAppOwnerError
	err := ctx.WithTransaction(func(tx *MahresourcesContext) error {
		db := tx.unscopedDB()
		// The sharer is read under the note's row lock, in the transaction that
		// replaces it: an approval that takes the share over changes it without
		// changing the token, so a read made earlier can be the previous sharer.
		if err := LockNoteRow(db, noteID); err != nil {
			return err
		}
		var cur models.Note
		if err := db.Select("id, share_token, share_created_by_user_id").Where("id = ?", noteID).Take(&cur).Error; err != nil {
			return err
		}
		now := sharerID(tx.principal)
		takeover := tx.AuthEnabled() && !sameUintPtr(cur.ShareCreatedByUserId, now)
		// Rotating by an account that is not the sharer makes it the sharer,
		// which turns on the enabled grants it approved: that needs a person.
		if acting := tx.noteAppActingUser(); takeover && acting != nil {
			blockID, err := FirstEnabledNoteAppGrantBlock(db, noteID, acting)
			if err != nil {
				return err
			}
			if blockID != 0 {
				if e := tx.requireHumanToShare(reqCtx, noteID, blockID, "replacing the share link"); e != nil {
					refusal = e
					return errNoteAppRefusal
				}
			}
		}
		res := db.Model(&models.Note{}).Where("id = ? AND share_token = ?", noteID, *note.ShareToken).Updates(map[string]any{
			"share_token":              token,
			"share_created_at":         time.Now(),
			"share_created_by_user_id": now,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			lost = true
			return errNoteAppRefusal
		}
		// A new sharer withdraws the previous sharer's approvals, the way
		// stopping sharing does.
		if takeover {
			return ResetNoteAppGrantsNotApprovedBy(db, noteID, now)
		}
		return nil
	})
	if refusal != nil {
		return nil, refusal
	}
	if lost {
		return nil, ownerStale("the share link changed while rotating; read the note again")
	}
	if err != nil {
		return nil, ownerInternal(err)
	}
	ctx.Logger().Info(models.LogActionUpdate, "note", &noteID, note.Name, "Rotated the share token", nil)
	return &RotateNoteShareResult{ShareToken: token, ShareURL: "/s/" + token}, nil
}

// ---- Entries ----------------------------------------------------------------

// NoteAppEntryView is one entry as the owner sees it, private fields included.
type NoteAppEntryView struct {
	PublicID  string          `json:"publicId"`
	NoteID    uint            `json:"noteId"`
	Name      string          `json:"name"`
	Source    string          `json:"source"`
	CreatedAt time.Time       `json:"createdAt"`
	Fields    json.RawMessage `json:"fields"`
}

// NoteAppEntryFieldView is one declared field of the grant, so the dialog can
// label its columns and mark the write-only and searchable ones.
type NoteAppEntryFieldView struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Private    bool   `json:"private"`
	Searchable bool   `json:"searchable"`
}

// NoteAppEntriesView is the entries listing of one grant.
type NoteAppEntriesView struct {
	Grant    string `json:"grant"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
	// Total counts the entries the Source filter selects.
	Total   int64 `json:"total"`
	OverCap bool  `json:"overCap"`
	// PreviewCount counts the grant's entries made in the owner's preview.
	PreviewCount int64                   `json:"previewCount"`
	GroupID      uint                    `json:"groupId"`
	GroupName    string                  `json:"groupName"`
	NoteTypeID   uint                    `json:"noteTypeId,omitempty"`
	TitleField   string                  `json:"titleField"`
	Fields       []NoteAppEntryFieldView `json:"fields"`
	// GroupHasOtherNotes is true when the group holds notes that are not this
	// grant's entries, so "Open in Notes" shows more than the entries.
	GroupHasOtherNotes bool               `json:"groupHasOtherNotes"`
	Entries            []NoteAppEntryView `json:"entries,omitempty"`
	// NoteIDs is set instead of Entries by an ids-only read.
	NoteIDs []uint `json:"noteIds,omitempty"`
}

// NoteAppEntriesQuery is GET /v1/note/app/entries.
type NoteAppEntriesQuery struct {
	BlockID uint
	Grant   string
	Page    int
	// Source limits the listing to "visitor" or "preview" entries.
	Source string
	// IDsOnly returns the matching entries' note ids instead of a page.
	IDsOnly bool
}

// ListNoteAppEntries pages the live entries of one collection grant.
func (ctx *MahresourcesContext) ListNoteAppEntries(q NoteAppEntriesQuery) (*NoteAppEntriesView, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(q.BlockID)
	if e != nil {
		return nil, e
	}
	if q.Grant == "" {
		return nil, ownerBadRequest("grant is required")
	}
	if q.Source != "" && q.Source != models.AppEntrySourceVisitor && q.Source != models.AppEntrySourcePreview {
		return nil, ownerBadRequest(`source must be "visitor" or "preview"`)
	}
	page := q.Page
	if page < 1 {
		page = 1
	}
	stored, err := ListNoteAppGrants(ctx.unscopedDB(), block.ID)
	if err != nil {
		return nil, ownerInternal(err)
	}
	var g *StoredAppGrant
	for i := range stored {
		if stored[i].Row.Name == q.Grant {
			g = &stored[i]
		}
	}
	if g == nil {
		return nil, ownerErr(http.StatusNotFound, "no such grant: "+q.Grant, "")
	}
	c := g.Grant.Collection
	if c == nil {
		return nil, ownerBadRequest("grant " + q.Grant + " is not a collection grant")
	}
	// The entries are notes in the grant's group. A caller confined to a subtree
	// that does not include it can edit this note but not read them.
	if visible, err := ctx.NoteAppGrantEnv().CanSeeGroup(c.GroupID); err != nil {
		return nil, ownerInternal(err)
	} else if !visible {
		return nil, ownerErr(http.StatusForbidden, "you cannot see the group this grant collects entries in", "")
	}
	db := ctx.unscopedDB()
	all, err := CountLiveNoteAppEntries(db, g.Row.ID, "")
	if err != nil {
		return nil, ownerInternal(err)
	}
	total := all
	if q.Source != "" {
		if total, err = CountLiveNoteAppEntries(db, g.Row.ID, q.Source); err != nil {
			return nil, ownerInternal(err)
		}
	}
	previews := total
	if q.Source != models.AppEntrySourcePreview {
		if previews, err = CountLiveNoteAppEntries(db, g.Row.ID, models.AppEntrySourcePreview); err != nil {
			return nil, ownerInternal(err)
		}
	}
	out := &NoteAppEntriesView{Grant: q.Grant, Page: page, PageSize: noteAppEntriesPageSize, Total: total,
		OverCap: all > int64(c.MaxEntries), PreviewCount: previews, GroupID: c.GroupID, NoteTypeID: c.NoteTypeID,
		TitleField: c.TitleField, Fields: make([]NoteAppEntryFieldView, 0, len(c.Fields))}
	for _, f := range c.Fields {
		out.Fields = append(out.Fields, NoteAppEntryFieldView{Name: f.Name, Type: f.Type, Private: f.Private, Searchable: f.Searchable})
	}
	out.GroupName = ctx.noteAppGroupName(c.GroupID)
	if n, err := CountNoteAppGroupNotesOutsideEntries(db, c.GroupID, g.Row.ID); err == nil {
		out.GroupHasOtherNotes = n > 0
	}

	if q.IDsOnly {
		ids, err := ListNoteAppEntryNoteIDs(db, g.Row.ID, q.Source)
		if err != nil {
			return nil, ownerInternal(err)
		}
		out.NoteIDs = ids
		out.Page, out.PageSize = 1, len(ids)
		return out, nil
	}
	rows, err := ListNoteAppEntryRows(db, g.Row.ID, q.Source, (page-1)*noteAppEntriesPageSize, noteAppEntriesPageSize)
	if err != nil {
		return nil, ownerInternal(err)
	}
	out.Entries = []NoteAppEntryView{}
	for _, r := range rows {
		meta := json.RawMessage(r.Meta)
		if len(meta) == 0 {
			meta = json.RawMessage("{}")
		}
		out.Entries = append(out.Entries, NoteAppEntryView{PublicID: r.PublicID, NoteID: r.NoteID, Name: r.NoteName,
			Source: r.Source, CreatedAt: r.CreatedAt, Fields: meta})
	}
	return out, nil
}

func removedGrantResults(stored []StoredAppGrant, kept map[string]bool) []NoteAppGrantResult {
	var out []NoteAppGrantResult
	for _, g := range stored {
		if !kept[g.Row.Name] {
			out = append(out, NoteAppGrantResult{ID: g.Row.ID, Name: g.Row.Name, State: g.Row.State, Version: g.Row.Version,
				Change: "removed", Summary: noteAppSummaryView(g.Grant, AppSummaryNames{})})
		}
	}
	return out
}

// OwnerFrameApp is what the owner frame route serves: the code of one app block
// in published or draft form. Published never falls back to the draft.
type OwnerFrameApp struct {
	Title, Lang, HTML, ContentHash string
	// Label is Title made unique among the note's apps ("Title (2)"), like the
	// share page's, so two frames on the owner's page never share a landmark name.
	Label string
	// Published is false when mode is published and nothing was published.
	Published bool
}

// OwnerFrame resolves the frame the caller may open.
func (ctx *MahresourcesContext) OwnerFrame(blockID uint, mode string) (*OwnerFrameApp, *NoteAppOwnerError) {
	frame, e := ctx.ownerFrame(blockID, mode)
	if e != nil {
		return nil, e
	}
	block, _ := ctx.noteAppOwnerBlock(blockID)
	frame.Label = ctx.noteAppOwnerLabel(block)
	return frame, nil
}

// noteAppOwnerLabel is the draft title of the block, with " (n)" when n-1 apps
// before it on the note have the same title. The panel computes the same name
// for its landmarks and frame titles.
func (ctx *MahresourcesContext) noteAppOwnerLabel(block *models.NoteBlock) string {
	var blocks []models.NoteBlock
	if err := ctx.unscopedDB().Model(&models.NoteBlock{}).Select("id, note_id, type, position, content").
		Where("note_id = ? AND type = ?", block.NoteID, "app").Order("position ASC, id ASC").Find(&blocks).Error; err != nil {
		blocks = []models.NoteBlock{*block}
	}
	titleOf := func(b *models.NoteBlock) string {
		if c, err := noteAppContentFromBlock(b); err == nil && c.Title != "" {
			return c.Title
		}
		return "App"
	}
	title, n := titleOf(block), 1
	for i := range blocks {
		if blocks[i].ID == block.ID {
			break
		}
		if titleOf(&blocks[i]) == title {
			n++
		}
	}
	if n > 1 {
		return title + " (" + strconv.Itoa(n) + ")"
	}
	return title
}

func (ctx *MahresourcesContext) ownerFrame(blockID uint, mode string) (*OwnerFrameApp, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return nil, e
	}
	switch mode {
	case "draft":
		c, err := noteAppContentFromBlock(block)
		if err != nil {
			return nil, ownerInternal(err)
		}
		return &OwnerFrameApp{Title: c.Title, Lang: c.Lang, HTML: c.HTML, ContentHash: c.Hash(), Published: true}, nil
	case "published":
		pub, err := GetNoteAppPublished(ctx.unscopedDB(), block.ID)
		if err != nil {
			return nil, ownerInternal(err)
		}
		if pub == nil {
			c, _ := noteAppContentFromBlock(block)
			return &OwnerFrameApp{Title: c.Title}, nil
		}
		c, err := block_types.ParseAppContent(json.RawMessage(pub.Content))
		if err != nil {
			return nil, ownerInternal(err)
		}
		return &OwnerFrameApp{Title: c.Title, Lang: c.Lang, HTML: c.HTML, ContentHash: pub.ContentHash, Published: true}, nil
	}
	return nil, ownerBadRequest(`mode must be "published" or "draft"`)
}

// OwnerNoteAppCall checks the caller may use the owner call route for the block
// and returns the dispatcher input's note id and mode. A never-published app is
// refused in published mode, and delete is refused there.
func (ctx *MahresourcesContext) OwnerNoteAppCall(blockID uint, mode, op string) (uint, NoteAppMode, *NoteAppOwnerError) {
	block, e := ctx.noteAppOwnerBlock(blockID)
	if e != nil {
		return 0, "", e
	}
	switch mode {
	case "draft":
		return block.NoteID, NoteAppModeDraft, nil
	case "published":
		if op == "delete" {
			return 0, "", ownerErr(http.StatusUnprocessableEntity, "Delete entries from the entries view", "")
		}
		pub, err := GetNoteAppPublished(ctx.unscopedDB(), block.ID)
		if err != nil {
			return 0, "", ownerInternal(err)
		}
		if pub == nil {
			return 0, "", ownerErr(http.StatusConflict, "not published yet", "")
		}
		return block.NoteID, NoteAppModePreview, nil
	}
	return 0, "", ownerBadRequest(`mode must be "published" or "draft"`)
}

func sameUintPtr(a, b *uint) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
