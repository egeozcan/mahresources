# Note editing UX: compact text editor gate results

Date: 2026-12-17. Branch `feat/note-editing-ux`. Companion to `2026-12-17-note-editing-ux.md`
(section 1 "Text", the milestone 1 go/no-go gate for the compact CodeMirror spacing), measured on
the real component in milestone 2b.

**Result: go.** Every fixture is within its ceiling with the `cm-md-*` spacing decorations, so the
specified fallback (drop `cm-md-blank` and `cm-md-li`) was not needed.

## How it was measured

- Specs: `e2e/tests/blocks/note-editing-text-compact.spec.ts` (Chromium, the `default` project) and
  `e2e/tests/blocks/note-editing-text-engines.spec.ts` (Firefox and WebKit, `PW_ENGINES=1`,
  `--project=engines`). The fixtures are in `e2e/helpers/note-text-fixtures.ts`.
- Each fixture is a note with a heading, one text block holding the fixture, a divider and a closing
  text block. Every block's top is read in view mode, then after "Edit Blocks" with the pointer away
  and the editors settled, in the same page, so a fallback font shifts both sides equally.
- Viewport 1280px wide, so the text column is 758px.
- "Natural" is the compact editor's content height minus the rendering's height, before the kept view
  height (`min-height`) is applied. Line offsets compare the first character of each paragraph, list
  item and heading with the same character in the source line.

## Chromium

| Fixture | Block tops moved (px) | Natural editor minus rendering | Source line offsets | First character x | Stage on entry |
| --- | --- | --- | --- | --- | --- |
| B (paragraphs, a list) | 0, 0, 0, 0 | 0 | all 0 | 0 | editor |
| D (long URL) | 0, 0, 0, 0 | 0 | 0 | 0 | editor |
| F (bold and code marks) | 0, 0, 0, 0 | 0 | 0 | 0 | editor |
| G (`## Section`, a paragraph) | 0, 0, 0, 0 | 0 | all 0 | 0 | editor |
| G2 (two sections, lists) | 0, 0, 0, 0 | -8 (absorbed by the kept height) | all 13 lines 0 | 0 | editor |
| T (ten one-line blocks) | tenth block: 0 | 0 | | 0 for all ten | editor |
| E (blockquote, fence) | 0, 0, 0, 0 | held | | | held |
| L (long links) | 0, 0, 0, 0 | held | | | held |
| nested list | 0, 0, 0, 0 | | | marker offset only (the rendering draws the bullet outside the text) | editor |
| task list | 0, 0, 0, 0 | | | marker offset only | editor |
| image | 0, 0, 0, 0 | | | 0 | editor |
| markdown table | 0, 0, 0, 0 | | | 0 | editor |
| two long link URLs | 0, 0, 0, 0 | held | | | held |
| `[mrql]` result | 0, 0, 0, 0 | | | | editor (caption shows) |
| 400-line list | 0, 0, 0, 0 | | | | editor |

Activation of the held fixtures (the user clicks the rendering), page scrolled so it can hold the
clicked line:

| Fixture | Block grew (px) | Plan value | Clicked line moved (px) |
| --- | --- | --- | --- |
| E, click in the word "driftwood" of the fence | 14.4 | at most 16 (prototype 14.4) | 0.4 |
| L, click in the second paragraph | 84 | prototype +56 at 758px | 0 |

**Deviation, Fixture L.** The prototype measured +56px at 758px; the real component grows by 84px,
one more wrapped line (28px) in the first paragraph, which carries three long link URLs. Both numbers
are at the same width (the text column is 758px at a 1280px viewport). The cause is the font, not the
editor: the first paragraph's source wrapped in a plain `white-space: pre-wrap` div, 758px wide, outside
CodeMirror, is 5 lines (140px) in IBM Plex Sans, the app's font, and 4 lines (112px) in Arial, Helvetica
or Times New Roman. The prototype page loaded none of the app's styles or fonts, so its source wrapped
in a narrower fallback face (its rendered height, 132px, is the same either way because the rendering
shows only the link text). The real editor therefore matches the real source text exactly. The fixture
is held on entry, so the entry ceiling (4px) is unaffected, and the activation test pins the measured
value plus 2px (86) instead of 56 plus 2. Concealment (which would remove the URLs from the source view)
is a listed follow-up.

## Other engines (Firefox 1497+, WebKit)

Every block's top moves 0px on entry in both engines for B, D, F, G, G2 (editor swapped in) and for
E and L (held). The only non-zero reading is WebKit G: 0.02px. The first character x is 0 for the
swapped-in editors in both.

## Other numbers

- 100 text blocks, Chromium: edit mode entered, last handle in the DOM, in 182 to 195ms (ceiling 3s).
  Only the editors near the reader are created (fewer than 30 of 100); the rest keep their rendering
  as a `tabindex=0 role=group` named "Text block N", with inert descendants.
- The held fixtures keep their rendering with a parked editor (`position: fixed`, `visibility:
  hidden`, inert, `aria-hidden`) that is the same width as the rendering.

## What was built differently from the plan

- `ensureMounted(id)` returns a promise instead of mounting synchronously: creating an editor goes
  through Alpine's `x-if`, so it exists after a tick. Every path that acts on a block awaits it
  (arrow keys crossing in, Tab, a click, the block menu's "Edit block"); until CodeMirror is ready
  the plain textarea stands in, so nothing typed is lost.
- The text block's own toolbar row is gone from the flow. Its buttons (the same partial and
  actions) float in the 1.5rem gap above the block while the block is active, until the block
  toolbar of milestone 2c replaces them; the card renders them outside `.block-body`, which
  scrolls and would clip them.
- Arrow keys cross a block edge in CodeMirror when `moveVertically` returns the same position or
  only slides the caret along the same visual line, so the first press on the last (first) line
  crosses, as it does for heading and to-do fields.

## Milestone 3a: action counts for inserting a heading

Convention: clicks plus key presses (typed characters count one each); pointer moves are listed
separately and not counted. Measured with a throwaway spec on the base commit 3926aa165 and
against this branch.

Base commit (old "Add Block" button at the end of the list, then move-up clicks):

- 2-block note, heading wanted at position 2: 3 actions (open Add Block, pick Heading, move up
  once), plus 1 pointer move.
- 5-block note, heading wanted at position 2: 6 actions (open, pick, move up 4 times), plus 4
  pointer moves.

This branch:

- Mouse: click the gap, type "h", Enter = 3 actions, any position, plus 1 pointer move.
- Keyboard: Mod+Enter, "h", Enter = 3 actions from a focused block (a cold start adds the key
  press that enters edit mode).
- Touch: tap the block, tap the pill, "h", Enter = 4.
