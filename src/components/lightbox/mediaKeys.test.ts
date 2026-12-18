import { describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { COLLECTION_KEYS } from './quickTagPanel.js';
import { MEDIA_KEY_ACTIONS, mediaKeyAction, mediaKeysMethods } from './mediaKeys.js';

// Every character the quick-tag and panel shortcuts bind in templates/partials/lightbox.tpl,
// plus the collection letters quickTagPanel.js owns.
const QUICK_TAG_KEYS = [
  ...COLLECTION_KEYS,
  'z', 'x', 'c', 'v', 'b', 'r',
  'h', 'e', 't', 'u',
  '0', '1', '2', '3', '4', '5', '6', '7', '8', '9',
  ' ',
];

describe('media keys', () => {
  it('are disjoint from every quick-tag and panel key, in both cases', () => {
    const taken = new Set(QUICK_TAG_KEYS.flatMap((k) => [k.toLowerCase(), k.toUpperCase()]));
    for (const key of Object.keys(MEDIA_KEY_ACTIONS)) {
      expect(taken.has(key), `media key ${JSON.stringify(key)} collides`).toBe(false);
    }
  });

  it('are not the digits behind Shift+1..8 (those match on event.code, not the character)', () => {
    for (const key of Object.keys(MEDIA_KEY_ACTIONS)) expect(key).not.toMatch(/^[0-9!@#$%^&*()]$/);
  });

  it('map the produced character, whatever Shift did', () => {
    expect(mediaKeyAction({ key: 'p' })).toBe('togglePlay');
    expect(mediaKeyAction({ key: 'P' })).toBe('togglePlay');
    expect(mediaKeyAction({ key: ',' })).toBe('framePrev');
    expect(mediaKeyAction({ key: '.' })).toBe('frameNext');
    expect(mediaKeyAction({ key: '<' })).toBe('rateDown');
    expect(mediaKeyAction({ key: '>' })).toBe('rateUp');
    expect(mediaKeyAction({ key: 'a' })).toBeNull();
    expect(mediaKeyAction({ key: 'toString' })).toBeNull();
    expect(mediaKeyAction({})).toBeNull();
  });
});

describe('handleMediaKeydown', () => {
  const store = () => ({ ...mediaKeysMethods }) as any;

  it('consumes nothing at all when the gate is closed', () => {
    const s = store();
    s.togglePlayback = vi.fn(() => true);
    for (const key of ['p', 'P', ',', '.', '<', '>', 't']) {
      expect(s.handleMediaKeydown({ key }, false)).toBe(false);
    }
    expect(s.togglePlayback).not.toHaveBeenCalled();
  });

  it('P toggles playback and consumes the key only when something is playable', () => {
    const s = store();
    const preventDefault = vi.fn();
    s.togglePlayback = vi.fn(() => true);
    expect(s.handleMediaKeydown({ key: 'p', preventDefault }, true)).toBe(true);
    expect(s.handleMediaKeydown({ key: 'P', preventDefault }, true)).toBe(true);
    expect(s.togglePlayback).toHaveBeenCalledTimes(2);
    expect(preventDefault).toHaveBeenCalledTimes(2);

    // On an image there is nothing to play: the key is left alone.
    s.togglePlayback = vi.fn(() => false);
    expect(s.handleMediaKeydown({ key: 'p', preventDefault }, true)).toBe(false);
    expect(preventDefault).toHaveBeenCalledTimes(2);
  });

  it('the rate keys change the speed and are left alone when nothing on screen has one', () => {
    const s = store();
    const preventDefault = vi.fn();
    s.stepRate = vi.fn(() => true);
    expect(s.handleMediaKeydown({ key: '>', preventDefault }, true)).toBe(true);
    expect(s.handleMediaKeydown({ key: '<', preventDefault }, true)).toBe(true);
    expect(s.stepRate.mock.calls).toEqual([[1], [-1]]);
    expect(preventDefault).toHaveBeenCalledTimes(2);

    s.stepRate = vi.fn(() => false);
    expect(s.handleMediaKeydown({ key: '>', preventDefault }, true)).toBe(false);
    expect(s.handleMediaKeydown({ key: 't', preventDefault }, true)).toBe(false);
    expect(preventDefault).toHaveBeenCalledTimes(2);
  });

  it('the frame keys step the frame on screen and are left alone when there is none', () => {
    const s = store();
    const preventDefault = vi.fn();
    s.frameStep = vi.fn(() => true);
    expect(s.handleMediaKeydown({ key: '.', preventDefault }, true)).toBe(true);
    expect(s.handleMediaKeydown({ key: ',', preventDefault }, true)).toBe(true);
    expect(s.frameStep.mock.calls).toEqual([[1], [-1]]);
    expect(preventDefault).toHaveBeenCalledTimes(2);

    s.frameStep = vi.fn(() => false);
    expect(s.handleMediaKeydown({ key: '.', preventDefault }, true)).toBe(false);
    expect(preventDefault).toHaveBeenCalledTimes(2);
  });

  it('does not run an action while the gate is closed', () => {
    const s = store();
    s._runMediaKey = vi.fn(() => true);
    expect(s.handleMediaKeydown({ key: 'p' }, false)).toBe(false);
    expect(s._runMediaKey).not.toHaveBeenCalled();
    expect(s.handleMediaKeydown({ key: 'p' }, true)).toBe(true);
    expect(s.handleMediaKeydown({ key: 't' }, true)).toBe(false);
    expect(s._runMediaKey).toHaveBeenCalledTimes(1);
  });
});

// The real attribute from the template, evaluated against stubs.
describe('the restructured @keydown.window expression', () => {
  const tpl = readFileSync(new URL('../../../templates/partials/lightbox.tpl', import.meta.url), 'utf8');
  const match = tpl.match(/@keydown\.window="([^"]*)"/);

  function run(key: string, opts: { isOpen?: boolean; panelOpen?: boolean; mediaConsumes?: boolean; panelOk?: boolean; code?: string; shiftKey?: boolean } = {}) {
    const { isOpen = true, panelOpen = true, mediaConsumes = false, panelOk = true, code = '', shiftKey = false } = opts;
    const calls: string[] = [];
    const event = { key, code, shiftKey };
    const lightbox = {
      isOpen,
      quickTagPanelOpen: panelOpen,
      handleMediaKeydown: (_e: unknown, allowed: boolean) => { calls.push(`media:${allowed}`); return allowed && mediaConsumes; },
      handleCollectionLetterKeydown: () => { calls.push('collection'); return false; },
      handleSuggestedTagKeydown: () => { calls.push('suggested'); },
    };
    const fn = new Function('$store', '$event', 'canPanelShortcut', 'canMediaShortcut',
      `return (${match![1]});`);
    fn({ lightbox }, event,
      () => { calls.push('canPanel'); return panelOk; },
      () => { calls.push('canMedia'); return true; });
    return calls;
  }

  it('is the dialog root\'s only bare @keydown.window attribute (a duplicate would be dropped by the HTML parser)', () => {
    expect(match).not.toBeNull();
    const rootTag = tpl.slice(0, tpl.indexOf('>\n    {# The viewer\'s contents'));
    expect(rootTag.match(/@keydown\.window=/g)).toHaveLength(1);
    expect(match![1]).toContain('handleMediaKeydown');
  });

  it('does nothing while the viewer is closed', () => {
    expect(run('p', { isOpen: false })).toEqual([]);
  });

  it('asks the media handler first, panel open or not', () => {
    expect(run('p', { panelOpen: false })).toEqual(['canMedia', 'media:true']);
  });

  it('a consumed media key never reaches the quick-tag handlers', () => {
    expect(run('p', { mediaConsumes: true })).toEqual(['canMedia', 'media:true']);
  });

  it('a quick-tag letter falls through to the collection and suggested handlers, as before', () => {
    expect(run('a')).toEqual(['canMedia', 'media:true', 'canPanel', 'collection', 'suggested']);
    expect(run('1', { code: 'Digit1', shiftKey: true })).toEqual(['canMedia', 'media:true', 'canPanel', 'collection', 'suggested']);
  });

  it('quick-tag handlers still need the panel open and canPanelShortcut', () => {
    expect(run('a', { panelOpen: false })).toEqual(['canMedia', 'media:true']);
    expect(run('a', { panelOk: false })).toEqual(['canMedia', 'media:true', 'canPanel']);
  });
});
