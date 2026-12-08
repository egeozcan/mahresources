import { beforeEach, describe, expect, it, vi } from 'vitest';

const userSettingsMock = vi.hoisted(() => ({
  whenLoaded: vi.fn(),
  get: vi.fn(),
  set: vi.fn(),
}));

vi.mock('../../userSettings.js', () => userSettingsMock);

import { quickTagPanelMethods, quickTagPanelState, splitAgainstSiblings, splitSharedPrefix } from './quickTagPanel.js';

function emptySlots() {
  return [
    Array(9).fill(null),
    Array(9).fill(null),
    Array(9).fill(null),
    Array(9).fill(null),
  ];
}

function makeStore() {
  return {
    ...quickTagPanelState,
    ...quickTagPanelMethods,
    quickSlots: emptySlots(),
    recentTags: Array(9).fill(null),
    _suggestedCache: new Map(),
    announce: vi.fn(),
  } as any;
}

describe('quickTagPanel settings hydration', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    userSettingsMock.whenLoaded.mockResolvedValue(undefined);
    (globalThis as any).document = { querySelectorAll: () => [] };
  });

  it('keeps quick-slot edits made before server settings hydrate', async () => {
    const store = makeStore();
    const serverSlots = emptySlots();
    serverSlots[0][1] = [{ id: 2, name: 'server' }];
    userSettingsMock.get.mockReturnValue({
      version: 3,
      quickSlots: serverSlots,
      recentTags: Array(9).fill(null),
      flowMode: false,
    });

    store.addTagToSlot(0, { ID: 1, Name: 'local' });
    await store._loadQuickTagsFromStorage();

    expect(store.quickSlots[0][0]).toEqual([{ id: 1, name: 'local' }]);
    expect(store.quickSlots[0][1]).toEqual([{ id: 2, name: 'server' }]);
    expect(userSettingsMock.set).toHaveBeenCalledWith(
      'quickTags',
      expect.objectContaining({
        quickSlots: expect.arrayContaining([
          expect.arrayContaining([
            [{ id: 1, name: 'local' }],
            [{ id: 2, name: 'server' }],
          ]),
        ]),
      }),
    );
  });

  it('merges pre-hydration edits with tags already saved in the same slot', async () => {
    const store = makeStore();
    const serverSlots = emptySlots();
    serverSlots[0][0] = [{ id: 2, name: 'server' }];
    userSettingsMock.get.mockReturnValue({
      version: 3,
      quickSlots: serverSlots,
      recentTags: Array(9).fill(null),
      flowMode: false,
    });

    store.addTagToSlot(0, { ID: 1, Name: 'local' });
    await store._loadQuickTagsFromStorage();

    expect(store.quickSlots[0][0]).toEqual([
      { id: 2, name: 'server' },
      { id: 1, name: 'local' },
    ]);
  });
});

