/**
 * [gallery] and [thumbnail] in the browser, with axe: a tile opens the lightbox
 * on its own image, the lightbox steps through the gallery's images only, and
 * closing it puts focus back on the tile. Checked on a group page, in a [lazy]
 * body, in a list header and in CustomMRQLResult, whose markup is inserted
 * after Alpine started. Hover cards get pictures and the lightbox's own info
 * panel gets plain links.
 */
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/a11y.fixture';
import { png } from '../../helpers/png';

test.describe('[gallery] and [thumbnail]', () => {
  const stamp = Date.now();
  const name = (label: string) => `Gal ${label} ${stamp}`;
  const images: Record<string, number> = {};
  let categoryId = 0;
  let resourceCategoryId = 0;
  let groupId = 0;
  let otherId = 0;

  test.beforeAll(async ({ apiClient, request }) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'mahres-e2e-gallery-'));
    const category = await apiClient.createCategory(name('Category'), 'gallery', {
      CustomSidebar:
        '<div data-testid="own">[gallery label="Site photos"]</div>' +
        '<div data-testid="lazy">[lazy][gallery limit="2" size="sm" label="Lazy photos"][/lazy]</div>' +
        `<div data-testid="inline">[mrql query='type = group AND name = "${name('Site')}"' scope="global" format="custom"]</div>` +
        `<div data-testid="row">[mrql query='type = resource' limit="5"][link][thumbnail size="sm"][/link] [/mrql]</div>`,
      CustomSummary: '<div data-testid="card">[gallery limit="2" size="sm" label="Card photos"]</div>',
      CustomListHeader: `<div data-testid="header">[gallery query='type = resource AND name ~ "Gal * ${stamp}" ORDER BY id ASC' limit="2" label="Newest photos"]</div>`,
      CustomMRQLResult: '<div data-testid="result">[gallery label="Result photos"]</div>',
      CustomHoverCard: '<div data-testid="hover">[gallery label="Hover photos"]</div>',
    });
    categoryId = category.ID;
    const resourceCategory = await apiClient.createResourceCategory(name('Photos'), 'photos', {
      CustomLightbox: '<div data-testid="panel">[using rel="owner"][gallery label="Same group"][/using]</div>',
      CustomHeader: '<div data-testid="picture">[thumbnail size="lg"]</div>',
    });
    resourceCategoryId = resourceCategory.ID;
    groupId = (await apiClient.createGroup({ name: name('Site'), categoryId })).ID;
    otherId = (await apiClient.createGroup({ name: name('Other'), categoryId })).ID;
    const upload = async (label: string, width: number, height: number, ownerId: number) => {
      const filePath = path.join(dir, `${label}.png`);
      fs.writeFileSync(filePath, png(width, height, (x, y) => [x % 256, y % 256, (width + height) % 256]));
      images[label] = (await apiClient.createResource({ filePath, name: name(label), ownerId, resourceCategoryId })).ID;
    };
    await upload('One', 400, 200, groupId);
    await upload('Two', 200, 300, groupId);
    await upload('Linked', 320, 240, otherId);
    await upload('Elsewhere', 240, 240, otherId);
    fs.rmSync(dir, { recursive: true, force: true });
    const linked = await request.post('/v1/resources/addGroups', { form: { ID: String(images.Linked), EditedId: String(groupId) } });
    expect(linked.ok()).toBeTruthy();
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of Object.values(images)) await apiClient.deleteResource(id).catch(() => {});
    for (const id of [groupId, otherId]) if (id) await apiClient.deleteGroup(id).catch(() => {});
    if (resourceCategoryId) await apiClient.deleteResourceCategory(resourceCategoryId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  const viewer = (page: Page, label: string) => page.getByRole('dialog', { name: name(label), exact: true });

  /** Opens `labels[from]` from the keyboard, steps to the last image, and closes. */
  async function stepThrough(page: Page, gallery: Locator, labels: string[], from: number) {
    const tiles = gallery.getByRole('link').filter({ has: page.locator('img') });
    await expect(tiles).toHaveCount(labels.length);
    for (const [i, label] of labels.entries()) await expect(tiles.nth(i)).toHaveAccessibleName(name(label));
    const tile = tiles.nth(from);
    await tile.scrollIntoViewIfNeeded();
    await tile.focus();
    await page.keyboard.press('Enter');
    const url = page.url();
    await expect(viewer(page, labels[from]!)).toBeVisible();
    for (const label of labels.slice(from + 1)) {
      await page.keyboard.press('ArrowRight');
      await expect(viewer(page, label)).toBeVisible();
    }
    // The last image of the gallery is the last one: nothing pages in.
    await page.keyboard.press('ArrowRight');
    await page.waitForTimeout(300);
    await expect(viewer(page, labels.at(-1)!)).toBeVisible();
    for (const label of labels.slice(0, -1).reverse()) {
      await page.keyboard.press('ArrowLeft');
      await expect(viewer(page, label)).toBeVisible();
    }
    await page.keyboard.press('Escape');
    await expect(page.locator('[role="dialog"]:visible')).toHaveCount(0);
    await expect(tile).toBeFocused();
    expect(page.url()).toBe(url);
  }

  test('a group page: own and linked images, the lightbox and a [lazy] body', async ({ page, checkA11y }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.waitForLoadState('load');
    const own = page.getByTestId('own');
    await expect(own.getByRole('list', { name: 'Site photos' })).toBeVisible();
    await stepThrough(page, own, ['Linked', 'Two', 'One'], 1);

    const lazy = page.getByTestId('lazy');
    await lazy.scrollIntoViewIfNeeded();
    await expect(lazy.locator('.gallery-shortcode__more')).toHaveText('Showing 2 of 3');
    await stepThrough(page, lazy, ['Linked', 'Two'], 0);

    // The same category's CustomMRQLResult, in an inline [mrql].
    await stepThrough(page, page.getByTestId('inline').getByTestId('result'), ['Linked', 'Two', 'One'], 1);

    // A click works as Enter does, and every tile really shows its picture.
    await own.getByRole('link', { name: name('One') }).click();
    await expect(viewer(page, 'One')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(own.getByRole('link', { name: name('One') })).toBeFocused();
    const box = (await own.locator('img').first().boundingBox())!;
    expect([Math.round(box.width), Math.round(box.height)]).toEqual([96, 96]);
    await expect.poll(() => own.locator('img').first().evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);

    // The focus ring is drawn.
    await page.keyboard.press('Shift+Tab');
    await page.keyboard.press('Tab');
    const outline = await own.getByRole('link', { name: name('One') }).evaluate((el) => {
      const s = getComputedStyle(el);
      return `${s.outlineStyle} ${s.outlineWidth}`;
    });
    expect(outline).toBe('solid 2px');

    // Focusing a link can leave its hover card open; it has its own scan.
    await page.goto(`/group?id=${groupId}`);
    await page.getByTestId('lazy').scrollIntoViewIfNeeded();
    await expect(page.getByTestId('lazy').locator('.gallery-shortcode')).toBeVisible();
    await checkA11y();
  });

  test('a list: the header gallery and the cards keep their images to themselves', async ({ page, checkA11y }) => {
    await page.goto(`/groups?categories=${categoryId}`);
    await page.waitForLoadState('load');
    const header = page.getByTestId('header');
    await expect(header.locator('.gallery-shortcode__more')).toContainText('Showing 2 of 4');
    await expect(header.getByRole('link', { name: 'View all in Newest photos' })).toHaveAttribute('href', /^\/mrql\?q=/);
    await stepThrough(page, header, ['One', 'Two'], 0);

    const card = page.locator('article', { hasText: name('Site') }).getByTestId('card');
    await stepThrough(page, card, ['Linked', 'Two'], 0);
    const box = (await card.locator('img').first().boundingBox())!;
    expect([Math.round(box.width), Math.round(box.height)]).toEqual([48, 48]);

    await page.goto(`/groups?categories=${categoryId}`);
    await expect(header.locator('.gallery-shortcode')).toBeVisible();
    await checkA11y();

    await header.getByRole('link', { name: 'View all in Newest photos' }).click();
    const results = page.locator('[aria-label="Query results"]');
    await expect(results.getByText(name('Elsewhere')).first()).toBeVisible({ timeout: 20_000 });
  });

  test('MRQL result cards, whose markup arrives after Alpine started', async ({ page, checkA11y }) => {
    await page.goto(`/mrql?q=${encodeURIComponent(`type = group AND name = "${name('Site')}"`)}`);
    const gallery = page.locator('[aria-label="Query results"]').getByTestId('result');
    await expect(gallery).toBeVisible({ timeout: 20_000 });
    await checkA11y();
    await stepThrough(page, gallery, ['Linked', 'Two', 'One'], 1);
  });

  test('the lightbox panel links to the pages and a hover card has no links', async ({ page, checkComponentA11y }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.waitForLoadState('load');
    await page.getByTestId('own').getByRole('link', { name: name('One') }).click();
    const lightbox = viewer(page, 'One');
    await expect(lightbox).toBeVisible();
    await lightbox.locator('button[title="Resource info"]').click();
    const panel = lightbox.getByTestId('panel');
    await expect(panel.getByRole('link', { name: name('Linked') })).toHaveAttribute('href', `/resource?id=${images.Linked}`);
    await expect(panel.locator('[data-lightbox-item]')).toHaveCount(0);
    await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => {}))));
    await checkComponentA11y('[data-testid="panel"]');

    await page.goto(`/hovercard?type=group&id=${groupId}`);
    const hover = page.getByTestId('hover');
    await expect(hover.getByRole('img')).toHaveCount(3);
    await expect(hover.getByRole('link')).toHaveCount(0);
  });

  test('[thumbnail] keeps the shape of the picture and flows in an [mrql] row', async ({ page, checkComponentA11y }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.waitForLoadState('load');
    const row = page.getByTestId('row');
    const pictures = row.locator('img.mr-thumbnail');
    await expect(pictures).toHaveCount(2);
    await pictures.first().scrollIntoViewIfNeeded();
    await expect.poll(() => pictures.first().evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);
    const shapes = await pictures.evaluateAll((els) => els.map((el) => {
      const img = el as HTMLImageElement;
      const box = img.getBoundingClientRect();
      return { height: Math.round(box.height), off: Math.abs(box.width / box.height - img.naturalWidth / img.naturalHeight) };
    }));
    for (const shape of shapes) {
      expect(shape.height).toBe(48);
      expect(shape.off).toBeLessThan(0.05);
    }
    await checkComponentA11y('[data-testid="row"]');
    await row.getByRole('link', { name: name('One') }).click();
    await expect(page).toHaveURL(new RegExp(`/resource\\?id=${images.One}$`));
    const picture = page.getByTestId('picture').getByRole('img', { name: name('One') });
    await expect.poll(async () => Math.round((await picture.boundingBox())!.height)).toBe(200);
  });
});
