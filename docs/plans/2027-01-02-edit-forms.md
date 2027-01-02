# Edit forms the family hub controls

## Context

The hub styles how its 25 types are *shown*, but not how they are *edited*: "Edit" opens the host's generic form.
I ran it with a fictional household:

- A to-do at 390 px is 4,168 px high with 32 controls. 25 are metadata, and about half of those say "The hub fills it in",
  including `done_undo` as raw JSON that somebody can break.
- Time is a text field ("24-hour clock, max 5 characters"), days to skip are a typed list of ISO dates, people are typed names.
- URL, Groups, Start Date and the category picker take up the first screen, and nothing can hide or rename them.

The host has `mah.meta_editor` (own controls) and `CustomFormGuide` (text above the form). The hub uses neither.
Settled with you: a small generic form layout goes into mahresources, and the hub sets it. No full template slot.

Result: what matters is first, in the family's words; the rest is folded; bookkeeping cannot be broken by hand.

## Part 1: mahresources (generic, no hub names)

### a. `form` in SectionConfig: the form's own fields

```json
{"form": {"title": "Details", "fields": {"owner": {"label": "Who does it"}, "url": {"state": "off"}, "tags": {"state": "more"}}}}
```

- Keys: group `name description url tags groups owner category`; note `name description startDate endDate tags groups owner category`;
  resource `name description tags groups notes owner category series`. File, URL and storage of an upload are not configurable.
- `state`: `show` (default), `more` (in a closed "More fields" below the metadata), `off` (not shown).
- **Nothing is hidden silently:** an `off` field that holds a value shows under "More fields". Inputs stay in the form, so a save keeps them.
  `name` takes a label only. A `category` that is empty stays in place.
- `title` replaces "Meta Data (Schema Enforced)".
- No new column: SectionConfig already has validation, history, export, CLI, API and plugin writes.
- It follows the category picker, as the form guide does (`src/components/formGuide.js`, `selectorRegistry.observe`).

Files: `models/section_config.go`; new `src/components/formLayout.js`, registered in `src/main.js`; `data-form-field` on the rows of
`templates/create{Group,Note,Resource}.tpl` (Tags / Groups / Notes each get their own wrapper); `sectionConfigForm.js` and its `.tpl`
get an "Edit form" area with state and label per field.

### b. `x-form` in the schema: the metadata fields

| Where | Keyword | Effect |
| --- | --- | --- |
| root | `"x-form": {"groups": [{"key","title","open"}], "extra": "more"}` | Folding groups after the ungrouped fields; undeclared keys and "Add Field" go into a closed group |
| property | `"x-form": {"group": "repeat", "width": "half"}` | Puts it in a group; two halves share a row from 640 px |
| property | `"x-form": {"hidden": true}` | Not drawn, value kept |
| property | `"readOnly": true` (standard JSON Schema) | Drawn as text when it has a value, otherwise not at all; value kept |

- A group's heading counts its filled fields. It opens by itself when a field in it blocks saving, and that field gets the focus.
- `hidden` and `readOnly` are ignored on required fields, so a form can always be saved.
- Schemas without these keywords render as now, except that `readOnly`, ignored until today, takes effect. Release note.

Files: `src/schema-editor/modes/form-mode.ts` (`_renderObject`, submit handler); `shortcodes/schema_extensions.go` (reference, lint, drift test);
docs `meta-schemas.md`, `custom-templates.md`, `plugin-lua-api.md`, and the section-config CLI help.

## Part 2: family hub

### a. Layout for all 25 types (`src/11-taxonomy.lua`, `src/12-schema.lua`)

- Field specs get `form_group`, `half`, `by_hub` (read-only), `internal` (hidden) and `editor`; carriers get `form`. The schema builder writes the keywords.
- `by_hub`: every field described as "filled in by the hub". `internal`: `done_undo`, `round_of`, `bins_of`, `series`, `recipes`.
- Owner is named for what it means: To-do "Who does it", Event "Who it is about", Gift Idea "For whom", ID Document "Holder".
- URL off; Tags, Groups and the category under "More fields". Start and End Date stay for Itinerary and Visit Log, elsewhere off.

| To-do | |
| --- | --- |
| First | Title, Text, Who does it, Due + Time, Status, Repeats + Repeats until, With |
| More about repeating | Turns change, Let go when missed, Counted from done, Not on |
| Filled in by the hub | Last done, Done before, Called off on, ... (only those with a value) |

