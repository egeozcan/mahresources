---
title: mr note-type edit
description: Edit a note type
sidebar_label: edit
---

# mr note-type edit

Edit a note type. `--id` is required; every other flag is optional and
only fields explicitly passed are modified (server-side PATCH
semantics). Use this command when you need to change the `MetaSchema`,
`SectionConfig`, or any of the Custom* rendering fields -- there is a
`--custom-*` flag for each template slot, listed with a one-line
description of where it renders under `mr note-type edit --help`. The
dedicated `edit-name` / `edit-description` commands only touch those two
scoped fields. `--custom-css` is injected as a `<style>` block on detail
and list pages. Use `--custom-entity-picker-result` and
`--custom-entity-picker-result-css` to edit the picker result content and styles.

Because only explicitly-passed flags are sent, passing a `--custom-*`
flag with an empty string is how a slot is cleared; omitting it leaves
the stored value alone. `--section-config ""` is the exception: an empty
section config is ignored rather than stored, so a section config cannot
be cleared from the CLI.

Use `--custom-entity-picker-result-file` and
`--custom-entity-picker-result-css-file` for UTF-8 file input. Each is mutually
exclusive with its corresponding inline flag; an empty file clears the slot.
Files are read before any HTTP request.

Change the displayed title or description with `--custom-detail-title`,
`--custom-detail-description`, `--custom-card-title` or
`--custom-card-description`. The stored note name and description stay intact.
Clear the matching `-css` flag separately to remove its page-wide styles.

## Usage

```bash
mr note-type edit
```

## Examples

**Swap the JSON Schema on note type 1**

```bash
mr note-type edit --id 1 \
  --meta-schema '{"type":"object","properties":{"priority":{"type":"string"}}}'
```

**Update the custom summary template and confirm via list**

```bash
mr note-type edit --id 1 --custom-summary "<div>{{ Note.Name }}</div>"
mr note-types list --json | jq '.[] | select(.ID == 1).CustomSummary'
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--id` | uint | `0` | Note type ID (required) **(required)** |
| `--name` | string | `` | Note type name |
| `--description` | string | `` | Note type description |
| `--meta-schema` | string | `` | JSON Schema defining the metadata structure for notes of this type |
| `--section-config` | string | `` | JSON controlling which sections are visible on note detail pages |
| `--custom-detail-title` | string | `` | Replace the note detail heading text with static inline markup |
| `--custom-detail-title-css` | string | `` | Global CSS for CustomDetailTitle |
| `--custom-detail-description` | string | `` | Replace the note description on detail pages |
| `--custom-detail-description-css` | string | `` | Global CSS for CustomDetailDescription |
| `--custom-card-title` | string | `` | Replace the note card title inside its link with static inline markup |
| `--custom-card-title-css` | string | `` | Global CSS for CustomCardTitle |
| `--custom-card-description` | string | `` | Replace the note description on list and panel cards |
| `--custom-card-description-css` | string | `` | Global CSS for CustomCardDescription |
| `--custom-header` | string | `` | Rendered at the top of the note detail page |
| `--custom-header-css` | string | `` | Global CSS for CustomHeader |
| `--custom-detail-footer` | string | `` | Rendered at the bottom of the note detail page, below every built-in section |
| `--custom-detail-footer-css` | string | `` | Global CSS for CustomDetailFooter |
| `--custom-sidebar` | string | `` | Rendered in the note detail page sidebar |
| `--custom-sidebar-css` | string | `` | Global CSS for CustomSidebar |
| `--custom-summary` | string | `` | Rendered on note cards in list views, below the title |
| `--custom-summary-css` | string | `` | Global CSS for CustomSummary |
| `--custom-avatar` | string | `` | Replaces the default avatar on note cards |
| `--custom-avatar-css` | string | `` | Global CSS for CustomAvatar |
| `--custom-hover-card` | string | `` | Rendered in the hover card for a note link; falls back to --custom-summary when unset |
| `--custom-hover-card-css` | string | `` | Global CSS for CustomHoverCard |
| `--custom-panel-summary` | string | `` | Rendered on note cards inside another entity's detail page panels instead of --custom-summary; falls back to --custom-summary when unset |
| `--custom-panel-summary-css` | string | `` | Global CSS for CustomPanelSummary |
| `--custom-list-header` | string | `` | Rendered above note list pages filtered to exactly this note type, against the note type itself |
| `--custom-list-header-css` | string | `` | Global CSS for CustomListHeader |
| `--custom-list-footer` | string | `` | Rendered below note list pages filtered to exactly this note type, against the note type itself |
| `--custom-list-footer-css` | string | `` | Global CSS for CustomListFooter |
| `--custom-mrql-result` | string | `` | Template for rendering notes of this note type in MRQL results |
| `--custom-mrql-result-css` | string | `` | Global CSS for CustomMRQLResult |
| `--custom-entity-picker-result` | string | `` | Template for note content inside an entity picker result |
| `--custom-entity-picker-result-file` | string | `` | Read --custom-entity-picker-result from a UTF-8 file (mutually exclusive with the inline flag) |
| `--custom-entity-picker-result-css` | string | `` | Global CSS for CustomEntityPickerResult |
| `--custom-entity-picker-result-css-file` | string | `` | Read --custom-entity-picker-result-css from a UTF-8 file (mutually exclusive with the inline flag) |
| `--custom-detail-body` | string | `` | Rendered in the main column of the note detail page, before the built-in lists |
| `--custom-detail-body-css` | string | `` | Global CSS for CustomDetailBody |
| `--custom-related-entities` | string | `` | Replaces the related entities on the note detail page: the Related Entities section of a group, the Groups and Notes or Resources panels of a resource or note |
| `--custom-related-entities-css` | string | `` | Global CSS for CustomRelatedEntities |
| `--custom-sidebar-footer` | string | `` | Rendered at the bottom of the note detail page sidebar |
| `--custom-sidebar-footer-css` | string | `` | Global CSS for CustomSidebarFooter |
| `--custom-card-footer` | string | `` | Rendered at the bottom of note cards, below the tags |
| `--custom-card-footer-css` | string | `` | Global CSS for CustomCardFooter |
| `--custom-calendar-entry` | string | `` | Replaces the linked name of a note on a day of the calendar view |
| `--custom-calendar-entry-css` | string | `` | Global CSS for CustomCalendarEntry |
| `--custom-list-empty` | string | `` | Replaces the "no match" message on note list pages filtered to exactly this note type, against the note type itself |
| `--custom-list-empty-css` | string | `` | Global CSS for CustomListEmpty |
| `--custom-form-guide` | string | `` | Rendered above the form that creates or edits a note of this note type, against the note type itself |
| `--custom-form-guide-css` | string | `` | Global CSS for CustomFormGuide |
| `--custom-css` | string | `` | CSS injected as a &lt;style&gt; block on the note detail page and its list pages |
| `--custom-share-header` | string | `` | Rendered above a note on its public share page instead of --custom-header; shows only when ApplyTemplatesToShares is on |
| `--custom-share-header-css` | string | `` | Global CSS for CustomShareHeader |
| `--custom-share-footer` | string | `` | Rendered below a note on its public share page; shows only when ApplyTemplatesToShares is on |
| `--custom-share-footer-css` | string | `` | Global CSS for CustomShareFooter |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Updated NoteType with ID, Name, Description, MetaSchema, SectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/ShareHeader/ShareFooter/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, ApplyTemplatesToShares, CreatedAt, UpdatedAt

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr note-type edit-name`](./edit-name.md)
- [`mr note-type edit-description`](./edit-description.md)
- [`mr note-type get`](./get.md)
