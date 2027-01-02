# Schema, Layouts, and Slots

This file is the canonical reference for building Mahresources schemas and category-driven layouts from a data model.

## Code Paths That Define Current Behavior

If you need to verify behavior in code, start here:

- `server/template_handlers/template_filters/shortcode_tag.go`
- `templates/displayGroup.tpl`
- `templates/displayResource.tpl`
- `templates/displayNote.tpl`
- `templates/partials/group.tpl`
- `templates/partials/resource.tpl`
- `templates/partials/note.tpl`
- `models/section_config.go`
- `src/schema-editor/*`

Important mismatch with older prose docs:

- Current stored category templates are not re-rendered as nested Pongo2 templates.
- Treat them as raw HTML plus shortcode expansion.
- Use Alpine `entity` bindings only where the surrounding template provides `x-data`.

## Category-Like Definitions

| Definition | Governs | MetaSchema validates | Custom field family |
| --- | --- | --- | --- |
| `Category` | Groups | `group.Meta` | `group.Category.Custom*` |
| `ResourceCategory` | Resources | `resource.Meta` | `resource.ResourceCategory.Custom*` |
| `NoteType` | Notes | `note.Meta` | `note.NoteType.Custom*` |

## Custom Template Slots

### Category custom fields

These are stored on the category/type record itself:

- `CustomHeader`
- `CustomDetailBody`
- `CustomSidebar`
- `CustomSidebarFooter`
- `CustomRelatedEntities`
- `CustomDetailFooter`
- `CustomSummary`
- `CustomAvatar`
- `CustomHoverCard`
- `CustomPanelSummary`
- `CustomCardFooter`
- `CustomCalendarEntry`
- `CustomListHeader`
- `CustomListFooter`
- `CustomListEmpty`
- `CustomFormGuide`
- `CustomMRQLResult`
- `CustomCSS`
- `CustomOwnEntities` (`Category` only)
- `CustomStatistics` (`Category` only)
- `CustomPreview`, `CustomLightbox`, `CustomCell`, `CustomCellHeader` (`ResourceCategory` only)
- `CustomShareHeader`, `CustomShareFooter` (`NoteType` only)

### Current render wiring

Slots present on all three carriers:

| Definition | `CustomHeader` | `CustomSidebar` | `CustomDetailFooter` | `CustomSummary` | `CustomAvatar` | `CustomHoverCard` | `CustomPanelSummary` | `CustomMRQLResult` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `Category` | group detail page body top | group detail sidebar | group detail page bottom, below every section | group list cards | group cards (with fallback to initials avatar) | group hover card (falls back to `CustomSummary`) | group cards inside another entity's detail page panels, in place of `CustomSummary` (falls back to it) | used by `[mrql]` |
| `ResourceCategory` | resource detail page body top | resource detail sidebar, and the lightbox panel unless `CustomLightbox` is set | resource detail page bottom | resource list cards | resource cards | resource hover card (falls back to `CustomSummary`) | resource cards inside another entity's detail page panels, in place of `CustomSummary` (falls back to it) | used by `[mrql]` |
| `NoteType` | note detail page body top | note detail sidebar | note detail page bottom | note list cards | note cards | note hover card (falls back to `CustomSummary`) | note cards inside another entity's detail page panels, in place of `CustomSummary` (falls back to it) | used by `[mrql]` |

More slots on all three carriers, bound to the entity:

| Slot | Location |
| --- | --- |
| `CustomDetailBody` | main column of the detail page, after the description and the schema display, before Own Entities (group), the Metadata panel (resource) or the Groups panel (note) |
| `CustomSidebarFooter` | bottom of the detail page sidebar; not in the lightbox |
| `CustomRelatedEntities` | replaces the body of the group's Related Entities section, a resource's Notes and Groups panels, or a note's Groups and Resources panels; still gated by `SectionConfig`. Start with an `<h2>` on resources and notes, and give an `[mrql]` that lists linked entities `scope="global"` |
| `CustomCardFooter` | bottom of cards, below the tags and plugin actions |
| `CustomCalendarEntry` | one item on a day of the calendar view (`/groups/calendar`, `/notes/calendar`, `/resources/calendar`). Replaces the whole entry, so include the link yourself: `<a href="/note?id=[property path="ID"]">[property path="Name"]</a>`. A day is about 130px wide and shows 3 entries: one or two lines, 24px targets, no queries. Blank leaves the linked name |

