// @vitest-environment happy-dom
/**
 * Typing safety in blockEditor: the Firefox field-sizing fallback refits only when
 * the sheet's width changes (docs/plans/2026-12-17-note-editing-ux.md, section 1).
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { blockEditor } from './blockEditor.js';

let observed: { callback: (entries: any[]) => void } | null;

beforeEach(() => {
  observed = null;
  vi.stubGlobal('CSS', { supports: () => false });
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: (entries: any[]) => void) { observed = { callback }; }
    observe() {}
    disconnect() {}
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  document.documentElement.classList.remove('no-field-sizing');
});

describe('field sizing fallback', () => {
  it('refits every field when the sheet width changes, not when only its height does', () => {
    const ed: any = blockEditor(1, []);
    const fields = [document.createElement('textarea'), document.createElement('textarea')];
    fields.forEach((f) => f.classList.add('block-field'));
    const sheet = document.createElement('div');
    ed._root = { querySelector: () => sheet, querySelectorAll: vi.fn(() => fields) };
    ed._setupFieldSizing();
    expect(document.documentElement.classList.contains('no-field-sizing')).toBe(true);
    const resize = (width: number, height = 100) => observed!.callback([{ contentRect: { width, height } }]);

    resize(700);
    expect(ed._root.querySelectorAll).toHaveBeenCalledTimes(1);
    // The sheet grew taller (a field refit changed its height): no feedback loop.
    resize(700, 400);
    resize(700, 900);
    expect(ed._root.querySelectorAll).toHaveBeenCalledTimes(1);
    // The width changed: the fields re-wrap, so they are refit.
    resize(500);
    expect(ed._root.querySelectorAll).toHaveBeenCalledTimes(2);
  });
});
