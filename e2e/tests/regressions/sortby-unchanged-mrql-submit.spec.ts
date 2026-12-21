import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';

// Issue #241: submitting the MRQL bar without editing it rebuilt SortBy from
// the bar's ORDER BY, which had lost or reversed sorts the server applies: a
// case-variant key (gorilla/schema matches keys case-insensitively), a bare
// column (ascending, like SQL), and `id`, which had no MRQL mapping. The
// tests compare the order the list shows before and after the submit. Two
// notes share a name so the `id` tie-break decides their order (no API sets
// created_at, so a tie on it cannot be seeded).
test.describe('Unchanged MRQL submit keeps the list order', () => {
  let prefix: string;
  let ids: Record<'a' | 'b' | 'tie1' | 'tie2', number>;

  test.beforeAll(async ({ apiClient }) => {
    prefix = `sortkeep-${Date.now()}-${Math.random().toString(36).substring(2, 8)}`;
    ids = {
      a: (await apiClient.createNote({ name: `${prefix}-a` })).ID,
      b: (await apiClient.createNote({ name: `${prefix}-b` })).ID,
      tie1: (await apiClient.createNote({ name: `${prefix}-tie` })).ID,
      tie2: (await apiClient.createNote({ name: `${prefix}-tie` })).ID,
    };
  });

  async function shownOrder(page: Page): Promise<number[]> {
    const ours = new Set(Object.values(ids));
    const hrefs = await page.locator('article.note-card a[href^="/note?id="]')
      .evaluateAll((links) => links.map((link) => link.getAttribute('href') || ''));
    const order = hrefs.map((href) => Number(new URL(href, 'http://x').searchParams.get('id')))
      .filter((id) => ours.has(id));
    return [...new Set(order)];
  }

  async function submitUnchanged(page: Page) {
    // Answer completion with nothing so Enter submits instead of accepting a
    // suggestion (see e2e/tests/mrql/list-bar.spec.ts).
    await page.route('**/v1/mrql/complete', (route) => route.fulfill({
      status: 200, contentType: 'application/json', body: JSON.stringify({ suggestions: [] }),
    }));
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const before = page.url();
    await bar.press('Enter');
    await page.waitForURL((url) => url.toString() !== before);
  }

  const cases: Array<{ sort: string; order: (keyof typeof ids)[]; sortBy: string[] }> = [
    { sort: 'sortBy=name+desc&sortBy=id+desc', order: ['tie2', 'tie1', 'b', 'a'], sortBy: ['name desc', 'id desc'] },
    { sort: 'SortBy=name&SortBy=id', order: ['a', 'b', 'tie1', 'tie2'], sortBy: ['name asc', 'id asc'] },
    { sort: 'SortBy=name+desc&SortBy=id+asc', order: ['tie1', 'tie2', 'b', 'a'], sortBy: ['name desc', 'id asc'] },
  ];

  for (const { sort, order, sortBy } of cases) {
    test(sort, async ({ page }) => {
      const expected = order.map((key) => ids[key]);
      await page.goto(`/notes?${sort}&mrql=${encodeURIComponent(`name ~ "*${prefix}*"`)}`);
      expect(await shownOrder(page)).toEqual(expected);
      await expect(page.locator('.mrql-bar input[role="combobox"]')).toHaveValue(/ORDER BY/);

      await submitUnchanged(page);

      const url = new URL(page.url());
      expect([...url.searchParams.keys()].filter((key) => key.toLowerCase() === 'sortby'))
        .toEqual(sortBy.map(() => 'SortBy'));
      expect(url.searchParams.getAll('SortBy')).toEqual(sortBy);
      expect(await shownOrder(page)).toEqual(expected);
    });
  }
});
