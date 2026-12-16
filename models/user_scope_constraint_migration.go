package models

import (
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// userScopeConstraint is the constraint GORM names for User.ScopeGroup.
const userScopeConstraint = "fk_users_scope_group"

// sqliteUserScopeClause matches the fk_users_scope_group clause in the users
// table's stored DDL, up to the next constraint or the closing parenthesis.
var sqliteUserScopeClause = regexp.MustCompile("(?is)CONSTRAINT\\s+[`\"]?" + userScopeConstraint + "[`\"]?\\s+FOREIGN\\s+KEY.*?(?:,\\s*CONSTRAINT|\\)\\s*$)")

// EnsureUserScopeGroupConstraint makes users.scope_group_id refuse the delete of
// the group it names, as the model declares (OnDelete:RESTRICT).
//
// AutoMigrate creates a constraint only when none of that name exists and never
// changes the action of one that does, so the tag's move from SET NULL to
// RESTRICT never reached a database that already had the table:
//
//   - SQLite first migrated while the tag said SET NULL keeps ON DELETE SET NULL.
//     A group deleted out of band then unscopes every `user` confined to it,
//     which for that role means unrestricted. The table is rebuilt with the
//     declared constraint (GORM's SQLite migrator recreates the table to change
//     a constraint, which drops the table's indexes; AutoMigrate of User puts
//     them back).
//   - Postgres migrates with DisableForeignKeyConstraintWhenMigrating, so it
//     has no constraint at all. users -> groups is not part of the cycle that
//     setting exists for, so the constraint is added here. It is added NOT VALID:
//     an existing dangling scope id (left by a delete before the application
//     guard) already fails closed, and rewriting it to NULL would unscope the
//     account. New rows and group deletes are checked from now on.
//
// rejectGroupDeletionIfUserScope stays the application check; this is the
// backstop for a delete that does not go through it. Idempotent.
func EnsureUserScopeGroupConstraint(db *gorm.DB) error {
	switch db.Dialector.Name() {
	case "sqlite":
		return ensureSQLiteUserScopeConstraint(db)
	case "postgres":
		return ensurePostgresUserScopeConstraint(db)
	}
	return nil
}

func ensureSQLiteUserScopeConstraint(db *gorm.DB) error {
	var ddl []string
	if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'users'").Scan(&ddl).Error; err != nil {
		return fmt.Errorf("models: read the users table definition: %w", err)
	}
	if len(ddl) != 1 {
		return nil // no users table yet: AutoMigrate creates it with the declared constraint
	}
	clause := sqliteUserScopeClause.FindString(ddl[0])
	if clause != "" && regexp.MustCompile(`(?i)ON\s+DELETE\s+RESTRICT`).MatchString(clause) {
		return nil
	}
	// The rebuild drops users. With foreign keys on, that drop is a DELETE of
	// every account that cascades into sessions and API tokens, so it runs on one
	// pinned connection with them off (the pragma is per connection, and a no-op
	// inside a transaction), restoring that connection's setting afterwards.
	return db.Connection(func(conn *gorm.DB) error {
		var fkOn int
		if err := conn.Raw("PRAGMA foreign_keys").Scan(&fkOn).Error; err != nil {
			return fmt.Errorf("models: read foreign_keys: %w", err)
		}
		if err := conn.Exec("PRAGMA foreign_keys = OFF").Error; err != nil {
			return fmt.Errorf("models: disable foreign_keys: %w", err)
		}
		err := rebuildSQLiteUserScopeConstraint(conn, clause != "")
		if fkOn == 1 {
			if restoreErr := conn.Exec("PRAGMA foreign_keys = ON").Error; restoreErr != nil && err == nil {
				err = fmt.Errorf("models: re-enable foreign_keys: %w", restoreErr)
			}
		}
		return err
	})
}

func rebuildSQLiteUserScopeConstraint(conn *gorm.DB, hasLegacy bool) error {
	migrator := conn.Migrator()
	if hasLegacy {
		if err := migrator.DropConstraint(&User{}, userScopeConstraint); err != nil {
			return fmt.Errorf("models: drop the legacy %s: %w", userScopeConstraint, err)
		}
	}
	if err := migrator.CreateConstraint(&User{}, "ScopeGroup"); err != nil {
		return fmt.Errorf("models: create %s: %w", userScopeConstraint, err)
	}
	// The rebuild dropped the table's indexes along with the old table.
	if err := conn.AutoMigrate(&User{}); err != nil {
		return fmt.Errorf("models: restore the users indexes: %w", err)
	}
	return nil
}

func ensurePostgresUserScopeConstraint(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// One migration decision across concurrently starting servers.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(0x4D52555347524F50)).Error; err != nil {
			return fmt.Errorf("models: lock the %s migration: %w", userScopeConstraint, err)
		}
		var actions []string
		if err := tx.Raw(`SELECT confdeltype::text FROM pg_constraint
			WHERE conname = ? AND conrelid = 'users'::regclass`, userScopeConstraint).Scan(&actions).Error; err != nil {
			return fmt.Errorf("models: read %s: %w", userScopeConstraint, err)
		}
		if len(actions) == 1 && strings.EqualFold(actions[0], "r") {
			return nil
		}
		if len(actions) > 0 {
			if err := tx.Exec("ALTER TABLE users DROP CONSTRAINT " + userScopeConstraint).Error; err != nil {
				return fmt.Errorf("models: drop the legacy %s: %w", userScopeConstraint, err)
			}
		}
		if err := tx.Exec("ALTER TABLE users ADD CONSTRAINT " + userScopeConstraint +
			" FOREIGN KEY (scope_group_id) REFERENCES groups(id) ON UPDATE CASCADE ON DELETE RESTRICT NOT VALID").Error; err != nil {
			return fmt.Errorf("models: create %s: %w", userScopeConstraint, err)
		}
		return nil
	})
}
