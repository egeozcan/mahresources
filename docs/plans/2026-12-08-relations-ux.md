# Relations UX: read relations as sentences, act on them where you see them

Branch `feat/relations-ux`, worktree `../mahresources-relations-ux`, base `master` 1cc0a266.
Plan v8 (approved: consistency 9.0, UI/UX 9.0). Review rounds and what each changed are in "Review log".

## Problem

Observed on a seeded instance: types `works at`/`employs`, `contributes to`/`has contributor`,
`sponsors`/`sponsored by` (each with a reverse type) and one-way `knows`; six relations of the
reverse-typed kinds and two `knows` relations. Screenshots are in the review packet.

Group relations (`GroupRelation`, typed by `GroupRelationType`) are sentences: *Alice Moreau works
at Acme Robotics*. No surface shows them that way.

1. **Group page.** The Relations section holds two `seeAll` panels, "Relations" and "Reverse
   Relations", each a grid of group cards (avatar, timestamps, category chip). The type is a small
   violet badge under the far group's name; it links to the relation, not the type. An incoming
   card ("Cara Lindqvist · knows") does not say who knows whom and never shows the relation's
   description (`group.tpl` prints it only when `!reverse`). A card is about 190 px tall. Each
   panel has an Add button that prefills one direction.
2. **Mirrored pairs show twice.** When a type has a reverse type, `AddRelation` also inserts the
   row (To → From, reverse type) with an empty Name and Description. Alice's page lists *works at →
   Acme Robotics* under Relations and *Acme Robotics · employs* under Reverse Relations: one fact,
   two cards. `/relations` shows 14 cards for the 8 facts (6 pairs and 2 one-way rows), each auto
   row headed by the placeholder "Relation".
3. **No Edit or Delete where relations are listed.** The detail page has title-bar Edit and Delete
   and inline name/description editing; the group page and `/relations` have neither. The delete
   handler already honours `?redirect=` (finding 137 comment in `relation_api_handlers.go`), but no
   template uses it.
4. **The create form is in the wrong order and its pickers do not narrow.** Name and Description
   come first, then Type, From Group, To Group. The declared cross-filters never filtered
   (`selectorFormParameters.js` doc comment; `docs/plans/archive/2026-07-26-headless-selector-todo.md`
   §"Follow-up: make relation cross-filtering actually filter"; `docs/todo.md` finding 65, picker
   half). Nothing says a reverse row will be created.
5. **The edit form has no context**: Name and Description only.
6. **A failed edit from a browser opens the create form**: the HTML error branch of
   `GetAddRelationHandler` redirects to `/relation/new?...` for edits too, dropping `ID`.
7. **The detail page repeats itself.** A named relation shows its Name as h1 and again as h2; an
   unnamed one shows h1 "Relation from X to Y" and the placeholder h2 "Relation". Both group cards
   wear the same type badge, linking to the page itself. The type page and the reverse row are not
   reachable. (The unnamed h1 stays, see Design 2; the h2 below it becomes the typed sentence with
   links, which the h1 does not carry.)
8. **Relation type pages hide the type's shape.** The list shows name and description, not
   `Person → Company`. The detail "Category Flow" panel has a 9 px triangle and a bold "Reverse:"
   label, no relation count, no way to add a relation of the type. "Reverse Relation Name" on the
   create form is unexplained, and Description sits between Name and the categories.

## Goals

- Every relation surface shows a relation as a sentence in reading order, From, type, To; arrows
  always point From → To.
- On the group page a mirrored pair is one row.
- Every listed row has a Details link; editors can Edit and Delete from the row. On the group page
  they come back to the opened panel or the edited row; on `/relations` they come back to the same
  filtered page.
- The create form is in sentence order and its pickers narrow each other.

**Deferred to a follow-up plan**: a live create-form preview ("Creates X, and its reverse Y"),
client-side detection of a stale Type after a group changes, type options decorated with their
categories, and post-action notices. v3 specified the preview and notices; each drew a cluster of
findings (prefill replay, layout roles, token redirects, a new route's scope). The app has no
post-redirect notice pattern to reuse. Until then a stale or mismatched selection is caught by the
server on Save, and the existing error round-trip keeps every field and shows `relationEndpoints`'
message, which names each mismatched group, its side, the relation type and the category the type
requires for that side ("category mismatch: …"), or says both groups and the type must have
categories assigned when one has none. The
follow-up's first items are type options decorated with their categories (same-named types are
indistinguishable when Type is picked first) and stale-type detection; see "Follow-ups".

**Out of scope**: syncing Name/Description between a row and its reverse row; changing the type or
groups of an existing relation; new `/relations` filters; changes to `DeleteRelationship` (its
reverse delete is a separate statement whose error is ignored, pre-existing); `/v1/...` payloads;
the CLI; MRQL; `[relations]`; group compare; title-bar actions, which stay visible to every role
as today (the server refuses non-editors); `listEmpty.tpl` links; legacy relations with a nil
endpoint on the detail page (the provider dereferences them today; unchanged).

## Rules

### R1. Reverse row

