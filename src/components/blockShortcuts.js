// src/components/blockShortcuts.js
// The block editor's keyboard chords as data (docs/plans/2026-12-17-note-editing-ux.md,
// section 2, "Keyboard chords inside a block"). One place says which keys act on a
// note's blocks, so the Shortcuts list in templates/partials/blockEditor.tpl, the
// `aria-keyshortcuts` values on the block menu and the sr-only field hints cannot
// drift apart: blockShortcuts.test.ts reads the template and compares.
//
// `keys` are the key names the list shows in bold, in the order the list shows them.
// `aria` are the `aria-keyshortcuts` values the menu items carry (both modifier
// spellings, where Mod is Ctrl or Command). A chord with no menu item has none.
export const BLOCK_SHORTCUTS = [
  { id: 'handle', keys: ['Shift+Tab', 'Enter'], aria: [] },
  { id: 'menu', keys: ['Shift+F10', 'ContextMenu'], aria: [] },
  { id: 'insert', keys: ['Mod+Enter', 'Mod+Shift+Enter', 'Enter'], aria: ['Control+Enter Meta+Enter', 'Control+Shift+Enter Meta+Shift+Enter'] },
  { id: 'enter', keys: ['Enter'], aria: [] },
  { id: 'backspace', keys: ['Backspace'], aria: [] },
  { id: 'slash', keys: ['/', 'Escape'], aria: [] },
  { id: 'move', keys: ['Alt+Up', 'Alt+Down'], aria: ['Alt+ArrowUp', 'Alt+ArrowDown'] },
  { id: 'toolbar', keys: ['Alt+F10', 'Escape'], aria: ['Alt+F10'] },
  { id: 'escape', keys: ['Escape'], aria: [] },
];

/** The modifier key's name for visible text: the Command symbol on Apple platforms, Ctrl elsewhere. */
export function platformMod(platform) {
  return /Mac|iPhone|iPad/.test(platform || '') ? '\u2318' : 'Ctrl';
}

/** The modifier key's spoken name, for text a screen reader reads. */
export function platformModName(platform) {
  return /Mac|iPhone|iPad/.test(platform || '') ? 'Command' : 'Control';
}

/** The sticky bar's one-line hint, shown from md up. Short enough to fit a 1280px bar beside the Shortcuts and Done buttons. */
export function barHint(mod) {
  return `Hover between blocks to insert \u00b7 ${mod} Enter adds a block`;
}

/** What precedes the bar hint where the bar has room (2xl and up). */
export function barHintLead() {
  return 'Click a table or other widget to edit it \u00b7 ';
}

/** The hint worded for a touch screen, where nothing hovers and there is no chord: shown under the end button wherever the bar hint is not (below md, and on touch). */
export function touchHint() {
  return 'Tap a table or other widget to edit it \u00b7 Tap Add Block to insert';
}

// What a screen reader hears when focus lands in a heading or to-do field (aria-describedby).
export function headingHint(mod) {
  return `Enter adds a text block below. ${mod} Enter inserts a block of any type. Alt+Up or Alt+Down moves the block.`;
}

export function todoHint(mod) {
  return `Enter adds an item; on an empty last item it leaves the list. Backspace on an empty item removes it. ${mod} Enter inserts a block of any type. Alt+Up or Alt+Down moves the block.`;
}

/** The shortcut drawn beside a block menu item, for the chords BLOCK_SHORTCUTS lists. `mod` is platformMod(). */
export function menuShortcut(kind, mod) {
  switch (kind) {
    case 'move-up': return 'Alt+\u2191';
    case 'move-down': return 'Alt+\u2193';
    case 'insert-above': return `${mod}+Shift+Enter`;
    case 'insert-below': return `${mod}+Enter`;
    case 'toolbar': return 'Alt+F10';
    default: return '';
  }
}

/** A key name from BLOCK_SHORTCUTS as the list draws it: Mod is the platform's key (the Command symbol or Ctrl), as in the bar hint and the block menu. */
export function keyLabel(name, mod) {
  return name.replace(/^Mod\+/, `${mod}+`);
}
