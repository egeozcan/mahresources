import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

import { BLOCK_SHORTCUTS, barHint, barHintLead, touchHint, headingHint, todoHint, platformMod, keyLabel } from './blockShortcuts.js';

// The Shortcuts list and the menu's aria-keyshortcuts values are Pongo2 markup, so
// the data module and the template are compared as text.
const tpl = readFileSync(resolve(__dirname, '../../templates/partials/blockEditor.tpl'), 'utf8');
const list = tpl.slice(tpl.indexOf('id="note-shortcuts"'), tpl.indexOf('</ul>', tpl.indexOf('id="note-shortcuts"')));

describe('BLOCK_SHORTCUTS against the Shortcuts list', () => {
  const items = [...list.matchAll(/<li data-shortcut="([^"]+)" class="note-shortcut-row">(.*?)<\/li>/g)].map((m) => ({ id: m[1], html: m[2] }));

  test('every list item is an entry, in the same order, and no entry is missing', () => {
    expect(items.map((i) => i.id)).toEqual(BLOCK_SHORTCUTS.map((s) => s.id));
    expect(new Set(BLOCK_SHORTCUTS.map((s) => s.id)).size).toBe(BLOCK_SHORTCUTS.length);
    expect((list.match(/<li\b/g) || []).length).toBe(BLOCK_SHORTCUTS.length);
  });

  test('each item shows exactly the key names of its entry', () => {
    for (const item of items) {
      const keys = [...item.html.matchAll(/<kbd class="note-kbd" x-text="keyLabel\('([^']+)'\)">([^<]+)<\/kbd>/g)].map((m) => m[1]);
      // The text before Alpine runs is the name the label starts from.
      for (const m of item.html.matchAll(/<kbd class="note-kbd" x-text="keyLabel\('([^']+)'\)">([^<]+)<\/kbd>/g)) expect(m[2], item.id).toBe(m[1]);
      expect(keys, item.id).toEqual(BLOCK_SHORTCUTS.find((s) => s.id === item.id)!.keys);
    }
  });
});

describe('BLOCK_SHORTCUTS against aria-keyshortcuts', () => {
  test('the values the template carries are the data module\'s, and each of its values is used', () => {
    const used = [...tpl.matchAll(/(?<![:\w])aria-keyshortcuts="([^"]+)"/g)].map((m) => m[1]);
    const declared = BLOCK_SHORTCUTS.flatMap((s) => s.aria);
    expect(new Set(used)).toEqual(new Set(declared));
  });
});

describe('the one-line hints', () => {
  test('the bar hint names the platform key and says what Enter does', () => {
    expect(barHint('\u2318')).toBe('Hover between blocks to insert \u00b7 \u2318 Enter adds a block');
    expect(barHint('Ctrl')).toContain('Ctrl Enter adds a block');
    expect(barHintLead()).toMatch(/^Click a table or other widget to edit it/);
    expect(touchHint()).not.toMatch(/hover|Enter/i);
  });

  test('the platform key is the Command symbol on Apple platforms and Ctrl elsewhere', () => {
    expect(platformMod('MacIntel')).toBe('\u2318');
    expect(platformMod('iPhone')).toBe('\u2318');
    expect(platformMod('Win32')).toBe('Ctrl');
    expect(platformMod('Linux x86_64')).toBe('Ctrl');
  });

  test('keyLabel names the platform key for Mod and leaves other keys alone', () => {
    expect(keyLabel('Mod+Enter', '\u2318')).toBe('\u2318+Enter');
    expect(keyLabel('Mod+Shift+Enter', 'Ctrl')).toBe('Ctrl+Shift+Enter');
    expect(keyLabel('Alt+F10', 'Ctrl')).toBe('Alt+F10');
  });

  test('the field hints say what Enter and the insert chord do, and carry no em dash', () => {
    expect(headingHint('Control')).toMatch(/^Enter adds a text block below\..*Control Enter.*Alt\+Up or Alt\+Down moves the block\.$/);
    expect(todoHint('Command')).toMatch(/^Enter adds an item.*Backspace.*Command Enter.*Alt\+Up or Alt\+Down moves the block\.$/);
    for (const text of [barHint('Ctrl'), barHintLead(), touchHint(), headingHint('Control'), todoHint('Control')]) expect(text).not.toContain('\u2014');
  });
});