describe('quickTagPanel tag collections', () => {
  function storeWithSlots() {
    const store = makeStore();
    store.quickSlots[0][0] = [{ id: 1, name: 'a' }, { id: 2, name: 'b' }, { id: 3, name: 'c' }];
    store.quickSlots[0][1] = [{ id: 4, name: 'single' }];
    store.activeTab = 0;
    store.expandedSlotIndex = null;
    store.toggleTabTag = vi.fn();
    store.toggleExpandedTag = vi.fn();
    store.displayDetails = () => null;
    return store;
  }

  beforeEach(() => {
    (globalThis as any).document = { querySelectorAll: () => [] };
  });

  it('opens a collection on its key and applies it on the same key', () => {
    const store = storeWithSlots();
    store.handleSlotKeydown(0, { repeat: false });
    expect(store.expandedSlotIndex).toBe(0);
    expect(store.toggleTabTag).not.toHaveBeenCalled();

    store.handleSlotKeydown(0, { repeat: false });
    expect(store.expandedSlotIndex).toBeNull();
    expect(store.toggleTabTag).toHaveBeenCalledWith(0, { intent: 'add' });
  });

  it('toggles a single-tag slot at once, closing an open collection first', () => {
    const store = storeWithSlots();
    store.handleSlotKeydown(0, { repeat: false });
    store.handleSlotKeydown(1, { repeat: false });
    expect(store.expandedSlotIndex).toBeNull();
    expect(store.toggleTabTag).toHaveBeenCalledWith(1);
  });

  it('ignores held keys', () => {
    const store = storeWithSlots();
    store.handleSlotKeydown(0, { repeat: true });
    expect(store.expandedSlotIndex).toBeNull();
  });

  it('opens and closes a collection on click without applying it', () => {
    const store = storeWithSlots();
    store.handleSlotClick(0);
    expect(store.expandedSlotIndex).toBe(0);
    store.handleSlotClick(0);
    expect(store.expandedSlotIndex).toBeNull();
    expect(store.toggleTabTag).not.toHaveBeenCalled();
  });

  it('maps A to L onto the open collection and leaves it open', () => {
    const store = storeWithSlots();
    store.openCollection(0);
    const preventDefault = vi.fn();
    expect(store.handleCollectionLetterKeydown({ key: 's', preventDefault })).toBe(true);
    expect(store.toggleExpandedTag).toHaveBeenCalledWith(1);
    expect(store.expandedSlotIndex).toBe(0);
    // A key past the collection's last tag is still swallowed, so H never opens the history.
    expect(store.handleCollectionLetterKeydown({ key: 'h', preventDefault })).toBe(true);
    expect(store.toggleExpandedTag).toHaveBeenCalledTimes(1);
    // Chords and other letters pass through.
    expect(store.handleCollectionLetterKeydown({ key: 'a', ctrlKey: true, preventDefault })).toBe(false);
    expect(store.handleCollectionLetterKeydown({ key: 'z', preventDefault })).toBe(false);
  });

  it('leaves letters alone while no collection is open', () => {
    const store = storeWithSlots();
    expect(store.handleCollectionLetterKeydown({ key: 'a', preventDefault: vi.fn() })).toBe(false);
  });

  it('places the drawer under the open slot row and column', () => {
    const store = storeWithSlots();
    store.openCollection(0); // key 1: bottom row, first column
    expect(store.expandedRow()).toBe(2);
    expect(store.expandedColumn()).toBe(0);
    store.openCollection(7); // key 8: top row, middle column
    expect(store.expandedRow()).toBe(0);
    expect(store.expandedColumn()).toBe(1);
  });

  it('offers to remove all once every tag of the collection is on the image', () => {
    const store = storeWithSlots();
    store.openCollection(0);
    store.displayDetails = () => ({ Tags: [{ ID: 1 }, { ID: 2 }] });
    expect(store.expandedAllAction()).toBe('add');
    store.displayDetails = () => ({ Tags: [{ ID: 1 }, { ID: 2 }, { ID: 3 }] });
    expect(store.expandedAllAction()).toBe('remove');
  });

  it('opens the slot editor in place of an open collection, under the slot row', () => {
    const store = storeWithSlots();
    store.openCollection(0);
    store.startEditingSlot(7); // key 8: top row, middle column
    expect(store.expandedSlotIndex).toBeNull();
    expect(store.editingSlotIndex).toBe(7);
    expect(store.editingRow()).toBe(0);
    expect(store.editingColumn()).toBe(1);

    store.openCollection(0);
    expect(store.editingSlotIndex).toBeNull();
    expect(store.editingRow()).toBe(-1);
  });

  it('opens no slot editor outside the QUICK tabs', () => {
    const store = storeWithSlots();
    store.activeTab = 4;
    store.startEditingSlot(0);
    expect(store.editingSlotIndex).toBeNull();
  });

  it('closes the collection on a tab switch', () => {
    const store = storeWithSlots();
    store.openCollection(0);
    store.switchTab(1);
    expect(store.expandedSlotIndex).toBeNull();
  });

  it('reads Add all while the image tags are still loading, and that press never removes', async () => {
    const store = storeWithSlots();
    store.toggleTabTag = quickTagPanelMethods.toggleTabTag; // the real one
    store.openCollection(0);
    expect(store.expandedAllAction()).toBe('add');
    // The details land: the image already has every tag.
    const details = { ID: 9, Tags: [{ ID: 1 }, { ID: 2 }, { ID: 3 }] };
    store.resourceDetails = details;
    store.displayDetails = () => details;
    store.getCurrentItem = () => ({ id: 9 });
    store._batchToggleTags = vi.fn();
    await store.toggleTabTag(0, { intent: 'add' });
    expect(store._batchToggleTags).not.toHaveBeenCalled();
    // A plain press of a fully applied slot still removes.
    await store.toggleTabTag(0);
    expect(store._batchToggleTags).toHaveBeenCalledWith(expect.any(Array), 'remove');
  });

  it('closes the collection when its slot is cleared or drops to one tag', () => {
    const store = storeWithSlots();
    store.openCollection(0);
    store.clearQuickTagSlot(0);
    expect(store.expandedSlotIndex).toBeNull();

    const other = storeWithSlots();
    other.quickSlots[0][0] = [{ id: 1, name: 'a' }, { id: 2, name: 'b' }];
    other.openCollection(0);
    other.removeTagFromSlot(0, 2);
    expect(other.expandedSlotIndex).toBeNull();
  });

  it('applies the tags a press captured, not ones added to the slot while it waited', async () => {
    const store = storeWithSlots();
    store.toggleTabTag = quickTagPanelMethods.toggleTabTag;
    store.quickSlots[0][0] = [{ id: 1, name: 'a' }, { id: 2, name: 'b' }];
    const details = { ID: 9, Tags: [] as Array<{ ID: number }> };
    store.getCurrentItem = () => ({ id: 9 });
    store.displayDetails = () => details;
    let release: (v: boolean) => void = () => {};
    store._ensureCurrentDetailsForDecision = () => new Promise<boolean>(r => { release = r; });
    store._batchToggleTags = vi.fn().mockResolvedValue(true);

    const pending = store.toggleTabTag(0);
    store.quickSlots[0][0].push({ id: 3, name: 'c' });
    store.resourceDetails = details;
    release(true);
    await pending;
    expect(store._batchToggleTags).toHaveBeenCalledWith([{ ID: 1, Name: 'a' }, { ID: 2, Name: 'b' }], 'add');
  });

  it('never turns a single-tag Add into a remove once the image tags load', async () => {
    const store = storeWithSlots();
    store.toggleExpandedTag = quickTagPanelMethods.toggleExpandedTag;
    store.openCollection(0);
    const details = { ID: 9, Tags: [{ ID: 1 }] };
    store.getCurrentItem = () => ({ id: 9 });
    store.displayDetails = () => null; // still loading: the button reads Add
    store._ensureCurrentDetailsForDecision = async () => {
      store.resourceDetails = details;
      store.displayDetails = () => details;
      return true;
    };
    store._batchToggleTags = vi.fn();
    await store.toggleExpandedTag(0);
    expect(store._batchToggleTags).not.toHaveBeenCalled();
    // With the tags loaded the button reads Remove, and the press removes.
    await store.toggleExpandedTag(0);
    expect(store._batchToggleTags).toHaveBeenCalledWith([{ ID: 1, Name: 'a' }], 'remove');
  });
});

