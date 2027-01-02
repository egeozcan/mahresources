---
title: mr note-type create
description: Create a new note type
sidebar_label: create
---

# mr note-type create

Create a new note type. `--name` is required; all other fields are
optional. Pass a JSON Schema string to `--meta-schema` to constrain the
metadata shape of Notes of this type, and a JSON object to
`--section-config` to control which sections render on note detail
pages; its `calendarDate` (`created`, `updated`, `startDate`, `endDate` or
`meta.<key>`) sets the date the calendar view goes by, and its `form` key lays
out the create and edit form. There is a `--custom-*` flag for every note type template slot --
the detail page header, body, sidebar, related entities and footers, the list card summary, the
summary on cards inside other detail pages' panels, avatar and hover card, the card footer, the calendar view entry, the list page header, footer and
empty message, the guide above the create and edit forms, the public share page
header and footer, MRQL result cards, and entity
picker results. `--custom-entity-picker-result` sets picker content and
`--custom-entity-picker-result-css` sets its stylesheet; selection controls
remain host-owned.
Each accepts raw HTML or a template string that the server injects into
note pages and MRQL result cards; `--custom-css` is injected as a
`<style>` block on detail and list pages. Run
`mr note-type create --help` for the full list with a one-line
description of where each renders.

On success prints a confirmation line with the new ID; pass the global
`--json` flag to emit the full created record for scripting.

Use `--custom-detail-title` and `--custom-detail-description` for the
detail page, and `--custom-card-title` and `--custom-card-description`
for list and panel cards. Titles need visible text and static inline
markup. For metadata, use `[meta path="status" inline="true"]`.
Add `-css` to any of these flags for its page-wide stylesheet.

Use `--custom-entity-picker-result-file` and
`--custom-entity-picker-result-css-file` for UTF-8 file input. Each is mutually
exclusive with its corresponding inline flag.

## Usage

```bash
mr note-type create
```

## Examples

**Create a minimal note type (name only)**

```bash
mr note-type create --name "Meeting Minutes"
```

**Create with a JSON Schema constraining metadata**

```bash
mr note-type create --name "Bug Report" \
  --meta-schema '{"type":"object","properties":{"severity":{"type":"string"}}}'
```

**Capture the new ID via jq for follow-up commands**

```bash
NT=$(mr note-type create --name "Code Review" --json | jq -r .ID)
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--name` | string | `` | Note type name (required) **(required)** |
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

Created NoteType with ID, Name, Description, MetaSchema, SectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/ShareHeader/ShareFooter/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, ApplyTemplatesToShares, CreatedAt, UpdatedAt

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr note-type get`](./get.md)
- [`mr note-type edit`](./edit.md)
- [`mr note-types list`](../note-types/list.md)
