/**
 * Structured plugin pages: the Plugins dropdown and its mobile copy, the header
 * and page strip on every plugin page, the generated plugin home, the
 * /plugins directory, the not-found states and the lifecycle.
 *
 * The fixtures are e2e/test-plugins/test-pages (label "Test Pages", seven
 * entries) and test-pages-lite (no label, generated home). They are enabled in
 * beforeEach and the enabled-state of every plugin is restored in afterEach.
 */
import { test, expect } from '../../fixtures/base.fixture';
import type { Page, Locator } from '@playwright/test';
import {
  NAV_PLUGINS,
  TEST_PAGES_ENTRIES,
  enablePlugins,
  restorePlugins,
  type PluginStateSnapshot,
} from '../../helpers/plugin-pages';

const QUOTE_TITLE = `Beta Quote' "<b>`;

let before: PluginStateSnapshot | undefined;

test.beforeEach(async ({ apiClient }) => {
  before = await enablePlugins(apiClient, NAV_PLUGINS);
});

test.afterEach(async ({ apiClient }) => {
  await restorePlugins(apiClient, before);
});

function desktopPlugins(page: Page) {
  const button = page.locator('.navbar-links').getByRole('button', { name: /^Plugins/ });
  const panel = page.locator('.navbar-links #plugins-nav-panel');
  return { button, panel };
}

async function openDesktopPlugins(page: Page) {
  const { button, panel } = desktopPlugins(page);
  await button.click();
  await expect(panel).toBeVisible();
  return { button, panel };
}

async function openMobilePanel(page: Page) {
  await page.getByRole('button', { name: 'Toggle menu' }).click();
  const panel = page.locator('#navbar-mobile-panel');
  await expect(panel).toBeVisible();
  return panel;
}

function breadcrumbNames(page: Page): Promise<string[]> {
  return page
    .getByRole('navigation', { name: 'Breadcrumb' })
    .locator('li')
    .evaluateAll((items) => items.slice(1).map((li) => (li.textContent || '').replace(/\s+/g, ' ').trim()));
}

function strip(page: Page): Locator {
  return page.getByRole('navigation', { name: 'Test Pages pages' });
}

async function groupLabels(scope: Locator): Promise<string[]> {
  return scope.locator('[role="group"] .navbar-dropdown-heading').allTextContents();
}

test.describe('Plugins dropdown', () => {
  test('groups pages under each plugin label, in order, without context pages or docs', async ({ page }) => {
    await page.goto('/notes');
    const { button, panel } = await openDesktopPlugins(page);

    await expect(button).toHaveAttribute('aria-expanded', 'true');
    await expect(button).toHaveAttribute('aria-controls', 'plugins-nav-panel');
    await expect(button).not.toHaveAttribute('aria-haspopup', /.*/);

    const labels = await groupLabels(panel);
    const sorted = [...labels].sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()) || a.localeCompare(b));
    expect(labels).toEqual(sorted);
    expect(labels).toContain('Test Pages');
    expect(labels).toContain('Project Management');
    expect(labels).toContain('test-banner');
    expect(labels).toContain('test-pages-lite');

    const group = panel.getByRole('group', { name: 'Test Pages' });
    const links = group.getByRole('link');
    await expect(links).toHaveText(TEST_PAGES_ENTRIES.map((e) => e.title));
    const hrefs = await links.evaluateAll((as) => as.map((a) => a.getAttribute('href')));
    expect(hrefs).toEqual(TEST_PAGES_ENTRIES.map((e) => e.url));

    // Context pages and the generated documentation never appear.
    await expect(panel.locator('a[href="/plugins/test-pages/item"]')).toHaveCount(0);
    await expect(panel.locator('a[href="/plugins/test-pages/reports/monthly/detail"]')).toHaveCount(0);
    await expect(panel.locator('a[href$="/docs"]')).toHaveCount(0);
    await expect(panel.getByRole('link', { name: 'Documentation' })).toHaveCount(0);

    await expect(panel.getByRole('link', { name: 'All plugin pages' })).toHaveAttribute('href', '/plugins');
    await expect(panel.getByRole('link', { name: 'Manage Plugins' })).toBeVisible();
  });

  test('legacy mah.menu links of test-banner sit under a "test-banner" section', async ({ page }) => {
    await page.goto('/notes');
    const { panel } = await openDesktopPlugins(page);
    const group = panel.getByRole('group', { name: 'test-banner', exact: true });
    await expect(group.getByRole('link')).toHaveText(['Test Page', 'Echo Query', 'Show Settings']);
    await expect(group.locator('a[href="/plugins/test-banner/test-page"]')).toBeVisible();
  });

  test('marks the current page in the dropdown', async ({ page }) => {
    await page.goto('/plugins/test-pages/alpha');
    const { panel } = await openDesktopPlugins(page);
    const current = panel.locator('a[aria-current="page"]');
    await expect(current).toHaveCount(1);
    await expect(current).toHaveText('Alpha');
    await expect(desktopPlugins(page).button).toHaveClass(/navbar-link--active/);
  });

  test('the mobile panel groups the same pages and keeps ids unique', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/notes');
    const panel = await openMobilePanel(page);
    const group = panel.getByRole('group', { name: 'Test Pages' });
    await expect(group.getByRole('link')).toHaveText(TEST_PAGES_ENTRIES.map((e) => e.title));
    await expect(panel.getByRole('link', { name: 'All plugin pages' })).toBeVisible();

    const duplicates = await page.evaluate(() => {
      const seen = new Map<string, number>();
      document.querySelectorAll('[id]').forEach((el) => seen.set(el.id, (seen.get(el.id) || 0) + 1));
      return [...seen.entries()].filter(([, n]) => n > 1).map(([id]) => id);
    });
    expect(duplicates).toEqual([]);
    await expect(page.locator('#plugin-nav-mobile-group-test-pages')).toHaveCount(1);
    await expect(page.locator('#plugin-nav-group-test-pages')).toHaveCount(1);
  });

  test('aria snapshot of the open dropdown group', async ({ page }) => {
    await page.goto('/plugins/test-pages/alpha');
    const { button, panel } = await openDesktopPlugins(page);
    await expect(button).toMatchAriaSnapshot(`- button "Plugins" [expanded]`);
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toMatchAriaSnapshot(`
      - group "Test Pages":
        - list:
          - listitem:
            - link "Overview"
          - listitem:
            - link "Legacy"
          - listitem:
            - link ${JSON.stringify(QUOTE_TITLE)}
          - listitem:
            - link "Alpha"
          - listitem:
            - link "Reports"
          - listitem:
            - link "Monthly reports"
    `);
    await expect(panel.locator('a[aria-current="page"]')).toHaveText('Alpha');
  });

  test('aria snapshot of the mobile Plugins section', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/notes');
    const panel = await openMobilePanel(page);
    await expect(panel.getByRole('group', { name: 'test-pages-lite' })).toMatchAriaSnapshot(`
      - group "test-pages-lite":
        - list:
          - listitem:
            - link "One"
          - listitem:
            - link "Two"
    `);
  });
});

