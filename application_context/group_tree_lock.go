package application_context

import (
	"mahresources/constants"

	"gorm.io/gorm"
)

// groupTreeAdvisoryLockKey identifies the process-independent PostgreSQL
// transaction lock shared by every mutation that can re-parent a group: the
// ordinary group update's cycle walk and the mass edit's group owner op. A
// cycle is not a property of one row but of the whole ancestor CHAIN between
// the new owner and the target, and row locks cannot freeze a chain that a
// concurrent re-parent is extending while the walk is still reading it. One
// lock makes the walk-then-write sequence unambiguous: it is always acquired
// before any group row involved in a re-parent is inspected or changed.
//
// SQLite needs nothing here: a write transaction holds its single writer lock
// from BEGIN (see models.SQLiteDriverName), so no re-parent can land while the
// walk is reading.
const groupTreeAdvisoryLockKey int64 = 0x6d61687267727473 // "mahrgrts"

// lockGroupTreeMutation must run before any group row involved in a re-parent
// is read or locked — an advisory lock taken after row locks could invert
// against another transaction holding the advisory lock and waiting for those
// rows. The GLOBAL advisory order is: the user-management lock first when a
// transaction needs it (MergeGroups does; UpdateGroup and the mass edit do
// not), then the tree lock, then model rows. Transactions that never take the
// user-management lock (UpdateGroup, the mass edit) take the tree lock as
// their first operation.
//
// "First operation" holds only for a transaction the operation opens itself.
// Nested inside one the caller opened, UpdateGroup's ctx.db.Transaction is a
// savepoint, and its tree lock (DeleteGroup's user-management lock likewise)
// is requested after whatever rows the outer transaction has already written.
// The outer transaction must therefore take the locks itself, up front:
// lockAheadOfNestedGroupMutations. The only such outer transaction today is a
// plugin's mah.db.transaction (#187).
func (ctx *MahresourcesContext) lockGroupTreeMutation(tx *gorm.DB) error {
	if ctx.Config.DbType == constants.DbTypePosgres {
		return tx.Exec("SELECT pg_advisory_xact_lock(?)", groupTreeAdvisoryLockKey).Error
	}
	return nil
}

// lockAheadOfNestedGroupMutations takes, on Postgres, the user-management lock
// and then the tree lock as the first statements of a transaction whose body
// may later nest a group update, merge or delete (a plugin's
// mah.db.transaction). The nested operation's own lock requests are then
// re-entrant no-ops, so the global order (user-management, tree, rows) holds
// even though the body writes rows before it reaches them.
//
// The cost is that such a transaction serialises, for its whole length,
// against every group update, merge and delete and every user-management
// mutation. A plugin transaction is a short, deliberate Lua block, and the
// alternative is a 40P01 that aborts one side. SQLite needs nothing: the
// transaction holds the single writer lock from BEGIN.
func (ctx *MahresourcesContext) lockAheadOfNestedGroupMutations(tx *gorm.DB) error {
	if ctx.Config.DbType != constants.DbTypePosgres {
		return nil
	}
	if err := ctx.lockUserManagementMutation(tx); err != nil {
		return err
	}
	return ctx.lockGroupTreeMutation(tx)
}
