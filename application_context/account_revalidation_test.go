package application_context

import (
	"context"
	"errors"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/query_models"
)

// requestHandle returns base bound to p the way an authenticated HTTP request
// is: the principal rides on the handle's context and the server's account
// recheck is installed on it.
func requestHandle(t *testing.T, base *MahresourcesContext, p *auth.Principal) *MahresourcesContext {
	t.Helper()
	parent := auth.WithAccountRecheck(auth.WithPrincipal(context.Background(), p), func() error { return nil })
	bound, err := base.WithPrincipalContext(parent, p)
	if err != nil {
		t.Fatal(err)
	}
	return bound
}

// Only the statements that follow the user-management lock are judged against
// the account: a write that does not take the lock is not refused here (the
// HTTP layer rechecks the account once the request body has arrived).
func TestOrdinaryWritesAreNotRechecked(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "editor-ordinary", models.RoleEditor, nil)
	bound := requestHandle(t, base, p)
	if err := base.db.Exec("UPDATE users SET disabled = ? WHERE id = ?", true, p.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := bound.CreateTag(&query_models.TagCreator{Name: "ordinary-write"}); err != nil {
		t.Fatalf("ordinary write: %v", err)
	}
}

// A principal bound for background work (WithPrincipal alone) keeps the
// principal it was built with: the worker re-resolved it for the job, and its
// context carries no request recheck.
func TestBackgroundPrincipalIsNotRechecked(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "background-admin", models.RoleAdmin, nil)
	if err := base.db.Exec("UPDATE users SET disabled = ? WHERE id = ?", true, p.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := base.WithPrincipal(p).CreateUser(&UserInput{Username: "made-by-background", Password: "password1", Role: models.RoleEditor}); err != nil {
		t.Fatalf("background user management: %v", err)
	}
}

// An audit entry records a change that already committed, so it is written
// even when the acting account changed since the request was bound, for
// example an administrator who just demoted their own account (#110).
func TestAuditEntryIsWrittenAfterTheAccountChanges(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "self-demoting-admin", models.RoleAdmin, nil)
	bound := requestHandle(t, base, p)
	if err := base.db.Exec("UPDATE users SET role = 'user' WHERE id = ?", p.UserID).Error; err != nil {
		t.Fatal(err)
	}
	bound.Logger().Info(models.LogActionUpdate, "user", &p.UserID, p.Username, "audit-after-change", nil)
	var entry models.LogEntry
	if err := base.db.Where("message = ?", "audit-after-change").First(&entry).Error; err != nil {
		t.Fatalf("the audit entry was not written: %v", err)
	}
	if entry.UserID == nil || *entry.UserID != p.UserID || entry.Username != p.Username {
		t.Fatalf("entry names %v/%q, want %d/%q", entry.UserID, entry.Username, p.UserID, p.Username)
	}
}

// An administrator can disable their own account while another administrator
// exists, and the credential cleanup in the same transaction commits (R3-9):
// the account is judged once, after the lock, not on the transaction's own
// later statements.
func TestAdminCanDisableOwnAccountAndCredentialsAreRevoked(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "self-disabling-admin", models.RoleAdmin, nil)
	accountPrincipal(t, base, "remaining-admin", models.RoleAdmin, nil)
	if err := base.db.Create(&models.Session{UserId: p.UserID, TokenHash: "self-session"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := base.db.Create(&models.ApiToken{UserId: p.UserID, TokenHash: "self-token", Name: "t"}).Error; err != nil {
		t.Fatal(err)
	}
	bound := requestHandle(t, base, p)

	if _, err := bound.UpdateUser(p.UserID, &UserUpdate{Disabled: UserField[bool]{Set: true, Value: true}}); err != nil {
		t.Fatalf("self-disable: %v", err)
	}
	var disabled bool
	if err := base.db.Raw("SELECT disabled FROM users WHERE id = ?", p.UserID).Scan(&disabled).Error; err != nil || !disabled {
		t.Fatalf("account disabled = %v (err %v), want true", disabled, err)
	}
	var sessions, tokens int64
	base.db.Model(&models.Session{}).Where("user_id = ?", p.UserID).Count(&sessions)
	base.db.Model(&models.ApiToken{}).Where("user_id = ?", p.UserID).Count(&tokens)
	if sessions != 0 || tokens != 0 {
		t.Fatalf("credentials left after self-disable: %d sessions, %d tokens", sessions, tokens)
	}
	// The next user-management change by the same, now disabled, account is refused.
	if _, err := bound.CreateUser(&UserInput{Username: "after-self-disable", Password: "password1", Role: models.RoleEditor}); !errors.Is(err, ErrAccountChanged) {
		t.Fatalf("CreateUser after self-disable: err = %v, want ErrAccountChanged", err)
	}
}
