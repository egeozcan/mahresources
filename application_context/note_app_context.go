package application_context

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"mahresources/auth"
	"mahresources/models"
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
