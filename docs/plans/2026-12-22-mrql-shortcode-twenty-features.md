# Twenty MRQL and shortcode features

## How the twenty were chosen

Two rounds of proposals were scored by a reviewer who had not written them, on usefulness and intuitiveness, with the code open and each "silently wrong today" claim checked. The bar was 9.0 on both axes, not rounded. 30 specs were scored in the first round and 30 in the second; two were amended and scored once more. The features below are the ones that passed and are built here. Scores are the reviewer's, for the text as it was specified.

| # | Feature | Kind | Usefulness | Intuitiveness |
|---|---|---|---|---|
| 1 | Categories and note types match by name | MRQL | 9.6 | 9.2 |
| 2 | A date means the whole day, month or year | MRQL | 9.3 | 9.0 |
| 3 | Named periods: `TODAY()`, `LAST_MONTH()` | MRQL | 9.1 | 9.0 |
| 4 | Future dates: `+14d`, and relative dates on Meta | MRQL | 9.2 | 9.0 |
| 5 | `ownResources` and `ownNotes` on groups | MRQL | 9.2 | 9.1 |
| 6 | Conditions on linked entities: `resources.contentType` | MRQL | 9.3 | 9.0 |
| 7 | `scope` as a condition: `scope != "Archive"` | MRQL | 9.1 | 9.0 |
| 8 | Word search on real text, and `invoi*` | MRQL | 9.6 | 9.1 |
| 9 | Value completion: real names while typing | MRQL | 9.5 | 9.3 |
| 10 | Hints for unknown names, "did you mean" | MRQL | 9.3 | 9.0 |
| 11 | `$this.id` and friends inside a query | shortcode | 9.5 | 9.1 |
| 12 | Owner and Tags work in query results | shortcode | 9.5 | 9.2 |
| 13 | `[conditional item=]` inside `[each]` and `[relations]` | shortcode | 9.4 | 9.2 |
| 14 | `[conditional before= after= on=]` | shortcode | 9.4 | 9.1 |
| 15 | `[conditional tag=]` | shortcode | 9.2 | 9.2 |
| 16 | `[thumbnail]` | shortcode | 9.4 | 9.1 |
| 17 | `columns=` and `labels=` for `format="table"` | shortcode | 9.2 | 9.1 |
| 18 | `value="total"` and `aggregate="total"` | shortcode | 9.1 | 9.1 |
| 19 | `pager="true"` on `[mrql]` | shortcode | 9.1 | 9.0 |
| 20 | `[gallery]` | shortcode | 9.1 | 9.0 |

## Rules for all of them

- **Confinement.** A group-limited user never sees, counts, sorts by or infers a row outside their subtree. Hidden looks like missing, also under `!=`, `NOT`, hints, completion and errors. Each feature that reads another row has a confined-user test.
- **Both databases.** Every MRQL feature has result tests on SQLite and PostgreSQL.
- **Note-app grants.** A visitor's `$param` must not be able to probe a value the grant does not project. New constructs are refused in grants unless listed otherwise here: whole-day dates, named periods and future dates follow the field rules; category names are allowed where the field is; `scope` conditions, linked fields and own contents are refused.
- **A failed or refused lookup never reads as empty.** It renders the unavailable comment and takes no branch.
- **One parse function per shortcode**, used by the renderer and the linter, so the page and the editor say the same thing.
- **Millions of rows.** Lookups are one batch per result set, never one per row. No full-table scan is added to a page render or a keystroke.

## Behaviour and success criteria

### MRQL

1. **Category names.** `category = "Photos"`, `noteType IN ("Meeting", 7)`, `!=`, `~`, `NOT IN`, and after `owner.`, `parent.`, `children.`, `ancestors.`, `descendants.`. Numbers stay IDs; quoted digits match the ID or a category of that name. A negated name includes rows without a category (the `owner != "x"` rule), a negated ID does not. Ordering operators with a name are an error. No text value is ever bound against the bigint column.
2. **Whole days.** On datetime fields `YYYY-MM-DD`, `YYYY-MM` and `YYYY` name a period. `=` is inside, `<=` and `BETWEEN` include the last day, `>` starts after it, `>=` and `<` are unchanged. HAVING, bound parameters, traversal leaves and `COUNT_IF` follow the same table. An impossible date is an error. The filter bar's `...Before` fields keep their meaning. `created > "2026-01-01"` gets an editor hint that it starts on 2 January.
3. **Named periods.** `TODAY() YESTERDAY() TOMORROW()` and `THIS_ LAST_ NEXT_` with `WEEK() MONTH() YEAR()`, Monday weeks, server time zone, one `now` per translation. They work on Meta dates with a shape guard; text that is not a date never matches.
4. **Future dates.** `+14d`, `+2w`, `+3m`, `+1y`. On Meta, offsets and `START_OF_*()` are calendar days. `NOW()` on Meta compares the moment when the stored value has a time and treats a bare date as the whole day, so "due today" is not overdue and a 15:00 appointment is still ahead at 10:00. No hour unit: next to it `-30m` would read as minutes.
5. **Own contents.** `ownResources` and `ownNotes` on groups, with names, IDs, `IN`, `IS EMPTY` and `.count`. Completion labels related and owned apart, the reference has both in one table, and the related forms get a hint.
6. **Linked fields.** One step and one leaf after `resources.`, `notes.`, `groups.`, `ownResources.`, `ownNotes.`. True when at least one linked item matches; negated operators mean no linked item does. `shared` is refused.
7. **Scope condition.** `scope =`, `!=`, `IN`, `NOT IN` a group, by ID or name, resolved by the same code and with the same errors as `SCOPE`. An unresolved node fails closed in the translator. `InsertScopeClause` tells the condition from the clause.
8. **Word search.** On SQLite `TEXT ~` keeps every letter and digit and quotes each word, so `report.pdf`, `covid-19`, `über`, `東京` and `IMG_001` work and `NOT` is a word. A trailing `*` matches the start of a word on both databases. Text without a letter or digit matches nothing instead of everything. The relevance key uses the same expression, and quoting there is tested with `'` and `"`.
9. **Value completion.** Real tags, groups, categories, note types, content types, Meta keys and Meta values, in `/mrql` and the list filter bar, scoped to the caller, bounded at 150 ms, falling back to the static list. Positions are UTF-16 units.
10. **Unknown names.** Execution, `/validate` and the CLI (stderr) say `No tag named "vacaton". Did you mean "vacation"?`. Rows, status and validity do not change. A name being typed is not reported.

