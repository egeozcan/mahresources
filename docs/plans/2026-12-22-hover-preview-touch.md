# No hover preview after a tap

A tap on a phone could open the hover preview of a link. The preview also opens on focus, and a page that takes a row away puts the focus on the next one. The card then covered what the next tap was meant for. Found on the family-hub page, by ticking a to-do. The `mouseover` a browser sends after a tap can do the same.

## Success criterion

After a touch, neither `mouseover` nor `focusin` opens a preview. A mouse or pen that moves, and focus moved with the keyboard, open it as before, also on a device that has both.

## Decisions

- [x] **What was used last decides, not `(hover: none)`.** A laptop with a touch screen has both, and the media query names only its main one.
- [x] **`pointermove` brings the mouse back, `pointerover` does not.** The browser sends `pointerover` with type `mouse` for a page that moves under the pointer.

## Verification

- [x] `src/components/hoverCardTouch.test.ts`: tap, page moved, mouse again, keyboard again.
- [x] `e2e/tests/accessibility/20-a11y-hover-cards.spec.ts`: the focus case on an emulated phone, which fails without the change; the tests for mouse and keyboard are unchanged.
