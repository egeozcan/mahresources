# Image comparison on `y11n-image-compare`

Implements `docs/adr/0012-image-comparison-is-y11n-image-compare.md`, from the design session of 2026-12-02. Anchors were checked against `master` `028714d9`. Read the ADR first: it records why the swap happens, the upstream-first rule, and what is dropped.

**Prerequisite:** `y11n-image-compare@0.4.0` is on npm. Its plan is `docs/plans/2026-12-02-release-0.4.0.md` in the y11n repo. That release adds:
- the `wipe` mode
- `measure-diff`, which publishes Difference mode's settled results as the `y11n-diff-change` event, with `stale` and `unavailable` states and nothing published mid-drag
- Blink, at 1–3 switches per second, display-only
- Flip, which swaps Base and Compare in place in every mode and keeps the alignment (replacing the old module's Flip)

**Before** that release is published, this branch's adoption gate (Work 2) runs against the y11n release candidate, installed from its packed tarball (`npm install /path/to/y11n-image-compare-0.4.0.tgz`). Publication waits for it to pass. That step is in y11n's release checklist.

After publication, the branch pins the published `0.4.0` and reruns the gate. A published version cannot be repaired. If the published artifact fails, work stops and the user approves a new exact pin (0.4.1 or later).

Branch: `feat/image-compare-y11n`. ADR 0012 and the two `CONTEXT.md` terms (Version Comparison, Changed Pixels) are uncommitted on `master` and land with this branch's first commit.

## Settled decisions

These come from the design session and the ADR:

- **What is replaced.** The image half of a Version Comparison on `/resource/compare` is replaced. Nothing else on the page changes: the version pickers, the page-level swap, the summary banner, the text, PDF and binary comparisons, and the URL parameters (`r1`, `v1`, `r2`, `v2`, `from`). Every link that builds those parameters keeps working unchanged. Group compare is untouched.
- **What goes.** `src/components/imageCompare.js` (2,346 lines) and `src/components/imageCompare.test.ts` are deleted, and the old markup in `templates/partials/compareImage.tpl` goes with them.
- **How the package is pinned and loaded.**
  - The package is pinned exactly: `"y11n-image-compare": "0.4.0"`, following the `leaflet` precedent.
  - It loads with a dynamic `import()`, only on pages that contain the element, as its own chunk.
- **How the component renders.**
  - The full component UI is shown, with no `no-*` attributes.
  - It uses `theme="light"`, and the app accent is mapped onto `--y11n-*`.
  - `measure-diff` is on. **The banner's Changed pixels appears once the reader has opened Difference.** It keeps that value while it still describes the pair and alignment on screen, and hides when it no longer does (revised 2026-12-03; ADR 0012).
  - The version labels become the image labels.
  - There are two images only.
  - `flash-guard` is off.
- **Persistence and tests.**
  - No comparison state is persisted: it resets on reload, as today.
  - Tests cover the integration only, because y11n's own suite tests comparison behaviour.
- **Docs.** The docs describe each mode in a paragraph, define Changed Pixels, and send shortcut questions to the component's Help dialog (`?`).

## Decisions made in this plan (open to review)

- **`compareImage.tpl` is rewritten in place, not renamed**, so `src/components/compareTemplate.test.ts:9-11` keeps reading it. It renders **no custom element**. It renders a plain placeholder holding the escaped inputs, and the loader mounts the component only after verifying the registration (see Loader). A conflicting element registered by a plugin can never upgrade server-rendered markup and paint its own UI.

  ```html
  <div class="compare-image-slot" data-compare-image
       data-label="Image comparison: {{ panelTitle1 }} and {{ panelTitle2 }}"
       data-version-1="{{ comparison.Version1.ID }}" data-title-1="{{ panelTitle1 }}"
       data-version-2="{{ comparison.Version2.ID }}" data-title-2="{{ panelTitle2 }}">
    <p class="compare-image-failure" role="status"></p>
  </div>
  ```

  - The `<figure>`/`<figcaption>` children the loader builds are y11n's documented label source (y11n `y11n-image-compare.ts:1517-1527`).
  - The inputs are **plain attributes**, escaped by Pongo2 autoescape.
    - There is no `<img>` and no `<template>`, so nothing renders, nothing animates, and no version file is fetched before the verified mount (`version_api_handlers.go:216-236`).
    - Alpine Morph updates attributes but does not walk `template.content` (`@alpinejs/morph/src/morph.js:195-200, 522-524`). An attribute snapshot therefore stays current across a morph, where a template's captions would go stale. Pi reproduced the stale-template case in Chromium.
    - The loader builds the `<figure><img><figcaption>` children from these attributes with DOM setters (`textContent`, `setAttribute`), never HTML strings.
  - The status paragraph is present and empty from the start, so a later failure message is announced.

  - Nothing goes into script or an Alpine expression, so the `|json` rule that `compareTemplate.test.ts` enforces is not in play. That test checks only `x-data`/`@event` attributes, so it does not cover this attribute context. A new E2E (Work 5) proves the escaping instead.
  - `versionId` is the Resource Version's primary key, not its per-Resource number (`models/resource_version_model.go:7-12`, `server/api_handlers/version_api_handlers.go:191-201`).
  - The image URL stays on the existing same-origin route. Its scope check (`server/routes.go:798-799`, `application_context/resource_version_context.go:176-186`) and its `attachment` disposition are unchanged. `<img>` and canvas readback both work with `attachment`.
- **Loader.** `src/components/imageCompareLoader.js` lives in the main bundle and exports `loadImageCompare(doc = document, importer = () => import('y11n-image-compare'))`.
  - **Conflicting registration.** A plugin script may have registered `y11n-image-compare` first (`templates/layouts/base.tpl:43, 201`), and y11n silently keeps an existing constructor (y11n `src/index.ts:68-83`). If the check at step 2 fails, no element is ever created:
    - It is a load failure.
    - The figures stay hidden, and only the fallback shows.
    - No listener is attached.
    - A `console.error` names the conflict.
  - It imports the package once when it finds the compare partial's slot, and does nothing otherwise.
    - It matches `.compare-page .compare-image-slot[data-compare-image]`, not a bare document-wide marker.
    - A slot is mounted only if its required attributes are valid (two numeric version IDs, two titles).
    - A slot removed while the import is still pending is never mounted. Only slots still in the document when the import resolves are mounted, each with exactly one listener and no stale banner write. A plugin's own `y11n-image-compare` anywhere in the page (`templates/layouts/base.tpl:49-52`) neither triggers the import nor binds the banner.
  - **The sequence, in order:**
    1. Import.
    2. Verify that `customElements.get('y11n-image-compare')` is the package's exported class.
    3. Create the element with `theme="light"`, `measure-diff`, `fit="none"`, `fit-reference="largest"` and `label` (from the placeholder's `data-label`). Build its two figures from the placeholder's attributes.
    4. Bind the banner listener to that element, before connecting it. The listener accepts only events whose `composedPath()[0]` is that element, so a bubbling `y11n-diff-change` from a descendant is ignored.
    5. Insert it into the placeholder.
    6. Read its `diffSummary` if one is already present.

    This numbered sequence is authoritative.

    No event before step 4 can write the store.
  - **A mount lifecycle tied to the DOM.** Paste/drop upload can target the compare page's resource (`src/components/pasteUpload.js:200-228`) and, on success, morphs `.main` (`:746-754, 861-886`). Pi verified in Chromium that the morph removes the client-mounted child when the incoming markup holds only the placeholder.
    - `main.js` starts the loader after `Alpine.start()`.
    - The loader then keeps one `MutationObserver` on the document.
    - Each placeholder that appears gets its own mount, sharing **one** import promise.
    - Each mounted host that leaves the DOM is disposed, and the banner store is cleared.
    - A morph that re-renders the placeholder therefore remounts the component, and the banner never keeps a result for a host that is gone.
  - The chunk has no runtime dependencies, so it cannot import a main-bundle module. Work 2 checks that rather than assuming it.
- **Before upgrade, and if the chunk fails to load.**
  - The placeholder reserves the stage height. y11n's own host styling applies only after mount.
  - Because the inputs are attributes, the before-mount and failure cases are inert. Nothing animates, and no version file is requested.
  - Every app rule, the accent variables included, is scoped to `[data-compare-image]`, so a plugin's own `y11n-image-compare` is untouched.
  - The failure notice is the placeholder's status paragraph, outside the component. It is exposed and empty from the start, and is written when the import rejects or the registration conflicts, without moving focus.
  - It reads "The image comparison could not load." It has two links, "Download …" for each version, because the file route serves an `attachment` (`version_api_handlers.go:234`).
    - The loader builds them from the numeric `data-version-1` and `data-version-2`.
    - Their labels are set with `textContent`, from `data-title-1` and `data-title-2`.
  - The page controls stay usable.
- **How Changed Pixels reaches the banner.**
  - `comparePixelDiffStore.js` keeps the store's registration and its rule of writing through `Alpine.store(...)`, as its doc comment requires.
  - The listener moves to the loader, bound as in the Loader sequence. No other host, no descendant and no document-wide event can write the page's result.
  - The window `compare-pixel-diff` event is gone.
  - The store becomes `{ label: string|null }`. `label` holds y11n's `label` verbatim: `12.3%`, `~12.3% (sampled)` or `Sampled ~0% (inconclusive)`.
  - `overlapEmpty` is removed. `status: 'stale'` and `status: 'unavailable'` set `label` to null, and the stat hides.
  - y11n measures only in Difference, so the banner shows exactly the number Difference's panel shows.
  - Tests assert `detail.label` verbatim in the banner. They compare only the panel badge's metric portion, because the badge appends " changed" except for inconclusive labels (y11n `toolbar-controller.ts:1472-1479`).
- **Banner text, and no announcer of our own.**
  - The visible stat's label becomes "Changed pixels", the `CONTEXT.md` term (`templates/compare.tpl:136-140`). The stat is not a live region.
  - Every value comes from Difference, and y11n's own live region in Difference announces each settled result, never mid-drag in 0.4.0. A second announcer would speak the same number twice.
  - The comment at `compare.tpl:128-135` is rewritten to say so.
- **The app's modal guard must see Help.** y11n's Help is a native modal `<dialog>` inside the component's open shadow root (y11n `template.ts:560`, `toolbar-controller.ts:739-780`). `blockingModal` (`src/utils/modality.js:52-59`) searches only document-level `[aria-modal="true"]`. Without a change, Cmd/Ctrl+K opens Global Search behind Help and arms its trap (`src/components/globalSearch.js:149-155, 201-210`).
  - Help has two forms: native `showModal()`, and a scripted fallback `[aria-modal="true"]` dialog inside the shadow root (y11n `toolbar-controller.ts:747-792`).
  - `blockingModal` keeps its existing document scan and its `ignoreWithin` exclusions unchanged. Rendered document modals still block whatever has focus, including the schema editor's (`templates/partials/form/schemaEditorModal.tpl:12, 38`).
  - Both new checks honour `ignoreWithin`, using **shadow-inclusive** containment, because the existing `Node.contains()` does not cross a shadow boundary (`modality.js:52-59`). Tests exclude through the host and through an outer ancestor, not only through the dialog itself. The refusal helper keeps inserting an empty status before writing text (`modality.js:78-106`).
  - It *adds* one check. From the deepest focused element, found by walking `activeElement` through open shadow roots, it looks up the **ancestor chain**, crossing shadow boundaries, and treats as blocking a `dialog` that is open modally, or a rendered `[aria-modal="true"]`. Focus sits on a control inside Help, so checking only the element at each boundary would miss it.
  - Where `:modal` is unsupported, it falls back to `dialog[open]`, as y11n does (`toolbar-controller.ts:747-778`).
  - **Independent of focus.** Pi reproduced in Chromium that clicking the scripted fallback's backdrop moves focus to `<body>` while Help stays open (y11n `styles.ts:1377-1383`, `toolbar-controller.ts:831-855`). So `blockingModal` *also* checks the mounted compare component's shadow root for an open Help in either form, whatever has focus.
  - y11n 0.4.0 fixes the focus containment upstream: a backdrop click keeps focus in Help, and Escape works.
  - Global Search and Jobs (`src/components/globalSearch.js:149-155, 201-210`, `src/components/jobPanel.js:618-628, 701-709`) are refused in both cases.
  - The refusal notice is written **inside** Help, because a page-level notice is outside a native modal's accessible subtree. It carries the styles it needs inline, because `index.css` does not reach a shadow root.
  - Every app shortcut that checks `blockingModal` (Global Search, the Jobs drawer) is refused while Help is open. Escape closes Help, and focus returns to its invoker.
- **Default fit: `fit="none"` with `fit-reference="largest"` (open to review).** Today's overlay defaults to Relative, where each image keeps its own pixel size (`src/components/imageCompare.js:244-249`). y11n defaults to `contain` (y11n `src/core/state.ts:156-157`), which would scale a same-aspect 400×300 and 800×600 pair to equal rectangles (y11n `src/core/math.ts:363-380`) and hide the size difference before the reader touches anything. `fit="none"` (Actual) keeps the size ratio.
  - `fit-reference="largest"` is needed as well. With y11n's default `base` reference, the stage is sized to the Base image, so a larger Compare is cropped, and Difference clips to that same box (`stage-renderer.ts:284-297, 1278`). Pi reproduced the crop in Chromium. The old overlay fitted around the widest and tallest dimensions (`imageCompare.js:415-432`), which is what `largest` does.
  - The reader can still change both in Transform & Align.
- **Theming.** Only the accent is mapped: `[data-compare-image] y11n-image-compare { --y11n-accent: #b45309; --y11n-accent-hover: #92400e; --y11n-accent-text: #ffffff; }`. The hover is mapped too, because y11n resolves it separately (`styles.ts:74-76, 240-252`), and pressed controls would otherwise turn blue on hover. Contrast against white is checked: amber 800 at 7.0:1. in unlayered `public/index.css` (amber 700, the app's `--nav-hover`, 5.0:1 against white).
  - The border, surface, background, text and focus-ring tokens keep y11n's light defaults, because y11n's axe suite and its WCAG 1.4.11 and 2.4.13 choices are made against them.
  - Overriding them with the app's `#d6d3d1` border and `#fbbf24` focus colour would drop control-boundary and focus contrast to 1.37:1 and 1.53:1 against `#f5f5f4`.
- **CSS cleanup.** Image-module selectors are removed from both authored sources, root `index.css` and `public/index.css`, only where no template or JS still references them.
  - `.compare-swap-btn-sm` (root `index.css:263-268`) becomes orphaned when `compareImage.tpl:60` is replaced, and goes then.
  - `.compare-toolbar`, `.compare-segmented-control` and the text-view controls (`compare.tpl:33`, `compareTextToolbar.tpl:3-16`, `compareTextViews.tpl:6-11`) stay.
  - So do the text-control arms of the shared selector lists (`public/index.css:2944-2955`). Their orphaned `.compare-swap-btn-sm` arms go.

## Work

### 1. Baseline

- [ ] In a fresh worktree at a recorded `master` SHA:
  - `npm ci`
  - `(cd e2e && npm ci && npx playwright install --with-deps chromium)`, as in `.github/workflows/ci.yml:115-121`. `--with-deps` installs the OS packages Chromium needs.
  - `npm run build` from the root
  - Docker must be running for the Postgres suites.
  - Also record `./scripts/css-scan-test.sh`, which Work 3 reruns. The Postgres runner reuses an existing binary (`e2e/scripts/run-tests-postgres.js:23-31`). Then run and record:
  - `npm run test:unit` (Vitest)
  - `go test --tags 'json1 fts5' ./...`
  - `cd e2e && npm run test:with-server:all`
  - `cd e2e && npm run test:with-server:postgres`
  - `go test --tags 'json1 fts5 postgres' ./mrql/... ./server/api_tests/... -count=1`

  This makes "pre-existing" failures provable.

### 2. Dependency, adoption gate, loader (TDD)

- [ ] **Order:**
  1. Install the y11n release candidate's packed tarball, uncommitted. The lockfile change is not committed.
  2. Build the minimum integration (Work 2's loader and Work 3's template, store and banner).
  3. Run the adoption gate. Before publication is authorized, it also includes, against the packed build:
     - Wipe: both served images render, and the visible divider moves by keyboard and by a real tap (a context with `hasTouch`, since the default project is desktop Chrome without touch, `e2e/playwright.config.ts:29-35`)
     - at 320 px: the visually hidden native range has focus, name and value, and the grip is visible and shows focus
     - the Help fallback (forced by stubbing `showModal`):
       - A backdrop click either keeps Help open with focus inside, or closes it with focus restored. y11n permits both.
       - Then reopen it, force focus outside Help, and check that Escape closes it and that the app guard still refuses Search and Jobs.
       - Native modality is asserted in Chromium only, because happy-dom's `showModal()` just sets `open`.
     - the in-place Flip test
     - the exact-value and terminal-failure checks below
     - the release-sensitive Work 5 checks, so that a fix that has to be made in y11n is found before publication:
       - real served AVIF, EXIF and ICO geometry, with the **first overlay render asserted before Fit is touched**. Unequal sizes stay unequal, and **visible edge markers** on every edge of the larger image are on screen, in both URL orders. Checking layer dimensions alone passes even when the image is cropped.
       - HEIC and TIFF reaching `unavailable` / `load-failed` in Difference (y11n `y11n-image-compare.ts:3779-3789`)
       - the themed axe audit
       - the VoiceOver checks
     - the Blink accessibility checks:
       - Pixels are sampled on a known **differing** patch, away from badges.
       - At each tick, the visible frame's accessible name matches its pixels.
       - Live-region writes are bracketed between Start's and Stop's own announcements, and none may fall between them.
       - After Stop, the restoration is verified. Note that y11n's paused-animation naming (`stage-renderer.ts:352-381`) is not Blink's, so this checks Blink's own stills.
     - the Difference legend, reachable by keyboard: Tab to the disclosure, open it, and the legend is exposed. It replaces the old radio label's explanation (`compareImage.tpl:45-52`).
  4. Report to y11n's release step, which publishes.
  5. `npm install --save-exact y11n-image-compare@0.4.0` from the registry. Then, from a **clean** `npm ci`, rerun the whole gate, including the checks listed in step 3.
     - Verify that the lockfile resolves the package from the registry, not the local tarball.
     - Verify that its integrity equals the SHA-512 recorded for the approved tarball.

  Before each gate run (steps 3 and 5), run `npm run build`, because tests load the emitted `public/dist` files, not `node_modules` (`templates/layouts/base.tpl:15-18`). The bundle check also inspects the **entry's static import graph**, so no y11n code is reachable from `main.js` without the dynamic import.

  The commit message for step 5 says why: the component replaces 2,346 lines of in-house comparison (ADR 0012).
- [ ] Adoption gate. Write these as the first tests in `e2e/tests/compare-image-y11n.spec.ts`, failing until the integration exists. If any fails because of y11n, the fix goes to y11n (ADR 0012) and this branch waits.
  - **Appears, holds, hides.**
    - On a cold load in Side-by-Side, the stat is hidden.
    - After the reader opens Difference, it shows the value that Difference's panel shows, waited for by `revision`, not by a fixed delay.
    - Back in Side-by-Side it keeps that value.
    - After a Base/Compare or offset change outside Difference it hides (`stale`).
    - **Inside Difference**, a committed Base or offset change hides the old value *before* the replacement arrives (`stale` first, then the new `revision`). y11n's plan publishes `stale` on committed changes in every mode.
  - **Blink leaves it alone.**
    - Record the label and `revision` after Difference.
    - In Toggle at rate 2, observe A→B→A by sampled pixel colour, then Stop.
    - The stat still shows the same label, and no event fired.
  - **An exact value.** On a small, opaque, integer-aligned fixture where exactly the right half differs, Difference reports exactly `50%` (not sampled), in the event and in the banner. Parity alone could pass with a wrong number, because both are fed from one result.
  - **Ready to unavailable.** After a ready banner, set the component's images to one image (pair removal). The event is `unavailable` / `too-few-images` (not `stale`), `revision` is unchanged, `diffSummary` matches, and the stat hides. A hidden stat plus speech alone would also pass on `stale`, and pair removal already has its own announcement (y11n `y11n-image-compare.ts:1813-1828`).
  - **Settled only.**
    - In Difference, hold a warp drag known to change the metric past the debounce.
    - During the hold: no event, no change to the stat, and no *new write* to y11n's dedicated Difference live region (y11n `y11n-image-compare.ts:3849-3857`), observed with a `MutationObserver`. The visible panel may preview, as upstream permits, and earlier text may remain. Parity between banner and panel is a claim about **settled** results only.
    - After release: exactly one settled `ready` event and one Difference result write. A `stale` before it is allowed, because y11n's contract permits `stale` → `ready` when no matching result was buffered.
    - The drag is chosen so that a preview and the final position give **different** results. The delivered value and `diffSummary` must equal the final geometry's result, not merely arrive once.
    - Geometry announcements from nudges are a separate kind and are not counted as duplicates.
- [ ] Red: `src/components/imageCompareLoader.test.ts`:
  - no element → importer not called
  - an element → called once
  - called twice → still once
  - a rejected import → `console.error`, no throw
- [ ] Green: the loader. Call it from `src/main.js`.
- [ ] `npm run build-js`, then check the emitted chunk graph, not a grep:
  - **Request URLs.** `build.manifest: true` is enabled in `vite.config.mjs`, which is harmless in production, so every build, including the one E2E runs against, writes `public/dist/.vite/manifest.json`. It identifies the y11n chunk's file name.
  - **Module membership and the rewrite count.** These come from a small `generateBundle` check in `vite.config.mjs`, run before the existing rewrite. It fails the build if:
    - the y11n chunk contains anything but the package
    - its transitive imports reach a main-bundle file (the lazy-chunk rule)
    - the `escape-trailing-template-tab` regex (`vite.config.mjs:5-13`) matches in it
  - **A Worker**, if the packed 0.4.0 actually emits one, is discovered from its own emitted-asset metadata, not the app manifest, and inspected separately. E2E gets its URL from there.

  E2E tests read that manifest for the chunk's URL. They match it in `page.on('request')` and `page.route`, never a hard-coded hashed name.

### 3. Template, store, banner, CSS

- [ ] Rewrite `templates/partials/compareImage.tpl` as decided. The include in `compare.tpl:268-280` stays as it is.
- [ ] Red: `comparePixelDiffStore.test.ts` and `imageCompareLoader.test.ts`:
  - a `y11n-diff-change` from the bound host reaches the store as `label`
  - one from another host, or dispatched on `document`, is ignored
  - no listener is attached, and the images stay hidden, until the constructor check passes
  - `stale` and `unavailable` clear the label
  - a foreign `y11n-image-compare` placed *before* the `[data-compare-image]` placeholder neither triggers the import nor writes the store
  - the old window event is no longer handled. This negative test lives in the store test only, at the listener boundary.
- [ ] Rewrite the store's obsolete transport comment (`src/components/comparePixelDiffStore.js:6-10`).
- [ ] Red, then green: `src/utils/modality` tests. Both Help forms inside an open shadow root, holding focus, are returned by `blockingModal`: a `dialog` opened with `showModal()`, and a scripted `[aria-modal="true"]` fallback. The refusal notice is inserted inside each and styled.
- [ ] Green: the store, the loader binding, the banner markup and its comment (`compare.tpl:128-141`).
- [ ] CSS:
  - the accent mapping, hiding the placeholder's figures, the reserved height, and the load-failure notice in `public/index.css`
  - dead-selector removal in both sources, checked by grep across `templates/` and `src/`
  - then `./scripts/css-scan-test.sh`

### 4. Delete the old module

- [ ] Delete `src/components/imageCompare.js` and `src/components/imageCompare.test.ts`. Remove `src/main.js:88` and `:233`.
- [ ] `src/components/textDiff.js:435` points at `imageCompare.onRadiogroupKeydown` for its contract. Make the comment state the contract itself.

### 5. E2E

**Removals.** The triage is from the 2026-12-02 survey.
- Every removal is listed in the commit message.
- Only fixtures left unused are deleted: `imageVersionedId`, its setup (`compare-page-teardown.spec.ts:229-241`) and its cleanup entry.
  - The PDF, mixed-type, text-fold and ICO fixtures in `:209-273` stay.
  - `imageResourceId` stays, because the disposition test at :336-347 uses it.

- [ ] Delete `e2e/tests/regressions/compare-manual-alignment.spec.ts`.
- [ ] Delete `compare-difference-measurement.spec.ts` and `compare-registration-scale.spec.ts` once their host-level assertions are ported (below).
- [ ] `compare-page-teardown.spec.ts`: delete the old-module tests at :466 (flip), :506 (mode-control arrows), :531 (reveal slider), :634 (radiogroup Up/Down) and :706 (mode buttons on a narrow viewport). :660 (dimensionless overlay) is ported, not deleted.
- [ ] `accessibility/c17-bh030-compare-view-a11y.spec.ts`: delete :72 and :90 (the old radiogroup). :56 stays. In the axe test at :106-118, remove the old radiogroup from its `include` and leave the metadata cards. The component and the banner get their own audit below. Pre-existing page findings that the test notes stay baselined separately, not mixed into the new audit.

**Rewrites.**

- [ ] `version-compare.spec.ts:187-239` (the whole image-mode test, including its old Slider and `aria-checked` assertions) is **replaced**:
  - Six mode buttons are inside the component's shadow root, `wipe` among them, and Tab reaches the mode switcher.
  - At 320 CSS px, **all six** are named, visible and operable (`compare-page-teardown.spec.ts:706-715`).
  - The Onion opacity assertion is kept, re-expressed against y11n.
- [ ] Picker tests (`08-a11y-aria-labels-and-roles.spec.ts:75-107`, `version-compare.spec.ts:253-273, 428-449`) are scoped to exactly the two `.compare-version-select` controls, named "Left version" and "Right version" (`templates/compare.tpl:40-81`). Dropdown actions use those names, so y11n's shadow pickers cannot satisfy them.
- [ ] `version-compare.spec.ts:214-237`: keep its action, Space/Enter on the **Toggle stage**, and assert that the rendered image changes, by the sampled pixel colour of distinct fixtures.
- [ ] **In-place Flip** (replaces `compare-page-teardown.spec.ts:466-501` and `compare-manual-alignment.spec.ts:203-219`), run against the packed candidate before publication. It sets `fit-reference="base"` explicitly, because under the default `largest` an accidental rebase would go unseen. It uses a pair with **unequal dimensions and unequal label lengths**, so accidental rebasing changes Fit scale and camera origins (y11n `stage-renderer.ts:284-297, 930-951`). Geometry is compared immediately before and after Flip, *within each mode*:
  - Apply an offset, open Difference, and wait for a ready banner, so the result describes the offset.
  - Click "Swap Base and Compare".
  - There is no navigation, and the URL is unchanged.
  - In Side-by-Side, the two sources and their names exchange panes, and each image's **pane-local** fiducial geometry is unchanged.
  - In an overlay mode, fiducials keep their **absolute** screen positions, asserted on **unclipped geometry**, meaning the rendered layer boxes. In Wipe, Flip moves the sources between complementary clips, so a visible marker can disappear without its geometry changing (y11n `stage-renderer.ts:1225-1278`). Wipe's sides are then sampled separately, to confirm which source paints on each side.
  - The banner goes stale. In Difference, a new ready result follows.
  - Flip is offered in the default two-image Toggle (y11n's effective pair scope).
- [ ] `version-compare.spec.ts:607-645`: keep the merge assertions *and* the picker-chip assertions (`.compare-side-label--old/new` is the picker toolbar, `templates/compare.tpl:35, 63`). Add, separately, the complete accessible names of the rendered shadow panes, including the pane ordinal y11n adds (`stage-renderer.ts:889-901`).
- [ ] Paint assertions ported:
  - A translucent pair's Difference **map** paints black where the images match (`compare-difference-measurement.spec.ts:288-308`).
  - In Toggle, exactly one source paints, and the inactive source is absent from the paint and from the accessibility tree (`compare-registration-scale.spec.ts:225-269`).
- [ ] Journeys extended (`compare-difference-measurement.spec.ts:498-512, 720-752`):
  - Leaving and re-entering Toggle leaves Blink stopped.
  - A keyboard nudge that changes the value produces exactly one result announcement of the new percentage, with no duplicate from the banner.
- [ ] Page-level Blink coverage (porting `compare-difference-measurement.spec.ts:378-387, 460-497`):
  - Blink is stopped on revisit.
  - Turning on reduced motion during playback stops it.
  - After a reload under reduced motion, the visible refusal reason shows.
  - The page banner was neither filled nor invalidated by Blink.
- [ ] Paste/drop refresh. Paste upload targets a group or note given by `data-paste-context` or an `ownerId` URL parameter, not the compared resource (`pasteUpload.js:200-238, 765-786`), and an ordinary compare URL supplies neither (`compare.tpl:5-13, 268-278`).
  - The test seeds a group and opens the compare URL with `&ownerId=<group>`.
  - A real paste upload succeeds and morphs `.main` without a document reload.
  - The component is remounted and working, and the banner is cleared until Difference runs again.
  - The test also changes a version's title between renders. After the morph, the rendered pane name and the fallback download name show the **new** title.
  - No upload affordance is added to the compare page.
- [ ] `version-compare.spec.ts:278-298` ("swap sides"): it asserts on the first `.compare-page img`, which is now the hidden light-DOM source. After the page swap, assert that each rendered source and its accessible image name moved together (compare `compare-page-teardown.spec.ts:466-501`), not only the captions or the light-DOM inputs.

**Ported from the deleted specs**, re-expressed against the component:

- [ ] A real-file alignment test with a **viewport resize** (porting `compare-manual-alignment.spec.ts:293-314`): after reflow, the offset is the same relative to the displayed image, not the same in screen pixels.
- [ ] The banner updates after an alignment change, on a zero-to-positive fixture: identical images give 0 %, then an offset gives > 0 %. Wait for the event (`compare-difference-measurement.spec.ts:616-629`).
- [ ] The page's picker toolbar (`templates/compare.tpl:33-84`) keeps its axe coverage from `compare-difference-measurement.spec.ts:334-343`, with its existing baseline.
- [ ] Real served AVIF and EXIF files (`compare-registration-scale.spec.ts:186-218, 271-291`), measured on the **rendered image layers in an overlay mode** (y11n `stage-renderer.ts:1275`, not the Side-by-Side pane boxes at :930-954):
  - With `fit="none"` (actual size), the AVIF pair renders at its 2:1 ratio on both axes.
  - Switching to `contain` registers the pair: equal rendered rectangles at matching positions.
  - The EXIF pair renders as equal, correctly oriented portrait rectangles on both axes.
- [ ] Dimensionless images (ICO, `compare-page-teardown.spec.ts:660-703`) overlay in the component: both sources decode, both painted rectangles have positive area, and they intersect and share a centre. The overlay renderer can size layers from fallback reference dimensions (y11n `:1263-1275`).
- [ ] HEIC and TIFF versions (`compare-difference-measurement.spec.ts:642-682`), including a TIFF with stored dimensions:
  - The component shows its own load-error state for a format the browser cannot decode.
  - **Opening Difference** produces `unavailable` / `load-failed` (awaited), and the stat stays hidden.
  - The page does not break.

**New, in `e2e/tests/compare-image-y11n.spec.ts`.** Fixtures: two PNG versions of one Resource with a known changed fraction (right half differs). Capture both version primary keys from the API, never assume 1 and 2.

- [ ] An image Version Comparison defines `y11n-image-compare`.
  - Its two **shadow-rendered** sources carry the captured keys in URL order, both decode (`naturalWidth > 0`), and their labels equal the page's panel titles. Light-DOM inputs alone prove nothing, because y11n hides them (y11n `template.ts:157-159`).
  - After the page swap, the order and labels are reversed.
- [ ] After opening Difference, the banner shows "Changed pixels" with the component's label (`50%`, or the sampled form).
- [ ] Every entry point, clicked for real rather than by URL, lands with both shadow-rendered images decoded and the exact expected version IDs:
  - the version panel's "Compare Selected" (`templates/partials/versionPanel.tpl:92`)
  - the similar-resources link in `templates/displayResource.tpl:247`, and separately the `[similar]` shortcode's link (`shortcodes/similar_handler.go:217`).
    - Both read *stored* similarity pairs (`application_context/resource_crud_context.go:96-104`, `shortcodes/similar_handler.go:118-144`), and the E2E fixtures turn hashing off (`e2e/fixtures/server-manager.ts:181-211`).
    - These two tests run against an isolated server started with hashing on, by a server-manager option, with a short hash poll interval (`main.go:223`, `hash_worker/worker.go:135-155`).
    - The fixture is two **distinct** resources with known matching perceptual hashes, within both distance guards (`application_context/resource_crud_context.go:103-119`).
    - The tests wait, with a bound, for that exact pair, and click the link for it. No production seeding route is added.
  - the bulk compare action (`src/components/bulkAction.js:21`)
  - the resource title bar's secondary action (`resource_template_context.go:406-409`, `templates/partials/title.tpl:68-77`). It lands on the picker-only page first by design (`compare_template_context.go:52-80`), then on the component after picking.
  - Each click is scoped to its emitter's container, because Similar Resources and `[similar]` can emit the same URL (`templates/displayResource.tpl:231-247`, `shortcodes/similar_handler.go:176-181, 215-218`).
- [ ] Shorthand resolution: one case with `r2` omitted but a version supplied (because `r1` alone stays picker-only, `compare_template_context.go:51-88`), and one where a missing version resolves to the Resource's *current* version when that is not its highest-numbered one (`compare_template_context.go:82-145`). Both assert the resolved version IDs.
- [ ] Reduction, both compare-link emitters render the component. After the page swap, `from=reduction:<id>`, the backlink, its filters and its fragment are all preserved, and the version IDs are as expected.
  - The server-rendered member row (`templates/partials/reductionMember.tpl:126-131`): extend `e2e/tests/resource-reduction.spec.ts:949-969`.
  - The dynamically appended member (`src/components/reductionReview.js:228-235`): use the paged-cluster fixture (`resource-reduction-member-paging.spec.ts:54-101`), opened with **non-default filters**, and click an appended member's link.
    - Assert the exact decoded version IDs before and after the swap.
    - Follow the backlink and verify that the filters (`fq`, `fa`, `reductionReview.js:670-681`) are restored, and that the fragment resolves to the **original cluster's heading**, not merely that the URL contains `#cluster-…` (`reductionStart.js:130-136`). An empty-filter start would let broken forwarding pass.
    - The filters are chosen to preserve the fixture's member-budget selection of the target cluster (`resource-reduction-member-paging.spec.ts:54-101`).
- [ ] Escaping: create a cross-resource pair, because same-resource titles omit the resource name (`compare_template_context.go:221-253, 516-530`), named `"><img src=x onerror=window.__xss=1>`. Assert:
  - the component's rendered **accessible names** show it literally: the shadow root's labelled container (y11n `toolbar-controller.ts:1134`) and the pane names, not just the host attribute
  - no element was injected
  - `window.__xss` stays undefined
  - with the chunk aborted, the fallback notice's "Download …" link names render the hostile name as text, set by `textContent`, never interpolated HTML
- [ ] Scope: a new spec under `e2e/tests/auth/` (the `auth` Playwright project, `e2e/playwright.config.ts:40-44`):
  - The server and credentials come from `auth.fixture.ts:103-127`. The browser logs in as a scoped user with `loginAs` (`:142-159`), and direct requests use that context's request client.
  - Every case first asserts the session is that scoped user, not anonymous and not unscoped.
  - a session confined to a subtree holding both versions: assert that the session is the scoped user, both files decode, **open Difference**, and wait for a ready `revision` and its label
  - mixed-scope pairs, in both orders (in-scope first, out-of-scope first): no `[data-compare-image]` placeholder is rendered and no out-of-scope image is requested, and the direct file request returns the route's actual 404 (`version_api_handlers.go:193-204`)
  - a pair entirely outside the subtree gets no component
  - in every out-of-scope case, including both mixed orders, the response contains neither the forbidden resource's title nor its file URL (`compare_template_context.go:39-48, 87-100`)
- [ ] `blockingModal` regressions: the schema-editor modal (`templates/partials/form/schemaEditorModal.tpl:12, 38`) still blocks Global Search and Jobs while focus sits in a nested shadow root, and `ignoreWithin` still applies to the new checks.
- [ ] Help and the app's shortcuts, in Chromium, for both Help forms. The native branch is asserted with `:modal` in the real browser, not a DOM shim. The fallback is forced by stubbing `showModal`.
  - It reuses the 320×180 refusal pattern (`e2e/tests/accessibility/dialog-shortcut-refusal.spec.ts:23-37`). It also checks for real clipping with Help scrolled, inside Help's own overflow container and the transformed fallback (y11n `styles.ts:1362-1383`), not just viewport bounds.
  - **Non-obstruction is an acceptance criterion** for both Help forms at 320×180: with a refusal notice present, Close stays visible and operable, and the notice does not cover the focused control. The app's notice is fixed to the viewport (`public/index.css:205-224`).
  - with Help open, Cmd/Ctrl+K (Global Search) and the Jobs shortcut are refused, with the notice visible inside Help
  - Escape closes Help, and focus returns to its invoker
  - Whether the notice is spoken is checked once with VoiceOver and recorded in Review. A visible `role="status"` is not proof of speech. The same VoiceOver pass also confirms that one settled Difference result is announced, since the app removed its own announcer.
- [ ] No y11n request, and `customElements.get('y11n-image-compare')` undefined, on all of these (`compare.tpl:268-278`):
  - text and PDF comparisons
  - binary comparisons
  - a comparison of the same **image** version on both sides
  - image/text pairs in both orders, which pin the two-sided category check (`compare_template_context.go:170-179`)
  - the picker-only page
- [ ] Before upgrade and after load failure, with an animated GIF version as one side:
  - Delay the chunk with `page.route`: no light-DOM image is visible and nothing animates before the upgrade.
  - Delay and abort: **zero** version-file requests until a download link is clicked, because the inputs are attributes.
  - Abort the chunk: the status notice is written into the pre-existing, empty, exposed region without moving focus, and is included in the manual VoiceOver check. The two links sit beside the region, not inside it.
  - Each download is captured, and its bytes are verified against that version's persisted file. Its two "Download …" links are reachable by Tab and work. The images stay hidden, and the version pickers and swap still work.
  - Pre-register an incompatible `y11n-image-compare` class that **paints its own shadow content** before the import. Nothing of it appears, because no element is created: the same fallback shows, the store is never written, and the error names the conflict.
- [ ] One evaluation of the main bundle: an init script wraps `customElements.define` and counts attempted `expandable-text` definitions before forwarding (`src/webcomponents/expandabletext.js:160`), expecting exactly 1. There are also no `pageerror` events.
- [ ] Keyboard activation (replacing `c17-bh030-compare-view-a11y.spec.ts:72-105`): y11n's mode buttons are pressed toggle buttons, not radios.
  - Enter or Space activates a mode, `aria-pressed` moves, and the mode change is announced.
  - In Difference, the panel's built-in legend explains what black means. That is a y11n 0.4.0 addition, because the old radio's label carried it (`compareImage.tpl:45-52`) and y11n renders no such text today (`toolbar-controller.ts:1472-1511`).
  - **Manual Toggle:** each step's announcement names the version now shown (`version-compare.spec.ts:225-236`).
  - **Blink:** the visible frame's accessible image name matches its pixels at each sampled tick, using the accessible alternative its still keeps (y11n `stage-renderer.ts:352-381`). There are **no** live-region writes driven by ticks, because y11n forbids tick announcements.
  - **Difference:** Tab to its text-alternative disclosure (y11n `template.ts:261-273`) and open it. The legend is exposed, and reverses with Invert.
- [ ] Keyboard and narrow width:
  - Tab reaches Wipe's divider control. It is named "Wipe divider", and its value changes with arrow keys.
  - At 320 CSS px, Tab reaches named, unobscured controls: the mode switcher, Wipe's control and the Difference text alternative. Checked by focus order and visibility, not by axe.
- [ ] Axe, in the a11y suite, scoped to the component and the banner (`include`), with the component in each of its six modes, and in Toggle with Blink running as well as stopped. Pre-existing page violations stay out of this gate.

### 6. Docs

- [ ] `docs-site/docs/features/versioning.md:97-163`: replace "Image Comparison" with:
  - one paragraph per mode, using the component's actual labels: **Side-by-Side**, **Toggle** (with Blink, at up to 3 switches per second), **Fade**, **Wipe**, **Onion**, **Diff** (with its **Diff Breakdown** disclosure), and **Keyboard shortcuts and help** (y11n `template.ts:162-181, 197-199, 261-273`)
  - Black means unchanged, unless Invert is on, when white does
  - zoom and pan
  - Transform & Align in a paragraph (anchor, fit, offsets, warp)
  - "Changed pixels":
    - the ADR's definition, and the sampled and inconclusive forms
    - it measures the selected Base/Compare pair, not whatever image Blink is showing
    - any change to the measured pair or to the alignment, Flip included, hides the value until Difference measures again
    - for animated images it describes the paused frames Difference compares, not the current playback
    - it appears once you open Difference, and hides when the pair or the alignment changes
    - uncovered area is compared as black, so a black pixel facing uncovered area does not count as changed
  - one line pointing to Help (`?`) for shortcuts
  - "Swap Base and Compare": it swaps in place and keeps the alignment, with no navigation. This is distinct from the page's swap button, which reloads with the sides exchanged and resets alignment (`templates/compare.tpl:57-60`).

  Delete the "Aligning two versions by hand" key table (:131-157). Keep the reduced-motion explanation (:109), adapted to Blink. At :204, replace "Left"/"Right" with the resource-name labels the component now shows (`compare_template_context.go:221-231, 516-519`).
- [ ] `docs-site/docs/user-guide/bulk-operations.md:126`: replace the stale four-mode list with the six modes.
- [ ] `docs-site/static/img/screenshot-manifest.json:316-329`: update the description, and replace `interactions: []` with the switch to Difference and the wait for the settled banner.
- [ ] Give `version-compare.png`'s capture recipe a wait for the loader's **verified mount** (the component present inside `[data-compare-image]`), not just `customElements.whenDefined`. Then switch to Difference and wait for the banner value. Its row says "no interaction" today (`.claude/skills/retake-screenshots/SKILL.md:267-287`).
- [ ] Retake `version-compare.png` with the retake-screenshots skill.
- [ ] `./docs/plans/generate-index.sh`.

### 7. Review

- [ ] Review rounds over the branch from a clean pinned checkout, stopping after one round with no P0/P1 or at round 10. Reaching round 10 ends *iteration*. It does not clear blockers still open, which are reported to the user with a disposition each.
  - The SHA and `git status --porcelain` are checked before and after each round, because `-xt edit,write` still leaves pi's bash tool.
  - Results come from a rebuild at that SHA from its lockfile, in a **fresh, disposable checkout per round**, so ignored generated assets (`public/dist`) cannot carry over from one round to the next. The y11n tarball's integrity hash is recorded with each round.
  - Review notes are written outside the checkout before folding in. Each round is `pi -p --no-session -xt edit,write --model openai/gpt-6.2-sol:high "<prompt>" < /dev/null`, run in that worktree, with the P0-P3 rubric and a `BLOCKING COUNT` line. If that model refuses, use `deepseek/deepseek-v4-pro:high`. Each round records in this plan's Review section:
  - the reviewed SHA
  - the test results at that SHA
  - the disposition of every finding, P2/P3 included

## Verification (definition of done)

- **Suites.** All of these, run after a fresh `npm run build`, are green or match the baseline with every difference explained:
  - `npm run test:unit`
  - Go unit tests
  - browser and CLI E2E (`test:with-server:all`)
  - Postgres E2E
  - Postgres Go (`go test --tags 'json1 fts5 postgres' ./mrql/... ./server/api_tests/... -count=1`)
- **Behaviour.**
  - The adoption gate passes.
  - Every entry point lands with both shadow-rendered images decoded.
  - Scope holds for the component's images.
  - Non-image comparisons load no y11n code.
  - A delayed or failed chunk shows nothing animated, and a failed one shows working links to both versions.
  - Axe is clean in all six modes.
- **Cleanup.**
  - Specific greps all return nothing:
    - `git grep -n -e "components/imageCompare.js" -e "Alpine.data('imageCompare'" -e "data-compare-heatmap" -- src templates e2e`. The exact `.js` path matters, because `components/imageCompareLoader.js` stays.
    - `compare-pixel-diff`, apart from the store test's single negative case
  - The retained `compareImage` references are expected: `compareTemplate.test.ts:9` and the include at `templates/compare.tpl:270`.
  - Each listed exception is named in the Review section.

## Review

### Plan review, round 1 (pi, openai/gpt-6.2-sol:high, 2026-12-02): 9 blocking

All 9 were folded into this revision, along with most of the P2/P3 findings. Claims checked before folding in:
- `package.json:19` has `test:unit`, not `test`.
- The swap test asserts on the first `<img>` (`version-compare.spec.ts:278-298`).
- `.compare-swap-btn-sm` is orphaned (root `index.css:263-268`).
- `bulk-operations.md:126` lists four modes.

Main changes:
- The adoption gate.
- A separate announcer, because the old stat-as-live-region idea was unreliable and would have double-announced.
- Accent-only theming, instead of the low-contrast token mapping.
- Entry points are clicked for real.
- The escaping and scope tests.
- The fallback layout.
- Ported host-level assertions.
- A cleanup grep with named exceptions.

The two y11n-side findings, the cold Side-by-Side metric and the stable measured pair, went into the y11n plan's round-1 revision.

### Plan review, round 2 (pi, openai/gpt-6.2-sol:high, 2026-12-02): 4 blocking

All 4 folded in:

- **The adoption gate compared two displays of one result.** It now records the result and pair before Blink, witnesses real ticks, and pins parity on entering Difference only for static rasters. y11n's plan now states where the two numbers can differ.
- **Difference could publish mid-drag.** y11n's plan now defers *publication* during drags in both paths, and the gate asserts it in both.
- **y11n's Help is invisible to `blockingModal`.** Verified: `src/utils/modality.js:52-59` scans only document-level `[aria-modal="true"]`. A new decision and test cover it.
- **The scope test was in the wrong Playwright project.** It moved to `e2e/tests/auth/`, with mixed-scope pairs in both orders.

P2s folded in:
- the store binds to its own host
- figure/figcaption children, for the fallback's captions
- format coverage ported (AVIF/EXIF geometry, ICO, HEIC/TIFF)
- stronger keyboard and swap assertions
- shorthand resolution and both similar-link emitters
- chunk-graph inspection instead of a grep
- fixture line ranges and the shared selector arms corrected
- the axe include fixed
- the Postgres Go gate, the review command and the screenshot recipe added

`CONTEXT.md` and ADR 0012 were corrected. Uncovered area is compared against black, not "always changed".

### Plan review, round 3 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 3 blocking

Trend 9 → 4 → 3. Under the same narrowed rubric as y11n round 3 (mechanics at most P2 unless the plan misleads).

**Scope change between rounds.** After y11n plan round 4 did not converge, the user narrowed two settled decisions on 2026-12-03:
- `measure-diff` publishes Difference's settled result only.
- Blink runs at 1–3 switches per second.

This plan follows. The banner now appears after Difference is opened, and our own announcer is removed, since y11n announces in Difference. The adoption gate tests appear, hold, stale, Blink and settled-only.

All 3 blocking folded in:
- **Drag previews spoken.** y11n 0.4.0 now delivers only settled results to its live region as well as the event. The gate checks both.
- **The Help notice.** It is written inside Help, both Help forms are detected, and Search and Jobs refusal are tested, with a VoiceOver check.
- **The similar-resource tests.** They need stored similarity pairs, because E2E turns hashing off. Corrected in round 5: the pairs come from an isolated hash-enabled server, not a seeder.

P2s folded in:
- a dedicated host marker against foreign hosts
- `revision`-based waits
- a persistent Vite manifest for chunk discovery
- AVIF actual-size ratio and EXIF rectangles
- both Reduction emitters, and shadow-rendered sources
- `loginAs` and session assertions
- no animated fallback, plus links on failure
- axe scope and keyboard reflow at 320 px
- docs on what the banner measures

### Plan review, round 4 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 4 blocking

The trend is 9, 4, 3, 4.

All 4 folded in:
- **Stale inside Difference.** y11n's plan now publishes `stale` on committed changes in every mode, and the gate checks that the old value disappears first.
- **`blockingModal` is extended.** The existing scan stays and a shadow-path check is added. A schema-editor regression test was added.
- **Conflicting tag registration** is detected after import and handled as a load failure. App CSS is scoped to `[data-compare-image]`.
- **The adoption gate runs against y11n's packed release candidate before publication.** A failing published pin stops work for a new pin.

P2s folded in:
- the fallback notice: download links, status, outside the slot, and a reserved wrapper
- live-region write observation
- picker-toolbar axe coverage, the zero-to-positive fixture, and all six buttons at 320 px
- same-image-version and image/text negatives
- the Reduction dynamic emitter through the paging fixture
- a hash-enabled isolated server for similarity
- tighter scope and escaping oracles
- manifest and bundle-hook split
- screenshot `interactions`
- `npm ci`, and a clean checkout check for reviews

### Plan review, round 5 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 2 blocking

The trend is 9, 4, 3, 4, 2.

- **P1, a registration conflict exposed the images.** The app no longer keys anything off `:defined`. The loader confirms the constructor before setting `data-ready` and attaching the listener.
- **P1, in-place Flip had no replacement.** The user chose to add Flip to y11n 0.4.0 in every mode, with alignment kept (y11n settled decision 7). The E2E test checks that Flip keeps the alignment with no reload.

P2s folded in:
- the E2E install and Docker prerequisites
- the gate order (packed candidate, minimum integration, gate, publish, pin)
- the drag oracle allows `stale` then `ready`
- Worker discovery separate from the manifest
- an ancestor walk for Help detection, with the `dialog[open]` fallback
- a scoped accent selector
- one negative test plus the store comment
- AVIF/EXIF on rendered layers, on both axes
- deterministic similarity fixtures
- escaping on the fallback notice, and no title or URL on scope failures
- keyboard activation and the meaning of black in Difference
- docs on manual Toggle, Flip and animated frames
- review provenance

The loop is capped at 10 rounds (user, 2026-12-03).

### Plan review, round 6 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 5 blocking

The trend is 9, 4, 3, 4, 2, 5.

All 5 folded in:
- **A conflicting element could paint.** The template no longer renders the custom element. The loader verifies the registration, then mounts the element.
- **Help backdrop focus loss.** Reproduced by pi in Chromium. Help is detected independently of focus, and y11n 0.4.0 fixes the containment.
- **Flip in two-image Toggle.** Already fixed upstream (effective pair scope); it is tested against the packed candidate.
- **The Side-by-Side Flip oracle.** Pane-local geometry in Side-by-Side, absolute in overlays, and a ready banner after the offset first.
- **No explanation of black in Difference.** y11n 0.4.0 adds a built-in legend.

P2s folded in: the mount sequence; a rebuild before each gate and the entry import graph; the dedicated live region and settled parity; AVIF and ICO geometry assertions and the overlay anchor; accessible labels with Toggle and Blink; axe with Blink running; the initially empty status region; `--with-deps` and the CSS baseline; the grep exception; docs fixes; screenshot readiness; and round 10 ending iteration, not clearing blockers.

### Plan review, round 7 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 2 blocking

The trend is 9, 4, 3, 4, 2, 5, 2.

Both folded in:
- **The packed gate now includes Wipe, the Help fallback, Flip and the exact-value checks** before publication is authorized, and again on the registry pin.
- **The Blink test** requires the accessible name to match the pixels, and no tick announcements. Manual Toggle's announcement is tested separately.

P2/P3 folded in:
- inert `<template>` inputs, with no fetch before verification
- the `composedPath()[0]` origin check, with the numbered sequence authoritative
- exact 50 % and ready→unavailable checks
- unequal Flip fixtures, compared per mode
- ICO positive area
- `ignoreWithin` and the schema-editor test (the latter was previously claimed but missing from Work, and is now added)
- native `:modal` in Chromium, and the 320×180 pattern
- non-default Reduction filters, and following the backlink
- the Difference disclosure and its legend
- VoiceOver on a settled result
- precise greps
- the accent hover mapped

### Plan review, round 8 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 2 blocking

The trend is 9, 4, 3, 4, 2, 5, 2, 2.

Both folded in:
- **The Wipe Flip oracle** uses unclipped geometry, plus a separate sample per side.
- **The packed gate now includes the Blink accessible-name and no-tick-write checks, and the keyboard-reachable Difference legend.**

P2s folded in:
- Help backdrop: either outcome is accepted, and Escape is tested with focus outside
- `too-few-images` asserted with `revision` and `diffSummary`; HEIC/TIFF in Difference
- banner parity on the label and the metric portion only
- a `hasTouch` context and 320 px checks for the range and grip
- scoped picker locators
- entry points scoped to their emitter, and the r2 shorthand with a version
- the resize alignment port, and the whole image-mode test replaced
- precise fixture cleanup
- the scoped test opens Difference
- an exact grep path
- docs on Flip versus the page swap

### Plan review, round 9 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 3 blocking

The trend is 9, 4, 3, 4, 2, 5, 2, 2, 3.

All 3 folded in:
- **The morph removes the mounted component.** Paste/drop upload morphs `.main`; pi verified the removal in Chromium. The loader now has a DOM-tied mount and dispose lifecycle with one shared import, and a refresh test.
- **The default fit.** It is `fit="none"`, preserving today's relative sizing, and the first render is asserted before Fit is touched. Flagged to the user as open to review.
- **Publication could precede checks needing an upstream fix.** The release-sensitive Work 5 checks (format geometry, HEIC/TIFF `load-failed`, themed axe, VoiceOver) are now in the packed gate.

P2s folded in:
- a differing patch and bracketed writes for Blink
- different preview and final results for the drag oracle
- shadow-inclusive `ignoreWithin`, and clipping inside Help
- labels on the shadow panes
- page-level Blink and reduced-motion coverage
- the Reduction fragment resolving to the original heading
- download byte checks
- the component's actual control names in the docs
- the baseline SHA and a fresh checkout per round

### Plan review, round 10 (pi, openai/gpt-6.2-sol:high, 2026-12-03): 3 blocking (final round)

The trend over rounds 1–10 is 9, 4, 3, 4, 2, 5, 2, 2, 3, 3. The cap set by the user was reached, so iteration ends here.

All 3 were folded into the plan's text, but **no review round has checked these fixes**:
- **`fit="none"` cropped the larger image.** Pi reproduced it. The fix is `fit-reference="largest"`, tested with visible edge markers in both URL orders, while the Flip test sets `base` explicitly.
- **The morph left template captions stale.** Pi reproduced it. The inputs are now plain attributes that morph updates, and the figures are built by DOM setters.
- **The paste test's premise was wrong.** Upload targets a group or note. The test now uses `ownerId=<group>`, and adds no upload affordance.

P2/P3 folded in: a scoped slot selector, with a pending-import removal case; ported paint assertions; Toggle re-entry and nudge announcements; chip and pane name assertions kept apart; Help notice non-obstruction; registry provenance from a clean `npm ci`; and two corrected anchors.

**Disposition.** The plan goes to implementation with these round-10 fixes unreviewed. Each implementation batch gets its own pi loop against real code.

## Implementation (2026-12-03)

Branch `feat/image-compare-y11n`. The y11n release candidate is installed from its packed tarball, and `package.json`/`package-lock.json` stay uncommitted until the registry pin (see Release below).

**Done:** the placeholder template, the loader (verified registration, one listener bound before insertion, DOM-tied remount, single owner), the store and banner, `blockingModal` (shadow ancestor walk and the focus-independent Help check, with inline refusal styles), Paste Upload's modal check after its owner lookup, the Vite chunk check and manifest, CSS cleanup, deletion of the old module and its specs, the docs. Tests: loader and store unit tests; `e2e/tests/compare-image-y11n.spec.ts` (mount and labels, page swap, exact 50% Changed pixels with stale and too-few states, Blink leaving the banner alone, chunk failure fallback with downloads, conflicting registration, no y11n code on text, same-version and picker-only pages, Help refusing Search in both forms, hostile titles, Wipe keyboard, paste-morph remount with a renamed title, paste refused over Help, Compare Selected); `e2e/tests/auth/compare-image-scope.spec.ts`; `e2e/tests/accessibility/compare-image-y11n-a11y.spec.ts` (axe in six modes and with Blink); the rewritten version-compare, teardown and a11y tests.

**Not done from Work 5:** the hashing-on similar-resources and `[similar]` entry points, the bulk and title-bar entry points, the Reduction emitters, shorthand resolution, AVIF/EXIF/HEIC/TIFF geometry against the component, the viewport-resize alignment port, and the VoiceOver checks (manual). The full suite still covers the pages these links land on.

### Code review rounds (pi, openai/gpt-6.2-sol:high)

| Round | Commit | Blocking | Disposition |
|---|---|---|---|
| 1 | `8a1c1c68` | 3 (+4 P2, 2 P3) | Fixed in `e33dfc3f`: the fallback restored after a morph, Paste Upload refused over Help, current attributes at mount, a single owner, wrapped download links, dead CSS, Swap wording, a sharper fallback-Help test. The missing package entry is by design until the registry pin. |
| 2 | `e33dfc3f` | 1 (+4 P2, 2 P3) | Fixed in the next commit: lazy-mount-safe test helpers, the axe audit moved under `tests/accessibility/`, dead gate CSS, the docs' "both versions can be measured". **Accepted, not fixed (P2):** a plugin that renders a copy of the placeholder markup earlier on the page owns the banner (plugins already run with page privileges and can write the store directly); a paste refresh that morphs while Help is open leaves focus on the body; a refusal notice can reappear if fallback Help is reopened within 10 s with focus on the body. |
