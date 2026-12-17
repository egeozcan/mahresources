// @vitest-environment happy-dom

import { describe, expect, test, vi } from 'vitest';

import { blockTodos } from './blockTodos.js';
import { blockHeading } from './blockHeading.js';

function todos(items: Array<{ id: string; label: string }>, checked: string[] = []) {
  const saves: any[] = [];
  const states: any[] = [];
  const keyOps = { addTextBelow: vi.fn(), deleteEmpty: vi.fn(() => true) };
  const c: any = blockTodos(
    { id: 5, content: { items }, state: { checked } },
    (id: number, content: any) => { saves.push(content); return Promise.resolve(true); },
    (id: number, state: any) => { states.push(state); return Promise.resolve(true); },
    () => true,
    vi.fn(),
    null,
    keyOps,
  );
  c._focusItem = vi.fn();
  return { c, saves, states, keyOps };
}

function field(value: string, start = value.length, end = start) {
  const el: any = document.createElement('textarea');
  el.value = value;
  el.setSelectionRange(start, end);
  const card = document.createElement('div');
  card.className = 'block-card';
  card.appendChild(el);
  return el;
}

function key(el: any, k: string, extra: Record<string, unknown> = {}) {
  const event: any = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...extra });
  Object.defineProperty(event, 'target', { value: el });
  return event;
}

