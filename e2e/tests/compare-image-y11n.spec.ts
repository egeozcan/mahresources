import { test, expect } from '../fixtures/base.fixture';
import type { Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { png } from '../helpers/png';

/**
 * The image half of a Version Comparison is the <y11n-image-compare> component
 * (ADR 0012). These tests cover the integration only: the placeholder and the
 * verified mount, the banner's Changed pixels, the app's modal guard, the
 * fallback, escaping and which pages load the package. Comparison behaviour is
 * y11n's own suite's job.
 */

const HOST = '[data-compare-image] y11n-image-compare';

type DiffDetail = { status: string; revision: number; percentChanged: number | null; label: string | null; reason: string | null };

async function chunkUrl(): Promise<string> {
  const manifest = JSON.parse(
    fs.readFileSync(path.join(__dirname, '../../public/dist/.vite/manifest.json'), 'utf8'),
  ) as Record<string, { file: string }>;
  const entry = manifest['node_modules/y11n-image-compare/dist/index.js'];
  if (!entry) throw new Error('the y11n chunk is not in the Vite manifest');
  return `/public/dist/${entry.file}`;
}

/** Records every y11n-diff-change the mounted host dispatches */
async function recordDiffEvents(page: Page) {
  await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
  await page.evaluate((sel) => {
    const host = document.querySelector(sel)!;
    (window as unknown as { diffLog: unknown[] }).diffLog = [];
    host.addEventListener('y11n-diff-change', (e) => (window as unknown as { diffLog: unknown[] }).diffLog.push((e as CustomEvent).detail));
  }, HOST);
}

const lastOf = <T,>(list: T[]): T => list[list.length - 1]!;

const diffLog = (page: Page) => page.evaluate(() => (window as unknown as { diffLog: DiffDetail[] }).diffLog.slice());

/** Shadow-rendered images in Side-by-Side: [versionId, decoded, label] in pane order */
async function renderedPanes(page: Page) {
  return page.evaluate((sel) => {
    const host = document.querySelector(sel)!;
    return [...host.shadowRoot!.querySelectorAll<HTMLElement>('.sbs-pane:not([hidden])')].map((pane) => {
      const img = pane.querySelector('img') as HTMLImageElement;
      return {
        version: new URL(img.src).searchParams.get('versionId'),
        decoded: img.complete && img.naturalWidth > 0,
        name: pane.querySelector('.sbs-pane-name')?.textContent ?? '',
      };
    });
  }, HOST);
}

test.describe.serial('compare page: y11n-image-compare integration', () => {
  let runId: number;
  let categoryId: number;
  let resourceId: number;
  let textResourceId: number;
  let ids: { v1: number; v2: number };
  let fixtureDir: string;

  test.beforeAll(async ({ apiClient, request, baseURL }) => {
    runId = Date.now() + Math.floor(Math.random() * 100000);
    fixtureDir = fs.mkdtempSync(path.join(os.tmpdir(), 'compare-y11n-'));
    const marker = [runId % 251, (runId >> 8) % 251, (runId >> 16) % 251] as [number, number, number];
    // Exactly the right half differs; a per-run marker pixel (same in both) keeps the files unique
    const red = png(200, 100, (x, y) => (x === 0 && y === 0 ? marker : [255, 0, 0]));
    const half = png(200, 100, (x, y) => (x === 0 && y === 0 ? marker : x >= 100 ? [0, 0, 255] : [255, 0, 0]));
    const redPath = path.join(fixtureDir, `red-${runId}.png`);
    fs.writeFileSync(redPath, red);

    const category = await apiClient.createCategory(`Y11n Compare ${runId}`, 'y11n compare integration');
    categoryId = category.ID;
    const group = await apiClient.createGroup({ name: `Y11n Compare Owner ${runId}`, categoryId: category.ID });
    const resource = await apiClient.createResource({
      filePath: redPath,
      contentType: 'image/png',
      exactBytes: true,
      name: `Y11n Pair ${runId}`,
      ownerId: group.ID,
    });
    resourceId = resource.ID;
    const up = await request.post(`${baseURL}/v1/resource/versions?resourceId=${resourceId}`, {
      multipart: { file: { name: `half-${runId}.png`, mimeType: 'image/png', buffer: half }, comment: 'Right half changed' },
    });
    expect(up.ok()).toBeTruthy();
    const list = (await (await request.get(`${baseURL}/v1/resource/versions?resourceId=${resourceId}`)).json()) as Array<{ id: number; versionNumber: number }>;
    const byNumber = Object.fromEntries(list.map((v) => [v.versionNumber, v.id]));
    ids = { v1: byNumber[1]!, v2: byNumber[2]! };

    const textPath = path.join(fixtureDir, `text-${runId}.txt`);
    fs.writeFileSync(textPath, `first ${runId}\n`);
    const text = await apiClient.createResource({ filePath: textPath, contentType: 'text/plain', exactBytes: true, name: `Y11n Text ${runId}`, ownerId: group.ID });
    textResourceId = text.ID;
    const up2 = await request.post(`${baseURL}/v1/resource/versions?resourceId=${textResourceId}`, {
      multipart: { file: { name: `text2-${runId}.txt`, mimeType: 'text/plain', buffer: Buffer.from(`second ${runId}\n`) }, comment: 'Second' },
    });
    expect(up2.ok()).toBeTruthy();
  });

  const pairUrl = () => `/resource/compare?r1=${resourceId}&v1=1&r2=${resourceId}&v2=2`;

  test('mounts the component with both versions decoded, in URL order, labelled with the panel titles', async ({ page }) => {
    await page.goto(pairUrl());
    const host = page.locator(HOST);
    await expect(host).toHaveCount(1);
    expect(await page.evaluate(() => customElements.get('y11n-image-compare') !== undefined)).toBe(true);
    await expect.poll(async () => (await renderedPanes(page)).every((p) => p.decoded)).toBe(true);
    const panes = await renderedPanes(page);
    expect(panes.map((p) => p.version)).toEqual([String(ids.v1), String(ids.v2)]);
    const titles = await page.locator('.compare-image-slot').evaluate((s) => [s.getAttribute('data-title-1'), s.getAttribute('data-title-2')]);
    expect(panes.map((p) => p.name)).toEqual(titles);
    await expect(host).toHaveAttribute('fit', 'none');
    await expect(host).toHaveAttribute('fit-reference', 'largest');
    await expect(host).toHaveAttribute('theme', 'light');

    // The page swap reloads with the sides exchanged
    await page.locator('.compare-swap-btn').first().click();
    await page.waitForURL(/v1=2/);
    await expect.poll(async () => (await renderedPanes(page)).map((p) => p.version)).toEqual([String(ids.v2), String(ids.v1)]);
  });

  test('Changed pixels: hidden cold, exactly 50% once Difference settles, kept outside it, hidden when stale', async ({ page }) => {
    await page.goto(pairUrl());
    await recordDiffEvents(page);
    const stat = page.locator('.compare-stat', { hasText: 'Changed pixels' });
    await expect(stat).toBeHidden();
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect.poll(async () => (await diffLog(page)).find((d) => d.status === 'ready')?.label).toBe('50%');
    const ready = (await diffLog(page)).find((d) => d.status === 'ready')!;
    expect(ready.percentChanged).toBe(50);
    await expect(stat).toBeVisible();
    await expect(stat).toContainText('50%');
    // The panel shows the same settled value
    await expect(page.locator(`${HOST} [data-ref="diff-metrics"]`)).toContainText('50%');

    await page.locator(`${HOST} [data-mode="side-by-side"]`).click();
    await expect(stat).toContainText('50%');

    // Flip changes the measured pair's order: stale, the stat hides
    await page.locator(`${HOST} [data-ref="swap-pair-btn"]`).click();
    await expect(stat).toBeHidden();
    expect(lastOf(await diffLog(page)).status).toBe('stale');

    // Back in Difference a new result (new revision) brings it back
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect.poll(async () => (await diffLog(page)).filter((d) => d.status === 'ready').length).toBe(2);
    expect(lastOf(await diffLog(page)).revision).toBe(ready.revision + 1);
    await expect(stat).toContainText('50%');
  });

  test('Blink leaves the banner and the measurement alone', async ({ page }) => {
    await page.goto(pairUrl());
    await recordDiffEvents(page);
    const stat = page.locator('.compare-stat', { hasText: 'Changed pixels' });
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect(stat).toContainText('50%');
    const before = (await diffLog(page)).length;
    await page.locator(`${HOST} [data-mode="toggle"]`).click();
    const blink = page.locator(`${HOST} [data-ref="blink-btn"]`);
    await blink.click();
    await expect(blink).toHaveAttribute('aria-pressed', 'true');
    await page.waitForTimeout(1500);
    await blink.click();
    await page.waitForTimeout(500);
    await expect(stat).toContainText('50%');
    expect((await diffLog(page)).length).toBe(before);
  });

  test('a pair dropping to one image is unavailable/too-few-images and hides the stat', async ({ page }) => {
    await page.goto(pairUrl());
    await recordDiffEvents(page);
    const stat = page.locator('.compare-stat', { hasText: 'Changed pixels' });
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect(stat).toContainText('50%');
    const revision = lastOf(await diffLog(page)).revision;
    await page.evaluate((sel) => {
      const host = document.querySelector(sel) as HTMLElement & { images: unknown[] };
      host.images = host.images.slice(0, 1);
    }, HOST);
    const last = lastOf(await diffLog(page));
    expect(last).toMatchObject({ status: 'unavailable', reason: 'too-few-images', revision });
    await expect(stat).toBeHidden();
  });

  test('a failed chunk leaves an announced notice with working download links, and no images', async ({ page }) => {
    const url = await chunkUrl();
    let versionRequests = 0;
    page.on('request', (r) => {
      if (r.url().includes('/v1/resource/version/file')) versionRequests++;
    });
    await page.route(`**${url}`, (route) => route.abort());
    await page.goto(pairUrl());
    const notice = page.locator('.compare-image-failure');
    await expect(notice).toHaveText('The image comparison could not load.');
    await expect(notice).toHaveAttribute('role', 'status');
    await expect(page.locator(HOST)).toHaveCount(0);
    expect(versionRequests).toBe(0);
    const links = page.locator('.compare-image-downloads a');
    await expect(links).toHaveCount(2);
    await expect(links.nth(0)).toHaveAttribute('href', `/v1/resource/version/file?versionId=${ids.v1}`);
    const download = page.waitForEvent('download');
    await links.nth(0).click();
    expect((await download).suggestedFilename()).toBeTruthy();
    // The page's own controls still work
    await expect(page.locator('.compare-swap-btn').first()).toBeEnabled();
  });

  test('a conflicting registration creates nothing and shows the fallback', async ({ page }) => {
    await page.addInitScript(() => {
      customElements.define(
        'y11n-image-compare',
        class extends HTMLElement {
          connectedCallback() {
            this.attachShadow({ mode: 'open' }).innerHTML = '<p id="impostor">impostor</p>';
          }
        },
      );
    });
    const errors: string[] = [];
    page.on('console', (m) => {
      if (m.type() === 'error') errors.push(m.text());
    });
    await page.goto(pairUrl());
    await expect(page.locator('.compare-image-failure')).toHaveText('The image comparison could not load.');
    await expect(page.locator('[data-compare-image] y11n-image-compare')).toHaveCount(0);
    expect(errors.some((e) => e.includes('registered by another script'))).toBe(true);
    expect(await page.evaluate(() => (window as unknown as { Alpine: { store: (n: string) => { label: unknown } } }).Alpine.store('comparePixelDiff').label)).toBeNull();
  });

  test('pages without an image comparison load no y11n code', async ({ page }) => {
    const url = await chunkUrl();
    let requested = false;
    page.on('request', (r) => {
      if (r.url().includes(url)) requested = true;
    });
    for (const target of [
      `/resource/compare?r1=${textResourceId}&v1=1&r2=${textResourceId}&v2=2`,
      `/resource/compare?r1=${resourceId}&v1=1&r2=${resourceId}&v2=1`,
      `/resource/compare?r1=${resourceId}`,
    ]) {
      await page.goto(target);
      await page.waitForLoadState('load');
      expect(await page.evaluate(() => customElements.get('y11n-image-compare'))).toBeUndefined();
    }
    expect(requested).toBe(false);
  });

  test('while Help is open, Global Search is refused with a notice inside Help; Escape closes Help', async ({ page }) => {
    await page.goto(pairUrl());
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    const helpBtn = page.locator(`${HOST} [data-action="open-help"]`);
    await helpBtn.click();
    const help = page.locator(`${HOST} [data-ref="shortcuts-dialog"]`);
    await expect(help).toBeVisible();
    expect(await help.evaluate((d) => d.matches(':modal'))).toBe(true);
    await page.keyboard.press('ControlOrMeta+k');
    await expect(page.getByRole('dialog', { name: 'Search' })).toHaveCount(0);
    await expect(help.locator('[data-modal-refusal]')).not.toHaveText('');
    await page.keyboard.press('Escape');
    await expect(help).toBeHidden();
    await expect(helpBtn).toBeFocused();
  });

  test('the fallback Help blocks Search even with focus outside it', async ({ page }) => {
    await page.addInitScript(() => {
      HTMLDialogElement.prototype.showModal = function () {
        throw new Error('forced fallback');
      };
    });
    await page.goto(pairUrl());
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    await page.locator(`${HOST} [data-action="open-help"]`).click();
    const help = page.locator(`${HOST} [data-ref="shortcuts-dialog"]`);
    await expect(help).toHaveAttribute('aria-modal', 'true');
    // Focus leaves Help without closing it (only the focus-independent check can see Help now)
    await page.evaluate((sel) => {
      const host = document.querySelector(sel)!;
      (host.shadowRoot!.activeElement as HTMLElement | null)?.blur();
    }, HOST);
    expect(await page.evaluate(() => document.activeElement === document.body)).toBe(true);
    await page.keyboard.press('ControlOrMeta+k');
    await expect(page.getByRole('dialog', { name: 'Search' })).toHaveCount(0);
    await expect(help).toHaveAttribute('open', '');
    // y11n 0.4.0 closes the fallback on a backdrop click
    await page.mouse.click(3, 3);
    await expect(help).not.toHaveAttribute('open', '');
  });

  test('hostile titles are text everywhere', async ({ page, apiClient, request, baseURL }) => {
    const hostile = `"><img src=x onerror=window.__xss=1> ${runId}`;
    const redPath = path.join(fixtureDir, `hostile-${runId}.png`);
    fs.writeFileSync(redPath, png(40, 20, (x, y) => (x === 1 && y === 1 ? [runId % 200, 3, 4] : [10, 20, 30])));
    const group = await apiClient.createGroup({ name: `Hostile owner ${runId}`, categoryId });
    const a = await apiClient.createResource({ filePath: redPath, contentType: 'image/png', exactBytes: true, name: hostile, ownerId: group.ID });
    const bPath = path.join(fixtureDir, `hostile-b-${runId}.png`);
    fs.writeFileSync(bPath, png(40, 20, (x, y) => (x === 1 && y === 1 ? [runId % 200, 3, 5] : [10, 20, 31])));
    const b = await apiClient.createResource({ filePath: bPath, contentType: 'image/png', exactBytes: true, name: `${hostile} B`, ownerId: group.ID });
    void request;
    void baseURL;
    await page.goto(`/resource/compare?r1=${a.ID}&v1=1&r2=${b.ID}&v2=1`);
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    const names = await page.evaluate((sel) => {
      const host = document.querySelector(sel)!;
      return {
        region: host.shadowRoot!.querySelector('.root')!.getAttribute('aria-label'),
        panes: [...host.shadowRoot!.querySelectorAll('.sbs-pane-name')].map((n) => n.textContent),
        injected: document.querySelectorAll('img[src="x"]').length + host.shadowRoot!.querySelectorAll('img[src="x"]').length,
        xss: (window as unknown as { __xss?: unknown }).__xss,
      };
    }, HOST);
    expect(names.region).toContain('"><img src=x onerror=window.__xss=1>');
    expect(names.panes.some((n) => n?.includes('"><img src=x onerror=window.__xss=1>'))).toBe(true);
    expect(names.injected).toBe(0);
    expect(names.xss).toBeUndefined();
  });

  test('axe: the component and the banner in all six modes, and with Blink running', async ({ page }) => {
    await page.goto(pairUrl());
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    const audit = async (context: string) => {
      const results = await new AxeBuilder({ page })
        .include('[data-compare-image]')
        .include('.compare-summary')
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
      expect(results.violations, `${context}: ${JSON.stringify(results.violations, null, 2)}`).toEqual([]);
    };
    for (const mode of ['side-by-side', 'toggle', 'fade', 'wipe', 'onion-skin', 'difference']) {
      await page.locator(`${HOST} [data-mode="${mode}"]`).click();
      await expect(page.locator(`${HOST} [data-mode="${mode}"]`)).toHaveAttribute('aria-pressed', 'true');
      await audit(mode);
    }
    await page.locator(`${HOST} [data-mode="toggle"]`).click();
    await page.locator(`${HOST} [data-ref="blink-btn"]`).click();
    await audit('toggle with Blink running');
  });

  test('Wipe: Tab reaches the named divider control; arrows move it', async ({ page }) => {
    await page.goto(pairUrl());
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    await page.locator(`${HOST} [data-mode="wipe"]`).click();
    const range = page.locator(`${HOST} [data-ref="wipe-range"]`);
    await range.focus();
    await expect(range).toHaveAccessibleName('Wipe divider');
    await page.keyboard.press('ArrowRight');
    await expect(page.locator(HOST)).toHaveAttribute('wipe', '52');
  });

  test('a paste upload morph remounts the component, clears the banner and picks up a new title', async ({ page, apiClient, request, baseURL }) => {
    // Cross-resource, so the pane titles are the resource names (a rename changes them)
    const group = await apiClient.createGroup({ name: `Y11n Paste Owner ${runId}`, categoryId });
    const aPath = path.join(fixtureDir, `paste-a-${runId}.png`);
    fs.writeFileSync(aPath, png(60, 40, (x, y) => (x === 2 && y === 2 ? [runId % 200, 9, 9] : [200, 10, 10])));
    const bPath = path.join(fixtureDir, `paste-b-${runId}.png`);
    fs.writeFileSync(bPath, png(60, 40, (x, y) => (x === 2 && y === 2 ? [runId % 200, 9, 9] : x >= 30 ? [10, 10, 200] : [200, 10, 10])));
    const a = await apiClient.createResource({ filePath: aPath, contentType: 'image/png', exactBytes: true, name: `Paste A ${runId}`, ownerId: group.ID });
    const b = await apiClient.createResource({ filePath: bPath, contentType: 'image/png', exactBytes: true, name: `Paste B ${runId}`, ownerId: group.ID });

    await page.goto(`/resource/compare?r1=${a.ID}&v1=1&r2=${b.ID}&v2=1&ownerId=${group.ID}`);
    await recordDiffEvents(page);
    const stat = page.locator('.compare-stat', { hasText: 'Changed pixels' });
    await page.locator(`${HOST} [data-mode="difference"]`).click();
    await expect(stat).toContainText('50%');
    await page.evaluate((sel) => ((document.querySelector(sel) as HTMLElement & { __first?: boolean }).__first = true), HOST);

    // Rename B between renders, then paste-upload, which morphs .main without a reload
    const renamed = `Paste B renamed ${runId}`;
    const rename = await request.post(`${baseURL}/v1/resource/editName?id=${b.ID}`, { form: { name: renamed } });
    expect(rename.ok()).toBeTruthy();
    await page.evaluate(() => ((window as unknown as { __noReload: boolean }).__noReload = true));
    await page.evaluate(() => {
      const bytes = Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC'), (c) => c.charCodeAt(0));
      const dt = new DataTransfer();
      dt.items.add(new File([bytes], `paste-${Date.now()}.png`, { type: 'image/png' }));
      const event = new Event('paste', { bubbles: true, cancelable: true });
      Object.defineProperty(event, 'clipboardData', { value: dt });
      window.dispatchEvent(event);
    });
    const modal = page.locator('[role="dialog"][aria-labelledby="paste-upload-title"]');
    await expect(modal).toBeVisible();
    await modal.locator('button:has-text("Upload")').click();
    await expect(modal).not.toBeVisible({ timeout: 15000 });

    // Same document (no reload), a new mounted element, banner cleared, new title rendered
    expect(await page.evaluate(() => (window as unknown as { __noReload?: boolean }).__noReload)).toBe(true);
    await expect.poll(() => page.evaluate((sel) => {
      const el = document.querySelector(sel) as (HTMLElement & { __first?: boolean }) | null;
      return el ? (el.__first ? 'old' : 'new') : 'none';
    }, HOST)).toBe('new');
    await expect(stat).toBeHidden();
    await expect.poll(async () => (await renderedPanes(page)).map((p) => p.name)).toContain(renamed);
    await expect.poll(async () => (await renderedPanes(page)).every((p) => p.decoded)).toBe(true);
  });

  test('the version panel\'s Compare Selected lands on the component with both versions decoded', async ({ page }) => {
    await page.goto(`/resource?id=${resourceId}`);
    const versions = page.locator('details:has(summary:has-text("Versions"))');
    if ((await versions.getAttribute('open')) === null) await page.locator('summary:has-text("Versions")').click();
    await versions.getByRole('button', { name: 'Compare' }).click();
    const link = versions.locator('a:has-text("Compare Selected")');
    await expect(link).toBeVisible();
    await link.click();
    await page.waitForURL(/\/resource\/compare/);
    await expect.poll(async () => (await renderedPanes(page)).every((p) => p.decoded)).toBe(true);
    expect((await renderedPanes(page)).map((p) => p.version)).toEqual([String(ids.v1), String(ids.v2)]);
  });

  test('a paste while Help is open is refused inside Help', async ({ page, apiClient }) => {
    const group = await apiClient.createGroup({ name: `Y11n Help Paste ${runId}`, categoryId });
    await page.goto(`${pairUrl()}&ownerId=${group.ID}`);
    await page.waitForFunction((sel) => document.querySelector(sel) !== null, HOST);
    await page.locator(`${HOST} [data-action="open-help"]`).click();
    const help = page.locator(`${HOST} [data-ref="shortcuts-dialog"]`);
    await expect(help).toBeVisible();
    await page.evaluate(() => {
      const event = new Event('paste', { bubbles: true, cancelable: true });
      Object.defineProperty(event, 'clipboardData', {
        value: { files: [], items: [], types: ['text/plain'], getData: (t: string) => (t === 'text/plain' ? 'pasted words' : '') },
      });
      window.dispatchEvent(event);
    });
    await expect(help.locator('[data-modal-refusal]')).toHaveText('Close this dialog first to upload pasted content.');
    await expect(page.locator('[role="dialog"][aria-labelledby="paste-upload-title"]')).toBeHidden();
  });
});
