# More template slots for categories, resource categories and note types

## Context

A Template Carrier (`Category`, `ResourceCategory`, `NoteType`) has 16 shared
slots plus a few carrier-only ones. They cover the top and bottom of a detail
page, the parts of a card, the top and bottom of a filtered list, and query and
picker results. An author who wants to change anything else has to hide a
built-in section and rebuild it at the bottom of the page, or cannot change it
at all.

Audit of the surfaces that belong to one entity or one carrier:

| Surface | Today | This plan |
|---|---|---|
| Detail: heading, description, top, bottom, sidebar top | slots | unchanged |
| Detail: between the description/metadata and the linked-entity panels | nothing | **CustomDetailBody** |
| Detail: linked-entity panels (group Related Entities, note Groups/Resources, resource Notes/Groups) | show or hide only | **CustomRelatedEntities** |
| Detail: below the built-in sidebar tools | nothing | **CustomSidebarFooter** |
| Card: title, description, avatar, preview, summary | slots | unchanged |
| Card: bottom, below the tags | nothing | **CustomCardFooter** |
| List filtered to one carrier: above and below | slots | unchanged |
| List filtered to one carrier: no results | fixed text | **CustomListEmpty** |
| Create and edit forms | nothing | **CustomFormGuide** |
| Resources table: heading of the custom column | always "Custom" | **CustomCellHeader** (resources) |
| Public note share: top | shares CustomHeader | **CustomShareHeader** (notes) |
| Public note share: bottom | nothing | **CustomShareFooter** (notes) |
| MRQL result, picker result, hover card, lightbox | slots | unchanged |

Section visibility and the new slots combine. Hiding a built-in panel and
putting its replacement in `CustomDetailBody` replaces the schema display, the
resource Metadata grid, Series, Similar Resources or Versions at the place the
reader expects, with no slot for each panel.

Left out, with the reason:

- *The rows of a filtered list* ("show my Books as a table"). Selection, bulk
  edit, paging, plugin actions and the lightbox act on host cards. List Header
  plus `[mrql format="table"]` gives a table without breaking them.
- *The carrier's own page* (`/category?id=`). Its Description already runs
  shortcodes against the carrier, with a preview, which covers most of the need.
- *Timeline and compare pages.* They draw aggregates or two entities side by
  side, which is no single entity or carrier to render against. A timeline
  still shows List Header and Footer.
- *Group tree and global search.* They render many rows from compact JSON
  without loading carriers. A template costs a carrier load and a shortcode pass
  per row on installations with millions of rows.
- *Relations panel.* It holds edit controls and fragment targets, and can be
  switched off in favour of `[relations]`.
- *Breadcrumb and document title.* Navigation that must keep the real name.

## Success criteria

1. Each slot renders at its place for every carrier listed, on every page that
   has that place, and nowhere else.
2. A carrier that sets none of them serves the same HTML as before on detail
   pages, lists and shares, once the new empty keys are removed from the entity
   JSON that pages embed (`x-data="{ entity: … }"` carries the whole carrier, and
   `Custom*` fields have no `omitempty`; the new ones match their siblings so
   REST and Alpine always see every slot). The three entity forms gain an `id` and
   one empty hidden element, and nothing visible.
3. Every slot can be edited, previewed, generated, copied, exported, imported,
   versioned, restored, set by CLI, REST and plugin, and survives a partial
   update that does not mention it.
4. Nothing new reaches a public share without the existing opt-in. A share slot
   runs no query and no plugin code anywhere it is rendered: share page, editor
   preview, generation run and MCP template tools.
5. Keyboard and screen-reader use of every host control is unchanged.

## The slots

Every slot is a `Custom<Name>` text column with a `Custom<Name>CSS` companion,
like all the others. "Entity" slots render against the group, note or resource
with the Alpine `entity` scope. "Carrier" slots render against the category or
type, as List Header does: `[property path="Name"]` is the category's name,
`[meta]` is empty, `[mrql]` runs at global scope and there is no `entity`.

| Slot | Carriers | Binding | When unset |
|---|---|---|---|
| CustomDetailBody | all | entity | nothing |
| CustomRelatedEntities | all | entity | built-in panels |
| CustomSidebarFooter | all | entity | nothing |
| CustomCardFooter | all | entity | nothing |
| CustomListEmpty | all | carrier | built-in message |
| CustomFormGuide | all | carrier | nothing |
| CustomCellHeader | resource category | carrier | "Custom" |
| CustomShareHeader | note type | entity, restricted | CustomHeader |
| CustomShareFooter | note type | entity, restricted | nothing |

