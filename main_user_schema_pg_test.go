//go:build postgres

package main

import (
	"context"
	"testing"

	"mahresources/internal/testpgutil"
	"mahresources/models"
)

// Postgres migrates without foreign keys, so users.scope_group_id had none. The
// startup adds it as RESTRICT, NOT VALID so a dangling id left by an older
// release neither blocks the migration nor gets rewritten to NULL (#140).
func TestUserScopeConstraintIsRestrictOnPostgres(t *testing.T) {
	ctx := context.Background()
	container, err := testpgutil.StartContainer(ctx)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = container.Stop(ctx) })
	db, _ := container.CreateTestDBWithDSN(t)
	if err := migrateModels(db); err != nil {
		t.Fatal(err)
	}

	group := models.Group{Name: "pg-scope-root"}
	if err := db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.User{Username: "pg-confined", Role: models.RoleUser, ScopeGroupId: &group.ID}).Error; err != nil {
		t.Fatal(err)
	}
	dangling := uint(987654)
	if err := db.Create(&models.User{Username: "pg-dangling", Role: models.RoleUser, ScopeGroupId: &dangling}).Error; err != nil {
		t.Fatal(err)
	}

	for pass := 0; pass < 2; pass++ {
		if err := migrateModelsPreservingSequences(db); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
	}
	var actions []string
	if err := db.Raw(`SELECT confdeltype::text FROM pg_constraint WHERE conname = 'fk_users_scope_group' AND conrelid = 'users'::regclass`).Scan(&actions).Error; err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0] != "r" {
		t.Fatalf("fk_users_scope_group delete actions = %v, want one RESTRICT", actions)
	}

	if err := db.Exec("DELETE FROM groups WHERE id = ?", group.ID).Error; err == nil {
		t.Fatal("a raw delete of a user's scope group succeeded")
	}
	var scope *uint
	if err := db.Raw("SELECT scope_group_id FROM users WHERE username = 'pg-dangling'").Scan(&scope).Error; err != nil {
		t.Fatal(err)
	}
	if scope == nil || *scope != dangling {
		t.Fatalf("the dangling scope id became %v; it must stay %d (fails closed)", scope, dangling)
	}
	missing := uint(987655)
	if err := db.Create(&models.User{Username: "pg-new-dangling", Role: models.RoleUser, ScopeGroupId: &missing}).Error; err == nil {
		t.Fatal("a new user with a missing scope group was stored")
	}
}
