---
exitCodes: 0 on success; 1 on any error
relatedCmds: resource-categories list, resource get, resources list
---

# Long

A ResourceCategory is a taxonomy label attached to Resources. It has a
name, optional description and presentation slots for the detail page
and cards. You can replace titles, descriptions and preview images
independently, and customize the lightbox and table cells.
See `mr resource-category create --help` for the available slots.
MetaSchema and SectionConfig shape the resource detail pages. The
`calendarDate` of SectionConfig sets the date the calendar view of the
category's resources goes by.
Resource categories are distinct from Categories, which
label Groups.

Use the `resource-category` subcommands to operate on a single category
by ID: fetch it, create a new one, rename or redescribe it, or delete
it. Use `resource-categories list` to discover categories matching
filters.
