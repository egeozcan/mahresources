// The hints /v1/mrql/validate returns for a valid query, as the MRQL inputs
// show them. A hint about the literal the reader is still typing is held back
// until the cursor leaves it: `tags = "vac"` on the way to "vacation" (the
// editor closes the quote itself) is not a mistake yet.

const encoder = new TextEncoder();

// createMRQLHints keeps one input's hints.
//   currentText() - the text a validation request would send now
//   cursor()      - the cursor's offset in that text, or null without focus
//   announce(msg) - says a message politely
export function createMRQLHints({ currentText, cursor, announce }) {
    let hints = [];
    let sentText = '';
    let shown = [];
    const announced = new Set();

    // refresh returns the messages to show for the cursor's place. Between an
    // edit and its validation the positions belong to the earlier text, so the
    // messages on screen stay as they are.
    function refresh() {
        if (currentText() !== sentText) return shown;
        const at = cursor();
        // Hint positions are byte offsets.
        // A cursor behind trailing spaces, which are not sent, is past the text.
        const byteAt = at === null ? null
            : encoder.encode(sentText.slice(0, Math.max(0, at))).length + Math.max(0, at - sentText.length);
        // Two places can earn the same message, and the lists are keyed by it.
        shown = [...new Set(hints
            .filter(({ pos, length }) => byteAt === null || byteAt < pos || byteAt > pos + length)
            .map(({ message }) => message))];
        const fresh = shown.filter((message) => !announced.has(message));
        if (fresh.length) {
            fresh.forEach((message) => announced.add(message));
            announce(fresh.join(' '));
        }
        return shown;
    }

    return {
        refresh,
        // receive takes the hints of the validation of `text`.
        receive(received, text) {
            hints = Array.isArray(received) ? received : [];
            sentText = text;
            return refresh();
        },
        // clear drops everything, for an invalid or empty query.
        clear() {
            hints = [];
            shown = [];
            return shown;
        },
    };
}
