package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"mahresources/constants"
	"mahresources/jobs"
	"mahresources/models"
)

func openUserSchemaTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, _, err := models.CreateDatabaseConnection(constants.DbTypeSqlite, filepath.Join(t.TempDir(), "users.db"), "", 0)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	sqlDB, _ := db.DB()
	// One connection, so the foreign_keys pragma below holds for every statement.
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// legacyUserScopeShape is the users table as databases first migrated between
// ab6d826b and a5dfcbc9 hold it: the scope FK deletes as SET NULL.
type legacyUserScopeShape struct {
	ID           uint `gorm:"primarykey"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Username     string        `gorm:"uniqueIndex;size:128"`
	PasswordHash string        `json:"-"`
	Role         models.Role   `gorm:"index;size:16"`
	ScopeGroupId *uint         `gorm:"index"`
	ScopeGroup   *models.Group `gorm:"foreignKey:ScopeGroupId;constraint:OnUpdate:CASCADE,OnDelete:SET NULL;"`
	Disabled     bool          `gorm:"index"`
}

func (legacyUserScopeShape) TableName() string { return "users" }

func usersDDL(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var ddl string
	if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'users'").Scan(&ddl).Error; err != nil {
		t.Fatal(err)
	}
	return ddl
}

// An upgraded SQLite database converges on the RESTRICT the model declares, so
// a group delete that skips the application guard cannot unscope a user (#140).
func TestUserScopeConstraintConvergesToRestrictOnSQLite(t *testing.T) {
	db := openUserSchemaTestDB(t)
	if err := db.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Category{}, &models.Group{}, &legacyUserScopeShape{}, &models.Session{}); err != nil {
		t.Fatalf("create the legacy users table: %v", err)
	}
	if !strings.Contains(usersDDL(t, db), "ON DELETE SET NULL") {
		t.Fatalf("legacy fixture lacks SET NULL: %s", usersDDL(t, db))
	}
	group := models.Group{Name: "scope-root"}
	if err := db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&legacyUserScopeShape{Username: "confined", Role: models.RoleUser, ScopeGroupId: &group.ID}).Error; err != nil {
		t.Fatal(err)
	}

	var confined legacyUserScopeShape
	if err := db.Where("username = 'confined'").First(&confined).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.Session{UserId: confined.ID, TokenHash: strings.Repeat("a", 64)}).Error; err != nil {
		t.Fatal(err)
	}

	// Foreign keys on, as on any connection the migration does not pin: the
	// rebuild's DROP TABLE users must not cascade into the account's sessions.
	if err := db.Exec("PRAGMA foreign_keys = ON").Error; err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ { // a second boot is a no-op
		if err := migrateModelsPreservingSequences(db); err != nil {
			t.Fatalf("pass %d: migrate: %v", pass, err)
		}
	}
	ddl := usersDDL(t, db)
	if !strings.Contains(ddl, "ON DELETE RESTRICT") || strings.Contains(ddl, "SET NULL") {
		t.Fatalf("users DDL after migration: %s", ddl)
	}
	if !db.Migrator().HasIndex(&models.User{}, "Username") || !db.Migrator().HasIndex(&models.User{}, "ScopeGroupId") {
		t.Fatal("the rebuild lost the users indexes")
	}
	var sessions int64
	if err := db.Model(&models.Session{}).Where("user_id = ?", confined.ID).Count(&sessions).Error; err != nil || sessions != 1 {
		t.Fatalf("sessions after the rebuild: %d (err %v), want 1", sessions, err)
	}
	var fkOn int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&fkOn).Error; err != nil || fkOn != 1 {
		t.Fatalf("foreign_keys after the migration = %d (err %v), want it restored to 1", fkOn, err)
	}
	if err := db.Exec("DELETE FROM groups WHERE id = ?", group.ID).Error; err == nil {
		t.Fatal("a raw delete of a user's scope group succeeded")
	}
	var scope *uint
	if err := db.Raw("SELECT scope_group_id FROM users WHERE username = 'confined'").Scan(&scope).Error; err != nil {
		t.Fatal(err)
	}
	if scope == nil || *scope != group.ID {
		t.Fatalf("scope_group_id = %v, want %d", scope, group.ID)
	}
}

// A migration that rebuilds users must not lower its AUTOINCREMENT mark, or the
// id of a deleted account is issued again and the new account inherits that
// account's Job pin tombstone (#141).
func TestMigrationRebuildDoesNotReissueDeletedUserID(t *testing.T) {
	db := openUserSchemaTestDB(t)
	if err := db.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateModelsPreservingSequences(db); err != nil {
		t.Fatal(err)
	}
	if err := migrateJobCore(db, ""); err != nil {
		t.Fatal(err)
	}
	var users []models.User
	for _, name := range []string{"one", "two", "three"} {
		u := models.User{Username: name, Role: models.RoleUser}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		users = append(users, u)
	}
	deleted := users[2].ID
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := jobs.DeleteViewerPreferences(tx, deleted, time.Now()); err != nil {
			return err
		}
		return tx.Delete(&models.User{}, deleted).Error
	}); err != nil {
		t.Fatal(err)
	}

	// Force the rebuild a future users schema change causes, inside the
	// startup's sequence-preserving wrapper.
	if err := models.PreserveSQLiteSequences(db, func() error {
		return db.Migrator().AlterColumn(&models.User{}, "DisplayName")
	}); err != nil {
		t.Fatal(err)
	}
	fresh := models.User{Username: "four", Role: models.RoleUser}
	if err := db.Create(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.ID <= deleted {
		t.Fatalf("new user got id %d, which does not exceed the deleted id %d", fresh.ID, deleted)
	}
}

// A rebuild that lowers the mark and then fails must not lose the original mark:
// the next boot snapshots the already-lowered sqlite_sequence, so the original
// has to survive the interruption in the database, not only in memory (#141).
func TestInterruptedMigrationDoesNotLoseSequenceMark(t *testing.T) {
	db := openUserSchemaTestDB(t)
	if err := db.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateModelsPreservingSequences(db); err != nil {
		t.Fatal(err)
	}
	var users []models.User
	for _, name := range []string{"one", "two", "three"} {
		u := models.User{Username: name, Role: models.RoleUser}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		users = append(users, u)
	}
	deleted := users[2].ID
	if err := db.Delete(&models.User{}, deleted).Error; err != nil {
		t.Fatal(err)
	}

	// Boot 1: the rebuild commits (lowering the mark), then a later step fails
	// before the restore could matter. Simulate the process dying too: the
	// in-memory snapshot is gone, only the database remains.
	boot1 := models.PreserveSQLiteSequences(db, func() error {
		if err := db.Migrator().AlterColumn(&models.User{}, "DisplayName"); err != nil {
			return err
		}
		if err := db.Exec("UPDATE sqlite_sequence SET seq = 1 WHERE name = 'users'").Error; err != nil {
			return err
		}
		return errInterrupted
	})
	if boot1 != errInterrupted {
		t.Fatalf("migrate error not returned unchanged: %v", boot1)
	}
	// Worst case: the best-effort restore never ran either.
	if err := db.Exec("UPDATE sqlite_sequence SET seq = 1 WHERE name = 'users'").Error; err != nil {
		t.Fatal(err)
	}

	// Boot 2: snapshots the lowered value; its own migration rebuilds again.
	if err := models.PreserveSQLiteSequences(db, func() error {
		return db.Migrator().AlterColumn(&models.User{}, "DisplayName")
	}); err != nil {
		t.Fatal(err)
	}
	fresh := models.User{Username: "four", Role: models.RoleUser}
	if err := db.Create(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.ID <= deleted {
		t.Fatalf("new user got id %d, which does not exceed the deleted id %d", fresh.ID, deleted)
	}
	var leftover int64
	if err := db.Raw("SELECT COUNT(*) FROM mahresources_sequence_marks").Scan(&leftover).Error; err != nil {
		t.Fatal(err)
	}
	if leftover != 0 {
		t.Fatalf("%d journal rows left after a successful migration", leftover)
	}
}

var errInterrupted = errInterruptedType("later migration step failed")

type errInterruptedType string

func (e errInterruptedType) Error() string { return string(e) }
