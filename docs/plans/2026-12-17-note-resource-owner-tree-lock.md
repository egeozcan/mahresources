# Note and resource owner changes take the group tree lock

Branch `fix/note-resource-owner-tree-lock`. Follow-up to #222 (review item R3-1): note and resource owner changes took no group tree lock, so on Postgres a scoped owner change could validate its target group against the tree before an admin's move or delete of that group committed, and land after it.

## Success criterion

A group-limited account's note or resource owner change, started while an admin's move of group B out of its subtree (or delete of B) is in flight, waits for that change to commit and is then refused, leaving the note or resource where it was. A save that keeps the owner takes no lock and does not wait behind a long delete or merge. Each writer is pinned by an arch test.

## Decisions

- [x] **Shared mode.** Note and resource owner changes take the tree lock with `pg_advisory_xact_lock_shared` (`lockGroupTreeShared`, `lockGroupTreeSharedBounded`). They do not change the tree; they need it to hold still. Exclusive mode would serialise every owner-changing note and resource write against every other one. Group re-parents, merges, deletes and the import keep the exclusive lock. A plugin transaction takes the exclusive lock up front, so a nested shared request returns at once.
- [x] **Same pattern as `UpdateGroup`.** The lock is taken only when the owner changes (a clear included, a create with an owner included), before any row lock. The stored owner is read with a raw select, read again under the lock, and the allow-list is re-derived (`rescopeTx`) after it. Interactive writers use the bounded wait (5 s, then `ErrGroupTreeBusy`, 503).
- [x] **A save that keeps the owner writes no owner column.** It took no lock, so writing back the owner it read would undo a group delete's re-own that committed while the save waited on the row (with the foreign key, the save failed instead). `CreateOrUpdateNote` and `EditResource` omit `OwnerId` then; `EditResource` also omits it on a patch that does not name the owner.
- [x] **Writers covered:** `CreateOrUpdateNote` (create and update; the plugin note writers and note apps call it), `EditResource` (the plugin resource writers call it), and the mass edit's note and resource owner op.
- [x] **Not covered, on purpose:** resource creates (upload, local and remote add, version fork, crop and other derived resources) place a new row by the request snapshot, as `CreateGroup` does for a new group, which `authentication-and-roles.md` accepts; a lock without a re-derived allow-list would buy nothing there. Group import's note and resource GUID merge is admin-only (refused to group-limited principals at the route).

## Verification

- [x] Tests first. `TestScopedOwnerChangeQueuedBehindGroupChange_Postgres` (5 writers × move and delete), `TestNoteAndResourceEditsDoNotQueueBehindTheTreeLock_Postgres` and `TestOwnerKeepingSaveDoesNotUndoAConcurrentReown_Postgres` failed before the fix and pass after it. `TestNoteAndResourceOwnerChangesShareTheTreeLock_Postgres` guards the shared mode.
- [x] `TestStaleScopeCannotPlaceContentInARevokedGroup` (SQLite) and its `_Postgres` twin: a stale binding cannot place content in a group moved out or deleted. Already true on SQLite; kept as a regression guard.
- [x] `TestNoteAndResourceOwnerWritersTakeTheTreeLock` (`internal/arch`): fails on master's code with one message per writer.
- [x] Full suites: Go on SQLite and Postgres, browser and CLI E2E.

## Review

See the PR.
