---
outputShape: Created Category object with ID (uint), Name (string), Description (string), MetaSchema, sectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/OwnEntities/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, CreatedAt, UpdatedAt
exitCodes: 0 on success; 1 on any error
relatedCmds: category get, category edit-name, categories list
---

# Long

Create a new Category. `--name` is required; `--description` is optional
free-form text. A `--custom-*` flag exists for every category template
slot -- the detail page header, body, sidebar and footers, the list card summary
and footer, the calendar view entry,
the summary on cards inside other detail pages' panels, avatar and hover card, the list page header, footer and empty message, the guide
above the create and edit forms, the Own Entities and Related Entities
section bodies, MRQL result cards, entity picker results, and the CSS that styles them.
`--custom-entity-picker-result` sets picker result content and
`--custom-entity-picker-result-css` sets its companion stylesheet; the host keeps
ownership of selection controls. Each takes
an HTML or template string applied to Groups in this category, except
`--custom-css`, which is injected as a `<style>` block on detail and list
pages. Run `mr category create --help` for the full list with a one-line
description of where each renders. `--meta-schema` and
`--section-config` take JSON strings
controlling structured metadata and which sections render on group
detail pages; `calendarDate` in the section config (`created`, `updated`
or `meta.<key>`) sets the date the calendar view goes by, and its `form` key
lays out the create and edit form, for example
`{"form":{"fields":{"owner":{"label":"Holder"},"url":{"state":"off"}}}}`. On success prints a confirmation line with the new ID;
pass the global `--json` flag to emit the full record for scripting.

Use `--custom-detail-title` and `--custom-detail-description` for the
detail page, and `--custom-card-title` and `--custom-card-description`
for list and panel cards. Titles need visible text and static inline
markup. For metadata, use `[meta path="status" inline="true"]`.
Add `-css` to any of these flags for its page-wide stylesheet.

Use `--custom-entity-picker-result-file` and
`--custom-entity-picker-result-css-file` for UTF-8 file input. Each is mutually
exclusive with its corresponding inline flag. Use `category edit --id` to
update or clear slots later without changing the carrier's identity.

# Example

  # Create a category with just a name
  mr category create --name "Project"

  # Create with a description and capture the ID via jq
  ID=$(mr category create --name "Location" --description "Places you know about" --json | jq -r .ID)

  # mr-doctest: create a category, assert the returned ID is positive
  mr category create --name "doctest-create-$$-$RANDOM" --json | jq -e '.ID > 0'
