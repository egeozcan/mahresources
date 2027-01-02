package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/database_scopes"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Group-subtree data scoping.
//
// When a request runs as a group-limited principal (a "user" with a scope group,
// or a "guest"), every ORM query/mutation it performs must be confined to that
// group's subtree. The mechanism is a per-request *gorm.DB whose Statement
// context carries a *scopeFilter, plus GORM callbacks that consult it:
//
//   - the singleton context's db carries no scopeFilter → unrestricted (system).
//   - WithRequest/WithPrincipal derive a db.WithContext(...) carrying a filter →
//     queries/updates/deletes get an owner-subtree WHERE clause, and inserts of
//     out-of-subtree rows are rejected.
//
// Fail-closed: a principal that must be scoped but whose subtree could not be
// resolved gets an empty allow-list, which matches no rows and rejects all writes.
//
// Raw SQL (search, MRQL, recursive group-tree CTEs) bypasses GORM callbacks and
// is scoped explicitly at its call sites.

// scopeFilter holds the set of group IDs a scoped principal may touch.
type scopeFilter struct {
	// allowed is the immutable, flattened subtree of group IDs. An empty
	// slice means "deny all" (fail-closed) rather than "allow all".
	allowed []uint
	// err is why the subtree could not be read, when it could not. allowed is
	// then empty, and every scoped statement fails with err instead of
	// answering an empty result as if the principal could see nothing.
	err error
	// reach is set on the filter of an assistant chat (assistant_access.go). It
	// reads what allowed gives and, per table, the single rows listed here, and
	// nothing may be written through it. A group listed here shows itself and not
	// what it owns; readers that only know allowed therefore show less, never more.
	reach *reachRows

	membershipOnce  sync.Once
	membership      map[uint]struct{}
	allowedJSONOnce sync.Once
	allowedJSON     string
}

func (sf *scopeFilter) containsGroup(id uint) bool {
	sf.membershipOnce.Do(func() {
		sf.membership = make(map[uint]struct{}, len(sf.allowed))
		for _, id := range sf.allowed {
			sf.membership[id] = struct{}{}
		}
	})
	_, ok := sf.membership[id]
	return ok
}

// reachRows are the single rows a reach adds to the trees, by table name.
type reachRows struct {
	rows     map[string][]uint
	rowsJSON map[string]string

	groupsOnce sync.Once
	groups     map[uint]struct{}
}

// seesGroup reports whether the group itself may be shown. Unlike containsGroup
// it says nothing about what the group owns.
func (sf *scopeFilter) seesGroup(id uint) bool {
	if sf.containsGroup(id) {
		return true
	}
	if sf.reach == nil {
		return false
	}
	sf.reach.groupsOnce.Do(func() {
		sf.reach.groups = make(map[uint]struct{}, len(sf.reach.rows["groups"]))
		for _, id := range sf.reach.rows["groups"] {
			sf.reach.groups[id] = struct{}{}
		}
	})
	_, ok := sf.reach.groups[id]
	return ok
}

func (ctx *MahresourcesContext) groupScopeFilter() *scopeFilter {
	if ctx.db == nil || ctx.db.Statement == nil {
		return nil
	}
	return scopeFromContext(ctx.db.Statement.Context)
}

type scopeCtxKey struct{}

// scopeFromContext returns the active scope filter, or nil when unrestricted.
func scopeFromContext(ctx context.Context) *scopeFilter {
	if ctx == nil {
		return nil
	}
	sf, _ := ctx.Value(scopeCtxKey{}).(*scopeFilter)
	return sf
}

// actingUserCtxKey carries the acting user's id on a request-scoped db context,
// so the create-stamp callback can attribute rows to the request principal.
type actingUserCtxKey struct{}

// actingUserFromContext returns the acting user id set on a db context, or
// (0, false) when none is present (singleton/background creates, which fall back
// to the no-auth default actor).
func actingUserFromContext(ctx context.Context) (uint, bool) {
	if ctx == nil {
		return 0, false
	}
	id, ok := ctx.Value(actingUserCtxKey{}).(uint)
	return id, ok
}

// scopeColumn maps a table name to the column used for subtree containment.
// Groups are matched on their own id; owner-bearing entities on owner_id. Tables
// not listed here are global (tags, categories, ...) and are never scoped.
func scopeColumn(table string) (string, bool) {
	switch table {
	case "groups":
		return "id", true
	case "resources", "notes":
		return "owner_id", true
	default:
		return "", false
	}
}

// Principal returns the identity bound to this context, or a system (super-user)
// principal when none is set (singleton/background callers).
func (ctx *MahresourcesContext) Principal() *auth.Principal {
	if ctx.principal == nil {
		return auth.SystemPrincipal()
	}
	return ctx.principal
}

// principalForcedScope reports the scope that must be forced onto raw-SQL
// subsystems (MRQL, search) that bypass the GORM callbacks. forced is true when
// the principal is a group-limited user/guest with a resolvable subtree; deny is
// true when the principal must be scoped but has no scope group, or its scope
// group id is 0 (fail-closed).
// Admins, the system principal, and unscoped users return (0, false, false).
func (ctx *MahresourcesContext) principalForcedScope() (scopeID uint, forced bool, deny bool) {
	p := ctx.principal
	if p == nil || p.IsAdmin() {
		return 0, false, false
	}
	if p.IsScoped() {
		if *p.ScopeGroupID == 0 {
			// A zero scope is deny-all. applyPrincipalScope never resolves a
			// subtree from it (a restored database can hold a group with id 0),
			// and MRQL reads a zero scope as "not confined", so it is denied here
			// rather than forced.
			return 0, false, true
		}
		return *p.ScopeGroupID, true, false
	}
	if p.RequiresScope() {
		return 0, false, true
	}
	return 0, false, false
}