"Set" means the stored text has a non-space character. The wrapper element is
emitted only when the slot is set. The one exception is the form guide's mount
(below). Entity-scope wrappers repeat the entity JSON, so an unset slot must not
add one.

**CustomDetailBody.** Main column. Group and resource: after the schema display,
before Own Entities or the Metadata panel. Note: after the content, before
Groups and Resources, and at the matching place in the wide view.

**CustomRelatedEntities.** Same contract as `CustomOwnEntities`: it replaces the
body and never switches a hidden section back on.
- Group: the body of the Related Entities section. State `off` renders nothing.
  In the default state the section opens when the slot is set.
- Note: the Groups and Resources panels. Resource: the Notes and Groups panels
  (Series, Similar Resources and Versions stay). It renders where the first of
  the two would, once, when at least one of the two toggles is on. These pages
  have no host heading here, so the template supplies its own `<h2>`. The wide
  note view has no such panels, so the slot does not render there.

**CustomSidebarFooter.** Last thing in the sidebar, after the plugin slot and
the GUID. Also in the wide note view. Not in the lightbox.

**CustomCardFooter.** Last thing inside the card, below the tags and plugin
actions, in lists, detail panels, the dashboard and owner cards. It is inside
the card's `entity` scope, so `[action]`, `[meta editable]` and Alpine work.

**CustomListEmpty.** Replaces the sentence "No … match these filters." in the
lists that already bind `listHeaderCarrier` (card, text, simple and details
views). `listEmpty.tpl` then keeps only the "Clear filters" link after it. The
carrier filter is itself a filter, so `hasActiveFilter` always holds here and
the "Create one" branch is never the one replaced; an author adds their own link,
for example `/group/new?categoryId=[property path="ID"]`. The built-in sentence
returns when the rendered output shows nothing: no text once tags, comments,
`<script>`, `<style>` and `<template>` are removed, and no `<img>` with a
non-empty `alt`. A small filter, `showsContent`, beside `validReplacement`
decides; the existing `wordcount` counts tags and comments and would leave a
blank page. The slot is captured with `process_shortcodes … as`, so deferred
shortcodes expand at once, as titles do. An empty list has no entities, so the
list head emits no carrier CSS; `listEmpty.tpl` therefore emits
`{% custom_css listHeaderCarrier %}` when the slot is used, as the List Header and
Footer partials do (the tag emits each carrier once).

**CustomFormGuide.** Instructions above the create and edit forms, outside the
`<form>`, so a control in it cannot submit the entity.
- Mount: `partials/formGuideMount.tpl`, directly before each of the three forms.
  It always renders one element, `hidden` while there is no guide, because
  `/group/new` opens without a category and the reader may then pick one with a
  guide. The server fills it for the category the page opens with.
- Content: `partials/formGuide.tpl`, used by the mount and by a fragment route
  `GET /formGuide?type=group|resource|note&id=N` next to `/hovercard`: the
  carrier's `custom_css`, then a region labelled "Guide for <category>". Built on
  the principal-scoped context with the `process_shortcodes` tag. An unknown type
  or id, or a carrier without a guide, gives an empty body.
- Following the picker: `observeSelectorField` looks for `closest('form')` and
  does nothing outside one. The component therefore passes the form itself to
  `selectorRegistry.observe(form, field, listener)`, found by the id the three
  forms gain (`entity-form`).
- On a change the old content goes at once, its `<style>` with it, since both
  live inside the mount. An empty selection, or a carrier whose
  `CustomFormGuide` is an empty string, stops there. Otherwise it fetches the
  fragment; a newer choice aborts an older fetch, and a failed fetch leaves the
  mount hidden. A category created inline arrives through the same event.
- The picker can be far below the guide. Once the reader has scrolled past the
  top of the guide (or of the form, without one), the swap keeps the picker where
  it is on the screen: the component corrects the scroll by the height change,
  because the browser's scroll anchoring proved unreliable here. With that top in
  view the guide opens in view and moves the form down, so that it is seen. Either
  way "Guide for <category> shown above the form" goes through `mahAnnounce`.

**CustomCellHeader.** The text of the `<th>` over `CustomCell`. Static inline
markup under the existing title rule (`validReplacement`); anything else shows
"Custom", and `ReplacementWarning` says so in the preview. It does nothing
unless `CustomCell` is set. The details table emits the carrier's CSS with it, so
an empty table is styled too.

