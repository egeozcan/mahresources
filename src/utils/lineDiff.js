// A line diff for the Approve dialog: what the owner is about to publish against
// what visitors run now. Unchanged lines at both ends are trimmed first, then the
// middle goes through a longest-common-subsequence table. A middle too big for
// that table is shown as a full replacement instead of freezing the page, which
// is honest (every line in it is listed) if less compact.

const MAX_CELLS = 4_000_000;

function split(text) {
    if (!text) return [];
    return text.replace(/\r\n?/g, '\n').split('\n');
}

/**
 * @returns {{type: 'same'|'add'|'del', text: string, oldLine?: number, newLine?: number}[]}
 */
export function diffLines(oldText, newText) {
    const a = split(oldText);
    const b = split(newText);
    let start = 0;
    while (start < a.length && start < b.length && a[start] === b[start]) start++;
    let endA = a.length;
    let endB = b.length;
    while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
        endA--;
        endB--;
    }

    const ops = [];
    for (let i = 0; i < start; i++) ops.push({ type: 'same', text: a[i], oldLine: i + 1, newLine: i + 1 });

    const n = endA - start;
    const m = endB - start;
    if (n * m > MAX_CELLS) {
        for (let i = start; i < endA; i++) ops.push({ type: 'del', text: a[i], oldLine: i + 1 });
        for (let j = start; j < endB; j++) ops.push({ type: 'add', text: b[j], newLine: j + 1 });
    } else {
        // lcs[i][j]: the common length of a[start+i..] and b[start+j..].
        const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
        for (let i = n - 1; i >= 0; i--) {
            for (let j = m - 1; j >= 0; j--) {
                lcs[i][j] = a[start + i] === b[start + j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
            }
        }
        let i = 0;
        let j = 0;
        while (i < n && j < m) {
            if (a[start + i] === b[start + j]) {
                ops.push({ type: 'same', text: a[start + i], oldLine: start + i + 1, newLine: start + j + 1 });
                i++;
                j++;
            } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
                ops.push({ type: 'del', text: a[start + i], oldLine: start + i + 1 });
                i++;
            } else {
                ops.push({ type: 'add', text: b[start + j], newLine: start + j + 1 });
                j++;
            }
        }
        for (; i < n; i++) ops.push({ type: 'del', text: a[start + i], oldLine: start + i + 1 });
        for (; j < m; j++) ops.push({ type: 'add', text: b[start + j], newLine: start + j + 1 });
    }

    const tail = a.length - endA;
    for (let k = 0; k < tail; k++) ops.push({ type: 'same', text: a[endA + k], oldLine: endA + k + 1, newLine: endB + k + 1 });
    return ops;
}

/**
 * Replace every run of unchanged lines that is longer than the context around
 * the changes with one {type: 'fold', count} entry.
 */
export function foldUnchanged(ops, context = 3) {
    const keep = new Array(ops.length).fill(false);
    ops.forEach((op, i) => {
        if (op.type === 'same') return;
        for (let k = Math.max(0, i - context); k <= Math.min(ops.length - 1, i + context); k++) keep[k] = true;
    });
    const out = [];
    let hidden = 0;
    ops.forEach((op, i) => {
        if (keep[i]) {
            if (hidden) { out.push({ type: 'fold', count: hidden }); hidden = 0; }
            out.push(op);
        } else {
            hidden++;
        }
    });
    if (hidden) out.push({ type: 'fold', count: hidden });
    return out;
}