// listVisibility is the subtree the list-filter builders in database_scopes may
// read through for this principal, mirroring mrqlTranslateOptions: the scope
// root for a group-limited principal, deny-all for one that must be scoped but
// has no scope group, and unconfined otherwise. The scope callback confines the
// rows a list returns; this confines the rows its filter subqueries read.
func (ctx *MahresourcesContext) listVisibility() database_scopes.Visibility {
	scopeID, forced, deny := ctx.principalForcedScope()
	switch {
	case forced:
		return database_scopes.Visibility{Confined: true, RootID: scopeID}
	case deny:
		return database_scopes.Visibility{Confined: true}
	}
	return database_scopes.Visibility{}
}

// WithPrincipal returns a shallow copy of the context bound to the given
// principal, with its db (and read-only db context) pre-scoped to the
// principal's group subtree. Admins/super-users and unscoped users are returned
// unrestricted.
func (ctx *MahresourcesContext) WithPrincipal(p *auth.Principal) *MahresourcesContext {
	cp := *ctx
	cp.principal = p
	_ = applyPrincipalScope(&cp, ctx, p, context.Background())
	return &cp
}

// WithRequestPrincipal is WithPrincipal for one HTTP request. A list filtered by
// an MRQL expression then stops when the request ends; other work does not.
func (ctx *MahresourcesContext) WithRequestPrincipal(r *http.Request) *MahresourcesContext {
	cp := ctx.WithPrincipal(auth.PrincipalFromContext(r.Context()))
	cp.listRequest = newMRQLListRequest(r.Context())
	return cp
}

// withPrincipalWithin is WithPrincipal for a caller that bounds its reads by
// parent and has to know when the principal's subtree could not be read. Every
// handle the copy queries through carries parent's deadline beneath the actor
// and the scope, so the bound reaches each scoped read without replacing the
// context that carries the scope. A subtree that could not be read still leaves
// the copy denying everything, as WithPrincipal's does; the error says the
// denial is not an answer.
func (ctx *MahresourcesContext) withPrincipalWithin(parent context.Context, p *auth.Principal) (*MahresourcesContext, error) {
	cp := *ctx
	cp.principal = p
	err := applyPrincipalScope(&cp, ctx, p, parent)
	return &cp, err
}

// WithPrincipalContext is WithPrincipal for a caller that has to bound the
// binding by parent (cancellation, a deadline). The error reports a subtree
// that could not be read; the returned copy then denies everything, so it is
// safe to use but not an answer.
func (ctx *MahresourcesContext) WithPrincipalContext(parent context.Context, p *auth.Principal) (*MahresourcesContext, error) {
	return ctx.withPrincipalWithin(parent, p)
}

// WithMRQLPrincipal binds request cancellation and actor identity without
// flattening a scoped principal's entire group subtree into a Go allow-list.
// MRQL enforces the same principal scope directly in SQL through its recursive
// scope CTE, so materializing the generic ORM scope here would duplicate work.
// Use this only for MRQL-only route handlers.
func (ctx *MahresourcesContext) WithMRQLPrincipal(parent context.Context, p *auth.Principal) *MahresourcesContext {
	cp := *ctx
	cp.principal = p
	if parent == nil {
		parent = context.Background()
	}
	if p != nil && p.UserID != 0 {
		parent = context.WithValue(parent, actingUserCtxKey{}, p.UserID)
	}
	cp.db = ctx.db.WithContext(parent)
	return &cp
}

// WithListVisibilityPrincipal binds the principal, its actor identity and
// parent's cancellation like WithMRQLPrincipal, without materialising the
// subtree allow-list. It is for readers that query no scoped table through the
// ORM and confine their counts through listVisibility, which needs only the
// scope root: the tag list and tag suggestions. A reader that loads groups,
// resources or notes through the ORM must use WithPrincipal instead, or those
// rows go unfiltered.
func (ctx *MahresourcesContext) WithListVisibilityPrincipal(parent context.Context, p *auth.Principal) *MahresourcesContext {
	return ctx.WithMRQLPrincipal(parent, p)
}

// applyPrincipalScope mutates dst.db so that ORM operations carry the request
// actor (for CreatedByUserId stamping) and, when p is a group-limited principal,
// are also confined to p's subtree. base is the unscoped source context used to
// resolve the subtree.
//
// The actor context is attached for ALL principals (not just scoped ones): under
// auth-on the common actors (admin/editor/unscoped user) would otherwise execute
// on the singleton db and stamp NULL. The scope filter is added only for
// group-limited principals (preserving fail-closed empty-allowlist semantics).
// The parent controls cancellation: background callers use Background, while
// request-bound callers retain the current request deadline and cancellation.
// It answers the error of a subtree lookup that failed, after failing closed.
func applyPrincipalScope(dst *MahresourcesContext, base *MahresourcesContext, p *auth.Principal, parent context.Context) error {
	// A handle bound to a chat's reach stays bound to it, whoever it is handed to.
	if sf := base.groupScopeFilter(); sf != nil && sf.reach != nil {
		dst.principal = base.principal
		dst.db = base.db.WithContext(context.WithValue(parent, scopeCtxKey{}, sf))
		return sf.err
	}
	// resolveActingUserID: just p.UserID (0 when p == nil). No root lookup here —
	// under no-auth the principal already carries the root id (Phase 7), so this
	// stays an allocation-free, DB-free read on the hot create path.
	var actorID uint
	if p != nil {
		actorID = p.UserID
	}

	// Determine whether a group-subtree filter is required.
	mustScope := p != nil && !p.IsAdmin() && (p.IsScoped() || p.RequiresScope())

	ctx := parent
	if actorID != 0 {
		ctx = context.WithValue(ctx, actingUserCtxKey{}, actorID)
	}
	var lookupErr error
	if mustScope {
		var allowed []uint
		// A zero scope names no group the principal may hold: never resolve a
		// subtree from it, even when a restored database has a row with id 0.
		// allowed stays empty, which is deny-all.
		if p.IsScoped() && *p.ScopeGroupID != 0 {
			lookup := *base
			lookup.db = base.db.WithContext(parent)
			if ids, err := lookup.collectSubtreeGroupIDs(*p.ScopeGroupID); err == nil {
				allowed = ids
			} else {
				lookupErr = scopeUnavailable(err)
			}
			// On error, allowed stays empty → deny-all (fail closed). A role that
			// must be scoped but has no resolved subtree also lands here empty.
		}
		ctx = context.WithValue(ctx, scopeCtxKey{}, &scopeFilter{allowed: allowed, err: lookupErr})
	}
	dst.db = base.db.WithContext(ctx)
	return lookupErr
}

