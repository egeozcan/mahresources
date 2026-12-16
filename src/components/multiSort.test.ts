import { describe, expect, test } from 'vitest';
import { multiSort } from './multiSort.js';

function widget() {
  return multiSort({ availableColumns: [{ Name: 'Created', Value: 'created_at' }], name: 'SortBy' });
}

describe('multiSort.parseSort', () => {
  // The server accepts both arrows (SortColumnMatcher in models/database_scopes/db_utils.go),
  // so a URL written by hand or by a template with meta->'key' must show as a custom property.
  test.each([
    ["meta->>'score' desc", 'desc'],
    ["meta->'score' desc", 'desc'],
    ["meta->'score' asc", 'asc'],
  ])('reads %s as a custom property sort', (value, direction) => {
    expect(widget().parseSort(value)).toEqual({ column: '__meta__', direction, metaKey: 'score' });
  });

  test('reads a plain column', () => {
    expect(widget().parseSort('created_at asc')).toEqual({ column: 'created_at', direction: 'asc', metaKey: '' });
  });
});
