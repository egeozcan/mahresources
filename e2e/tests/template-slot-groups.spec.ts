/**
 * The Templates section of the category, resource category and note type
 * editors lists its slots in named groups: six, and a Share page group on note types. Each slot is a cluster whose
 * summary says what it holds (Custom, CSS only, Uses Summary, Not set), the
 * clusters open on request ("Expand all", or the first three a fill wrote),
 * and no two buttons in the section share a name.
 * See docs/plans/2026-12-11-category-template-editor-ux.md, "Slot groups and clusters".
 */
import type { Page, Route } from '@playwright/test';
import { test, expect } from '../fixtures/base.fixture';


const MEMBERS: Record<string, Record<string, string[]>> = {
  '/category/new': {
    'Detail page': ['CustomHeader', 'CustomDetailTitle', 'CustomDetailDescription', 'CustomDetailBody', 'CustomSidebar', 'CustomSidebarFooter', 'CustomStatistics', 'CustomOwnEntities', 'CustomRelatedEntities', 'CustomDetailFooter'],
    'Cards and previews': ['CustomCardTitle', 'CustomCardDescription', 'CustomSummary', 'CustomAvatar', 'CustomHoverCard', 'CustomPanelSummary', 'CustomCardFooter', 'CustomCalendarEntry'],
    'List pages': ['CustomListHeader', 'CustomListFooter', 'CustomListEmpty'],
    Forms: ['CustomFormGuide'],
    'Query results and pickers': ['CustomMRQLResult', 'CustomEntityPickerResult'],
    'Shared styling': ['CustomCSS'],
  },
  '/resourceCategory/new': {
    'Detail page': ['CustomHeader', 'CustomDetailTitle', 'CustomDetailDescription', 'CustomDetailBody', 'CustomSidebar', 'CustomSidebarFooter', 'CustomPreview', 'CustomDetailPreview', 'CustomRelatedEntities', 'CustomDetailFooter'],
    'Cards and previews': ['CustomCardTitle', 'CustomCardDescription', 'CustomSummary', 'CustomAvatar', 'CustomHoverCard', 'CustomPanelSummary', 'CustomCardFooter', 'CustomCalendarEntry', 'CustomCardPreview', 'CustomLightbox', 'CustomCell', 'CustomCellHeader'],
    'List pages': ['CustomListHeader', 'CustomListFooter', 'CustomListEmpty'],
    Forms: ['CustomFormGuide'],
    'Query results and pickers': ['CustomMRQLResult', 'CustomEntityPickerResult'],
    'Shared styling': ['CustomCSS'],
  },
  '/noteType/new': {
    'Detail page': ['CustomHeader', 'CustomDetailTitle', 'CustomDetailDescription', 'CustomDetailBody', 'CustomSidebar', 'CustomSidebarFooter', 'CustomRelatedEntities', 'CustomDetailFooter'],
    'Cards and previews': ['CustomCardTitle', 'CustomCardDescription', 'CustomSummary', 'CustomAvatar', 'CustomHoverCard', 'CustomPanelSummary', 'CustomCardFooter', 'CustomCalendarEntry'],
    'List pages': ['CustomListHeader', 'CustomListFooter', 'CustomListEmpty'],
    Forms: ['CustomFormGuide'],
    'Query results and pickers': ['CustomMRQLResult', 'CustomEntityPickerResult'],
    'Share page': ['CustomShareHeader', 'CustomShareFooter'],
    'Shared styling': ['CustomCSS'],
  },
};

/** Each group's heading id, which its nav link points at. */
const GROUP_IDS: Record<string, string> = {
  'Detail page': 'detail', 'Cards and previews': 'cards', 'List pages': 'lists', Forms: 'forms',
  'Query results and pickers': 'queries', 'Share page': 'share', 'Shared styling': 'styling',
};

const PATHS = Object.keys(MEMBERS);
const groupNames = (path: string) => Object.keys(MEMBERS[path]);
const clusterCount = (path: string) => Object.values(MEMBERS[path]).flat().length;
const cluster = (page: Page, slot: string) => page.locator(`[data-template-cluster="${slot}"]`);

