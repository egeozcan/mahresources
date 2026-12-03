# Compare up to six images

`y11n-image-compare` 0.4.1 compares 2 to 6 images (ADR 0012). Today every way into a Version Comparison stops at two. This plan widens the comparison to six when every version is an image, and keeps everything about two-version comparisons as it is.

Decided in a grilling session on 2026-12-03. `CONTEXT.md` already carries the widened **Version Comparison** and **Changed Pixels** definitions.

## Decisions

1. A Version Comparison is two to six Resource Versions. More than two only when every one is an image. Changed Pixels describes the pair currently set as Base and Compare.
2. It stays on `/resource/compare`. Slots 3 to 6 are `r3`/`v3` … `r6`/`v6`. Every existing two-slot URL renders exactly as today.
3. Resources only. Group compare stays at exactly two.
4. "Image" is the comparator's existing category: `contentCategoryFor(contentType) == "image"`, which is `image/*` except `image/svg+xml`, after parameters are stripped. With three or more selected, every one must be an image. The client check is presentation; the server re-checks.

   Accepted limitation: the bulk check reads the Resource's `ContentType`, which list cards carry, while the server checks the current version's. The two can disagree only after an import that wrote them inconsistently. When they do, the button may be wrongly enabled, and the server's 400 names the resource, or wrongly disabled. A batched per-selection version lookup to close this was considered and rejected as more machinery than the case warrants.
5. Slot order:
   - Bulk action: selection order (`selectedIds` insertion order). Slot 1 is Base, slot 2 is Compare.
   - Version panel: ascending version number, as it already sorts.
6. Three to six slots: one row per slot with the resource name as a link and a version picker. No add or remove on the page. Title and component label read "Image comparison: A, B, C and D".
7. Three to six slots, summary banner: "N images", plus Changed Pixels labelled with the current pair, e.g. "Changed pixels (Before vs v3): 12.4%", once Difference has measured it. The pairwise verdict, Type, Size and Dimensions stats are not shown. The existing pill is `white-space: nowrap`, so the multi-slot Changed Pixels pill wraps, breaking unbroken names, and both labels and the percentage stay visible at 320 CSS px.
8. Three to six slots, Metadata: a table with one column per slot in slot order. Rows: Content Type, File Size, Dimensions, Hash (with copy), Created, Resource, Comment. A row where any two values differ is marked, with the cards' `aria-label="Changed: …"`. Narrow screens: the page clips horizontal overflow (`public/index.css:63`), so the table sits in a labelled, focusable (`tabindex="0"`), horizontally scrollable region (`role="region"`, `aria-label="Metadata"`). Long values (hashes, names) wrap as the cards' values do.
9. Three to six slots: Merge is hidden. There is no resource bulk Merge (the catalog's `merge` is tag-only), so merging three or more resources at once is a separate feature, out of scope here. Page-level Swap is hidden (y11n's Base/Compare pickers and Flip cover it).
10. URL grammar. The multi-slot path is taken when the query has any key `r3`…`r6`/`v3`…`v6` (or a higher `r<n>`/`v<n>`), whatever its value. The decoder ignores unknown keys. `request.URL.Query()` also silently drops pairs it cannot decode, so dispatch splits `RawQuery` on `&` and unescapes each key on its own. A key that fails to unescape is itself a 400 on this page, and `r3=%ZZ` still takes the multi-slot path. On that path, a `v<i>` that is present but blank, zero, negative or overflowing is invalid. Only an absent `v<i>` means the current version. Also on that path:
    - `r1`…`rN` must all be present and positive, with no gaps.
    - A `v<i>` needs its `r<i>`.
    - N ≤ 6. A repeated key or `r<n>`/`v<n>` with n > 6 is an error.
    - None of the legacy two-slot shorthands apply (`r1` alone, `v2` without `r2`). Those stay on the two-slot path only.

    Malformed shape gives the page's error state with a specific message and a 400 status, through the explicit-status helper rather than a bare error, which `addErrContext` turns into a 500. The message shows in HTML and `.json`. For `.body` the contract is the status only, as it already is for every error on this page, since `bodyOnly.tpl` omits the message. The order is:
    1. Validate the shape.
    2. Read every resource through the request-scoped context. An unreadable slot gives the same not-found result as `r1`/`r2` do today, with no partial slot data and no redirect.
    3. Resolve each version among that resource's persisted versions. A missing `v<i>` means the current version. Errors, each naming the resource:
       - the resource has no persisted version
       - the resolved version's number is not positive (import copies numbers as-is, and a `0` could never round-trip through the redirect)
       - the resolved number is shared by two of that resource's versions, so the URL cannot address one of them

       For the same reasons, version pickers omit any version whose number is not positive or is shared.
    4. Check that every resolved version is an image and that no version appears in two slots. Both give errors naming the slots.
    5. If any `v<i>` was filled in, issue one redirect that names every slot, keeping the `.json`/`.body` suffix as the two-slot redirect does.
