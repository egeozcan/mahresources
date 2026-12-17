import { describe, expect, test, vi } from 'vitest';
import { reactive } from '@vue/reactivity';

import { blockHeading } from './blockHeading.js';
import { blockEditor } from '../blockEditor.js';

describe('blockHeading level', () => {
  test('registers with the editor, which sets the level through it and the debounced save follows', () => {
    const saves: any[] = [];
    const ed: any = reactive(blockEditor(1, [{ id: 7, type: 'heading', position: 'a', content: { text: 'Section', level: 2 } }]));
    const heading: any = blockHeading(ed.blocks[0], vi.fn(), (id: number, content: any) => saves.push([id, content]), (id: number, api: any) => ed.registerBlockApi(id, api));
    heading.init();

    ed.requestHeadingLevel(7, 4);
    expect(heading.level).toBe(4);
    expect(saves).toEqual([[7, { text: 'Section', level: 4 }]]);
    expect(heading.levelClasses).toBe('text-lg font-bold');

    // Out of range or unchanged levels write nothing.
    ed.requestHeadingLevel(7, 4);
    ed.requestHeadingLevel(7, 9);
    expect(saves).toHaveLength(1);

    heading.destroy();
    ed.requestHeadingLevel(7, 1);
    expect(heading.level).toBe(4);
  });

  test('the editor reads the newest local level, falling back to the saved one', () => {
    const ed: any = reactive(blockEditor(1, [{ id: 7, type: 'heading', position: 'a', content: { text: 'S', level: 2 } }]));
    expect(ed.headingLevelOf(ed.blocks[0])).toBe(2);
    ed._pendingUpdates[7] = { text: 'S', level: 5 };
    expect(ed.headingLevelOf(ed.blocks[0])).toBe(5);
  });

  test('an empty heading has no text, so the wrapper has no role', () => {
    const heading: any = blockHeading({ id: 1, content: { text: '  ', level: 3 } }, vi.fn(), vi.fn());
    expect(heading.hasText).toBe(false);
    heading.text = 'x';
    expect(heading.hasText).toBe(true);
  });
});
