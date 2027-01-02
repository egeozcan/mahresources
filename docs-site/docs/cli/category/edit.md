---
title: mr category edit
description: Edit a category
sidebar_label: edit
---

# mr category edit

Partially edit a Category. `--id` is required and must be positive. Only
explicit flags change stored values; an explicit empty string clears a field.
Supports `--name`, `--description`, `--meta-schema`, `--section-config` and
all category `--custom-*` template flags, including
`--custom-entity-picker-result` and `--custom-entity-picker-result-css`.
The picker template supplies content, not selection controls.

Use `--custom-entity-picker-result-file` or
`--custom-entity-picker-result-css-file` to read UTF-8 HTML or CSS from a file.
Each file flag is mutually exclusive with its corresponding inline flag;
an empty file clears the slot. Files are read before any HTTP request.

Change the displayed title or description with `--custom-detail-title`,
`--custom-detail-description`, `--custom-card-title` or
`--custom-card-description`. The stored group name and description stay intact.
Clear the matching `-css` flag separately to remove its page-wide styles.

## Usage

```bash
mr category edit
```

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--id` | uint | `0` | Carrier ID (required) **(required)** |
| `--name` | string | `` | Carrier name |
| `--description` | string | `` | Carrier description |
| `--meta-schema` | string | `` | JSON Schema defining member metadata |
| `--section-config` | string | `` | JSON controlling member detail-page sections |
| `--custom-detail-title` | string | `` | Replace the group detail heading text with static inline markup |
| `--custom-detail-title-css` | string | `` | Global CSS for CustomDetailTitle |
| `--custom-detail-description` | string | `` | Replace the group description on detail pages |
| `--custom-detail-description-css` | string | `` | Global CSS for CustomDetailDescription |
| `--custom-card-title` | string | `` | Replace the group card title inside its link with static inline markup |
| `--custom-card-title-css` | string | `` | Global CSS for CustomCardTitle |
| `--custom-card-description` | string | `` | Replace the group description on list and panel cards |
| `--custom-card-description-css` | string | `` | Global CSS for CustomCardDescription |
| `--custom-header` | string | `` | Rendered at the top of the group detail page |
| `--custom-header-css` | string | `` | Global CSS for CustomHeader |
| `--custom-detail-footer` | string | `` | Rendered at the bottom of the group detail page, below every built-in section |
| `--custom-detail-footer-css` | string | `` | Global CSS for CustomDetailFooter |
| `--custom-sidebar` | string | `` | Rendered in the group detail page sidebar |
| `--custom-sidebar-css` | string | `` | Global CSS for CustomSidebar |
| `--custom-summary` | string | `` | Rendered on group cards in list views, below the title |
| `--custom-summary-css` | string | `` | Global CSS for CustomSummary |
| `--custom-avatar` | string | `` | Replaces the default avatar on group cards |
| `--custom-avatar-css` | string | `` | Global CSS for CustomAvatar |
| `--custom-hover-card` | string | `` | Rendered in the hover card for a group link; falls back to --custom-summary when unset |
| `--custom-hover-card-css` | string | `` | Global CSS for CustomHoverCard |
| `--custom-panel-summary` | string | `` | Rendered on group cards inside another entity's detail page panels instead of --custom-summary; falls back to --custom-summary when unset |
| `--custom-panel-summary-css` | string | `` | Global CSS for CustomPanelSummary |
| `--custom-list-header` | string | `` | Rendered above group list pages filtered to exactly this category, against the category itself |
| `--custom-list-header-css` | string | `` | Global CSS for CustomListHeader |
| `--custom-list-footer` | string | `` | Rendered below group list pages filtered to exactly this category, against the category itself |
| `--custom-list-footer-css` | string | `` | Global CSS for CustomListFooter |
| `--custom-mrql-result` | string | `` | Template for rendering groups of this category in MRQL results |
| `--custom-mrql-result-css` | string | `` | Global CSS for CustomMRQLResult |
| `--custom-entity-picker-result` | string | `` | Template for group content inside an entity picker result |
| `--custom-entity-picker-result-file` | string | `` | Read --custom-entity-picker-result from a UTF-8 file (mutually exclusive with the inline flag) |
| `--custom-entity-picker-result-css` | string | `` | Global CSS for CustomEntityPickerResult |
| `--custom-entity-picker-result-css-file` | string | `` | Read --custom-entity-picker-result-css from a UTF-8 file (mutually exclusive with the inline flag) |
| `--custom-detail-body` | string | `` | Rendered in the main column of the group detail page, before the built-in lists |
| `--custom-detail-body-css` | string | `` | Global CSS for CustomDetailBody |
| `--custom-related-entities` | string | `` | Replaces the related entities on the group detail page: the Related Entities section of a group, the Groups and Notes or Resources panels of a resource or note |
| `--custom-related-entities-css` | string | `` | Global CSS for CustomRelatedEntities |
| `--custom-sidebar-footer` | string | `` | Rendered at the bottom of the group detail page sidebar |
| `--custom-sidebar-footer-css` | string | `` | Global CSS for CustomSidebarFooter |
| `--custom-card-footer` | string | `` | Rendered at the bottom of group cards, below the tags |
| `--custom-card-footer-css` | string | `` | Global CSS for CustomCardFooter |
| `--custom-calendar-entry` | string | `` | Replaces the linked name of a group on a day of the calendar view |
| `--custom-calendar-entry-css` | string | `` | Global CSS for CustomCalendarEntry |
| `--custom-list-empty` | string | `` | Replaces the "no match" message on group list pages filtered to exactly this category, against the category itself |
| `--custom-list-empty-css` | string | `` | Global CSS for CustomListEmpty |
| `--custom-form-guide` | string | `` | Rendered above the form that creates or edits a group of this category, against the category itself |
| `--custom-form-guide-css` | string | `` | Global CSS for CustomFormGuide |
| `--custom-css` | string | `` | CSS injected as a &lt;style&gt; block on the group detail page and its list pages |
| `--custom-own-entities` | string | `` | Replaces the body of the group detail page's Own Entities section |
| `--custom-own-entities-css` | string | `` | Global CSS for CustomOwnEntities |
| `--custom-statistics` | string | `` | Replaces the body of the group detail page's Statistics section |
| `--custom-statistics-css` | string | `` | Global CSS for CustomStatistics |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Updated Category object with ID and template fields under --json; confirmation otherwise

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr category create`](./create.md)
- [`mr category get`](./get.md)
- [`mr category edit-name`](./edit-name.md)
- [`mr category edit-description`](./edit-description.md)