11. Entry points:
    - The bulk action on resource lists and MRQL resource results opens 3 to 6.
    - The resource page's version panel (`versionPanel.tpl`) opens 3 to 6.
    - The action-menu Compare (`r1=` only) and the Similar Resources Compare buttons stay two-slot.
12. Version panel:
    - A checkbox is disabled whenever ticking it would make an invalid set. Once 6 are ticked, the rest say "Up to 6 versions". When a non-image is among two ticked, or three or more images are ticked, the boxes that don't fit say "Only images can be compared more than two at a time". The reason is visible and referenced by `aria-describedby` from the disabled boxes.
    - "Compare Selected" appears for any valid set of 2 to 6.
    - Pre-ticking stays as it is: only when the resource has exactly two versions.
13. On a page with three to six slots, each slot's version picker lists only that resource's image versions.
14. `/resource/compare.json`: two slots keep today's keys unchanged, including the `query` object's shape. The extra slots are parsed outside `CrossVersionCompareQuery`, whose untagged fields already serialize under their Go names. Three to six add a `slots` array of explicit projections: resource id and name, persisted version id, version number, content type, size, dimensions, hash, created, comment, label. These are not full models, so no preloaded associations or storage locations ship. The pairwise keys are left unset. The renderer serializes every context key outside a fixed denylist. So the HTML-only values (picker options, metadata rows with their `differs` flags) go under one context key, `compareSlotView`, added to that explicit key list in `render_template.go` beside `bulkActions`. The multi-slot JSON's complete key set is pinned by a test. `/v1/resource/versions/compare` and the `mr` CLI stay pairwise.
15. Labels on a three-to-six page are the short resource name. A resource that fills several slots gets name plus `vN`. After that, any label still equal to another gets `(#id)`. If labels still collide (a resource literally named `A (#17)`), every colliding one gets ` · slot <i>`, and this pass is checked against all final labels and repeated until no two are equal. It terminates, because each pass gives the members of a colliding group distinct suffixes. The same labels are used in pickers, table headers, the component's figures and the banner.

No ADR: widening to six is cheap to reverse and follows from ADR 0012.

## Changes

- [x] **`listviews/bulk_actions.go`**: split `compare` into `{Entities: resource, Min 2, Max 6}` and `{Entities: group, Min 2, Max 2}`, following the existing per-entity `delete` pair.
- [x] **`src/components/bulkAction.js` + `templates/partials/bulkActions/compare.tpl`**:
  - `compare()` passes every selected id as `r1…rN` in selection order (group stays `g1`/`g2`).
  - The images rule goes into the shared `unavailableReason()`, which the fieldset, the live reason and the click guard already use, not into a button-only check. It applies when `action.ID === 'compare'`, the declaration is the resource one and more than two are selected. It cannot key on `Component`, because `bulkActionDeclarations` rewrites that to a template path before the client sees it. Under those conditions:
    - missing entity details give "Selection details are unavailable."
    - any non-image gives "Only images can be compared more than two at a time."
  - The count message for `Min > 1 && Min !== Max` changes from "Select at least one item." to "Select at least {Min} items."
  - The image test lives in one exported helper that matches `contentCategoryFor` and `models.ParseContentType` (MIME parsing, not semicolon stripping), with a unit test sharing cases with a Go test of `contentCategoryFor`.
- [x] **Multi-slot query parsing**: a separate parser in the provider package reads `r3…r6`/`v3…v6` and rejects anything outside the grammar (decision 10). `CrossVersionCompareQuery` is not changed (decision 14).
- [x] **`compare_template_context.go`**:
  - Dispatch to the multi-slot path on any extra-slot key. The two-slot path is untouched.
  - The multi-slot path follows decision 10's order, then builds `slots` (decision 14 projection), labels (15), the title, image-only version options per slot (excluding versions another slot of the same resource holds, keeping the slot's own), and metadata rows with a per-row `differs` flag.
