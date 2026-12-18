/**
 * Leaving edit mode waits for blocks that save on their own (a spreadsheet,
 * plan docs/plans/2026-12-04-spreadsheet-note-block.md, D4).
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { reactive } from '@vue/reactivity';
import { blockEditor } from './blockEditor.js';

type Pending = { body: any; resolve: (r: Response) => void };
let pending: Pending[];

function editor(blocks: any[] = [{ id: 1, type: 'text', content: { text: '' } }]) {
  const ed: any = reactive(blockEditor(1, blocks));
  ed.$nextTick = (fn: () => void) => fn();
  ed.refreshRenderedText = () => {};
  ed.editMode = true;
  return ed;
}

const flush = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  pending = [];
  vi.stubGlobal('window', new EventTarget());
  vi.stubGlobal('fetch', vi.fn((_url: string, init: any) => new Promise<Response>((resolve) => {
    pending.push({ body: init?.body ? JSON.parse(init.body) : null, resolve });
  })));
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('blockEditor leave-edit hooks', () => {
  it('calls every hook before its first await, and ends edit mode once they resolve', async () => {
    const ed = editor();
    const calls: string[] = [];
    let release!: () => void;
    ed.registerLeaveEditHook(1, () => {
      calls.push('a');
      return new Promise<void>((r) => (release = r));
    });
    ed.registerLeaveEditHook(2, () => {
      calls.push('b');
      return Promise.resolve();
    });
    const leaving = ed.toggleEditMode();
    expect(calls).toEqual(['a', 'b']);
    expect(ed._leavingEditMode).toBe(true);
    await flush();
    expect(ed.editMode).toBe(true);
    release();
    await leaving;
    expect(ed.editMode).toBe(false);
    expect(ed._leavingEditMode).toBe(false);
  });

  it('stays in edit mode when a hook rejects, says so when nothing else does, and unlocks', async () => {
    const ed = editor();
    ed.registerLeaveEditHook(1, () => Promise.reject(new Error('not saved')));
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(true);
    // The failed block shows its own alert, so the page banner stays out of it.
    expect(ed.saveStatus[1]).toBe('error');
    expect(ed.saveError[1]).toBe('not saved');
    expect(ed.barNotice).toBe('Not saved: block 1. Retry or discard changes on the block.');
    expect(ed.error).toBeNull();
    expect(ed._leavingEditMode).toBe(false);
  });

  it('uses the banner when the failed hook belongs to no block on screen', async () => {
    const ed = editor();
    ed.registerLeaveEditHook(99, () => Promise.reject(new Error('not saved')));
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(true);
    expect(ed.error).toBe('Some changes could not be saved. Try again.');
  });

  it('Retry on a block whose hook failed runs the hook again and clears the error', async () => {
    const ed = editor();
    let fail = true;
    ed.registerLeaveEditHook(1, () => (fail ? Promise.reject(new Error('flush failed')) : Promise.resolve()));
    await ed.toggleEditMode();
    expect(ed.saveStatus[1]).toBe('error');
    fail = false;
    await ed.retrySave(1);
    expect(ed.saveStatus[1]).toBe('saved');
    expect(ed._failedHooks.size).toBe(0);
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(false);
  });

  it('a hook that throws synchronously counts as a rejection', async () => {
    const ed = editor();
    ed.registerLeaveEditHook(1, () => {
      throw new Error('boom');
    });
    await ed.toggleEditMode();
    expect(ed.editMode).toBe(true);
    expect(ed._leavingEditMode).toBe(false);
  });

  it('after a failed text save, stays locked until a pending hook settles', async () => {
    const ed = editor();
    let release!: () => void;
    ed.registerLeaveEditHook(9, () => new Promise<void>((r) => (release = r)));
    ed.updateBlockContentDebounced(1, { text: 'x' });
    const leaving = ed.toggleEditMode();
    await flush();
    expect(pending).toHaveLength(1);
    pending[0].resolve(new Response(JSON.stringify({ error: 'boom' }), { status: 400 }));
    await flush();
    await flush();
    expect(ed._leavingEditMode).toBe(true);
    release();
    await leaving;
    expect(ed._leavingEditMode).toBe(false);
    expect(ed.editMode).toBe(true);
    expect(ed.saveError[1]).toBe('boom');
    expect(ed.error).toBeNull();
  });

  it('does not call an unregistered hook', async () => {
    const ed = editor();
    const hook = vi.fn(() => Promise.resolve());
    const unregister = ed.registerLeaveEditHook(1, hook);
    unregister();
    await ed.toggleEditMode();
    expect(hook).not.toHaveBeenCalled();
    expect(ed.editMode).toBe(false);
  });

  it('a stale unregister does not remove a newer hook for the same block', async () => {
    const ed = editor();
    const old = ed.registerLeaveEditHook(1, () => Promise.resolve());
    const hook = vi.fn(() => Promise.resolve());
    ed.registerLeaveEditHook(1, hook);
    old();
    await ed.toggleEditMode();
    expect(hook).toHaveBeenCalledTimes(1);
  });

  it('sends a text edit made while the hooks wait before leaving', async () => {
    const ed = editor();
    let release!: () => void;
    ed.registerLeaveEditHook(9, () => new Promise<void>((r) => (release = r)));
    const leaving = ed.toggleEditMode();
    await flush();
    ed.updateBlockContentDebounced(1, { text: 'late' });
    release();
    await flush();
    expect(pending).toHaveLength(1);
    expect(pending[0].body.content.text).toBe('late');
    pending[0].resolve(new Response(JSON.stringify({ content: { text: 'late' } }), { status: 200 }));
    await leaving;
    expect(ed.editMode).toBe(false);
  });
});
