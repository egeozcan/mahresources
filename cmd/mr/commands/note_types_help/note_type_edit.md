---
outputShape: Updated NoteType with ID, Name, Description, MetaSchema, SectionConfig, CustomDetailTitle/DetailDescription/DetailBody/CardTitle/CardDescription/Header/DetailFooter/Sidebar/SidebarFooter/Summary/Avatar/HoverCard/PanelSummary/CardFooter/CalendarEntry/RelatedEntities/ListHeader/ListFooter/ListEmpty/FormGuide/ShareHeader/ShareFooter/MRQLResult/EntityPickerResult/EntityPickerResultCSS/CSS, ApplyTemplatesToShares, CreatedAt, UpdatedAt
exitCodes: 0 on success; 1 on any error
relatedCmds: note-type edit-name, note-type edit-description, note-type get
---

# Long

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

# Example

  # Swap the JSON Schema on note type 1
  mr note-type edit --id 1 \
    --meta-schema '{"type":"object","properties":{"priority":{"type":"string"}}}'

  # Update the custom summary template and confirm via list
  mr note-type edit --id 1 --custom-summary "<div>{{ Note.Name }}</div>"
  mr note-types list --json | jq '.[] | select(.ID == 1).CustomSummary'

  # mr-doctest: create, edit the meta schema, verify from the edit response
  ID=$(mr note-type create --name "doctest-nt-edit-$$-$RANDOM" --json | jq -r '.ID')
  mr note-type edit --id $ID --meta-schema '{"type":"object"}' --json | jq -e '.MetaSchema == "{\"type\":\"object\"}"'
