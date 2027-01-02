---
outputShape: Created NoteType with ID, Name, Description, MetaSchema, SectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/ShareHeader/ShareFooter/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, ApplyTemplatesToShares, CreatedAt, UpdatedAt
exitCodes: 0 on success; 1 on any error
relatedCmds: note-type get, note-type edit, note-types list
---

# Long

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

# Example

  # Create a minimal note type (name only)
  mr note-type create --name "Meeting Minutes"

  # Create with a JSON Schema constraining metadata
  mr note-type create --name "Bug Report" \
    --meta-schema '{"type":"object","properties":{"severity":{"type":"string"}}}'

  # Capture the new ID via jq for follow-up commands
  NT=$(mr note-type create --name "Code Review" --json | jq -r .ID)

  # mr-doctest: create a note type, assert the returned ID is positive
  mr note-type create --name "doctest-nt-create-$$-$RANDOM" --json | jq -e '.ID > 0'
