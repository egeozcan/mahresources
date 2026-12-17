# Note and resource owner changes take the group tree lock

Branch `fix/note-resource-owner-tree-lock`. Follow-up to #222 (review item R3-1): note and resource owner changes took no group tree lock, so on Postgres a scoped owner change could validate its target group against the tree before an admin's move or delete of that group committed, and land after it.

## Success criterion

A group-limited account's note or resource owner change, started while an admin's move of group B out of its subtree (or delete of B) is in flight, waits for that change to commit and is then refused, leaving the note or resource where it was. A save that keeps the owner takes no lock and does not wait behind a long delete or merge. Each writer is pinned by an arch test.

## Decisions

- [x] **Shared mode.** Note and resource owner changes take the tree lock with `pg_advisory_xact_lock_shared` (`lockGroupTreeShared`, `lockGroupTreeSharedBounded`). They do not change the tree; they need it to hold still. Exclusive mode would serialise every owner-changing note and resource write against every other one. Group re-parents, merges, deletes and the import keep the exclusive lock. A plugin transaction takes the exclusive lock up front, so a nested shared request returns at once.
- [x] **Same pattern as `UpdateGroup`.** `CreateOrUpdateNote` and `EditResource` take the lock only when the owner changes (a clear included, a create with an owner included), before any row lock. The stored owner is first read with a raw select in `CreateOrUpdateNote` and through the caller's scope in `EditResource` (so a hidden resource answers like a missing one), read again raw under the lock, and the allow-list is re-derived (`rescopeTx`) after it. The mass edit's note and resource owner op, like its group owner op, takes the lock whenever an owner op is given, whether or not any target's owner changes, because the op is an explicit placement request. Its target ids are chosen before its transaction and checked again under the lock (existence, visibility, dependencies). Interactive writers use the bounded wait (5 s, then `ErrGroupTreeBusy`; for `EditResource`, per attempt of its series retry).
- [x] **A save that keeps the owner writes no owner column.** It took no lock, so writing back the owner it read would undo a group delete's re-own that committed while the save waited on the row (with the foreign key, the save failed instead). `CreateOrUpdateNote` and `EditResource` omit `OwnerId` then; `EditResource` also omits it on a patch that does not name the owner.
- [x] **The new owner is checked again under the lock for every account.** A group deleted while the write waited is gone for an admin too, and Postgres migrates without foreign keys, so an unscoped note save would otherwise write an `owner_id` that points at nothing (`EditResource` and the mass edit already checked every account).
- [x] **`ErrGroupTreeBusy` answers 503 to JSON clients** of the group and note form handlers (`ownerFormErrorStatus`; the group handler answered 400 since #222), and on note app creation (`ownerCreateError`, which answered 500). An HTML form post to the group or note handler gets the usual redirect back to the form with the message: `HandleFormErrorWithStatus` uses the status only for non-HTML and `.json` requests. A scoped resource owner clear is refused (403) before the lock, not after waiting for it.
- [x] **Writers covered:** `CreateOrUpdateNote` (create and update; the plugin note writers and note apps call it), `EditResource` (the plugin resource writers call it), and the mass edit's note and resource owner op.
- [x] **Not covered, on purpose:** resource creates (upload, local and remote add, version fork, crop and other derived resources) place a new row by the request snapshot, as `CreateGroup` does for a new group, which `authentication-and-roles.md` accepts; a lock without a re-derived allow-list would buy nothing there. Group import's note and resource GUID merge is admin-only (refused to group-limited principals at the route).

## Verification

- [x] Tests first. `TestScopedOwnerChangeQueuedBehindGroupChange_Postgres` (5 writers × move and delete), `TestUnscopedOwnerChangeQueuedBehindGroupDelete_Postgres` (note create and update failed before the under-lock check), `TestNoteAndResourceEditsDoNotQueueBehindTheTreeLock_Postgres` and `TestOwnerKeepingSaveDoesNotUndoAConcurrentReown_Postgres` failed before the fix and pass after it. `TestNoteAndResourceOwnerChangesShareTheTreeLock_Postgres` guards the shared mode.
- [x] `TestStaleScopeCannotPlaceContentInARevokedGroup` (SQLite) and its `_Postgres` twin: a stale binding cannot place content in a group moved out or deleted. Already true on SQLite; kept as a regression guard.
- [x] `TestNoteAndResourceOwnerWritersTakeTheTreeLock` (`internal/arch`): fails on master's code with one message per writer.
- [x] Full suites: Go on SQLite and Postgres, browser and CLI E2E.

## Review

One independent review (Code Reviewer agent) of the first commit. No blocking findings; lock ordering checked on every path, including nested plugin transactions and note apps. Acted on: the unscoped dangling owner (fixed, with a test), the note app 500 for `ErrGroupTreeBusy` (503 now), and the scoped resource clear that waited for the lock before its 403.

Deferred:

- Note app creation (`CreateNoteApp`) holds the shared lock for its outer transaction while `after_note_create` and the dedicated group's hooks run. A hook that moves, merges or deletes a group through `mah.db` waits on a lock its own caller holds: an update gives up after 5 s, a delete or merge waits until the hook's timeout. It needs a plugin that does that from those hooks.
- The resource edit form answers HTML clients through `HandleFormError` (a redirect), so a client that accepts HTML does not see the 503; JSON clients do (`errorStatusCode`). The group and note forms behave the same way for HTML clients (see the decision above).
- The resource half of `TestOwnerKeepingSaveDoesNotUndoAConcurrentReown_Postgres` also passes without the `Omit`: `EditResource` re-reads the row under its series lock, so the write-back already carries the new owner. The `Omit` is a second guard there.
