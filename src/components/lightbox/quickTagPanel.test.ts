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

  it('treats a capital after a small letter as a word break in names with no spaces', () => {
    expect(splitAgainstSiblings(['KameraÖlçeğiYakın', 'KameraÖlçeğiUzak'])).toEqual([
      { shared: 'KameraÖlçeği', tail: 'Yakın' },
      { shared: 'KameraÖlçeği', tail: 'Uzak' },
    ]);
  });

  it('treats a digit after a letter as a word break', () => {
    expect(splitAgainstSiblings(['ColKey1-x', 'ColKey2-x'])).toEqual([
      { shared: 'ColKey', tail: '1-x' },
      { shared: 'ColKey', tail: '2-x' },
    ]);
  });

  it('never cuts inside a word, however many letters two names share', () => {
    // Turkish suffixes change the end of a stem ("Koltuk", "Koltuğa"), so a letter-level cut
    // would print a stray "Koltu" over "k" and over "ğa / ...".
    expect(splitAgainstSiblings(['Koltuk', 'Koltuğa / Sandalyeye Ters Oturma', 'Sandalye / Tabure'])).toEqual([
      { shared: '', tail: 'Koltuk' },
      { shared: '', tail: 'Koltuğa / Sandalyeye Ters Oturma' },
      { shared: '', tail: 'Sandalye / Tabure' },
    ]);
    expect(splitAgainstSiblings(['Bacaklar Açık', 'Bacak Bacak Üstüne'])).toEqual([
      { shared: '', tail: 'Bacaklar Açık' },
      { shared: '', tail: 'Bacak Bacak Üstüne' },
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

  it('grows a tail to the next word break when the shorter one reads like another tag', () => {
    expect(splitAgainstSiblings(['KameraÖlçeğiYakın', 'KameraÖlçeğiUzak', 'Yakın'])).toEqual([
      { shared: 'Kamera', tail: 'ÖlçeğiYakın' },
      { shared: 'KameraÖlçeği', tail: 'Uzak' },
      { shared: '', tail: 'Yakın' },
    ]);
  });
});

describe('quickTagPanel moving slots', () => {
  const A = [{ id: 1, name: 'a' }];
  const B = [{ id: 2, name: 'b' }, { id: 3, name: 'c' }];

  function storeWithSlots() {
    const store = makeStore();
    store._quickTagsReady = true;
    store.quickSlots[0][0] = A.map(t => ({ ...t }));
    store.quickSlots[0][4] = B.map(t => ({ ...t }));
    store.activeTab = 0;
    return store;
  }

  beforeEach(() => {
    vi.clearAllMocks();
    (globalThis as any).document = { querySelectorAll: () => [] };
  });

  it('moves a slot onto an empty one, leaving its old place empty', () => {
    const store = storeWithSlots();
    expect(store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 0, index: 8 })).toBe('moved');
    expect(store.quickSlots[0][0]).toBeNull();
    expect(store.quickSlots[0][8]).toEqual(A);
    expect(userSettingsMock.set).toHaveBeenCalledTimes(1);
    expect(store.announce).toHaveBeenCalledWith('Moved a to slot 9');
  });

  it('swaps two filled slots', () => {
    const store = storeWithSlots();
    expect(store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 0, index: 4 })).toBe('swapped');
    expect(store.quickSlots[0][0]).toEqual(B);
    expect(store.quickSlots[0][4]).toEqual(A);
    expect(store.announce).toHaveBeenCalledWith('Swapped slot 1 and slot 5');
  });

  it('moves across panels', () => {
    const store = storeWithSlots();
    store.quickSlots[1][2] = [{ id: 9, name: 'z' }];
    expect(store.moveQuickSlot({ tab: 0, index: 4 }, { tab: 1, index: 2 })).toBe('swapped');
    expect(store.quickSlots[0][4]).toEqual([{ id: 9, name: 'z' }]);
    expect(store.quickSlots[1][2]).toEqual(B);
    expect(store.announce).toHaveBeenCalledWith('Swapped slot 5 with QUICK 2 slot 3');
  });

  it('does nothing for the same slot, an empty source, or the RECENT tab', () => {
    const store = storeWithSlots();
    expect(store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 0, index: 0 })).toBeNull();
    expect(store.moveQuickSlot({ tab: 0, index: 1 }, { tab: 0, index: 2 })).toBeNull();
    expect(store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 4, index: 2 })).toBeNull();
    expect(store.quickSlots[0][0]).toEqual(A);
    expect(userSettingsMock.set).not.toHaveBeenCalled();
  });

  it('drops onto a panel at its first free slot', () => {
    const store = storeWithSlots();
    store.quickSlots[1][0] = [{ id: 9, name: 'z' }];
    expect(store.panelDropIndex(1)).toBe(1);
    expect(store.moveQuickSlotToPanel({ tab: 0, index: 4 }, 1)).toBe('moved');
    expect(store.quickSlots[1][1]).toEqual(B);
    expect(store.quickSlots[0][4]).toBeNull();
  });

  it('swaps with the last slot of a full panel', () => {
    const store = storeWithSlots();
    store.quickSlots[2] = Array(9).fill(null).map((_, i) => [{ id: 100 + i, name: `t${i}` }]);
    expect(store.panelDropIndex(2)).toBe(8);
    expect(store.moveQuickSlotToPanel({ tab: 0, index: 0 }, 2)).toBe('swapped');
    expect(store.quickSlots[2][8]).toEqual(A);
    expect(store.quickSlots[0][0]).toEqual([{ id: 108, name: 't8' }]);
  });

  it('refuses to drop a slot onto its own panel', () => {
    const store = storeWithSlots();
    expect(store.moveQuickSlotToPanel({ tab: 0, index: 0 }, 0)).toBeNull();
    expect(store.quickSlots[0][0]).toEqual(A);
  });

  it('closes an open collection or editor on a slot that moves', () => {
    const store = storeWithSlots();
    store.expandedSlotIndex = 4;
    store.moveQuickSlot({ tab: 0, index: 4 }, { tab: 0, index: 7 });
    expect(store.expandedSlotIndex).toBeNull();
    store.editingSlotIndex = 7;
    store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 0, index: 7 });
    expect(store.editingSlotIndex).toBeNull();
  });

  it('refuses to move before the saved slots load, so the move is never replayed as a merge', () => {
    const store = storeWithSlots();
    store._quickTagsReady = false;
    expect(store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 0, index: 4 })).toBeNull();
    expect(store.quickSlots[0][0]).toEqual(A);
    expect(store._quickTagsDirtySlots).toEqual([]);
    expect(userSettingsMock.set).not.toHaveBeenCalled();
  });

  it('leaves Alt + a digit to the browser, where it switches tabs on Linux', () => {
    const store = storeWithSlots();
    const event = { altKey: true, key: '2', code: 'Digit2', preventDefault: vi.fn(), stopPropagation: vi.fn() };
    expect(store.handleSlotMoveKeydown(0, event)).toBe(false);
    expect(event.preventDefault).not.toHaveBeenCalled();
    expect(store.quickSlots[0][0]).toEqual(A);
  });

  it('swallows a held Alt + arrow without moving again', () => {
    (globalThis as any).requestAnimationFrame = () => 0;
    const store = storeWithSlots();
    const event = { altKey: true, key: 'ArrowLeft', code: 'ArrowLeft', repeat: true, preventDefault: vi.fn(), stopPropagation: vi.fn() };
    expect(store.handleSlotMoveKeydown(1, event)).toBe(true);
    expect(event.preventDefault).toHaveBeenCalled();
    expect(store.quickSlots[0][0]).toEqual(A);
  });

  it('leaves a fresh Alt + arrow with no slot that way to the browser', () => {
    const store = storeWithSlots();
    const event = { altKey: true, key: 'ArrowLeft', code: 'ArrowLeft', preventDefault: vi.fn(), stopPropagation: vi.fn() };
    expect(store.handleSlotMoveKeydown(0, event)).toBe(false);
    expect(event.preventDefault).not.toHaveBeenCalled();
  });

  it('moves with the arrow keys in numpad layout', () => {
    const store = storeWithSlots();
    // Slot 1 (index 0) sits bottom-left; up is slot 4 (index 3), right is slot 2 (index 1).
    expect(store.slotIndexInDirection(0, 'up')).toBe(3);
    expect(store.slotIndexInDirection(0, 'right')).toBe(1);
    expect(store.slotIndexInDirection(0, 'down')).toBeNull();
    expect(store.slotIndexInDirection(0, 'left')).toBeNull();
    expect(store.slotIndexInDirection(6, 'up')).toBeNull();
  });
});