List slots, on all three carriers, but bound to the **carrier** rather than a member entity, and rendered only when the list is filtered to exactly that one carrier:

| Slot | Location |
| --- | --- |
| `CustomListHeader` | above the results |
| `CustomListFooter` | below the results, above the pager |
| `CustomListEmpty` | replaces "No … match these filters"; the app adds "Clear filters". Output without visible text or an image with `alt` restores the built-in line |

`CustomFormGuide`, also on all three and bound to the carrier, renders above the form that creates or edits an entity while that carrier is chosen. It is outside the `<form>`.

Carrier-specific slots:

| Slot | Carrier | Location |
| --- | --- | --- |
| `CustomOwnEntities` | `Category` | replaces the body of the group detail page's Own Entities section; still gated by that section's `SectionConfig` state, and it counts as own content for the section's auto-open |
| `CustomStatistics` | `Category` | replaces the body of the group detail page's Statistics section; still gated by that section's `SectionConfig` state, and auto-opens the Statistics section when set |
| `CustomPreview` | `ResourceCategory` | resource detail sidebar, above the built-in preview image; adds to it rather than replacing it |
| `CustomLightbox` | `ResourceCategory` | the lightbox details panel; falls back to `CustomSidebar` |
| `CustomCell` | `ResourceCategory` | one extra cell per row in the resources details table (`/resources/details`), only on a list filtered to exactly that category. Emit the cell body, not a `<td>` |
| `CustomCellHeader` | `ResourceCategory` | heading of that column, static inline markup, bound to the carrier; "Custom" when empty |
| `CustomShareHeader` | `NoteType` | top of the public share page, in place of `CustomHeader`; needs `ApplyTemplatesToShares` |
| `CustomShareFooter` | `NoteType` | bottom of the public share page; needs `ApplyTemplatesToShares` |

`CustomCSS` holds raw CSS rather than markup and is emitted as a page-level `<style>` block on every page that renders any of the slots above.

### Alpine `entity` availability

For the standard rendered custom fields:

- `CustomHeader` -- yes
- `CustomDetailBody`, `CustomSidebarFooter`, `CustomRelatedEntities`, `CustomCardFooter`, `CustomCalendarEntry` -- yes
- `CustomSidebar` -- yes
- `CustomPreview` -- yes (`ResourceCategory`)
- `CustomOwnEntities` -- yes (`Category`)
- `CustomStatistics` -- yes (`Category`)
- `CustomDetailFooter` -- yes
- `CustomSummary` -- yes
- `CustomAvatar` -- yes (all three entity types)
- `CustomHoverCard` -- yes; the fragment is initialised with `Alpine.initTree` after injection
- `CustomPanelSummary` -- yes, like `CustomSummary`
- `CustomLightbox` -- yes (`ResourceCategory`)
- `CustomListHeader`, `CustomListFooter`, `CustomListEmpty`, `CustomFormGuide`, `CustomCellHeader` -- no member entity at all; they bind the carrier
- `CustomShareHeader`, `CustomShareFooter` -- no `entity` on the share page; use shortcodes
- `CustomCell` -- no automatic Alpine `entity` wrapper
- `CustomMRQLResult` -- no automatic Alpine `entity` wrapper

Therefore:

- In `CustomHeader`, `CustomSidebar`, `CustomSummary`, and rendered avatars, you can write Alpine-aware markup such as:

```html
<div class="text-sm">
  <span x-text="entity.Name"></span>
</div>
```

- In `CustomMRQLResult`, do not assume `entity` exists. Use shortcodes instead:

```html
<div class="rounded border p-2">
  <strong>[property path="Name"]</strong>
  <span class="text-sm text-stone-500">[meta path="status" hide-empty=true]</span>
</div>
```

## Plugin Injection Slots

These are separate from category custom fields. They are for plugins using `mah.inject(...)`.

Current template slot names:

- `head`
- `page_top`
- `sidebar_top`
- `sidebar_bottom`
- `page_bottom`
- `scripts`
- `group_list_before`
- `group_list_after`
- `resource_list_before`
- `resource_list_after`
- `note_list_before`
- `note_list_after`
- `group_detail_before`
- `group_detail_after`
- `group_detail_sidebar`
- `resource_detail_before`
- `resource_detail_after`
- `resource_detail_sidebar`
- `note_detail_before`
- `note_detail_after`
- `note_detail_sidebar`

Do not confuse these plugin slots with `CustomHeader` or `CustomSidebar`. Category authors fill custom fields. Plugin authors inject into named slots.