test.describe('Two clicks from anywhere', () => {
  async function collectDropdownLinks(page: Page): Promise<{ href: string; text: string }[]> {
    await page.goto('/notes');
    const { panel } = await openDesktopPlugins(page);
    return panel
      .locator('[role="group"] a')
      .evaluateAll((as) => as.map((a) => ({ href: a.getAttribute('href') || '', text: (a.textContent || '').trim() })));
  }

  test('desktop: every dropdown link opens its page with the entry text as the h1', async ({ page }) => {
    test.setTimeout(240_000);
    const links = await collectDropdownLinks(page);
    expect(links.length).toBeGreaterThan(12);
    for (const link of links) {
      await page.goto('/notes');
      const { panel } = await openDesktopPlugins(page);
      const [response] = await Promise.all([
        page.waitForResponse((r) => r.request().resourceType() === 'document' && new URL(r.url()).pathname === link.href),
        panel.locator(`a[href="${link.href}"]`).first().click(),
      ]);
      expect(response.status(), link.href).toBe(200);
      await expect(page.locator('#page-title'), link.href).toHaveText(link.text);
    }
  });

  test('mobile: hamburger, then every link', async ({ page }) => {
    test.setTimeout(240_000);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/notes');
    const panel0 = await openMobilePanel(page);
    const links = await panel0
      .locator('[role="group"] a')
      .evaluateAll((as) => as.map((a) => ({ href: a.getAttribute('href') || '', text: (a.textContent || '').trim() })));
    expect(links.length).toBeGreaterThan(12);
    for (const link of links) {
      await page.goto('/notes');
      const panel = await openMobilePanel(page);
      const target = panel.locator(`a[href="${link.href}"]`).first();
      await target.scrollIntoViewIfNeeded();
      const [response] = await Promise.all([
        page.waitForResponse((r) => r.request().resourceType() === 'document' && new URL(r.url()).pathname === link.href),
        target.click(),
      ]);
      expect(response.status(), link.href).toBe(200);
      await expect(page.locator('#page-title'), link.href).toHaveText(link.text);
    }
  });

  test('documentation is two clicks away through the strip', async ({ page }) => {
    await page.goto('/notes');
    const { panel } = await openDesktopPlugins(page);
    await panel.getByRole('group', { name: 'Test Pages' }).getByRole('link', { name: 'Alpha' }).click();
    const docsLink = strip(page).getByRole('link', { name: 'Documentation' });
    const [response] = await Promise.all([
      page.waitForResponse((r) => r.request().resourceType() === 'document' && new URL(r.url()).pathname === '/plugins/test-pages/docs'),
      docsLink.click(),
    ]);
    expect(response.status()).toBe(200);
    await expect(page.locator('#page-title')).toHaveText('Documentation');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Documentation');
  });

  test('mobile at 390x640: the last link of the last section can be reached by scrolling the panel', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 640 });
    await page.goto('/notes');
    const panel = await openMobilePanel(page);
    const last = panel.getByRole('link', { name: 'All plugin pages' });
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport();
    await Promise.all([page.waitForURL('**/plugins'), last.click()]);
    await expect(page.locator('#page-title')).toHaveText('Plugins');
  });
});

