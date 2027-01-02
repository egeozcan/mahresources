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

- [x] 1. Copy this plan to `docs/plans/2027-01-02-calendar-list-view.md`,
      regenerate the index, install dependencies, run the Go, unit and browser
      suites as a baseline
- [x] 2. Date sources, range and day scopes, and the two list filters
- [x] 3. Month read with limits, nearest month and subtree scope
- [x] 4. Pages, routes, switcher, notice, saved searches, styles
- [x] 5. `CustomCalendarEntry` slot end to end
- [x] 6. `calendarDate` section setting and its form field
- [x] 7. OpenAPI, CLI help, docs, skill
- [x] 8. Full verification and review section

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

## Review

Built as planned. What came out differently, or only came out in the checks at the end:

- **Dates that do not exist.** The first version left `2026-02-30` off the grid but still took it for the closest
  entry, so an empty month could link to another empty month or to itself. Found while timing the queries. The day
  expression now takes only real dates, on both databases (`TestCalendarImpossibleDates` and its Postgres twin).
- **The view switcher on a phone.** Resource lists have five views now, which were wider than 390px, and Calendar was
  cut off. The browser test had looked at notes only. The switcher wraps, and the test covers all three lists.
- **Labels of the date picker.** They wrapped their controls, so the name of a select held all of its options. They are
  separate `label for=` elements now.
- **Two pins moved on purpose.** The three `list*Calendar.tpl` are exempt from `TestListTemplatesHaveAnEmptyBranch`,
  because the empty branch is in `partials/calendar.tpl`, and the size pin of the MRQL reference in the template prompt
  is 21 bytes higher, for the new slot's name.

Fixed along the way, because they failed the browser suite now and then and did so before this work:

- **Note apps lost the keyboard focus after Reload app.** It went to the status line, which is hidden once the app is
  ready. It now goes on into the app.
- Five tests raced with an animation, a timer, a random port or a round corner. Their causes are in the commits.

### Checks

| Suite | Before | After |
|---|---|---|
| Go, SQLite | passed | passed |
| Go, Postgres | not run | passed |
| Vitest | 4008 passed | 4013 passed |
| Playwright: default, auth, cli and cli-doctest | 4243 passed, 7 skipped | 4252 passed, 7 skipped |

In both Playwright runs "passed" leaves out the tests that needed a retry: three before, one after. That one is the
round corner above. It was fixed after the full run and then passed 100 repeats, 20 of them with the panel at rest. The
Postgres Go suite ran before the switcher, empty-list and note-app fixes, none of which touches a query.

On Postgres the browser ran the calendar, timeline, saved search and template slot tests (46 passed), not the whole
suite. The opt-in Firefox and WebKit projects were not run.

Also clean: `css-scan-test.sh`, `check-gofmt.sh`, staticcheck over CI's four tag sets, `mr docs lint`, the generated
OpenAPI file, CLI pages and CLI skill, and a build of the docs site. `go vet` reports one copied lock in
`job_download_progress_test.go`, as it did before.

### Scale

SQLite, 1,000,000 resources, 200,000 of them in the month shown. Seconds for the whole page, over three requests:

| Page | Seconds |
|---|---|
| `/resources`, for comparison | 0.04 to 0.05 |
| `/v1/resources/timeline`, 15 months, for comparison | 1.5 to 1.7 |
| Month of 200,000 by Created | 0.6 to 1.0 |
| Month of 7,055 by Created | 0.06 to 0.09 |
| Month of 186,000 by Updated | 1.6 to 2.4 |
| Month of 200,000 by a metadata key | 1.4 |
| Empty month by Created, with its closest months | 0.03 to 0.04 |
| Empty month by a metadata key, with its closest months | 3.1 to 3.3 |
| The list of one day by Created | 0.05 to 0.06 |
| The list of one day by a metadata key | 0.5 to 0.8 |

A metadata key has no index, so its time grows with the number of rows that the other filters leave. Postgres was not
timed.

### Known differences

- The Timeline counts in UTC and the calendar in the server's local days, so an item created near midnight can be on
  another day there.
- A note with a start and an end date is on one day, not on those between.
