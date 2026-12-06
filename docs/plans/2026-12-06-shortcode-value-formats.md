# Plan: twenty new value formats for shortcodes (revision 1)

> **Pitch:** Template authors can already write `format="date"` or `format="filesize"` on a value. This adds twenty more formats with their own attributes, so a Unix timestamp becomes a date, `5400` seconds becomes `1h 30m`, `1234567` becomes `1.2M` or `$1,234,567.00`, a tag list becomes `a, b and 3 more`, and a name becomes `AL`, without a plugin or a `[calc]` workaround.

## 1. What exists today

Four shortcodes emit one bare value through one formatter:

| Shortcode | Value source | Formatter entry |
|---|---|---|
| `[property path=…]` | Go struct field (reflection) | `formatPropertyValue` (`shortcodes/property_handler.go:117`) |
| `[meta path=… inline="true"]` | decoded Meta JSON | `formatJSONScalarObserved` (`meta_handler.go:156`) |
| `[item]` | `[each]`/`[relations]` element (JSON-shaped) | `formatJSONScalarObserved` (`each_handler.go:270`) |
| `[mrql value=…]` | MRQL scalar (string on SQLite, `time.Time` on PG) | `formatJSONScalarObserved` (`mrql_handler.go:143`) |

They accept `format=date|datetime|time|filesize` and `layout=`. An unknown format passes the value through unchanged, and lint says nothing about it. `[calc]` has its own strict `format=number|grouped|percent` with `decimals=` (`calc_handler.go:578-642`); an unknown value is an error marker there.

The formatter's callers escape the result (unless `raw="true"` on a trusted source), the privacy-mode observer reports text made from numbers, booleans and times (`formatJSONScalarObserved`, `observeFormattedProperty`), and the render meter charges the output.

## 2. Decisions

