package application_context

import (
	"mahresources/models"
)

// Entity types of account audit entries.
const (
	logEntityUser     = "user"
	logEntityApiToken = "api_token"
)

// userAuditFields is what an account audit entry records about a user. The
// password hash is never part of it.
func userAuditFields(u *models.User) map[string]any {
	fields := map[string]any{
		"username":    u.Username,
		"displayName": u.DisplayName,
		"role":        string(u.Role),
		"disabled":    u.Disabled,
	}
	if u.ScopeGroupId != nil {
		fields["scopeGroupId"] = *u.ScopeGroupId
	} else {
		fields["scopeGroupId"] = nil
	}
	return fields
}

// userAuditChanges lists the account fields that differ between before and
// after as {"field": {"from": old, "to": new}}, plus passwordChanged when the
// password was replaced. A nil before (the pre-read failed) records the new
// values only.
func userAuditChanges(before, after *models.User, passwordChanged bool) map[string]any {
	changes := map[string]any{}
	newFields := userAuditFields(after)
	if before == nil {
		for k, v := range newFields {
			changes[k] = map[string]any{"to": v}
		}
	} else {
		oldFields := userAuditFields(before)
		for k, v := range newFields {
			if oldFields[k] != v {
				changes[k] = map[string]any{"from": oldFields[k], "to": v}
			}
		}
	}
	details := map[string]any{"changes": changes}
	if passwordChanged {
		details["passwordChanged"] = true
	}
	return details
}

func (ctx *MahresourcesContext) auditUserCreated(u *models.User) {
	ctx.Logger().Info(models.LogActionCreate, logEntityUser, &u.ID, u.Username, "Created user", userAuditFields(u))
}

func (ctx *MahresourcesContext) auditUserUpdated(before, after *models.User, passwordChanged bool) {
	ctx.Logger().Info(models.LogActionUpdate, logEntityUser, &after.ID, after.Username, "Updated user", userAuditChanges(before, after, passwordChanged))
}

func (ctx *MahresourcesContext) auditUserDeleted(id uint, before *models.User) {
	name := ""
	var details map[string]any
	if before != nil {
		name = before.Username
		details = userAuditFields(before)
	}
	ctx.Logger().Info(models.LogActionDelete, logEntityUser, &id, name, "Deleted user", details)
}

// auditPasswordChange records a password replacement. self distinguishes a
// user changing their own password from an administrator reset.
// name is the username read inside the password transaction: the audit adds no
// separate read of the users table.
func (ctx *MahresourcesContext) auditPasswordChange(id uint, name string, self bool) {
	message, details := "Reset user password", map[string]any{"passwordChanged": true, "sessionsRevoked": true, "apiTokensRevoked": true}
	if self {
		message, details = "Changed own password", map[string]any{"passwordChanged": true, "otherSessionsRevoked": true}
	}
	ctx.Logger().Info(models.LogActionUpdate, logEntityUser, &id, name, message, details)
}

func (ctx *MahresourcesContext) auditApiTokenCreated(t *models.ApiToken) {
	details := map[string]any{"userId": t.UserId, "prefix": t.Prefix}
	if t.ExpiresAt != nil {
		details["expiresAt"] = t.ExpiresAt
	}
	ctx.Logger().Info(models.LogActionCreate, logEntityApiToken, &t.ID, t.Name, "Created API token", details)
}

func (ctx *MahresourcesContext) auditApiTokenRevoked(t *models.ApiToken) {
	ctx.Logger().Info(models.LogActionDelete, logEntityApiToken, &t.ID, t.Name, "Revoked API token", map[string]any{"userId": t.UserId, "prefix": t.Prefix})
}

func (ctx *MahresourcesContext) auditUserApiTokensRevoked(userID uint, count int64) {
	if count == 0 {
		return
	}
	ctx.Logger().Info(models.LogActionDelete, logEntityApiToken, nil, "", "Revoked all API tokens of a user", map[string]any{"userId": userID, "count": count})
}
