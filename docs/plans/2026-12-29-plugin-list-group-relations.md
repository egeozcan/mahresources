# Let plugins read group relations

A plugin can create, change and delete group relations (`mah.db.create_group_relation`
and its siblings) but has no way to read them: no list, no getter, and MRQL does not
traverse relations. The Family hub plugin needs them to show and manage who belongs to
whom.

## What it does

`mah.db.list_group_relations(filter)` under `db:read`. Filters, combined with AND:
`group_id` (either end), `from_group_id`, `to_group_id`, `relation_type_id` (the key a
row has), `relation_types` (a list of ids), `limit` (20, at most 100), `offset`. Rows
have the shape the relation writers return, ordered by id.

## Rules it keeps

- A relation is listed only when both ends are visible: `scopeRelationQuery`, the rule
  `GetRelations` has. A confined caller learns nothing from a filter on a foreign id.
- Ids are checked at the Lua boundary: `group_id` and `relation_types` join the key
  lists that raise on a value that is no id. `0` and an empty list mean "not given", as
  in every other listing.
- The statement stays under the engine's bind ceiling for any number of types, counted
  together with the subtree of the caller.
- Read-only for the model preview's allow-list. No REST route, so no MCP safety class.

## Not part of this

A getter by id and a count (nothing needs them), and new parameters for
`GET /v1/relations`.

## Steps

- [x] 1. Failing tests: filters, paging, subtree, guards, capability split; Postgres variants.
- [x] 2. The listing and its registration.
- [x] 3. Docs in `plugin-lua-api.md`.
- [x] 4. Go, CLI and browser suites; Postgres.

## Review

Done as planned, with one addition: `relation_type_id`, so that the keys of a row can be used as
filters. Without it a plugin that passed one got every relation, silently.

The list of types and the subtree of the caller, which is bound twice, are counted together.
A test on both engines has 14,000 groups and 8,000 types, each of which fits a statement alone.

Known limits, the same as in the other plugin listings:

- An `offset` above 10,000 is read as 10,000, so a plugin that pages further gets that page
  again. The docs say to stop there.
- A list of more than 100,000 ids is cut off.

Suites: Postgres, staticcheck, gofmt, and all browser and CLI specs pass. One browser spec
(`resource-reduction.spec.ts`, an aborted page load) needed its retry.