/** Slots whose cluster is open, in page order. */
async function openSlots(page: Page): Promise<string[]> {
  return page.locator('[data-template-cluster]').evaluateAll((els) =>
    els.filter((el) => (el as HTMLDetailsElement).open).map((el) => el.getAttribute('data-template-cluster')!));
}

async function stubPresets(page: Page, presets: unknown[]) {
  await page.route('**/v1/templatePresets', (route: Route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(presets) }));
}

const stubDisclosure = {
  groundingHash: 'stub-hash',
  destination: { endpoint: 'https://api.deepseek.com/chat/completions', host: 'api.deepseek.com', profiles: [{ kind: 'pair', model: 'deepseek-v4-flash', thinking: false, maxTokens: 4000, maxCalls: 1 }] },
  transport: { stream: false, responseFormat: 'json_object', contentType: 'application/json', authorization: 'Bearer (your API key, not shown)' },
  continuationRule: { version: 1, text: "Only the model's own output and the server's validation messages ever fill a placeholder, never further user or entity data." },
  sections: [
    { call: 0, role: 'system', key: 'system', label: 'System prompt', bytes: 12, text: 'System text.', constant: true },
    { call: 0, role: 'user', key: 'request', label: 'Your request', bytes: 20, text: 'User request: stub', constant: false },
  ],
};

async function stubBundle(page: Page, reply: Record<string, unknown>) {
  await page.route('**/v1/category/generateTemplate', async (route: Route) => {
    const body = JSON.stringify(route.request().postDataJSON()?.dryRun ? stubDisclosure : { target: 'bundle', valid: true, explanation: 'x', ...reply });
    await route.fulfill({ status: 200, contentType: 'application/json', body });
  });
}