### b. Controls (new `src/32-editors.lua`, `public/family-hub-editors.js` and `.css`)

Chosen by `x-editor` in the schema, never by pattern, so they touch no other category. Stored values keep today's format.

| Control | Fields | What it does |
| --- | --- | --- |
| `day` | due, follow-up, cancel-by, booked-for, event date | Date input plus Today, Tomorrow, Saturday, In a week |
| `clock` | time, ends at | Native time input, stores `HH:MM`; says "ends the next day" when the end is earlier, no error |
| `people` | with (To-do, Event, Trip) | Household names to tap, free text beside it, "all of us", "in turns with ..." kept and editable |
| `days` | not on | Dates as chips, add and remove; stores `2026-12-23, 2026-12-30` |
| `weekdays` | bin days | Seven toggles |
| `stars` | rating | 1 to 5 as radio buttons, and "none" |
| `lines` | often bought, at home, ready made, needs nothing | One thing per line; stores semicolons |

- Keyboard and screen reader first: native inputs, radios and `aria-pressed` buttons, targets of at least 24 px, every control labelled.
- Names come from `mah.db` as the person signed in, so a limited account sees only people it may open.
- A value a control cannot read is shown as text and never changed until somebody edits it.

### c. Form guide and setup

- One or two sentences above each form (`custom_form_guide`), with a link to the quicker way in the hub where there is one.
- `src/20-setup.lua`: the slot joins `COMMON_SLOTS`, written only when the host knows the field. Version 0.5.0, so the hub asks an administrator to run
  setup again. Schemas and section configs you edited are kept, as always; Reset with schemas applies the new ones.
- Older mahresources: no `mah.meta_editor` means no registration, unknown keywords are ignored, and the form is as today.
  With the plugin disabled, the layout stays and the built-in inputs return.
- README, user guide, `docs/architecture.md`, `docs/costs.md`, new screenshots.

## Done means

- A new to-do at 390 px shows title, who, due, time, repeats and with, and fits in under 1,800 px (4,168 today). No hub field can be typed into.
- Opening and saving any of the 25 types unchanged leaves its metadata equal, undeclared keys (`skipped`, `school_days`, `shares`) included.
- A category without `form` or `x-form` has the same form as before.

## Steps

- [x] Run all suites in both repos for a baseline
- [x] Copy this plan to `docs/plans/2027-01-02-edit-forms.md` in both repos (and run `generate-index.sh` in mahresources)
- [x] Host: SectionConfig `form`, tests first, then the editor UI
- [x] Host: `x-form` and `readOnly`, tests first
- [x] Hub: layout and schema, then controls one by one, then guide and setup
- [x] Docs, screenshots, review section in the plan
- [ ] All suites again; commit and push each repo to `claude/tender-cray-91su6d` (no pull request unless you ask)

The host part must be released first for the full effect; the hub part works without it, with long forms.

## Verification

- **Host:** `make test-go-sharded`; Vitest for `formLayout`, `sectionConfigForm`, `form-mode`; new E2E spec: fold, rename, `off` with a value, switching
  category, a blocking error inside a closed group, save keeps hidden values; axe on the three forms; `test:with-server:all`;
  docs lint and docs-site build; Postgres suite if Docker runs here, otherwise I will say it was not run.
- **Hub:** build check, luacheck, Lua tests in both engines, privacy check; new `edit-forms.spec.ts`: round trip for all 25 types, each control by
  keyboard and by touch, an editor account and a limited one, axe at 1280 and 390; upgrade from 0.4 with one customized schema;
  a run against the host's current `master` binary for the older-host case.
- **By eye:** the same six forms as in my baseline screenshots, before and after, at both widths.

## Not planned

Forms on the hub's own pages (they have theirs), a new control for Repeats, rows of bookings and dinners, hub fields in mass edit, free HTML templates for forms.

## Review

Built as planned: `form` in the section configuration, `x-form` and `readOnly` in the schema. Deviations in the hub's part:

- The `day` control is on the due date of a to-do, the date of an event and the follow-up of a visit. Not on "cancel by" and "booked for":
  Today and Tomorrow mean nothing there.
- Institution and House Manual have no guide above the form. There was nothing useful to say.
- "Ready made" and the other lists of the shopping list all use `lines`.

Found on the way: two browser tests failed by chance and were mended. One compared a file with the number 42, which an id can contain; the other read the
label of an export before its percentage had arrived.
