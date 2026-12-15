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

    // Characters that draw nothing yet are not whitespace to a parser or a reader.
    const ranges: Array<[string, number, number]> = [
        ['Hangul fillers and halfwidth filler', 0x3164, 0x3164],
        ['Khmer inherent vowels', 0x17B4, 0x17B5],
        ['no-break space', 0x00A0, 0x00A0],
        ['Ogham space mark', 0x1680, 0x1680],
        ['en and em spaces through hair space', 0x2000, 0x200A],
        ['narrow no-break space', 0x202F, 0x202F],
        ['medium mathematical space', 0x205F, 0x205F],
        ['ideographic space', 0x3000, 0x3000],
        ['halfwidth Hangul filler', 0xFFA0, 0xFFA0],
        ['Hangul choseong filler', 0x115F, 0x115F],
        ['Hangul jungseong filler', 0x1160, 0x1160],
        ['combining grapheme joiner', 0x034F, 0x034F],
        ['braille blank', 0x2800, 0x2800],
        ['Mongolian free variation selectors and vowel separator', 0x180B, 0x180F],
        ['interlinear annotation', 0xFFF9, 0xFFFB],
        ['invisible operators and function application', 0x2060, 0x2064],
        ['deprecated format characters', 0x206A, 0x206F],
        ['variation selectors', 0xFE00, 0xFE0F],
        ['tag characters (astral)', 0xE0000, 0xE007F],
        ['variation selectors supplement (astral)', 0xE0100, 0xE01EF],
    ];
    for (const [name, from, to] of ranges) {
        it('marks ' + name + ' (U+' + from.toString(16).toUpperCase() + '..U+' + to.toString(16).toUpperCase() + ')', () => {
            for (let cp = from; cp <= to; cp++) {
                const ch = String.fromCodePoint(cp);
                const segs = markInvisible('x' + ch + 'y');
                expect(segs.filter((s: any) => s.mark), 'U+' + cp.toString(16)).toHaveLength(1);
                expect(segs.map((s: any) => s.text).join('')).not.toContain(ch);
                const hex = cp.toString(16).toUpperCase().padStart(4, '0');
                expect(segs.find((s: any) => s.mark).text).toBe('\u27E8U+' + hex + '\u27E9');
            }
        });
    }

    it('marks an astral character once, not as two surrogate halves', () => {
        const segs = markInvisible('a\u{E0041}b');
        expect(segs).toEqual([
            { text: 'a', mark: false },
            { text: '\u27E8U+E0041\u27E9', mark: true },
            { text: 'b', mark: false },
        ]);
    });

    it('leaves visible astral text and the surrogate pairs of emoji alone', () => {
        expect(markInvisible('\u{1F600} \u{1D11E}')).toEqual([{ text: '\u{1F600} \u{1D11E}', mark: false }]);
    });

    it('marks the musical symbol format characters U+1D173 to U+1D17A', () => {
        for (let cp = 0x1D173; cp <= 0x1D17A; cp++) {
            const ch = String.fromCodePoint(cp);
            const segs = markInvisible('x' + ch + 'y');
            expect(segs.filter((s: any) => s.mark).map((s: any) => s.text)).toEqual(['\u27E8U+' + cp.toString(16).toUpperCase() + '\u27E9']);
            expect(segs.map((s: any) => s.text).join('')).not.toContain(ch);
        }
        // The neighbours outside the format range are ordinary symbols.
        expect(markInvisible('\u{1D172}\u{1D17B}').every((s: any) => !s.mark)).toBe(true);
    });
});
