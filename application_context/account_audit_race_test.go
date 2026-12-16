package application_context

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// An approval the write callback cached before the request waited for the
// user-management lock must not carry past a revocation that committed in the
// meantime: the account is judged again once the lock is held (R1-3).
func TestCachedActorApprovalDoesNotSurviveTheUserManagementLock(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "revoked-admin", models.RoleAdmin, nil)
	bound := base.WithPrincipal(p).BindRequestAccount()

	// A first write caches the approval (within the one-second window).
	if _, err := bound.CreateTag(&query_models.TagCreator{Name: "warm-the-cache"}); err != nil {
		t.Fatal(err)
	}
	if err := base.db.Exec("UPDATE users SET disabled = ? WHERE id = ?", true, p.UserID).Error; err != nil {
		t.Fatal(err)
	}
	_, err := bound.CreateUser(&UserInput{Username: "created-after-revocation", Password: "password1", Role: models.RoleAdmin})
	if !errors.Is(err, ErrAccountChanged) {
		t.Fatalf("CreateUser after revocation: err = %v, want ErrAccountChanged", err)
	}
	var n int64
	base.db.Model(&models.User{}).Where("username = ?", "created-after-revocation").Count(&n)
	if n != 0 {
		t.Fatal("the refused CreateUser stored its account")
	}
}

// The audit diff of a simple update is what that update changed, read under
// the mutation lock (R1-8).
func TestSimpleUpdateAuditDiffIsTheFieldsItChanged(t *testing.T) {
	ctx := createTestContextWithPlugins(t, t.TempDir())
	u, err := ctx.CreateUser(&UserInput{Username: "diff-target", Password: "password1", Role: models.RoleEditor})
	if err != nil {
		t.Fatal(err)
	}
	// Another administrator's change that precedes this update is not part of it.
	if err := ctx.db.Exec("UPDATE users SET role = 'user' WHERE id = ?", u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := ctx.UpdateUser(u.ID, &UserUpdate{DisplayName: UserField[string]{Set: true, Value: "Renamed"}}); err != nil {
		t.Fatal(err)
	}
	var entry models.LogEntry
	if err := ctx.db.Where("entity_type = ? AND action = ? AND entity_id = ?", "user", models.LogActionUpdate, u.ID).
		Order("id desc").First(&entry).Error; err != nil {
		t.Fatal(err)
	}
	d := string(entry.Details)
	if !strings.Contains(d, "displayName") || strings.Contains(d, `"role"`) {
		t.Fatalf("audit details %s: want only displayName changed", d)
	}
	// Updating a user that does not exist reports not found.
	if _, err := ctx.UpdateUser(u.ID+1000, &UserUpdate{DisplayName: UserField[string]{Set: true, Value: "x"}}); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("err = %v, want ErrUserNotFound", err)
	}
}

// A log write keeps going after its request was cancelled and still names the
// account (R1-13), and WithoutActor beats the request's principal (R1-11).
func TestLogEntrySurvivesCancelledRequest(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "log-actor", models.RoleAdmin, nil)
	cancelled, cancel := context.WithCancel(context.Background())
	cp := *base.WithPrincipal(p)
	cp.db = base.db.WithContext(withAccountBinding(cancelled, p))
	bound := &cp
	cancel()
	bound.Logger().Info(models.LogActionUpdate, "user", nil, "cancelled-entry", "m", nil)
	var entry models.LogEntry
	if err := base.db.Where("entity_name = ?", "cancelled-entry").First(&entry).Error; err != nil {
		t.Fatalf("entry was not written: %v", err)
	}
	if entry.UserID == nil || *entry.UserID != p.UserID {
		t.Fatalf("entry actor = %v, want %d", entry.UserID, p.UserID)
	}
	bound.Logger().WithoutActor().Info(models.LogActionUpdate, "user", nil, "actorless-entry", "m", nil)
	entry = models.LogEntry{}
	if err := base.db.Where("entity_name = ?", "actorless-entry").First(&entry).Error; err != nil {
		t.Fatal(err)
	}
	if entry.UserID != nil {
		t.Fatalf("actorless entry names %d", *entry.UserID)
	}
}