## SectionConfig

Use `SectionConfig` to hide native sections that your custom layout already covers.

Defaults:

- missing boolean keys default to `true`
- missing collapsible states default to `"default"`

### Group `SectionConfig`

```json
{
  "ownEntities": {
    "state": "default",
    "ownNotes": true,
    "ownGroups": true,
    "ownResources": true
  },
  "relatedEntities": {
    "state": "default",
    "relatedGroups": true,
    "relatedResources": true,
    "relatedNotes": true
  },
  "relations": {
    "state": "default",
    "forwardRelations": true,
    "reverseRelations": true
  },
  "tags": true,
  "timestamps": true,
  "metaJson": true,
  "merge": true,
  "clone": true,
  "treeLink": true,
  "owner": true,
  "breadcrumb": true,
  "description": true,
  "metaSchemaDisplay": true
}
```

### Resource `SectionConfig`

```json
{
  "technicalDetails": {
    "state": "default"
  },
  "metadataGrid": true,
  "timestamps": true,
  "notes": true,
  "groups": true,
  "series": true,
  "similarResources": true,
  "versions": true,
  "tags": true,
  "metaJson": true,
  "previewImage": true,
  "imageOperations": true,
  "categoryLink": true,
  "fileSize": true,
  "owner": true,
  "breadcrumb": true,
  "description": true,
  "metaSchemaDisplay": true
}
```

### Note `SectionConfig`

```json
{
  "content": true,
  "groups": true,
  "resources": true,
  "timestamps": true,
  "tags": true,
  "metaJson": true,
  "metaSchemaDisplay": true,
  "owner": true,
  "noteTypeLink": true,
  "share": true
}
```

All three also take `calendarDate`, which is not a section: the date the calendar view goes by when the list shows only this carrier. `"created"` (the default), `"updated"`, `"meta.<key>"`, and `"startDate"` or `"endDate"` on a note type. Set it when the schema has a main date, such as `"meta.due"`; the value must be text starting with `YYYY-MM-DD`.

Use cases:

- hide `metaJson` when the raw JSON sidebar adds noise
- hide `metaSchemaDisplay` only if you are intentionally hand-rendering everything
- hide `description` when the custom header fully replaces it
- hide resource `metadataGrid` if your resource header and schema display make it redundant
- hide note `share` only when public sharing and sidebar actions are not relevant

## Schema Features That Work Well

Prefer this supported subset unless the user needs something more advanced:

