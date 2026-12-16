# Category template replacements

A catalog of recordings can show “Artist · Track” on a card, a longer heading on
the recording page, a waveform in the grid and cover art in the sidebar. Each
choice stands alone. The real name, description and file remain unchanged.

## Success criteria

1. Replacement coverage — Group, note and resource templates can replace titles and descriptions separately on detail pages and cards. Resources also get separate detail preview and card thumbnail replacements. Each replaces the default without duplicating it.
2. Authoring — Use the existing editor, shortcodes and CSS to preview a real example, save it, reuse it and restore a revision.
3. Usability — Keyboard users can still open cards and previews, select items and edit names. Headings and links stay meaningful on desktop and mobile.
4. Compatibility — Existing templates keep their behavior, clearing an override restores the default, and mixed-category lists respect each item’s settings and access rules.

## Behavior and delivery

- [x] Establish baseline and add failing integration examples. For all three
  carrier types expose CustomDetailTitle, CustomDetailDescription, CustomCardTitle
  and CustomCardDescription. Resource categories also get CustomDetailPreview
  and CustomCardPreview. Each has a companion CSS field. Cover normal and wide
  note detail, standard list cards and the same cards embedded in detail panels.
  Leave table rows, relation sentences, raw metadata, lightbox contents, search,
  document titles, shares and picker results alone.
- [x] Follow the existing slot path through model migration, write DTOs, create,
  update, API field presence (omission retains, explicit empty clears), plugins,
  role-gated archive v1 optional fields, revision snapshots, CLI flags and help,
  generated docs and OpenAPI. No new endpoints or dependencies. Keep existing
  JSON projection rules and strip unused bodies on compact responses. Old
  snapshots restore missing fields as empty. Test partial writes, exact restore,
  bundle and archive round trips including lower-role import.
- [x] Use the current template editor clusters beside Header, Summary and Preview.
  Explain which built-in part is replaced, what remains clickable and how to reset.
  Keep sample preview, lint, completion, paired CSS, generation and draft review,
  copy and import/export in sync. Include a working metadata and name example.
  Do not opt new templates into public shares or send extra data to generation.
- [x] Render once with the existing scoped shortcode context, budgets, partials
  and entity binding. Preserve compact card data unless markup uses entity,
  and deduplicate carrier CSS. Unset or whitespace-only fields keep the native
  branch. Empty shortcode output must leave a usable title or preview. Keep
  CustomHeader, Summary, Panel Summary and the existing additive CustomPreview
  independent. Honor hidden sections, card visibility, show-descriptions and
  relation suppression. A replacement may supply content when the raw description
  is blank. On notes keep the block editor and avoid printing the mirrored raw
  description when a text block exists. Keep raw editing on the entity edit page.
- [x] Retain the host heading levels, prefix, links, actions, checkbox and
  lightbox triggers, including preview URLs and gallery attributes. Titles take
  inline content with readable text, previews take noninteractive markup. Explain
  this contract and reject nested links or controls in linked output by falling
  back to native content. Preserve a meaningful accessible preview name. Keep the
  keyboard rename pencil attached to the real name, separate from the rendered
  title. On successful rename refresh the custom heading from server-rendered
  data without losing unsaved page work. Cancel or rejection preserves the template.
  No effect on other inline editors.

## Fallback rules

- An empty or whitespace-only source restores the default. A configured
  description can deliberately render nothing. It takes the description
  position even on a note with text blocks, leaving those blocks intact.
- Titles require server-readable text, including read-only inline meta values or a
  nonempty default. Use [meta inline="true"] for labels. Allow decorative
  inline markup beside that text. A preview may instead consist of an image
  or artwork. Use the same rendered-output check on live pages and in the
  preview endpoint, adding a warning to preview diagnostics when a native
  fallback would appear. Test blank, comments-only, missing values, read-only
  and editable meta, nested links, buttons and keyboard targets. The check is
  for valid host markup. Template authors remain trusted.
- In both titles and both previews accept static elements only. Allow inline
  formatting and artwork, plus layout elements for previews. Reject custom
  elements (including read-only meta widgets, which can create links and
  buttons), editable controls, tabindex, contenteditable, dynamic Alpine
  directives, event attributes and shortcode error markers. Inline meta uses
  the existing escape, default and hide-empty behavior. Descriptions keep the
  full widget and Alpine support. In Playwright wait for initialization, check
  a pills widget falls back and the outer link remains the sole keyboard target.
- Keep the raw name in the rename control. Fetch the current page after the
  save and update only the title content. If that read fails or the new title
  falls back, show the saved name as text. Never POST template output. Test
  failed refresh, successful refresh and cancellation with keyboard focus.
- CSS remains page-global even when the matching markup is cleared. Explain
  this in the editor and docs. Test it on a mixed list with a scoped class.
  Label the old Preview as additive and explain that Detail Preview replaces
  only the gated image inside the lightbox link.

## Verification

- [x] Exercise each slot with distinct markers in rendered HTTP responses,
  including missing metadata, conditional empty output, disabled sections, a
  legacy additive preview, a text-block note and mixed carriers. Assert absent
  default elements in their own regions. Include a resource without a raw
  description, two configured categories and an uncategorized item. Check
  scoped reads and absence of new markup and companion styles on an opted-in
  public note share. Exercise resource-to-group bundle filtering, keeping common
  fields and dropping both resource-specific preview pairs.
- [x] In Playwright on ephemeral instances, use a real sample, preview paired
  styling, save, reopen, reuse, clear and restore. Verify the resulting page
  and list. With keyboard only open the card and both previews, toggle selection,
  cancel and commit rename. Check accessible names, headings, focus, wrapping
  and overflow at desktop and 390px. Run accessibility checks on the fixture.
- [x] Run tagged Go, JS unit, build, CLI docs, ephemeral browser and CLI suites
  and Postgres checks. Record failures and environment limits. Review the full
  diff from 7b281cfcf49c8ecde00e8bbda8bd83aacb1c93e1.

## Review

The editor and revision previews keep the draft visible and warn about
fallback. On live pages an empty or unsuitable title or preview uses the
built-in content. The new slots do not change document titles or share
templates. Saving a rename issues one extra HTML read for a customized heading.

The scoped HTTP, keyboard, mobile, accessibility, revision, archive, CLI and
bundle checks cover the agreed flows. The focused PostgreSQL browser run
passed 54 tests. The baseline browser run stopped when the binary changed,
and a running baseline PostgreSQL test read a newer template. Both suites
were restarted against the implementation. The PR records the final suite
and independent review results.
