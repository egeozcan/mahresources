// Characters that change how code reads without showing: bidi overrides and
// isolates, zero-width and format characters, the BOM, line and paragraph
// separators, soft hyphen, C0/C1 controls other than tab, spaces that are not
// the ASCII space (no-break, Ogham, the en/em/thin family, narrow no-break,
// medium mathematical, ideographic), characters that draw
// nothing but are not whitespace (Hangul and braille fillers, the combining
// grapheme joiner, the Khmer inherent vowels, Mongolian variation selectors,
// interlinear annotations, the musical symbol format characters U+1D173 to
// U+1D17A),
// variation selectors and the tag block. The Approve diff shows each one by its
// code point so a reviewer cannot be misled by text that displays differently
// from what runs. Variation selectors also mark the emoji presentation of an
// ordinary emoji; in a security diff that noise is acceptable. The u flag makes
// the astral ranges (tags, the variation selectors supplement) match whole code
// points rather than surrogate halves.
const HIDDEN = /[\u0000-\u0008\u000B-\u001F\u007F-\u00A0\u00AD\u034F\u061C\u115F\u1160\u1680\u17B4\u17B5\u180B-\u180F\u2000-\u200F\u2028\u2029\u202A-\u202F\u205F-\u2064\u2066-\u2069\u206A-\u206F\u2800\u3000\u3164\uFE00-\uFE0F\uFEFF\uFFA0\uFFF9-\uFFFB\u{1D173}-\u{1D17A}\u{E0000}-\u{E007F}\u{E0100}-\u{E01EF}]/u;
const HIDDEN_ALL = new RegExp(HIDDEN.source, 'gu');

/** Split text into plain and marked segments: [{text, mark}], a mark reading U+XXXX in angle brackets. */
export function markInvisible(text) {
    const out = [];
    if (!text) return out;
    let last = 0;
    for (const m of text.matchAll(HIDDEN_ALL)) {
        if (m.index > last) out.push({ text: text.slice(last, m.index), mark: false });
        const hex = m[0].codePointAt(0).toString(16).toUpperCase().padStart(4, '0');
        out.push({ text: '\u27E8U+' + hex + '\u27E9', mark: true });
        last = m.index + m[0].length;
    }
    if (last < text.length) out.push({ text: text.slice(last), mark: false });
    return out;
}
