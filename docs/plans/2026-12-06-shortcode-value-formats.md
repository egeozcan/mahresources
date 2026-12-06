# Plan: twenty new value formats for shortcodes (revision 4)

> **Pitch:** Template authors can already write `format="date"` or `format="filesize"` on a value. This adds twenty more formats with their own attributes, so a Unix timestamp becomes a date, `5400` seconds becomes `1h 30m`, `1234567` becomes `1.2M` or `$1,234,567.00`, a tag list becomes `a, b and 3 more`, and a name becomes `AL`, without a plugin or a `[calc]` workaround.

## 0c. Changes since revision 3 (plan review round 3, pi, 7 blocking)

Resolved in the implementation; where this table and later sections disagree, this table wins.

| # | Finding | Resolution |
|---|---------|------------|
| F1 (P1) | Calling `ContainsIssued` per value is new work. | `TemplatePrivacy.MayContainIssued` is a substring check for `⟦<tag>·` or `placeholder.invalid/<tag>-`; the text formats leave a value it matches unchanged (`WithProtectedText`, `formatSpec.Protected`). |
| F2 (P1) | A rejected list took the unbounded legacy fallback. | `formatList` returns empty with success for an element it cannot show, an element over 1 KiB or output over 16 KiB, so the caller's `default`/`hide-empty` applies. It visits at most 1,000 elements; an unread tail is a bare `more`. |
| F3 (P1) | Calc option contract. | Legacy `decimals` validation stays strict (error marker). A bad option on a new format uses its default; a result the format cannot show (a bad `unit`) renders `default=`. `[calc]` ignores `layout`. |
| F4 (P1) | Timestamp parsing byte limit. | `timeInput` refuses strings over 64 bytes, and so does `parseTime` when a new format, `tz` or `unit` is in play; a legacy `date`/`datetime`/`time`/`layout` with none of those parses any length, as it always did; the aggregate spelling is accepted only for `[mrql value=]` and the new formats. |
| F5 (P1) | Duration rounding stage. | `formatDuration` rounds the exact millisecond value once, to the last unit shown (`splitUnitsF`), with carry. |
| F6 (P1) | Relative rounding. | `formatRelative` uses exact seconds and nanoseconds with a borrow, then the same single rounding with carry. |
| F7 (P1) | `valueModeEnum` not on the wire; `value=` presence alone. | The docs API serializes `valueModeEnum`; completion reads the whole opener and offers it only when `value` is non-empty. `TestShortcodeDocsValueFormats` pins it. |
| F8 | Zone output depends on cache warmth. | Documented: a render loads at most 16 zones not loaded before; a later one is ignored on that render. Only successes are cached (cap 1,024). |
| F9 | Calc placement by attribute presence. | `calcEmitsText` classifies by the active format and its active attributes. |
| F10 | Outbound Privacy test. | `server/api_tests/template_privacy_value_formats_test.go` renders `host` and `upper` on an aliased URL, `truncate` on a Placeholder name and `compact` on Meta in a Privacy preview, and asserts the issued text survives. |
| F11 | Blank `one`. | Blank `one` is unset: a count renders bare; lint errors on a missing `one`. |
| F12 | Exactness by carrier. | Docs state that a JSON number in Meta is already a float64; text is read digit for digit. `1.000` counts as whole. |
| F13, F14 | Initials and currency boundaries. | `max="1"` gives the first word's letter; `symbol=""` gives a bare amount; the 30 codes are listed in the docs. |
| F15 | Caller matrix. | The docs table lists formats, empty-result handling and `raw` for each of the five shortcodes, and the MRQL error element. |
| F16 | Relations Description comments. | `[item path="GroupDescription"]` strips `[comment]` text before a format runs, as `[property path="Description"]` does. |
| F17 | Generated authoring reference. | Format and attribute descriptions carry the per-format ranges and layout precedence; the golden `get_shortcode_docs` byte count was regenerated (3,087 to 7,886). |
| F18 | Fractional aggregate test. | `AVG` of 1234.25 and 1234.75 must render `1,234.5` through `format="grouped"` on both engines. |
| F19 | Docs-site build. | Added to verification. |

Implementation notes: the free-text rule (`symbol`, `one`, `other`, `zero`, `thousands`, `point` ignored in an untrusted render) applies to all five shortcodes, since all share `valueSpec`; the docs say so.

## 0b. Changes since revision 2 (plan review round 2, pi, 9 blocking)

Where this table and later sections disagree, this table wins.