for (const path of PATHS) {
  test.describe(`${path} groups`, () => {
    test('clusters sit under the group headings, per the membership table', async ({ page }) => {
      await page.goto(path);
      const templates = page.locator('#editor-templates');
      for (const name of groupNames(path)) {
        await expect(templates.getByRole('heading', { level: 3, name, exact: true })).toHaveCount(1);
      }
      // Walk the section in document order: each cluster belongs to the nearest group heading above it.
      const walked = await page.evaluate((names) => {
        const out: Record<string, string[]> = {};
        let current = '';
        const nodes = document.querySelectorAll('#editor-templates h3, #editor-templates [data-template-cluster]');
        nodes.forEach((node) => {
          if (node.tagName === 'H3') {
            const text = (node.textContent || '').trim();
            if (names.includes(text)) { current = text; out[current] = []; }
          } else if (current) {
            out[current].push(node.getAttribute('data-template-cluster')!);
            if (node.getAttribute('data-template-group') !== current) out[current].push('MISMATCH:' + node.getAttribute('data-template-group'));
          }
        });
        return out;
      }, groupNames(path));
      expect(walked).toEqual(MEMBERS[path]);
      // Each group heading is a focus target for the nav.
      for (const name of groupNames(path)) {
        await expect(page.locator(`h3#editor-group-${GROUP_IDS[name]}`)).toHaveAttribute('tabindex', '-1');
      }
    });

    test('the nav lists the groups under Templates, and a link focuses its heading', async ({ page }) => {
      await page.goto(path);
      const nav = page.getByRole('navigation', { name: 'On this page' });
      for (const name of groupNames(path)) {
        await expect(nav.getByRole('link', { name, exact: true })).toHaveAttribute('href', `#editor-group-${GROUP_IDS[name]}`);
      }
      await expect(nav.getByRole('link', { name: 'Share page', exact: true })).toHaveCount(path === '/noteType/new' ? 1 : 0);
      await nav.getByRole('link', { name: 'List pages', exact: true }).click();
      await expect(page.locator('h3#editor-group-lists')).toBeFocused();
      await nav.getByRole('link', { name: 'Shared styling', exact: true }).click();
      await expect(page.locator('h3#editor-group-styling')).toBeFocused();
    });

    test('Shared CSS is a cluster with only its editor: no preview, no nested disclosure', async ({ page }) => {
      await page.goto(path);
      const css = cluster(page, 'CustomCSS');
      await expect(css).toHaveCount(1);
      await expect(css).toHaveJSProperty('open', false);
      await expect(css.locator('> summary')).toContainText('Shared CSS');
      await css.locator('> summary').click();
      await expect(css.locator('.cm-content[aria-label="Custom CSS"]')).toBeVisible();
      await expect(page.locator('[data-slot-preview="CustomCSS"]')).toHaveCount(0);
      await expect(css.locator('details')).toHaveCount(0);
      await expect(css.getByRole('button', { name: 'Generate Shared CSS' })).toBeVisible();
      if (path === '/noteType/new') {
        // The opt-in sits in the Share page group, above its slots, and is visible with every cluster closed.
        const optIn = page.locator('input[type="checkbox"][name="ApplyTemplatesToShares"]');
        await expect(optIn).toBeVisible();
        expect(await optIn.evaluate((el) => {
          const after = (a: Element, b: Element) => !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
          return after(document.querySelector('#editor-group-share')!, el)
            && after(el, document.querySelector('[data-template-cluster="CustomShareHeader"]')!);
        })).toBe(true);
      } else {
        await expect(page.locator('input[name="ApplyTemplatesToShares"]')).toHaveCount(0);
      }
    });

    test('Expand all opens every cluster and says how many, Collapse all closes them', async ({ page }) => {
      await page.goto(path);
      const n = clusterCount(path);
      expect(await page.locator('[data-template-cluster]').count()).toBe(n);
      const status = page.getByTestId('template-slots-status');
      await page.getByRole('button', { name: 'Expand all', exact: true }).click();
      await expect(status).toHaveText(`Opened all ${n} slots`);
      expect((await openSlots(page)).length).toBe(n);
      await page.getByRole('button', { name: 'Collapse all', exact: true }).click();
      await expect(status).toHaveText('Closed all slots');
      expect(await openSlots(page)).toEqual([]);
      // Pressing the same button again announces again: the text is cleared first.
      await page.getByRole('button', { name: 'Collapse all', exact: true }).click();
      await expect(status).toHaveText('Closed all slots');
    });

    test('no two buttons in the Templates section share an accessible name', async ({ page }) => {
      await page.goto(path);
      await page.getByRole('button', { name: 'Expand all', exact: true }).click();
      await expect.poll(async () => (await openSlots(page)).length).toBe(clusterCount(path));
      const snapshot = await page.locator('#editor-templates').ariaSnapshot();
      const names = [...snapshot.matchAll(/- button "((?:[^"\\]|\\.)*)"/g)].map((m) => m[1]);
      expect(names.length).toBeGreaterThan(20);
      const dupes = names.filter((name, i) => names.indexOf(name) !== i);
      expect(dupes, `duplicate button names: ${dupes.join(', ')}`).toEqual([]);
      // Per-slot buttons name their slot, and the visible text is part of the name.
      expect(names).toContain('Generate Header');
      expect(names).toContain('Format Header');
      expect(names).toContain('Generate Shared CSS');
      // History needs a saved carrier, so only edit pages have it.
    });
  });
}

test('every code editor is described by the Escape-then-Tab line', async ({ page }) => {
  await page.goto('/category/new');
  const line = page.locator('#editor-tab-help');
  await expect(line).toHaveText('In a code editor, Tab indents. Press Escape, then Tab, to leave it.');
  await page.getByRole('button', { name: 'Expand all', exact: true }).click();
  await expect(page.locator('.cm-content[aria-label="Custom Header"]')).toHaveAttribute('aria-describedby', /editor-tab-help/);
  await expect(page.locator('.cm-content[aria-label="Custom Header CSS"]')).toHaveAttribute('aria-describedby', /editor-tab-help/);
  await expect(page.locator('.cm-content[aria-label="Meta JSON Schema"]')).toHaveAttribute('aria-describedby', /editor-tab-help/);
});