describe('splitSharedPrefix', () => {
  it('lifts the leading words every name shares', () => {
    expect(splitSharedPrefix(['Kamera Ölçeği: Yakın', 'Kamera Ölçeği: Uzak Plan', 'Kamera Ölçeği: Orta']))
      .toEqual({ prefix: 'Kamera Ölçeği', rests: ['Yakın', 'Uzak Plan', 'Orta'] });
  });

  it('cuts only at a word boundary', () => {
    expect(splitSharedPrefix(['Camera wide', 'Camera wider shot']))
      .toEqual({ prefix: 'Camera', rests: ['wide', 'wider shot'] });
    expect(splitSharedPrefix(['ColClick1-x', 'ColClick2-x']))
      .toEqual({ prefix: '', rests: ['ColClick1-x', 'ColClick2-x'] });
    expect(splitSharedPrefix(['shot/close-up', 'shot/close-in']))
      .toEqual({ prefix: 'shot', rests: ['close-up', 'close-in'] });
  });

  it('never leaves a name with nothing of its own', () => {
    expect(splitSharedPrefix(['Cat', 'Cat food']))
      .toEqual({ prefix: '', rests: ['Cat', 'Cat food'] });
    expect(splitSharedPrefix(['Cat:', 'Cat: food']))
      .toEqual({ prefix: '', rests: ['Cat:', 'Cat: food'] });
  });

  it('leaves a single name or names with nothing in common alone', () => {
    expect(splitSharedPrefix(['Solo tag'])).toEqual({ prefix: '', rests: ['Solo tag'] });
    expect(splitSharedPrefix(['red', 'blue'])).toEqual({ prefix: '', rests: ['red', 'blue'] });
    expect(splitSharedPrefix([])).toEqual({ prefix: '', rests: [] });
  });
});