describe('to-do keys', () => {
  test('Enter splits the item at the caret; the new item starts unchecked', async () => {
    const { c, saves } = todos([{ id: 'a', label: 'buy milk' }], ['a']);
    const el = field('buy milk', 3);
    const event = key(el, 'Enter');
    c.onKeydown(event, 0);
    expect(event.defaultPrevented).toBe(true);
    await Promise.resolve();
    expect(c.items.map((i: any) => i.label)).toEqual(['buy', ' milk']);
    expect(c.isChecked('a')).toBe(true);
    expect(c.isChecked(c.items[1].id)).toBe(false);
    expect(c._focusItem).toHaveBeenCalledWith(el.closest('.block-card'), 1, 0);
    expect(saves.at(-1).items.map((i: any) => i.label)).toEqual(['buy', ' milk']);
  });

  test('Enter at the end adds an empty item; held or with a modifier it does nothing', () => {
    const { c } = todos([{ id: 'a', label: 'x' }]);
    c.onKeydown(key(field('x'), 'Enter'), 0);
    expect(c.items.map((i: any) => i.label)).toEqual(['x', '']);
    const held = todos([{ id: 'a', label: 'x' }]);
    const event = key(field('x'), 'Enter', { repeat: true });
    held.c.onKeydown(event, 0);
    expect(event.defaultPrevented).toBe(true);
    expect(held.c.items).toHaveLength(1);
    const mod = todos([{ id: 'a', label: 'x' }]);
    mod.c.onKeydown(key(field('x'), 'Enter', { ctrlKey: true }), 0);
    expect(mod.c.items).toHaveLength(1);
  });

  test('Enter during an IME composition adds no item', () => {
    const { c } = todos([{ id: 'a', label: 'x' }]);
    const event = key(field('x'), 'Enter', { isComposing: true });
    c.onKeydown(event, 0);
    expect(c.items).toHaveLength(1);
    expect(event.defaultPrevented).toBe(false);
  });

  test('Enter on an empty last item removes it and adds a text block below', async () => {
    const { c, saves, keyOps } = todos([{ id: 'a', label: 'one' }, { id: 'b', label: '  ' }]);
    c.onKeydown(key(field('  '), 'Enter'), 1);
    await new Promise((r) => setTimeout(r, 0));
    expect(c.items.map((i: any) => i.id)).toEqual(['a']);
    expect(saves.at(-1).items).toHaveLength(1);
    expect(keyOps.addTextBelow).toHaveBeenCalledTimes(1);
  });

  test('Enter on an empty last item holds the typed keys before its save, and releases them if the save throws', async () => {
    const { c, keyOps } = todos([{ id: 'a', label: 'one' }, { id: 'b', label: '' }]);
    const order: string[] = [];
    (keyOps as any).holdKeys = vi.fn(() => order.push('hold'));
    (keyOps as any).releaseKeys = vi.fn(() => order.push('release'));
    keyOps.addTextBelow.mockImplementation(() => order.push('add'));
    c.onKeydown(key(field(''), 'Enter'), 1);
    await new Promise((r) => setTimeout(r, 0));
    expect(order).toEqual(['hold', 'add']);

    const failing = todos([{ id: 'a', label: 'one' }, { id: 'b', label: '' }]);
    const ops: any = failing.keyOps;
    ops.holdKeys = vi.fn();
    ops.releaseKeys = vi.fn();
    failing.c.saveContentFn = () => Promise.reject(new Error('down'));
    await expect(failing.c.enter(field(''), 1)).rejects.toThrow('down');
    expect(ops.releaseKeys).toHaveBeenCalledTimes(1);
    expect(ops.addTextBelow).not.toHaveBeenCalled();
  });

  test('Enter in the empty-list row does nothing', () => {
    const { c, keyOps } = todos([]);
    c.onKeydown(key(field(''), 'Enter'), -1);
    expect(c.items).toHaveLength(0);
    expect(keyOps.addTextBelow).not.toHaveBeenCalled();
  });

  test('Backspace in an empty item removes it; in the first item of a longer list it does nothing', async () => {
    const { c } = todos([{ id: 'a', label: 'one' }, { id: 'b', label: '' }]);
    const el = field('');
    const event = key(el, 'Backspace');
    c.onKeydown(event, 1);
    expect(event.defaultPrevented).toBe(true);
    await Promise.resolve();
    expect(c.items.map((i: any) => i.id)).toEqual(['a']);

    const first = todos([{ id: 'a', label: '' }, { id: 'b', label: 'two' }]);
    const e2 = key(field(''), 'Backspace');
    first.c.onKeydown(e2, 0);
    expect(e2.defaultPrevented).toBe(false);
    expect(first.c.items).toHaveLength(2);
  });

  test('Backspace in a non-empty item, held, or with a modifier leaves the list alone', () => {
    const { c, keyOps } = todos([{ id: 'a', label: 'one' }, { id: 'b', label: '' }]);
    c.onKeydown(key(field('x'), 'Backspace'), 1);
    c.onKeydown(key(field(''), 'Backspace', { repeat: true }), 1);
    c.onKeydown(key(field(''), 'Backspace', { altKey: true }), 1);
    expect(c.items).toHaveLength(2);
    expect(keyOps.deleteEmpty).not.toHaveBeenCalled();
  });

  test('Backspace in the only (empty) item or the empty-list row deletes the block, once', () => {
    const { c, keyOps } = todos([{ id: 'a', label: '' }]);
    c.onKeydown(key(field(''), 'Backspace'), 0);
    expect(keyOps.deleteEmpty).toHaveBeenCalledTimes(1);
    const row = todos([]);
    row.c.onKeydown(key(field(''), 'Backspace'), -1);
    expect(row.keyOps.deleteEmpty).toHaveBeenCalledTimes(1);
    row.c.onKeydown(key(field(''), 'Backspace', { repeat: true }), -1);
    expect(row.keyOps.deleteEmpty).toHaveBeenCalledTimes(1);
  });

  test('typing into the empty-list row makes the typed text the first item', () => {
    const { c } = todos([]);
    const el = field('m');
    c.startList({ target: el });
    expect(c.items.map((i: any) => i.label)).toEqual(['m']);
    expect(c._focusItem).toHaveBeenCalledWith(el.closest('.block-card'), 0, 1);
  });

  test('typing into the empty-list row during an IME composition makes no item until it ends', () => {
    const { c } = todos([]);
    const el = field('に');
    c.startList({ target: el, isComposing: true });
    expect(c.items).toHaveLength(0);
    expect(c._focusItem).not.toHaveBeenCalled();
    // The composition ends: the committed text becomes the first item, once.
    c.startList({ target: el, type: 'compositionend', isComposing: false });
    expect(c.items.map((i: any) => i.label)).toEqual(['に']);
    expect(c._focusItem).toHaveBeenCalledTimes(1);
    // A late non-composing input finds the list started and does nothing.
    c.startList({ target: el, isComposing: false });
    expect(c.items).toHaveLength(1);
    expect(c._focusItem).toHaveBeenCalledTimes(1);
  });
});

function paste(el: any, text: string) {
  const event: any = new Event('paste', { bubbles: true, cancelable: true });
  event.clipboardData = { getData: () => text };
  Object.defineProperty(event, 'target', { value: el });
  return event;
}

describe('pasting lines into a to-do', () => {
  test('the first line goes in at the caret, each further non-blank line is a new item in order', () => {
    const { c } = todos([{ id: 'a', label: 'buy ' }, { id: 'z', label: 'last' }]);
    const el = field('buy ', 4);
    const event = paste(el, 'milk\n\n eggs \r\nbread\n');
    c.onPaste(event, 0);
    expect(event.defaultPrevented).toBe(true);
    expect(c.items.map((i: any) => i.label)).toEqual(['buy milk', 'eggs', 'bread', 'last']);
  });

  test('text after the caret stays at the end of the last pasted line', () => {
    const { c } = todos([{ id: 'a', label: 'AB' }]);
    c.onPaste(paste(field('AB', 1), 'x\ny'), 0);
    expect(c.items.map((i: any) => i.label)).toEqual(['Ax', 'yB']);
    expect(c._focusItem).toHaveBeenCalledWith(expect.anything(), 1, 1);
  });

  test('a single-line paste is left to the browser, and a trailing newline adds no item', () => {
    const { c } = todos([{ id: 'a', label: 'x' }]);
    const plain = paste(field('x'), 'just one line');
    c.onPaste(plain, 0);
    expect(plain.defaultPrevented).toBe(false);
    const el = field('x');
    c.onPaste(paste(el, 'tail\n'), 0);
    expect(el.value).toBe('xtail');
    expect(c.items).toHaveLength(1);
  });

  test('in the empty-list row every non-blank line is an item', () => {
    const { c } = todos([]);
    c.onPaste(paste(field(''), 'one\n\ntwo'), -1);
    expect(c.items.map((i: any) => i.label)).toEqual(['one', 'two']);
  });
});

