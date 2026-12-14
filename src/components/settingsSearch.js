// Matching for the /admin/settings search. Pure functions; the page component
// (adminSettingsPage.js) applies the results to the DOM.

// Whitespace tokens, lower-cased. Tokens of one character are ignored so a
// stray letter does not match every setting.
export function tokenize(query) {
  return String(query ?? '').toLowerCase().split(/\s+/).filter(token => token.length >= 2);
}

// Every token must appear in the item's search text (AND).
export function matches(tokens, text) {
  const haystack = String(text ?? '');
  return tokens.every(token => haystack.includes(token));
}

// True when some token is found inside the item's More detail text and not in
// what it shows without it, so the page opens that disclosure. A word found
// only in hidden keywords finds the item but opens nothing.
export function needsDetails(tokens, visibleText, moreText) {
  const visible = String(visibleText ?? '');
  const more = String(moreText ?? '');
  return tokens.some(token => !visible.includes(token) && more.includes(token));
}

const quoted = query => `“${query.trim()}”`;
const results = count => `${count} result${count === 1 ? '' : 's'}`;

// The text of the search live region.
export function resultMessage({ query, onlyChanged, count, opened }) {
  const hasQuery = tokenize(query).length > 0;
  if (!hasQuery && !onlyChanged) return '';
  let message;
  if (!hasQuery) {
    message = count === 0
      ? 'No settings are changed from their startup default'
      : `${count} setting${count === 1 ? '' : 's'} changed from their startup default`;
  } else if (count === 0) {
    message = `No settings match ${quoted(query)}`;
  } else {
    message = onlyChanged ? `${count} changed result${count === 1 ? '' : 's'} for ${quoted(query)}` : `${results(count)} for ${quoted(query)}`;
  }
  return opened > 0 ? `${message}; details expanded in ${opened}` : message;
}