test.describe('Header and strip', () => {
  test('a listed page: breadcrumb, h1, description, current strip entry, tab title', async ({ page }) => {
    await page.goto('/plugins/test-pages/alpha');
    await expect(page.locator('#page-title')).toHaveText('Alpha');
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages', 'Alpha']);
    await expect(page.getByTestId('plugin-page-description')).toHaveText('The first listed page.');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Alpha');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveCount(1);
    await expect(strip(page).getByRole('link')).toHaveText([
      'Overview',
      'Legacy',
      QUOTE_TITLE,
      'Alpha',
      'Reports',
      'Monthly reports',
      'Documentation',
    ]);
    await expect(page).toHaveTitle(/^Alpha · Test Pages( - .*)?$/);
    await expect(page.locator('head title')).toHaveCount(1);
  });

  test('reports and reports/monthly are each current only on their own path', async ({ page }) => {
    await page.goto('/plugins/test-pages/reports');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Reports');
    await page.goto('/plugins/test-pages/reports/monthly');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Monthly reports');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveCount(1);
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages', 'Monthly reports']);
  });

  test('a context page with a default parent shows the parent crumb and marks it current', async ({ page }) => {
    await page.goto('/plugins/test-pages/reports/monthly/detail');
    await expect(page.locator('#page-title')).toHaveText('Monthly detail');
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages', 'Monthly reports', 'Monthly detail']);
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Monthly reports');
    await expect(strip(page).getByRole('link', { name: 'Monthly detail' })).toHaveCount(0);
  });

  test('a context page with an explicit parent is reached by its link', async ({ page }) => {
    await page.goto('/plugins/test-pages/alpha');
    await page.getByTestId('tp-item-link').click();
    await expect(page).toHaveURL(/\/plugins\/test-pages\/item\?id=1$/);
    await expect(page.locator('#page-title')).toHaveText('Item detail');
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages', 'Alpha', 'Item detail']);
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Alpha');
    await expect(page.getByTestId('tp-content')).toContainText('Item 1');
  });

  test('a generated docs item marks Documentation current', async ({ page }) => {
    await page.goto('/plugins/test-pages/docs');
    await expect(page.locator('#page-title')).toHaveText('Documentation');
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Documentation');
    const item = page.locator('#main-content a[href^="/plugins/test-pages/docs/"]').first();
    const href = await item.getAttribute('href');
    expect(href).toBeTruthy();
    await item.click();
    await expect(page).toHaveURL(new RegExp(`${href}$`));
    expect(await breadcrumbNames(page)).toEqual(expect.arrayContaining(['Plugins', 'Test Pages', 'Documentation']));
    await expect(strip(page).locator('a[aria-current="page"]')).toHaveText('Documentation');
  });

  test('the registered index page is the home and is current at both addresses', async ({ page }) => {
    for (const path of ['/plugins/test-pages', '/plugins/test-pages/', '/plugins/test-pages/index']) {
      await page.goto(path);
      await expect(page.locator('#page-title'), path).toHaveText('Overview');
      // The home has the label as its current crumb; /index is the page itself.
      expect(await breadcrumbNames(page), path).toEqual(
        path.endsWith('/index') ? ['Plugins', 'Test Pages', 'Overview'] : ['Plugins', 'Test Pages'],
      );
      await expect(strip(page).locator('a[aria-current="page"]'), path).toHaveText('Overview');
      await expect(page.getByTestId('tp-content'), path).toContainText('The plugin index page.');
    }
  });

  test('clicking a strip entry navigates', async ({ page }) => {
    await page.goto('/plugins/test-pages/alpha');
    await strip(page).getByRole('link', { name: 'Reports', exact: true }).click();
    await expect(page).toHaveURL(/\/plugins\/test-pages\/reports$/);
    await expect(page.locator('#page-title')).toHaveText('Reports');
  });

  test('a single listed page shows its description and no strip', async ({ page }) => {
    // test-banner has three links and no descriptions; ketchup has one titled
    // page and no docs, so its page has a description and no strip.
    await page.goto('/plugins/ketchup/edit');
    await expect(page.locator('#page-title')).toHaveText('Image editor');
    await expect(page.getByTestId('plugin-page-description')).toContainText('Draw a new image');
    await expect(page.getByRole('navigation', { name: 'Ketchup pages' })).toHaveCount(0);
  });

  test('skip link lands inside the content, past the header and the strip', async ({ page }) => {
    await page.goto('/plugins/test-pages/alpha');
    await page.keyboard.press('Tab');
    const skip = page.getByRole('link', { name: 'Skip to main content' });
    await expect(skip).toBeFocused();
    await page.keyboard.press('Enter');
    await page.keyboard.press('Tab');
    const inMain = await page.evaluate(() => {
      const main = document.getElementById('main-content');
      const active = document.activeElement;
      const stripEl = document.querySelector('.plugin-page-nav');
      return !!main && !!active && main.contains(active) && !(stripEl && stripEl.contains(active));
    });
    expect(inMain).toBe(true);
  });
});

