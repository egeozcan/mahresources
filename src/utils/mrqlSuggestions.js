// What both MRQL inputs need to know about the server's suggestions.

// Suggestions that only fit after a finished part of a query.
const FOLLOW_UPS = new Set(['AND', ',', 'GROUP BY', 'ORDER BY', 'LIMIT']);

// followsFinishedPart reports whether the query can stand as it is at the
// cursor, and the suggestions only continue it. Enter must not choose one of
// them unasked: the reader may be done. word is what is typed at the cursor.
export function followsFinishedPart(suggestions, word) {
    return !word && suggestions.some((s) => s.from === undefined && FOLLOW_UPS.has(s.value));
}

// insertText is the text to insert for a suggestion after `before`. A keyword
// or function directly after a value or a closing parenthesis needs a space.
export function insertText(suggestion, before) {
    const separate = (suggestion.type === 'keyword' || suggestion.type === 'function') && /["\w)]$/.test(before);
    return separate ? ` ${suggestion.value}` : suggestion.value;
}
