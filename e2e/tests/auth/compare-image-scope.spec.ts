import { test, expect, loginAs } from '../../fixtures/auth.fixture';
import type { Page } from '@playwright/test';
import { png } from '../../helpers/png';

/**
 * The image comparison (y11n-image-compare, ADR 0012) loads its images from the
 * existing version file route, whose scope check is unchanged. A scoped user
 * compares in-scope versions, never gets a component for a pair reaching outside
 * the subtree, and never sees the out-of-scope resource's title or file URL.
 */

const HOST = '[data-compare-image] y11n-image-compare';

async function csrf(page: Page) {
  return (await (await page.request.get('/v1/auth/me')).json()).csrfToken as string;
}

async function createImage(page: Page, name: string, ownerId: number, buffer: Buffer) {
  const res = await page.request.post('/v1/resource', {
    headers: { 'X-CSRF-Token': await csrf(page), Accept: 'application/json' },
    multipart: {
      Name: name,
      OwnerId: String(ownerId),
      resource: { name: `${name}.png`, mimeType: 'image/png', buffer },
    },
  });
  expect(res.ok(), `creating ${name}: ${res.status()} ${await res.text()}`).toBe(true);
  const body = await res.json();
  return (Array.isArray(body) ? body[0] : body).ID as number;
}

async function addVersion(page: Page, resourceId: number, buffer: Buffer) {
  const res = await page.request.post(`/v1/resource/versions?resourceId=${resourceId}`, {
    headers: { 'X-CSRF-Token': await csrf(page), Accept: 'application/json' },
    multipart: { file: { name: `v2-${resourceId}.png`, mimeType: 'image/png', buffer }, comment: 'second' },
  });
  expect(res.ok(), `adding a version: ${res.status()}`).toBe(true);
}

async function versionIds(page: Page, resourceId: number) {
  const list = (await (await page.request.get(`/v1/resource/versions?resourceId=${resourceId}`, { headers: { Accept: 'application/json' } })).json()) as Array<{ id: number }>;
  return list.map((v) => v.id);
}

test.describe('auth: image comparison stays inside the scope', () => {
  let inside: number;
  let outside: number;
  let outsideName: string;

  test.beforeAll(async ({ browser, authSeed, baseURL }) => {
    const page = await browser.newPage({ baseURL });
    await loginAs(page, authSeed.admin);
    const stamp = Date.now();
    const red = (tag: number) => png(40, 20, (x, y) => (x === 0 && y === 0 ? [tag % 250, 1, 2] : [200, 0, 0]));
    const half = (tag: number) => png(40, 20, (x, y) => (x === 0 && y === 0 ? [tag % 250, 1, 2] : x >= 20 ? [0, 0, 200] : [200, 0, 0]));
    inside = await createImage(page, `scope-inside-${stamp}`, authSeed.scopeGroupId, red(stamp));
    await addVersion(page, inside, half(stamp));
    outsideName = `scope-outside-${stamp}`;
    outside = await createImage(page, outsideName, authSeed.outsideGroupId, red(stamp + 7));
    await addVersion(page, outside, half(stamp + 7));
    await page.close();
  });

  test('a scoped user compares in-scope versions: both decode and Difference settles', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.user);
    const me = await (await page.request.get('/v1/auth/me')).json();
    expect(me.username ?? me.Username ?? JSON.stringify(me)).toContain(authSeed.user.username);
    await page.goto(`/resource/compare?r1=${inside}&v1=1&r2=${inside}&v2=2`);
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    await expect.poll(() => page.evaluate((sel) => {
      const host = document.querySelector(sel)!;
      return [...host.shadowRoot!.querySelectorAll<HTMLImageElement>('.sbs-pane:not([hidden]) img')].filter((i) => i.complete && i.naturalWidth > 0).length;
    }, HOST)).toBe(2);
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect(page.locator('.compare-stat', { hasText: 'Changed pixels' })).toContainText('50%');
  });

  for (const order of ['inside-first', 'outside-first'] as const) {
    test(`a mixed-scope pair (${order}) renders no component and leaks nothing`, async ({ page, authSeed }) => {
      await loginAs(page, authSeed.user);
      const fileRequests: string[] = [];
      page.on('request', (r) => {
        if (r.url().includes('/v1/resource/version/file')) fileRequests.push(r.url());
      });
      const [r1, r2] = order === 'inside-first' ? [inside, outside] : [outside, inside];
      const response = await page.goto(`/resource/compare?r1=${r1}&v1=1&r2=${r2}&v2=1`);
      const html = (await response?.text()) ?? '';
      await expect(page.locator('[data-compare-image]')).toHaveCount(0);
      expect(html).not.toContain(outsideName);
      expect(fileRequests).toEqual([]);
    });
  }

  test('a pair entirely outside the subtree gets no component, and its files are not served', async ({ page, authSeed }) => {
    await loginAs(page, authSeed.admin);
    const ids = await versionIds(page, outside);
    await page.context().clearCookies();
    await loginAs(page, authSeed.user);
    const response = await page.goto(`/resource/compare?r1=${outside}&v1=1&r2=${outside}&v2=2`);
    const html = (await response?.text()) ?? '';
    await expect(page.locator('[data-compare-image]')).toHaveCount(0);
    expect(html).not.toContain(outsideName);
    for (const id of ids) {
      const file = await page.request.get(`/v1/resource/version/file?versionId=${id}`);
      expect(file.status()).toBe(404);
    }
  });
});