test.describe('Plugin home and directory', () => {
  test('the generated home of test-pages-lite', async ({ page }) => {
    const response = await page.goto('/plugins/test-pages-lite');
    expect(response?.status()).toBe(200);
    await expect(page.locator('#page-title')).toHaveText('test-pages-lite');
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'test-pages-lite']);
    await expect(page.getByTestId('plugin-page-description')).toHaveText('Fixture plugin without an index page');
    await expect(page.getByTestId('plugin-home').getByRole('heading', { level: 3 })).toHaveText(['One', 'Two']);
    // The slash form is the same page.
    const slash = await page.goto('/plugins/test-pages-lite/');
    expect(slash?.status()).toBe(200);
    await expect(page.getByTestId('plugin-home')).toBeVisible();
  });

  test('Documentation appears once on the home, as its own section', async ({ page }) => {
    await page.goto('/plugins/test-pages-lite');
    const home = page.getByTestId('plugin-home');
    await expect(home.getByRole('heading', { level: 3 })).toHaveText(['One', 'Two']);
    await expect(home.getByRole('link', { name: 'Documentation' })).toHaveCount(1);
    await expect(home.getByRole('heading', { level: 2, name: 'Documentation' })).toHaveCount(1);
  });

  test('aria snapshot of the home heading tree', async ({ page }) => {
    await page.goto('/plugins/test-pages-lite');
    await expect(page.locator('main, #main-content').first().locator('[data-testid="plugin-home"]')).toMatchAriaSnapshot(`
      - heading "Pages" [level=2]
      - list:
        - listitem:
          - heading "One" [level=3]:
            - link "One"
          - paragraph: First lite page.
        - listitem:
          - heading "Two" [level=3]:
            - link "Two"
          - paragraph: Second lite page.
      - region "Documentation":
        - heading "Documentation" [level=2]:
          - link "Documentation"
    `);
    const headings = await page.locator('h1, h2, h3').evaluateAll((hs) => hs.map((h) => `${h.tagName} ${(h.textContent || '').trim()}`));
    const own = headings.filter((h) => !/Filters and details/.test(h));
    const order = ['H1 test-pages-lite', 'H2 Pages', 'H3 One', 'H3 Two', 'H2 Documentation'];
    const indexes = order.map((h) => own.indexOf(h));
    expect(indexes.every((i) => i >= 0)).toBe(true);
    expect([...indexes].sort((a, b) => a - b)).toEqual(indexes);
  });

  test('the directory lists reachable plugins with their entries', async ({ page }) => {
    const response = await page.goto('/plugins');
    expect(response?.status()).toBe(200);
    await expect(page.locator('#page-title')).toHaveText('Plugins');
    expect(await breadcrumbNames(page)).toEqual(['Plugins']);
    const section = page.getByTestId('plugin-directory').locator('section', { hasText: 'Fixture plugin with several structured pages' });
    await expect(section.getByRole('heading', { level: 2 }).getByRole('link', { name: 'Test Pages' })).toHaveAttribute('href', '/plugins/test-pages');
    await expect(section.getByRole('link', { name: 'Alpha' })).toHaveAttribute('href', '/plugins/test-pages/alpha');
    await expect(page.getByRole('link', { name: 'Manage plugins' }).first()).toBeVisible();

    const json = await (await page.request.get('/plugins.json', { headers: { Accept: 'application/json' } })).json();
    const names = json.pluginDirectory.map((g: any) => g.name);
    expect(names).toContain('test-pages');
    const g = json.pluginDirectory.find((x: any) => x.name === 'test-pages');
    expect(g.label).toBe('Test Pages');
    expect(g.homeUrl).toBe('/plugins/test-pages');
    expect(g.entries[0]).toEqual(expect.objectContaining({ title: 'Overview', url: '/plugins/test-pages' }));

    const body = await page.request.get('/plugins.body');
    expect(body.status()).toBe(200);
  });

  test('/plugins/ redirects to /plugins', async ({ page }) => {
    await page.goto('/plugins/');
    await expect(page).toHaveURL(/\/plugins$/);
  });
});

test.describe('Not found and errors', () => {
  test('an unknown page of a plugin is a 404 inside the chrome', async ({ page }) => {
    const response = await page.goto('/plugins/test-pages/nope');
    expect(response?.status()).toBe(404);
    await expect(page.locator('#page-title')).toHaveText('Page not found');
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages']);
    const notFound = page.getByTestId('plugin-not-found');
    await expect(notFound).toContainText('nope');
    await expect(notFound.getByRole('link', { name: 'Alpha' })).toBeVisible();
    await expect(page.locator('.navbar-links')).toBeVisible();
  });

  test('an unknown plugin is a 404 with a link to /plugins', async ({ page }) => {
    const response = await page.goto('/plugins/no-such-plugin/anything');
    expect(response?.status()).toBe(404);
    await expect(page.locator('#page-title')).toHaveText('Page not found');
    await expect(page.getByTestId('plugin-not-found').getByRole('link', { name: 'Browse plugin pages' })).toHaveAttribute('href', '/plugins');
  });

  test('the JSON form carries pluginError and the same status', async ({ page }) => {
    const res = await page.request.get('/plugins/test-pages/nope', { headers: { Accept: 'application/json' } });
    expect(res.status()).toBe(404);
    expect((await res.json()).pluginError).toBe('Page not found');
  });

  test('a handler error keeps 200 and shows the alert inside the chrome', async ({ page }) => {
    const response = await page.goto('/plugins/test-pages/broken');
    expect(response?.status()).toBe(200);
    await expect(page.locator('#page-title')).toHaveText('Broken');
    await expect(page.getByRole('alert')).toContainText('Plugin Error');
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages', 'Broken']);
  });
});

