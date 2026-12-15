// Characters that change how code reads without showing: bidi overrides and
// isolates, zero-width and format characters, the BOM, line and paragraph
// separators, soft hyphen and C0/C1 controls other than tab. The Approve diff
// shows each one by its code point so a reviewer cannot be misled by text that
// displays differently from what runs.
const HIDDEN = /[\u0000-\u0008\u000B-\u001F\u007F-\u009F\u00AD\u061C\u180E\u200B-\u200F\u2028\u2029\u202A-\u202E\u2060-\u2064\u2066-\u2069\uFEFF]/;
const HIDDEN_ALL = new RegExp(HIDDEN.source, 'g');

/** Split text into plain and marked segments: [{text, mark}], a mark reading U+XXXX in angle brackets. */
export function markInvisible(text) {
    const out = [];
    if (!text) return out;
    let last = 0;
    for (const m of text.matchAll(HIDDEN_ALL)) {
        if (m.index > last) out.push({ text: text.slice(last, m.index), mark: false });
        const hex = m[0].charCodeAt(0).toString(16).toUpperCase().padStart(4, '0');
        out.push({ text: '\u27E8U+' + hex + '\u27E9', mark: true });
        last = m.index + m[0].length;
    }
    if (last < text.length) out.push({ text: text.slice(last), mark: false });
    return out;
}
