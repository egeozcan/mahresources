import { test, expect } from '../fixtures/base.fixture';
import type { APIRequestContext, Page } from '@playwright/test';

// Other specs on the same worker leave runtime overrides behind; every test
// here starts from the startup defaults and leaves them that way.
async function resetAll(request: APIRequestContext) {
  const views = await (await request.get('/v1/admin/settings')).json();
  const reset = views.filter((v: any) => v.overridden).map((v: any) => v.key);
  if (reset.length) {
    const res = await request.put('/v1/admin/settings', { data: { values: {}, reset, reason: 'e2e cleanup' } });
    expect(res.ok()).toBeTruthy();
  }
}

async function search(page: Page, query: string) {
  await page.locator('#settings-search').fill(query);
  // Enter would move focus; wait for the settled step that names this query.
  await expect(page.locator('#settings-search-message')).toContainText(`“${query.trim()}”`);
}

const shown = (page: Page) => page.locator('[data-settings-item]:not([data-filtered-out])').evaluateAll(
  items => items.filter(item => (item as HTMLElement).offsetParent !== null).map(item => item.id || item.getAttribute('data-testid')));

async function aiLoaded(page: Page) {
  await expect(page.getByTestId('ai-mrql-profile').getByLabel('Provider', { exact: true })).toBeEnabled();
}

