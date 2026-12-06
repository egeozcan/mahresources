# Fork a resource version

Create a new Resource from one version of an existing Resource. The original is
not changed.

## Decisions (confirmed with the user)

- The fork starts with a single v1 holding the chosen version's file. Its comment
  is `Forked from resource #<id> version <n>`.
- The file is shared, not copied. `countHashReferences` already counts every
  resource and version row per hash and storage location, so deleting either side
  keeps the file while the other still points at it. The fork never goes through
  `AddResource`, whose hash dedup would merge it back into the source.
- Copied from the source: name, description, meta (effective), original
  name/location, category, content category, resource category, owner, tags,
  groups, notes. Not copied: Series membership (`OwnMeta` is `{}`, `SeriesID`
  nil), previews and custom thumbnails, image hashes (the hash worker recomputes
  them).
- Surfaces: `POST /v1/resource/version/fork`, a Fork button per version row on
  the resource page, `mr resource version-fork`, `mah.db.fork_resource_version`.

## Behavior

- Inputs: `resourceId`, `versionId`. A version of another resource is a 400
  (`version does not belong to this resource`), a missing or out-of-scope version
  or resource a 404.
- Fires `before_resource_create` (may rewrite name, description, meta; an error
  aborts) and `after_resource_create`, logs a create, syncs description mentions,
  invalidates the resource search cache, queues hashing (and video thumbnailing).
- Scope: the source must be visible. Groups and notes the caller cannot see are
  dropped, because they are preloaded through the scoped handle; the scope create
  callback checks the owner.
- Role: `capWrite` by path (guest refused). The plugin adapter calls
  `requireWriteRole`.
- Concurrency: the per-hash upload lock is held from re-reading the version to the
  commit, so a concurrent delete of the last other reference either sees the fork
  row or commits first, in which case the re-read finds the version gone and the
  fork fails with 404.
- The plugin function refuses inside `mah.db.transaction`, like
  `create_resource_from_data`, because it runs hooks and its own transaction.
- MCP: `forkVersion` is `mutating` (it creates, deletes nothing).
- HTML form post redirects to the new resource.

## Verification

- [x] Go tests in `application_context`: fields copied, original unchanged, v1
  comment, series not copied, wrong resource, shared file survives deleting the
  source, scoped principal drops out-of-scope groups.
- [x] API test: JSON response, HTML redirect, guest 403.
- [x] Plugin test: adapter role guard, Lua registration.
- [x] E2E browser: Fork button lands on the new resource. CLI E2E: `version-fork`.
- [x] Full Go suite, E2E browser + CLI, Postgres Go + E2E.

## Review

Built as planned. One review round (pi, gpt-6.2-sol:high) changed four things:

- The version re-check moved inside the write transaction, row-locked on
  Postgres and matched against the resource as well as the id. A merge moves a
  loser's versions to the winner without changing their ids, so an id-only check
  could fork a version that now belongs to a resource the caller may not see.
- `versionErrorStatus` maps a `before_resource_create` veto to 400, as
  `statusCodeForError` does.
- `mr resource version-fork --quiet` prints only the new id; the help's output
  shape names `currentVersionId`, the actual JSON key.
- The plugin refusal states the real reason: inside `mah.db.transaction` the
  fork's commit is a savepoint, so the per-file lock would end before the row is
  visible.

Not addressed: two server processes sharing one database and storage. The
per-hash lock is process-local throughout the upload and delete paths, and this
feature does not change that.

The first CLI E2E version left its forks behind, and a later describe's upload
of the same document then hit a 409. Master's copy of the spec passed 3/3, which
pinned it on the new test; it now deletes them.

Results: Go unit (SQLite) green; E2E browser + CLI 3137 passed; Postgres Go
green; Postgres E2E has three failures, all in saved Queries. Two (the `mr query`
doctests and the Queries viewport sweep) fail the same way on master f2e25cd9.
The third (Query delete) timed out on `page.goto` under load and passes alone.