| Feature | Good for | Notes |
| --- | --- | --- |
| `type` | all fields | use plain scalar/object/array types |
| `title`, `description` | labels and help text | strongly recommended |
| `required` | mandatory fields | keep focused |
| `enum` | simple fixed choices | fine for raw values |
| `oneOf` + `const` + `title` | labeled enums | best for statuses and categories |
| `format` | typed strings | `date`, `date-time`, `time`, `email`, `uri`, `uuid`, `hostname`, `ipv4`, `ipv6`, `regex`, `json-pointer` are surfaced in the editor |
| string constraints | validation | `minLength`, `maxLength`, `pattern`, `default`, `const` |
| number constraints | validation | `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `default`, `const` |
| array constraints | lists | `items`, `minItems`, `maxItems`, `uniqueItems`, `contains`, `prefixItems` |
| object constraints | shape control | `properties`, `required`, `additionalProperties`, `minProperties`, `maxProperties`, `patternProperties` |
| `$defs` + `$ref` | reuse | supported and resolved by the UI |
| `allOf`, `oneOf`, `anyOf` | composition | supported, but keep readable |
| `if` / `then` / `else` | conditional branches | supported; be deliberate about stale-key cleanup |
| `x-display` | display control | Mahresources-specific and very useful |

## `x-display`

Use `x-display` when an object should render as one widget instead of being flattened into multiple rows.

Built-in values:

| Value | Effect |
| --- | --- |
| `url` | force URL renderer |
| `geo` | force geo renderer |
| `daterange` | force date range renderer |
| `dimensions` | force dimensions renderer |
| `raw` | disable shape detection and show key/value grid |
| `none` | same practical effect as `raw` |

Automatic shape detection also exists for these object shapes:

- URL-like objects with `href` and `host` or `hostname`
- geo objects with `latitude` and `longitude` or `lat` and `lng`
- date-range objects with `start` and `end`
- dimensions objects with `width` and `height`

Guidance:

- If an object already matches a built-in shape, you often do not need `x-display`.
- Use `x-display: "raw"` when an object happens to look URL-like or date-range-like but you want the plain flattened/grid view.
- Built-in plugins do not currently ship `mah.display_type(...)` renderers, so `plugin:...` `x-display` values are mainly for future or custom plugins.

## Data Model -> Schema Mapping

Use this mapping when translating a plain-language model:

| Data model shape | Schema pattern | Layout hint |
| --- | --- | --- |
| free text | `type: "string"` | use schema display or `[meta]` |
| short labeled state | labeled enum | use `[meta]` or `data-views:badge` |
| integer score | `type: "integer"` with bounds | use `[meta]`, `meter`, or `progress-input` |
| money | `type: "number"` | render with `data-views:format type="currency"` |
| yes/no | `type: "boolean"` | render with `[meta]` or `meta-editors:toggle` |
| URL | `type: "string", format: "uri"` or URL-shaped object | use schema display or `link-preview` |
| date or datetime | string + `format` | let schema display format it |
| repeated tags/labels | array of strings | use schema display pills or `data-views:list` |
| repeated records | array of objects | use schema display or `data-views:table` |
| nested location | object with `lat`/`lng` or `latitude`/`longitude` | use `x-display: "geo"` if needed |
| date span | object with `start` and `end` | use auto shape detection or `x-display: "daterange"` |
| flexible extras | object with `additionalProperties: true` | keep to a clearly named `extras`, `custom`, or `metadata` branch |

## Schema Authoring Heuristics

Recommended defaults:

- Start with:

```json
{
  "type": "object",
  "properties": {},
  "required": [],
  "additionalProperties": false
}
```

- Add `title` to almost every top-level field.
- Add `description` to fields that users might interpret differently than you do.
- Use a labeled enum for any field the UI will present as a badge, phase, status, priority, or mode.
- Use `additionalProperties: false` on nested objects that represent a stable sub-model.
- Keep truly unstructured spillover under one explicit property, not across the whole root object.

Conditional schema guidance:

- Use `if` / `then` / `else` when one discriminator governs a few dependent fields.
- Use `oneOf` / `anyOf` when the entire object has variant shapes.
- For nested objects that differ between branches, set `additionalProperties: false` on those nested object schemas if you want branch switching to strip stale keys cleanly.

## Layout Composition Heuristics

### `CustomHeader`

Put here:

- title-adjacent status
- 2-5 critical facts
- hero metrics
- quick identity hints

Good tools:

- `[property path="Name"]`
- `[meta path="status"]`
- `data-views:badge`
- `data-views:stat-card`
- `data-views:format`
- small `[mrql]` lists

### `CustomSidebar`

Put here:

- supporting metrics
- inline editors
- recent related items
- charts
- admin-only context

Good tools:

- `meta-editors:*`
- `data-views:count-badge`
- `data-views:bar-chart`
- `data-views:pie-chart`
- `data-views:json-tree`
- `[mrql]`

### `CustomSummary`

Put here:

- compact status
- one-line KPI
- 1-3 tiny badges

Avoid:

- long tables
- many interactive controls
- bulky charts

### `CustomAvatar`

Put here:

- small emblem
- tiny badge
- concise visual identifier

Avoid:

- anything wider than the card avatar area
- complex editors

### `CustomMRQLResult`

Use when an entity should render differently inside `[mrql]` results than on default cards.

Remember:

- no automatic Alpine `entity`
- use static HTML plus shortcodes
- keep it card-sized unless the user explicitly wants a richer result format

## Recommended Full Package Output

When the user wants a complete definition, produce:

```text
Definition type: Category | ResourceCategory | NoteType
Plugins required: [...]

MetaSchema:
{ ... }

SectionConfig:
{ ... }

CustomHeader:
`...`

CustomSidebar:
`...`

CustomSummary:
`...`

CustomAvatar:
`...`

CustomMRQLResult:
`...`
```

Omit fields that are intentionally blank.

## Validation Checklist

- Do the `MetaSchema` paths match every `[meta path="..."]` you used?
- Does the chosen entity type match the intended managed entity?
- Are the plugin shortcodes available from enabled built-in plugins?
- Are you depending on Alpine `entity` only in slots that actually provide it?
- Did you avoid promising group `CustomAvatar` behavior without template changes?
- Did `SectionConfig` hide redundant native sections?
- Is the schema readable enough that another agent can safely maintain it later?
