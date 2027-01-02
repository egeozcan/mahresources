# Calendar view for the resource, note and group lists

## Context

The lists can be read as cards, tables, text or a Timeline chart, but not by day.
The Timeline counts created and updated rows per bar. It names no entity and
cannot use a date kept in metadata, such as an event's `date` or a task's `due`.
The `[calendar]` shortcode can, but only where an author wrote one.

This adds a **Calendar** option to the view switcher: one month, each day showing
its entities, placed by a date the reader picks. Categories decide how their
entities look in a day and which date the calendar opens on.

Your decisions: resources, notes and groups only. The category template owns the
whole entry, link included. A category can set its default date.

## What the reader gets

`/resources/calendar`, `/notes/calendar`, `/groups/calendar`, with the same
filters, MRQL bar, List Header and List Footer as the Timeline page.

- **Month.** Prev, Next, Today and a month field. Weeks start on Monday, years
  1000 to 9999, as in `[calendar]`.
- **Date.** Created, Updated, Start date and End date (notes only), then
  *Metadata*: the `date` and `date-time` fields of the category's schema when the
  list is filtered to one category, and "Other key…", a text field that suggests
  keys from `/v1/<entity>/meta/keys`. Suggestions load when that option is chosen,
  because the endpoint scans the table. A Show button applies the choice; changing
  the select alone navigates nowhere.
- **A day.** The date, a count that links to that day's list, up to 3 entries
  ordered by time, then "+N more" with the same link.
- **An empty month** says so and links to the nearest earlier and later month that
  has entries. When there is none, it says no item in this list has that date.
- **Narrow screens.** One column listing only the days that have entries.
- State lives in the address: `calendarMonth=2026-03&calendarDate=meta.due`. Back,
  bookmarks and saved searches work.

### Which day an entity lands on

| Source | Day |
|---|---|
| `created`, `updated` | The server's local date, the one the lists print. `updated` counts only rows edited after creation, as the Timeline does |
| `startDate`, `endDate` | The date as typed |
| `meta.<key>` | The date as written, when the value is text starting with `YYYY-MM-DD`, alone or followed by a time. Dots reach nested keys, as in the metadata filter |

Anything else in a key (numbers, free text, lists, impossible dates) is not placed.

Two differences to know about: the Timeline's bars are UTC, so a row created near
midnight can sit on another day there. And a note with both dates appears on one
day, not across the span.

### The day's list

A day link opens the default list with two new filters, `CalendarDate` and
`CalendarDay=YYYY-MM-DD`, beside the filters already applied. The grid and that
list use the same scope, so the count and the list cannot disagree. This is how
Timeline bars work (`TimelineBucket*`); I did not put the day into the MRQL
expression because that would disable the sidebar form. The list shows a notice
with a link to remove the day, and filter submits keep it. `CalendarDay` without a
valid `CalendarDate` is refused with 400, never ignored. Switching to Calendar or
Timeline drops the day, as it drops a Timeline bar today.

## What the category author gets

**`CustomCalendarEntry`** (with `CustomCalendarEntryCSS`) on categories, resource
categories and note types. It replaces the whole entry, including the built-in
link, so the author links to the item themselves. It is bound to the entity, runs
shortcodes and has the Alpine `entity` variable, like Card Footer. Unset means the
linked name. The editor and docs offer a starter containing the link. It applies
to this view only; `[calendar]` and note calendar blocks are unchanged.

**`calendarDate`** in Section Config: `created`, `updated`, `startDate`,
`endDate` or `meta.<key>`. It applies when the list is filtered to that one
category and the address names no date. Missing or unreadable means `created`. It
gets a field in the section form, and needs no new column or migration.

## Structure

**Query** (new `models/database_scopes/calendar.go`)
- `ParseCalendarDate(entity, raw)`: the one reader of a source.
- `CalendarRange(source, from, to)`: the rows in a day range. Created and updated
  reuse `InstantRange` and `InstantAfter`; metadata gets the date-text guard of
  `mrql/date_period.go`, with key segments bound as parameters.
- `CalendarDay(source, from, to)`: the SQL day expression. Local days use the exact
  offsets from `time.Time.ZoneBounds`, so a clock change inside a month is right on
  both databases.
