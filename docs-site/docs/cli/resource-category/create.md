---
title: mr resource-category create
description: Create a new resource category
sidebar_label: create
---

# mr resource-category create

Create a new resource category. `--name` is required; all other flags
are optional, including a plain `--description`, a `--custom-*` flag for
every template slot, and structural fields (`--meta-schema`,
`--section-config`, where `calendarDate` (`created`, `updated` or
`meta.<key>`) sets the date the calendar view goes by and `form` lays out the
create and edit form). Resource categories also support
`--custom-preview` (above the main preview),
`--custom-lightbox` (the lightbox details panel), and `--custom-cell`
with `--custom-cell-header` (an extra column in the resources details table and
its heading).
`--custom-entity-picker-result` sets picker result content, and
`--custom-entity-picker-result-css` sets its companion stylesheet. Selection
controls remain host-owned. Run
`mr resource-category create --help` for the full list with a one-line
description of where each renders. `--custom-css`
is injected as a `<style>` block on detail and list pages. On success
prints a confirmation line with the new ID; pass the global `--json`
flag to emit the full record for scripting.

Use `--custom-detail-title` and `--custom-detail-description` for the
detail page, and `--custom-card-title` and `--custom-card-description`
for list and panel cards. Titles need visible text and static inline
markup. For metadata, use `[meta path="status" inline="true"]`.
Use `--custom-detail-preview` and `--custom-card-preview` for static
artwork inside the existing preview links. Keep Preview Image enabled.
Add `-css` to any of these flags for its page-wide stylesheet.

Use `--custom-entity-picker-result-file` and
`--custom-entity-picker-result-css-file` for UTF-8 file input. Each is mutually
exclusive with its corresponding inline flag. Use `resource-category edit --id`
to update or clear slots later without changing the carrier's identity.

## Usage

```bash
mr resource-category create
```

## Examples

**Create a resource category with just a name**

```bash
mr resource-category create --name "Photos"
```

**Create with a description and capture the ID via jq**