test.describe('Escaping', () => {
  test('a title with markup characters is shown as literal text everywhere', async ({ page }) => {
    let dialogs = 0;
    page.on('dialog', async (d) => {
      dialogs++;
      await d.dismiss();
    });
    await page.goto('/plugins/test-pages/beta');
    await expect(page.locator('#page-title')).toHaveText(QUOTE_TITLE);
    expect(await page.title()).toMatch(new RegExp(`^${QUOTE_TITLE.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')} · Test Pages( - .*)?$`));
    await expect(strip(page).getByRole('link', { name: QUOTE_TITLE })).toBeVisible();
    expect(await breadcrumbNames(page)).toEqual(['Plugins', 'Test Pages', QUOTE_TITLE]);
    const { panel } = await openDesktopPlugins(page);
    await expect(panel.getByRole('link', { name: QUOTE_TITLE })).toBeVisible();
    await expect(page.locator('#page-title b, .plugin-page-nav b, #plugins-nav-panel b')).toHaveCount(0);

    // The filter reads the same text from an attribute, so typing it still matches.
    await page.locator('#plugin-nav-filter').fill(`quote' "<b>`);
    await expect(panel.getByRole('link', { name: QUOTE_TITLE })).toBeVisible();
    await expect(panel.locator('[role="group"] a:visible')).toHaveCount(1);
    expect(dialogs).toBe(0);
  });
});