**CustomShareHeader / CustomShareFooter.** Only when "Apply templates to shares"
is on. The header replaces `CustomHeader` on the public page when set, so an
internal header can stay internal; the footer goes below the article. Both run
in `processShareTemplates`' restricted mode (no queries, no plugins, read-only
`[meta]`, projected calendar blocks). An app-only share shows neither.
`SharedNoteExposure` lists the footer as its own item, so the owner's exposure
list stays complete.
CSS on a share is `CustomCSS`, the companion of the header in use, and the
footer's companion when the footer is set. The two share companions are not in
`TemplateCSSParts`: they style a page that no internal page shows.
A header set to a comment renders nothing, which is how an author keeps
`CustomHeader` off the share page; the docs say so.
`SharedNoteExposure`'s `headerOn` and its app-only `NotShared` test both read
only `CustomHeader*` today. Both take the share fields into account.

One function, `template_filters.RenderShareSlot(ctx, …)`, holds the restricted
mode. The share server, the preview endpoint and the generation run's render tool
(`template_run_tools.go`, also behind MCP) call it for these two slots. It only
takes capabilities away from the context it is given:
- It passes no query executor and no plugin renderer, sets `ForceReadOnly` and
  `WithPublicSharePage`, applies `WithoutEntityListers`, and clears the meta
  context's `Relations`, adjacent and action resolvers. A preview then shows what
  the share page shows.
- It never builds a context. The run tool's carries the render budget, the
  timeout, the Privacy mode partial resolver, protected text and the scalar
  observer, and all of them stay.
- It never sets credential visibility. Only the share server sets that to true,
  because its visitor already holds the token. The preview and the run tool keep
  the caller's own right, so `[property path="ShareToken"]` shows a group-limited
  editor, a model or an MCP client nothing new.
- It renders through `ProcessChecked` and returns the error, so the run tool still
  reports a render that hit its budget instead of passing on cut-off output.
- It renders the companions of the two slots too, through `WithinCSS`.
- The projection of calendar blocks (`sharedCalendarContent`,
  `sharedTemplateNote`) moves from package `server` into `template_filters`, where
  all three callers can reach it. The run tool applies it to the masked entity.

`shortcodes.IsShareSlot`, beside `IsCarrierSlot`, names the two slots and their
companions, and
`LintOptions` gains `PublicShare`, set from it wherever options are built (lint
endpoint, preview, generation, run tools). The lint then reports `[mrql]`, the
other query shortcodes and `[plugin:…]` as "renders nothing on a share page", and
the generator's role lines say the same. The two are not entity slots for the
JSON detail response, which leaves them as stored text like the list slots.

## Structure

The slots follow the existing per-field path, in the existing order, directly
after their nearest sibling. No new storage format: a JSON bag of slots would be
fewer lines but would split the slot set in two for REST, archives, revisions
and plugins.

- Storage: three models and DTOs, `models/template_css.go`,
  `models/template_revision_fields.go`.
- Writes: `category_context.go`, `resource_category_context.go`,
  `note_context.go`, `crud_factories.go`; omission keeps a value in
  `handler_factory.go` and `note_api_handlers.go`; `plugin_db_adapter.go`.
- Archive: `archive/manifest.go` (`omitempty`, schema version stays 1),
  `groupio/export_context.go`, `groupio/apply_import.go`.
- Render: display and list templates, card partials, `listEmpty.tpl`,
  `share_server.go`, `shared/displayNote.tpl`, `note_app_share.go`,
  new `partials/formGuideMount.tpl` and `partials/formGuide.tpl` with a provider
  and a route.
- JSON detail responses: the four entity slots (Detail Body, Related Entities,
  Sidebar Footer, Card Footer) go through `processSlot`; share and carrier slots
  do not. The lightbox projection empties the entity slots.
- Carrier binding is listed in three places: `shortcodes.IsCarrierSlot` (lint,
  `$this`, the run tools), `CARRIER_SLOTS` in `templatePreviewRender.js` and
  `RendersAgainstCarrier` in `templateeval/corpus.go`. All three gain List Empty,
  Form Guide and Cell Header, and an arch test compares them.
- Editor: one cluster per slot in its existing group. Form Guide gets a group
  "Forms"; the share slots get a group "Share page" on note types, with the
  opt-in beside them. `partials/form/templateEditorNav.tpl`, shared by the three
  editors, gains a "Forms" link, and a "Share page" link on note types only.
  `template-slot-groups.spec.ts` pins both. `templatePreviewRender.js`,
  `templateBundle.js`,
  `templateDraftReview.js`, a small `formGuide.js`.
- Generation: `templateGenerateSharedSlots` and `…CarrierSlots`,
  `templateRunSlotNames`, role lines, the Alpine and server-only lists, and Card
  Footer in the once-per-card query rule; `templateeval/corpus.go`. A
  whole-template request does not replace built-ins or publish unless asked: the
  prompt says to leave Related Entities, List Empty, Form Guide, Cell Header and
  the share slots empty unless the request names that surface.
  `DescribeSectionConfig` states when Related Entities can never render,
  as it does for Own Entities.