test.describe('/admin/settings find, filter and navigate', () => {
  test.beforeEach(async ({ request }) => resetAll(request));
  test.afterAll(async ({ request }) => resetAll(request));

  test('"timeout" narrows to the timeout settings and the AI models card', async ({ page }) => {
    await page.goto('/admin/settings');
    await aiLoaded(page);
    await search(page, 'timeout');
    await expect(page.locator('#settings-search-message')).toContainText('results for “timeout”');
    const ids = await shown(page);
    for (const id of ['row-remote_connect_timeout', 'row-remote_idle_timeout', 'row-remote_overall_timeout', 'row-mrql_query_timeout', 'ai-models']) {
      expect(ids).toContain(id);
    }
    expect(ids).not.toContain('row-max_upload_size');
    await expect(page.locator('#section-uploads')).toBeHidden();
    // Nav entries for sections with no results are hidden.
    const nav = page.getByRole('navigation', { name: 'Settings sections' });
    await expect(nav.getByRole('link', { name: /^Uploads & imports/ })).toBeHidden();
    await expect(nav.getByRole('link', { name: /^Downloads from URLs, 3 results/ })).toBeVisible();
  });

  test('"403" finds the User-Agent and opens its More detail; focus stays in search', async ({ page }) => {
    await page.goto('/admin/settings');
    // With a second word: the startup values are searched too, and the ports in
    // them are random, so 403 alone finds port 40312 as well.
    await search(page, 'answer 403');
    expect(await shown(page)).toEqual(['row-remote_user_agent']);
    await expect(page.locator('#row-remote_user_agent details[data-more-detail]')).toHaveAttribute('open', '');
    await expect(page.locator('#settings-search')).toBeFocused();
    await expect(page.locator('#settings-search-message')).toHaveText('1 result for “answer 403”; details expanded in 1');
  });

  test('"COALESCE" finds the similarity threshold through its More detail', async ({ page }) => {
    await page.goto('/admin/settings');
    await search(page, 'COALESCE');
    expect(await shown(page)).toEqual(['row-hash_similarity_threshold']);
    await expect(page.locator('#row-hash_similarity_threshold details[data-more-detail]')).toHaveAttribute('open', '');
    await expect(page.locator('#settings-search')).toBeFocused();
    // Clearing closes what search opened.
    await page.locator('#settings-search').fill('');
    await expect(page.locator('#row-hash_similarity_threshold details[data-more-detail]')).not.toHaveAttribute('open', '');
  });

  test('a hidden keyword finds a row without opening More detail; AI card details open for their own words', async ({ page }) => {
    await page.goto('/admin/settings');
    await aiLoaded(page);
    await search(page, 'forbidden');
    expect(await shown(page)).toEqual(['row-remote_user_agent']);
    await expect(page.locator('#row-remote_user_agent details[data-more-detail]')).not.toHaveAttribute('open', '');
    await expect(page.locator('#settings-search-message')).toHaveText('1 result for “forbidden”');
    await search(page, 'llama.cpp');
    expect(await shown(page)).toEqual(['ai-endpoint']);
    await expect(page.locator('#ai-endpoint details[data-more-detail]')).toHaveAttribute('open', '');
  });

  test('the plugin controls are found by their words', async ({ page }) => {
    await page.goto('/admin/settings');
    await aiLoaded(page);
    for (const query of ['requests from plugins', 'also over plain http', 'what this model can read']) {
      await search(page, query);
      expect(await shown(page), query).toEqual(['ai-models']);
    }
  });

  test('"upload size" needs both words and finds the size limits', async ({ page }) => {
    await page.goto('/admin/settings');
    await search(page, 'upload size');
    const ids = await shown(page);
    for (const id of ['row-max_upload_size', 'row-upload_widget_size_threshold', 'row-max_import_size']) expect(ids).toContain(id);
    expect(ids).not.toContain('row-upload_concurrency');
  });

  test('"provider key" shows the API keys card once AI has loaded', async ({ page }) => {
    await page.goto('/admin/settings');
    await aiLoaded(page);
    await search(page, 'provider key');
    expect(await shown(page)).toContain('ai-keys');
  });

  test('before the AI section loads, its cards are not counted', async ({ page }) => {
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/admin/settings', async route => {
      if (route.request().method() === 'GET') await gate;
      await route.continue();
    });
    await page.goto('/admin/settings');
    await search(page, 'provider key');
    await expect(page.locator('#settings-search-message')).toHaveText('No settings match “provider key”');
    await page.locator('#settings-search').press('Enter');
    await expect(page.locator('#settings-search')).toBeFocused();
    release();
    await expect(page.locator('#ai-keys')).toBeVisible();
    await expect(page.locator('#settings-search-message')).toContainText('for “provider key”');
    await expect(page.locator('#settings-search-message')).not.toContainText('No settings');
  });

  test('nonsense shows the empty state; Clear search restores everything and focuses search', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const total = (await (await request.get('/v1/admin/settings')).json()).filter((v: any) => v.group !== 'ai').length;
    await search(page, 'zzqqxx');
    const empty = page.getByTestId('settings-empty-state');
    await expect(empty).toContainText('No settings match “zzqqxx”');
    await empty.getByRole('button', { name: 'Clear search' }).click();
    await expect(page.locator('#settings-search')).toBeFocused();
    await expect(page.locator('#settings-search')).toHaveValue('');
    await expect(page.locator('[data-testid^="setting-row-"]:not([data-filtered-out])')).toHaveCount(total);
  });

  test('"Only changed" shows overridden rows only, and says so when there are none', async ({ page, request }) => {
    await page.goto('/admin/settings');
    await aiLoaded(page);
    await page.getByLabel('Only changed from default').check();
    await expect(page.locator('#settings-search-message')).toHaveText('No settings are changed from their startup default');
    await page.getByTestId('settings-empty-state').getByRole('button', { name: 'Show all settings' }).click();
    await expect(page.getByLabel('Only changed from default')).not.toBeChecked();
    await expect(page.locator('#settings-search')).toBeFocused();

    expect((await request.put('/v1/admin/settings/job_pin_limit', { data: { value: '7', reason: 'e2e' } })).ok()).toBeTruthy();
    expect((await request.put('/v1/admin/settings/ai_mrql_provider', { data: { value: 'openai', reason: 'e2e' } })).ok()).toBeTruthy();
    await page.reload();
    await aiLoaded(page);
    await expect(page.locator('#ai-models').getByText('Changed from default')).toBeVisible();
    await page.getByLabel('Only changed from default').check();
    await expect.poll(() => shown(page)).toEqual(['row-job_pin_limit', 'ai-models']);
    await expect(page.locator('#settings-search-message')).toHaveText('2 settings changed from their startup default');
  });

  test('nav click focuses the section heading below the sticky header', async ({ page }) => {
    await page.goto('/admin/settings');
    await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: /^Cleanup & retention/ }).click();
    const heading = page.locator('#section-retention-heading');
    await expect(heading).toBeFocused();
    await expect(page).toHaveURL(/#section-retention$/);
    const headerBottom = await page.locator('header.header').evaluate(el => el.getBoundingClientRect().bottom);
    const headingTop = await heading.evaluate(el => el.getBoundingClientRect().top);
    expect(headingTop).toBeGreaterThanOrEqual(headerBottom);
  });

  test('nav links are named by their visible label first', async ({ page }) => {
    await page.goto('/admin/settings');
    const link = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Uploads & imports, 5 settings' });
    await expect(link).toBeVisible();
  });

  test('a #row- deep link lands on that row', async ({ page }) => {
    await page.goto('/admin/settings#row-remote_idle_timeout');
    await expect(page.locator('#row-remote_idle_timeout')).toBeInViewport();
  });

  test('the link for a plugin without a provider lands on that form, on a phone too', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 800 });
    await page.goto('/admin/settings#ai-plugin');
    await expect(page.locator('#ai-plugin')).toBeFocused();
    await expect(page.locator('#ai-plugin-provider')).toBeEnabled();
    await expect(page.locator('#ai-plugin-provider')).toBeInViewport();
  });

  test('the rail stays in view while the list scrolls', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto('/admin/settings');
    await page.mouse.wheel(0, 3000);
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(2000);
    const top = await page.locator('#settings-search').evaluate(el => el.getBoundingClientRect().top);
    expect(top).toBeGreaterThan(30);
    expect(top).toBeLessThan(120);
  });

  test('at 1280x600 every nav link can be reached with Tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.goto('/admin/settings');
    await aiLoaded(page);
    const links = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link');
    const count = await links.count();
    await page.getByLabel('Only changed from default').focus();
    for (let i = 0; i < count; i++) {
      await page.keyboard.press('Tab');
      await expect(links.nth(i)).toBeFocused();
      await expect(links.nth(i)).toBeInViewport();
    }
  });

  test('saving a row during a search writes only that row\'s status', async ({ page }) => {
    await page.goto('/admin/settings');
    await search(page, 'pin');
    const before = await page.locator('#settings-search-message').textContent();
    const row = page.locator('#row-job_pin_limit');
    await row.locator('#setting-job_pin_limit').fill('9');
    await row.getByRole('button', { name: 'Save' }).click();
    await expect(row.getByRole('status')).toContainText('Saved at');
    await expect(page.locator('#settings-search-message')).toHaveText(before!);
  });
});

