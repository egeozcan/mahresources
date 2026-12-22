import { describe, expect, it, vi } from 'vitest';
import { createMRQLHints } from './mrqlHints.js';

function setup(text: string, cursor: number | null) {
    const state = { text, cursor };
    const announce = vi.fn();
    const hints = createMRQLHints({ currentText: () => state.text, cursor: () => state.cursor, announce });
    return { state, announce, hints };
}

// 'tags = "vac" AND name = "x"': the literal "vac" is bytes 7 to 12.
const query = 'tags = "vac" AND name = "x"';
const hint = { message: 'No tag named "vac".', pos: 7, length: 5 };

describe('createMRQLHints', () => {
    it('holds back the hint about the literal the cursor touches', () => {
        const { state, hints, announce } = setup(query, 11);
        expect(hints.receive([hint], query)).toEqual([]);
        expect(announce).not.toHaveBeenCalled();
        for (const touching of [7, 12]) {
            state.cursor = touching;
            expect(hints.refresh()).toEqual([]);
        }
        state.cursor = 13;
        expect(hints.refresh()).toEqual([hint.message]);
        expect(announce).toHaveBeenCalledTimes(1);
    });

    it('shows the hint once the cursor is behind the trailing space', () => {
        // The space is not part of the text that is sent, but the cursor counts it.
        const text = 'tags = "vac"';
        const { state, hints } = setup(text, 13);
        expect(hints.receive([hint], text)).toEqual([hint.message]);
        state.cursor = 12;
        expect(hints.refresh()).toEqual([]);
    });

    it('shows every hint while the input has no focus', () => {
        const { hints } = setup(query, null);
        expect(hints.receive([hint], query)).toEqual([hint.message]);
    });

    it('announces a hint once, however often it comes back', () => {
        const { state, hints, announce } = setup(query, null);
        hints.receive([hint], query);
        state.cursor = 8;
        hints.refresh();
        state.cursor = null;
        hints.refresh();
        hints.receive([hint, { message: 'Another.', pos: 24, length: 3 }], query);
        expect(announce.mock.calls).toEqual([[hint.message], ['Another.']]);
    });

    it('reads positions as bytes', () => {
        // Two-byte letters before the literal: it is bytes 13 to 18, characters 11 to 16.
        const text = 'name = "éé" AND tags = "vac"';
        const at = text.indexOf('"vac"');
        const bytePos = new TextEncoder().encode(text.slice(0, at)).length;
        expect(bytePos).toBe(at + 2);
        const { state, hints } = setup(text, at - 1);
        expect(hints.receive([{ message: 'm', pos: bytePos, length: 5 }], text)).toEqual(['m']);
        state.cursor = at;
        expect(hints.refresh()).toEqual([]);
        state.cursor = at + 5;
        expect(hints.refresh()).toEqual([]);
    });

    it('keeps the messages as they are until an edit is validated', () => {
        const { state, hints } = setup(query, null);
        hints.receive([hint], query);
        state.text = 'tags = "vacation"';
        state.cursor = 9;
        expect(hints.refresh()).toEqual([hint.message]);
        expect(hints.receive(undefined, state.text)).toEqual([]);
    });

    it('drops the messages of a query that became invalid', () => {
        const { hints } = setup(query, null);
        hints.receive([hint], query);
        expect(hints.clear()).toEqual([]);
        expect(hints.refresh()).toEqual([]);
    });

    it('says a message once when two places earn it', () => {
        const { hints, announce } = setup(query, null);
        expect(hints.receive([hint, { ...hint, pos: 24, length: 3 }], query)).toEqual([hint.message]);
        expect(announce).toHaveBeenCalledExactlyOnceWith(hint.message);
    });
});