describe('splitSharedPrefix separators', () => {
  it('treats a spaced dash as a boundary but not a bare hyphen', () => {
    expect(splitSharedPrefix(['Shot - wide', 'Shot - close-up']))
      .toEqual({ prefix: 'Shot', rests: ['wide', 'close-up'] });
    expect(splitSharedPrefix(['close-up', 'close-in']))
      .toEqual({ prefix: '', rests: ['close-up', 'close-in'] });
  });
});

describe('splitAgainstSiblings', () => {
  it('splits each name where it parts from its closest sibling, at a word', () => {
    expect(splitAgainstSiblings(['Kamera Ölçeği Yakın Plan', 'Kamera Ölçeği Uzak Plan', 'Kamera Açısı Alt'])).toEqual([
      { shared: 'Kamera Ölçeği', tail: 'Yakın Plan' },
      { shared: 'Kamera Ölçeği', tail: 'Uzak Plan' },
      { shared: 'Kamera', tail: 'Açısı Alt' },
    ]);
  });

  it('keeps a non-space separator on the shared side', () => {
    expect(splitAgainstSiblings(['shot/wide', 'shot/close'])).toEqual([
      { shared: 'shot/', tail: 'wide' },
      { shared: 'shot/', tail: 'close' },
    ]);
  });

  it('falls back to the letter where long names with no word break part', () => {
    expect(splitAgainstSiblings(['KameraÖlçeğiYakın', 'KameraÖlçeğiUzak'])).toEqual([
      { shared: 'KameraÖlçeği', tail: 'Yakın' },
      { shared: 'KameraÖlçeği', tail: 'Uzak' },
    ]);
  });

  it('leaves names that part early, or have no sibling, whole', () => {
    expect(splitAgainstSiblings(['Uzak', 'Uzun', 'Solo'])).toEqual([
      { shared: '', tail: 'Uzak' },
      { shared: '', tail: 'Uzun' },
      { shared: '', tail: 'Solo' },
    ]);
  });

  it('never leaves a name with nothing of its own', () => {
    expect(splitAgainstSiblings(['Cat', 'Cat food'])).toEqual([
      { shared: '', tail: 'Cat' },
      { shared: 'Cat', tail: 'food' },
    ]);
  });
});

describe('splitAgainstSiblings uniqueness', () => {
  it('never shows a part that another tag of the collection could also show', () => {
    expect(splitAgainstSiblings(['Kamera Önü Vazo', 'Kamera Önü Kapı', 'Vazo', 'Kapı'])).toEqual([
      { shared: 'Kamera', tail: 'Önü Vazo' },
      { shared: 'Kamera', tail: 'Önü Kapı' },
      { shared: '', tail: 'Vazo' },
      { shared: '', tail: 'Kapı' },
    ]);
  });

  it('gives back the whole name when no shorter part is unique', () => {
    expect(splitAgainstSiblings(['KameraÖlçeğiYakın', 'KameraÖlçeğiUzak', 'Yakın'])).toEqual([
      { shared: '', tail: 'KameraÖlçeğiYakın' },
      { shared: 'KameraÖlçeği', tail: 'Uzak' },
      { shared: '', tail: 'Yakın' },
    ]);
  });
});