- [x] **`src/components/compareView.js`**: today it writes only slots 1 and 2. A version change in slot `i` rewrites only `v<i>` and keeps every other query key.
- [x] **`templates/compare.tpl`**: a three-to-six branch for the toolbar (decision 6), banner (7), metadata table (8), image area, and no Swap or Merge (9). Two-slot markup unchanged.
- [x] **`templates/partials/compareImage.tpl` + `src/components/imageCompareLoader.js`**:
  - The placeholder carries `data-version-<i>`/`data-title-<i>` for i = 1…N.
  - `readSlot` accepts only a complete consecutive set of 2 to 6, never a valid prefix.
  - The hard-coded two-figure `el.append` mounts every figure in slot order.
  - `showFailure` already iterates its inputs.
- [x] **`src/components/comparePixelDiffStore.js` + loader banner listener**:
  - The store holds `{ label, pair }` written in one assignment.
  - `pair` comes from the settled `y11n-diff-change` / initial `diffSummary`'s `baseIndex`/`compareIndex` mapped to slot labels, never from `y11n-selection-change`, whose `activeIndex` is not Base in Toggle.
  - Both are cleared on `stale`, `unavailable` and disposal.
  - The banner shows the pair only when N > 2.
- [x] **`templates/partials/versionPanel.tpl`**: checkbox rules and reason (decision 12), and the link `r1…rN`=resource, `v1…vN` ascending. Needs each version's content category in the template context.
- [x] **Docs**: `docs-site/docs/user-guide/bulk-operations.md` (Compare: two of anything, or three to six images) and `docs-site/docs/features/versioning.md` (the panel and the multi-image page). Add one screenshot of a four-image comparison through the screenshot manifest.
- [x] **`docs/architecture/`**: none covers the compare page; nothing to update.

## Verification

Red first for each behavior, then green.

**E2E (browser)**
- [x] Bulk: select 3 images, then Compare. The page shows 3 images in selection order, slot 1 is Base. Same for 6. (Six through the bulk action is a unit test; six on the page is the 320px and failed-image E2E.)
- [x] Bulk: 1 selected gives "Select at least 2 items." 7 selected gives "Select at most 6 items." 3 selected with one PDF disables the button with the images reason. 2 selected with one PDF still opens today's page.
- [ ] Bulk from the Grid list, the Details list, and MRQL resource results (default card and a CustomMRQLResult card): 3 images open the comparison. (Done for Grid, Details and the default MRQL card. Not done: a CustomMRQLResult card. It renders inside the same selectable shell, `mrqlListresource.tpl`, which carries the entity payload, so it was not given its own fixture.)
- [x] Changing slot 4's version keeps slots 1–3 and 5–6. A slot whose resource's other image versions are all taken shows only its own.
- [ ] The page mounts 6 figures for 6 slots, each `src` naming the persisted version id (fixtures where ids differ from version numbers). After a morph, the replacement mounts 6 again. (Six figures by persisted id: done, E2E and unit. Not done: a morph remount with six; the existing pair test covers the remount path, which does not depend on the count.)
- [x] When the chunk fails to load, the app's fallback lists 6 download links. When one image request fails, y11n's own per-image error and Retry show and the other five still render.
- [x] Bulk: 3 resources including a PDF are blocked both by the disabled state and by the click guard.
- [x] At 320 CSS px, the metadata table's last column and its Copy button can be reached by keyboard scrolling, and the Changed Pixels pill shows both labels and the percentage.
- [x] Changed Pixels after Flip names the flipped pair. Two pairs measuring the same percentage show different pair names.
- [x] Group list: Compare still requires exactly 2.
- [x] Version panel: with 4 image versions, tick 3 and compare (ascending order). With an image and a PDF version ticked, the third box is disabled with its reason. Six ticked disables the rest.
- [x] A 3–6 page has no Swap and no Merge, shows the metadata table with differing rows marked, and its version pickers list only image versions.
- [x] Banner: after opening Difference on a 4-image page, Changed Pixels names the current pair. Changing the pair hides it until it is re-measured. (The hiding on `stale` is a loader unit test; in the browser the re-measure follows too fast to observe the gap.)
- [x] Malformed URLs: gap, `r7`, non-image, duplicate version. Each shows its message.
- [x] Every existing `version-compare`, `compare-image-y11n`, `group-compare` and `bulk-operations` spec passes unchanged.

**E2E (a11y)**
- [x] axe on a 4-image comparison and on the version panel with disabled boxes.