test.describe('Keyboard', () => {
  test('Tab to Plugins, Enter, Tab to a group link, Enter navigates', async ({ page }) => {
    await page.goto('/notes');
    const { button, panel } = desktopPlugins(page);
    await button.focus();
    await page.keyboard.press('Enter');
    await expect(panel).toBeVisible();
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press('Tab');
      const href = await page.evaluate(() => (document.activeElement as HTMLAnchorElement | null)?.getAttribute('href'));
      if (href === '/plugins/test-pages/alpha') break;
    }
    await expect(page.locator(':focus')).toHaveAttribute('href', '/plugins/test-pages/alpha');
    await Promise.all([page.waitForURL('**/plugins/test-pages/alpha'), page.keyboard.press('Enter')]);
    await expect(page.locator('#page-title')).toHaveText('Alpha');
  });

  for (const viewport of [{ width: 390, height: 844 }, { width: 520, height: 900 }]) {
    test(`the strip scrolls and every focused link is visible with a focus ring at ${viewport.width}px`, async ({ page }) => {
      await page.setViewportSize(viewport);
      await page.goto('/plugins/test-pages/beta');
      const nav = strip(page);
      const overflows = await nav.evaluate((el) => el.scrollWidth > el.clientWidth);
      expect(overflows, 'the strip must overflow for this check to mean anything').toBe(true);

      const links = nav.getByRole('link');
      const count = await links.count();
      await links.first().focus();
      for (let i = 0; i < count; i++) {
        const readFocused = () =>
          page.evaluate(() => {
          const el = document.activeElement as HTMLElement;
          const navEl = document.querySelector('.plugin-page-nav') as HTMLElement;
          const a = el.getBoundingClientRect();
          const n = navEl.getBoundingClientRect();
          const cs = getComputedStyle(el);
          return {
            inside: navEl.contains(el) && a.left >= n.left - 1 && a.right <= n.right + 1,
            style: cs.outlineStyle,
            width: parseFloat(cs.outlineWidth),
          };
        });
        // Scrolling the focused link into view settles within a frame or two.
        await expect.poll(async () => (await readFocused()).inside, { message: `link ${i} inside the strip` }).toBe(true);
        const info = await readFocused();
        expect(info.style).toBe('solid');
        expect(info.width).toBeGreaterThanOrEqual(2);
        if (i < count - 1) await page.keyboard.press('Tab');
      }
    });
  }

  for (const which of ['Admin', 'Plugins'] as const) {
    test.describe(`${which} dropdown focus-out`, () => {
      function dropdown(page: Page) {
        const root = page.locator('.navbar-links .navbar-dropdown', {
          has: page.getByRole('button', { name: new RegExp(`^${which}`) }),
        });
        return {
          root,
          button: root.getByRole('button', { name: new RegExp(`^${which}`) }),
          panel: root.locator('.navbar-dropdown-menu'),
        };
      }

      test('Tab past the last item closes the panel', async ({ page }) => {
        await page.goto('/notes');
        const { button, panel } = dropdown(page);
        await button.click();
        await expect(panel).toBeVisible();
        await panel.locator('a:visible').last().focus();
        await page.keyboard.press('Tab');
        await expect(panel).toBeHidden();
      });

      test('Shift+Tab from the first item back to the button keeps it open', async ({ page }) => {
        await page.goto('/notes');
        const { button, panel } = dropdown(page);
        await button.click();
        await expect(panel).toBeVisible();
        await panel.locator('a:visible, input:visible').first().focus();
        await page.keyboard.press('Shift+Tab');
        await expect(button).toBeFocused();
        await expect(panel).toBeVisible();
      });

      test('Shift+Tab from the button out of the dropdown closes it', async ({ page }) => {
        await page.goto('/notes');
        const { button, panel } = dropdown(page);
        await button.click();
        await expect(panel).toBeVisible();
        await button.focus();
        await page.keyboard.press('Shift+Tab');
        await expect(panel).toBeHidden();
      });

      test('Escape closes the panel and returns focus to the button', async ({ page }) => {
        await page.goto('/notes');
        const { button, panel } = dropdown(page);
        await button.click();
        await panel.locator('a:visible').first().focus();
        await page.keyboard.press('Escape');
        await expect(panel).toBeHidden();
        await expect(button).toBeFocused();
        await expect(button).toHaveAttribute('aria-expanded', 'false');
      });

      test('a click outside closes it, a click on a non-focusable spot inside keeps it open', async ({ page }) => {
        await page.setViewportSize({ width: 1280, height: 600 });
        await page.goto('/notes');
        const { button, panel } = dropdown(page);
        await button.click();
        await expect(panel).toBeVisible();
        const box = (await panel.boundingBox())!;
        // The panel's own padding: not a link, not focusable. Not at a corner, which is
        // round: a click there goes to the page behind the panel.
        await page.mouse.click(box.x + 3, box.y + box.height / 2);
        await expect(panel).toBeVisible();
        await page.locator('#main-content').click({ position: { x: 5, y: 5 }, force: true });
        await expect(panel).toBeHidden();
      });

      test('a link click still navigates', async ({ page }) => {
        await page.goto('/notes');
        const { button, panel } = dropdown(page);
        await button.click();
        const link = which === 'Admin' ? panel.locator('a').first() : panel.getByRole('link', { name: 'All plugin pages' });
        const href = await link.getAttribute('href');
        await Promise.all([page.waitForURL(`**${href}`), link.click()]);
      });
    });
  }

  test('a clipped Plugins panel: Tab reaches the last link, visible inside the panel, and Enter navigates', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.goto('/notes');
    const { button, panel } = await openDesktopPlugins(page);
    const overflowing = await panel.evaluate((el) => el.scrollHeight > el.clientHeight);
    expect(overflowing, 'the panel must clip for this check to mean anything').toBe(true);
    await button.focus();
    for (let i = 0; i < 80; i++) {
      await page.keyboard.press('Tab');
      const href = await page.evaluate(() => (document.activeElement as HTMLAnchorElement | null)?.getAttribute('href'));
      if (href === '/plugins') break;
    }
    const focused = page.locator(':focus');
    await expect(focused).toHaveAttribute('href', '/plugins');
    const inside = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement;
      const p = document.getElementById('plugins-nav-panel')!.getBoundingClientRect();
      const r = el.getBoundingClientRect();
      return r.top >= p.top - 1 && r.bottom <= p.bottom + 1;
    });
    expect(inside).toBe(true);
    await Promise.all([page.waitForURL('**/plugins'), page.keyboard.press('Enter')]);
  });

  test('mobile: hamburger, Enter, Tab to a group link, Enter; Escape returns focus to the hamburger', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/notes');
    const hamburger = page.getByRole('button', { name: 'Toggle menu' });
    await hamburger.focus();
    await page.keyboard.press('Enter');
    const panel = page.locator('#navbar-mobile-panel');
    await expect(panel).toBeVisible();
    // The focus trap takes focus on a short timer; Escape before it would race it.
    await expect(panel.getByRole('button', { name: 'Close menu' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(panel).toBeHidden();
    await expect(hamburger).toBeFocused();

    await page.keyboard.press('Enter');
    await expect(panel).toBeVisible();
    for (let i = 0; i < 80; i++) {
      await page.keyboard.press('Tab');
      const href = await page.evaluate(() => (document.activeElement as HTMLAnchorElement | null)?.getAttribute('href'));
      if (href === '/plugins/test-pages-lite/two') break;
    }
    await expect(page.locator(':focus')).toHaveAttribute('href', '/plugins/test-pages-lite/two');
    await Promise.all([page.waitForURL('**/plugins/test-pages-lite/two'), page.keyboard.press('Enter')]);
  });
});