```bash
ID=$(mr resource-category create --name "Scans" --description "scanned documents" --json | jq -r .ID)
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--name` | string | `` | Resource category name (required) **(required)** |
| `--description` | string | `` | Resource category description |
| `--meta-schema` | string | `` | Meta schema JSON |
| `--section-config` | string | `` | JSON controlling which sections are visible on resource detail pages for this category |
| `--custom-detail-title` | string | `` | Replace the resource detail heading text with static inline markup |
| `--custom-detail-title-css` | string | `` | Global CSS for CustomDetailTitle |
| `--custom-detail-description` | string | `` | Replace the resource description on detail pages |
| `--custom-detail-description-css` | string | `` | Global CSS for CustomDetailDescription |
| `--custom-card-title` | string | `` | Replace the resource card title inside its link with static inline markup |
| `--custom-card-title-css` | string | `` | Global CSS for CustomCardTitle |
| `--custom-card-description` | string | `` | Replace the resource description on list and panel cards |
| `--custom-card-description-css` | string | `` | Global CSS for CustomCardDescription |
| `--custom-header` | string | `` | Rendered at the top of the resource detail page |
| `--custom-header-css` | string | `` | Global CSS for CustomHeader |
| `--custom-detail-footer` | string | `` | Rendered at the bottom of the resource detail page, below every built-in section |
| `--custom-detail-footer-css` | string | `` | Global CSS for CustomDetailFooter |
| `--custom-sidebar` | string | `` | Rendered in the resource detail page sidebar |
| `--custom-sidebar-css` | string | `` | Global CSS for CustomSidebar |
| `--custom-summary` | string | `` | Rendered on resource cards in list views, below the title |
| `--custom-summary-css` | string | `` | Global CSS for CustomSummary |
| `--custom-avatar` | string | `` | Replaces the default avatar on resource cards |
| `--custom-avatar-css` | string | `` | Global CSS for CustomAvatar |
| `--custom-hover-card` | string | `` | Rendered in the hover card for a resource link; falls back to --custom-summary when unset |
| `--custom-hover-card-css` | string | `` | Global CSS for CustomHoverCard |
| `--custom-panel-summary` | string | `` | Rendered on resource cards inside another entity's detail page panels instead of --custom-summary; falls back to --custom-summary when unset |
| `--custom-panel-summary-css` | string | `` | Global CSS for CustomPanelSummary |
| `--custom-list-header` | string | `` | Rendered above resource list pages filtered to exactly this resource category, against the resource category itself |
| `--custom-list-header-css` | string | `` | Global CSS for CustomListHeader |
| `--custom-list-footer` | string | `` | Rendered below resource list pages filtered to exactly this resource category, against the resource category itself |
| `--custom-list-footer-css` | string | `` | Global CSS for CustomListFooter |
| `--custom-mrql-result` | string | `` | Template for rendering resources of this resource category in MRQL results |
| `--custom-mrql-result-css` | string | `` | Global CSS for CustomMRQLResult |
| `--custom-entity-picker-result` | string | `` | Template for resource content inside an entity picker result |
| `--custom-entity-picker-result-file` | string | `` | Read --custom-entity-picker-result from a UTF-8 file (mutually exclusive with the inline flag) |
| `--custom-entity-picker-result-css` | string | `` | Global CSS for CustomEntityPickerResult |
| `--custom-entity-picker-result-css-file` | string | `` | Read --custom-entity-picker-result-css from a UTF-8 file (mutually exclusive with the inline flag) |
| `--custom-detail-body` | string | `` | Rendered in the main column of the resource detail page, before the built-in lists |
| `--custom-detail-body-css` | string | `` | Global CSS for CustomDetailBody |
| `--custom-related-entities` | string | `` | Replaces the related entities on the resource detail page: the Related Entities section of a group, the Groups and Notes or Resources panels of a resource or note |
| `--custom-related-entities-css` | string | `` | Global CSS for CustomRelatedEntities |
| `--custom-sidebar-footer` | string | `` | Rendered at the bottom of the resource detail page sidebar |
| `--custom-sidebar-footer-css` | string | `` | Global CSS for CustomSidebarFooter |
| `--custom-card-footer` | string | `` | Rendered at the bottom of resource cards, below the tags |
| `--custom-card-footer-css` | string | `` | Global CSS for CustomCardFooter |
| `--custom-calendar-entry` | string | `` | Replaces the linked name of a resource on a day of the calendar view |
| `--custom-calendar-entry-css` | string | `` | Global CSS for CustomCalendarEntry |
| `--custom-list-empty` | string | `` | Replaces the "no match" message on resource list pages filtered to exactly this resource category, against the resource category itself |
| `--custom-list-empty-css` | string | `` | Global CSS for CustomListEmpty |
| `--custom-form-guide` | string | `` | Rendered above the form that creates or edits a resource of this resource category, against the resource category itself |
| `--custom-form-guide-css` | string | `` | Global CSS for CustomFormGuide |
| `--custom-css` | string | `` | CSS injected as a &lt;style&gt; block on the resource detail page and its list pages |
| `--custom-detail-preview` | string | `` | Replace the image inside the detail preview link with static markup |
| `--custom-detail-preview-css` | string | `` | Global CSS for CustomDetailPreview |
| `--custom-card-preview` | string | `` | Replace the thumbnail inside the card preview link with static markup |
| `--custom-card-preview-css` | string | `` | Global CSS for CustomCardPreview |
| `--custom-preview` | string | `` | Rendered above the built-in preview image, for file types it cannot show |
| `--custom-preview-css` | string | `` | Global CSS for CustomPreview |
| `--custom-lightbox` | string | `` | Rendered in the lightbox details panel; falls back to --custom-sidebar when unset |
| `--custom-lightbox-css` | string | `` | Global CSS for CustomLightbox |
| `--custom-cell` | string | `` | Rendered as one extra cell per row in the resources details table |
| `--custom-cell-css` | string | `` | Global CSS for CustomCell |
| `--custom-cell-header` | string | `` | The heading of the --custom-cell column, as static inline markup, against the resource category itself |
| `--custom-cell-header-css` | string | `` | Global CSS for CustomCellHeader |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Output

Created ResourceCategory object with ID, Name, Description, MetaSchema, AutoDetectRules, sectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Preview/DetailPreview/CardPreview/Lightbox/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/Cell/CellHeader/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, CreatedAt, UpdatedAt

## Exit Codes

0 on success; 1 on any error

## See Also

- [`mr resource-category get`](./get.md)
- [`mr resource-category edit-name`](./edit-name.md)
- [`mr resource-categories list`](../resource-categories/list.md)