**Go (`server/api_tests`)**
- [x] Each decision 10 grammar error returns 400 with its message:
  - a gap
  - `v<i>` without `r<i>`
  - `r7`
  - a repeated key
  - a zero or negative id
  - `r3=` with an empty value
  - `r3=%ZZ`
  - `v3=` blank, `v3=0`, `v3=-1`, `v3=99999999999999999999`

  Each case is tested separately from `v3` being absent.
- [x] The multi-slot `.body` error returns the status only. Its HTML and `.json` carry the message.
- [x] Legacy shorthands (`r1` alone, `v2` without `r2`) still behave as today.
- [x] Missing versions: two distinct resources both defaulting to `v1` render. One resource in three slots with no `v<i>` is rejected as duplicates. An image with no persisted version is rejected by name. A redirect keeps `.json`.
- [x] Two-slot `.json` has exactly today's top-level keys and nested `query` keys. A three-slot `.json` has `slots` with only the projected fields and no pairwise keys.
- [x] A guest confined to a subtree: HTML, `.json` and `.body` all give not-found when slot 3 is outside it, and none leaks slots 1–2. Hidden and nonexistent slots give the same response.
- [x] Labels: two resources with the same truncated name, each in two slots, produce four distinct labels. Two resources named `A` (one with id 17) plus a third named `A (#17)` produce three distinct labels. The four-slot fixture `A (#17)`, `A` (id 17), `A` (id 18), `A (#17) · slot 1` produces four distinct labels.
- [x] A current image version numbered `0`, and a resource with two versions sharing a number: each multi-slot URL gives its error naming the resource, and neither appears in a picker. The two-slot path is unchanged.

**Suites, before starting and at the end**
- [x] `go test --tags 'json1 fts5' ./...`
- [x] `cd e2e && npm run test:with-server:all` (browser + CLI)
- [x] Postgres: `go test --tags 'json1 fts5 postgres' ./mrql/... ./server/api_tests/... -count=1` and `npm run test:with-server:postgres`

## Review

Built on `feat/multi-image-compare`, test-first for the server path, the bulk rule, the loader, the store, the version panel's selection and the review fixes. All twelve decision-numbered behaviors are in, with these differences from the plan text:

- **Changed rows are marked with visible text**, a "Differs" label in the row header, rather than the cards' `aria-label="Changed: …"`. A visible word reaches everyone, and a table row's `aria-label` is read inconsistently.
- **The HTML-only view model** is `compareSlotView` with per-slot `Pickers` and per-row `Cells`, because pongo2 has no index filter to pair `slots` with a parallel list.
- **The version panel's logic** moved out of its inline `x-data` into `src/components/versionCompareSelection.js`, unit-tested. The resource page passes `imageVersionNumbers`, which also leaves out versions numbered 0 or sharing a number, since the multi-slot page refuses those.
- **The version panel's root is `data-resource-versions`.** It was first marked `data-version-panel`, which the lightbox's version strip already uses; the full E2E run caught three specs matching both, and hover cards and lightbox keys key on that attribute too.
- **The bulk image check is a second parser** (`isComparableImage`) held to Go's by a shared fixture, `src/components/comparableImageCases.json`, run by both a Go and a vitest test. Review rounds found three parity gaps; each is now a fixture case.
- Slot keys with a leading zero (`v03`) are refused: the redirect and the pickers write `v3`, so such a URL could not round-trip.

Left as they are, with reasons:

- A slot's version picker reloads the page on change, as the pair page's pickers do. WCAG 3.2.2 would prefer an explicit control; changing it belongs to both pages at once.
- Version numbers above 2^53 lose precision in the panel's JavaScript, as they did before. Only a crafted import produces one.
- The pair path still answers an undecodable query key with 200; it is unchanged by design (decision 10).
- The version panel gives "Only images can be compared more than two at a time" also for an image version it leaves out because an import numbered it 0 or gave two versions one number. Telling the two apart needs a second list from the server for a case only crafted data produces.

Reviews: pi (`openai/gpt-6.2-sol:high`) reviewed the plan three times and the implementation three times; every finding was fixed or is listed above. Round 3 also led to reading a resource once when it fills several slots, and to collapsing whitespace in slot labels so names that only look alike are disambiguated.

Verification at the end: build, `scripts/css-scan-test.sh`, vitest, Go unit, the docs-site build, browser and CLI E2E, and Postgres (Go and E2E). Results are in the final commit's message and the session summary.
