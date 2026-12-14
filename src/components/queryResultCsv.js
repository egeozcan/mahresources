// CSV and file-name helpers for a saved query's results (displayQuery.tpl).

function csvCell(value) {
    if (value === null || value === undefined) return '';
    const text = typeof value === 'object' ? JSON.stringify(value) : String(value);
    return /[",\r\n]/.test(text) ? '"' + text.replace(/"/g, '""') + '"' : text;
}

// buildCsv turns the runner's {columns, rows} into RFC 4180 CSV: comma
// separated, CRLF line ends, a field quoted when it holds a comma, a quote or
// a line break, quotes doubled. Objects and arrays are JSON, null is empty.
// No byte-order mark and no spreadsheet-formula escaping: it is the raw
// result, as the MRQL page's export is.
export function buildCsv(columns, rows) {
    const lines = [columns.map(csvCell).join(',')];
    for (const row of rows) {
        lines.push(columns.map((_, i) => csvCell(row[i])).join(','));
    }
    return lines.join('\r\n') + '\r\n';
}

// slugify makes a file-name stem from a query name, or returns fallback when
// nothing usable is left.
export function slugify(name, fallback) {
    const slug = String(name || '')
        .normalize('NFKD')
        .replace(/[̀-ͯ]/g, '')
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-+|-+$/g, '')
        .slice(0, 80)
        .replace(/-+$/g, '');
    return slug || fallback;
}
