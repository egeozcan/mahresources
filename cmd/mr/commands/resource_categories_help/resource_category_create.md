---
outputShape: Created ResourceCategory object with ID, Name, Description, MetaSchema, AutoDetectRules, sectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Preview/DetailPreview/CardPreview/Lightbox/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/Cell/CellHeader/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, CreatedAt, UpdatedAt
exitCodes: 0 on success; 1 on any error
relatedCmds: resource-category get, resource-category edit-name, resource-categories list
---

# Long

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

# Example

  # Create a resource category with just a name
  mr resource-category create --name "Photos"

  # Create with a description and capture the ID via jq
  ID=$(mr resource-category create --name "Scans" --description "scanned documents" --json | jq -r .ID)

  # mr-doctest: create a resource category, assert the returned ID is positive
  mr resource-category create --name "doctest-rc-create-$$-$RANDOM" --json | jq -e '.ID > 0'
