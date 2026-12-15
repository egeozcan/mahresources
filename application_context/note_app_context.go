package application_context

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/types"
)

// The visitor and preview dispatcher for note apps
// (docs/plans/2026-12-14-note-apps.md, "Visitor surface"). This file holds the
// vocabulary (errors, input, result), the one function that decides whose rights
// a call runs with (appPrincipalFor), and the visitor cookie helpers. The
// operations are in note_app_dispatch.go, and everything that touches a table is
// a *MahresourcesContext method in note_app_ops.go (reads) or note_app_store.go
// (writes).
//
// Layout rule, enforced by internal/arch/note_app_actor_test.go: the dispatch
// operations are methods on appActor and reach the database only through
// actor.ctx, which is bound to the principal appPrincipalFor picked.

// The error codes a visitor sees. They are the codes the bridge's MahError
// carries (see "Bridge API inside the app").
const (
	NoteAppNotFound     = "not_found"
	NoteAppForbidden    = "forbidden"
	NoteAppInvalid      = "invalid"
	NoteAppRateLimited  = "rate_limited"
	NoteAppLimitReached = "limit_reached"
	NoteAppUnavailable  = "unavailable"
	NoteAppTooLarge     = "too_large"
	NoteAppTimeout      = "timeout"
)

// The exact visitor messages, asserted by tests.
const (
	noteAppMsgForbiddenGrant = "This app isn't accepting that right now."
	noteAppMsgForbiddenPerm  = "This app doesn't allow that."
	noteAppMsgNotFound       = "That entry doesn't exist or can't be changed from here."
	noteAppMsgInvalid        = "Some fields need attention."
	noteAppMsgLimitReached   = "This form has reached its limit and isn't taking more entries."
	noteAppMsgUnavailable    = "This app is temporarily unavailable."
	noteAppMsgTooLarge       = "That's more data than this app accepts."
	noteAppMsgTimeout        = "The server didn't answer in time. Try again."
)

// NoteAppError is a refusal the visitor (or the owner's preview) can be shown.
// Reason is for logs and tests only: it says which check refused, and a route
// must never send it.
type NoteAppError struct {
	Code        string
	Message     string
	FieldErrors map[string]string
	// RetryAfter is the seconds until a rate-limited call may be retried.
	RetryAfter int
	Reason     string
}

func (e *NoteAppError) Error() string {
	if e.Reason != "" {
		return e.Code + ": " + e.Message + " (" + e.Reason + ")"
	}
	return e.Code + ": " + e.Message
}

// HTTPStatus is the status a route answers with.
func (e *NoteAppError) HTTPStatus() int {
	switch e.Code {
	case NoteAppNotFound:
		return http.StatusNotFound
	case NoteAppForbidden:
		return http.StatusForbidden
	case NoteAppInvalid:
		return http.StatusUnprocessableEntity
	case NoteAppRateLimited:
		return http.StatusTooManyRequests
	case NoteAppLimitReached:
		return http.StatusConflict
	case NoteAppTooLarge:
		return http.StatusRequestEntityTooLarge
	case NoteAppTimeout:
		return http.StatusGatewayTimeout
	}
	return http.StatusServiceUnavailable
}

func noteAppErr(code, message, reason string) *NoteAppError {
	return &NoteAppError{Code: code, Message: message, Reason: reason}
}

