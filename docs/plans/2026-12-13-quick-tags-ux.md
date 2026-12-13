# Quick Tags in the lightbox

Starting point is origin/master at `3bae22df123fee1f086bedce8936e095d7da668d`.
The four goals apply to the lightbox's Edit Tags panel, including RECENT.
Keep the existing settings format, endpoints, selector, batch writer and shortcuts.

## Success criteria and decisions

1. **Faster tagging.** Apply a collection in one click on its own **Add all**
   button, with no drawer and one optimistic batch for just the missing tags.
   Keep the tile face for opening or closing the individual choices. Show
   progress on partial collections and a check plus **Added** at completion.
   Keep the same button focused and aria-disabled at completion. A second
   click can never remove tags. Removing all stays explicit in the drawer.
   Preserve single-tag toggles, numeric and letter keys, Repeat, Undo and Flow.
2. **More interactions.** Save a RECENT tag directly to the last QUICK tab
   visited (initially Z). Preview the destination key and first empty digit on
   the button and name the panel and tag for hover and assistive tech. Explain
   the destination above the grid. A full panel says so and invites a tab change.
   No swapping, overwriting, or image mutation. Use addTagToSlot so the tag
   leaves RECENT and persists. Switch to the destination and mark and focus
   the filled slot. Add previous/next buttons to Edit Tags for stepping through
   the gallery without crossing the picture, with the current position and
   the existing pagination and end conditions.
3. **Easier with a mouse.** Keep the nav controls in the sticky header.
   Use native buttons with distinct hover, press and visible focus treatments,
   action names, keyboard activation and no new modifier or hover requirement.
   Make edit and clear permanently visible targets at least 28px square, with
   a separate band for the new actions at least 28px tall. Keep the centre
   click and drag paths clear, including the 320px panel beside Info. Maintain
   equal tile heights and border widths across states, legible truncated long
   names with full titles, a non-colour selected cue, and no horizontal spill.
   Keep the established dark stone, amber and green palette.
4. **No scroll jank.** A stationary pointer over a slot or open drawer choice
   must still hit it after adding/removing, undoing, a failed write, a slow
   details or suggestions refresh, or paging between images with very different
   tag counts (closed grid). Keep the search, applied pills and suggestions
   together above the grid in a bounded area of constant height across loading,
   retry and empty states. Give overflow a named, keyboard-accessible native
   scroll area and a visible count, with normal wheel chaining to the panel.
   This trades some empty space for stable targets. Keep errors readable and
   dismissible within that budget. Contain overscroll at the panel, reserve
   scrollbar space, and keep the panel name row height on RECENT. Reserve
   checkmark space in the drawer so its labels do not rewrap on a toggle.
   No animation fighting a wheel or focus. Opening a drawer makes at most
   one minimum, panel-only scroll once laid out. Respect the sticky header,
   keep the opening row visible if the drawer is tall, and show the focused
   search in a tall slot editor. Focus without browser auto-scroll first.
   Explicitly opening/closing a drawer changes layout, and collapsing can
   clamp scroll to the new end. Preserve focus and never scroll the page.

## Implementation and checks

- [x] Reproduce moving targets against the base. Write Playwright tests with
  seeded slots, two images, delayed responses and real pointer clicks. Compare
  panel and page offsets and viewport coordinates (within 1 CSS pixel), sample
  intermediate frames, and click again at unchanged coordinates. Exercise
  actual wheel input after reveal, short and normal screens, and narrow widths.
- [x] Implement in the lightbox template and quickTagPanel store. Use the
  existing explicit add intent and captured slot tags. Guard pending operations
  by image, session, tab and slot so independent presses still work. Abandon
  deferred decisions on navigation or close. A late successful add may only
  advance Flow once, from the image and session that initiated it, while the
  panel remains open. Failures use the existing rollback, retry and error UI.
  Keep RECENT's destination transient, guard settings hydration and check the
  actual free position again when saving. Preserve drag/swap and focus return.
- [x] Verify request count and IDs, optimistic and persisted state, no-op on
  completion, failed POST and retry, Undo of just the delta, Flow, manual
  navigation during a write, and promotion including reload and full panels.
  Exercise keyboard parity and axe, inspect the rendered panel, and run the
  existing drawer, shortcut, drag, focus, selector and stale data regressions.