test.describe('Filter', () => {
  test('renders above 12 entries; typing filters, announces, Enter focuses the first match, Escape closes', async ({ page }) => {
    await page.goto('/notes');
    const { button, panel } = await openDesktopPlugins(page);
    const input = page.locator('#plugin-nav-filter');
    await expect(input).toBeVisible();
    await expect(page.locator('label[for="plugin-nav-filter"]')).toHaveText('Filter plugin pages');
    const live = panel.locator('[aria-live="polite"]');
    await expect(live).toHaveCount(1);

    await input.fill('alpha');
    await expect(live).toHaveText('1 page shown');
    await expect(panel.locator('a:visible', { hasText: 'Alpha' })).toBeVisible();
    await expect(panel.getByRole('link', { name: 'Beta', exact: false })).toBeHidden();
    await expect(panel.getByRole('group', { name: 'Project Management' })).toBeHidden();
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toBeVisible();

    await input.press('Enter');
    await expect(page.locator(':focus')).toHaveText('Alpha');

    await input.focus();
    await input.fill('zzzz-nothing');
    await expect(live).toHaveText('No pages match');
    await expect(panel.locator('[role="group"]:visible')).toHaveCount(0);

    // The plugin label is searched too.
    await input.fill('Project Management');
    await expect(live).toHaveText('1 page shown');

    await input.fill('alpha');
    // The live text was already "1 page shown" for the previous query, so it
    // proves nothing here: wait for the filtered list itself before tabbing.
    await expect(panel.getByRole('group', { name: 'Project Management' })).toBeHidden();
    await expect(panel.getByRole('link', { name: 'Alpha', exact: true })).toBeVisible();
    await input.focus();
    await page.keyboard.press('Tab');
    await expect(panel.getByRole('link', { name: 'Alpha', exact: true })).toBeFocused();

    await input.focus();
    await page.keyboard.press('Escape');
    await expect(panel).toBeHidden();
    await expect(button).toBeFocused();
  });

  test('with 12 entries or fewer there is no filter and no live region', async ({ page, apiClient }) => {
    for (const name of ['test-banner', 'location-history', 'fal-ai', 'ketchup']) {
      await apiClient.disablePlugin(name);
    }
    await page.goto('/notes');
    const { panel } = await openDesktopPlugins(page);
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toBeVisible();
    await expect(page.locator('#plugin-nav-filter')).toHaveCount(0);
    await expect(panel.locator('[aria-live]')).toHaveCount(0);
  });

  test('the mobile panel has its own filter', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/notes');
    const panel = await openMobilePanel(page);
    const input = page.locator('#plugin-nav-filter-mobile');
    await expect(input).toBeVisible();
    await expect(page.locator('label[for="plugin-nav-filter-mobile"]')).toHaveText('Filter plugin pages');
    await input.fill('monthly');
    await expect(panel.locator('[aria-live="polite"]')).toHaveText('1 page shown');
    await expect(panel.getByRole('link', { name: 'Monthly reports' })).toBeVisible();
    await expect(panel.getByRole('link', { name: 'Alpha' })).toBeHidden();
  });
});