func errAppGrantRefused(reason string) *NoteAppError {
	return noteAppErr(NoteAppForbidden, noteAppMsgForbiddenGrant, reason)
}
func errAppPermRefused(reason string) *NoteAppError {
	return noteAppErr(NoteAppForbidden, noteAppMsgForbiddenPerm, reason)
}
func errAppEntryNotFound() *NoteAppError {
	return noteAppErr(NoteAppNotFound, noteAppMsgNotFound, "entry")
}
func errAppDeadToken(reason string) *NoteAppError {
	return noteAppErr(NoteAppNotFound, "Not found.", reason)
}
func errAppUnavailable(reason string) *NoteAppError {
	return noteAppErr(NoteAppUnavailable, noteAppMsgUnavailable, reason)
}
func errAppInvalid(fieldErrors map[string]string) *NoteAppError {
	return &NoteAppError{Code: NoteAppInvalid, Message: noteAppMsgInvalid, FieldErrors: fieldErrors}
}
func errAppRateLimited(retry time.Duration) *NoteAppError {
	secs := int((retry + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return &NoteAppError{Code: NoteAppRateLimited, RetryAfter: secs,
		Message: fmt.Sprintf("Too many requests from your connection. Try again in %d seconds.", secs)}
}

// SpendNoteAppCall counts one visitor call of the given op against the rate
// limiter and answers the 429 error when it does not fit. The token must already
// be known to be the note's current one, so an unknown token never makes a key.
func (ctx *MahresourcesContext) SpendNoteAppCall(token, clientIP, op string) *NoteAppError {
	if ok, retry := ctx.noteAppLimiter.Allow(token, clientIP, noteAppCallClassOf(op)); !ok {
		return errAppRateLimited(retry)
	}
	return nil
}

// SpendNoteAppRequest counts one request to the call route against the call
// budgets, before its body is read or decoded, so a malformed or oversized body
// costs what a well-formed one does. SpendNoteAppCallClass then adds what the
// op's class costs on top, without counting the call again.
func (ctx *MahresourcesContext) SpendNoteAppRequest(token, clientIP string) *NoteAppError {
	if ok, retry := ctx.noteAppLimiter.Allow(token, clientIP, NoteAppCallRead); !ok {
		return errAppRateLimited(retry)
	}
	return nil
}

// SpendNoteAppCallClass counts the write or query budget of a call whose request
// SpendNoteAppRequest already counted.
func (ctx *MahresourcesContext) SpendNoteAppCallClass(token, clientIP, op string) *NoteAppError {
	if ok, retry := ctx.noteAppLimiter.AllowOp(token, clientIP, noteAppCallClassOf(op)); !ok {
		return errAppRateLimited(retry)
	}
	return nil
}

// NoteAppMode picks which dispatcher a call goes to.
type NoteAppMode string

const (
	// NoteAppModePublished is a visitor on the share server: published code,
	// the sharer's rights, the share token required.
	NoteAppModePublished NoteAppMode = "published"
	// NoteAppModePreview is the owner's live preview of the published code: the
	// caller's rights, enabled grants only, no share required, no delete.
	NoteAppModePreview NoteAppMode = "preview"
	// NoteAppModeDraft is the sample-data dispatcher for unapproved draft code.
	// It never reads or writes entries or any entity.
	NoteAppModeDraft NoteAppMode = "draft"
)

// NoteAppCallInput is one bridge call.
type NoteAppCallInput struct {
	// NoteID and BlockID name the app. The dispatcher re-reads the note's share
	// state itself and verifies the block is an app block of that note.
	NoteID, BlockID uint
	Mode            NoteAppMode
	// ShareToken is the token the request came in on (published mode). It is
	// compared with the note's current token, so an unshared or rotated link is
	// refused with not_found.
	ShareToken string
	Grant      string
	// Op is info, list, create, update, delete or query.
	Op string
	// Args is the call's argument object, decoded with exact keys.
	Args []byte
	// VisitorHash is HashNoteAppVisitorValue of the mah_v cookie, or "" when the
	// visitor has none. VisitorKnown says the cookie was sent and valid before
	// this request (a route that mints one for a first create passes the hash
	// with VisitorKnown false).
	VisitorHash  string
	VisitorKnown bool
	// ClientIP is ctx.ClientIP(r), the rate limiter's address key.
	ClientIP string
	// RateLimited says the caller already spent this request's rate limit
	// (SpendNoteAppCall), so the dispatcher must not count it a second time. The
	// share route does it before the dispatcher reads anything about the app.
	RateLimited bool
}

// NoteAppCallResult is the JSON object the route sends back.
type NoteAppCallResult struct {
	Body map[string]any
}

// ---- The one principal helper ---------------------------------------------

// appActor is whose rights an app call runs with. Its fields are unexported and
// only appPrincipalFor builds one (internal/arch/note_app_actor_test.go fails
// the build on any other composite literal), so a code path cannot run a visitor
// as anything appPrincipalFor did not decide.
type appActor struct {
	// ctx is bound to principal and to the call's request context. Every read
	// and write of an operation goes through it.
	ctx *MahresourcesContext
	// base is the context the actor was built from, for rebinding to a detached
	// request context (cleanup after a cancelled request).
	base      *MahresourcesContext
	r         context.Context
	principal *auth.Principal
	// sharerID is the account the visitor runs as (auth on, published mode).
	// It is nil with auth off, where there are no identities to compare.
	sharerID *uint
	authOn   bool
	// canWrite is false for a read-only principal (a guest sharer).
	canWrite bool
	// unconfined is true when the principal is not confined to a subtree.
	unconfined bool
	preview    bool
}

// appPrincipalFor decides the principal for one call. note is the note's row
// freshly read (its ShareCreatedByUserId is the sharer). It is the only place a
// visitor's or preview's principal is chosen, and never uses ShareReaderFor,
// which keeps today's unchanged context for a share with no sharer: for apps
// that is deliberately refused instead.
//
//	auth off:  the implicit admin (the root admin principal the middleware binds
//	           for every request, or the system principal when there is none),
//	           whatever ShareCreatedByUserId holds.
//	auth on:   the sharer's live account. A share with no recorded sharer, a
//	           deleted or unreadable account and a disabled account are
//	           unavailable. A guest sharer can read but not write.
//	preview:   the caller's own principal (ctx.principal); with auth on and no
//	           principal bound there is nobody to act as, so unavailable.
func (ctx *MahresourcesContext) appPrincipalFor(r context.Context, note *models.Note, preview bool) (appActor, *NoteAppError) {
	authOn := ctx.AuthEnabled()
	var p *auth.Principal
	var sharer *uint
	switch {
	case preview:
		p = ctx.principal
		if p == nil {
			if authOn {
				return appActor{}, errAppUnavailable("preview without a principal")
			}
			p = ctx.noteAppImplicitAdmin()
		}
	case !authOn:
		p = ctx.noteAppImplicitAdmin()
	default:
		if note == nil || note.ShareCreatedByUserId == nil {
			return appActor{}, errAppUnavailable("legacy share with no recorded sharer")
		}
		id := *note.ShareCreatedByUserId
		user, err := ctx.GetUser(id)
		if err != nil || user == nil {
			return appActor{}, errAppUnavailable("sharer account is gone or unreadable")
		}
		if user.Disabled {
			return appActor{}, errAppUnavailable("sharer account is disabled")
		}
		p = auth.FromUser(user)
		sharer = &id
	}
	bound, err := ctx.WithPrincipalContext(r, p)
	if err != nil {
		// The subtree could not be read; the copy denies everything, which is
		// safe but not an answer.
		return appActor{}, errAppUnavailable("sharer's subtree could not be read")
	}
	return appActor{
		ctx: bound, base: ctx, r: r, principal: p, sharerID: sharer, authOn: authOn,
		canWrite: p.CanWrite(), unconfined: !p.IsGroupLimited(), preview: preview,
	}, nil
}

// noteAppImplicitAdmin is the auth-off principal: the root admin when one
// resolves, the system principal otherwise, as the authentication middleware
// does.
func (ctx *MahresourcesContext) noteAppImplicitAdmin() *auth.Principal {
	if p, err := ctx.RootAdminPrincipal(); err == nil && p != nil {
		return p
	}
	return auth.SystemPrincipal()
}

// detached returns the actor rebound to a context that a cancelled request
// cannot cancel, with its own 10 s limit, for cleanup that must outlive the
// visitor's connection (releasing a reservation, deleting an entry a mid-request
// revoke made unwanted).
func (a appActor) detached() (appActor, context.CancelFunc) {
	d, cancel := context.WithTimeout(context.WithoutCancel(a.r), 10*time.Second)
	b := a
	b.r = d
	if bound, err := a.base.WithPrincipalContext(d, a.principal); err == nil {
		b.ctx = bound
	}
	return b, cancel
}

// queryContext is the context a query grant runs on.
//
//   - scopeGroupId: a derived, narrower principal, a guest confined to that
//     group's subtree, so the existing MRQL confinement (the scope CTE and
//     VisibleRootID for every join) applies and the query path cannot write.
//     The group must be inside what the sharer can see. With auth off the
//     derived principal has no user id but is still a scoped guest.
//   - "everything": the sharer's own principal, and only while the sharer is
//     unconfined.
func (a appActor) queryContext(q *AppQueryConfig) (*MahresourcesContext, *NoteAppError) {
	if q.Scope == AppScopeEverything {
		if !a.unconfined {
			return nil, errAppUnavailable("query grant reads everything but the sharer is confined")
		}
		return a.ctx.WithMRQLPrincipal(a.r, a.principal), nil
	}
	visible, err := a.ctx.NoteAppGrantEnv().CanSeeGroup(q.ScopeGroupID)
	if err != nil || !visible {
		return nil, errAppUnavailable("query scope group is gone or outside the sharer's subtree")
	}
	scope := q.ScopeGroupID
	derived := &auth.Principal{Role: models.RoleGuest, ScopeGroupID: &scope}
	if a.principal != nil {
		derived.UserID = a.principal.UserID
	}
	return a.ctx.WithMRQLPrincipal(a.r, derived), nil
}

// ---- Visitor cookie ---------------------------------------------------------

// NoteAppVisitorCookieName is the visitor cookie: 256 random bits, 43 base64url
// characters, HttpOnly, SameSite=Strict, Path=/s/{token}/. Its SHA-256 is the
// only thing stored (app_entries.visitor_hash).
const NoteAppVisitorCookieName = "mah_v"

const noteAppVisitorValueLen = 43

// NewNoteAppVisitorValue mints a visitor cookie value.
func NewNoteAppVisitorValue() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// ValidNoteAppVisitorValue reports whether s has the shape NewNoteAppVisitorValue
// makes: exactly 43 base64url characters decoding to 32 bytes. Anything else in
// the cookie is ignored and a fresh one issued.
func ValidNoteAppVisitorValue(s string) bool {
	if len(s) != noteAppVisitorValueLen {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// HashNoteAppVisitorValue is what is stored for a cookie value.
func HashNoteAppVisitorValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// noteAppSameVisitor compares two stored visitor hashes in constant time. An
// empty hash (a visitor with no cookie, or an entry made without one) never
// matches.
func noteAppSameVisitor(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func noteAppTokenEqual(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// NoteAppLimiter returns the process's share-server limiter for note apps. The
// frame and health routes consult it directly (a frame load costs one call);
// DispatchNoteAppCall consults it itself for calls.
func (ctx *MahresourcesContext) NoteAppLimiter() *NoteAppLimiter { return ctx.noteAppLimiter }

// SetNoteAppLimiter replaces the limiter (tests inject a fake clock).
func (ctx *MahresourcesContext) SetNoteAppLimiter(l *NoteAppLimiter) { ctx.noteAppLimiter = l }

// ---- Call body --------------------------------------------------------------

// DecodeNoteAppCallBody reads a bridge call's envelope, {grant, op, args}, with
// exact keys: nothing is folded, an unknown or repeated key is invalid, and grant
// and op must be strings. args is returned as it was sent (the dispatcher decodes
// it per operation); a missing args is {}.
func DecodeNoteAppCallBody(raw []byte) (grant, op string, args []byte, nerr *NoteAppError) {
	var errs AppGrantErrors
	obj, ok := decodeExactObject(raw, []string{"grant", "op", "args"}, "body", &errs)
	if !ok {
		fe := map[string]string{}
		for _, e := range errs {
			msg := e.Message
			if strings.HasPrefix(msg, "unknown key") {
				msg = "Not a field this call accepts."
			}
			fe[e.Path] = msg
		}
		return "", "", nil, errAppInvalid(fe)
	}
	fe := map[string]string{}
	if v, present := obj["grant"]; present {
		if json.Unmarshal(v, &grant) != nil {
			fe["grant"] = "Must be text."
		}
	}
	if v, present := obj["op"]; present {
		if json.Unmarshal(v, &op) != nil {
			fe["op"] = "Must be text."
		}
	} else {
		fe["op"] = "Required."
	}
	if len(fe) > 0 {
		return "", "", nil, errAppInvalid(fe)
	}
	args = obj["args"]
	return grant, op, args, nil
}

// ---- App health -------------------------------------------------------------

// The fixed lists a health report may name. Anything else is counted as "other",
// so no visitor-typed text reaches the owner through this channel.
var (
	noteAppHealthClasses = []string{"SyntaxError", "TypeError", "ReferenceError", "RangeError", "Error", "other"}
	noteAppHealthRules   = []string{"label", "image-alt", "button-name", "color-contrast", "other"}
	noteAppHealthCodes   = []string{NoteAppNotFound, NoteAppForbidden, NoteAppInvalid, NoteAppRateLimited,
		NoteAppLimitReached, NoteAppUnavailable, NoteAppTooLarge, NoteAppTimeout, "other"}
)

const (
	noteAppHealthMaxItems  = 10
	noteAppHealthMaxCount  = 1000
	noteAppHealthMaxCoord  = 1_000_000
	noteAppHealthWindow    = 24 * time.Hour
	noteAppHealthMaxRecent = 10
)

// NoteAppScriptError is one runtime script error, by fixed class and position.
type NoteAppScriptError struct {
	Class string `json:"class"`
	Line  int    `json:"line"`
	Col   int    `json:"col"`
}

// NoteAppHealthReport is what a visitor's browser reports about an app: fixed
// codes, counts and positions, never text.
type NoteAppHealthReport struct {
	ScriptErrors []NoteAppScriptError
	// A11y maps a runtime accessibility rule id to how many nodes failed it.
	A11y map[string]int
	// Refused maps a refusal code to how many calls were refused with it.
	Refused map[string]int
}

func healthName(list []string, s string) string {
	if containsString(list, s) {
		return s
	}
	return "other"
}

func healthCount(raw json.RawMessage) (int, bool) {
	var f float64
	if json.Unmarshal(raw, &f) != nil || f != math.Trunc(f) || f < 0 || f > noteAppHealthMaxCoord {
		return 0, false
	}
	return int(f), true
}

// DecodeNoteAppHealthReport reads a health report body with exact keys. Values
// outside the fixed lists become "other"; counts and positions must be integers
// in range; lists longer than 10 are refused.
func DecodeNoteAppHealthReport(raw []byte) (*NoteAppHealthReport, *NoteAppError) {
	var errs AppGrantErrors
	obj, ok := decodeExactObject(raw, []string{"scriptErrors", "a11y", "refused"}, "report", &errs)
	if !ok {
		return nil, errAppInvalid(map[string]string{"report": "Not a health report."})
	}
	bad := errAppInvalid(map[string]string{"report": "Not a health report."})
	rep := &NoteAppHealthReport{A11y: map[string]int{}, Refused: map[string]int{}}

	if v, present := obj["scriptErrors"]; present {
		var list []json.RawMessage
		if json.Unmarshal(v, &list) != nil || len(list) > noteAppHealthMaxItems {
			return nil, bad
		}
		for _, item := range list {
			o, ok := decodeExactObject(item, []string{"class", "line", "col"}, "scriptErrors", &errs)
			if !ok {
				return nil, bad
			}
			var class string
			if c, present := o["class"]; present {
				_ = json.Unmarshal(c, &class)
			}
			line, lok := healthCount(o["line"])
			col, cok := healthCount(o["col"])
			if !lok || !cok {
				return nil, bad
			}
			rep.ScriptErrors = append(rep.ScriptErrors, NoteAppScriptError{
				Class: healthName(noteAppHealthClasses, class), Line: line, Col: col})
		}
	}
	if v, present := obj["a11y"]; present {
		var list []json.RawMessage
		if json.Unmarshal(v, &list) != nil || len(list) > noteAppHealthMaxItems {
			return nil, bad
		}
		for _, item := range list {
			o, ok := decodeExactObject(item, []string{"rule", "count"}, "a11y", &errs)
			if !ok {
				return nil, bad
			}
			var rule string
			if r, present := o["rule"]; present {
				_ = json.Unmarshal(r, &rule)
			}
			n, nok := healthCount(o["count"])
			if !nok {
				return nil, bad
			}
			if n > noteAppHealthMaxCount {
				n = noteAppHealthMaxCount
			}
			rep.A11y[healthName(noteAppHealthRules, rule)] += n
		}
	}
	if v, present := obj["refused"]; present {
		o, ok := decodeExactObject(v, nil, "refused", &errs)
		if !ok || len(o) > noteAppHealthMaxItems {
			return nil, bad
		}
		for code, raw := range o {
			n, nok := healthCount(raw)
			if !nok {
				return nil, bad
			}
			if n > noteAppHealthMaxCount {
				n = noteAppHealthMaxCount
			}
			rep.Refused[healthName(noteAppHealthCodes, code)] += n
		}
	}
	return rep, nil
}

type noteAppHealthCounters struct {
	ScriptErrors map[string]int `json:"scriptErrors"`
	A11y         map[string]int `json:"a11y"`
	Refused      map[string]int `json:"refused"`
}

// RecordNoteAppHealth adds a report to the block's counters. It stores nothing
// (and says so) for a block that is paused or has no published code. Counters
// roll over after 24 hours; the last 10 distinct (class, line, col) tuples are
// kept. A visitor can at most inflate a counter.
func (ctx *MahresourcesContext) RecordNoteAppHealth(ref *AppShareRef, rep *NoteAppHealthReport) (stored bool, err error) {
	db := ctx.unscopedDB()
	pub, err := GetNoteAppPublished(db, ref.BlockID)
	if err != nil || pub == nil {
		return false, err
	}
	paused, err := NoteAppPaused(db, ref.BlockID)
	if err != nil || paused {
		return false, err
	}
	now := time.Now()
	err = db.Transaction(func(tx *gorm.DB) error {
		// Make sure the row exists, then lock it (Postgres) before the
		// read-modify-write; SQLite's IMMEDIATE transaction already serializes.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.NoteAppHealth{
			BlockID: ref.BlockID, Counters: []byte(`{}`), RecentErrors: []byte(`[]`), WindowStartedAt: now,
		}).Error; err != nil {
			return err
		}
		var row models.NoteAppHealth
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("block_id = ?", ref.BlockID).First(&row).Error; err != nil {
			return err
		}
		var c noteAppHealthCounters
		var recent []NoteAppScriptError
		if now.Sub(row.WindowStartedAt) <= noteAppHealthWindow {
			_ = json.Unmarshal(row.Counters, &c)
			_ = json.Unmarshal(row.RecentErrors, &recent)
		} else {
			row.WindowStartedAt = now
		}
		if c.ScriptErrors == nil {
			c.ScriptErrors = map[string]int{}
		}
		if c.A11y == nil {
			c.A11y = map[string]int{}
		}
		if c.Refused == nil {
			c.Refused = map[string]int{}
		}
		for _, e := range rep.ScriptErrors {
			c.ScriptErrors[e.Class]++
			dup := false
			for _, r := range recent {
				if r == e {
					dup = true
					break
				}
			}
			if !dup {
				recent = append(recent, e)
				if len(recent) > noteAppHealthMaxRecent {
					recent = recent[len(recent)-noteAppHealthMaxRecent:]
				}
			}
		}
		for k, n := range rep.A11y {
			c.A11y[k] += n
		}
		for k, n := range rep.Refused {
			c.Refused[k] += n
		}
		counters, _ := json.Marshal(c)
		recentJSON, _ := json.Marshal(recent)
		return tx.Model(&models.NoteAppHealth{}).Where("block_id = ?", ref.BlockID).Updates(map[string]any{
			"counters": types.JSON(counters), "recent_errors": types.JSON(recentJSON),
			"window_started_at": row.WindowStartedAt, "updated_at": now,
		}).Error
	})
	return err == nil, err
}
