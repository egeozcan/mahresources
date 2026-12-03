import { test, expect } from '../../fixtures/base.fixture';
import fs from 'fs';
import os from 'os';
import path from 'path';
import zlib from 'zlib';

/**
 * Covers the compare-page defects found in the 2026-08-25 review that had no
 * existing coverage: the PDF panel downloading its files on load, the split diff
 * failing to align, the picker not naming what it holds, the empty layout
 * sidebar, and the dead end at `/resource/compare?r1=<id>`.
 */
test.describe.serial('compare page teardown fixes', () => {
  let runId: number;
  let categoryId: number;
  let ownerGroupId: number;
  let fixtureDir: string;
  let textResourceId: number;
  let pdfResourceId: number;
  let imageResourceId: number;
  let dimensionlessId: number;
  let foldResourceId: number;

  const CONFIG_V1 = [
    '{',
    '  "service": "mahresources",',
    '  "database": {',
    '    "type": "SQLITE",',
    '    "maxConnections": 10',
    '  },',
    '  "features": {',
    '    "fts": true,',
    '    "plugins": false',
    '  }',
    '}',
    '',
  ].join('\n');

  const CONFIG_V2 = [
    '{',
    '  "service": "mahresources",',
    '  "database": {',
    '    "type": "POSTGRES",',
    '    "maxConnections": 25,',
    '    "readOnlyDsn": "postgres://replica"',
    '  },',
    '  "features": {',
    '    "fts": true,',
    '    "plugins": true',
    '  }',
    '}',
    '',
  ].join('\n');

  /**
   * A long log with two edits in it, so the unchanged runs between them are long
   * enough to collapse. Folding only appears above MIN_FOLD_LINES.
   */
  function longLog(marker: string, edits: Record<number, string>): string {
    const lines: string[] = [];
    for (let i = 1; i <= 200; i++) {
      lines.push(edits[i] ?? `2026-08-25 12:00:${String(i % 60).padStart(2, '0')} indexed batch ${i} of 200 (${marker})`);
    }
    return lines.join('\n') + '\n';
  }

  /** A one-page PDF, hand-assembled so the suite needs no binary fixture. */
  function tinyPdf(text: string): Buffer {
    const content = `BT /F1 24 Tf 72 700 Td (${text}) Tj ET`;
    const objects = [
      '<< /Type /Catalog /Pages 2 0 R >>',
      '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
      '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>',
      `<< /Length ${content.length} >>\nstream\n${content}\nendstream`,
      '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
    ];
    let out = '%PDF-1.4\n';
    const offsets: number[] = [];
    objects.forEach((body, i) => {
      offsets.push(out.length);
      out += `${i + 1} 0 obj\n${body}\nendobj\n`;
    });
    const xref = out.length;
    out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
    for (const offset of offsets) out += `${String(offset).padStart(10, '0')} 00000 n \n`;
    out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
    return Buffer.from(out, 'latin1');
  }

  /**
   * A solid-colour PNG. Built rather than borrowed from test-assets so the two
   * images have known, deliberately different dimensions — the overlay modes are
   * about exactly that — and so their bytes cannot collide with another spec's.
   */
  function solidPng(width: number, height: number, rgb: [number, number, number]): Buffer {
    const chunk = (type: string, body: Buffer) => {
      const length = Buffer.alloc(4);
      length.writeUInt32BE(body.length);
      const typed = Buffer.concat([Buffer.from(type, 'ascii'), body]);
      const crc = Buffer.alloc(4);
      crc.writeUInt32BE(zlib.crc32 ? zlib.crc32(typed) : crc32(typed));
      return Buffer.concat([length, typed, crc]);
    };

    const ihdr = Buffer.alloc(13);
    ihdr.writeUInt32BE(width, 0);
    ihdr.writeUInt32BE(height, 4);
    ihdr[8] = 8;   // bit depth
    ihdr[9] = 2;   // colour type: truecolour
    const raw = Buffer.alloc(height * (1 + width * 3));
    for (let y = 0; y < height; y++) {
      const row = y * (1 + width * 3);
      raw[row] = 0; // no filter
      for (let x = 0; x < width; x++) {
        raw[row + 1 + x * 3] = rgb[0];
        raw[row + 2 + x * 3] = rgb[1];
        raw[row + 3 + x * 3] = rgb[2];
      }
    }
    return Buffer.concat([
      Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
      chunk('IHDR', ihdr),
      chunk('IDAT', zlib.deflateSync(raw)),
      chunk('IEND', Buffer.alloc(0)),
    ]);
  }

  /** CRC-32, for Node versions without zlib.crc32. */
  function crc32(buf: Buffer): number {
    let c = ~0;
    for (let i = 0; i < buf.length; i++) {
      c ^= buf[i];
      for (let k = 0; k < 8; k++) c = (c >>> 1) ^ (0xedb88320 & -(c & 1));
    }
    return (~c) >>> 0;
  }

  /**
   * The same PNG wrapped as an icon. The server sniffs the type and stores
   * `image/x-icon`, which reaches the image comparator, but no decoder in the
   * binary can read an icon's header — so the version rows carry no width or
   * height. That is the state the overlay modes have to survive, and it is not
   * reachable with any format Go can measure.
   */
  function pngIcon(width: number, height: number, rgb: [number, number, number]): Buffer {
    const png = solidPng(width, height, rgb);
    const dir = Buffer.alloc(6);
    dir.writeUInt16LE(1, 2); // type: icon
    dir.writeUInt16LE(1, 4); // one image
    const entry = Buffer.alloc(16);
    entry[0] = width >= 256 ? 0 : width;
    entry[1] = height >= 256 ? 0 : height;
    entry.writeUInt16LE(1, 4);  // colour planes
    entry.writeUInt16LE(32, 6); // bits per pixel
    entry.writeUInt32LE(png.length, 8);
    entry.writeUInt32LE(22, 12); // payload offset
    return Buffer.concat([dir, entry, png]);
  }

  /** Writes a fixture and hands back its path, since createResource takes a path. */
  function fixture(name: string, body: Buffer | string): string {
    const target = path.join(fixtureDir, name);
    fs.writeFileSync(target, body);
    return target;
  }

  async function uploadVersion(
    request: any,
    baseURL: string,
    resourceId: number,
    name: string,
    mimeType: string,
    buffer: Buffer,
    comment: string,
  ) {
    const response = await request.post(`${baseURL}/v1/resource/versions?resourceId=${resourceId}`, {
      multipart: { file: { name, mimeType, buffer }, comment },
    });
    expect(response.ok()).toBeTruthy();
  }

  test.beforeAll(async ({ apiClient, request, baseURL }) => {
    runId = Date.now() + Math.floor(Math.random() * 100000);
    fixtureDir = fs.mkdtempSync(path.join(os.tmpdir(), 'compare-teardown-'));

    const category = await apiClient.createCategory(
      `Teardown Category ${runId}`,
      'Category for compare teardown regressions',
    );
    categoryId = category.ID;

    const group = await apiClient.createGroup({ name: `Teardown Owner ${runId}`, categoryId });
    ownerGroupId = group.ID;

    const textResource = await apiClient.createResource({
      filePath: fixture('config.json', CONFIG_V1 + `\n// ${runId}\n`),
      contentType: 'application/json',
      exactBytes: true,
      name: `Teardown Config ${runId}`,
      ownerId: ownerGroupId,
    });
    textResourceId = textResource.ID;
    await uploadVersion(
      request, baseURL!, textResourceId, 'config-v2.json', 'application/json',
      Buffer.from(CONFIG_V2 + `\n// ${runId}\n`), 'Switch to Postgres',
    );

    const pdfResource = await apiClient.createResource({
      filePath: fixture('report.pdf', tinyPdf(`Teardown draft ${runId}`)),
      contentType: 'application/pdf',
      exactBytes: true,
      name: `Teardown Report ${runId}`,
      ownerId: ownerGroupId,
    });
    pdfResourceId = pdfResource.ID;
    await uploadVersion(
      request, baseURL!, pdfResourceId, 'report-v2.pdf', 'application/pdf',
      tinyPdf(`Teardown final ${runId}`), 'Final revisions',
    );

    const imageResource = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-27.png'),
      name: `Teardown Image ${runId}`,
      ownerId: ownerGroupId,
    });
    imageResourceId = imageResource.ID;

    // A long log, for the collapsed-context controls.
    const foldResource = await apiClient.createResource({
      filePath: fixture('indexer.log', longLog(`run ${runId}`, {})),
      contentType: 'text/plain',
      exactBytes: true,
      name: `Teardown Log ${runId}`,
      ownerId: ownerGroupId,
    });
    foldResourceId = foldResource.ID;
    await uploadVersion(
      request, baseURL!, foldResourceId, 'indexer-v2.log', 'text/plain',
      Buffer.from(longLog(`run ${runId}`, { 40: 'ERROR could not open shard 3', 150: 'WARN retrying shard 7' })),
      'Second log',
    );

    // A third image resource whose versions carry no dimensions at all.
    const dimensionless = await apiClient.createResource({
      filePath: fixture('iconless-v1.ico', pngIcon(80, 60, [40, 140, 90])),
      exactBytes: true,
      name: `Teardown Iconless ${runId}`,
      ownerId: ownerGroupId,
    });
    dimensionlessId = dimensionless.ID;
    await uploadVersion(
      request, baseURL!, dimensionlessId, 'iconless-v2.ico', 'image/x-icon',
      pngIcon(120, 40, [200, 80, 40]), 'Second icon version',
    );
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of [textResourceId, pdfResourceId, imageResourceId, dimensionlessId, foldResourceId]) {
      if (id) {
        try { await apiClient.deleteResource(id); } catch { /* already gone */ }
      }
    }
    if (ownerGroupId) {
      try { await apiClient.deleteGroup(ownerGroupId); } catch { /* already gone */ }
    }
    if (categoryId) {
      try { await apiClient.deleteCategory(categoryId); } catch { /* already gone */ }
    }
    if (fixtureDir) {
      fs.rmSync(fixtureDir, { recursive: true, force: true });
    }
  });

  // Both frames were rendered up front and merely hidden, so the browser fetched
  // both PDFs on load — and the response is an attachment, so it downloaded them.
  test('opening a PDF comparison downloads nothing', async ({ page }) => {
    const downloads: string[] = [];
    page.on('download', (d) => downloads.push(d.suggestedFilename()));

    await page.goto(`/resource/compare?r1=${pdfResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await expect(page.getByRole('button', { name: /Load in viewer/ })).toBeVisible({ timeout: 10000 });
    await page.waitForTimeout(1500);

    expect(downloads).toEqual([]);
    expect(await page.locator('iframe').count()).toBe(0);
  });

  // The version-file route answers with X-Frame-Options: DENY and an attachment
  // disposition, so the framed viewer could never render. Inline is opt-in and
  // safelisted to PDFs.
  test('the PDF viewer loads on request and can be closed again', async ({ page, request, baseURL }) => {
    await page.goto(`/resource/compare?r1=${pdfResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');

    await page.getByRole('button', { name: /Load in viewer/ }).click();

    const frames = page.locator('iframe');
    await expect(frames).toHaveCount(2);
    const sources = await frames.evaluateAll((els) => els.map((e) => (e as HTMLIFrameElement).src));
    for (const src of sources) {
      expect(src).toContain('disposition=inline');
    }

    // Whether a frame paints depends on the browser having a PDF viewer, which
    // the bundled Chromium does not. What this page controls is the response:
    // an attachment cannot render in a frame, and X-Frame-Options: DENY blocks
    // the frame outright. Both had to change for the viewer to work at all.
    for (const src of sources) {
      const response = await request.get(src.replace(baseURL!, baseURL!));
      expect(response.ok()).toBeTruthy();
      expect(response.headers()['content-disposition']).toContain('inline');
      expect(response.headers()['x-frame-options']).toBe('SAMEORIGIN');
    }

    // The button used to remove itself, stranding the reader in the viewer.
    await page.getByRole('button', { name: /Close viewer/ }).click();
    await expect(page.locator('iframe')).toHaveCount(0);
  });

  test('an inline disposition is refused for anything but a PDF', async ({ request, baseURL }) => {
    const versions = await (await request.get(`${baseURL}/v1/resource/versions?resourceId=${imageResourceId}`)).json();
    const response = await request.get(
      `${baseURL}/v1/resource/version/file?versionId=${versions[0].id}&disposition=inline`,
    );
    expect(response.ok()).toBeTruthy();
    // Arbitrary uploads served inline and same-origin-framable are stored XSS.
    expect(response.headers()['content-disposition']).toContain('attachment');
    expect(response.headers()['x-frame-options']).toBe('DENY');
  });

  // The padding rows were emitted but rendered at zero height, so the two
  // columns drifted apart exactly where a diff needs them together.
  test('the split diff lines its two columns up', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await page.getByRole('radio', { name: 'Side by side' }).click();

    const columns = page.locator('.compare-diff--split');
    await expect(columns).toHaveCount(2);

    const rowTops = await page.evaluate(() => {
      const [left, right] = [...document.querySelectorAll('.compare-diff--split')];
      const tops = (root: Element) =>
        [...root.querySelectorAll('.compare-diff-line')].map((r) => Math.round(r.getBoundingClientRect().top));
      return { left: tops(left), right: tops(right) };
    });

    expect(rowTops.left.length).toBe(rowTops.right.length);
    expect(rowTops.left).toEqual(rowTops.right);
  });

  test('a changed line marks only the part that changed', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await expect(page.locator('.compare-diff-line').first()).toBeVisible({ timeout: 10000 });

    const marked = page.locator('.compare-word--removed, .compare-word--added');
    await expect(marked.first()).toBeVisible();
    const texts = await marked.allTextContents();
    expect(texts.join(' ')).toMatch(/SQLITE|POSTGRES|10|25/);
  });

  test('the diff can be navigated and copied', async ({ page, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await expect(page.locator('.compare-diff-line').first()).toBeVisible({ timeout: 10000 });

    await expect(page.locator('.compare-nav-count')).toContainText(/change/);
    await page.getByRole('button', { name: 'Next change' }).click();
    await expect(page.locator('.compare-diff-row--active').first()).toBeVisible();

    await page.getByRole('button', { name: /Copy the diff as a patch/ }).click();
    const clipboard = await page.evaluate(() => navigator.clipboard.readText());
    expect(clipboard).toContain('-    "type": "SQLITE",');
    expect(clipboard).toContain('+    "type": "POSTGRES",');
  });

  // The pickers were a copy of the shared autocompleter with the selected-item
  // chips and every combobox attribute left out, so the page never said what it
  // was comparing and a screen reader was told nothing when results appeared.
  test('the pickers name what they hold and behave as comboboxes', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');

    await expect(page.getByText(`Teardown Config ${runId}`).first()).toBeVisible({ timeout: 10000 });

    const leftInput = page.getByRole('combobox', { name: 'Left resource' });
    await expect(leftInput).toHaveAttribute('aria-expanded', 'false');
    await expect(leftInput).toHaveAttribute('aria-controls', /listbox/);
    await expect(page.locator('#compare-left-resource-listbox')).toHaveAttribute('role', 'listbox');
  });

  // The layout reserves a 400px sidebar for any page that does not opt out, and
  // this is the page that most wants the width.
  test('no empty sidebar column is reserved', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');

    const width = await page.evaluate(() => {
      const aside = document.querySelector('.sidebar');
      return aside ? aside.getBoundingClientRect().width : 0;
    });
    expect(width).toBe(0);
  });

  // A resource-details Compare link names only its left resource. It must wait
  // for the reader to choose the right resource, while priming the left side to
  // the current version; silently comparing the resource with itself makes the
  // resource picker look filled when no comparator was chosen.
  test('a URL naming only a resource waits for a second resource', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}`);
    await page.waitForLoadState('load');

    const url = new URL(page.url());
    expect(url.searchParams.get('v1')).toBeNull();
    expect(url.searchParams.get('v2')).toBeNull();
    await expect(page.getByText(`Teardown Config ${runId}`).first()).toBeVisible();
    await expect(page.getByRole('combobox', { name: 'Right resource' })).toHaveValue('');
    await expect(page.getByRole('combobox', { name: 'Left version' })).toBeDisabled();
    await expect(page.getByRole('combobox', { name: 'Left version' })).toHaveValue('2');
    await expect(page.getByRole('combobox', { name: 'Right version' })).toBeDisabled();
    await expect(page.getByText('Ready to Compare')).toBeVisible();
    await expect(page.locator('summary:has-text("Metadata")')).toHaveCount(0);
  });

  // Deciding the comparator from the left-hand version alone sent a JSON versus
  // PNG comparison to the text diff, which printed the image's bytes as lines.
  test('two different file types fall back to the binary panel', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&r2=${imageResourceId}&v2=1`);
    await page.waitForLoadState('load');

    await expect(page.locator('summary:has-text("Metadata")')).toBeVisible({ timeout: 10000 });
    await expect(page.getByText('different file types')).toBeVisible();
    await expect(page.locator('.compare-diff-line')).toHaveCount(0);
  });

  // A dimension of 0 means "this file has no dimensions", not a measurement.
  test('a file with no dimensions has no dimensions card', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await expect(page.locator('summary:has-text("Metadata")')).toBeVisible({ timeout: 10000 });

    await expect(page.locator('.compare-meta-card-label:has-text("Dimensions")')).toHaveCount(0);
  });

  // The +/- prefix is aria-hidden and the colour is not read at all, so without
  // a label in the gutter a diff is announced as line numbers and text with no
  // indication of what changed.
  test('diff rows announce whether they were added or removed', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await expect(page.locator('.compare-diff--unified')).toBeVisible();

    const labels = await page.evaluate(() =>
      [...document.querySelectorAll('.compare-diff--unified .compare-diff-line')]
        .map((row) => row.querySelector('.compare-diff-num')?.getAttribute('aria-label'))
        .filter(Boolean));

    expect(labels.some((l) => /^Added line \d+$/.test(l!))).toBe(true);
    expect(labels.some((l) => /^Removed line \d+$/.test(l!))).toBe(true);
    expect(labels.some((l) => /^Unchanged line \d+$/.test(l!))).toBe(true);
  });

  // Both split columns give their folds the same ids, so a search from the
  // component root answered the right pane's control with the left pane's line.
  test('a fold opened in the right pane keeps focus in the right pane', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${foldResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await page.getByRole('radio', { name: 'Side by side' }).click();

    const rightPane = page.locator('.compare-diff--split').nth(1);
    const fold = rightPane.getByRole('button', { name: /Show \d+ unchanged lines/ }).first();
    await expect(fold).toBeVisible();
    await fold.focus();
    await page.keyboard.press('Enter');

    await expect.poll(() => page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null;
      if (!el || !el.getAttribute('data-fold')) return 'none';
      const panes = [...document.querySelectorAll('.compare-diff--split')];
      return String(panes.indexOf(el.closest('.compare-diff--split')!));
    })).toBe('1');
  });

  // `$el` read from a method is whichever element's expression made the call, so
  // the toolbar button searched inside itself and found no diff: the counter
  // advanced and the page never moved.
  test('next change scrolls the diff to that change', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${foldResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    await expect(page.locator('.compare-diff-nav')).toBeVisible();

    const firstChangeTop = async () => page.evaluate(() => {
      const row = document.querySelector('[data-change]');
      return row ? Math.round(row.getBoundingClientRect().top) : null;
    });

    const before = await firstChangeTop();
    expect(before).not.toBeNull();
    expect(before!).toBeGreaterThan(400);

    await page.getByRole('button', { name: 'Next change' }).click();
    await expect.poll(() => page.evaluate(() => Math.round(window.scrollY))).toBeGreaterThan(0);

    const after = await firstChangeTop();
    expect(after!).toBeLessThan(before!);
  });

  // Activating a fold removes the control from the page. Focus fell back to the
  // document, which in a four-thousand-line diff loses the reader's place.
  test('opening a fold moves focus to the first line it revealed', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${foldResourceId}&v1=1&v2=2`);
    await page.waitForLoadState('load');

    const fold = page.getByRole('button', { name: /Show \d+ unchanged lines/ }).first();
    await expect(fold).toBeVisible();
    await fold.focus();
    await page.keyboard.press('Enter');

    // Polled: the rows arrive over several frames, so the component waits for
    // them and the assertion has to as well.
    await expect.poll(() => page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null;
      return `${el?.tagName}/${el?.getAttribute('role')}/${el?.getAttribute('data-fold') ? 'fold' : 'none'}`;
    })).toBe('DIV/row/fold');
  });

  // Without stored dimensions the overlay box has no aspect ratio, and the
  // fallback that gives it a height by putting the images back in the flow put
  // *both* of them there — so onion skin stopped overlaying and became two
  // images stacked with the lower one faded.
  //
  // The database still holds no dimensions for this pair; since the registration
  // package the browser supplies them from the loaded images, so the pair is now
  // registered at its true relative scale and the two images are centred in one
  // box rather than both pinned to its top-left. That is the point of the
  // package, so this asserts what "overlaid rather than stacked" actually means
  // — the rectangles intersect, and share a centre — instead of the identical
  // origin that only held while nothing was registered at all.
  test('onion skin overlays its two images when neither has stored dimensions', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${dimensionlessId}&v1=1&v2=2`);
    await page.waitForLoadState('load');
    const host = page.locator('[data-compare-image] y11n-image-compare');
    await host.locator('[data-mode="onion-skin"]').click();

    // Both sources decode, and both painted layers have positive area
    await expect.poll(() => host.evaluate((el) =>
      [...el.shadowRoot!.querySelectorAll<HTMLImageElement>('.overlay-canvas .stage-layer:not([hidden]) img')]
        .filter((img) => img.complete && img.naturalWidth > 0).length)).toBe(2);
    const rects = () => host.evaluate((el) =>
      [...el.shadowRoot!.querySelectorAll<HTMLElement>('.overlay-canvas .stage-layer:not([hidden])')].map((layer) => {
        const { x, y, width, height } = layer.getBoundingClientRect();
        return { x, y, width, height };
      }));
    let under!: { x: number; y: number; width: number; height: number };
    let over!: typeof under;
    await expect.poll(async () => {
      [under, over] = await rects();
      return Math.max(
        Math.abs((over.x + over.width / 2) - (under.x + under.width / 2)),
        Math.abs((over.y + over.height / 2) - (under.y + under.height / 2)));
    }).toBeLessThan(0.5);
    expect(under.width * under.height).toBeGreaterThan(0);
    expect(over.width * over.height).toBeGreaterThan(0);
    // Overlaid, not stacked: the rectangles intersect on both axes
    const overlapX = Math.min(under.x + under.width, over.x + over.width) - Math.max(under.x, over.x);
    const overlapY = Math.min(under.y + under.height, over.y + over.height) - Math.max(under.y, over.y);
    expect(overlapX).toBeGreaterThan(0);
    expect(overlapY).toBeGreaterThan(0);
  });

  // Comparing a version against itself rendered a full "Files are identical"
  // report with nothing saying the choice was meaningless.
  test('comparing a version with itself says so', async ({ page }) => {
    await page.goto(`/resource/compare?r1=${textResourceId}&v1=2&v2=2`);
    await page.waitForLoadState('load');

    await expect(page.locator('.compare-notice')).toContainText('nothing to compare');
  });
});
