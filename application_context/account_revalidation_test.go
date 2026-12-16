package application_context

import (
	"errors"
	"testing"

	"mahresources/models"
	"mahresources/models/query_models"
)

// A handle bound to an account refuses writes once that account was disabled,
// deleted, demoted or rescoped after binding (#162). This is the path a parked
// multipart upload, or any write too large for the HTTP pre-read, relies on.
func TestBoundWritesAreRefusedAfterTheAccountChanges(t *testing.T) {
	changes := map[string]string{
		"disabled": "UPDATE users SET disabled = ? WHERE id = ?",
		"demoted":  "UPDATE users SET role = 'guest' WHERE id = ? AND ? = ?",
		"deleted":  "DELETE FROM users WHERE id = ? AND ? = ?",
	}
	for name, sql := range changes {
		t.Run(name, func(t *testing.T) {
			base := createTestContextWithPlugins(t, t.TempDir())
			p := accountPrincipal(t, base, "editor-"+name, models.RoleEditor, nil)
			bound := base.WithPrincipal(p).BindRequestAccount()

			if _, err := bound.CreateTag(&query_models.TagCreator{Name: "before-" + name}); err != nil {
				t.Fatalf("write before the change: %v", err)
			}
			args := []any{true, p.UserID}
			if name != "disabled" {
				args = []any{p.UserID, 1, 1}
			}
			if err := base.db.Exec(sql, args...).Error; err != nil {
				t.Fatal(err)
			}
			// A fresh binding (a new request), so its first write re-reads.
			bound = base.WithPrincipal(p).BindRequestAccount()
			_, err := bound.CreateTag(&query_models.TagCreator{Name: "after-" + name})
			if !errors.Is(err, ErrAccountChanged) {
				t.Fatalf("write after the change: err = %v, want ErrAccountChanged", err)
			}
			var n int64
			base.db.Model(&models.Tag{}).Where("name = ?", "after-"+name).Count(&n)
			if n != 0 {
				t.Fatal("the refused write stored its tag")
			}
		})
	}
}

// Handles with no account (background work, the singleton) are not re-checked.
func TestUnboundWritesAreNotRechecked(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	if _, err := base.CreateTag(&query_models.TagCreator{Name: "singleton"}); err != nil {
		t.Fatal(err)
	}
}

// A principal bound for background work (WithPrincipal alone) keeps the
// principal it was built with: the worker re-resolved it for the job.
func TestBackgroundBindingIsNotRechecked(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "background-editor", models.RoleEditor, nil)
	if err := base.db.Exec("UPDATE users SET disabled = ? WHERE id = ?", true, p.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := base.WithPrincipal(p).CreateTag(&query_models.TagCreator{Name: "background"}); err != nil {
		t.Fatalf("background write: %v", err)
	}
}

// An audit entry records a change that already committed, so it is written
// even when the acting account changed since the request was bound, for
// example an administrator who just demoted their own account (#110).
func TestAuditEntryIsWrittenAfterTheAccountChanges(t *testing.T) {
	base := createTestContextWithPlugins(t, t.TempDir())
	p := accountPrincipal(t, base, "self-demoting-admin", models.RoleAdmin, nil)
	bound := base.WithPrincipal(p).BindRequestAccount()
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