// unscopedDB returns this context's handle without its subtree filter: the same
// connection or transaction, the same deadline, the same acting user. It is for
// storage questions whose answer has to count every row whoever is asking, never
// for reading or writing an entity on the caller's behalf.
func (ctx *MahresourcesContext) unscopedDB() *gorm.DB {
	if ctx.db == nil || ctx.db.Statement == nil || scopeFromContext(ctx.db.Statement.Context) == nil {
		return ctx.db
	}
	return ctx.db.WithContext(context.WithValue(ctx.db.Statement.Context, scopeCtxKey{}, (*scopeFilter)(nil)))
}

// rescopeTx re-derives a group-limited principal's allow-list from the current
// tree, on the transaction tx itself, and returns tx bound to it.
//
// The allow-list applyPrincipalScope binds is a snapshot from when the request
// context was built, which can be long before the write runs (the scope is bound
// before the request body is read). For most writes that is the accepted read
// TOCTOU. A write that changes containment (a re-parent, a re-own, a group or
// resource merge) or deletes a group, resource or note is different: it is
// durable and decides future visibility or destroys what an admin placed, so a
// stale "this group is mine" could undo an admin's move of that group out of
// the subtree. Such writes call this on their transaction before they read
// their targets, after their tree lock where they take one (most take none),
// so every scoped statement that follows answers against current membership.
// internal/arch/containment_rescope_test.go pins the list of those writers.
//
// The scope root is an input to that snapshot too: the principal was built from
// the account when the request started, so an admin narrowing the account's
// scope group (or disabling it, or changing its role) mid-request would leave
// the fresh subtree rooted at the old group. The account is re-read on tx first,
// and the write is refused unless its role, scope group and enabled state are
// still the ones the principal was built from (see accountStillBound). That
// holds for every account, unscoped ones included: an admin confining an
// account that was unscoped when the request was bound is the largest
// narrowing there is, and the stale binding carries no filter at all. Callers
// therefore call this for every principal, not only a group-limited one.
//
// The lookup runs on tx, never on the outer handle: inside a transaction a
// second connection waits on the transaction's own SQLite writer lock. It fails
// closed by returning the error, marked scopeUnavailable. Once the account
// checks out, admins, unscoped users, the system principal and a handle with
// no filter get tx back unchanged.
func (ctx *MahresourcesContext) rescopeTx(tx *gorm.DB) (*gorm.DB, error) {
	if tx == nil || tx.Statement == nil {
		return tx, nil
	}
	if err := ctx.accountStillBound(tx); err != nil {
		return nil, err
	}
	if scopeFromContext(tx.Statement.Context) == nil {
		return tx, nil
	}
	scopeID, forced, deny := ctx.principalForcedScope()
	var allowed []uint
	switch {
	case deny:
		// allowed stays empty: deny-all.
	case forced:
		lookup := *ctx
		lookup.db = tx
		ids, err := lookup.collectSubtreeGroupIDs(scopeID)
		if err != nil {
			// Marked as request-time resolution marks it, so the HTTP layer
			// answers the generic 500 and keeps the cause out of a redirect.
			return nil, scopeUnavailable(err)
		}
		allowed = ids
	default:
		return tx, nil
	}
	return tx.WithContext(context.WithValue(tx.Statement.Context, scopeCtxKey{}, &scopeFilter{allowed: allowed})), nil
}

// ErrAccountChanged refuses a write whose account no longer holds the role,
// scope group or enabled state its request was bound with (or no longer
// exists). It wraps gorm.ErrRecordNotFound: the subtree the write was judged
// against is gone, which is the answer deny-all would give. The HTTP layer
// answers it 403.
var ErrAccountChanged = fmt.Errorf("the account changed during this request: %w", gorm.ErrRecordNotFound)

// accountStillBound re-reads the principal's account on tx and refuses unless
// it still exists, is enabled, and has the role and scope group the principal
// was built from (no scope group on both sides counts as the same). A principal
// with no account (UserID 0) has nothing to re-read, and neither has the
// no-auth root principal (SuperUser): with authentication off there is no
// account an admin could narrow.
//
// The read takes no row lock. On SQLite it needs none: tx holds the writer lock
// from BEGIN, so an account change either committed before it or waits for it.
// On Postgres a READ COMMITTED read sees every committed change, which closes
// the window a parked request body opens; what remains is a user update still
// in flight at that instant. A FOR SHARE here would invert the
// groups-before-users lock order UpdateUser follows (it locks the newly
// assigned scope group, then the user row), and the re-parent's foreign-key
// check on that same group would deadlock against it.
func (ctx *MahresourcesContext) accountStillBound(tx *gorm.DB) error {
	p := ctx.principal
	if p == nil || p.UserID == 0 || p.SuperUser {
		return nil
	}
	return accountMatches(tx, p.UserID, p.Role, p.ScopeGroupID)
}

