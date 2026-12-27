package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"mahresources/constants"
	"mahresources/idlock"
	"mahresources/models"
	"mahresources/models/block_types"
	"mahresources/models/query_models"
	"mahresources/mrql"
	"mahresources/plugin_system"
	"mahresources/schemaconcrete"
)

// Pure helpers and the few context methods the dispatcher's operations call.

// ---- Seams -----------------------------------------------------------------

// noteAppTestHook, when set, is called at the named points of a write so a test
// can inject the interleave (a pause or revoke landing in a window) rather than
// race for it. It is nil in production.
var noteAppTestHook func(point string)

func noteAppHook(point string) {
	if h := noteAppTestHook; h != nil {
		h(point)
	}
}

// ---- Snapshot helpers ------------------------------------------------------

func (s *appSnapshot) tokenGate(p appGateParams) *NoteAppError {
	if s.ShareToken == nil || !noteAppTokenEqual(*s.ShareToken, p.token) {
		return errAppDeadToken("token is not current")
	}
	return nil
}

func (s *appSnapshot) pauseGate() *NoteAppError {
	if s.Paused {
		return errAppGrantRefused("paused")
	}
	return nil
}

// publishedTitle is the title of the published code, which is what visitors run.
func (s *appSnapshot) publishedTitle() (string, bool) {
	if s.Published == nil {
		return "", false
	}
	if len(s.Published.Content) == 0 && s.db != nil {
		full, err := GetNoteAppPublished(s.db, s.Published.BlockID)
		if err != nil || full == nil {
			return "", false
		}
		s.Published = full
	}
	c, err := block_types.ParseAppContent(json.RawMessage(s.Published.Content))
	if err != nil {
		return "", false
	}
	return c.Title, true
}

// noteAppRecheck re-reads the app's state on the unscoped handle and refuses
// when the call's grant, token, pause flag or sharer changed since it started.
func (ctx *MahresourcesContext) noteAppRecheck(noteID, blockID uint, started StoredAppGrant, p appGateParams) *NoteAppError {
	return ctx.noteAppRecheckGrant(ctx.unscopedDB(), noteID, blockID, started, p)
}

// ---- Errors ----------------------------------------------------------------

// noteAppWriteError maps what a note write returned to what a visitor sees: a
// plugin hook's refusal is invalid with the hook's message; a deadline or
// cancellation is timeout; everything else, a hook that panicked or failed
// without refusing included, is unavailable.
func noteAppWriteError(err error) *NoteAppError {
	var abort *plugin_system.PluginAbortError
	var ve *schemaconcrete.ViolationError
	switch {
	case errors.As(err, &abort):
		return &NoteAppError{Code: NoteAppInvalid, Message: abort.Reason, Reason: "plugin refused"}
	case errors.As(err, &ve):
		return &NoteAppError{Code: NoteAppInvalid, Message: ve.Error(), Reason: "concrete schema"}
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return noteAppErr(NoteAppTimeout, noteAppMsgTimeout, "deadline")
	}
	return errAppUnavailable("write failed")
}

// ---- Arguments -------------------------------------------------------------

// decodeAppArgs reads a call's argument object with exact keys: nothing is
// folded and an unknown or repeated key is invalid. Empty input is {}.
func decodeAppArgs(raw []byte, allowed []string) (map[string]json.RawMessage, *NoteAppError) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		trimmed = []byte("{}")
	}
	var errs AppGrantErrors
	if allowed == nil {
		allowed = []string{}
	}
	obj, ok := decodeExactObject(trimmed, allowed, "args", &errs)
	if !ok {
		fe := map[string]string{}
		for _, e := range errs {
			key := e.Path
			msg := e.Message
			if strings.HasPrefix(msg, "unknown key") {
				msg = "Not an argument this call accepts."
			}
			fe[key] = msg
		}
		return nil, errAppInvalid(fe)
	}
	return obj, nil
}