| # | Finding | Resolution |
|---|---|---|
| 1 | An issued Privacy URL alias (`https://placeholder.invalid/…`) survives `host`/`upper`/`truncate` as a non-issued derivative. | Shortcodes gain `WithProtectedText(ctx, func(string) bool)`. The template-run preview installs `privacy.ContainsIssued` there (`server/api_handlers/template_run_tools.go`, beside `WithScalarFormatObserver`). Every new format whose input is text (`upper`, `lower`, `title`, `truncate`, `initials`, `host`, `yesno` on text, `list` elements) leaves a value unchanged when the predicate (or the built-in `⟦` check) matches it, so both spellings reach the preview exactly as issued. Test: a masked Group URL through `[property path="URL" format="host"]` in a real preview, then `submit` of that output is refused; an ordinary URL is formatted (positive control). |
| 2 | `list` count, bytes and fallback. | `list` visits at most 1000 slots; when the array is longer, the remainder is unnumbered (`and more`). Each shown element is at most 1 KiB of text and the joined output at most 16 KiB; an element or join past those, a nested container element, or a byte slice (`[]byte`, `json.RawMessage`, `types.JSON`) makes the value not a list, and it renders as with no format. That fallback is the existing no-format render, bounded by the existing output meter, and does no work a template without `format=` does not already do; `list` itself adds none. |
| 3 | tz lookups after the cache fills. | The length check runs before the pattern. The shared cache holds successes only (≤ 1024). Each render and each lint pass may call the loader for at most 16 distinct uncached names, memoizing both outcomes for the pass; past that, an uncached name is treated as unknown (ignored at render, warned by lint as unchecked). Test: loader call count with the shared cache full. |
| 4 | Exponent expansion and the float cutoff. | A numeric string is parsed exactly: mantissa digits and an exponent limited to -30..30 (else not a number), then shifted as a string. Eligibility (`< 1e21`, i.e. at most 21 integer digits), whole-number checks and `compact` suffixes are decided on the exact digits; `999999999999999999999` is a number. Floats are converted with `FormatFloat('f', -1)` first and judged the same way. |
| 5 | Calc legacy arithmetic and errors. | `[calc]`'s `number`, `grouped`, `percent`, `decimals` validation and the ≥1e21 results keep their existing code path and output (`1.005` at 0 decimals is still `100%` in calc); only `thousands`/`point` are added to `grouped`. The value-format `percent` on the four value shortcodes scales the exact decimal (`1.005` → `101%`); the docs state the difference. New calc formats: an invalid option uses its default; an unrepresentable result renders `default=`. An untrusted `[calc]` ignores free text, so `plural` renders the bare grouped count (`3`). |
| 6 | Extending `parseTimeString` changes legacy `[meta]`/`[item]` output. | `parseTimeString` is unchanged. The extra `2006-01-02 15:04:05.999999999-07:00` spelling is accepted only by the new time formats and by `[mrql value=]` (where it is how SQLite returns `MIN(created)`), via a `formatSpec.Aggregate` flag the MRQL call site sets. Test: the same string through `[meta inline format="date"]` still passes through; through `[mrql value=]` it formats. |
| 7 | Lint/render mode and active-option agreement. | One resolver, `activeFormatAttrs(spec)`, used by render and lint: legacy/unknown formats with `layout=` or a time format read `tz` and `unit`; `unix` reads `layout`; other new formats ignore `layout` (lint: "layout= has no effect with format=…"). Lint's mode predicates are the renderer's own (`value != ""` untrimmed for `[mrql]`, `inline == "true"` for `[meta]`). Invalid `unit` leaves a number unchanged (a time or date value never reads `unit`); invalid `tz` is ignored. `[calc]` has no `layout`. |
| 8 | `age` default zone. | UTC, for both the current civil date and an input instant; `tz=` replaces it for both. A date-only input is a civil date and is never converted. "Future" is by civil day. |
| 9 | Time boundaries and overflow. | `relative` compares the exact `now.Sub(t)` to 45 s when it does not saturate, and whole seconds otherwise. `unix` rounds a fractional epoch half away from zero to the nanosecond (`s`) or millisecond (`ms`), negative values included. `duration` works in milliseconds with a hard limit of 9e15 ms (about 285,000 years); past it the value passes through. Rounding happens once on the millisecond total (999.6 ms → `1s`). |
| 10 (P2) | Calc placement lint. | `emitsBareValue` treats a `[calc]` that sets any free-text attribute as a bare value, so the existing placement warnings apply to it. The P0 rationale is corrected: the sanitizer encodes brackets in user-authored attributes, so the untrusted rule is defense in depth. |
| 11 (P2) | Completion modes. | `DocAttr` gains `valueModeEnum`; `[mrql]`'s `format` sets it to the value formats, and completion uses it when the opener already has `value=`. Both modes pinned in a frontend unit test. |
| 12-19 (P2/P3) | Privacy preview tests, free-text table, initials/truncate boundaries, caller matrix, clock scope, docs prose, live-catalogue and fractional-aggregate tests, plan review record. | Free text: `one`/`other`/`zero`/`more` treat empty or whitespace as unset; `yes`/`no`/`symbol`/`thousands`/`point`/`sep`/`last`/`ellipsis` keep an explicit empty string. `initials` reads every word of the capped input; no eligible word gives empty (then the caller's fallback). `truncate` treats emoji modifiers as extenders. The clock is one per render call (one slot); two slots may differ by milliseconds. Stale `BuiltinDocs` prose (`layout` "wins", calc "bare number") is rewritten. `server/api_tests/shortcode_docs_api_test.go` pins the live catalogue; the aggregate test uses a fractional Meta `AVG`. The currency inventory is the 30 codes in `value_formats.go` (`currencies`), listed in the docs. The plan ends with a Review section. Stale `roman`/`char` mentions removed. |

## 0. Changes since revision 1 (plan review round 1, pi, 15 blocking)

| # | Finding | Resolution |
|---|---|---|
| 1 (P0) | `[calc]` returned its text unescaped; `symbol`/`one`/separators are author text and a Description's `[calc]` runs after sanitizing. | `[calc]` now escapes every successful result. On an `UntrustedSource` render it also ignores the free-text attributes (`symbol`, `one`, `other`, `zero`, `thousands`, `point`) and uses their defaults, so an untrusted `[calc]` still emits only digits, fixed symbols and fixed words, and a sanitized `href="[calc …]"` cannot become a `javascript:` URL (§2.8). |
| 2 | Text transforms could break or reveal hidden Description comments. | `[property]` strips template comments from a `Description` value **before** a text format runs (§2.11). |
| 3 | Unbounded work before the output meter sees it. | Hard input bounds per format (§2.12): text formats act on values up to 64 KiB and leave longer ones unchanged; `truncate` and `initials` scan a bounded prefix; `list` shows at most 100 elements, accepts only scalar or named elements, and never recurses. |
| 4 | tz cache not bounded by the zone database. | Names must match `^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+){0,2}$` (no `//`, no `..`, no `Local`); one cache holds successes and failures, capped at 1024 entries, after which lookups are not cached (§2.9). |
| 5 | Transformed Privacy Placeholders escape Draft validation. | A text format leaves any value containing `⟦` unchanged, and `list` never transforms its elements, so a Placeholder always reaches the preview exactly as issued (§2.13). Test: an issued Placeholder through `upper`/`truncate` is still found by `ContainsIssued`. |
| 6 | MRQL scalar shapes undefined. | §2.14 lists the shapes per format. `parseTimeString` gains the `2006-01-02 15:04:05.999999999-07:00` spelling SQLite's `MIN(created)` returns. `yesno` takes only `bool` and `true`/`false` text, never `0`/`1`; `list` takes only real arrays, so an MRQL JSON string passes through. A real aggregate test on SQLite and Postgres. |
| 7 | Float coercion changes exact integers. | Numbers travel as an exact plain-decimal string plus a float64 for magnitude decisions (§2.6). Integer kinds format with `strconv` exactly, `float32` at 32 bits, numeric strings without an exponent keep their digits. Legacy `filesize` is untouched. |
| 8 | Dispatch precedence undefined. | Precedence matrix in §2.4. The legacy path is byte-for-byte unchanged unless a new format, `unit=` or `tz=` is set. Lint says "the format is ignored", not "renders unformatted". Newly recognized names can activate previously inert markup; acknowledged. |
| 9 | `[calc]` contract for unrepresentable results. | §2.8: a valid expression whose result the format cannot show (`pad` of a fraction, fractional `ordinal`) renders `default=`, as percent overflow does today. Unknown format stays the error marker. Bad new option values use the option's default at render; lint warns. `[pivot]` keeps the plain-number helper. |
| 10 | `age` shifted a date-only birthday a day. | A date-only string is a civil date and is never converted; only instants are converted to `tz` (default UTC) before their civil date is taken (§3). |
| 11 | Time arithmetic ranges and rounding. | §3 states them: epochs must land in years 1-9999 (checked in UTC, before `tz`); `ms` epochs round to the millisecond; `relative` computes in whole seconds with int64 (no `Duration` saturation); `duration` rounds once, to the last unit kept, then carries. |
| 12 | Flat attribute metadata. | No format attribute is `Required`; `plural` without `one=` is a lint error from the format check. Lint runs only in the mode that formats: not on `[meta]` without `inline`; on `[item index="true"]` only the new formats apply to the position (`ordinal` gives `1st`) and other options are inert; on `[mrql]` without `value=` each value-format option is reported as having no effect. `[calc]` advertises only number-format attributes. A test pins each shortcode's advertised set. |
| 13 | `[mrql]` modes share one enum. | `[mrql]`'s `format` enum stays the four layouts, so completion offers only those; its description lists the value formats for `value=`. Lint validates the value formats only when `value=` is set. |
| 14 | Existing tests change. | Listed in §6: `currency` stops being calc's invalid example (now `bogus`), and direct `formatJSONScalar`/`formatScalarValue` test calls take the new spec argument. Their expected outputs are unchanged. |
| 15 | Generation golden fixture. | `get_shortcode_docs` output grows, so `e2e/fixtures/template-run-golden.json` is regenerated with `UPDATE_GOLDEN=1` for `TestHarnessRunGoldenStream`, the diff inspected, and the browser replay run. |
| 16-26 (P2) | Per-caller contract, `list` and tags, observer specifics, quoting, Unicode, numeric contracts, scope, clock, tzdata proof, docs drift, verification. | §2.15 (per-caller), `list` projects a struct element's `Name` (so `Tags` works), §2.13 (observer), §2.16 (quoting/empty), `truncate` keeps combining marks and ZWJ sequences whole, currency inventory published in the docs, **`mask` and `roman` replaced by `number` and `pad`, `domain` renamed `host`**, one clock per render (§2.10), tzdata proved by a dependency test, stale summaries replaced, and verification widened (§7). |

## 1. What exists today

Four shortcodes emit one bare value through one formatter:

| Shortcode | Value source | Formatter entry |
|---|---|---|
| `[property path=…]` | Go struct field (reflection) | `formatPropertyValue` (`shortcodes/property_handler.go:117`) |
| `[meta path=… inline="true"]` | decoded Meta JSON | `formatJSONScalarObserved` (`meta_handler.go:156`) |
| `[item]` | `[each]`/`[relations]` element (JSON-shaped) | `formatJSONScalarObserved` (`each_handler.go:270`) |
| `[mrql value=…]` | MRQL scalar (string on SQLite, `time.Time` on PG) | `formatJSONScalarObserved` (`mrql_handler.go:143`) |

They accept `format=date|datetime|time|filesize` and `layout=`. An unknown format passes the value through unchanged and lint says nothing. `[calc]` has its own strict `format=number|grouped|percent` with `decimals=` (`calc_handler.go:578-642`), and returned its numeric text unescaped.

## 2. Decisions

1. **Formats, not new shortcodes.** Each idea is a `format=` value on the four value shortcodes, with its own attributes. The four already have a value source, escaping, fallbacks, `raw=` and lint.
2. **One table drives everything.** `shortcodes/value_formats.go` holds `valueFormats` (name, group, description, example, attributes, numeric) and `valueFormatAttrs`. The renderer dispatches on it, lint checks against it, and `BuiltinDocs()` builds the `format` enum and format attributes of `[property]`, `[meta]`, `[item]`, `[calc]` from it (`[mrql]` gets the attributes and a description, not the enum, §0.13).
3. **The formatter takes a spec.** `formatPropertyValue(v, spec)` and `formatJSONScalar(v, spec)` take `formatSpec{Format, Layout, Attrs, Now, Untrusted}`, built per occurrence from `sc.Attrs` and the render.
4. **Precedence.**

   | `format=` | `layout=` | Behavior |
   |---|---|---|
   | empty, `date`, `datetime`, `time`, `filesize`, or unknown | any | Legacy path, unchanged. `tz=` converts a time before a legacy time format or layout; `unit=` makes a number a timestamp for `date`/`datetime`/`time`/layout. Without `tz=`/`unit=` the output is byte-for-byte today's. |
   | `unix` | any | Number → time; `layout=` reshapes it (default `2006-01-02 15:04`). |
   | any other new format | ignored | The format runs; a value that is not its input renders as the legacy path would with no format. |

5. **Non-matching input passes through** on the four value shortcodes, as today; they sit inside sentences and attributes, so a format never renders an error marker there.
6. **Numbers.** Accepted inputs: Go integer and float kinds, JSON `float64`, and strings matching `[calc]`'s anchored `calcNumericString` (64 bytes max). Internally a number is an exact plain-decimal string (sign, digits, optional fraction): integers via `strconv.FormatInt/FormatUint`, `float32` via `FormatFloat(f, 'f', -1, 32)`, `float64` via `-1`/64, a numeric string's own digits when it has no exponent. Values with magnitude ≥ 1e21 or NaN/Inf are not numbers for these formats. Rounding is half away from zero on that decimal string (calc's `calcRoundString` rule, generalized to a string), so `2^53+1` and `18446744073709551615` group exactly. `-0` renders `0`.
7. **English only, not locale-aware**, like `[calc] grouped`. Separators, symbols and the words a template is likely to translate (`yes`/`no`, `one`/`other`/`zero`, `more`, `last`) are attributes.
8. **`[calc]`.** It accepts every number format of the table besides its own three (`unix`, `relative`, `age`, `duration`, `filesize`, `currency`, `compact`, `ordinal`, `plural`, `number`, `pad`); its `number`, `grouped` (now with `thousands`/`point`) and `percent` keep their current output. Every successful result is HTML-escaped. On an `UntrustedSource` render the free-text attributes are ignored. A result the format cannot show renders `default=`. An unknown format stays the error marker; a bad option value uses the default.
9. **`tz=` and tzdata.** The Docker runtime (`alpine:3.19`, no `tzdata` package) has no zoneinfo, so `value_formats.go` imports `_ "time/tzdata"` (~450 KB), which also fixes `calendar_cache.go:234` in that image. Name policy and cache as in §0.4. `Local` is refused: a template's output must not depend on the server's zone.
10. **One clock per render.** `newRenderMeter` captures `time.Now()` once (or the time from `WithRenderTime(ctx, t)`, which tests use), and every formatter call in that render reads it, so a page never says "just now" and "1 minute ago" for the same instant. A `[lazy]` fetch is a new render with a new clock. The text does not tick in the browser.
11. **Description comments.** `[property]` strips template comments from a `Description` (or `.Description`) value before a new format runs, then formats, so `upper` cannot hide a `[comment]` opener from the stripper and `truncate` cannot split one.
12. **Bounds.** Text formats (`upper`, `lower`, `title`, `truncate`, `initials`, `host`, `pad`'s string input) apply to values up to 64 KiB and leave longer ones unchanged. `truncate` and `initials` scan only the prefix they need. `list` shows at most `max` elements (default and ceiling 100) and counts the rest without visiting them; an element is shown only when it is a scalar or a struct with a string `Name` field, otherwise the whole value passes through. Attribute text is capped by `MaxRunes` (8-128 runes), and `pad` width by 64.
13. **Privacy mode.** A text format leaves a value containing `⟦` unchanged; `list` joins elements verbatim. The scalar observer keeps its source-type rule: text made from a number, boolean or `time.Time` is reported (so `currency` output on a preserved number is readable), text made from a string never is (`upper` on a Placeholder reports nothing). Fallback text is never reported.
14. **Scalar shapes by format.** Time formats: `time.Time`, RFC3339 / `2006-01-02 15:04:05[.fff…][-07:00]` / `2006-01-02` strings, and numbers when the format or `unit=` reads epochs. Number formats: §2.6 (a Postgres `numeric` arrives as numeric text and is accepted). `yesno`: `bool`, `"true"`/`"false"` (any case). `list`: a real array or slice. Nil renders empty, then the caller's fallback.
15. **Per-caller contract unchanged.** `[property]`, `[item]`: `default=` when the text is empty, `raw=` on trusted sources. `[meta inline]`: `hide-empty` wins, then `default=` when the text is whitespace. `[mrql value=]`: always escaped, no `default=`. Formats do not change these.
16. **Attribute text.** The parser's existing quoting rules apply (an entity-encoded quote is unescaped before value extraction; last duplicate wins); the docs say so. An attribute set to the empty string is distinct from an omitted one where empty is meaningful (`ellipsis=""`, `sep=""`, `last=""`); `zero=""` and `other=""` mean unset.

## 3. The twenty formats

Shared attributes:

| Attribute | Read by | Meaning |
|---|---|---|
| `unit` | `unix`, `relative`, `age`, and `date`/`datetime`/`time` (epoch); `duration` (length) | Epoch: `s` (default) or `ms`. Length: `ms`, `s` (default), `min`, `h`, `d`. An invalid unit leaves the value unchanged. |
| `tz` | `unix`, `age`, `date`, `datetime`, `time` | IANA zone. Converts an instant before formatting. Default: the value's own zone, UTC for an epoch or a zone-less string. |
| `decimals` | `number`, `grouped`, `percent`, `currency`, `compact` | 0-10. Unset: `number`/`grouped`/`percent` keep up to 10 fraction digits with trailing zeros dropped; `currency` uses the code's minor units; `compact` uses 1 with trailing zeros dropped. |
| `thousands` / `point` | `grouped`, `currency`, `plural` | Group separator (default `,`; `none` for none) and decimal mark (default `.`), 4 runes max. |

### Time and duration

| # | Format | Output (examples) | Own attributes and rules |
|---|---|---|---|
| 1 | `unix` | `1733493780` → `2024-12-06 14:03`; `unit="ms"`; `tz="Europe/Berlin"` → `2024-12-06 15:03`; `layout="Jan 2, 2006"` → `Dec 6, 2024` | Fractional seconds kept to the nanosecond; years outside 1-9999 pass through. |
| 2 | `relative` | `3 days ago`, `in 2 hours`, `just now` (\|Δ\| < 45 s), `precision="2"` → `4 days 4 hours ago` | Elapsed units: year = 365 d, month = 30 d, week, day, hour, minute. The last unit shown is rounded half-up; 44 s is `just now`, 45 s is `1 minute ago`. |
| 3 | `age` | birthday `1990-02-28` on 2026-02-27 → `35` | Civil-date comparison (§0.10). A 29 February birthday counts on 1 March in common years. A future date passes through. |
| 4 | `duration` | `5400` → `1h 30m`; `style="long"` → `1 hour, 30 minutes`; `style="clock"` → `1:30:00`; `450` `unit="ms"` → `450ms` | `style` `short`/`long`/`clock`; `precision` 1-4 (default 2) units from the largest present; rounded once to the last unit kept, with carry (`3599.6` at precision 1 → `1h`). Under 1 s shows ms. `clock` rounds to the second, `h:mm:ss` or `m:ss`, days folded into hours. Zero is `0ms` in short style, `0 milliseconds` in long and `0:00` in clock; negative values get `-`, negative zero does not. |

### Numbers

| # | Format | Output | Own attributes and rules |
|---|---|---|---|
| 5 | `number` | `1234567.891` with `decimals="2"` → `1234567.89` | `decimals`. The same as `[calc] format="number"`. |
| 6 | `grouped` | `1234567.891` → `1,234,567.891`; `decimals="2" thousands="." point=","` → `1.234.567,89` | `decimals`, `thousands`, `point`. |
| 7 | `percent` | `0.256` → `25.6%` | `decimals`. Same as `[calc]`. |
| 8 | `currency` | `1234.5` → `$1,234.50`; `code="EUR"` → `€1,234.50`; `code="JPY"` → `¥1,235`; `code="XYZ"` → `XYZ 1,234.50`; `-5` → `-$5.00`; `position="after"` → `1,234.50 €` | `code` (upper-cased; default `USD`), `symbol`, `position`, `decimals`, `thousands`, `point`. The 30-code symbol/minor-unit table is published in the docs. A value that rounds to zero has no sign. |
| 9 | `compact` | `999` → `999`, `1234` → `1.2K`, `1250000` → `1.3M`, `999950` → `1M`, `-4.5e9` → `-4.5B`, `2e15` → `2000T` | `decimals`. Rounding that reaches 1000 carries into the next suffix. |
| 10 | `ordinal` | `1st`, `2nd`, `23rd`, `11th`, `112th`, `-1st` | Whole numbers only, computed on the exact digits. |
| 11 | `plural` | `1` → `1 photo`, `3` → `3 photos`, `0` with `zero="No photos"` → `No photos`, `1200` → `1,200 views` | `one` (lint error without it), `other` (default `one`+`s`), `zero`, `thousands`, `point`. 1 and -1 take `one`, chosen on the exact value; the count is shown with grouping and no rounding. |
| 12 | `pad` | `7` with `width="3"` → `007`; `-7` → `-007` (the sign does not count toward `width`) | `width` (1-64, default 2). Whole numbers only; digits beyond `width` are kept. |

### Booleans and text

| # | Format | Output | Rules |
|---|---|---|---|
| 13 | `yesno` | `true` → `Yes`; `yes="Done" no="Open"` | `bool` or `true`/`false` text only. |
| 14 | `upper` | `ada é` → `ADA É` | Go's simple case mapping (`ß` stays `ß`). Any scalar is formatted to text first. |
| 15 | `lower` | `ADA` → `ada` | |
| 16 | `title` | `ada mcDonald` → `Ada McDonald` | First letter of each whitespace-separated word upper-cased, the rest as written. |
| 17 | `truncate` | `length="20"` → `The quick brown fox…` | `length` (1-1000 runes, default 50, ellipsis not counted), `ellipsis` (default `…`, may be empty). Cuts at the last whitespace when that keeps at least half the length, else mid-word; never between a base and its combining marks, variation selectors or a ZWJ sequence; trims trailing spaces and `,;:`. |
| 18 | `initials` | `Ada King Lovelace` → `AL`; `max="3"` → `AKL`; `max="1"` → `A` | `max` 1-4, default 2: the first `max-1` words and the last word; words that do not start with a letter are skipped; one word gives one letter. |
| 19 | `host` | `https://www.example.com:8080/a` → `example.com` | `www` (`strip` default, `keep`). Only absolute `http`/`https` URLs; the host is lower-cased, its port and trailing dot dropped; IPv6 hosts keep no brackets; IDN hosts render as written. Not a sanitizer or validator: anything else passes through unchanged. |
| 20 | `list` | `["a","b","c","d","e"]` `max="3" last=" and "` → `a, b, c and 2 more`; `Tags` → `x, y and z` | `sep` (default `, `), `last` (before the last logical item, which is the `N more` summary when there is one; default `sep`), `max` (1-100), `more`. Nil elements are skipped and not counted. A struct element renders its `Name`. |

## 4. Lint (`shortcodes/value_formats_lint.go`, called from `lint.go`)

Runs on `[property]`, `[item]` (not `index="true"`), `[meta inline="true"]`, `[mrql value=…]`, `[calc]`:

1. Unknown `format=`: warning "format="x" is not a known format, so it is ignored" (calc keeps its error).
2. A format attribute the active format does not read: warning "code= has no effect with format="grouped"" (or "with no format"). The shortcode's own attributes are exempt (calc's `decimals`).
3. Bad values from the table: enum, whole-number range (`precision` 1-2 for `relative`, 1-4 for `duration`; `max` 1-4 for `initials`, 1-100 for `list`), rune caps, `unit` per format, `tz` through the same name policy and loader, `code` three ASCII letters.
4. `format="plural"` without `one=`: error.
5. `[meta]` without `inline`: the existing "ignored" warning covers every value-format attribute that is present, including an empty one.

## 5. Docs and other surfaces

- `shortcodes/builtin_docs.go` via the table (§2.2).
- `docs-site/docs/features/shortcodes.md`: a "Value formats" section (every format, attribute, the currency table, the precedence and per-caller rules, the quoting note), linked from the five shortcodes; the stale closed lists (`date`/`datetime`/`time`/`filesize`) and the calc format text are replaced.
- The three reference panels (`createCategory.tpl`, `createResourceCategory.tpl`, `createNoteType.tpl`): their closed format lists are replaced by a short "Value formats" block (names plus three examples, pointing to the docs).
- `.claude/skills/mahresources-category-designer/references/shortcodes.md`: the full table.
- Template generation reads `BuiltinDocs()`; the golden fixture is regenerated (§0.15).

## 6. Tests (red first where they can be)

- `shortcodes/value_formats_test.go`: every example and edge case in §3 through `[meta inline]`, the struct-field cases through `[property]` (including `[]*models.Tag`, ints near 2^53 and `math.MaxUint64`, `float32`), `[item]` in a real `[each]`, `[mrql value=]`, and `[calc]`; the clock through `WithRenderTime`.
- Legacy: existing format tests unchanged in expectation; migrated call sites only (§0.14); `format="date"` on a number without `unit=` passes through.
- Escaping: `[calc]` with `symbol="<img>"` escaped; untrusted `[calc]` ignores `symbol`.
- Description comments: `[property path="Description" format="upper"]` with a paired and an unclosed `[comment]`.
- Privacy: Placeholder through `upper`/`truncate` unchanged and `ContainsIssued`-detectable; observer reports `currency` on a number and not `upper` on a string.
- Bounds: 100 KiB string under `upper` unchanged; `list` over 100 elements; nested element passes through.
- tz: name policy rejects `Europe//Berlin`, `../x`, `Local`; cache cap; a test that `time/tzdata` is in the server binary's dependencies.
- Lint: each §4 rule, plus no diagnostics in the inactive modes; a test of each shortcode's advertised attribute set.
- API: `server/api_tests/mrql_aggregated_render_test.go` (+ PG) with `MIN(created)` under `format="date"` and a numeric aggregate under `format="grouped"`.
- Frontend unit: `format=` completion on `[property]` offers `currency`; on `[mrql]` offers only layouts.
- E2E: a category CustomHeader using formats across `[property]`, `[meta inline]`, `[mrql value=]` and `[calc]` inside quoted attributes and text, asserted on a group page; the editor lint shows the unknown-format warning.

## 7. Verification

Before (done, green) and after: `go test --tags 'json1 fts5' ./...`, `npm run test:unit`, `npm run build`, `cd e2e && npm run test:with-server:all`, `go test --tags 'json1 fts5 postgres' ./mrql/... ./server/api_tests/... -count=1`, `cd e2e && npm run test:with-server:postgres`, `cd docs-site && npm run build`. Done means the §3 examples render through each shortcode that can carry that input, legacy outputs are unchanged, lint reports §4, and every suite is green.

## 8. Out of scope

Locale-aware formatting, format chaining, formats on the `[meta]` element form, new `[datetime]` behavior, masking (it would look like access control and is not).

## Checklist

- [x] table, spec, dispatch, exact-number path
- [x] twenty formats
- [x] call sites, calc escaping and untrusted rule, Description comment order
- [x] render clock, tzdata, zone policy and cache
- [x] lint
- [x] BuiltinDocs from the table, golden fixture
- [x] docs-site, panels, skill reference
- [x] tests (unit, lint, API SQLite+PG, frontend unit, E2E)
- [x] suites green after implementation (62ec0b95); re-run after the code-review loop, recorded below

## Review

**Baseline.** Branch `feat/shortcode-formats` from `master` f2e25cd9.

**Suites after implementation (62ec0b95).** Go SQLite `./...` (with `-timeout 60m`), Go Postgres, `npm run test:unit`, `npm run build`, E2E SQLite and Postgres, docs-site build. Results:

- **Green:** everything except the cases below.
- **Not caused by the branch:** two Postgres E2E failures. Both fail the same way on a build of f2e25cd9:
  - the phase3-sweeps `/queries` mobile check;
  - the cli-doctest `mr query run`, `run-by-name` and `schema` under auth.
- **Pass when rerun:** two SQLite E2E failures (compare-multi-image at 320px, group parent) pass when their whole files run. A vitest schema-editor timing test flaked under parallel load and passed 220/220 alone.

**Legacy outputs.** `date`, `datetime`, `time`, `filesize`, `layout` and calc's `number`/`grouped`/`percent` keep their master output. Tests pin each one (`value_formats_test.go`, `calc_handler_test.go`, `value_formats_review_test.go`). The exceptions are additions that only change a value when the template uses a new option:

- `tz` and `unit` on the legacy formats;
- `layout` on `unix`;
- the aggregate time spelling for the new formats.

**Code review (pi, gpt-6.2-sol:high).** Blocking findings per round: 15, 8, 6, 3, 1, 5, 5, 2, 2, 1, 3, 1, 3, 3, 3, 1, 0. Round 17 was the first clean round, and its five P2s are fixed in ea1905b3. Each round's fixes are one commit, with a regression test per finding in `value_formats_review_test.go` or `shortcodeCompletion-formats.test.ts`.

**Declined, documented instead:**

- The completion opener scan (`lastIndexOf('[')`) predates the branch.
- Precision counts consecutive units (3630 s is `1h 1m`).
- A `⟦` anywhere in a value protects it from text reshaping.
- A blank `unit=` is unset.
- Completion looks at most 64 KiB past the caret.
- `WithRenderTime` with a zero time reads the real clock; only tests use it.
- A text format may serialize an over-limit `fmt.Stringer` twice (a constant factor, bounded by the field).
- `truncate` cuts between grapheme clusters from github.com/rivo/uniseg v0.4.7 (Unicode 15.0), plus a GB9c conjunct merge from tables generated from Unicode 15.1.0 (`shortcodes/incb_tables.go`). The hand-written rules it replaced regressed in rounds 7 to 13.
- A source cluster that ends in a ZWJ is kept whole.
- `unit` applies only to numbers; a time or date value ignores it.

**Final suites (ea1905b3).** `npm run build`, Go SQLite `./...`, `npm run test:unit` (2744 tests), E2E SQLite (3137 passed, 1 flaky), Go Postgres and the docs-site build all pass. Postgres E2E: 3132 passed, 5 flaky, and 2 failed: the same phase3-sweeps `/queries` mobile check and cli-doctest `mr query` cases that fail on f2e25cd9.
