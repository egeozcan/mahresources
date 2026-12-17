package application_context

import (
	"errors"
	"fmt"
	"time"

	"mahresources/constants"

	"gorm.io/gorm"
)

// groupTreeAdvisoryLockKey identifies the process-independent PostgreSQL
// transaction lock shared by every mutation that can re-parent a group: the
// ordinary group update, the mass edit's group owner op (set or clear), group
// merge, group delete (which re-owns the deleted group's children), and group
// import's GUID merge and replace (groupio.Deps.LockGroupTree). Note and
// resource owner changes take it in shared mode (lockGroupTreeShared).
// internal/arch/group_tree_lock_test.go pins both lists. A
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
// transaction needs it (MergeGroups and the group deletes do; UpdateGroup and
// the mass edit do not), then the tree lock, then model rows. Transactions that never take the
// user-management lock (UpdateGroup, the mass edit) take the tree lock as
// their first operation.
//
// "First operation" holds only for a transaction the operation opens itself.
// Nested inside one the caller opened, UpdateGroup's ctx.db.Transaction is a
// savepoint, and its tree lock (DeleteGroup's user-management lock likewise)
// is requested after whatever rows the outer transaction has already written.
// The outer transaction must therefore take the locks itself, up front:
// lockAheadOfNestedGroupMutations. Such outer transactions are opened by
// runBoundTransaction: a plugin's mah.db.transaction (#187), and a note app's
// creation (CreateNoteApp), whose plugin hooks may move or delete a group
// inside it.
func (ctx *MahresourcesContext) lockGroupTreeMutation(tx *gorm.DB) error {
	if ctx.Config.DbType == constants.DbTypePosgres {
		return tx.Exec("SELECT pg_advisory_xact_lock(?)", groupTreeAdvisoryLockKey).Error
	}
	return nil
}

// pluginTransactionLockWait bounds how long a plugin transaction waits for
// the advisory locks it takes up front (see lockAheadOfNestedGroupMutations).
// A merge or bulk delete holds them for its whole transaction, which can run
// for minutes; an unbounded wait would park every plugin transaction that
// arrives meanwhile on a pooled connection. A variable so tests can shorten it.
var pluginTransactionLockWait = 5 * time.Second

// ErrPluginTransactionBusy is returned when a plugin transaction gave up
// waiting for those locks. Nothing ran and nothing was written, so the plugin
// may try again.
var ErrPluginTransactionBusy = errors.New("plugin transaction not started: a group or account change is in progress; try again")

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
//
// The wait for the two locks is bounded by pluginTransactionLockWait and
// reported as ErrPluginTransactionBusy. The bound is set with set_config(...,
// true), the SET LOCAL form, and the previous value is put back once both
// locks are held, so the body's own lock waits keep whatever the session had.
// In a nested transaction (a savepoint) both locks are already held by this
// connection and the requests return at once.
func (ctx *MahresourcesContext) lockAheadOfNestedGroupMutations(tx *gorm.DB) error {
	if ctx.Config.DbType != constants.DbTypePosgres {
		return nil
	}
	err := withBoundedLockWait(tx, pluginTransactionLockWait, func() error {
		if err := ctx.lockUserManagementMutation(tx); err != nil {
			return err
		}
		return ctx.lockGroupTreeMutation(tx)
	})
	if isLockContentionError(err) {
		return fmt.Errorf("%w (waited %v)", ErrPluginTransactionBusy, pluginTransactionLockWait)
	}
	return err
}

// withBoundedLockWait runs take, a sequence of Postgres lock requests, with
// lock_timeout set to wait for this transaction only (set_config(..., true),
// the SET LOCAL form), and puts the previous value back once take has
// returned, so the transaction's later statements keep the session's own lock
// wait. A request that gave up fails with lock_timeout's error
// (isLockContentionError).
func withBoundedLockWait(tx *gorm.DB, wait time.Duration, take func() error) error {
	var previous string
	if err := tx.Raw("SELECT current_setting('lock_timeout')").Scan(&previous).Error; err != nil {
		return err
	}
	milliseconds := wait.Milliseconds()
	if milliseconds < 1 {
		milliseconds = 1
	}
	if err := tx.Exec("SELECT set_config('lock_timeout', ?, true)", fmt.Sprintf("%dms", milliseconds)).Error; err != nil {
		return err
	}
	if err := take(); err != nil {
		return err
	}
	return tx.Exec("SELECT set_config('lock_timeout', ?, true)", previous).Error
}

// groupTreeLockWait bounds how long an interactive group owner change (an
// UpdateGroup that moves the group, the mass edit's owner op, a note or
// resource save that changes the owner) waits for the tree lock; EditResource
// waits this long per attempt of withResourceSeriesRetry. A group delete or
// merge holds that lock for its whole transaction, which can run for minutes;
// the request answers ErrGroupTreeBusy instead of hanging. A variable so tests
// can shorten it.
var groupTreeLockWait = 5 * time.Second

// ErrGroupTreeBusy is returned when an interactive owner change (of a group,
// note or resource) gave up waiting for the tree lock. The write itself made no
// change. A before-hook that already ran is not undone: hooks run outside the
// write's transaction, as for any other refusal.
var ErrGroupTreeBusy = errors.New("another group move, merge or delete is in progress; try again")

// lockGroupTreeMutationBounded is lockGroupTreeMutation with the wait bounded
// by groupTreeLockWait. As in lockAheadOfNestedGroupMutations, the bound is
// set with set_config(..., true) and the previous value is put back once the
// lock is held, so the rest of the transaction keeps the session's lock wait.
// Nested inside a plugin transaction, which took the lock up front, the
// request returns at once.
func (ctx *MahresourcesContext) lockGroupTreeMutationBounded(tx *gorm.DB) error {
	if ctx.Config.DbType != constants.DbTypePosgres {
		return nil
	}
	err := withBoundedLockWait(tx, groupTreeLockWait, func() error { return ctx.lockGroupTreeMutation(tx) })
	if isLockContentionError(err) {
		return fmt.Errorf("%w (waited %v)", ErrGroupTreeBusy, groupTreeLockWait)
	}
	return err
}

// lockGroupTreeShared takes the tree lock in shared mode, for a write that
// places a note or a resource in a group (an owner set or clear) without
// changing the tree. Whether the placement is allowed depends on where the
// group sits, so it must not interleave with a re-parent or a group delete or
// merge, which hold the lock exclusively. Placements do not conflict with each
// other, so they do not serialise against one another. The same ordering rule
// applies: take it before any row lock. internal/arch/group_tree_lock_test.go
// pins the writers.
func (ctx *MahresourcesContext) lockGroupTreeShared(tx *gorm.DB) error {
	if ctx.Config.DbType == constants.DbTypePosgres {
		return tx.Exec("SELECT pg_advisory_xact_lock_shared(?)", groupTreeAdvisoryLockKey).Error
	}
	return nil
}

// lockGroupTreeSharedBounded is lockGroupTreeShared with the wait bounded by
// groupTreeLockWait and reported as ErrGroupTreeBusy, for interactive note and
// resource owner changes. Nested inside a plugin transaction, which took the
// exclusive lock up front, the request returns at once.
func (ctx *MahresourcesContext) lockGroupTreeSharedBounded(tx *gorm.DB) error {
	if ctx.Config.DbType != constants.DbTypePosgres {
		return nil
	}
	err := withBoundedLockWait(tx, groupTreeLockWait, func() error { return ctx.lockGroupTreeShared(tx) })
	if isLockContentionError(err) {
		return fmt.Errorf("%w (waited %v)", ErrGroupTreeBusy, groupTreeLockWait)
	}
	return err
}