describe('quickTagPanel names', () => {
  const A = [{ id: 1, name: 'a' }];
  const B = [{ id: 2, name: 'b' }, { id: 3, name: 'c' }];

  function storeWithSlots() {
    const store = makeStore();
    store._quickTagsReady = true;
    store.quickSlots[0][0] = A.map(t => ({ ...t }));
    store.quickSlots[0][4] = B.map(t => ({ ...t }));
    store.activeTab = 0;
    return store;
  }

  beforeEach(() => {
    vi.clearAllMocks();
    (globalThis as any).document = { querySelectorAll: () => [] };
  });

  it('names a collection, trimmed, and saves the name with the slots', () => {
    const store = storeWithSlots();
    store.setSlotName(4, '  Portraits  ');
    expect(store.collectionName(4)).toBe('Portraits');
    expect(userSettingsMock.set).toHaveBeenLastCalledWith('quickTags', expect.objectContaining({
      slotNames: [[null, null, null, null, 'Portraits', null, null, null, null], Array(9).fill(null), Array(9).fill(null), Array(9).fill(null)],
    }));
  });

  it('shows a name only while the slot is a collection', () => {
    const store = storeWithSlots();
    store.setSlotName(4, 'Portraits');
    store.removeTagFromSlot(4, 3);
    expect(store.collectionName(4)).toBe('');
    store.addTagToSlot(4, { ID: 3, Name: 'c' });
    expect(store.collectionName(4)).toBe('Portraits');
  });

  it('forgets the name when the slot is emptied', () => {
    const store = storeWithSlots();
    store.setSlotName(4, 'Portraits');
    store.clearQuickTagSlot(4);
    store.addTagToSlot(4, { ID: 2, Name: 'b' });
    store.addTagToSlot(4, { ID: 3, Name: 'c' });
    expect(store.collectionName(4)).toBe('');
  });

  it('clears a name set to blank', () => {
    const store = storeWithSlots();
    store.setSlotName(4, 'Portraits');
    store.setSlotName(4, '   ');
    expect(store.collectionName(4)).toBe('');
    expect(store.slotNames[0][4]).toBeNull();
  });

  it('moves and swaps the name with its slot, across panels too', () => {
    const store = storeWithSlots();
    store.setSlotName(4, 'Portraits');
    store.moveQuickSlot({ tab: 0, index: 4 }, { tab: 0, index: 0 });
    expect(store.slotNames[0][0]).toBe('Portraits');
    expect(store.slotNames[0][4]).toBeNull();
    store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 1, index: 2 });
    expect(store.slotNames[1][2]).toBe('Portraits');
    expect(store.slotNames[0][0]).toBeNull();
  });

  it('announces a named collection by its name when moved', () => {
    const store = storeWithSlots();
    store.setSlotName(4, 'Portraits');
    store.moveQuickSlot({ tab: 0, index: 4 }, { tab: 0, index: 8 });
    expect(store.announce).toHaveBeenCalledWith('Moved Portraits to slot 9');
  });

  it('names a panel, and falls back to QUICK N when the name is blank', () => {
    const store = storeWithSlots();
    expect(store.panelName(1)).toBe('QUICK 2');
    store.setPanelName(1, ' People ');
    expect(store.panelName(1)).toBe('People');
    expect(userSettingsMock.set).toHaveBeenLastCalledWith('quickTags', expect.objectContaining({
      panelNames: [null, 'People', null, null],
    }));
    store.setPanelName(1, '');
    expect(store.panelName(1)).toBe('QUICK 2');
    expect(store.panelName(4)).toBe('RECENT');
  });

  it('uses panel names in announcements', () => {
    const store = storeWithSlots();
    store.setPanelName(1, 'People');
    store.switchTab(1);
    expect(store.announce).toHaveBeenLastCalledWith('Switched to People tab');
    store.switchTab(0);
    store.moveQuickSlot({ tab: 0, index: 0 }, { tab: 1, index: 3 });
    expect(store.announce).toHaveBeenLastCalledWith('Moved a to People slot 4');
  });

  it('refuses names outside the QUICK tabs and before settings load', () => {
    const store = storeWithSlots();
    store.activeTab = 4;
    store.setSlotName(0, 'x');
    store.setPanelName(4, 'x');
    store.activeTab = 0;
    store._quickTagsReady = false;
    store.setSlotName(4, 'x');
    store.setPanelName(0, 'x');
    expect(userSettingsMock.set).not.toHaveBeenCalled();
    expect(store.slotNames.flat().every((n: unknown) => n === null)).toBe(true);
    expect(store.panelNames.every((n: unknown) => n === null)).toBe(true);
  });

  it('loads saved names, dropping anything that is not a non-blank string', async () => {
    const store = makeStore();
    userSettingsMock.whenLoaded.mockResolvedValue(undefined);
    userSettingsMock.get.mockReturnValue({
      version: 3,
      quickSlots: emptySlots(),
      recentTags: Array(9).fill(null),
      slotNames: [['Portraits', 5, '  '], 'junk'],
      panelNames: [' People ', {}, null],
    });
    await store._loadQuickTagsFromStorage();
    expect(store.slotNames[0].slice(0, 3)).toEqual(['Portraits', null, null]);
    expect(store.slotNames[1]).toEqual(Array(9).fill(null));
    expect(store.slotNames).toHaveLength(4);
    expect(store.panelNames).toEqual(['People', null, null, null]);
  });

  it('caps a name at 40 characters', () => {
    const store = storeWithSlots();
    store.setSlotName(4, 'x'.repeat(60));
    store.setPanelName(0, 'y'.repeat(60));
    expect(store.slotNames[0][4]).toHaveLength(40);
    expect(store.panelName(0)).toHaveLength(40);
  });
});