// appPageArg reads the optional page (1..max, default 1).
func appPageArg(args map[string]json.RawMessage, max int) (int, map[string]string) {
	raw, ok := args["page"]
	if !ok {
		return 1, nil
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil || f != math.Trunc(f) || f < 1 || f > float64(max) {
		return 0, map[string]string{"page": "Must be a whole number from 1 to " + formatAppNumber(float64(max)) + "."}
	}
	return int(f), nil
}

// appWhereArg reads the optional exact match of a list call: one declared,
// non-private enum or boolean field and a value that fits it.
func appWhereArg(c *AppCollectionConfig, raw json.RawMessage) (*noteAppWhere, map[string]string) {
	if len(raw) == 0 {
		return nil, nil
	}
	var errs AppGrantErrors
	obj, ok := decodeExactObject(raw, nil, "where", &errs)
	if !ok || len(obj) != 1 {
		return nil, map[string]string{"where": "Match exactly one field."}
	}
	for name, rawVal := range obj {
		f := c.Field(name)
		if f == nil || f.Private || (f.Type != AppFieldEnum && f.Type != AppFieldBoolean) {
			return nil, map[string]string{"where." + name: "Not a field this list can be filtered by."}
		}
		var v any
		if json.Unmarshal(rawVal, &v) != nil {
			return nil, map[string]string{"where." + name: "Not a valid value."}
		}
		clean, msg := validateAppValue(*f, v)
		if msg != "" {
			return nil, map[string]string{"where." + name: msg}
		}
		return &noteAppWhere{field: name, value: clean}, nil
	}
	return nil, nil
}

// decodeAppQueryParams validates a query call's params: only declared params,
// each typed and within its limits, a default for every one not given. The
// returned map is ready for mrql.BindParams: strings go through
// AppForceStringParam, so "5" stays a string and a visitor can never have a
// value read as a number, a date or a function.
func decodeAppQueryParams(q *AppQueryConfig, raw json.RawMessage) (map[string]any, map[string]string) {
	given := map[string]json.RawMessage{}
	if len(raw) > 0 {
		var errs AppGrantErrors
		obj, ok := decodeExactObject(raw, nil, "params", &errs)
		if !ok {
			fe := map[string]string{}
			for _, e := range errs {
				fe[e.Path] = e.Message
			}
			if len(fe) == 0 {
				fe["params"] = "Must be an object."
			}
			return nil, fe
		}
		given = obj
	}
	fe := map[string]string{}
	declared := map[string]bool{}
	for _, p := range q.Params {
		declared[p.Name] = true
	}
	for name := range given {
		if !declared[name] {
			fe["params."+name] = "Not a parameter this query accepts."
		}
	}
	out := map[string]any{}
	for _, p := range q.Params {
		raw, has := given[p.Name]
		var v any
		if has {
			if json.Unmarshal(raw, &v) != nil {
				fe["params."+p.Name] = "Not a valid value."
				continue
			}
		}
		if !has || v == nil {
			switch d := p.Default.(type) {
			case string:
				out[p.Name] = AppForceStringParam(d)
			case float64:
				out[p.Name] = d
			}
			continue
		}
		switch p.Type {
		case "string":
			s, ok := v.(string)
			switch {
			case !ok:
				fe["params."+p.Name] = "Must be text."
			case containsBadRune(s):
				fe["params."+p.Name] = "Contains characters that aren't allowed."
			case p.MaxLength != nil && utf8.RuneCountInString(s) > *p.MaxLength:
				fe["params."+p.Name] = "At most " + formatAppNumber(float64(*p.MaxLength)) + " characters."
			default:
				out[p.Name] = AppForceStringParam(s)
			}
		case "enum":
			s, ok := v.(string)
			if ok && containsString(p.Options, s) {
				out[p.Name] = AppForceStringParam(s)
			} else {
				fe["params."+p.Name] = "Choose one of: " + strings.Join(p.Options, ", ") + "."
			}
		case "number":
			n, ok := v.(float64)
			switch {
			case !ok || math.IsNaN(n) || math.IsInf(n, 0):
				fe["params."+p.Name] = "Must be a number."
			case p.Min != nil && n < *p.Min:
				fe["params."+p.Name] = "At least " + formatAppNumber(*p.Min) + "."
			case p.Max != nil && n > *p.Max:
				fe["params."+p.Name] = "At most " + formatAppNumber(*p.Max) + "."
			default:
				out[p.Name] = n
			}
		}
	}
	if len(fe) > 0 {
		return nil, fe
	}
	return out, nil
}

func containsBadRune(s string) bool {
	for _, r := range s {
		if appBadRune(r, false) {
			return true
		}
	}
	return false
}

// ---- Output ----------------------------------------------------------------

// appInfoFieldView is what info says about a collection field.
func appInfoFieldView(f AppField) map[string]any {
	m := map[string]any{"name": f.Name, "type": f.Type, "required": f.Required, "private": f.Private}
	if len(f.Options) > 0 {
		m["options"] = f.Options
	}
	if f.Min != nil {
		m["min"] = *f.Min
	}
	if f.Max != nil {
		m["max"] = *f.Max
	}
	if f.MaxLength != nil {
		m["maxLength"] = *f.MaxLength
	}
	return m
}

// appInfoGrant is a grant as info lists it. It never carries group ids, tag
// ids, MRQL or anything an approver saw and a visitor need not. Visitors see the
// approved label, so an unapproved relabel never reaches them; draft mode shows
// the current one.
func appInfoGrant(g *StoredAppGrant, draft bool) map[string]any {
	label := g.Row.ApprovedLabel
	if draft || label == "" {
		label = g.Row.Label
	}
	if label == "" {
		label = g.Row.Name
	}
	m := map[string]any{"name": g.Row.Name, "kind": g.Grant.Kind, "label": label}
	switch g.Grant.Kind {
	case AppKindCollection:
		c := g.Grant.Collection
		fields := make([]any, 0, len(c.Fields))
		for _, f := range c.Fields {
			fields = append(fields, appInfoFieldView(f))
		}
		m["permissions"] = c.Permissions
		m["fields"] = fields
		m["params"] = []any{}
	case AppKindQuery:
		q := g.Grant.Query
		fields := make([]any, 0, len(q.Fields))
		for _, f := range q.Fields {
			fields = append(fields, map[string]any{"name": f})
		}
		params := make([]any, 0, len(q.Params))
		for _, p := range q.Params {
			pm := map[string]any{"name": p.Name, "type": p.Type, "default": p.Default}
			if p.MaxLength != nil {
				pm["maxLength"] = *p.MaxLength
			}
			if p.Min != nil {
				pm["min"] = *p.Min
			}
			if p.Max != nil {
				pm["max"] = *p.Max
			}
			if len(p.Options) > 0 {
				pm["options"] = p.Options
			}
			params = append(params, pm)
		}
		m["permissions"] = []string{"query"}
		m["fields"] = fields
		m["params"] = params
		m["total"] = q.Total
	}
	return m
}

// appEntryView is one entry as a visitor sees it: id, created, whether it is
// theirs, and the declared non-private fields, each as its declared type or null
// when the stored value no longer fits. Private fields are never in it.
func appEntryView(c *AppCollectionConfig, publicID string, note *models.Note, mine bool) map[string]any {
	meta := appMetaMap(note.Meta)
	fields := map[string]any{}
	for _, f := range c.Fields {
		if f.Private {
			continue
		}
		fields[f.Name] = projectAppValue(f, meta[f.Name])
	}
	return map[string]any{
		"id":      publicID,
		"created": note.CreatedAt.UTC().Format(time.RFC3339),
		"mine":    mine,
		"fields":  fields,
	}
}

// appMarshalMeta serializes an entry's Meta; tooLarge is true over 16 KiB.
func appMarshalMeta(meta map[string]any) (string, bool) {
	b, err := json.Marshal(meta)
	if err != nil || len(b) > AppMaxEntryMetaBytes {
		return "", true
	}
	return string(b), false
}

// appMergeMeta applies validated update values to the note's current Meta at the
// top level: a value replaces its key, a nil removes it, other keys stay.
func appMergeMeta(current []byte, values map[string]any) map[string]any {
	meta := appMetaMap(current)
	for k, v := range values {
		if v == nil {
			delete(meta, k)
		} else {
			meta[k] = v
		}
	}
	return meta
}

// appEntryEditor is a new entry note: named from the title field, in the grant's
// group, with its note type and fixed tags.
func appEntryEditor(c *AppCollectionConfig, id uint, metaJSON, description string, title any) *query_models.NoteEditor {
	e := &query_models.NoteEditor{ID: id}
	e.Name = appTitleFromValue(title)
	e.Description = description
	e.Meta = metaJSON
	e.OwnerId = c.GroupID
	e.NoteTypeId = c.NoteTypeID
	e.Tags = append([]uint(nil), c.Tags...)
	return e
}

// appUpdateEditor is an update of an entry note with every current value passed
// through, so the one thing that changes is Meta. NoteEditor's fields are each
// set here (a test reflects over the struct and fails if one is added that this
// does not set).
func appUpdateEditor(n *models.Note, metaJSON string) *query_models.NoteEditor {
	e := &query_models.NoteEditor{ID: n.ID}
	e.Name = n.Name
	e.Description = n.Description
	e.Meta = metaJSON
	if n.StartDate != nil {
		e.StartDate = n.StartDate.Format(constants.TimeFormat)
	}
	if n.EndDate != nil {
		e.EndDate = n.EndDate.Format(constants.TimeFormat)
	}
	if n.OwnerId != nil {
		e.OwnerId = *n.OwnerId
	}
	if n.NoteTypeId != nil {
		e.NoteTypeId = *n.NoteTypeId
	}
	for _, t := range n.Tags {
		e.Tags = append(e.Tags, t.ID)
	}
	for _, g := range n.Groups {
		e.Groups = append(e.Groups, g.ID)
	}
	for _, r := range n.Resources {
		e.Resources = append(e.Resources, r.ID)
	}
	return e
}

// ---- Locks -----------------------------------------------------------------

var noteAppEntryLocks = idlock.New[uint](0, nil)

// noteAppLockEntry serializes visitor updates to one entry in this process. The
// wait ends when ctx does, so a disconnected visitor stops waiting. Like the
// rate limiter it is per process.
func (ctx *MahresourcesContext) noteAppLockEntry(c context.Context, noteID uint) (unlock func(), err error) {
	if err := noteAppEntryLocks.AcquireContext(c, noteID); err != nil {
		return nil, err
	}
	return func() { noteAppEntryLocks.Release(noteID) }, nil
}

// ---- Query -----------------------------------------------------------------

// prepareAppQuery parses the grant's MRQL, binds the validated params and
// validates, then applies the page: a clone with Limit = limit+1 and
// Offset = (page-1)*limit, so hasMore is exact and pages never skew.
func prepareAppQuery(q *AppQueryConfig, params map[string]any, page int) (*mrql.Query, error) {
	parsed, err := mrql.Parse(q.MRQL)
	if err != nil {
		return nil, err
	}
	if err := mrql.BindParams(parsed, params); err != nil {
		return nil, err
	}
	if err := mrql.Validate(parsed); err != nil {
		return nil, err
	}
	parsed.Limit = q.Limit + 1
	parsed.Offset = (page - 1) * q.Limit
	return parsed, nil
}

// appQueryParamProblem returns the param whose bound value err is about, and
// why: "2026-13" given for a date. name is "" when the query itself is at fault.
func appQueryParamProblem(q *AppQueryConfig, err error) (name, msg string) {
	var ve *mrql.ValidationError
	if !errors.As(err, &ve) || ve.Pos < 0 || ve.Pos >= len(q.MRQL) || q.MRQL[ve.Pos] != '$' {
		return "", ""
	}
	at := q.MRQL[ve.Pos+1:]
	for _, p := range q.Params {
		if strings.HasPrefix(at, p.Name) && len(p.Name) == ve.Length-1 {
			return p.Name, "Not a valid value: " + ve.Message + "."
		}
	}
	return "", ""
}

// noteAppRunQuery runs a query grant on this (derived, scoped) context and
// builds the response from the allow-list. The rows are built field by field; a
// model is never serialized. A projected meta.<key> that is private in an
// enabled collection grant whose group is inside the query's scope is dropped,
// and so is the key from the row.
func (ctx *MahresourcesContext) noteAppRunQuery(r context.Context, q *AppQueryConfig, params map[string]any, page int) (map[string]any, *NoteAppError) {
	parsed, err := prepareAppQuery(q, params, page)
	if err != nil {
		if name, msg := appQueryParamProblem(q, err); name != "" {
			return nil, errAppInvalid(map[string]string{"params." + name: msg})
		}
		return nil, errAppUnavailable("query no longer validates")
	}
	private, err := ctx.noteAppPrivateMetaKeys(q.ScopeGroupID, q.Scope == AppScopeEverything)
	if err != nil {
		return nil, errAppUnavailable("private fields could not be read")
	}
	// A filter on a private key (a $param or a fixed value, with any operator)
	// would let a visitor read the value by probing it, and a fixed ORDER BY on
	// one shows the ranking of the values, even though the key is dropped from
	// every row. Fail closed, before the
	// query runs and from the grants and entries alone, so the answer is the same
	// whether or not any row matches: a different answer for "matched" and "did
	// not" is itself the oracle. The keys covered are those private in the
	// query's scope and those private in a grant that has an entry in scope, which
	// includes entries moved out of their collection's group.
	if guarded := append(appQueryWhereMetaKeys(q), appQueryOrderMetaKeys(q)...); len(guarded) > 0 {
		entryPrivate, err := ctx.noteAppScopedEntryPrivateKeys(q.ScopeGroupID, q.Scope == AppScopeEverything)
		if err != nil {
			return nil, errAppUnavailable("private fields could not be read")
		}
		for _, k := range guarded {
			if private[k] || entryPrivate[k] {
				return nil, errAppUnavailable("query filters or sorts by a private field")
			}
		}
	}
	res, err := ctx.ExecuteMRQLParsed(r, parsed, 0, 0)
	if err != nil {
		return nil, noteAppQueryError(err)
	}

	type item struct {
		id         uint
		name, desc string
		created    time.Time
		updated    time.Time
		meta       []byte
		res        *models.Resource
		tagKind    string
	}
	var items []item
	for i := range res.Resources {
		x := &res.Resources[i]
		items = append(items, item{id: x.ID, name: x.Name, desc: x.Description, created: x.CreatedAt, updated: x.UpdatedAt, meta: x.Meta, res: x, tagKind: "resource"})
	}
	for i := range res.Notes {
		x := &res.Notes[i]
		items = append(items, item{id: x.ID, name: x.Name, desc: x.Description, created: x.CreatedAt, updated: x.UpdatedAt, meta: x.Meta, tagKind: "note"})
	}
	for i := range res.Groups {
		x := &res.Groups[i]
		items = append(items, item{id: x.ID, name: x.Name, desc: x.Description, created: x.CreatedAt, updated: x.UpdatedAt, meta: x.Meta, tagKind: "group"})
	}
	hasMore := len(items) > q.Limit
	if hasMore {
		items = items[:q.Limit]
	}

	wantsTags, wantsDescription := false, false
	for _, f := range q.Fields {
		wantsTags = wantsTags || f == "tags"
		wantsDescription = wantsDescription || f == "description"
	}
	var tags map[uint][]string
	if wantsTags && len(items) > 0 {
		ids := make([]uint, len(items))
		for i, it := range items {
			ids[i] = it.id
		}
		if tags, err = ctx.noteAppLoadTags(items[0].tagKind, ids); err != nil {
			return nil, errAppUnavailable("tags could not be read")
		}
	}
	var entryNotes map[uint]bool
	if wantsDescription && len(res.Notes) > 0 {
		ids := make([]uint, 0, len(res.Notes))
		for _, n := range res.Notes {
			ids = append(ids, n.ID)
		}
		if entryNotes, err = ctx.noteAppEntryNoteIDs(ids); err != nil {
			return nil, errAppUnavailable("entries could not be read")
		}
	}

	var entryPrivate map[uint]map[string]bool
	for _, f := range q.Fields {
		if appMetaKey(f) != "" && len(res.Notes) > 0 {
			ids := make([]uint, 0, len(items))
			for _, it := range items {
				if it.tagKind == "note" {
					ids = append(ids, it.id)
				}
			}
			if entryPrivate, err = ctx.noteAppEntryPrivateKeys(ids); err != nil {
				return nil, errAppUnavailable("private fields could not be read")
			}
			break
		}
	}

	rows := make([]any, 0, len(items))
	for _, it := range items {
		meta := appMetaMap(it.meta)
		row := map[string]any{}
		for _, f := range q.Fields {
			switch {
			case f == "id":
				row[f] = it.id
			case f == "name":
				row[f] = it.name
			case f == "description":
				d := it.desc
				if entryNotes[it.id] {
					d = decodeAppDescription(d)
				}
				row[f] = d
			case f == "created":
				row[f] = it.created.UTC().Format(time.RFC3339)
			case f == "updated":
				row[f] = it.updated.UTC().Format(time.RFC3339)
			case f == "tags":
				names := tags[it.id]
				if names == nil {
					names = []string{}
				}
				row[f] = names
			case strings.HasPrefix(f, "meta."):
				k := strings.TrimPrefix(f, "meta.")
				if private[k] || (it.tagKind == "note" && entryPrivate[it.id][k]) {
					continue
				}
				v, ok := meta[k]
				if !ok {
					v = nil
				}
				row[f] = v
			case it.res != nil && f == "contentType":
				row[f] = it.res.ContentType
			case it.res != nil && f == "fileSize":
				row[f] = it.res.FileSize
			case it.res != nil && f == "width":
				row[f] = it.res.Width
			case it.res != nil && f == "height":
				row[f] = it.res.Height
			}
		}
		rows = append(rows, row)
	}
	body := map[string]any{"rows": rows, "hasMore": hasMore}
	if q.Total {
		counted, err := prepareAppQuery(q, params, 1)
		if err != nil {
			return nil, errAppUnavailable("query no longer validates")
		}
		n, err := ctx.CountMRQLParsed(r, counted)
		if err != nil {
			return nil, noteAppQueryError(err)
		}
		body["total"] = n
	}
	return body, nil
}

func noteAppQueryError(err error) *NoteAppError {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return noteAppErr(NoteAppTimeout, noteAppMsgTimeout, "query deadline")
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errAppUnavailable("query target is gone")
	}
	return errAppUnavailable("query failed")
}
