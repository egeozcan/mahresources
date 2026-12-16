package auth

import "mahresources/models"

// Principal is the authenticated identity attached to a request. It is the
// single source of truth for authorization decisions, so all capability logic
// lives here rather than being scattered across handlers.
type Principal struct {
	UserID       uint
	Username     string
	Role         models.Role
	ScopeGroupID *uint
	// SuperUser is set when authentication is disabled. Every request then runs
	// as an implicit, unscoped administrator so behavior matches the historical
	// no-auth deployment exactly.
	SuperUser bool
}

// SystemPrincipal is the implicit principal used when authentication is disabled
// and by trusted internal callers. It has full, unscoped access.
func SystemPrincipal() *Principal {
	return &Principal{SuperUser: true, Role: models.RoleAdmin}
}

// FromUser builds a principal from a stored user account.
//
// The row is not trusted to hold a known role: the write paths validate it, but a
// restore or a direct SQL edit can store anything the column accepts. A role
// outside models.ValidRoles is built as a guest with no scope group, which every
// layer reads as deny-all (RequiresScope with nothing to resolve), never as a
// reader of everything. The request middleware refuses such an account outright
// (ValidAccountRole); this covers the other callers (plugin actors, Job command
// actors, note-app sharers, replayed deletes).
//
// A scope group is kept only for the roles that can be group-limited (user,
// guest). Admins and editors are never confined, so one stored on their row is
// ignored rather than turned into a confinement.
func FromUser(u *models.User) *Principal {
	if u == nil {
		return nil
	}
	p := &Principal{
		UserID:       u.ID,
		Username:     u.Username,
		Role:         u.Role,
		ScopeGroupID: u.ScopeGroupId,
	}
	if !u.Role.IsValid() {
		p.Role = models.RoleGuest
		p.ScopeGroupID = nil
	} else if !u.Role.AllowsScopeGroup() {
		p.ScopeGroupID = nil
	}
	return p
}

// ValidAccountRole reports whether a stored account holds one of the known
// roles and no zero scope group, so it may authenticate at all. A zero scope
// names no group an account can be confined to; every layer reads it as
// deny-all, and authentication refuses it outright.
func ValidAccountRole(u *models.User) bool {
	if u == nil || !u.Role.IsValid() {
		return false
	}
	return u.ScopeGroupId == nil || *u.ScopeGroupId != 0 || !u.Role.AllowsScopeGroup()
}

// IsAdmin reports whether the principal has unrestricted access.
func (p *Principal) IsAdmin() bool {
	return p != nil && (p.SuperUser || p.Role == models.RoleAdmin)
}

// CanManageSystem covers system settings, plugin management, and user/account
// administration. Admin only.
func (p *Principal) CanManageSystem() bool { return p.IsAdmin() }

// CanManageTaxonomy covers creating/editing Categories and Resource Categories.
// Admin only (editors are explicitly excluded from category management).
func (p *Principal) CanManageTaxonomy() bool { return p.IsAdmin() }

// CanWrite reports whether the principal may perform any write at all. Guests
// (and a nil principal) are read-only.
func (p *Principal) CanWrite() bool {
	if p == nil {
		return false
	}
	if p.SuperUser {
		return true
	}
	switch p.Role {
	case models.RoleAdmin, models.RoleEditor, models.RoleUser:
		return true
	default:
		return false
	}
}

// CanEditorWrite reports whether the principal may perform editor-level writes:
// managing relations, relation/note types, series, saved queries, and the admin
// shares dashboard. Admins and editors qualify; plain users and guests do not.
// Note sharing, group import/export, and plugin-action execution are
// deliberately NOT editor-level — they are user-level (CanWrite); see
// server/authz_policy.go (isEditorPath).
func (p *Principal) CanEditorWrite() bool {
	if p == nil {
		return false
	}
	return p.SuperUser || p.Role == models.RoleAdmin || p.Role == models.RoleEditor
}

// IsReadOnly reports whether the principal may only read (guests / nil).
func (p *Principal) IsReadOnly() bool { return !p.CanWrite() }

// IsScoped reports whether the principal is confined to a group subtree and a
// concrete scope group is configured.
func (p *Principal) IsScoped() bool {
	return p != nil && !p.SuperUser && p.ScopeGroupID != nil
}

// RequiresScope reports whether the principal's role mandates a group scope.
// Used for fail-closed scoping: a role that must be scoped but has no configured
// scope group must be denied all entity access rather than granted everything.
func (p *Principal) RequiresScope() bool {
	return p != nil && !p.SuperUser && p.Role.RequiresScopeGroup()
}

// MayRenderCredentialFields reports whether a template render for this principal
// may resolve a credential field such as a note's share token ([property
// path="ShareToken"]). It needs the capability that mints a share (CanWrite)
// and no group limit: the share server resolves a note's references as the
// account that shared it, so whether a limited principal may hold a given
// token depends on the note (application_context ShareTokenFor), a rule a
// shortcode render over the note as loaded cannot apply. A limited writer
// gets an in-scope token from GET /v1/note and the note page instead.
func (p *Principal) MayRenderCredentialFields() bool {
	return p.CanWrite() && !p.IsGroupLimited()
}

// IsGroupLimited reports whether the principal's data access is confined to a
// group subtree: a non-admin with a scope group, or with a role that must have one.
// Operations with no subtree-confined meaning, group import among them, refuse
// such a principal outright. It reads only the principal's fields, so it can be
// asked where materializing the subtree would need a query.
func (p *Principal) IsGroupLimited() bool {
	return p != nil && !p.IsAdmin() && (p.IsScoped() || p.RequiresScope())
}

// PrincipalMayActOnOwnedWork reports whether a principal may inspect or control work
// recorded against one owner id: administrators (and the auth-off super-user) may act
// on every job, every other principal only on what it submitted, and an ownerless
// row is nobody's.
//
// It lives here rather than beside either caller because both layers need the same
// answer from the same inputs: the HTTP layer decides what a route may reach with it,
// and the application layer decides whether a durable Job stands behind a legacy
// import handle. Two copies of a four-line predicate are two answers waiting to
// disagree — the same reason a listing and the mutation it leads to share one.
func PrincipalMayActOnOwnedWork(p *Principal, owner *uint) bool {
	if p == nil || p.IsAdmin() {
		return true
	}
	return owner != nil && *owner == p.UserID
}