describe('blank items', () => {
  test('view mode skips them, and leaving edit mode removes them and saves', async () => {
    const { c, saves, states } = todos([{ id: 'a', label: 'one' }, { id: 'b', label: ' ' }, { id: 'c', label: '' }], ['b']);
    expect(c.viewItems.map((i: any) => i.id)).toEqual(['a']);
    await c.dropBlankItems();
    expect(c.items.map((i: any) => i.id)).toEqual(['a']);
    expect(saves).toHaveLength(1);
    expect(states).toEqual([{ checked: [] }]);
  });

  test('a list with no blank item saves nothing, and a failed save rejects', async () => {
    const { c, saves } = todos([{ id: 'a', label: 'one' }]);
    await c.dropBlankItems();
    expect(saves).toHaveLength(0);
    const bad: any = blockTodos({ id: 1, content: { items: [{ id: 'x', label: '' }] } }, () => Promise.resolve(false), vi.fn(), () => true, vi.fn());
    await expect(bad.dropBlankItems()).rejects.toThrow();
  });

  test('the component registers its leave hook and unregisters it', () => {
    const unregister = vi.fn();
    const register = vi.fn(() => unregister);
    const c: any = blockTodos({ id: 1, content: { items: [] } }, vi.fn(), vi.fn(), () => true, vi.fn(), register);
    c.init();
    expect(register).toHaveBeenCalledTimes(1);
    c.destroy();
    expect(unregister).toHaveBeenCalledTimes(1);
  });
});

describe('heading keys', () => {
  function heading(text: string) {
    const keyOps = { addTextBelow: vi.fn(), deleteEmpty: vi.fn(() => true) };
    const h: any = blockHeading({ id: 2, content: { text, level: 2 } }, vi.fn(), vi.fn(), undefined, keyOps);
    return { h, keyOps };
  }

  test('Enter never splits or inserts a newline and adds a text block below, once per press', () => {
    const { h, keyOps } = heading('Section');
    const event = key(field('Section', 3), 'Enter');
    h.onKeydown(event);
    expect(event.defaultPrevented).toBe(true);
    expect(keyOps.addTextBelow).toHaveBeenCalledTimes(1);
    h.onKeydown(key(field('Section'), 'Enter', { repeat: true }));
    h.onKeydown(key(field('Section'), 'Enter', { metaKey: true }));
    h.onKeydown(key(field('Section'), 'Enter', { isComposing: true }));
    expect(keyOps.addTextBelow).toHaveBeenCalledTimes(1);
  });

  test('Backspace deletes the block only for an empty heading with the caret at the start', () => {
    const { h, keyOps } = heading('');
    h.onKeydown(key(field(''), 'Backspace'));
    expect(keyOps.deleteEmpty).toHaveBeenCalledTimes(1);
    h.onKeydown(key(field(''), 'Backspace', { repeat: true }));
    expect(keyOps.deleteEmpty).toHaveBeenCalledTimes(1);
    h.onKeydown(key(field('x', 1), 'Backspace'));
    h.onKeydown(key(field('x', 0), 'Backspace'));
    expect(keyOps.deleteEmpty).toHaveBeenCalledTimes(1);
  });
});

describe('to-do item ids outside a secure context', () => {
  test('the first character of an empty list still makes an item when crypto.randomUUID is missing (plain http)', () => {
    const original = globalThis.crypto.randomUUID;
    (globalThis.crypto as any).randomUUID = undefined;
    try {
      const { c } = todos([]);
      const el: any = document.createElement('textarea');
      el.value = 'm';
      document.createElement('div').appendChild(el);
      c.startList({ target: el });
      expect(c.items).toHaveLength(1);
      expect(c.items[0].label).toBe('m');
      expect(typeof c.items[0].id).toBe('string');
      expect(c.items[0].id.length).toBeGreaterThan(0);
    } finally {
      (globalThis.crypto as any).randomUUID = original;
    }
  });
});