// accountMatches re-reads account userID on db and refuses with
// ErrAccountChanged unless it still exists, is enabled, and has role and scope
// (no scope group on both sides counts as the same).
func accountMatches(db *gorm.DB, userID uint, role models.Role, scope *uint) error {
	var rows []struct {
		Role         models.Role
		ScopeGroupId *uint
		Disabled     bool
	}
	if err := db.Raw("SELECT role, scope_group_id, disabled FROM users WHERE id = ?", userID).Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) != 1 {
		return ErrAccountChanged
	}
	stored := rows[0]
	// Compare the scope the account carries as a principal (auth.FromUser keeps
	// one only for roles that can be group-limited), so an admin or editor row
	// with a stray scope group is not refused as changed.
	if !stored.Role.AllowsScopeGroup() {
		stored.ScopeGroupId = nil
	}
	sameScope := (stored.ScopeGroupId == nil) == (scope == nil) &&
		(stored.ScopeGroupId == nil || *stored.ScopeGroupId == *scope)
	if stored.Disabled || stored.Role != role || !sameScope {
		return ErrAccountChanged
	}
	return nil
}

// subtreeScopeIDs resolves the set of group IDs a scoped principal may touch.
// It exists for raw-SQL paths that bypass the GORM scope callbacks (e.g. the
// multi-table meta-key query whose FROM clause the callback can't match):
//
//   - scoped=false           → unrestricted (admin / system / unscoped user);
//     the caller adds no filter.
//   - scoped=true, deny=false → ids holds the resolvable subtree; the caller
//     must constrain its query to these IDs.
//   - scoped=true, deny=true  → the principal must be scoped but the subtree
//     could not be resolved; the caller must match no rows (fail-closed).
func (ctx *MahresourcesContext) subtreeScopeIDs() (ids []uint, scoped bool, deny bool) {
	ids, scoped, deny, _ = ctx.subtreeScopeIDsChecked()
	return ids, scoped, deny
}

// subtreeScopeIDsChecked is subtreeScopeIDs for readers that must tell a
// subtree that could not be read (deny with err, which they return) from a
// principal that sees nothing (deny with nil, an empty answer).
func (ctx *MahresourcesContext) subtreeScopeIDsChecked() (ids []uint, scoped bool, deny bool, err error) {
	scopeID, forced, mustDeny := ctx.principalForcedScope()
	if mustDeny {
		return nil, true, true, nil
	}
	if !forced {
		return nil, false, false, nil
	}
	resolved, err := ctx.collectSubtreeGroupIDs(scopeID)
	if err != nil {
		return nil, true, true, scopeUnavailable(err) // fail-closed
	}
	if len(resolved) == 0 {
		return nil, true, true, nil
	}
	return resolved, true, false, nil
}

// scopeUnavailableError is a group-limited principal's subtree that could not
// be read. Reads fail with it rather than answer empty; the HTTP layer answers
// it with a generic 500 instead of the status a handler picked for its own
// errors (often 404), and logs the cause.
type scopeUnavailableError struct{ cause error }

func scopeUnavailable(err error) error { return &scopeUnavailableError{cause: err} }

func (e *scopeUnavailableError) Error() string {
	return "group access could not be resolved: " + e.cause.Error()
}
func (e *scopeUnavailableError) Unwrap() error { return e.cause }

// ScopeUnavailable marks the error for http_utils.HandleError.
func (e *scopeUnavailableError) ScopeUnavailable() bool { return true }

// isScopedPrincipal reports whether the current principal is group-limited, so
// callers can gate by-ID raw-SQL paths (group tree, blocks, versions, exports)
// that bypass the GORM scope callbacks.
func (ctx *MahresourcesContext) isScopedPrincipal() bool {
	_, forced, deny := ctx.principalForcedScope()
	return forced || deny
}

// entityVisible reports whether an entity of the given model with the given id is
// visible under the current scope. Because it queries through ctx.db, the scope
// callbacks apply, so for a scoped principal it is true only when the entity is
// inside the subtree. Intended to gate access when isScopedPrincipal() is true.
func (ctx *MahresourcesContext) entityVisible(model any, id uint) bool {
	visible, _ := ctx.entityVisibleChecked(model, id)
	return visible
}

