/**
 * Widget blocks show their view in edit mode until they are worked on
 * (docs/plans/2026-12-17-note-editing-ux.md, section 1): blockEditing(id), the
 * reactive editingBlocks set, and when a widget leaves it.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { reactive } from '@vue/reactivity';
import { blockEditor } from './blockEditor.js';

const BLOCKS = [
  { id: 1, type: 'table', position: 'a', content: {} },
  { id: 2, type: 'gallery', position: 'b', content: {} },
  { id: 3, type: 'text', position: 'c', content: { text: '' } },
  { id: 4, type: 'plugin:demo:thing', position: 'd', content: {} },
  { id: 5, type: 'app', position: 'e', content: {} },
];

function editor(blocks: any[] = BLOCKS) {
  const ed: any = reactive(blockEditor(1, blocks.map((b) => ({ ...b }))));
  ed.$nextTick = (fn: () => void) => fn();
  ed.refreshRenderedText = () => {};
  ed.announce = () => {};
  ed.blockTypes = [{ type: 'plugin:demo:thing', label: 'Thing' }];
  ed.editMode = true;
  return ed;
}

const frame = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  vi.stubGlobal('window', Object.assign(new EventTarget(), { scrollBy: vi.fn() }));
  vi.stubGlobal('document', Object.assign(new EventTarget(), { querySelector: () => null }));
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('{}', { status: 200 }))));
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('blockEditing(id)', () => {
  it('is editMode and membership of editingBlocks, and reactive', () => {
    const ed = editor();
    const seen: boolean[] = [];
    // A closure like the ones the widget components get: it reads through the editor.
    const closure = () => ed.blockEditing(1);
    seen.push(closure());
    ed.editingBlocks.add('1');
    seen.push(closure());
    ed.editMode = false;
    seen.push(closure());
    expect(seen).toEqual([false, true, false]);
  });

  it('knows which block types are widgets', () => {
    const ed = editor();
    expect(ed.blocks.map((b: any) => ed.isWidgetBlock(b))).toEqual([true, true, false, true, true]);
    // A plugin block whose plugin is not available has no edit UI to start.
    ed.blockTypes = [];
    expect(ed.isWidgetBlock(ed.blocks[3])).toBe(false);
  });
});

describe('activating a widget', () => {
  it('shows its edit UI and makes it the current block', () => {
    const ed = editor();
    expect(ed.activateBlock(1)).toBe(true);
    expect(ed.blockEditing(1)).toBe(true);
    expect(ed.currentBlockId).toBe('1');
    expect(ed.blockEditing(2)).toBe(false);
  });

  it('does nothing for a text block or outside edit mode', () => {
    const ed = editor();
    expect(ed.activateBlock(3)).toBe(false);
    ed.editMode = false;
    expect(ed.activateBlock(1)).toBe(false);
    expect(ed.editingBlocks.size).toBe(0);
  });

  it('collapses another widget at once', () => {
    const ed = editor();
    ed.activateBlock(1);
    ed.activateBlock(2);
    expect([ed.blockEditing(1), ed.blockEditing(2)]).toEqual([false, true]);
  });

  it('keeps a plugin block and an app block once activated', () => {
    const ed = editor();
    ed.activateBlock(4);
    ed.activateBlock(5);
    ed.activateBlock(1);
    expect([ed.blockEditing(4), ed.blockEditing(5), ed.blockEditing(1)]).toEqual([true, true, true]);
    ed.activateBlock(2);
    expect([ed.blockEditing(4), ed.blockEditing(5), ed.blockEditing(1), ed.blockEditing(2)]).toEqual([true, true, false, true]);
  });
});

describe('another block becoming current', () => {
  it('collapses the widget that was being worked on', async () => {
    const ed = editor();
    ed.activateBlock(1);
    ed._enterBlock(3);
    await frame();
    expect(ed.blockEditing(1)).toBe(false);
    expect(ed.currentBlockId).toBe('3');
  });

  it('waits for a press to end before collapsing, so nothing moves under the pointer', async () => {
    const ed = editor();
    ed.activateBlock(1);
    ed._pointerIsDown = true;
    ed._enterBlock(3);
    await frame();
    expect(ed.blockEditing(1)).toBe(true);
    ed._onPointerUp = undefined;
    const run = ed._afterPointer;
    expect(run).toBeTypeOf('function');
    run();
    expect(ed.blockEditing(1)).toBe(false);
  });

  it('leaves a widget with an unsent, saving or failed edit open until that clears', async () => {
    const ed = editor();
    ed.activateBlock(1);
    ed._pendingUpdates[1] = { whatever: true };
    ed._enterBlock(3);
    await frame();
    expect(ed.blockEditing(1)).toBe(true);
    // The save lands: the widget may leave now.
    delete ed._pendingUpdates[1];
    ed._reconcileEditing();
    await frame();
    expect(ed.blockEditing(1)).toBe(false);

    ed.activateBlock(2);
    ed._failedSaves.add(2);
    ed._enterBlock(3);
    await frame();
    expect(ed.blockEditing(2)).toBe(true);
  });

  it('a click in a widget view outside interactive content activates it; a click on a control does not', () => {
    const ed = editor();
    const card = {};
    const body: any = { contains: () => true, closest: () => card };
    // closest(): the body for '.block-body', the link itself for the ignore list.
    const link: any = { closest: (sel: string) => (sel.includes('.block-body') ? body : link) };
    const plain: any = { closest: (sel: string) => (sel.includes('.block-body') ? body : null) };
    const click = (target: any) => ({ target, currentTarget: card });
    ed.onBlockClick(click(link), ed.blocks[0]);
    expect(ed.blockEditing(1)).toBe(false);
    ed.onBlockClick(click(plain), ed.blocks[0]);
    expect(ed.blockEditing(1)).toBe(true);
  });
});

describe('leaving the set', () => {
  it('deleteBlock removes the id', async () => {
    const ed = editor();
    ed.activateBlock(2);
    expect(ed.editingBlocks.has('2')).toBe(true);
    await ed.deleteBlock(2);
    expect(ed.editingBlocks.has('2')).toBe(false);
    expect(ed.currentBlockId).toBe(null);
  });

  it('Done empties it, and so does entering edit mode again', async () => {
    const ed = editor();
    ed.activateBlock(1);
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(false);
    expect(ed.editingBlocks.size).toBe(0);
    expect(ed.currentBlockId).toBe(null);
    ed.editingBlocks.add('2');
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(true);
    expect(ed.blockEditing(2)).toBe(false);
  });
});
