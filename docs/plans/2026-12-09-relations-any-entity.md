# [relations] on any entity: list linked entities, not only typed group relations

Status: approved 2026-12-09 (group default stays typed; the current item is `[using id-item]`). Built on `feat/relations-any-entity`, base `master` e0bf4a89.

## Problem

`[relations]` lists only typed group-to-group relations (`GroupRelation`). On a resource or note
it renders `<!-- relations: only groups have relations -->`. Template authors, and the template
generator most of all, reach for `[relations]` to list "related entities": a resource's notes
and groups, or a note's resources. They get a comment.

There is no good alternative today:

- `[mrql]` relation fields (`groups`, `notes`, `resources`) match by name, not id, and a template
  cannot put the current entity's id into a query. "Notes linked to this resource" can only be
  written `type = note AND resources = "<this name>"`, which breaks on duplicate or renamed names.
- `[property path="Notes.0.Name"]` reads only what the page preloaded, and cannot loop.
- `[using rel="owner"][relations][/using]` (what the docs recommend) lists the owner group's typed
  relations, which is not what the author asked for.

## Goal

`[relations]` lists what the current entity is linked to, on any entity type, and the docs
every author and the generator reads say exactly what it lists and what it does not.

## Design

### Kinds of link

A new `kind` attribute picks what is listed:

| kind | group carrier | resource carrier | note carrier | junction |
|---|---|---|---|---|
| `typed` | typed relations (today's behavior) | comment | comment | `group_relations` |
| `groups` | related groups | groups it is in | groups it is in | `group_related_groups` / `groups_related_resources` / `groups_related_notes` |
| `resources` | related resources | comment | linked resources | `groups_related_resources` / `resource_notes` |
| `notes` | related notes | linked notes | comment | `groups_related_notes` / `resource_notes` |
| `links` | groups, resources, notes runs | groups, notes runs | groups, resources runs | all of the above |

Default: `typed` on a group (existing templates render the same output), `links` on a resource
or note. A kind the carrier type does not have renders a comment, as `[relations]` on a resource
does today.

Ownership (owner, children, own resources/notes) is not a link and stays out. `[using rel="owner"]`
and `[mrql scope="entity"]` cover it, and the docs say so.

### Direction

`direction` keeps its meaning for `typed` and for group-to-group links (`group_related_groups`
is one-way: `in` lists the groups that list this one). Every other junction is undirected, and
`direction="in"` there lists the same rows as `out`. That is documented, not an error.

### Output

The same nested lists. Each kind is one run labelled "Groups", "Resources" or "Notes" (typed runs
keep the type name). Each entry links to `/group?id=`, `/resource?id=` or `/note?id=` with the
far entity's category, resource category or note type in parentheses.

### [item] fields in a block body

New, on every entry: `Kind` (`typed`, `groups`, `resources`, `notes`), `EntityType`
(`group`/`resource`/`note`), `EntityID`, `EntityName`, `EntityURL`, `EntityCategory`, and on demand
`EntityDescription` and `EntityMeta`.

Kept: `Name`, `Description`, `Type`, `Direction` on every entry (empty `Name`/`Description` on a
link; `Type` is the run label). The `Group*` fields stay on every entry whose far end is a group,
so existing templates keep working.

`EntityDescription`/`EntityMeta` on a link entry come from the same statement as the row (the
query already reads the far entity's table), so they cost no extra unit. On a typed entry they
keep today's second, by-primary-key query, triggered by either the `Group*` or `Entity*` names.

### Scope and visibility

The read goes through the far entity's model joined to the junction
(`db.Model(&models.Note{}).Joins("JOIN resource_notes ...")`), and `Find` runs the scope callback,
so a group-confined viewer never sees a far entity outside the subtree, and hidden rows are
filtered before `LIMIT`. The carrier's own visibility is checked first, as today. A binding that
cannot confine (MRQL-only principal) is `ErrRelationsUnavailable`, as today.

### Cost

One statement per kind listed, each one unit of the page query budget. `links` on a resource
costs two units. `limit` caps the total across runs; each statement asks for at most `limit`
rows, and the runs are cut to `limit` overall in run order. An identical `[relations]` repeated
on a page is free, as today.

### The current item

Inside an `[each]` or `[relations]` body, shortcodes read the carrier, not the element. A
`[relations]` there lists the carrier's links again. To list the element's links:

- `[using]` gains `id-item="<path>"`: the target id from the current `[each]`/`[relations]`
  element (`id-item="EntityID"` in a `[relations]` body, `id-item="id"` for an `[each]` element
  that stores ids). `type` is required as with `id`, except in a `[relations]` body where
  `type-item="EntityType"` reads it from the element. Inside the switched body every shortcode,
  `[relations]` included, reads the element's entity.
- It binds only where `[item]` binds (top level of the item branch, before `[else]`), and
  elsewhere renders the `[else]` branch with a lint warning. Implementation: `[using]` with
  `id-item` is resolved by the `[each]`/`[relations]` splice step, the way `[inspect]` already
  is, so no new context channel is needed.

Example:

```
[relations kind="notes"]
  [using type="note" id-item="EntityID"]
    <h4>[link][property path="Name"][/link]</h4>
    [relations kind="resources" limit="5"]
  [/using]
[/relations]
```

Each `[using]` costs one query, as today; a `[relations]` inside it its own units. The page
budget bounds the fan-out.

## Docs (the part the generator reads)

- `shortcodes/builtin_docs.go` `[relations]` entry: rewritten to lead with "what this entity is
  linked to" and the kind table; `[using]` entry gains `id-item`/`type-item`. This is the source
  for the generator's system prompt, the generation-run tools, the docs API and the reference
  panels, so one edit reaches all of them.
- `docs-site/docs/features/shortcodes.md` `[relations]` and `[using]` sections.
- `.claude/skills/mahresources-category-designer/references/shortcodes.md` and `SKILL.md`: remove
  "only groups have relations; wrap in [using rel=owner]", add a "which shortcode lists related
  things" decision line: `[relations]` for links of this entity, `[using]` for one related entity,
  `[mrql]` for searches, rollups and ownership.
- Reference panels on `createResourceCategory.tpl` / `createNoteType.tpl`: replace the
  `[using rel="owner"][relations][/using]` example with `[relations]`.
- `builtin_docs_consistency_test.go` and the lint tests follow.

## Verification (red first)

1. `shortcodes/relations_handler_test.go`: kind parsing, defaults per carrier, comment for an
   impossible kind, run labels, item fields, limit across runs, direction ignored on undirected
   junctions.
2. `application_context` tests, SQLite and Postgres: each junction lists the right rows; a
   confined principal sees only in-subtree far entities and hidden rows do not displace visible
   ones under `limit`; an invisible carrier runs no statement; budget units per kind.
3. `[using id-item]`: binds in `[each]` and `[relations]` bodies, falls to `[else]` outside, lint
   warning.
4. E2E: a resource category template with `[relations]` shows the resource's notes and groups as
   links; a note type shows resources; a group template with `kind="links"`; a guest confined to
   a subtree does not see an out-of-subtree linked note. Accessibility check on the rendered lists.
5. Full suites before and after: Go unit, E2E browser + CLI, Postgres.

## Decisions

1. A group's default stays `typed`, so existing group templates render the same output.
2. The current item is reached with `[using id-item]` (and `type-item`), not a `[relations of=]`.

## Changes made while building

- `[relations]` nested inside a `[relations]` body: a closing tag pairs with the nearest opener of its
  name, so an inline inner `[relations]` takes the outer closer. A block whose item branch is empty now
  renders the default list (keeping `[else]`), and the docs say to nest it as `[relations kind="x"][/relations]`.
- `type=` with a link kind (explicit, or the `links` default on a resource or note) is an error marker
  and a lint error, rather than silently ignored.
- `group_related_groups(related_group_id)` had no index; it is added to the concurrently built
  incoming-relation indexes, so `kind="groups" direction="in"` searches by index. A plan test pins an
  index search for every carrier, kind and direction.
- `newMassEditPGContext` inserted resource category 1 without advancing its sequence, so a Postgres test
  creating a resource category collided; the harness now advances it.
- The docs-site per-card cost note claimed "at most 50 cards"; `?pageSize=` and the resources simple
  view go to 200. Corrected.

## Checklist

- [x] Handler: kinds, defaults, runs, limit across runs, item fields, empty-branch block, error markers.
- [x] `[using id-item]` / `type-item`, bound by the `[each]`/`[relations]` splice.
- [x] Data layer: one scoped statement per kind, carrier check, details in the same statement.
- [x] Lint: kind, type with a link kind, unbound id-item, type/type-item misuse.
- [x] Docs: `BuiltinDocs()` (generator, run tools, docs API, panels), docs-site, category-designer skill,
      the three reference panels.
- [x] Tests: shortcodes unit, application_context SQLite + Postgres, E2E.