1. **Formats, not new shortcodes.** Each idea is a `format=` value on the four value shortcodes above, with its own attributes. Twenty new shortcodes would each need their own value source (`path`/`field`/`item`), escaping, `default=`, `raw=`, lint and docs, all of which the four already have. A format added once works on all four.
2. **One table drives everything.** `shortcodes/value_formats.go` holds a table `valueFormats` of `{name, attrs, inputs, description, example}`. The renderer dispatches on it, lint checks against it, and `BuiltinDocs()` builds the `format` enum and the format attributes of all four shortcodes from it, so docs, lint and autocomplete cannot drift from the code.
3. **The formatter takes a spec.** `formatPropertyValue(v, format, layout)` and `formatJSONScalar(v, format, layout)` become `(v, spec formatSpec)`, where `formatSpec` is `{Format, Layout string; Attrs map[string]string}` built by `formatSpecFrom(sc.Attrs)`. The four call sites change one line each. `inspect_handler.go`'s two calls pass the zero spec.
4. **Old behavior is unchanged.** `date`, `datetime`, `time`, `filesize`, `layout=` and the pass-through of unknown types keep their current output byte for byte unless a new attribute (`unit=`, `tz=`) is set. Existing tests stay green unmodified.
5. **Non-matching input passes through**, as today: a string under `format="currency"` that is not a number renders as written. A format never renders an error marker on the four value shortcodes (they sit inside sentences and attributes); lint reports what it can see statically.
6. **Numeric strings count as numbers** for the numeric formats, using `[calc]`'s anchored pattern `calcNumericString` and its 64-byte bound. Meta often stores `"1200"`. This is safe for `[property]` too: no existing template uses the new names, so parsing a string field only happens where an author asked for a numeric format.
7. **English only, not locale-aware**, like `[calc] grouped`. Separators and symbols are attributes; words (`ago`, `hours`, `st`/`nd`, `Yes`/`No`, `more`) are English, and the ones a template is likely to want in another language are attributes (`yes`/`no`, `one`/`other`/`zero`, `more`, `last`).
8. **`[calc]` gains the number-input formats** (`grouped` and `percent` keep calc's current output; `currency`, `compact`, `ordinal`, `roman`, `duration`, `plural`, `filesize` are added) by routing its result through the same formatter. Calc's strictness stays: an unknown format is still its error marker.
9. **`tz=` needs tzdata.** The Docker runtime (`alpine:3.19`, no `tzdata` package) has no zoneinfo, so `time.LoadLocation("Europe/Berlin")` fails there today. `main.go` imports `_ "time/tzdata"` (about 450 KB of binary), which also fixes `calendar_cache.go:234` in that image. Locations are cached in a `sync.Map` keyed by name; only successful loads of names up to 64 bytes are cached, so the cache is bounded by the zone database.
10. **Time-dependent formats read a package clock** `var formatNow = time.Now` so tests pin it. Rendering is per request (the MRQL render cache is request-scoped), so `relative` and `age` are current on each page load. A `[lazy]` body renders when it is fetched, which is also current.

## 3. The twenty formats

Shared attributes, accepted by every format that reads them:

| Attribute | Applies to | Meaning |
|---|---|---|
| `unit` | `unix`, `relative`, `age`, `date`, `datetime`, `time` (epoch input); `duration` (length input) | Epoch: `s` (default for `unix`/`relative`/`age`) or `ms`. Duration: `ms`, `s` (default), `min`, `h`, `d`. On `date`/`datetime`/`time`, a number is read as an epoch **only** when `unit=` is set (decision 4). |
| `tz` | `unix`, `date`, `datetime`, `time`, `layout=`, `age` | IANA zone, e.g. `Europe/Berlin`. Converts before formatting. Default: the value's own zone (`time.Time`), UTC for an epoch or a zone-less string. Unknown zone: ignored (lint warns). |
| `decimals` | `grouped`, `percent`, `currency`, `compact`, `duration` (seconds fraction no; see below) | Whole number 0-10. |
| `thousands` / `point` | `grouped`, `currency`, `plural` (its count) | Group separator (default `,`; `none` for none) and decimal mark (default `.`). At most 4 runes each. |

### Time and duration

| # | Format | Input | Output (examples) | Own attributes |
|---|---|---|---|---|
| 1 | `unix` | number or numeric string, seconds since 1970 (or ms with `unit="ms"`) | `1733493780` → `2024-12-06 14:03` | `unit`, `tz`, plus `layout=` to reshape (e.g. `layout="Jan 2, 2006"`). Years outside 1-9999 pass through. |
| 2 | `relative` | `time.Time`, timestamp string, or epoch number | `3 days ago`, `in 2 hours`, `just now` (under 45 s) | `unit`, `precision` (1 or 2 units, default 1: `2 days 4 hours ago`) |
| 3 | `age` | same as `relative` | Whole years elapsed: birthday `1990-02-28` on `2026-02-27` → `35`. A 29 Feb birthday has its birthday on 1 Mar in common years. Future dates pass through. | `unit`, `tz` |
| 4 | `duration` | number or numeric string | `5400` → `1h 30m`; `style="long"` → `1 hour, 30 minutes`; `style="clock"` → `1:30:00`; `450` with `unit="ms"` → `450ms` | `unit`, `style` (`short` default, `long`, `clock`), `precision` (largest units kept, 1-4, default 2; dropped units round the last kept one half-up). Units: d, h, m, s, and ms only when the whole value is under 1 s. Negative values get a leading `-`. `clock` ignores `precision` and shows `h:mm:ss`, or `m:ss` under an hour, with days folded into hours. |

### Numbers

| # | Format | Input | Output | Own attributes |
|---|---|---|---|---|
| 5 | `grouped` | number | `1234567.891` → `1,234,567.891`; `decimals="2" thousands="." point=","` → `1.234.567,89` | `decimals`, `thousands`, `point`. Same as `[calc] format="grouped"`, which gains `thousands`/`point`. Unset `decimals` keeps up to 10 fraction digits, trailing zeros dropped (calc's rule). |
| 6 | `percent` | number (a fraction) | `0.256` → `25.6%` | `decimals`. Same output as `[calc] format="percent"`. |
| 7 | `currency` | number | `1234.5` with `code="EUR"` → `€1,234.50`; `code="JPY"` → `¥1,235`; `code="XYZ"` → `XYZ 1,234.50`; `-5` → `-$5.00` | `code` (ISO 4217, default `USD`), `symbol` (overrides the table), `position` (`before` default, `after` → `1,234.50 €`), `decimals` (default: the code's minor units from a built-in table of the ~30 common codes, else 2), `thousands`, `point`. |
| 8 | `compact` | number | `999` → `999`, `1234` → `1.2K`, `1250000` → `1.3M`, `-4.5e9` → `-4.5B`, then `T` | `decimals` (default 1, trailing zeros dropped). Rounds half away from zero and carries (999950 → `1M`). |
| 9 | `ordinal` | whole number | `1st`, `2nd`, `3rd`, `11th`, `112th`, `-1st` | none. A fraction passes through. |
| 10 | `roman` | whole number 1-3999 | `14` → `XIV`, `case="lower"` → `xiv` | `case` (`upper` default, `lower`). Out of range passes through. |
| 11 | `plural` | number | `3` with `one="photo"` → `3 photos`; `1` → `1 photo`; `0` with `zero="No photos"` → `No photos` | `one` (required, lint error without it), `other` (default `one` + `s`), `zero` (whole replacement text for 0), `thousands`/`point` for the count. 1 and -1 take `one`. |

### Booleans and text

| # | Format | Input | Output | Own attributes |
|---|---|---|---|---|
| 12 | `yesno` | `bool`, `"true"`/`"false"` (any case) | `Yes` / `No` | `yes`, `no` labels. Other input passes through; nil uses `default=`. |
| 13 | `upper` | string (any scalar is formatted first) | `ada` → `ADA` | none. Unicode-aware (`strings.ToUpper`). |
| 14 | `lower` | string | `ADA` → `ada` | none |
| 15 | `title` | string | `ada lovelace` → `Ada Lovelace` | none. Upper-cases the first letter of each whitespace-separated word and leaves the rest as written (`McDonald` stays). |
| 16 | `truncate` | string | `length="20"` → `The quick brown fox…` | `length` (runes, 1-1000, default 50), `ellipsis` (default `…`, may be empty). Cuts at the last whitespace inside the limit when that keeps at least half of it, else mid-word; trailing whitespace and punctuation `,;:` before the ellipsis are trimmed. Shorter text is unchanged. |
| 17 | `initials` | string | `Ada King Lovelace` → `AL` | `max` (1-4, default 2): first letters of the first `max-1` words and the last word, upper-cased; words starting with a non-letter are skipped. |
| 18 | `mask` | string (or number) | `DE89370400440532013000` → `••••••••••••••••••3000` | `keep` (0-64, default 4, visible runes at the end), `char` (one rune, default `•`). Presentation only: the docs say plainly that the full value is still in Meta and readable wherever Meta is. |
| 19 | `domain` | URL string | `https://www.example.com:8080/a?b` → `example.com` | `www` (`strip` default, `keep`). A string that does not parse as an absolute URL with a host passes through. |
| 20 | `list` | array (JSON `[]any`, Go slice) | `["a","b","c","d","e"]` with `max="3" last=" and "` → `a, b, c and 2 more` | `sep` (default `, `), `last` (separator before the last shown item, default = `sep`), `max` (1-100; items beyond are summarized), `more` (summary word, default `more`, rendered as `N more`). Elements render as they do today (`formatFieldValue`); a non-array passes through. |

The privacy-mode observer keeps its rule by source type: text made from a number, boolean or `time.Time` is reported; text made from a string (`upper`, `truncate`, `mask`, …) is not. A masked Placeholder passed through a text format comes out transformed, which only means the preview shows a transformed Placeholder.

## 4. Lint (`shortcodes/lint.go`)

New checks on `[property]`, `[meta inline]`, `[item]`, `[mrql value=]` and `[calc]`, all warnings except where noted:

1. Unknown `format=` value: "`format="x"` is not a known format; the value renders unformatted". (`[calc]` keeps its error; `[mrql]` without `value=` keeps validating layouts as today.)
2. A format attribute that the chosen format does not read: "`code=` has no effect with `format="grouped"`". Uses the table's `attrs`. Shortcode-owned attributes with the same name are exempt (`[mrql] limit` etc. do not overlap, checked by a test).
3. Bad attribute values: `unit` outside its format's set, `tz` that `time.LoadLocation` rejects, `decimals`/`length`/`max`/`keep`/`precision` out of range or not whole, `char` not one rune, `thousands`/`point` over 4 runes, `case`/`style`/`position`/`www` outside their enums, `code` not 3 ASCII letters.
4. `format="plural"` without `one=`: **error** (it renders nothing useful).
5. `[meta]` without `inline="true"`: the existing "format/layout is ignored" warning extends to every format attribute.

## 5. Docs and the other surfaces

- `shortcodes/builtin_docs.go`: the `format` enum and format attributes of `[property]`, `[meta]`, `[item]`, `[mrql]`, `[calc]` come from the table (decision 2). `[mrql]`'s `format` enum keeps its layouts and the description says `value=` switches it to the value formats. Autocomplete, hover and lint update from it with no JS change; a `shortcodeCompletion` test pins that `format=` offers `currency`.
- `docs-site/docs/features/shortcodes.md`: a new "Value formats" section with one table row and example per format, linked from each of the five shortcodes.
- The three reference panels (`templates/createCategory.tpl`, `createResourceCategory.tpl`, `createNoteType.tpl`): one short "Value formats" block listing the names with three examples.
- The category-designer skill reference (`.claude/skills/mahresources-category-designer/references/shortcodes.md`) gets the same table.
- Template generation reads `BuiltinDocs()`, so its guide picks the formats up without a change.

## 6. Tests (red first)

- `shortcodes/value_formats_test.go`: a table test per format over both entry points (struct field via `[property]`, JSON via `[meta inline]`), covering the examples above, the pass-through cases, the edge cases (0, negatives, `-0`, NaN/Inf from a numeric string, rounding carry in `compact`, `11th`-`13th`, roman 0 and 4000, Feb 29 `age`, `truncate` at exactly `length`, `initials` on one word and on emoji, `list` under/at/over `max`, `domain` with IDN host and with no scheme), and `formatNow` pinned.
- A byte-for-byte regression test: every existing format/layout case in the current tests renders unchanged, plus `format="date"` on a number without `unit=` still passes the number through.
- `[mrql value="count" format="compact"]` and `[item format="list"]` through the real handlers.
- `[calc]` with each new numeric format; unknown format still the error marker.
- Lint tests for each rule in §4, and a drift test that every table format and attribute appears in `BuiltinDocs()` for all five shortcodes and in the docs-site section.
- Privacy: a scalar-observer test that `currency` on a number is reported and `upper` on a string is not.
- `tz`: a test that `Europe/Berlin` loads with `ZONEINFO` pointed at an empty directory (proves the embedded tzdata).
- E2E (`e2e/tests/`): a category whose CustomHeader uses six formats across `[property]`, `[meta inline]`, `[mrql value=]` and `[calc]`, asserted on a group display page; and the editor lint shows the unknown-format warning.

## 7. Verification

Before and after: `go test --tags 'json1 fts5' ./...`, `cd e2e && npm run test:with-server:all`, the Postgres Go suites (`./mrql/... ./server/api_tests/...`), and `npm run build`. `./mr docs lint` is untouched (no CLI change). Done means: every format in §3 renders its examples through all four shortcodes, old outputs are unchanged, lint reports §4, and the suites are green.

## 8. Out of scope

Locale-aware formatting, format chaining (`format="upper,truncate"`), a format on the `[meta]` element form (it renders client-side), and new `[datetime]` behavior.

## Checklist

- [ ] value_formats.go table + formatSpec + dispatch
- [ ] twenty formats
- [ ] call sites ([property], [meta inline], [item], [mrql value=], [calc])
- [ ] tzdata import + location cache
- [ ] lint rules
- [ ] BuiltinDocs from the table
- [ ] docs-site, reference panels, skill reference
- [ ] unit, lint, drift, privacy, E2E tests
- [ ] suites green (SQLite, Postgres, E2E browser + CLI)