test('the Slot Locations list left the Reference panel, and each cluster carries its own description', async ({ page }) => {
  await page.goto('/category/new');
  await expect(page.getByText('Slot Locations')).toHaveCount(0);
  await page.getByRole('button', { name: 'Expand all', exact: true }).click();
  await expect(cluster(page, 'CustomOwnEntities')).toContainText('Replaces the body of the Own Entities section');
  await expect(page.locator('#editor-group-lists').locator('xpath=following-sibling::p[1]')).toContainText('Rendered against the category itself');
});

test.describe('status pills', () => {
  async function seed(page: Page, name: string) {
    const resp = await page.request.post('/v1/category', {
      form: {
        name,
        CustomHeader: '<p>one</p>',
        CustomAvatarCSS: '.x { color: red; }',
        CustomCSS: '.y { color: blue; }',
      },
    });
    expect(resp.ok()).toBeTruthy();
    return (await resp.json()).ID as number;
  }

  const pill = (page: Page, slot: string) => cluster(page, slot).locator('> summary [data-slot-status]');

  test('the server renders Custom, CSS only, Uses Summary and Not set before any script runs', async ({ browser, page, baseURL }) => {
    const id = await seed(page, `Pills ${Date.now()}`);
    const ctx = await browser.newContext({ javaScriptEnabled: false, baseURL });
    const bare = await ctx.newPage();
    await bare.goto(`/category/edit?id=${id}`);
    await expect(pill(bare, 'CustomHeader')).toHaveText('Custom');
    await expect(pill(bare, 'CustomAvatar')).toHaveText('CSS only');
    await expect(pill(bare, 'CustomHoverCard')).toHaveText('Uses Summary');
    await expect(pill(bare, 'CustomPanelSummary')).toHaveText('Uses Summary');
    await expect(pill(bare, 'CustomSidebar')).toHaveText('Not set');
    await expect(pill(bare, 'CustomCSS')).toHaveText('Custom');
    await ctx.close();
  });

  test('a summary is named by its visible text and described by its hint', async ({ page }) => {
    const id = await seed(page, `Pill names ${Date.now()}`);
    await page.goto(`/category/edit?id=${id}`);
    const header = cluster(page, 'CustomHeader').locator('> summary');
    await expect(header).toHaveAccessibleName('Header, Custom');
    await expect(header).toHaveAccessibleDescription('Top of the detail page');
    await expect(cluster(page, 'CustomHoverCard').locator('> summary')).toHaveAccessibleName('Hover Card, Uses Summary');
    await expect(cluster(page, 'CustomHoverCard').locator('> summary')).toHaveAccessibleDescription('Shown when hovering a link; falls back to Summary');
    await expect(cluster(page, 'CustomCSS').locator('> summary')).toHaveAccessibleName('Shared CSS, Custom');
  });

  test('typing flips the pill', async ({ page }) => {
    const id = await seed(page, `Pill flips ${Date.now()}`);
    await page.goto(`/category/edit?id=${id}`);
    await expect(pill(page, 'CustomSidebar')).toHaveText('Not set');
    await cluster(page, 'CustomSidebar').locator('> summary').click();
    await page.locator('.cm-content[aria-label="Custom Sidebar"]').click();
    await page.keyboard.type('<b>x</b>');
    await expect(pill(page, 'CustomSidebar')).toHaveText('Custom');
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.press('Delete');
    await expect(pill(page, 'CustomSidebar')).toHaveText('Not set');
    await expect(pill(page, 'CustomHoverCard')).toHaveText('Uses Summary');

  });
});

test('"CSS for this slot" is closed while that CSS is empty and open when it has content', async ({ page }) => {
  const resp = await page.request.post('/v1/category', { form: { name: `Nested CSS ${Date.now()}`, CustomHeaderCSS: '.h { color: red; }' } });
  const id = (await resp.json()).ID as number;
  await page.goto(`/category/edit?id=${id}`);
  await cluster(page, 'CustomHeader').locator('> summary').click();
  await cluster(page, 'CustomSidebar').locator('> summary').click();
  await expect(cluster(page, 'CustomHeader').locator('details[data-slot-css]')).toHaveJSProperty('open', true);
  await expect(cluster(page, 'CustomSidebar').locator('details[data-slot-css]')).toHaveJSProperty('open', false);
  await expect(cluster(page, 'CustomHeader').locator('details[data-slot-css] > summary')).toHaveAccessibleName('CSS for this slot, Header');
  await expect(page.locator('.cm-content[aria-label="Custom Header CSS"]')).toBeVisible();
  await expect(page.locator('.cm-content[aria-label="Custom Sidebar CSS"]')).toBeHidden();
});