test.describe('/admin/settings findability of every key', () => {
  test('every setting is found by searching its key, and every runtime setting by its label', async ({ page, request }) => {
    test.setTimeout(240_000);
    await page.goto('/admin/settings');
    await aiLoaded(page);
    const views = await (await request.get('/v1/admin/settings')).json();
    for (const v of views) {
      await search(page, v.key);
      const ids = await shown(page);
      const expected = v.group === 'ai' ? null : `row-${v.key}`;
      if (expected) expect(ids, v.key).toContain(expected);
      else expect(ids.some(id => id?.startsWith('ai-')), v.key).toBe(true);
      if (v.group !== 'ai') {
        await search(page, v.label);
        expect(await shown(page), v.label).toContain(expected);
      }
    }
  });
});

test.describe('/admin/settings understandability', () => {
  test.beforeEach(async ({ request }) => resetAll(request));
  test.afterAll(async ({ request }) => resetAll(request));

  test('sizes read as GB, typed sizes echo, and "3GB" stores 3 GiB', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const row = page.locator('#row-max_upload_size');
    const hint = row.locator('#hint-max_upload_size');
    await expect(hint).toContainText('GB');
    await expect(hint).toContainText('1 KB = 1024 bytes here');
    expect(await hint.textContent()).not.toMatch(/\d{10}/);
    // The startup default is 2 GiB, so type 3 GB to make a change.
    await row.locator('#setting-max_upload_size').fill('3GB');
    await expect(hint).toContainText('= 3 GB (3,221,225,472 bytes)');
    await row.getByRole('button', { name: 'Save' }).click();
    await expect(row.getByRole('status')).toContainText('Saved at');
    const v = (await (await request.get('/v1/admin/settings')).json()).find((s: any) => s.key === 'max_upload_size');
    expect(v.current).toBe(3221225472);
    await expect(hint).toContainText('Current: 3 GB · Default (set at startup): 2 GB');
  });

  test('"7d" on export retention stores 168h', async ({ page, request }) => {
    await page.goto('/admin/settings');
    const row = page.locator('#row-export_retention');
    await row.locator('#setting-export_retention').fill('7d');
    await expect(row.locator('#hint-export_retention')).toContainText('= 7 days');
    await row.locator('#setting-export_retention').press('Enter');
    await expect(row.getByRole('status')).toContainText('Saved at');
    const v = (await (await request.get('/v1/admin/settings')).json()).find((s: any) => s.key === 'export_retention');
    expect(v.current).toBe(168 * 3600 * 1e9);
    await expect(row.locator('#setting-export_retention')).toHaveValue('7d');
  });

  test('zero meanings and flags read in words', async ({ page, request }) => {
    await page.goto('/admin/settings');
    await expect(page.locator('#hint-hash_ahash_threshold')).toContainText('0 = off');
    const row = page.locator('#row-docs_links_disabled');
    const box = row.getByRole('checkbox', { name: 'Hide documentation links' });
    await expect(box).not.toBeChecked();
    await expect(row.locator('#hint-docs_links_disabled')).toContainText('Current: Off');
    await box.focus();
    await page.keyboard.press('Space');
    await page.keyboard.press('Enter');
    await expect(row.getByRole('status')).toContainText('Saved at');
    let v = (await (await request.get('/v1/admin/settings')).json()).find((s: any) => s.key === 'docs_links_disabled');
    expect(v.current).toBe(1);
    await row.getByRole('button', { name: 'Reset' }).click();
    await expect(row.getByRole('status')).toContainText('Reset to the startup default');
    v = (await (await request.get('/v1/admin/settings')).json()).find((s: any) => s.key === 'docs_links_disabled');
    expect(v.overridden).toBe(false);
  });

  test('every runtime row has a summary and a More detail naming its key', async ({ page }) => {
    await page.goto('/admin/settings');
    const rows = page.locator('[data-testid^="setting-row-"]');
    const count = await rows.count();
    for (let i = 0; i < count; i++) {
      const row = rows.nth(i);
      const key = await row.getAttribute('data-setting-key');
      await expect(row.locator('p').first()).not.toBeEmpty();
      await expect(row.locator('details[data-more-detail] code').first()).toHaveText(key!);
    }
  });

  test('AI models card shows its startup default and per-field hints', async ({ page }) => {
    await page.goto('/admin/settings');
    await aiLoaded(page);
    const profile = page.getByTestId('ai-template-profile');
    await expect(profile.getByText(/^Default \(set at startup\): /).first()).toBeVisible();
    await search(page, 'call timeout');
    const advanced = page.locator('#ai-models details[data-advanced]');
    await expect(advanced.first()).toHaveAttribute('open', '');
    await expect(advanced.nth(1)).toHaveAttribute('open', '');
    await profile.locator('#ai-template-timeout').fill('60s');
    await expect(profile.locator('#ai-template-timeout-hint')).toContainText('= 1 minute');
    await expect(profile.locator('#ai-template-timeout-hint')).toContainText('Default (set at startup):');
  });
});