- [x] Build and run Vitest, CSS checks, tagged Go tests, browser and CLI tests
  on ephemeral servers and Postgres checks. Record results here.

## Follow-up on the Add tag dropdown

- [x] Reproduce the recording by clicking back into a slot search that has
  already shown suggestions. Track visibility through mouse release and
  refresh, including a press held until the search has finished.
- [x] Cover both lightbox tag searches with real mouse input. One click must
  open the list once and leave it usable. Leaving the field must dismiss it.
- [x] Use the shared selector's manual popover mode. Verify the original
  click sequence, mouse selection, focus, Escape and the running demo.
- [x] Follow the same click through picking a slot tag. With more results
  available the list must remain open and omit the picked tag after refresh.
  Remove the slot writer's separate dismissal of all panel popovers.
- [x] Keep the sticky controls usable on a short screen. Scrolling the
  suggestions must leave search alone. When the search itself scrolls fully
  out of its panel or behind the sticky header, dismiss its suggestions
  without scrolling back or closing the slot editor.

## Review

The independent plan evaluation scored each goal 9/10. On the base, clicking
the same point after delayed suggestions arrived missed the intended slot.
The regression now checks the hit target across paints and repeats the click
without moving the mouse. The drawer test samples three consecutive frames
and checks that a real wheel scroll still wins after the old animation window.

Delaying responses also exposed two cases where the action needed to follow
what the user saw. A single slot showing Add must never remove a tag when
details arrive. Returning to an image during a save must show the saved tags
without jumping ahead in Flow. Both are covered by browser tests.

The tag overview reserves ten rem even when empty. Long lists scroll inside
it. The full panel passed axe checks at 320px and 400px, including RECENT,
an open drawer and a short-screen slot editor. The existing Browse Tags
accessible name is preserved independently of the changing count.

The build, CSS scan, 2,877 unit tests and tagged Go suite passed. The full
SQLite browser and CLI run exposed the Browse Tags regression. Its failed
test passed after the fix. All 632 selected SQLite cases, including all six
that retried in the full run, passed with retries disabled. The Postgres run
passed 618 browser and CLI cases. A standalone TypeScript check reported
the same two existing errors in the server fixture and QueryPage for the
new spec and an unchanged selector spec.

Three more regression tests failed before the fixes and passed afterwards.
After a failed settings load, RECENT keeps the tag and explains that saving
needs a reload. Closing Edit Tags cancels a Repeat waiting for details and a
Flow step waiting for another page. The fetched page remains available to
the viewer for a manual step.

Two further failures covered pagination. Keyboard focus now stays on the
navigation button while a page loads and at the end of the gallery. Flow
preserves a page-load error for screen readers. A double-click on RECENT
Save used to apply the second click to a different tag under the pointer.
The grid now consumes the rest of that click sequence. All 24 focused
browser checks passed, including pointer hit tests across paints and
overlapping saves on the same digit in two tabs.

An additional delayed-refresh test reproduced Undo removing a tag added
elsewhere. A cached image still paints instantly, but slot actions wait for
the current refresh before choosing which tags to write. A failed refresh
leaves the cached copy visible and the next press retries the read. Both
the delayed and failed refresh cases passed against an ephemeral server.

Two more Undo tests caught a refresh discarded by a concurrent selector
write and a retry during rollback. The panel now waits for an accepted read
in both cases and offers Retry even when cached tags remain visible. All 27
focused checks passed. As with other tag edits, the existing API provides
no atomic comparison against edits made after that read.

Pending writes to the same tags also have to settle before calculating a
batch. Failed additions and failed removals both reproduced incorrect
results with the optimistic state. The slot now waits for those tags only.
All 29 focused checks passed, including Undo and Flow after those failures.

Two independent full reviews of the same committed diff must clear P0 and P1
before opening the PR.

The dropdown regression tests caught an open, close and second open in both
fields. The browser dismissed the list on pointer release while the input
still had focus. If the search had already finished, the list stayed closed.
With the selector controlling dismissal, both tests passed three times each
and the original three-click replay showed no missing frames. The seeded
server picked up both template changes without a restart.

Clicking a result also closed and reopened the slot list. Removing the
writer's blanket dismissal let the selector keep showing the remaining
choices. The extended click test passed in Chromium, Firefox and WebKit.
Both wheel tests reproduced a detached list covering the sticky controls
and passed in Chromium after the panel began blurring fully hidden searches.