For a relation S (A → B, type T) with `T.BackRelationId` set, S's **reverse row** is the row with
`from_group_id = B`, `to_group_id = A`, `relation_type_id = T.BackRelationId`. `DeleteRelationship(S)`
issues a delete for exactly that key before deleting S. `unique_rel` makes the key match at most
one row. The rule is directional (defined by S's type only), and the UI never claims the reverse
row points back. Two types may share one back type, so one row can be the reverse row of more than
one relation; deleting either relation then also deletes that shared row (existing behaviour).

**Lookup.** `GetRelationReverses(subjects []*models.GroupRelation) (map[uint]*models.GroupRelation,
error)` in `relation_context.go`, keyed by subject ID:
- It needs each subject's `RelationType.BackRelationId`; subjects whose type is not preloaded are
  given one `Find` for their types first.
- A subject is eligible when its From, To and type IDs are set and its type has a back type;
  others are skipped (absent from the map). Zero eligible subjects return an empty map without an
  edge query.
- Eligible subjects are queried in chunks of 50: one edge query per chunk, `WHERE (from_group_id =
  ? AND to_group_id = ? AND relation_type_id = ?) OR …` (at most 150 binds), with no subtree
  predicate, plus a preload of `RelationType`. Every caller passes at most 50 (page sizes and the
  detail page), so in practice one query runs.
- **Contract:** callers pass subjects they read through a scoped path (`GetRelation`,
  `GetRelations`). A returned row's endpoints are, by the query, exactly the subject's two
  endpoints swapped, so the method cannot reveal a group the caller has not already shown. This
  avoids `scopeRelationQuery`, whose subtree ID list would add binds proportional to the subtree
  (twice), which the `[relations]` shortcode loader also avoids. Tests pin that every returned row's
  endpoint set equals its subject's.
- Errors propagate; callers render the page error, never "no reverse row".
- Used by the detail page, the edit form and `/relations`. The group panel does not call it: both
  directions are already preloaded (R3).
- Rendering a reverse row's line reuses the subject's loaded endpoints in swapped order (with their
  categories), so the reverse row itself needs no group preloads.

### R2. Row subject

Each rendered row is built on one DB row, its **subject**. Every control targets the subject:
Details → `/relation?id=<subject>`, Edit → `/relation/edit?id=<subject>`, Delete → the subject
(which also deletes its reverse row, R1). The row's own Name and Description are the subject's.

### R3. Group panel model (`BuildRelationPanel`, pure Go in `server/template_handlers/template_filters`)

Inputs: the group G with its preloaded `Relationships` (G → X, with `ToGroup.Category`,
`RelationType`) and `BackRelations` (X → G, with `FromGroup.Category`, `RelationType`), both
confined to the principal's subtree by `GetGroup`; the flags `forward =
sc.Relations.ForwardRelations`, `reverse = sc.Relations.ReverseRelations`; limit 50. The near
endpoint of every row is G itself.

1. Skip rows whose far group or type is nil (FK cascades make this unexpected; the guard stops a
   nil dereference). Skipped rows are not counted.
2. **Reverse lookup (independent of the flags).** For every outgoing row S, its reverse row is
   searched in `BackRelations`; for every incoming row S (X → G, type T), its reverse key (G → X,
   `T.BackRelationId`) is searched in `Relationships`. The match is attached as `Reverse`. Each
   direction is indexed once in a map keyed by (far group ID, type ID) before matching, so the
   step is linear in the preloaded rows (which are not capped).
3. Outgoing = forward ? Relationships : ∅; Incoming = reverse ? BackRelations : ∅. Both sorted by
   type name, then far group name, then relation ID.
4. Outgoing renders its first 50 rows.
5. **Folding**, only when both flags are on: remove from Incoming every row that is the `Reverse`
   of a *rendered* Outgoing row (each removed row counted once in `Incoming.Paired`, even when two
   Outgoing rows share it). An incoming row whose own type points back while the outgoing row's
   type does not is not folded (R1 is directional). A reverse row whose outgoing subject is past
   the cap is not folded.
6. Incoming renders its first 50 remaining rows.
7. Per subsection: `Total` = rows after step 5; `Shown` = rendered rows. Panel `Count` =
   `Outgoing.Total + Incoming.Total`: the rows after folding and before the display caps. It is
   not a distinct-fact count: an asymmetric pair or a pair whose subject is past the cap still
   counts both rows.

With the seed data, Alice's page: Outgoing `Total 3` (Acme Robotics, Project Orion, Bob Tanaka),
Incoming raw 3, `Paired 2` (Acme's `employs`, Orion's `has contributor`), `Total 1` (Cara's
`knows`), panel `Count 4`.

### R4. Panel states

`State == "off"` hides the `<details>` (unchanged), and its open rule is unchanged (`open` /
`collapsed` force it; `default` opens it when either raw preload is non-empty). A page load whose
URL fragment is `#relations` or `#relation-<id>` opens it (R6).

| forward | reverse | Panel body |
|---|---|---|
| on | on | count line, Outgoing, Incoming |
| on | off | count line, Outgoing |
| off | on | count line, Incoming |
| off | off | "This category's section settings hide both relation lists." |

- Count line: "4 relations".
- Each enabled subsection's header holds its Add control (R5): "Add outgoing" → `/relation/new?
  FromGroupId=G&redirect=…`, "Add incoming" → `/relation/new?ToGroupId=G&redirect=…`, and "See all
  →" to `/relations?FromGroupId=G` / `?ToGroupId=G` when the subsection's raw list is non-empty.
  The list shows every DB row in that direction, including the paired ones.
- Subsection body when `Total == 0`: "No outgoing relations." / "No incoming relations.", or, when
  Incoming's rows were all paired, only the paired line below.
- Incoming with `Paired > 0` starts with "2 more incoming relations are paired with outgoing ones
  above." When `Shown < Total`, the subsection ends with the text "Showing 50 of N." (no second
  link; the header's "See all →" is the one per subsection).
- **Group without a category**: no Add controls; editors see "Relations connect groups that have a
  category." followed by an "Edit this group" link (`/group/edit?id=G`). Rows of an uncategorised
  group (legacy data) still render. Non-editors see neither.

### R5. Who sees the controls this plan adds

| Control | Shown when |
|---|---|
| Details, far-group link, reverse link, "See all" | always |
| Row Edit and Delete, "Add outgoing", "Add incoming", "Edit this group", "Edit reverse" (edit form), "Add relation of this type" (type page) | `not authEnabled or currentUser.CanEditorWrite` (the `menu.tpl` gate; relation and relation-type writes are editor-only in `authz_policy.go`) |
| Relation counts in the type Shape panel and the `/relationType.json` count keys | the principal is unscoped (`isScopedPrincipal()` is false: auth off, or a user without a configured subtree); see R7. "See relations of this type" shows either way |
| Counts in the type delete confirm | both gates: the editor gate above and unscoped |

Server guards are unchanged. The title-bar Edit/Delete on detail pages stay visible to every role
as today (out of scope, above).

### R6. Return paths

- `redirect` stays a query parameter validated by `http_utils.IsSafeLocalPath` and read by the
  existing `RedirectIfHTMLAccepted`. Its negotiation is unchanged and pinned by the existing
  behaviour: a safe explicit `redirect` wins before the `Accept` check; without one, only HTML
  requests are redirected. The new templates are HTML forms. Templates URL-encode each target as
  one query value.
- Group page targets: Add outgoing/incoming and Delete → `/group?id=G#relations`; Edit →
  `/group?id=G#relation-<subject>` (the edited row keeps its position: sorting does not use Name or
  Description).
- `#relations` is the `<details>`'s id, `#relation-<id>` a row's id (`tabindex="-1"`). An inline
  `<script>`, the last child of the `<details>`, runs while the page is parsed (before the deferred
  bundle and before the panel can be used): when the fragment is `#relations` or `#relation-<id>`
  it sets `open`, and when a `#relation-<id>` no longer exists in the panel it scrolls the
  `<summary>` into view. It moves no focus and installs no listeners. Scrolling and focus are the
  browser's native fragment navigation: it scrolls to the target unless the user already
  scrolled, applies `:target`, and makes the target the sequential focus navigation starting
  point, so Tab continues from the edited row. A browser can still apply its own pending fragment
  scroll later in the load (WebKit does so after the bundle when the user scrolled away first);
  that is native behaviour the app does not control, and the E2E suite has no WebKit project.
  (Rounds 1, 4 and 5 of the code review each found a
  way a load-time scripted focus move overrode the user; v8's `x-init` design was dropped for
  this one.) `:target` rows get an amber 2px outline (forced colours keep outlines) and
  `scroll-margin-top`; no animation. After deleting the last relation the panel opens on its
  empty-state text, which is the confirmation. Tests assert the panel is open, the target
  matches `:target` and is in view, and Tab lands inside the target row.
- `/relations` row actions: `redirect=<enc current path and query>`, so the user returns to the
  same filtered page at its top; there is no row anchor (an edited row may no longer match the
  filter). Existing provider behaviour then applies: a page past the end of a non-empty result
  redirects to the last page with the filters kept; an empty result stays on its URL and shows the
  empty state.
- Create/edit form: when opened with a safe `redirect`, the form's `action` becomes
  `/v1/relation?redirect=<enc>` and Cancel goes to the same target; otherwise `formCancelURL` as
  today. "Edit reverse" passes the same `redirect` on.
- HTML error branch of `GetAddRelationHandler` (the branch taken when `RequestAcceptsHTML`; JSON
  errors and parse failures unchanged): appends `&redirect=<enc>` when the request had a safe one.
  For an edit (`editor.Id != 0`) it redirects to `/relation/edit?id=<ID>&Name=…&Description=…&Error=…
  &redirect=…`, mirroring the create branch, and the edit provider shows `Name` / `Description`
  from the query (an empty value counts) instead of the saved values when `Error` is present. A
  missing or inaccessible row gives the existing not-found page.

### R7. Loading and template JSON

| Surface | Change |
|---|---|
| Group panel | none |
| Detail, edit | a display-only reader `GetRelationForDisplay` preloads `FromGroup.Category`, `ToGroup.Category`, `RelationType.FromCategory`, `RelationType.ToCategory` for the template providers; `GetRelation` keeps its base preloads, so REST, CLI and plugin reads do not pay for them; `GetRelationReverses` for the reverse row |
| `/relations` | `GetRelations` also preloads `RelationType.BackRelation`; one `GetRelationReverses` call per page |
| Type list | new `GetRelationTypesWithShape(offset, limit, query)`: the same scope, plus `FromCategory`, `ToCategory`, `BackRelation`; used only by the template provider, so `/v1/relationTypes` is unchanged |
| Type detail | a display-only reader `GetRelationTypeForDisplay` adds `BackRelation.FromCategory`, `BackRelation.ToCategory` to the direct associations `GetRelationType` loads; `GetRelationType` is unchanged. Counts via a new `GetRelationTypeCounts(typeIDs []uint) (map[uint]int64, bool, error)`: when `isScopedPrincipal()` is true it returns `ok=false` without querying (so no subtree bind list, which `GetRelationsCount`'s `scopeRelationQuery` would add twice); otherwise one `SELECT relation_type_id, COUNT(*) … WHERE relation_type_id IN ? GROUP BY relation_type_id` for the type and, when different, its reverse type. A type-leading index `idx__group_relations__relation_type_id` joins `relationIncomingIndexes` in `models/supplemental_indexes.go` (`unique_rel` leads with `from_group_id`), so it is built the same way as `idx__group_relations__to_group_id`: at startup on SQLite, and concurrently on its own connection after startup on Postgres. The count is correct before the index exists, only slower |

New provider readers go on the narrow `RelationPageContext` interface
(`template_context_providers/context_interfaces.go`), not the API contracts.

**Template-route JSON deltas** (providers serialise their context for `.json`; nothing here is
filtered): `/relation.json`: `relation` and `mainEntity` (the same pointer) gain the nested
categories; `/relation/edit.json`: `relation` gains them (no `mainEntity`, as today); in both a
`reverse` key is present only when a reverse row exists;
`/relation.json`'s `deleteAction.Confirm` text changes; `/relation/edit.json` and
`/relation/new.json` gain `formAction` and, when `redirect` is set, a different `cancelUrl`;
`/relation/new.json` gains `uncategorisedGroups` (a list, empty when none). `/relations.json`:
`RelationType.BackRelation` per relation and `reverses` (subject ID → reverse row; the JSON
contract only: HTML rows come from a `relationListRows` filter that resolves `Subject`, `Reverse`
and the sentences in Go, because Pongo cannot index a `map[uint]`). `/relationTypes.json`:
`FromCategory`, `ToCategory`, `BackRelation` per type. `/relationType.json`: `relationType` and
`mainEntity` gain the reverse type's categories; for an unscoped principal `relationCount` and, for
a different reverse type, `reverseRelationCount` (each absent otherwise); new `deleteAction.Confirm`
text. `/relationType/edit.json` gains the reverse type's categories. `/v1/relationTypes` and every
other REST payload are unchanged, pinned by a shape test; a template-JSON test pins each new key
present where specified and absent where specified (`reverse`, the counts, `mainEntity` on edit).

## Design

Reuse what exists: `detail-panel` / `detail-collapsible`, `card-badge--category` chips, the violet
`card-badge--relation` pill for types, stone text, amber actions, mono labels. No new colours.

### Relation line (`partials/relationLine.tpl`)

`Alice Moreau (Person) ─ works at → Acme Robotics (Company)`

- Parameters: `from`, `to` (groups or, with `kind="type"`, categories), `type`, `self` (`"from"`,
  `"to"` or empty), and three independent link switches, each off unless passed:
  `endpointLinks` (group names → `/group?id=`, or with `kind="type"` category names →
  `/category?id=`), `categoryLinks` (category chips after group names → `/category?id=`),
  `typeLink` (type pill → `/relationType?id=`).
- Per surface: group-panel rows `endpointLinks`; `/relations` rows and the detail h2
  `endpointLinks typeLink`; detail sidebar and edit form `typeLink`; type list `typeLink`
  (the type name); type detail Shape `endpointLinks` (category names) and, for the reverse type's
  line, `typeLink`.
- `self` replaces that side with muted "this group" marked `aria-hidden="true"`, followed by an
  sr-only span with the group's name, so a screen reader hears "Alice Moreau works at …" (not a
  link).
- A nil group (legacy rows) renders the text "(missing group)" on that side, and a nil type
  "(missing type)", neither a link; the row is kept. Inside accessible names (control sr-only text,
  confirm text) they read "unknown group" / "unknown type". Every surface using the line inherits
  this, including the edit form.
- DOM order is From, type, To. A category chip follows its group as a parenthetical
  (`<span class="sr-only">(</span>Person<span class="sr-only">)</span>`), so a screen reader says
  "Alice Moreau (Person) works at Acme Robotics (Company)". The arrow SVG is `aria-hidden`.
- Each side is `<span class="relation-line__side" data-side="from|to">`.
- Layout: inline flex with wrap, names `overflow-wrap: anywhere`. Inside the panel and list
  (`container-type: inline-size` on each subsection's `<ul>` in the panel and on the
  `.relation-list`), below 28rem the type and arrow take their own line
  between the sides; standalone lines (detail h2, sidebar, edit form, type pages) just wrap.

### 1. Group page relations panel (`partials/groupRelations.tpl`)

```
▾ Relations
  4 relations
  OUTGOING (3)                                   [Add outgoing]   See all →
   this group ─ contributes to → Project Orion (Project)    Details  Edit │ Delete
     paired with: has contributor
   this group ─ knows → Bob Tanaka (Person)                 Details  Edit │ Delete
   this group ─ works at → Acme Robotics (Company)          Details  Edit │ Delete
     Since 2021, robotics division
     paired with: employs
  INCOMING (1)                                   [Add incoming]   See all →
   2 more incoming relations are paired with outgoing ones above.
   Cara Lindqvist (Person) ─ knows → this group             Details  Edit │ Delete
     College friends · Met at KTH
```

- `<details id="relations" class="detail-collapsible">` with the R6 script as its last child; the summary text stays
  exactly "Relations" (`section-config.spec.ts` uses `summary:text-is("Relations")`).
- Each subsection is a `<section aria-labelledby>` with `h2.detail-panel-title` "Outgoing (3)" /
  "Incoming (1)" (the `Total`), the level today's panel titles use.
- One `<ul role="list">` per subsection, rows sorted per R3. A row is `<li id="relation-<subject>"
  class="relation-row" tabindex="-1">`:
  - the relation line with `self` on G's side and `endpointLinks`, so each row is a complete
    sentence with one link (the far group; the type pill is plain text inside rows to keep tab
    stops down, and the type page is one click away from Details);
  - when present, the subject's Name in bold, " · ", and its Description through today's
    `partials/description.tpl preview=true` (honours `showDescriptions`), clamped to two lines by a
    row-local rule;
  - when the row has a `Reverse` (paired), a muted line "paired with: employs". When the reverse row
    has its own text (a non-empty Name, or a Description that is non-empty after
    `strip_template_comments` and trimming), "paired with: employs" is a link to the reverse
    relation (the link wraps and is never clipped), followed by one inline trailing `<span
    class="relation-row__reverse-text">` with the reverse row's Name in quotes and its
    Description as `description|strip_template_comments` plain text (the same filter
    `description.tpl`'s preview uses) inside an inner span with the same `x-show` on
    `showDescriptions`. The fragment carries its own `x-data` root so the `x-show` works on
    `/relations` too (which has no row-level Alpine root); its `title` is bound to include the
    description only while `showDescriptions` is on. Only the trailing span is clamped, to one
    line (two below 28rem), with an ellipsis; the link's focus ring is outside the clamp. E2E on
    both surfaces asserts a short reverse description is visible (not merely present), then that
    text and tooltip follow comment stripping and descriptions switched off;
  - the far group's `CustomPanelSummary` (else `CustomSummary`) inside the same `{% card_entity %}`
    / `data-entity` + `x-data` binding `group.tpl` uses, plus `{% custom_css %}`;
  - controls, right-aligned; below a 32rem row width (the controls breakpoint, separate from the
    28rem sentence breakpoint above) an equal-width row of 44 px targets under the content:
    "Details", for editors "Edit" and, after a 1px divider drawn in the gap, "Delete". Each has the visible word
    followed by `<span class="sr-only">` text naming the sentence ("Edit<span class="sr-only">
    relation: Alice Moreau works at Acme Robotics</span>"), so the accessible name starts with the
    visible label (WCAG 2.5.3); the same for the paired link, whose link text is only "paired
    with: employs" followed by its sr-only suffix (", Acme Robotics employs Alice Moreau"); the
    reverse Name and Description sit after the link, outside it. At least 24×24 px (44 px tall
    when wrapped), always visible, focus via `focus:outline-hidden` plus a ring (forced colours
    keep the transparent outline). An E2E asserts, for every row control, that the accessible
    name starts with the visible text.
  - Delete is `deleteButton.tpl` with three new optional params: `quiet` (`text-red-700` on white,
    at least 4.5:1; filled `bg-red-700` on hover and focus), `ariaLabel` (the input's
    accessible name, which must start with its visible value: "Delete relation: Alice Moreau works
    at Acme Robotics"), and `confirmLiteral`. With `confirmLiteral`, the message goes into a
    `data-confirm-message` attribute (Pongo's HTML autoescape, not `escapejs`, which mangles
    non-BMP characters) and `confirmAction({ literal: true })` reads it from there and skips
    `resolvePlaceholders`, so a name containing `{count}` or an emoji is shown exactly. Other
    callers pass none and render and behave as today; `title.tpl` passes `confirmLiteral` (Design
    2). Confirm text: `Delete "Alice Moreau works at
    Acme Robotics"? This also deletes its reverse, "Acme Robotics employs Alice Moreau".` when
    `Reverse` is set; `… Its reverse, if any, is deleted too.` when the type has a back type and no
    reverse row was found; no suffix otherwise. The Shift-click bypass of `confirmAction` is
    unchanged.
  - Height target, measured on the seeded Alice rows at default settings with no custom
    summary: a row with sentence, name/description and paired line is at most 96 px at 1400 px and
    150 px at 390 px (the old cards were about 190 px), asserted in E2E with a 10% tolerance and
    reported with the screenshots.
    Long names and custom summaries grow rows; they never clip controls or focus rings.
- Relation rows drop what the old cards showed beyond that: avatar, timestamps, URL link, category
  chip link and group-card plugin actions. The summary slot, its Alpine `entity` binding and the
  category CSS stay; CSS written against `.group-card` / `.card-*` wrappers no longer applies to
  these rows, which offer `.relation-row` and `.relation-row__summary` as hooks.
  `custom-templates.md` says so.
- `sectionConfigForm.tpl` keeps "Forward Relations" / "Reverse Relations" and gains a hint: "Shown as
  Outgoing and Incoming on the group page." Both flags off is not the same as `state: off`: the
  panel still shows its sentence (`shortcodes.md`'s "Hiding the built-in panel" names `state: off`
  for hiding it entirely).

**View model** (filter `relationPanel`, registered beside `sectionConfig` with
`pongo2.RegisterFilter`, used as `{% with panel=group|relationPanel:sc.Relations %}`):

```go
type RelationPanel struct {
    Count              int
    Outgoing, Incoming RelationSection
}
type RelationSection struct {
    Enabled              bool
    Total, Shown, Paired int
    HasRaw               bool // the direction's preload is non-empty (See all)
    Rows                 []RelationRow
}
type RelationRow struct {
    Subject         *models.GroupRelation
    Reverse         *models.GroupRelation // nil when none matched
    Other           *models.Group         // far group
    Sentence        string                // "Alice Moreau works at Acme Robotics"
    ReverseSentence string                // "" when Reverse is nil
    TypeHasReverse  bool
}
func BuildRelationPanel(g *models.Group, forward, reverse bool, limit int) RelationPanel
```

### 2. Relation detail page

- h1 unchanged (`title.tpl`: the Name, else `pageTitle` "Relation from X to Y", with inline name
  edit; finding 64's fallback, so the browser title, h1 and breadcrumb agree). The inline
  description editor stays.
- `subtitle.tpl` is replaced by `<h2 class="relation-sentence">` holding the relation line.
- The From/To cards stay, From left and To right, under their `h3.sidebar-group-title` headings,
  now with `cardHeadingLevel=4` (today the cards' titles are h2 under the h3 labels), without the
  arrow between them (the sentence above carries it), and without the relation badge. Dropping
  `relation=relation` from the include is not enough (a Pongo include inherits the parent's
  `relation`), so `group.tpl`'s badge condition becomes `relation and not noRelationBadge` and
  both cards pass `noRelationBadge=true`.
- For an unnamed relation the h1 "Relation from X to Y" and the h2 sentence say similar things; the
  h2 is `text-base` in `text-stone-600` in that case, since its value is the type and the links.
- The title-bar Delete on every detail page passes `confirmLiteral=true` from `title.tpl` (the only
  provider that sets `deleteAction.Confirm` today is the category page, and no title-bar message
  uses a placeholder), so the relation and relation-type confirms below reach the dialog exactly.
  With `confirmLiteral` and no message, `confirmAction` uses its default text as today.
- Sidebar (`base.tpl` renders it before `<main>`, as on every detail page), headings via
  `sideTitle.tpl` (h2): "Type" with the type pill link and `Person → Company`; when the type has a
  back type, "Reverse row" with the reverse row's line, a sibling link "Open reverse relation" and
  "Deleted with this relation.", or "This relation has no reverse row."
- `deleteAction.Confirm`: the row confirm text above.

### 3. Create form

```
Create Relation
 From Group *  [Alice Moreau (Person)      ×]
 Type *        [works at                    ]
               Only types that fit the chosen groups' categories are listed; a group without a
               category has none. A type with a reverse, like "works at" / "employs", also
               creates the reverse relation.
 To Group *    [Acme Robotics (Company)     ]
 Name          [            ]
 Description   [            ]
                                              [Cancel] [Save]
```

- Order: From Group, Type, To Group, Name, Description. Labels and submit text unchanged; the
  hidden `RelationSideFrom` / `RelationSideTo` inputs stay inside the form. Placeholders: "Choose
  the From group", "Choose a relation type", "Choose the To group".
- The Type help is static, rendered by the autocompleter partial's new optional `help` param as
  `<p id="<id>-help">`. For callers with `help`, `aria-describedby` lists, in order, the error id
  (when `errorMessage` is set), the Required id (when required) and the help id; callers without
  `help` keep today's single-id expression unchanged.
- **Narrowing.** `selectorFormParameters(mapping, scopeEl)`: when `scopeEl` is given, the lookup is
  confined to `scopeEl.closest('form')`. For a name that belongs to a selector field in that form
  (`selectorRegistry.get(form, name)`), the value is the first selected item's `ID` as a string, or
  `''` with no selection. Otherwise the value is the first matching `input` in the form's value,
  and a name with no matching input is omitted. Without `scopeEl` the old document-level behaviour
  is kept for any other caller. The relation form passes `$el` from inside its `parameters` arrow
  (the autocompleter's own x-data element). Removing a selection widens the dependent search
  again. Narrowing never clears or invalidates a selection. `docs/todo.md` finding 65's picker half
  is marked FIXED naming the updated contract spec; the archived plan's follow-up points here.
- **Prefilled uncategorised groups.** When `FromGroupId` or `ToGroupId` prefills a loaded group
  without a category, the provider lists it in `uncategorisedGroups`, and the form shows an info
  notice (stone/amber, not the error style) above the pickers: "Alice Moreau has no category, so no
  relation type fits it." followed in the same `<p>` by, for editors, "Edit Alice Moreau" →
  `/group/edit?id=`, and for others "Ask an editor to set one." Both groups
  are named when both lack one. A prefilled ID that does not load (missing or outside the subtree)
  is not prefilled, as today.
- Same-group picks stay a server-side error ("cannot relate to self"), as today.

### 4. Edit form

- When `relation.ID > 0`, the pickers are replaced by the relation line and "Type and groups can't
  be changed. To relate different groups, delete this relation and create a new one."
- With a reverse row: `This edits "Alice Moreau works at Acme Robotics". Its reverse row, "Acme
  Robotics employs Alice Moreau", keeps its own name and description.` and, for editors, "Edit
  reverse" → `/relation/edit?id=<reverse>`.

### 5. Relations list

- `{% if relations %}<ul class="relation-list" role="list">…</ul>{% else %}` today's
  `listEmpty.tpl` `{% endif %}`, inside today's `.items-container`.
- Row `<li class="relation-row relation-card">`: the full relation line (`endpointLinks
  typeLink`), the Name as a link to the relation (so `RelationPage.ts`'s `a:has-text(name)` still
  works), the Description preview, the "paired with" line from R1 (same wording and link rules as
  the group page), Details, and for editors Edit and Delete (same confirm rules). Every DB row stays
  a row, so filters, counts and pagination keep their meaning. The paired line points to the
  row's directional reverse (R1); an asymmetric row may have none.
- When any rendered row has a reverse row, a plain muted `<p>` before the `<ul>` (no live region):
  "A relation and its reverse are listed as separate rows when both match the current filters."
  E2E covers a page with no reverse rows, where it is absent.
- A relation with a nil type (legacy rows) shows "(missing type)" as plain text in the line and in
  the control names, and no `/relationType` link.
- The list no longer renders group cards, so their slots, avatars and group-card plugin actions are
  gone from this page; `custom-templates.md` says so.

### 6. Relation type pages

- **List** cards: the type line `Person ─ works at → Company` (`kind="type"`) and "reverse:
  employs" when set, then the description preview as today.
- **Detail**: "Category Flow" becomes "Shape": the type line (category links), the reverse type's
  line (linked) or "No reverse type", "12 relations" with "See relations of this type →"
  (`/relations?GroupRelationTypeId=`, shown also when the count is hidden) and, for editors and only when both categories are set, "Add
  relation of this type" (`/relation/new?GroupRelationTypeId=`). A side without a category reads
  "(no category)". Delete confirm for editors: `Delete the relation type "works at"? Its 12
  relations are deleted too, and so are the 12 relations of its reverse type "employs"; the reverse
  type itself is kept.` (the reverse clause only for a different reverse type, as
  `DeleteRelationshipType` does), when the counts are available; otherwise `Delete the relation
  type "works at" and its relations?`.
- **Create form**: From Category, Name, To Category, Reverse Relation Name, Description (labels
  unchanged). Reverse Relation Name gets, through `createFormTextInput.tpl`'s existing
  `description` param: `How it reads from the To side, e.g. "employs" for "works at". The same name
  with the same category on both sides makes a two-way type like "knows". Leave empty for one-way.`
- **Edit form**: the type line and reverse type (link) read-only above Name and Description.

## Accessibility

- Every line is a sentence in DOM order with categories as parentheticals; arrows are
  `aria-hidden`; control names start with their visible label and add the sentence.
- Headings: group page h1 → h2 Outgoing/Incoming; detail h1 → h2 sentence → h3 From/To → h4 card
  titles; the sidebar keeps its `sideTitle.tpl` h2s. Lists use `role="list"` because bullets are
  stripped.
- No live regions and no scripted focus moves on page load; the return path (R6) relies on
  native fragment navigation.
- Forced colours: focus keeps the transparent outline (agents.md); `:target` uses an outline.

## Checklist

- [x] 0. Baseline on the untouched worktree. Go suite: green. Browser + CLI E2E: 3147 passed, 2
      flaky (`paste-upload.spec.ts:210`, `resource-reduction.spec.ts:801`), 5 skipped. a11y E2E
      and Postgres: run before step 5.
- [x] 1. E2E specs, red against the baseline build:
      group panel (Alice's seed numbers from R3; paired line and its link rule; incoming wording;
      the four flag states; all-paired Incoming; uncategorised group as editor and as guest; editor
      sees Edit/Delete/Add and the `user` role and a guest do not; Add, Edit and Delete land on the
      opened panel or the focused row, including a `collapsed` panel and deleting the last
      relation; a pair whose subject is past the cap keeps its incoming row);
      create form (order; narrowing both ways with typed and Browse selections, and widening after
      removal; prefilled uncategorised notice for one and for both groups; Save and Cancel return
      to `redirect`; a stale Type: pick a valid From, Type and To, change the From group's
      category through the API while the form stays open, Save, and the real POST returns the form
      with every field and the mismatch message);
      edit (context line, reverse note, Edit reverse only for editors);
      every row control's accessible name starts with its visible text; the delete confirm dialog
      shows a name containing `{count}` and an emoji literally;
      the return after Add, Edit, last-row Delete and a missing `#relation-<id>` is asserted as R6
      describes: the panel is open, the target matches `:target` and is in view (the `<summary>`
      for a missing row), and Tab lands inside the target row; no test expects a scripted focus
      move;
      detail (sentence h2, heading order, sidebar reverse row and the no-reverse text);
      list (rows, paired lines, actions return to the same filtered page; deleting the only row on
      the last page of a filter returns to the previous page with filters; deleting the only match
      shows the empty state);
      type pages (shape, counts, add-of-type link rules, delete confirm per role, create order and
      help);
      a computed-style check that a category's CSS reaches its slot inside a relation row;
      the 28rem sentence layout and the 32rem controls layout in both the panel and the list.
      The a11y fixture gains a group with outgoing, incoming and a pair.
- [x] 2. Go: `BuildRelationPanel` table tests (seed case; self-reverse type; back type with no
      reverse row; reverse row with its own text; shared back type; incoming row whose own type
      points back; each flag state; subject past the cap; nil far group/type; ordering).
- [x] 3. Go: `GetRelationReverses` (present, absent, no back type, shared back type, zero
      eligible subjects runs no edge query, and inputs already known ineligible (no back type
      on preloaded types) run no query at all, 51 subjects in two chunks, a subject with a nil endpoint
      skipped, types not preloaded, a forced query error is returned (not an empty map), every
      returned row's endpoints equal its subject's swapped) on SQLite and Postgres;
      `GetRelationTypeCounts` (unscoped counts for a type and its reverse type, scoped principal
      returns `ok=false` with no query); a scoped HTML and `.json` test of `/relation` and `/relations` with an in-scope pair
      (positive) and an edge with an outside endpoint (absent, as today).
- [x] 4. Go: `GetAddRelationHandler` HTML error branch (edit failure, forced by a test-only
      GORM update callback on `group_relations` that returns an error once, → edit URL with
      values, `Error` and `redirect`, and following the 303 renders the edit form with the typed
      values and the error; create failure → today's URL plus
      `redirect`; unsafe `redirect` dropped; JSON errors unchanged); `redirect` negotiation pinned
      for a JSON request with and without an explicit safe target.
- [x] 5. Implementation: R7 loading and the `RelationTypeId` index, `GetRelationReverses`,
      `GetRelationTypeCounts`, `GetRelationTypesWithShape`, the
      `relationPanel` filter, providers, templates, CSS in `public/index.css` next to
      `.relation-groups`, `deleteButton.tpl` params and `confirmAction`'s `literal` option,
      `group.tpl`'s `noRelationBadge`, autocompleter `help`,
      `selectorFormParameters.js`, the panel's return-path script.
- [x] 6. Migrate pinned tests, keeping a positive control in each:
      `relation.spec.ts` (Name asserted on h1);
      `relation-list-from-to-order.spec.ts` (`article.relation-card` → `li.relation-card`;
      `.relation-groups article` → `.relation-line__side`; same order assertion);
      `ws14_long_tail_test.go` (list and detail badge-pair assertions become "From side precedes To
      side; detail cards carry no relation badge");
      `relation-detail-heading-and-category-links.spec.ts` (its `<h3…</h4>` regex would now match a
      correct `</h3>` followed by a card's `<h4>`: bound it to each heading's own closing tag;
      scope the From/To heading count and the category-link assertions to the From/To cards; assert
      the h4 card titles);
      `panel-summary-slot.spec.ts` (relation panels become Outgoing/Incoming rows, with a
      relation-only category so the CSS assertion cannot pass through another card);
      `autocompleter-behavior-contract.spec.ts`, `selectorFormParameters.test.ts` (narrowed values,
      form scoping, absent control omitted);
      `relation-error-preserves-name.spec.ts` (its prefilled uncategorised From group now shows the
      notice and an empty Type list; the Name/Description round-trip moves to a duplicate relation,
      a failure reachable after valid picks);
      `relation-error-preserves-form.spec.ts` unchanged (it opens the error URL directly);
      `08-a11y-labels-tables-forms-svgs.spec.ts` (list arrow check scoped to `.relation-line svg`
      with a seeded relation and a non-zero count first; the type-detail check keeps its own
      positive control on the Shape panel);
      `08-a11y-seven-fixes.spec.ts` heading checks extended to the new detail order;
      `ws14_long_tail_test.go`'s `confirmMessageFor` helper reads the HTML-decoded
      `data-confirm-message` for literal confirms and keeps its JS-string branch for the
      unchanged forms (the category confirm tests use it);
      `models/supplemental_indexes_test.go` and `relation_template_context_pg_test.go` also pin the
      type index's columns, its absence during Postgres startup, its validity after the concurrent
      build, and a correct count before it exists.
- [x] 7. Docs: `concepts/relationships.md`, `user-guide/organizing-with-groups.md`,
      `features/custom-templates.md`, `features/shortcodes.md`,
      `docs/architecture/selector-architecture.md` (the `selectorFormParameters` bullet); retake
      `relation-list.png` and `relation-types.png`.
- [x] 8. `./docs/plans/generate-index.sh` (with this plan's approval).
- [x] 9. Verification, then pi review rounds until one has no P0/P1.

## Verification

- `go test --tags 'json1 fts5' ./...`.
- Postgres: `go test --tags 'json1 fts5 postgres' ./application_context/... ./server/api_tests/...
  ./mrql/... -count=1` (whole packages, so the scoped-picker and list-filter PG tests run too).
- `npm run build`, `./scripts/css-scan-test.sh`, JS unit tests, `cd e2e && npm run
  test:with-server:all`, `test:with-server:a11y`, `test:with-server:postgres`; compare with step 0.
- E2E at 320 px on the group panel, list, create form, detail and type detail: every control is
  visible and clickable and `document.scrollingElement.scrollWidth <= innerWidth`.
- Before/after screenshots of each surface at 1400 px and 390 px on the seeded data.

## Risks

- **Narrowing changes what the pickers return.** Uncategorised groups could never be related; the
  help text and the prefilled notice say so.
- **Pairing hides a DB row on the group page**, only with both lists on; Incoming says how many,
  and the outgoing row names its pair.
- **Relation surfaces lose some card customisation** (avatars, card wrappers and plugin card
  actions on rows; all slots on `/relations`). The panel slot stays. Documented.
- `partials/relation.tpl` and `relation_reverse.tpl` stay unchanged for custom templates that
  include them.

## Follow-ups

A separate plan, in this order: type options decorated with their categories; client-side stale
Type detection after a group changes; the live create preview; post-action notices (today the
native fragment return and the `:target` outline are the only feedback after Edit, by intent);
hiding title-bar Edit/Delete from roles that cannot use them; relation counts on type list cards.

Found during the code review and left for separate changes:

- The Resource Reduction bulk panel's target size (`resource-reduction-entry.spec.ts:303`) fails
  on 1cc0a266 too. A fix in this branch broke click-outside dismissal and was reverted.
- A failed edit whose description is several KB long redirects with a long URL that a server can
  reject (431). Reaching it needs a write fault, since edits have no user-reachable validation
  error.
- `DeleteCategory` picks its relation type IDs before taking any lock, so an edit that re-points
  a type at the category in between is not covered by the lock order.
- The test for a type edit racing a reverse-type delete passes without the lock order, because
  the delete is the deadlock victim and is retried.
- Pre-existing on 1cc0a266, recorded and not fixed here: `concepts/relationships.md` documents
  `relationTypeId` for a JSON create, but only `groupRelationTypeId` is accepted; a plugin patch
  (`plugin_db_adapter.go`) reads omitted fields before calling the writer, so a concurrent
  description update can be lost.

## Review log

- **Round 1** (consistency 4.5, UI/UX 7.4): pairing tied to the delete predicate; one subject per
  row; panel pipeline; role matrix; redirect contract; load paths; list filters dropped; panel slot
  kept; detail h2 became the sentence.
- **Round 2** (4.0, 7.8): Swap, client-side type metadata, captions, the delete transaction, the
  type-form preview and prefill and the "Set a category" link removed; flag table and counts added.
- **Round 3** (4.3, 7.6): findings clustered on v3's preview route, notices and `{id}` tokens; v4
  deferred them, folded only against rendered Outgoing rows, made every row a full sentence, and
  batched reverse lookup.
- **Round 4** (4.6, 7.6): v5 looks up reverses in both directions on the group panel, folds only
  per R1, fixes the example arithmetic, drops the scoped bind list from the reverse lookup with an
  endpoint-equality contract, adds the return-path `x-init` with `#relation-<id>` for edits, keeps
  typed values on a failed edit, scopes narrowing to the form through the selector registry, makes
  accessible names start with the visible label, shows the reverse row's own text in the paired
  line, renames the Add controls per direction, drops the type link inside group rows, lists every
  template JSON delta, and names the heading-regex migration.
- Scores are (consistency, UI/UX) from the two reviewers; the consistency reviewer's own UI/UX
  aside (7.8 in round 5, 8.1 in round 6) is not the UI/UX score.
- **Round 5** (7.1, 8.4): v6 counts type relations only for unscoped principals (no subtree bind
  list), focuses the panel's `<summary>` as the fallback target, keeps `mainEntity` off the edit
  JSON, gives the relation line independent link switches and suppresses the detail badge with
  `noRelationBadge`, renders the reverse description through `description.tpl`, keeps the paired
  link text contiguous, adds a literal confirm path, forces the edit failure in a Go test and adds a
  stale-Type E2E, defines `GetRelationReverses` boundaries and the "(missing group)" fallback,
  narrows the `/relations` return goal to the same filtered page, adds the list orientation
  sentence, the "this group" sr-only expansion, a row height budget and a Follow-ups list.
- **Round 6** (8.0, 8.8): v7 builds the type index through the concurrent supplemental-index path,
  separates the count gates and uses `isScopedPrincipal()`, wires the literal confirm through
  `title.tpl`, resolves `/relations` rows in a Go filter, clamps only the paired line's trailing
  text, rewrites the list orientation sentence for filtered pages, adds the "(missing type)"
  fallback, makes the stale-Type E2E change a category through the API, and extends Follow-ups.
- **Round 7** (9.0, 9.0): approved. v8 adds the remaining refinements: per-direction maps for the
  panel's reverse matching, the panel's query containers, the paired fragment's own Alpine root and
  setting-aware tooltip, two-line clamp below 28rem, the shared "(missing type)" fallback and
  "unknown group/type" in accessible names, the `confirmMessageFor` and index-test migrations, a
  height assertion, and the orientation sentence's absent case.
- **Declined**: undo after delete (no undo pattern in the app; the confirm dialog names what is
  deleted); pair-once `/relations` (rows stay DB rows); overflow menus (always-visible text actions
  are more accessible; at narrow widths they become an equal-width row); per-type collapsing (the
  50-row cap and See all suffice for now); "replace with a different group" from the edit form;
  timestamps on rows (the detail page has them); a different h1 for unnamed relations (finding 64's
  fallback keeps title, h1 and breadcrumb consistent).

## Review

Code review: pi (`openai/gpt-6.2-sol:high`) over 11 rounds against 1cc0a266, each round's fixes
made by fresh subagents and committed per round. P0+P1 per round:
3, 1, 2, 1, 3, 3, 5, 2, 1, 1, 0. The cheap P2s of the clean round were then fixed.

- Rounds 1, 4 and 5 each found a way the scripted return focus overrode the user. Round 5
  replaced it with native fragment navigation (R6), and the return path had no further blocking
  finding.
- Round 6 found two bugs that were already on 1cc0a266 (a rename could restore an older
  description; a form could not clear a relation's name). The first fix, a partial-column UPDATE,
  caused the five blockers of round 7. The edit writers were redesigned: one transaction reads
  the row under a lock (FOR NO KEY UPDATE on Postgres), applies the handler's
  `RelationEditOptions` and saves the whole row. Rounds 8 to 10 found Postgres lock-order
  deadlocks in that design; relation type rows are now locked in ascending id order in the type
  edit, type delete and category delete, and every writer in such a cycle retries 40P01. The
  remaining cycles need a foreign key the app's schema does not create.
- From round 9, bugs that already exist on 1cc0a266 and are unrelated to this change are listed
  under Follow-ups instead of being fixed.
- Final verification after rebasing onto master 534346b2: Go suite (SQLite) and the Postgres
  `application_context`, `api_tests` and `mrql` suites pass; 2,802 JS unit tests and the CSS scan
  pass; browser + CLI E2E 3,262 passed, 2 flaky (paste upload, project-management plugin), 5
  skipped; accessibility E2E 313 passed; Postgres E2E 3,263 passed, 2 failed, 4 skipped. The two
  Postgres failures (`mr query` doctests, the Queries viewport sweep) fail on master 534346b2 too.
- Declined: R6-5 (huge failed-edit redirect, needs a write fault), R6-17 (an ID-only type edit
  takes the writer lock, as on 1cc0a266), the lock-order part of R6-34 (FK-only), and R6-4 as
  code (WebKit's own pending fragment scroll; documented in R6).