test.describe('/admin/settings keyboard only', () => {
  test.beforeEach(async ({ request }) => resetAll(request));
  test.afterAll(async ({ request }) => resetAll(request));

  test('skip, search, jump, edit, save and reset without a mouse', async ({ page, request }) => {
    await page.goto('/admin/settings');
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Skip to main content' })).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Skip to settings search' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#settings-search')).toBeFocused();
    await page.keyboard.type('idle');
    // No wait: Enter runs the pending search step first.
    await page.keyboard.press('Enter');
    const value = page.locator('#setting-remote_idle_timeout');
    await expect(value).toBeFocused();
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.type('2m');
    // After an edit the Reason box appears after the value: value -> Reason -> Save.
    const reason = page.locator('#row-remote_idle_timeout').getByPlaceholder('Reason (optional)');
    await expect(reason).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(page.locator('#row-remote_idle_timeout').getByPlaceholder('Reason (optional)')).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Enter');
    const row = page.locator('#row-remote_idle_timeout');
    await expect(row.getByRole('status')).toContainText('Saved at');
    const v = (await (await request.get('/v1/admin/settings')).json()).find((s: any) => s.key === 'remote_idle_timeout');
    expect(v.current).toBe(120e9);
    await row.getByRole('button', { name: 'Reset' }).focus();
    await page.keyboard.press('Enter');
    await expect(row.getByRole('status')).toContainText('Reset to the startup default');
    await expect(value).toBeFocused();
  });

  test('Jump to first result is reachable with Tab after typing', async ({ page }) => {
    await page.goto('/admin/settings');
    await page.locator('#settings-search').focus();
    await page.keyboard.type('idle');
    await expect(page.locator('#settings-search-message')).toContainText('1 result');
    await page.keyboard.press('Tab');
    const jump = page.getByRole('link', { name: 'Jump to first result' });
    await expect(jump).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#setting-remote_idle_timeout')).toBeFocused();
  });

  test('Escape clears the search and says so', async ({ page }) => {
    await page.goto('/admin/settings');
    await page.locator('#settings-search').fill('timeout');
    await page.locator('#settings-search').press('Escape');
    await expect(page.locator('#settings-search')).toHaveValue('');
    await expect(page.locator('#settings-search')).toBeFocused();
    await expect(page.locator('#settings-search-message')).toHaveText('Showing all settings');
  });

  test('Enter on a nav link focuses the section heading; Skip to settings list reaches the first section', async ({ page }) => {
    await page.goto('/admin/settings');
    await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: /^Queries \(MRQL\)/ }).focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('#section-queries-heading')).toBeFocused();
    await page.goto('/admin/settings');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Skip to settings list' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#section-uploads-heading')).toBeFocused();
  });

  test('the last row\'s Save is not hidden behind anything when tabbed to', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto('/admin/settings');
    const save = page.locator('#row-docs_links_disabled').getByRole('button', { name: 'Save' });
    await save.focus();
    await expect(save).toBeInViewport();
    const headerBottom = await page.locator('header.header').evaluate(el => el.getBoundingClientRect().bottom);
    const box = (await save.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(headerBottom);
    expect(box.y + box.height).toBeLessThanOrEqual(720);
  });
});

