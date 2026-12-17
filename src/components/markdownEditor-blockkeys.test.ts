// @vitest-environment happy-dom
import { describe, expect, test, vi } from 'vitest';

import { markdownEditor } from './markdownEditor.js';

// `/` and Backspace in an empty block act on the block (docs/plans/2026-12-17-note-editing-ux.md,
// section 2, "Slash and Backspace in a text block"). The handler is called with a stand-in view.
function setup(doc = '', completion: unknown = null) {
  const onSlash = vi.fn(() => true);
  const onDeleteEmpty = vi.fn(() => true);
  const editor: any = markdownEditor({ compact: true, onSlash, onDeleteEmpty });
  const view: any = { state: { doc: { length: doc.length } } };
  const status = () => completion;
  const press = (key: string, extra: Record<string, unknown> = {}) => {
    const event: any = new KeyboardEvent('keydown', { key, cancelable: true, ...extra });
    return editor._emptyBlockKey(event, view, status);
  };
  return { press, onSlash, onDeleteEmpty };
}

describe('empty-block keys in a compact editor', () => {
  test('Backspace in an empty block deletes it, once: a repeat is swallowed, not acted on', () => {
    const { press, onDeleteEmpty } = setup();
    expect(press('Backspace')).toBe(true);
    expect(onDeleteEmpty).toHaveBeenCalledTimes(1);
    expect(press('Backspace', { repeat: true })).toBe(true);
    expect(onDeleteEmpty).toHaveBeenCalledTimes(1);
  });

  test('Backspace returns false when the hook declines (a note\'s only block), so the key falls through', () => {
    const { press, onDeleteEmpty } = setup();
    onDeleteEmpty.mockReturnValueOnce(false as any);
    expect(press('Backspace')).toBe(false);
  });

  test('a block with text, an open completion, a modifier or an IME composition keeps its Backspace', () => {
    expect(setup('x').press('Backspace')).toBe(false);
    expect(setup('', { status: 'active' }).press('Backspace')).toBe(false);
    const { press, onDeleteEmpty } = setup();
    expect(press('Backspace', { ctrlKey: true })).toBe(false);
    expect(press('Backspace', { altKey: true })).toBe(false);
    expect(press('Backspace', { shiftKey: true })).toBe(false);
    expect(press('Backspace', { isComposing: true })).toBe(false);
    expect(onDeleteEmpty).not.toHaveBeenCalled();
  });

  test('`/` in an empty block opens the picker; a layout\'s Shift+7 is the same key', () => {
    const { press, onSlash } = setup();
    expect(press('/')).toBe(true);
    expect(press('/', { shiftKey: true, code: 'Digit7' })).toBe(true);
    expect(onSlash).toHaveBeenCalledTimes(2);
  });

  test('`/` types a slash when the block has text, a completion is open, a chord is held or an IME is composing', () => {
    expect(setup('a').press('/')).toBe(false);
    expect(setup('', { status: 'active' }).press('/')).toBe(false);
    const { press, onSlash } = setup();
    expect(press('/', { metaKey: true })).toBe(false);
    expect(press('/', { isComposing: true })).toBe(false);
    expect(onSlash).not.toHaveBeenCalled();
  });
});

describe('Alt+Arrow in a compact editor', () => {
  test('always consumes the key, whatever the move hook returns, so CodeMirror never swaps lines', () => {
    const onMoveBlock = vi.fn(() => Promise.resolve());
    const editor: any = markdownEditor({ compact: true, onMoveBlock });
    const keys = editor._blockKeys(() => null);
    const run = (key: string) => keys.find((k: any) => k.key === key).run({});
    expect(run('Alt-ArrowUp')).toBe(true);
    expect(run('Alt-ArrowDown')).toBe(true);
    expect(onMoveBlock).toHaveBeenNthCalledWith(1, {}, 'up');
    expect(onMoveBlock).toHaveBeenNthCalledWith(2, {}, 'down');
  });
});