// entityVisibleChecked is entityVisible that also reports a read that failed,
// which answers not visible with the read's error.
func (ctx *MahresourcesContext) entityVisibleChecked(model any, id uint) (bool, error) {
	if id == 0 {
		return false, nil
	}
	var count int64
	if err := ctx.db.Model(model).Where("id = ?", id).Limit(1).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// GroupVisible reports whether the group is visible under the current scope.
func (ctx *MahresourcesContext) GroupVisible(id uint) bool {
	return !ctx.isScopedPrincipal() || ctx.entityVisible(&models.Group{}, id)
}

// visibleGroupIDs filters ids down to the subset visible under the current
// scope. Intended for raw-SQL and join-table paths that bypass the GORM scope
// callbacks and therefore hand back group IDs the principal may not see (e.g.
// the export BFS reading group_relations, a table scopeColumn() does not map).
//
// It reuses the allow-list applyPrincipalScope already materialized onto the db
// context, so it issues no query at all and runs on the *same snapshot* the
// GORM scope callbacks enforce — planning and payload loading cannot disagree
// about the tree even if the hierarchy changes mid-export.
//
// Deliberately neither a `WHERE id IN (?)` query nor a subtreeScopeIDs() call:
//
//   - A query would bind the relation fan-out beside the scope callback's
//     allow-list, so a large fan-out could trip SQLite's
//     SQLITE_MAX_VARIABLE_NUMBER or Postgres's 65535-parameter ceiling and
//     abort a valid export.
//   - subtreeScopeIDs() re-runs the recursive group-tree CTE on every call, and
//     callers invoke this once per BFS level with a caller-controlled,
//     uncapped RelatedDepth — turning a long relation chain into
//     O(depth × subtree-size) work reachable from the estimate endpoint.
//
// Deployments here reach millions of resources, so both are live ceilings.
//
// For an unscoped principal every id is visible and no work is done at all.
func (ctx *MahresourcesContext) visibleGroupIDs(ids []uint) map[uint]bool {
	visible := make(map[uint]bool, len(ids))
	if len(ids) == 0 {
		return visible
	}

	sf := ctx.groupScopeFilter()
	if sf == nil {
		// No filter on the db context. For admins and unscoped users that means
		// unrestricted. For a principal that IS scoped, it means the filter never
		// got installed — fail closed rather than silently granting everything.
		if ctx.isScopedPrincipal() {
			return visible
		}
		for _, id := range ids {
			visible[id] = true
		}
		return visible
	}

	// An empty allow-list is deny-all, matching scopeReadCallback's fail-closed
	// branch rather than being read as "no restriction".
	for _, id := range ids {
		if sf.containsGroup(id) {
			visible[id] = true
		}
	}
	return visible
}

// NoteVisible reports whether the note is visible under the current scope.
func (ctx *MahresourcesContext) NoteVisible(id uint) bool {
	return !ctx.isScopedPrincipal() || ctx.entityVisible(&models.Note{}, id)
}

// ResourceVisible reports whether the resource is visible under the current scope.
func (ctx *MahresourcesContext) ResourceVisible(id uint) bool {
	return !ctx.isScopedPrincipal() || ctx.entityVisible(&models.Resource{}, id)
}

// FilePathInScope reports whether a storage-relative path on a storage mount
// belongs to a resource visible under the current (scoped) context. storage is
// the mount's StorageLocation key, "" for the main /files storage. Because it
// queries through ctx.db, the scope callbacks apply: a match exists only when
// the resource is inside the principal's subtree. Used to guard the raw file
// server.
//
// The mount is part of the match because the same relative path can name a
// different file on each mount: matching the path alone let a visible
// resource's path open another mount's file of another owner.
func (ctx *MahresourcesContext) FilePathInScope(storage, relPath string) bool {
	relPath = strings.TrimPrefix(relPath, "/")
	if relPath == "" {
		return false
	}
	variants := []string{relPath, strings.ReplaceAll(relPath, "/", "\\")}
	query := ctx.db.Model(&models.Resource{}).Where("location IN ?", variants)
	if storage == "" {
		query = query.Where("(storage_location IS NULL OR storage_location = '')")
	} else {
		query = query.Where("storage_location = ?", storage)
	}
	var count int64
	if err := query.Limit(1).Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

// registerScopeCallbacks installs the GORM callbacks that enforce subtree
// scoping and stamp CreatedByUserId. Called once (on ctx.db) after the
// MahresourcesContext — including its rootAdmin cache — is fully initialized, so
// the stamp callback's closure over ctx can safely call defaultActorID().
// Queries on a db whose context carries no scopeFilter/actor are unaffected.
func registerScopeCallbacks(ctx *MahresourcesContext) {
	db := ctx.db
	q := db.Callback().Query()
	_ = q.Before("gorm:query").Register("mahresources:scope_query", scopeReadCallback)
	// After the preloads, so every association the statement loaded is covered.
	_ = q.After("gorm:preload").Register("mahresources:scope_group_projection", scopeGroupProjectionCallback)

	u := db.Callback().Update()
	_ = u.Before("gorm:update").Register("mahresources:scope_update", scopeReadCallback)
	_ = u.Before("gorm:update").Register("mahresources:reach_update", refuseReachWrite)

	d := db.Callback().Delete()
	_ = d.Before("gorm:delete").Register("mahresources:scope_delete", scopeReadCallback)
	_ = d.Before("gorm:delete").Register("mahresources:reach_delete", refuseReachWrite)
	_ = d.Before("gorm:delete").Register("mahresources:global_cascade_delete", globalCascadeDeleteCallback)

	c := db.Callback().Create()
	_ = c.Before("gorm:create").Register("mahresources:scope_create", scopeCreateCallback)
	_ = c.Before("gorm:create").Register("mahresources:reach_create", refuseReachWrite)
	_ = c.Before("gorm:create").Register("mahresources:stamp_created_by", ctx.stampCreatedByCallback)

	_ = db.Callback().Raw().Before("gorm:raw").Register("mahresources:reach_exec", refuseReachExec)
}

// stampCreatedByCallback sets CreatedByUserId on every row of a create with the
// acting user. The actor is (1) the id carried on the statement context
// (request-scoped creates), else (2) the no-auth default actor (root when auth
// is disabled, 0 otherwise). It is a no-op when the resolved actor is 0, the
// statement has no schema, or the model has no CreatedByUserId field. The stamp
// is unconditional (overwrite): the actor is authoritative and non-spoofable, so
// even a future DTO leak could not spoof the creator.
func (ctx *MahresourcesContext) stampCreatedByCallback(db *gorm.DB) {
	// Never stamp a row the scope-create callback already rejected.
	if db.Error != nil || db.Statement == nil || db.Statement.Schema == nil {
		return
	}
	actorID, ok := actingUserFromContext(db.Statement.Context)
	if !ok || actorID == 0 {
		actorID = ctx.defaultActorID()
	}
	if actorID == 0 {
		return
	}
	field := db.Statement.Schema.LookUpField("CreatedByUserId")
	if field == nil {
		return
	}
	// Iterate the reflect value (struct + slice/array) and set every row — a
	// single field.Set on Statement.ReflectValue would stamp only row 0 for a
	// batch. field.Set allocates the *uint and coerces the uint (mirrors GORM's
	// own field-setting in callbacks/create.go).
	rv := reflect.Indirect(db.Statement.ReflectValue)
	switch rv.Kind() {
	case reflect.Struct:
		_ = field.Set(db.Statement.Context, rv, actorID)
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			erv := reflect.Indirect(rv.Index(i))
			if !erv.IsValid() {
				continue
			}
			_ = field.Set(db.Statement.Context, erv, actorID)
		}
	}
}

// scopeReadCallback adds an owner-subtree WHERE clause to query/update/delete
// statements when a scope filter is active and the target table is scopeable.
func scopeReadCallback(db *gorm.DB) {
	sf := scopeFromContext(db.Statement.Context)
	if sf == nil {
		return
	}
	table := statementTable(db)
	col, ok := scopeColumn(table)
	if !ok {
		return
	}
	if sf.err != nil {
		_ = db.AddError(sf.err) // the subtree could not be read: fail, not empty
		return
	}
	if sf.reach != nil {
		cond, args := sf.reachCondition(db, table, col)
		db.Where(cond, args...)
		return
	}
	if len(sf.allowed) == 0 {
		db.Where("1 = 0") // fail-closed: match nothing
		return
	}
	db.Where(scopeSetExpr{col: fmt.Sprintf("%s.%s", db.Statement.Quote(table), col), sf: sf})
}

// scopeTrailingBinds is the room a scope condition leaves for parameters bound
// after it in the same statement: later WHERE terms, ORDER BY and LIMIT/OFFSET.
const scopeTrailingBinds = 1000

// scopeSetExpr is the scope callback's condition. It chooses inline or JSON
// when the statement is built, not when the callback runs, because only then
// is the statement's parameter count known: GORM builds a scoped subquery into
// the parent statement's parameter list, so each scope condition, the
// subqueries' and the outer one's, sees every parameter bound before it. It
// inlines within the inline budget only while that count, the set and
// scopeTrailingBinds fit the engine's ceiling, so a statement with any number
// of scoped subqueries stays under it: the first uses inline the set, later
// ones bind it as one JSON parameter.
type scopeSetExpr struct {
	col string
	sf  *scopeFilter
}

func (e scopeSetExpr) Build(b clause.Builder) {
	bound := 0
	var db *gorm.DB
	if stmt, ok := b.(*gorm.Statement); ok {
		bound = len(stmt.Vars)
		db = stmt.DB
	}
	var sql string
	var arg any
	if db != nil && len(e.sf.allowed) <= maxInlinedScopeIDs(db, 1) &&
		bound+len(e.sf.allowed)+scopeTrailingBinds <= scopeBindCeiling(db) {
		sql, arg = e.col+" IN ?", e.sf.allowed
	} else if db != nil {
		sql, arg = e.col+" IN ("+scopeIDsSubquery(db)+")", e.sf.relationScopeJSON()
	} else {
		sql, arg = e.col+" IN ?", e.sf.allowed
	}
	clause.Expr{SQL: sql, Vars: []any{arg}}.Build(b)
}

// scopeAllowListBinds is the most parameters the scope callback's condition
// binds for sf in one statement on db's engine: the set's length while it fits
// the inline budget, and one JSON parameter past it (scopeSetExpr may also
// choose JSON within the budget, which binds fewer). Bind budgets that make
// room for the allow-list subtract this, not the set's length.
func scopeAllowListBinds(db *gorm.DB, sf *scopeFilter) int {
	if sf == nil {
		return 0
	}
	if len(sf.allowed) <= maxInlinedScopeIDs(db, 1) {
		return len(sf.allowed)
	}
	return 1
}

// scopeBindCeiling is the most parameters one statement may bind on db's engine.
func scopeBindCeiling(db *gorm.DB) int {
	if db.Dialector.Name() == "postgres" {
		return 65535
	}
	return 32766
}

// Inline id budgets: how many ids one statement may bind as one parameter each,
// across every use of the set in that statement. They are a quarter of SQLite's
// 32766 and Postgres's 65535 parameter ceilings, so a raw statement that binds
// the set a few times (uses) still fits; the scope callback's own condition
// also checks the statement's running parameter count (scopeSetExpr). Up to the
// budget the set stays inline, so the engines keep the plans they choose for an
// id list they can count (a JSON list hides its size from SQLite's planner,
// which then drives a broad page through the owner index and sorts every
// visible row). Past it the set is bound as a single JSON array parameter, so a
// subtree of any size costs one bind instead of failing (#112).
const (
	sqliteInlineIDBudget   = 8000
	postgresInlineIDBudget = 16000
)

// maxInlinedScopeIDs is how many ids a statement that binds the set uses times
// may bind inline on db's engine.
func maxInlinedScopeIDs(db *gorm.DB, uses int) int {
	if uses < 1 {
		uses = 1
	}
	budget := sqliteInlineIDBudget
	if db.Dialector.Name() == "postgres" {
		budget = postgresInlineIDBudget
	}
	return budget / uses
}

// idSetCondition returns "col IN ..." confining col to ids, and the single
// argument it binds. uses is how many times the statement binds the same set
// (each call's result counts once): the inline/JSON choice divides the budget
// by it. An empty ids matches nothing; callers that mean deny-all usually say
// "1 = 0" before reaching here.
func idSetCondition(db *gorm.DB, col string, ids []uint, uses int) (string, any) {
	if len(ids) <= maxInlinedScopeIDs(db, uses) {
		return col + " IN ?", ids
	}
	encoded, _ := json.Marshal(ids) // []uint always encodes
	return col + " IN (" + scopeIDsSubquery(db) + ")", string(encoded)
}

// idSetConditionCounted is idSetCondition for a statement whose parameters the
// caller counts: uses copies of the set and at most otherBinds others, with no
// scoped subquery (a raw statement, or one on a table the scope callback does
// not confine). It inlines while they all fit the engine's parameter ceiling,
// as the base commit did for every subtree it could serve, so those keep their
// plans; past the ceiling it binds one JSON parameter where the base failed.
func idSetConditionCounted(db *gorm.DB, col string, ids []uint, uses, otherBinds int) (string, any) {
	if uses < 1 {
		uses = 1
	}
	if len(ids)*uses+otherBinds <= scopeBindCeiling(db) {
		return col + " IN ?", ids
	}
	encoded, _ := json.Marshal(ids) // []uint always encodes
	return col + " IN (" + scopeIDsSubquery(db) + ")", string(encoded)
}

// condition is idSetCondition over the allow-list snapshot, reusing its JSON
// encoding across the statements of one request. uses is as for idSetCondition.
func (sf *scopeFilter) condition(db *gorm.DB, col string, uses int) (string, any) {
	if len(sf.allowed) <= maxInlinedScopeIDs(db, uses) {
		return col + " IN ?", sf.allowed
	}
	return col + " IN (" + scopeIDsSubquery(db) + ")", sf.relationScopeJSON()
}

// scopeCreateCallback rejects inserts whose owner falls outside the scoped
// subtree, so a group-limited principal cannot create rows elsewhere.
func scopeCreateCallback(db *gorm.DB) {
	sf := scopeFromContext(db.Statement.Context)
	if sf == nil {
		return
	}
	table := statementTable(db)
	col, ok := scopeColumn(table)
	if !ok {
		return
	}
	if sf.err != nil {
		_ = db.AddError(sf.err)
		return
	}

	allowed := make(map[uint]struct{}, len(sf.allowed))
	for _, id := range sf.allowed {
		allowed[id] = struct{}{}
	}

	// The rules below are keyed on the table's scope *column*, not on a table
	// name, because the column is what containment actually means here. A table
	// added to scopeColumn then picks up the rule for its column instead of
	// silently inheriting one written for a different column — which is exactly
	// how the reference case below came to be answered for "id" and left broken
	// for "owner_id".
	check := func(owner *uint, selfID uint) bool {
		// A row that already carries an id is not being placed, it is being
		// referenced — GORM passes a bare {ID: n} stub when an association append
		// saves the other side. Judge such a row by where it actually lives, not
		// by the stub's absent OwnerId; judging it by the stub refused every such
		// append with ErrInvalidData, which took the whole upload path (groups and
		// notes attached to a resource, resources attached to a note) out for a
		// group-limited principal.
		//
		// Identity wins over any OwnerId the caller did pass, because the insert
		// GORM emits here is ON CONFLICT DO NOTHING: the stored row keeps its own
		// owner, so a passed owner decides nothing about the row while the join
		// row that follows would still link it. Judging {ID: outside, OwnerId:
		// inside} by the passed owner would admit exactly that.
		if selfID != 0 {
			switch col {
			case "id":
				// The row's own id is its containment, and the stub carries it.
				_, ok := allowed[selfID]
				return ok
			case "owner_id":
				// Containment lives on the stored row, which the stub does not
				// carry, so ask the database where the referenced row lives.
				return rowInScope(db, table, selfID)
			default:
				return false // a scope column with no rule here denies
			}
		}
		// A brand-new row has no id yet, so every scopeable table places one by
		// its owner_id: a new group under its parent, a new resource/note under
		// its owner.
		if owner == nil {
			return false // scoped principals must place new rows inside the subtree
		}
		_, ok := allowed[*owner]
		return ok
	}

	rv := reflect.Indirect(db.Statement.ReflectValue)
	switch rv.Kind() {
	case reflect.Struct:
		if !checkOwnerField(rv, check) {
			_ = db.AddError(gorm.ErrInvalidData)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if !checkOwnerField(reflect.Indirect(rv.Index(i)), check) {
				_ = db.AddError(gorm.ErrInvalidData)
				return
			}
		}
	}
}

// rowInScope reports whether the row already stored under this id is inside the
// principal's subtree. It is the containment answer for a referenced resource or
// note, whose scope column (owner_id) lives on the stored row rather than on the
// {ID: n} stub GORM hands the create callback.
//
// Session{NewDB: true} keeps the calling statement's ConnPool and Context while
// starting a fresh statement, which is what makes the read safe from inside a
// create callback: it runs on the caller's transaction (so it sees rows that
// transaction has just created, and cannot deadlock against its own write lock),
// and it carries the scope filter, so scopeReadCallback appends the owner-subtree
// clause — the same allow-list, from the same snapshot, that every other read
// enforces. A row whose owner_id is NULL is nobody's, and IN excludes it.
//
// Fail-closed: a miss is a refusal, and so is a read error. A missing row means
// the create would place a *new* resource/note under a caller-chosen id with no
// owner, which is outside every subtree; no live path does that (group import
// lets the database assign ids and only ever uses {ID: n} as a Model handle).
//
// One indexed lookup per referenced row, deliberately not batched into a single
// IN query over the whole append: the scope callback already binds up to
// maxInlinedScopeIDs(db, 1) ids on this read, so batching would add the append's length
// to that, and a large append is exactly where SQLite's SQLITE_MAX_VARIABLE_NUMBER
// and Postgres's 65535-parameter ceiling bite. The lookups are local to the caller's
// open transaction and bounded by the association list the caller submitted.
func rowInScope(db *gorm.DB, table string, id uint) bool {
	var count int64
	err := db.Session(&gorm.Session{NewDB: true}).
		Table(table).
		Where("id = ?", id).
		Limit(1).
		Count(&count).Error
	if err != nil {
		return false
	}
	return count > 0
}

// checkOwnerField extracts the OwnerId field from a model value and runs check.
// Only ever called for a table scopeColumn maps, so a value with no OwnerId
// field is a scopeable table this function cannot judge, and it denies.
func checkOwnerField(rv reflect.Value, check func(owner *uint, selfID uint) bool) bool {
	if rv.Kind() != reflect.Struct {
		return true
	}
	f := rv.FieldByName("OwnerId")
	if !f.IsValid() {
		return false
	}
	var owner *uint
	if f.Kind() == reflect.Ptr {
		if !f.IsNil() {
			v := uint(f.Elem().Uint())
			owner = &v
		}
	}
	// The row's own id, when it has one. A create statement carrying a primary
	// key is GORM saving the far side of an association — a reference to a row
	// that already exists, not a new placement.
	var selfID uint
	if idField := rv.FieldByName("ID"); idField.IsValid() && idField.CanUint() {
		selfID = uint(idField.Uint())
	}
	return check(owner, selfID)
}

// statementTable returns the table name for the current statement, preferring
// the parsed schema and falling back to Statement.Table.
func statementTable(db *gorm.DB) string {
	if db.Statement == nil {
		return ""
	}
	if db.Statement.Schema != nil && db.Statement.Schema.Table != "" {
		return db.Statement.Schema.Table
	}
	return db.Statement.Table
}

// ErrGlobalCascadeScoped refuses a global-taxonomy write to a group-limited
// principal, because the write cascades to rows outside every subtree.
//
// This is the companion to relationInScope, and it exists because guarding the
// direct edge writes alone was not worth much. A relation type and a category
// are global: they carry no owner, scopeColumn cannot map them, and deleting
// either runs `DELETE FROM group_relations WHERE relation_type_id IN (...)`
// across the whole database. mah.db exposes delete_relation_type,
// update_relation_type and delete_category, and a group-confined user reaches a
// hook through its own ordinary CRUD — so without this, a principal that could
// not rename one edge could still delete every edge of its type, including
// edges between groups it cannot see.
//
// Scope, not role. A confined principal is refused because the blast radius of
// the write provably leaves its subtree, which is a statement the scope
// mechanism can make. That an unscoped *user* can also perform an admin-only
// taxonomy write is a separate hole — role capability is enforced nowhere below
// server/ — and it is recorded rather than fixed here.
//
// Only the three operations are covered, and the reasons for the exclusions are
// recorded in docs/architecture/authentication-and-roles.md and docs/todo.md
// rather than argued here — deliberately, because an earlier version of this
// comment justified the exclusions in terms those documents contradict. In
// particular a group's own category change and its deletion DO reach edges
// whose far endpoint is outside the subtree; they are listed there as known
// open, not as safe.
var ErrGlobalCascadeScoped = errors.New("not available to a group-limited principal: this operation cascades to rows outside any subtree")

// globalCascadeTable names the tables whose DELETE reaches rows in every
// subtree. Deleting a category deletes the relation types that reference it,
// and deleting a relation type deletes every edge of that type — neither
// bounded by an owner, because neither table has one.
func globalCascadeTable(table string) bool {
	return table == "categories" || table == "group_relation_types"
}

// globalCascadeDeleteCallback is a backstop behind refuseGlobalCascadeWhenScoped.
// The explicit checks in DeleteCategory and DeleteRelationshipType give a scoped
// caller a clear error before any hook fires; this catches an ORM delete that
// reaches those tables some other way.
//
// It keys on the HANDLE carrying a scope filter, not on the principal, because
// that is this tree's doctrine: scope rides inside the *gorm.DB. Two live
// constructions therefore give a scoped principal an UNFILTERED handle and are
// not covered — a CRUD writer built once at startup from the singleton (which is
// how CategoryCRUD() is built, so the callback could not fire for it however the
// routes were wired), and WithMRQLPrincipal, which omits the filter deliberately.
// MRQL is read-only, so nothing escapes through it today.
//
// What it is worth, per operation:
//   - DeleteCategory: a genuine backstop. Its cascade runs inside a transaction,
//     so refusing the relation-type delete rolls the edge deletes back.
//   - DeleteRelationshipType: a backstop since that function became transactional.
//   - EditRelationType: nothing. Its cascade is a DELETE on group_relations (not
//     a table this covers) and its own write is an UPDATE (not the Delete
//     processor). Layer 2 is the only guard there.
//
// Two evasions it does not cover, neither used by any live path:
// db.Table("categories").Delete(&other) overrides the model's schema, and under
// SkipDefaultTransaction the association deletes could commit before the refusal.
func globalCascadeDeleteCallback(db *gorm.DB) {
	if scopeFromContext(db.Statement.Context) == nil {
		return // unscoped principal: nothing to confine
	}
	if !globalCascadeTable(statementTable(db)) {
		return
	}
	_ = db.AddError(ErrGlobalCascadeScoped)
}

func (ctx *MahresourcesContext) refuseGlobalCascadeWhenScoped(op string) error {
	if !ctx.isScopedPrincipal() {
		return nil
	}
	return fmt.Errorf("%s: %w", op, ErrGlobalCascadeScoped)
}

// DBForProbe hands the scoped handle to the test that pins which GORM finishers
// the subtree callback actually reaches — Scan does not, and that is a landmine
// worth a failing test rather than a comment. See
// TestScanBypassesTheSubtreeScopeCallback. Not for production use.
func (ctx *MahresourcesContext) DBForProbe() *gorm.DB { return ctx.db }

// storedOwnerID reads a group's or note's owner_id without the scope filter
// (0 when it has none). The scope root's owner is outside the subtree, so a
// scoped read of it fails; callers use it only to keep an owner they will not
// change, never to show it.
func (ctx *MahresourcesContext) storedOwnerID(table string, id uint) (uint, error) {
	if table != "groups" && table != "notes" {
		return 0, fmt.Errorf("storedOwnerID: unsupported table %q", table)
	}
	var current struct{ OwnerId *uint }
	if err := ctx.db.Raw("SELECT owner_id FROM "+table+" WHERE id = ?", id).Scan(&current).Error; err != nil {
		return 0, err
	}
	if current.OwnerId == nil {
		return 0, nil
	}
	return *current.OwnerId, nil
}
