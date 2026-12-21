import { afterEach, describe, expect, test, vi } from 'vitest';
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

// Issue #241: the widget must read SortBy the way the server decodes it.
describe('multiSort follows server SortBy decoding', () => {
  function initFrom(search: string) {
    vi.stubGlobal('window', { location: { search } });
    const w = widget();
    w.init();
    return w.sortColumns;
  }

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test('a bare column sorts ascending, like SQL', () => {
    expect(widget().parseSort('name')).toEqual({ column: 'name', direction: 'asc', metaKey: '' });
    expect(widget().parseSort("meta->>'score'")).toEqual({ column: '__meta__', direction: 'asc', metaKey: 'score' });
  });

  // gorilla/schema matches query keys case-insensitively.
  test('reads a case-variant key', () => {
    expect(initFrom('?sortBy=name+asc')).toEqual([{ column: 'name', direction: 'asc', metaKey: '' }]);
    expect(initFrom('?SORTBY=name')).toEqual([{ column: 'name', direction: 'asc', metaKey: '' }]);
  });

  // The list is not sorted by these, so the widget must not turn them into a
  // sort the next submit applies.
  test('ignores values the server does not apply', () => {
    expect(initFrom('?SortBy=name++asc&SortBy=name%C2%A0asc&SortBy=name+ASC&SortBy=id+asc'))
      .toEqual([{ column: 'id', direction: 'asc', metaKey: '' }]);
  });

  test('keeps the tag usage-count forms TagQuery accepts', () => {
    expect(initFrom('?SortBy=most_used_note+DESC')).toEqual([{ column: 'most_used_note', direction: 'DESC', metaKey: '' }]);
  });

  test('a bare tag usage count sorts descending, like TagQuery', () => {
    expect(widget().parseSort('most_used_resource')).toEqual({ column: 'most_used_resource', direction: 'desc', metaKey: '' });
  });
});