test.describe('fills open at most three clusters, in page order, and name every slot', () => {
  test('a preset opens the first three it wrote and names all five', async ({ page }) => {
    await stubPresets(page, [{
      name: 'five',
      carrier: 'category',
      // Written out of page order on purpose.
      slots: { hoverCard: '<p>h</p>', listFooter: '<p>f</p>', summary: '<p>s</p>', header: '<p>x</p>', avatarCSS: '.a { color: red; }' },
    }]);
    await page.goto('/category/new');
    await expect.poll(() => page.locator('#tb-preset option').count()).toBeGreaterThan(1);
    await page.locator('#tb-preset').selectOption('five');
    await page.getByTestId('tb-apply-preset').click();
    await expect(pillText(page, 'CustomHeader')).toHaveText('Custom');
    await expect(pillText(page, 'CustomAvatar')).toHaveText('CSS only');
    await expect(pillText(page, 'CustomSidebar')).toHaveText('Not set');
    expect(await openSlots(page)).toEqual(['CustomHeader', 'CustomSummary', 'CustomAvatar']);
    const status = page.getByTestId('template-bundle-reuse-status');
    await expect(status).toHaveText('Filled Header, Summary, Avatar, Hover Card and List Footer. Press Save to keep them.');
  });

  test('whole-template Apply opens the first three it wrote and names all of them', async ({ page, apiClient }) => {
    const cat = await apiClient.createCategory(`Fill Apply ${Date.now()}`);
    await apiClient.createGroup({ name: `Pancakes ${Date.now()}`, categoryId: cat.ID });
    await stubBundle(page, {
      slots: {
        CustomListFooter: '<p>f</p>', CustomListFooterCSS: '',
        CustomHoverCard: '<p>h</p>', CustomHoverCardCSS: '',
        CustomHeader: '<p>x</p>', CustomHeaderCSS: '',
        CustomSummary: '<p>s</p>', CustomSummaryCSS: '',
      },
    });
    await page.goto(`/category/edit?id=${cat.ID}`);
    await page.getByTestId('template-bundle-generate-prompt').fill('a card');
    await page.getByTestId('template-bundle-generate-button').click();
    await page.getByTestId('generation-disclosure-send').click();
    await expect(page.getByTestId('template-bundle-review')).toBeVisible({ timeout: 10000 });
    await page.getByTestId('template-bundle-apply').click();
    await expect(page.getByTestId('template-bundle-status')).toHaveText('Filled Header, Summary, Hover Card and List Footer. Press Save to keep them.');
    expect(await openSlots(page)).toEqual(['CustomHeader', 'CustomSummary', 'CustomHoverCard']);
    await expect(pillText(page, 'CustomListFooter')).toHaveText('Custom');
  });
});

function pillText(page: Page, slot: string) {
  return cluster(page, slot).locator('> summary [data-slot-status]');
}

test('Expand all renders only the previews in view', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Expand renders ${Date.now()}`);
  await apiClient.createGroup({ name: `Pancakes ${Date.now()}`, categoryId: cat.ID });
  await page.setViewportSize({ width: 1400, height: 900 });
  await page.goto(`/category/edit?id=${cat.ID}`);
  await expect.poll(() => page.evaluate(() => (window as any).Alpine.store('templatePreview')?.ready)).toBe(true);
  const slots = new Set<string>();
  page.on('request', (req) => { if (req.url().includes('/previewTemplate')) slots.add(req.postDataJSON()?.slot); });
  await page.getByRole('button', { name: 'Expand all', exact: true }).click();
  await expect.poll(async () => (await openSlots(page)).length).toBe(clusterCount('/category/new'));
  await page.waitForTimeout(1500);
  expect(slots.size, `rendered: ${[...slots].join(', ')}`).toBeLessThanOrEqual(4);
});