test.describe('Consistency and presentation', () => {
  test('the h1 and strip links match the rest of the app', async ({ page }) => {
    await page.goto('/notes');
    const notes = await page.locator('#page-title').evaluate((el) => {
      const cs = getComputedStyle(el);
      return { size: cs.fontSize, weight: cs.fontWeight, color: cs.color };
    });
    await page.goto('/plugins/test-pages/alpha');
    const plugin = await page.locator('#page-title').evaluate((el) => {
      const cs = getComputedStyle(el);
      return { size: cs.fontSize, weight: cs.fontWeight, color: cs.color };
    });
    expect(plugin).toEqual(notes);

    const stripSize = await strip(page).getByRole('link').first().evaluate((el) => getComputedStyle(el).fontSize);
    const crumbSize = await page
      .getByRole('navigation', { name: 'Breadcrumb' })
      .locator('a.breadcrumb-link')
      .first()
      .evaluate((el) => getComputedStyle(el).fontSize);
    expect(stripSize).toBe(crumbSize);

    const heights = await strip(page).getByRole('link').evaluateAll((as) => as.map((a) => a.getBoundingClientRect().height));
    for (const h of heights) expect(h).toBeGreaterThanOrEqual(44);
    const padding = await strip(page).getByRole('link').first().evaluate((el) => parseFloat(getComputedStyle(el).paddingLeft));
    expect(padding).toBeGreaterThanOrEqual(12);

    const { panel } = await openDesktopPlugins(page);
    const itemHeights = await panel.locator('a.navbar-dropdown-item:visible').evaluateAll((as) => as.map((a) => a.getBoundingClientRect().height));
    expect(itemHeights.length).toBeGreaterThan(5);
    for (const h of itemHeights) expect(h).toBeGreaterThanOrEqual(24);
  });

  test('the strip scrolls at 390px with scroll shadows, the current entry in view and no focus or window scroll', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/plugins/test-pages/reports/monthly');
    const nav = strip(page);
    const info = await nav.evaluate((el) => ({
      overflow: el.scrollWidth > el.clientWidth,
      attachment: getComputedStyle(el).backgroundAttachment,
    }));
    expect(info.overflow).toBe(true);
    expect(info.attachment).toBe('local, local, scroll, scroll');
    const current = nav.locator('a[aria-current="page"]');
    const inside = await page.evaluate(() => {
      const n = document.querySelector('.plugin-page-nav')!.getBoundingClientRect();
      const c = document.querySelector('.plugin-page-nav a[aria-current="page"]')!.getBoundingClientRect();
      return c.left >= n.left - 1 && c.right <= n.right + 1;
    });
    expect(inside).toBe(true);
    await expect(current).toHaveText('Monthly reports');
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
    expect(await page.evaluate(() => document.activeElement === document.body)).toBe(true);
  });

  test('the strip covers match the page background so a non-overflowing strip shows no shadow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto('/plugins/test-pages-lite/one');
    const nav = strip(page).or(page.getByRole('navigation', { name: 'test-pages-lite pages' }));
    const result = await nav.first().evaluate((el) => {
      const bg = getComputedStyle(document.body).backgroundColor;
      return { overflow: el.scrollWidth > el.clientWidth, image: getComputedStyle(el).backgroundImage, bodyBg: bg };
    });
    expect(result.overflow).toBe(false);
    // Both local cover gradients start from the body background colour.
    const cover = await page.evaluate(() => {
      const probe = document.createElement('div');
      probe.style.color = 'var(--color-stone-50, #fafaf9)';
      document.body.appendChild(probe);
      const c = getComputedStyle(probe).color;
      probe.remove();
      return c;
    });
    expect(cover).toBe(result.bodyBg);
    expect(result.image.match(/linear-gradient/g)?.length).toBe(2);
    expect(result.image).toContain(result.bodyBg);
  });

  test('forced colors keeps a 2px border on the current entry only', async ({ page }) => {
    await page.emulateMedia({ forcedColors: 'active' });
    await page.goto('/plugins/test-pages/alpha');
    const borders = await strip(page).getByRole('link').evaluateAll((as) =>
      as.map((a) => {
        const cs = getComputedStyle(a);
        return {
          current: a.getAttribute('aria-current') === 'page',
          width: cs.borderBottomWidth,
          style: cs.borderBottomStyle,
        };
      }),
    );
    for (const b of borders) {
      if (b.current) {
        expect(b.width).toBe('2px');
        expect(b.style).toBe('solid');
      } else {
        expect(b.width).toBe('0px');
      }
    }
    expect(borders.filter((b) => b.current)).toHaveLength(1);
  });

  test('reduced motion: the dropdown is fully opaque on the first frame', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto('/notes');
    const { button, panel } = desktopPlugins(page);
    await button.click();
    const opacity = await page.evaluate(
      () =>
        new Promise<string>((resolve) =>
          requestAnimationFrame(() => resolve(getComputedStyle(document.getElementById('plugins-nav-panel')!).opacity)),
        ),
    );
    expect(opacity).toBe('1');
    await expect(panel).toBeVisible();
  });

  test('reflow at 320px: no sideways scroll and a whole h1 and breadcrumb', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    for (const path of ['/plugins/test-pages/alpha', '/plugins/test-pages-lite', '/plugins', '/plugins/test-pages/nope']) {
      await page.goto(path);
      const metrics = await page.evaluate(() => {
        const h1 = document.getElementById('page-title')!.getBoundingClientRect();
        const crumb = document.querySelector('nav[aria-label="Breadcrumb"]')!.getBoundingClientRect();
        return { scrollWidth: document.documentElement.scrollWidth, h1Right: h1.right, h1Left: h1.left, crumbRight: crumb.right, crumbLeft: crumb.left };
      });
      expect(metrics.scrollWidth, path).toBeLessThanOrEqual(320);
      expect(metrics.h1Left, path).toBeGreaterThanOrEqual(0);
      expect(metrics.h1Right, path).toBeLessThanOrEqual(320);
      expect(metrics.crumbLeft, path).toBeGreaterThanOrEqual(0);
      expect(metrics.crumbRight, path).toBeLessThanOrEqual(320);
    }
  });
});

test.describe('Lifecycle', () => {
  test('disabling a plugin removes its section and pages at once; enabling brings them back', async ({ page, apiClient }) => {
    await page.goto('/notes');
    let { panel } = await openDesktopPlugins(page);
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toBeVisible();

    await apiClient.disablePlugin('test-pages');
    await page.goto('/notes');
    ({ panel } = await openDesktopPlugins(page));
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toHaveCount(0);
    for (const path of ['/plugins/test-pages/alpha', '/plugins/test-pages', '/plugins/test-pages/docs']) {
      const res = await page.goto(path);
      expect(res?.status(), path).toBe(404);
    }
    await page.goto('/plugins');
    await expect(page.getByTestId('plugin-directory')).not.toContainText('Fixture plugin with several structured pages');

    await apiClient.enablePlugin('test-pages');
    await page.goto('/notes');
    ({ panel } = await openDesktopPlugins(page));
    await expect(panel.getByRole('group', { name: 'Test Pages' })).toBeVisible();
    const res = await page.goto('/plugins/test-pages/alpha');
    expect(res?.status()).toBe(200);
  });

  test('test-pages-lite answers 200 with the generated home, not a "Page not found"', async ({ page }) => {
    const res = await page.goto('/plugins/test-pages-lite');
    expect(res?.status()).toBe(200);
    await expect(page.getByText('Page not found')).toHaveCount(0);
    await expect(page.getByTestId('plugin-home')).toBeVisible();
  });
});