### Shortcodes

11. **`$this`.** `$this.id`, `.name`, `.owner`, `.category`, `.meta.<path>` in `[mrql query=]`, `[conditional mrql=]` (and numbered and elseif forms), `[using query=]`, `[gallery query=]`. Values are bound, never pasted. A missing value gives an empty result, also under `!=`. `[chart]`, `[pivot]` and `[calendar]` say that they do not support it.
12. **Relations in results.** `Owner`, `Owner.Category`, `Owner.Owner`, `Tags` and `Series` load on first use, one statement per relation and result set. A relation that could not be loaded (budget, error, timeout) renders the visible inline query error, never `default`; a surface that cannot run queries renders the unavailable comment.
13. **Item conditions.** `item="done"`, `item="."`, in every branch, with every operator. `item=""` and use outside a loop are errors.
14. **Date conditions.** `before`, `after`, `on` with `today`, `yesterday`, `tomorrow`, a date, a signed offset, `now` or a full time. Day operands compare calendar days for dates and timestamps alike.
15. **Tag conditions.** An exact, case-insensitive test. If the tags cannot be loaded, no branch renders.
16. **`[thumbnail]`.** `size`, `height`, `alt`, with the cache key and an `alt` always present.
17. **Table columns.** Every MRQL field valid for the entity, `<relation>.count` and `meta.<path>`, up to 12, with `labels`. Column and row header scopes, keyboard-reachable scroll region.
18. **Totals.** Every match the viewer may see, ignoring any limit. Lint flags `value="count"` on a list, a `LIMIT` that `[mrql]` replaces, and thresholds the limit makes unreachable.
19. **Pager.** Previous and Next swap the block in place through the sealed deferred token. The offset is part of the budget cache key.
20. **`[gallery]`.** Owned plus linked images of a group, linked images of a note, or a query's images, opening in the lightbox, also after a `[lazy]` insertion.

## Not built, and why

- Scored below the bar on usefulness, with no change that would lift them: `[create]`, `[breadcrumb]`, `[media]`, `[tags editable]`, `[each sort=]`, partial arguments, `relation-in`, `NULLS LAST`, comments, parameters everywhere, sort by owner, field comparison, `HAS` for Meta lists, why-empty.
- `query-limit` (respect a `LIMIT` in an `[mrql]` query): a saved query with `LIMIT 1000` would start rendering a thousand templates per card. Only the lint warning is kept, in 18.
- Within reach but not needed for the twenty: `[description]`, forgiving field names in shortcodes, export columns, case-insensitive sort.
- `unicode-case`: on SQLite `name ~ "über"` misses "Über", because `LOWER` folds ASCII only. It passed, but it is a repair and not a feature, so it is reported on the pull request and left alone.

## Work

- [x] Baselines on `master`: Go on SQLite, vitest
- [x] Foundation: `/validate` and `/complete` on the scoped context, hint type and static rule list
- [ ] Dates (2, 3, 4)
- [ ] Names and links (1, 5, 6)
- [ ] Scope condition and hints (7, 10)
- [ ] Word search (8)
- [ ] Value completion (9)
- [ ] Relation loader, tag condition, table columns (12, 15, 17)
- [ ] Item and date conditions (13, 14)
- [ ] `$this`, totals, pager (11, 18, 19)
- [ ] Thumbnail and gallery (16, 20)
- [ ] Merge, regenerate CLI docs, skills and OpenAPI
- [ ] Review rounds until no P0 or P1 is left
- [ ] Go on SQLite and PostgreSQL, vitest, browser, accessibility and CLI E2E

## Review

_Filled in at the end._