- The resource, note and group scopes apply `CalendarRange` for
  `CalendarDate`/`CalendarDay`, next to `ApplyTimelineBucket`.

**Read** (new `application_context/calendar_context.go`)
- One window query per month gives the first 3 IDs and the total of every day: at
  most 93 rows however dense the month is. Those entities are then loaded with the
  list's preloads.
- It runs through the scopes and MRQL bounds the Timeline counts use
  (`withMRQLFilterBound`, `listVisibility`). The scoped table sits in a subquery
  that the subtree callback covers, and a test with a group-limited user proves it.

**Page**
- Three providers and routes beside the Timeline ones, three
  `templates/list*Calendar.tpl`, and a shared `partials/calendar.tpl`. The month is
  an ordered list laid out with CSS grid, not a table, because entries hold free
  markup and the narrow layout would strip table semantics. Each day's label
  carries weekday, date and count.
- A small Alpine component for the date picker. Everything else is server-rendered.
- `list_filters.go` (view parameters are not filters, notice, Clear filters),
  `getPathExtensionOptions`, hidden inputs in the sidebar forms,
  `listviews/saved_search.go`, `timeline.js` (drop the day filter).
- Share tokens are stripped from notes before rendering, as the list does.

**Slot.** The same path as `CustomStatistics` (commit `86e7c574`), on all three
carriers: models and DTOs, CRUD and plugin writers, partial-update handling,
archive and group import/export, revisions, AI generation prompts and slot lists,
editors, preview, CLI flags, OpenAPI, test helpers and the category-designer skill.

**Section setting.** `models/section_config.go`, `sectionConfigForm.js`,
`sectionConfigForm.tpl`, and the AI layout description.

**Docs.** New `docs-site/docs/features/calendar-view.md`; updates to custom
templates, shortcodes, template revisions, the API list parameters and CLI help.

## Not included

Week or day views, drag to reschedule, multi-day spans, selection and bulk edit in
the grid (the Timeline has none either), a JSON counts endpoint or CLI command for
the calendar, and calendars for tags, categories and queries.

## Success criteria

1. Every day's count equals the length of the list its link opens, for every
   source, with and without sidebar and MRQL filters, on SQLite and Postgres.
2. A group-limited user sees no entry, count or nearest-month link from outside
   their subtree.
3. A bad MRQL filter shows the banner and an empty calendar, never an unfiltered one.
4. With the slot and the setting unset, every existing page renders as before.
5. The slot and the setting survive edit, partial update, revision restore, copy,
   export and import, and can be set by REST, CLI and plugins.
6. axe finds no violations, every control works by keyboard, and targets are at
   least 24px.

## Steps

- [ ] 1. Copy this plan to `docs/plans/2027-01-02-calendar-list-view.md`,
      regenerate the index, install dependencies, run the Go, unit and browser
      suites as a baseline
- [x] 2. Date sources, range and day scopes, and the two list filters
- [x] 3. Month read with limits, nearest month and subtree scope
- [x] 4. Pages, routes, switcher, notice, saved searches, styles
- [ ] 5. `CustomCalendarEntry` slot end to end
- [ ] 6. `calendarDate` section setting and its form field
- [ ] 7. OpenAPI, CLI help, docs, skill
- [ ] 8. Full verification and review section

Each step starts with its failing tests and ends in its own commit on
`claude/charming-ritchie-4dtwpl`. I will not open a pull request unless you ask.

## Verification

- **Go, both databases:** day placement across a daylight-saving change, offsets
  around midnight, 31 December 9999, impossible and non-date metadata, nested and
  oddly named keys, refused parameters, count against day list, subtree scope, and
  MRQL filter errors and timeouts.
- **Unit:** date picker, section form, Timeline parameter handling.
- **Browser:** pick each source, move between months, open a day, remove the day,
  save and reopen a search, a category with a template and a default date, the
  390px layout, and axe.
- **Scale:** time the month query with 1,000,000 resources, 200,000 of them in one
  month, by created date and by an unindexed key, and report the numbers. An
  unindexed key has to scan the filtered rows, as MRQL does today.
- **By hand:** run the app on seeded data and take screenshots, wide and narrow.
- **Full suites at the end:** Go, unit, browser and accessibility, CLI, Postgres,
  `css-scan-test.sh`, OpenAPI validation, docs lint. Anything I could not run is
  named in the review section.
