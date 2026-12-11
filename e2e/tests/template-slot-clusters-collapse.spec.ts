/**
 * The slot clusters in the Templates section of the category, resource
 * category and note type editors are disclosures, closed on load. A cluster
 * opens on its summary, and a fill from outside it (a preset, a copy, a bundle
 * import, a revision load) opens the first three clusters it wrote, in page
 * order, and names every slot it wrote in its status line, so a thirteen-slot
 * fill does not rebuild the whole page. The Reuse a template panel above them
 * is a disclosure too: open on create pages, closed on edit pages, and it opens
 * by itself when a revision load reports into it.
 */
import { test, expect } from '../fixtures/base.fixture';

for (const path of ['/category/new', '/resourceCategory/new', '/noteType/new']) {
  test(`${path}: every slot cluster is collapsed until its summary is clicked`, async ({ page }) => {
    await page.goto(path);
    const clusters = page.locator('[data-template-cluster]');
    expect(await clusters.count()).toBeGreaterThan(8);
    for (const cluster of await clusters.all()) {
      const slot = await cluster.getAttribute('data-template-cluster');
      await expect(cluster, `${slot} is a closed disclosure`).toHaveJSProperty('open', false);
      await expect(cluster.locator('> summary')).toBeVisible();
      await expect(cluster.locator(`input[name="${slot}"]`).locator('..')).toBeHidden();
    }

    const header = page.locator('[data-template-cluster="CustomHeader"]');
    await header.locator('> summary').click();
    await expect(header).toHaveJSProperty('open', true);
    await expect(header.locator('.cm-content[aria-label="Custom Header"]')).toBeVisible();
    // The others stay closed.
    await expect(page.locator('[data-template-cluster="CustomSidebar"]')).toHaveJSProperty('open', false);
  });
}

test('applying a preset opens at most the first three clusters it filled, in page order, and names them all', async ({ page }) => {
  await page.goto('/category/new');
  // The reuse panel is open on a create page.
  await expect.poll(async () => page.locator('#tb-preset option').count(), { timeout: 20_000 })
    .toBeGreaterThan(1);
  await page.locator('#tb-preset').selectOption({ index: 1 });
  await page.getByTestId('tb-apply-preset').click();

  await expect.poll(async () => page.locator('input[name="CustomHeader"], input[name="CustomSidebar"], input[name="CustomSummary"]')
    .evaluateAll((inputs) => inputs.some((i) => (i as HTMLInputElement).value !== ''))).toBe(true);

  const states = await page.locator('[data-template-cluster]').evaluateAll((clusters) =>
    clusters.map((c) => {
      const slot = c.getAttribute('data-template-cluster')!;
      const value = (n: string) => (c.querySelector(`input[name="${n}"]`) as HTMLInputElement | null)?.value ?? '';
      return { slot, filled: value(slot) !== '' || value(`${slot}CSS`) !== '', open: (c as HTMLDetailsElement).open };
    }),
  );
  const filled = states.filter((s) => s.filled);
  expect(filled.length, 'the preset filled several slots').toBeGreaterThan(0);
  const expectedOpen = filled.slice(0, 3).map((s) => s.slot);
  expect(states.filter((s) => s.open).map((s) => s.slot), 'only the first three filled clusters, in page order').toEqual(expectedOpen);
  expect(states.some((s) => !s.filled), 'the preset left at least one slot empty').toBe(true);
  // The reuse panel's line names every slot it wrote, not only the ones it opened.
  const labels = await page.locator('[data-template-cluster]').evaluateAll((els, slots) =>
    els.filter((el) => slots.includes(el.getAttribute('data-template-cluster')!)).map((el) => el.getAttribute('data-template-label')!), filled.map((s) => s.slot));
  const joined = labels.length === 1 ? labels[0] : `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}`;
  await expect(page.getByTestId('template-bundle-reuse-status')).toHaveText(`Filled ${joined}. Press Save to keep ${labels.length === 1 ? 'it' : 'them'}.`);
});

for (const path of ['/category/new', '/resourceCategory/new', '/noteType/new']) {
  test(`${path}: the Reuse a template panel starts open, where starting from something matters most`, async ({ page }) => {
    await page.goto(path);
    const panel = page.getByTestId('template-bundle-tools');
    await expect(panel).toHaveJSProperty('open', true);
    await expect(panel.locator('> summary')).toHaveText('Preset, copy or bundle file');
    await expect(page.locator('#tb-preset')).toBeVisible();
  });
}

test('an edit page keeps the Reuse a template panel collapsed until its summary is clicked', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Collapse Edit ${Date.now()}`, undefined, { CustomHeader: '<p>one</p>' });
  await page.goto(`/category/edit?id=${cat.ID}`);
  const panel = page.getByTestId('template-bundle-tools');
  await expect(panel).toHaveJSProperty('open', false);
  await expect(page.locator('#tb-preset')).toBeHidden();
  await panel.locator('> summary').click();
  await expect(panel).toHaveJSProperty('open', true);
  await expect(page.locator('#tb-preset')).toBeVisible();
});

test('a revision loaded from a link opens the Reuse a template panel and focuses its notice', async ({ page, apiClient }) => {
  const name = `Collapse Rev ${Date.now()}`;
  const cat = await apiClient.createCategory(name, undefined, { CustomHeader: '<p>one</p>' });
  const resp = await page.request.post('/v1/category', { form: { ID: String(cat.ID), name, CustomHeader: '<p>two</p>' } });
  expect(resp.ok()).toBeTruthy();

  await page.goto(`/category/edit?id=${cat.ID}&loadRevision=1`);
  const notice = page.getByTestId('revision-load-notice');
  await expect(notice).toContainText('Loaded revision #1');
  await expect(page.getByTestId('template-bundle-tools')).toHaveJSProperty('open', true);
  await expect(notice).toBeVisible();
  await expect(notice).toBeFocused();
});
