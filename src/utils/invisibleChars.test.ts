import { describe, it, expect } from 'vitest';
// @ts-ignore plain JS module
import { markInvisible } from './invisibleChars.js';

describe('markInvisible', () => {
    it('returns one plain segment when nothing is hidden', () => {
        expect(markInvisible('<p>hi</p>')).toEqual([{ text: '<p>hi</p>', mark: false }]);
        expect(markInvisible('')).toEqual([]);
    });

    it('names a right-to-left override so a reviewer sees it', () => {
        expect(markInvisible('a\u202Eb')).toEqual([
            { text: 'a', mark: false },
            { text: '\u27E8U+202E\u27E9', mark: true },
            { text: 'b', mark: false },
        ]);
    });

    it('marks every bidi control, zero-width character, BOM and line separator', () => {
        const hidden = ['\u202A', '\u202B', '\u202C', '\u202D', '\u202E', '\u2066', '\u2067', '\u2068', '\u2069',
            '\u200B', '\u200C', '\u200D', '\u200E', '\u200F', '\uFEFF', '\u2028', '\u2029', '\u2060', '\u00AD', '\u061C'];
        for (const ch of hidden) {
            const segs = markInvisible('x' + ch + 'y');
            expect(segs.filter((s: any) => s.mark)).toHaveLength(1);
            expect(segs.map((s: any) => s.text).join('')).not.toContain(ch);
        }
    });

    it('leaves tabs and ordinary non-ASCII text alone', () => {
        expect(markInvisible('\tcaf\u00E9 \u4E2D')).toEqual([{ text: '\tcaf\u00E9 \u4E2D', mark: false }]);
    });

    it('marks consecutive characters separately', () => {
        const segs = markInvisible('\u202E\u2066');
        expect(segs.map((s: any) => s.text)).toEqual(['\u27E8U+202E\u27E9', '\u27E8U+2066\u27E9']);
    });
});
