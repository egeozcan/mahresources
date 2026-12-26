// What both MRQL inputs need to know about the server's suggestions.

// Suggestions that only fit after a finished part of a query.
const FOLLOW_UPS = new Set(['AND', ',', 'GROUP BY', 'ORDER BY', 'LIMIT']);

// followsFinishedPart reports whether the query can stand as it is at the
// cursor, and the suggestions only continue it. Enter must not choose one of
// them unasked: the reader may be done. word is what is typed at the cursor.
export function followsFinishedPart(suggestions, word) {
    return !word && suggestions.some((s) => s.from === undefined && FOLLOW_UPS.has(s.value));
}

// writtenOption is the index of the suggestion that `text`, the part it would
// replace, equals already, or -1. Accepting it would change nothing.
export function writtenOption(suggestions, text) {
    return suggestions.findIndex((s) => s.value === text);
}

// closedLiteral reports whether `text` is a whole string literal.
export function closedLiteral(text) {
    return /^"(?:[^"\\]|\\.)*"$/s.test(text);
}

// stillTyping reports whether `before`, the query up to the cursor, ends inside
// a string literal or in a word on the way to `label`.
export function stillTyping(before, label) {
    let inString = false;
    for (let i = 0; i < before.length; i++) {
        if (inString && before[i] === '\\') i++;
        else if (before[i] === '"') inString = !inString;
    }
    if (inString) return true;
    const word = before.match(/[a-zA-Z_.]*$/)[0];
    return word !== '' && word !== label && label.toLowerCase().startsWith(word.toLowerCase());
}

// insertText is the text to insert for a suggestion after `before`. A keyword
// or function directly after a value or a closing parenthesis needs a space.
export function insertText(suggestion, before) {
    const separate = (suggestion.type === 'keyword' || suggestion.type === 'function') && /["\w)]$/.test(before);
    return separate ? ` ${suggestion.value}` : suggestion.value;
}
