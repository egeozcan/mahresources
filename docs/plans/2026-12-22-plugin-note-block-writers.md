# mah.db writers for note blocks

Branch `claude/brave-wozniak-dhrttp`. A plugin could read a note's blocks (`mah.db.get_note(id).blocks`) but not write them, so a plugin page could show a Todos block and not tick it. The family-hub plugin needs this for one shared shopping list.

## Success criterion

A plugin with `db:write` can add, change and delete a block of any type. Everything the `/v1/note/block` routes enforce holds for it: a group-limited account reaches only blocks of notes in its subtree, a guest writes nothing, the block type validates content and state, and a refused write stores nothing, inside `mah.db.transaction` too. A document read from a block can be changed and handed back without losing its empty arrays.

## Decisions

- [x] **Three functions:** `create_note_block(note_id, opts)`, `update_note_block(id, opts)`, `delete_note_block(id)`, named and shaped like the other writers. Update is partial over `content` and `state` and replaces the one it is given, as the REST routes do. No reorder: nobody needs it yet.
- [x] **They call `CreateBlock`, `UpdateBlockContent`, `UpdateBlockState` and `DeleteBlock`**, so scope, validation, description sync and the share rules are not written twice. The adapter adds `requireWriteRole`, as every plugin writer does.
- [x] **Content and state given together are one transaction**, a savepoint inside `mah.db.transaction`.
- [x] **Arrays read from a block carry `mah.json.array`'s marker.** An emptied list would otherwise go back as `{}`, which `todos` refuses and a block type without a schema would store.
- [x] **An options table past the conversion budget is refused** by every `(id, opts)` writer. The conversion truncated silently, and a truncated `content` would have replaced the whole one.
- [x] **No new capability, route or MCP tool.** `db:write` covers it. The template preview's API is an allow-list and refuses the writers by default.

## Verification

- [x] `application_context/plugin_db_note_blocks_test.go`: round trip, defaults, partial update, both-or-neither, commit and rollback through real Lua on the server's SQLite driver, a guest, an account limited to one subtree.
- [x] `plugin_system/db_api_note_blocks_test.go`: arguments, the array marker, the budget refusal. The capability grant tests list the new functions.
- [x] Go suites on SQLite.
- [x] The plugin's own suite drives the functions on a running server.

## Review

Known limit, documented in `plugin-lua-api.md`: a JSON `null` reads as `nil` in Lua, so an array with a null between other values does not survive the round trip. `update_note_block` takes `content` and `state` separately, so a plugin need not write back the one it did not change.

Not run on Postgres: the writers add no locking and no SQL of their own.