- CLI: `template_slot_flags.go`, help files, generated docs. OpenAPI regenerated.
- Docs: `custom-templates.md` and pages that list slots, the category-designer
  skill, and the texts that become wrong: `noteTypeShareOptIn.tpl`,
  `note-sharing.md` ("two slots apply"), `docs/architecture/note-apps.md`,
  `authentication-and-roles.md`.

Guards: the drift tests check that each name appears in each file. They cannot
see a wrong assignment, such as one field copied into another. New tests set
every tracked `Custom*` field of every carrier, taken from
`models.TemplateFields`, to its own unique value, so later slots are covered
without an edit:
`server/api_tests/template_slot_roundtrip_test.go` (REST create, a form and a
JSON update that omit them, explicit clear),
`application_context/plugin_template_slots_test.go` (plugin create, update,
patch, read) and `groupio/template_slots_roundtrip_test.go` (export, import).
`TestEveryCustomSlotIsRendered` also reads `share_server.go`, where the share
slots render.

## Compatibility

- New columns are nullable text added by AutoMigrate on SQLite and Postgres. An
  older binary ignores them.
- Archives: optional keys, version 1, ignored by older readers. Lower-role
  imports drop them with the other templates (`gateCarrierPayload`).
- Bundles and presets: additive keys, version 1. Revisions taken earlier read
  the new fields as empty.
- An edit form opened before the upgrade omits the fields and keeps their values.
- Shares: a note type that opted in before the upgrade shows what it showed.
- Pinned generation numbers (field counts, prompt sizes) move by the new names.

## Steps

- [x] 1. Baseline Go, JS and E2E suites.
- [x] 2. Failing round-trip and render tests.
- [x] 3. Storage, write paths, archive, plugins, revisions until the round trip passes.
- [x] 4. Detail page, card and list render sites, JSON responses.
- [x] 5. Share slots: `RenderShareSlot`, exposure, page, preview, run tool, lint.
- [x] 6. Form guide: mount, fragment, route, component.
- [x] 7. Editor, bundle, generation, CLI, OpenAPI.
- [x] 8. Docs and skill.
- [x] 9. Compare HTML with `master` on the same database with no new slot set,
      after removing the new empty keys from embedded JSON.
- [x] 10. Review and fix until no P0 or P1 is left; full suites.

Each of steps 3 to 8 is its own commit.

## Verification

- Go render tests with a marker per slot: position relative to its neighbours,
  hidden sections, uncategorised entities, mixed-category lists, the fallbacks,
  shares with the opt-in on and off, an app-only share, `[mrql]` and a plugin
  shortcode in a share slot, a group-limited user's form guide, List Empty CSS
  with header and footer unset.
- Share slot safety: `[property path="ShareToken"]` as a group-limited editor in
  the preview and the run tool, a Privacy mode run of a share slot, `[relations]`
  and a calendar feed URL in all three callers.
- Vitest: `formGuide` mounted outside its form follows the picker; ordering,
  abort, failure, clearing, stylesheet removal; preview cascade for share slots.
- Playwright: switch category on a create form, fill and save each new slot,
  card footer action, empty list, share page, axe on forms, lists and editors,
  390px width.
- Postgres: a separately named test that AutoMigrate adds the columns to a table
  from before this change and that the round trip holds.
- Suites: tagged Go, JS, browser and CLI E2E, Postgres.

## Review

Built as planned: nine slots, each with a CSS companion. Three review rounds after
the implementation: the first found two P1s, the second one, the third none. All
three were in the form guide: its CSS outlived it once the page moved the
`<style>` into the head, and twice the category selector left the screen when a
guide loaded or went away.

What changed on the way:

- The browser's scroll anchoring did not hold the selector, so the component
  corrects the scroll itself. See CustomFormGuide above for when it does.
- `data-mr-own-css` marks a container whose category CSS stays inside it.
- A share slot preview drops the owner, groups and tags, which the share page does
  not load.

Known limit: on the note and resource forms the category selector is far down, so
a guide opens above the screen. Screen readers hear of it; a sighted reader gets no
sign near the selector.

Checked:

- Go on SQLite, Go on Postgres 16 (858 tests) and Vitest pass.
- HTML of more than 40 pages against `master` on one database with no new slot set:
  the same but for the forms' `id="entity-form"` and hidden guide mount.
- Browser, auth, CLI and doctest E2E ran in full desktop Chrome, where the project
  uses the headless shell. No failure came from this change. Those that failed on
  `master` too, and three process-group tests in `plugin_commands`, were fixed on
  `master` first; this branch is based on that.

Not run: E2E on Postgres.