test.describe('/admin/settings small screens', () => {
  test('at 320px wide nothing in the rail or rows runs off screen', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await page.goto('/admin/settings');
    const overflow = await page.evaluate(() => {
      const width = window.innerWidth;
      const els = [
        document.getElementById('settings-search'),
        ...document.querySelectorAll('[aria-controls="settings-nav-list"]'),
        ...document.querySelectorAll('[data-testid^="setting-row-"] label, [data-testid^="setting-row-"] input:first-of-type, [data-testid^="setting-row-"] button[type=submit]'),
      ];
      return els.filter(el => el && (el as HTMLElement).offsetParent !== null && el.getBoundingClientRect().right > width + 0.5)
        .map(el => (el as HTMLElement).id || el?.textContent?.trim());
    });
    expect(overflow).toEqual([]);
  });

  test('at 390px the Sections toggle opens the nav and targets are at least 24px', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/admin/settings');
    const list = page.locator('#settings-nav-list');
    await expect(list).toBeHidden();
    const toggle = page.getByRole('button', { name: /^Sections \(\d+\)$/ });
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(list).toBeVisible();
    const small = await page.evaluate(() => {
      const els = [
        ...document.querySelectorAll('#settings-nav-list a'),
        ...document.querySelectorAll('[data-testid^="setting-row-"] input[type=checkbox]'),
        ...document.querySelectorAll('[data-testid^="setting-row-"] button'),
        ...document.querySelectorAll('[data-testid^="setting-row-"] summary'),
      ];
      return els.filter(el => (el as HTMLElement).offsetParent !== null)
        .map(el => el.getBoundingClientRect())
        .filter(r => r.width < 24 || r.height < 24).length;
    });
    expect(small).toBe(0);
    // "Back to sections" opens the nav and focuses its first link.
    await toggle.click();
    await expect(list).toBeHidden();
    await page.locator('#section-jobs').getByRole('link', { name: 'Back to sections' }).click();
    await expect(list).toBeVisible();
    await expect(list.getByRole('link').first()).toBeFocused();
  });
});
