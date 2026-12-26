import { test, expect } from '../fixtures/base.fixture';
import path from 'path';
import { uniqueAssetFile } from '../helpers/unique-upload';
import { expectNoViolations } from '../helpers/accessibility/axe-helper';

test.describe('Clickable path segments on path-like resource names', () => {
  const createdIds: number[] = [];
  let prefixRoot: string;
  let deepId: number;
  let siblingId: number;
  let otherBranchId: number;
  let plainId: number;
  let longLeafId: number;
  let veryDeepId: number;
  let repeatedSepId: number;
  let shortSegId: number;
  let sixDirsId: number;
  let sixRepSepId: number;
  let longSchemeUrlId: number;
  let ufffdId: number;
  let blankSegId: number;
  let invisibleSegId: number;
  let variationSelSegId: number;
  let trailingSlashId: number;
  let singleTrailingId: number;
  let trailingSpaceId: number;
  let lfNameId: number;
  let crNameId: number;
  let crlfNameId: number;

  const repeatedSepDir = '/'.repeat(100);
  const longLeafName = `${'long-leaf-filename-segment-'.repeat(8)}end.jpg`;

  test.beforeAll(async ({ apiClient }) => {
    const runId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    prefixRoot = `/path-${runId}`;
    const sample = path.join(__dirname, '../test-assets/sample-image.png');

    const create = async (name: string) => {
      const res = await apiClient.createResource({
        filePath: uniqueAssetFile(sample),
        name,
      });
      createdIds.push(res.ID);
      return res.ID;
    };

    deepId = await create(`${prefixRoot}/bar/fizz/buzz/1.jpg`);
    siblingId = await create(`${prefixRoot}/bar/other/2.jpg`);
    otherBranchId = await create(`${prefixRoot}/baz/3.jpg`);
    plainId = await create(`plain-${runId}.jpg`);

    // Long 200-char leaf inside deep folders (tests R2-11 focus geometry + clipping).
    longLeafId = await create(
      `${prefixRoot}/long-leaf-dir/sub-one/sub-two/sub-three/sub-four/sub-five/${longLeafName}`,
    );

    // 75 directories -> exceeds one 64-segment expansion chunk (tests R2-8, R2-19).
    const seventyFiveDirs = Array.from({ length: 75 }, (_, i) => `seg${i + 1}`).join('/');
    veryDeepId = await create(`${prefixRoot}/deep75/${seventyFiveDirs}/leaf75.jpg`);

    // Repeated 100-slash separator run (tests R2-10).
    repeatedSepId = await create(`${prefixRoot}/repsep${repeatedSepDir}bar/x.jpg`);

    // Short 1-character segments (tests R2-18 >= 24x24px WCAG 2.2 target size).
    shortSegId = await create(`${prefixRoot}/short/a/b/c/d.jpg`);

    // 6 directories & repeated separators & long URL scheme (tests R3-5 no clipping in narrow containers).
    sixDirsId = await create(`/a/b/c/d/e/f/six-${runId}.jpg`);
    sixRepSepId = await create(`/1///2///3///4///5///6///rep6-${runId}.jpg`);
    longSchemeUrlId = await create(`custom-very-long-scheme-name-1234567890://example.org/dir-${runId}/item.jpg`);

    // Valid U+FFFD replacement character in path (tests R3-6 MRQL + sidebar preservation).
    ufffdId = await create(`${prefixRoot}/u\uFFFD/sub/photo.jpg`);

    // Whitespace-only middle directory and whitespace-only trailing leaf (tests R3-9).
    blankSegId = await create(`${prefixRoot}/ws-seg/ /bar/ `);

    // Invisible Unicode U+FEFF BOM segment (tests R4-7 Go/JS parity & non-zero rendered width).
    invisibleSegId = await create(`${prefixRoot}/inv/\uFEFF/test/file.jpg`);

    // Default-ignorable variation selector U+FE0F segment (tests R5-7 non-zero rendered width).
    variationSelSegId = await create(`${prefixRoot}/inv-vs/\uFE0F/bar.jpg`);

    trailingSlashId = await create(`${prefixRoot}/trailing-dir/sub-dir/`);
    singleTrailingId = await create(`/single-trailing-${runId}/`);

    // Trailing whitespace and CR/LF/CRLF names (tests R1-1 & R2-7 no-op edits).
    trailingSpaceId = await create(`${prefixRoot}/ws/keep-space.jpg `);
    lfNameId = await create(`${prefixRoot}/ws/keep-lf.jpg\n`);
    crNameId = await create(`${prefixRoot}/ws/keep-cr.jpg\r`);
    crlfNameId = await create(`${prefixRoot}/ws/keep-crlf.jpg\r\n`);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of createdIds) {
      try {
        await apiClient.deleteResource(id);
      } catch {
        // Ignore cleanup errors
      }
    }
  });

  test('clicking a path segment on detail page filters resources by prefix and preserves filters when navigating up', async ({ page }) => {
    await page.goto(`/resource?id=${deepId}`);
    await page.waitForLoadState('load');

    const heading = page.locator('h1#page-title');
    await expect(heading).toContainText(`${prefixRoot}/bar/fizz/buzz/1.jpg`);
    const barLink = heading.locator('a.resource-name-path-link', { hasText: 'bar' });
    await expect(barLink).toBeVisible();
    await expect(barLink).toHaveAttribute('href', `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await expect(barLink).toHaveAttribute('aria-label', `bar — resources starting with ${prefixRoot}/bar/`);

    await expectNoViolations(page);

    // Click "bar" -> lands on /resources?NamePrefix=<prefixRoot>/bar/
    await barLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/`);

    // Sidebar NamePrefix input, active prefix bar, and disabled MRQL editor handoff reflect the filter.
    await expect(page.locator('input[name="NamePrefix"]')).toHaveValue(`${prefixRoot}/bar/`);
    const prefixBar = page.getByTestId('name-prefix-bar');
    await expect(prefixBar).toBeVisible();
    const mrqlEditorControl = page.locator('.mrql-bar [role="link"]', { hasText: 'Edit in MRQL editor' });
    await expect(mrqlEditorControl).toHaveAttribute('aria-disabled', 'true');
    await expect(mrqlEditorControl).not.toHaveAttribute('href', /.+/);

    // Only resources starting with <prefixRoot>/bar/ are listed.
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${otherBranchId}"]`)).toHaveCount(0);
    await expect(page.locator(`.card-title a[href="/resource?id=${plainId}"]`)).toHaveCount(0);

    await expectNoViolations(page);

    // With an unrelated filter (?Name=other), clicking parent segment preserves Name and widens NamePrefix.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}&Name=other&page=1`);
    await page.waitForLoadState('load');
    const rootSegmentName = prefixRoot.slice(1);
    const parentHref = await prefixBar.locator('a.resource-name-path-link', { hasText: rootSegmentName }).getAttribute('href');
    expect(parentHref).toBeTruthy();
    const parsedParent = new URL(parentHref!, page.url());
    expect(parsedParent.searchParams.get('NamePrefix')).toBe(`${prefixRoot}/`);
    expect(parsedParent.searchParams.get('Name')).toBe('other');
    expect(parsedParent.searchParams.has('page')).toBe(false);

    // Drill down directly from a resource card, then open the resource via leaf link.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/`)}`);
    await page.waitForLoadState('load');
    const deepCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${deepId}"]`),
    });
    await deepCard.locator('.card-title a.resource-name-path-link', { hasText: 'buzz' }).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/fizz/buzz/`);
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toHaveCount(0);

    await page.locator(`.card-title a[href="/resource?id=${deepId}"]`).click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).pathname).toBe('/resource');
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(deepId));
  });

  test('long leaves keep bounded inset focus indicators, pass forced-colors axe, and meet 24x24px hit targets', async ({ page }) => {
    const query = `NamePrefix=${encodeURIComponent(`${prefixRoot}/long-leaf-dir/`)}`;

    // 1. Thumbnails at narrow 390px viewport + forced-colors
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/resources?${query}`);
    await page.waitForLoadState('load');

    const card = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${longLeafId}"]`),
    });
    const thumbLeaf = card.locator(`.card-title a[href="/resource?id=${longLeafId}"]`);
    await expect(thumbLeaf).toBeVisible();

    // Keyboard focus via Tab onto the leaf link (so :focus-visible matches).
    await page.keyboard.press('Tab');
    await thumbLeaf.focus();
    const leafGeom = await thumbLeaf.evaluate((el) => {
      const cardRect = el.closest('article.resource-card')!.getBoundingClientRect();
      const rect = el.getBoundingClientRect();
      const style = window.getComputedStyle(el);
      return {
        rect,
        cardRect,
        outlineStyle: style.outlineStyle,
        outlineWidth: parseFloat(style.outlineWidth),
        outlineOffset: parseFloat(style.outlineOffset),
      };
    });
    expect(leafGeom.rect.width).toBeLessThanOrEqual(leafGeom.cardRect.width);
    expect(leafGeom.rect.right).toBeLessThanOrEqual(leafGeom.cardRect.right + 1);
    expect(leafGeom.rect.height).toBeGreaterThanOrEqual(24);
    expect(leafGeom.outlineStyle).not.toBe('none');
    expect(leafGeom.outlineWidth).toBeGreaterThanOrEqual(2);
    expect(leafGeom.outlineOffset).toBeLessThanOrEqual(0);

    // Forced-colors mode (R10-11): verify keyboard focus indicators (computed
    // outlineStyle/outlineWidth/outlineOffset + zero horizontal clipping) AFTER
    // enabling forcedColors: 'active' at the narrow 390px viewport across a
    // directory link, expansion button, leaf link, and contact-sheet trigger.
    await page.emulateMedia({ forcedColors: 'active' });

    const measureForcedColorsFocus = async (
      locator: ReturnType<typeof page.locator>,
      containerSelector: string,
      label: string,
    ) => {
      await expect(locator, `${label} visible`).toBeVisible();
      // Trigger keyboard focus modality so :focus-visible matches.
      await page.keyboard.press('Tab');
      await locator.focus();
      const geom = await locator.evaluate(
        (el, sel) => {
          const container = el.closest(sel);
          const containerRect = container ? container.getBoundingClientRect() : null;
          const rect = el.getBoundingClientRect();
          const style = window.getComputedStyle(el);
          return {
            matchesFocusVisible: el.matches(':focus-visible'),
            rect: { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom, width: rect.width, height: rect.height },
            containerRect: containerRect
              ? { left: containerRect.left, right: containerRect.right, top: containerRect.top, bottom: containerRect.bottom, width: containerRect.width, height: containerRect.height }
              : null,
            outlineStyle: style.outlineStyle,
            outlineWidth: parseFloat(style.outlineWidth),
            outlineOffset: parseFloat(style.outlineOffset),
          };
        },
        containerSelector,
      );
      expect(geom.matchesFocusVisible, `${label} :focus-visible`).toBe(true);
      expect(geom.outlineStyle, `${label} outlineStyle in forced-colors`).not.toBe('none');
      expect(geom.outlineWidth, `${label} outlineWidth in forced-colors`).toBeGreaterThanOrEqual(2);
      expect(geom.outlineOffset, `${label} outlineOffset in forced-colors`).toBeLessThanOrEqual(0);
      expect(geom.containerRect, `${label} container`).not.toBeNull();
      expect(geom.rect.left, `${label} left bound`).toBeGreaterThanOrEqual(geom.containerRect!.left - 1);
      expect(geom.rect.right, `${label} right bound`).toBeLessThanOrEqual(geom.containerRect!.right + 1);
      expect(geom.rect.width, `${label} width`).toBeLessThanOrEqual(geom.containerRect!.width + 1);
    };

    const dirLink = card.locator('.card-title a.resource-name-path-link').first();
    const expandBtn = card.locator('.card-title button.resource-name-path-expand').first();
    await measureForcedColorsFocus(dirLink, 'article.resource-card', 'directory link');
    await measureForcedColorsFocus(expandBtn, 'article.resource-card', 'expansion button');
    await measureForcedColorsFocus(thumbLeaf, 'article.resource-card', 'leaf link');

    await expectNoViolations(page, { include: ['article.resource-card', '[data-testid="name-prefix-bar"]'] });

    // Contact-sheet trigger at narrow 390px viewport under forced-colors.
    await page.goto(`/resources/simple?${query}`);
    await page.waitForLoadState('load');
    const simpleCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${longLeafId}"]`),
    });
    const simpleTrigger = simpleCard.locator('button.resource-name-path-simple-trigger');
    await simpleTrigger.focus();
    await measureForcedColorsFocus(simpleTrigger, 'article.resource-card', 'contact-sheet trigger');
    await expectNoViolations(page, { include: ['article.resource-card', '[data-testid="name-prefix-bar"]'] });

    // Return to desktop thumbnails view for full-page forced-colors axe check.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/resources?${query}`);
    await page.waitForLoadState('load');
    await page.evaluate(() => window.scrollTo(0, 0));
    await expectNoViolations(page);
    await page.emulateMedia({ forcedColors: 'none' });

    // 2. Details table view (1280px): leaf fits inside its 32ch cell.
    await page.goto(`/resources/details?${query}`);
    await page.waitForLoadState('load');
    const cell = page.locator('td.detail-table-name', {
      has: page.locator(`a[href="/resource?id=${longLeafId}"]`),
    });
    const detailsLeaf = cell.locator(`a[href="/resource?id=${longLeafId}"]`);
    const cellBox = await cell.boundingBox();
    const leafBox = await detailsLeaf.boundingBox();
    expect(cellBox).not.toBeNull();
    expect(leafBox).not.toBeNull();
    expect(leafBox!.x).toBeGreaterThanOrEqual(cellBox!.x - 1);
    expect(leafBox!.x + leafBox!.width).toBeLessThanOrEqual(cellBox!.x + cellBox!.width + 2);

    // 3. Short 1-character segments meet >= 24x24px WCAG 2.2 hit-target minimum.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/short/`)}`);
    await page.waitForLoadState('load');
    const shortCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${shortSegId}"]`),
    });
    for (const seg of ['a', 'b', 'c']) {
      const box = await shortCard.locator('.card-title a.resource-name-path-link', { hasText: new RegExp(`^${seg}$`) }).boundingBox();
      expect(box, `segment ${seg}`).not.toBeNull();
      expect(box!.width, `segment ${seg} width`).toBeGreaterThanOrEqual(23.5);
      expect(box!.height, `segment ${seg} height`).toBeGreaterThanOrEqual(23.5);
    }
  });

  test('repeated separators stay bounded and clickable, and multi-chunk expansion moves focus and stays hit-testable', async ({ page }) => {
    // 1. 100 consecutive slashes: "bar" stays inside card and table bounds and clicks through with exact prefix.
    await page.setViewportSize({ width: 420, height: 844 });
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/repsep/`)}`);
    await page.waitForLoadState('load');

    const repCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${repeatedSepId}"]`),
    });
    const repBar = repCard.locator('.card-title a.resource-name-path-link', { hasText: /^bar$/ });
    const repCardBox = await repCard.boundingBox();
    const repBarBox = await repBar.boundingBox();
    expect(repCardBox).not.toBeNull();
    expect(repBarBox).not.toBeNull();
    expect(repBarBox!.x + repBarBox!.width).toBeLessThanOrEqual(repCardBox!.x + repCardBox!.width + 2);

    await repBar.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/repsep${repeatedSepDir}bar/`);

    // 2. 75-segment path requires two expansion clicks (>64 chunk); revealed links are focused, contained, and hit-testable.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/deep75/`)}`);
    await page.waitForLoadState('load');

    const deep75Card = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${veryDeepId}"]`),
    });
    const expandBtn1 = deep75Card.locator('button.resource-name-path-expand');
    await expect(expandBtn1).toBeVisible();
    // R3-12: WCAG 2.5.3 Label in Name — accessible name starts with visible "Show N more".
    const btn1Text = (await expandBtn1.innerText()).trim();
    const btn1Label = await expandBtn1.getAttribute('aria-label');
    expect(btn1Text).toMatch(/^Show \d+ more$/);
    expect(btn1Label?.startsWith(btn1Text)).toBe(true);
    await expandBtn1.click();

    // First revealed segment receives focus and sits inside card bounds with real hit-test match.
    const seg1 = deep75Card.locator('a.resource-name-path-link', { hasText: /^seg1$/ });
    await expect(seg1).toBeFocused();
    const hitMatches = await seg1.evaluate((el) => {
      const r = el.getBoundingClientRect();
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return hit === el || el.contains(hit);
    });
    expect(hitMatches).toBe(true);

    // Second chunk button remains for the tail segments (>64 revealed), keeps Label in Name, then disappears once fully expanded.
    const expandBtn2 = deep75Card.locator('button.resource-name-path-expand');
    await expect(expandBtn2).toBeVisible();
    const btn2Text = (await expandBtn2.innerText()).trim();
    const btn2Label = await expandBtn2.getAttribute('aria-label');
    expect(btn2Text).toMatch(/^Show \d+ more$/);
    expect(btn2Label?.startsWith(btn2Text)).toBe(true);
    await expandBtn2.click();
    await expect(deep75Card.locator('button.resource-name-path-expand')).toHaveCount(0);
    await expect(deep75Card.locator('a.resource-name-path-link', { hasText: /^seg70$/ })).toBeVisible();
  });

  test('unexpanded multi-segment paths, repeated separators, and long URL schemes stay inside narrow containers and pass hit-testing', async ({ page }) => {
    const assertAllDirsContainedAndClickable = async (container: ReturnType<typeof page.locator>, expectedTexts: string[]) => {
      const links = container.locator('a.resource-name-path-link');
      await expect(links).toHaveCount(expectedTexts.length);
      for (let i = 0; i < expectedTexts.length; i++) {
        const link = links.nth(i);
        await expect(link).toHaveText(expectedTexts[i]);
        await link.scrollIntoViewIfNeeded();
        const check = await link.evaluate((el) => {
          const host = (el.closest('td.detail-table-name') || el.closest('article.resource-card'))!;
          const hostRect = host.getBoundingClientRect();
          const r = el.getBoundingClientRect();
          const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
          return {
            containedLeft: r.left >= hostRect.left - 1,
            containedRight: r.right <= hostRect.right + 1.5,
            width: r.width,
            height: r.height,
            hitMatches: hit === el || el.contains(hit),
          };
        });
        expect(check.containedLeft, `segment ${expectedTexts[i]} left`).toBe(true);
        expect(check.containedRight, `segment ${expectedTexts[i]} right`).toBe(true);
        expect(check.width, `segment ${expectedTexts[i]} width`).toBeGreaterThanOrEqual(23.5);
        expect(check.height, `segment ${expectedTexts[i]} height`).toBeGreaterThanOrEqual(23.5);
        expect(check.hitMatches, `segment ${expectedTexts[i]} elementFromPoint`).toBe(true);
      }
    };

    // 1. Details table: 6 directories (/a/b/c/d/e/f/...) and repeated separators (/1///2///...///6///...)
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/resources/details?NamePrefix=${encodeURIComponent('/a/b/c/d/e/f/')}`);
    await page.waitForLoadState('load');
    const sixCell = page.locator('td.detail-table-name', { has: page.locator(`a[href="/resource?id=${sixDirsId}"]`) });
    await assertAllDirsContainedAndClickable(sixCell, ['a', 'b', 'c', 'd', 'e', 'f']);

    await page.goto(`/resources/details?NamePrefix=${encodeURIComponent('/1///2///3///4///5///6///')}`);
    await page.waitForLoadState('load');
    const rep6Cell = page.locator('td.detail-table-name', { has: page.locator(`a[href="/resource?id=${sixRepSepId}"]`) });
    await assertAllDirsContainedAndClickable(rep6Cell, ['1', '2', '3', '4', '5', '6']);

    // 2. Cards at 320px viewport: repeated separators and long URL scheme never overflow container.
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/resources?NamePrefix=${encodeURIComponent('/1///2///3///4///5///6///')}`);
    await page.waitForLoadState('load');
    const rep6Card = page.locator('article.resource-card', { has: page.locator(`a[href="/resource?id=${sixRepSepId}"]`) });
    await assertAllDirsContainedAndClickable(rep6Card, ['1', '2', '3', '4', '5', '6']);

    await page.goto(`/resources?NamePrefix=${encodeURIComponent('custom-very-long-scheme-name-1234567890://')}`);
    await page.waitForLoadState('load');
    const schemeCard = page.locator('article.resource-card', { has: page.locator(`a[href="/resource?id=${longSchemeUrlId}"]`) });
    const schemeOverflow = await schemeCard.evaluate((card) => {
      const cardRect = card.getBoundingClientRect();
      const links = Array.from(card.querySelectorAll('.card-title a'));
      return links.every((a) => {
        const r = a.getBoundingClientRect();
        return r.left >= cardRect.left - 1 && r.right <= cardRect.right + 1.5;
      });
    });
    expect(schemeOverflow).toBe(true);
  });

  test('MRQL bar and native sidebar submission preserve U+FFFD and CR/LF NamePrefix values', async ({ page }) => {
    // 1. R3-6: U+FFFD prefix survives MRQL bar submit without corruption.
    const ufffdPrefix = `${prefixRoot}/u\uFFFD/`;
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(ufffdPrefix)}`);
    await page.waitForLoadState('load');
    await expect(page.locator(`.card-title a[href="/resource?id=${ufffdId}"]`)).toBeVisible();

    await page.locator('.mrql-bar button[type="submit"]').click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(ufffdPrefix);
    await expect(page.locator(`.card-title a[href="/resource?id=${ufffdId}"]`)).toBeVisible();

    // 2. R3-7: Native sidebar form submission preserves exact CR/LF/CRLF bytes without HTML form CRLF normalization.
    for (const rawPrefix of ['/a\nb/', '/a\rb/', '/a\r\nb/', '\n']) {
      await page.goto(`/resources?NamePrefix=${encodeURIComponent(rawPrefix)}`);
      await page.waitForLoadState('load');

      // Submit the sidebar resource search form directly (without touching NamePrefix).
      const sidebarForm = page.locator('form:has(input[name="NamePrefix"])').first();
      await sidebarForm.locator('input[name="Name"]').fill('keep-filter');
      await Promise.all([
        page.waitForLoadState('load'),
        sidebarForm.locator('button[type="submit"], input[type="submit"]').first().click(),
      ]);

      const submittedUrl = new URL(page.url());
      expect(submittedUrl.searchParams.get('NamePrefix'), `sidebar submit for ${JSON.stringify(rawPrefix)}`).toBe(rawPrefix);
      expect(
        submittedUrl.searchParams.get('Name') === 'keep-filter' ||
          (submittedUrl.searchParams.get('mrql') || '').includes('keep-filter'),
      ).toBe(true);
    }

    // 3. R4-8: Editing uppercase OpenAPI-style ?MRQL=... alongside NamePrefix drops uppercase MRQL cleanly.
    const barPrefix = `${prefixRoot}/bar/`;
    await page.goto(
      `/resources?MRQL=${encodeURIComponent('name ~ "foo"')}&NamePrefix=${encodeURIComponent(barPrefix)}`,
    );
    await page.waitForLoadState('load');
    const mrqlInput = page.locator('.mrql-bar input[name="mrql"]');
    await mrqlInput.fill('name ~ "bar"');
    await page.locator('.mrql-bar button[type="submit"]').click();
    await page.waitForLoadState('load');
    const canonicalUrl = new URL(page.url());
    expect(canonicalUrl.searchParams.has('MRQL')).toBe(false);
    expect(canonicalUrl.searchParams.get('mrql')).toBe('name ~ "bar"');
    expect(canonicalUrl.searchParams.get('NamePrefix')).toBe(barPrefix);

    // 4. R5-4: Uppercase ?NAME=... filter survives clicking Filter without broadening results.
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}&NAME=1.jpg`);
    await page.waitForLoadState('load');
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toHaveCount(0);
    await page.locator('.mrql-bar button[type="submit"]').click();
    await page.waitForLoadState('load');
    await expect(page.locator(`.card-title a[href="/resource?id=${deepId}"]`)).toBeVisible();
    await expect(page.locator(`.card-title a[href="/resource?id=${siblingId}"]`)).toHaveCount(0);

    // 5. R7-3 & R7-5: Editing lowercase ?metaquery=... replaces it cleanly, and ?Page=1&pageSize=1 next-page works (200).
    await page.goto(
      `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}&metaquery=${encodeURIComponent('color:EQ:red')}`,
    );
    await page.waitForLoadState('load');
    await page.locator('.mrql-bar input[name="mrql"]').fill('meta.color = "blue"');
    await page.locator('.mrql-bar button[type="submit"]').click();
    await page.waitForLoadState('load');
    const metaUrl = new URL(page.url());
    expect(metaUrl.searchParams.has('metaquery')).toBe(false);
    expect(metaUrl.searchParams.get('mrql')).toBe('meta.color = "blue"');
    expect(metaUrl.searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/`);

    const page1Resp = await page.goto(
      `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}&Page=1&pageSize=1`,
    );
    expect(page1Resp?.status()).toBe(200);
    const nextLink = page.locator('nav[aria-label*="Pagination"] a', { hasText: /Next/i }).first();
    await expect(nextLink).toBeVisible();
    const nextHref = await nextLink.getAttribute('href');
    expect(nextHref).toBeTruthy();
    const nextParsed = new URL(nextHref!, page.url());
    expect(nextParsed.searchParams.has('Page')).toBe(false);
    expect(nextParsed.searchParams.get('page')).toBe('2');
    const page2Resp = await page.goto(nextHref!);
    expect(page2Resp?.status()).toBe(200);
  });

  test('whitespace-only and invisible Unicode path segments and active prefixes render visible non-zero targets', async ({ page }) => {
    const query = `NamePrefix=${encodeURIComponent(`${prefixRoot}/ws-seg/`)}`;
    await page.goto(`/resources/details?${query}`);
    await page.waitForLoadState('load');

    const cell = page.locator('td.detail-table-name', {
      has: page.locator(`a[href="/resource?id=${blankSegId}"]`),
    });
    const spaceLink = cell.locator('a.resource-name-path-blank-seg');
    await expect(spaceLink).toBeVisible();
    await expect(spaceLink).toHaveText('(space)');
    const spaceLabel = await spaceLink.getAttribute('aria-label');
    expect(spaceLabel?.startsWith('(space)')).toBe(true);
    const spaceHref = await spaceLink.getAttribute('href');
    expect(spaceHref).toBeTruthy();
    const parsedSpaceHref = new URL(spaceHref!, page.url());
    expect(parsedSpaceHref.pathname).toBe('/resources');
    expect(parsedSpaceHref.searchParams.get('NamePrefix')).toBe(`${prefixRoot}/ws-seg/ /`);

    const openLink = cell.locator(`a.resource-name-path-open-link[href="/resource?id=${blankSegId}"]`);
    await expect(openLink).toBeVisible();
    expect((await openLink.innerText()).trim()).toBe('Open');

    // R4-7 & R5-7: Invisible U+FEFF BOM and default-ignorable U+FE0F segments render visible "(invisible)" with non-zero width.
    for (const [id, expectedPrefix] of [
      [invisibleSegId, `${prefixRoot}/inv/\uFEFF/`],
      [variationSelSegId, `${prefixRoot}/inv-vs/\uFE0F/`],
    ] as const) {
      await page.goto(`/resource?id=${id}`);
      await page.waitForLoadState('load');
      const invLink = page.locator('h1#page-title a.resource-name-path-blank-seg');
      await expect(invLink).toBeVisible();
      await expect(invLink).toHaveText('(invisible)');
      const invBox = await invLink.boundingBox();
      expect(invBox).not.toBeNull();
      expect(invBox!.width).toBeGreaterThan(20);
      const invLabel = await invLink.getAttribute('aria-label');
      expect(invLabel?.startsWith('(invisible)')).toBe(true);
      const invHref = new URL((await invLink.getAttribute('href'))!, page.url());
      expect(invHref.searchParams.get('NamePrefix')).toBe(expectedPrefix);
    }

    // R4-13: Whitespace-only & invisible non-path active prefixes render visible non-zero indicators in prefix bar.
    await page.goto('/resources?NamePrefix=%20%20');
    await page.waitForLoadState('load');
    const blankPrefixIndicator = page.getByTestId('name-prefix-bar').locator('.resource-name-path-blank-seg');
    await expect(blankPrefixIndicator).toBeVisible();
    await expect(blankPrefixIndicator).toContainText('(space)');
    const blankPrefixBox = await blankPrefixIndicator.boundingBox();
    expect(blankPrefixBox).not.toBeNull();
    expect(blankPrefixBox!.width).toBeGreaterThan(20);
  });

  test('contact sheet hides caption from pointer hit-testing and exposes path popover outside the clipped card', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/resources/simple?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await page.waitForLoadState('load');

    const card = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${deepId}"]`),
    });
    const header = card.locator('.card-header');

    // Hidden caption must have pointer-events: none so tapping the bottom of the thumbnail does not hit hidden caption links.
    const hiddenCheck = await header.evaluate((el) => {
      const style = window.getComputedStyle(el);
      const r = el.getBoundingClientRect();
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return {
        opacity: style.opacity,
        pointerEvents: style.pointerEvents,
        hitInsideHeader: Boolean(hit && el.contains(hit)),
      };
    });
    expect(hiddenCheck.opacity).toBe('0');
    expect(hiddenCheck.pointerEvents).toBe('none');
    expect(hiddenCheck.hitInsideHeader).toBe(false);

    // Contact-sheet tiles keep a single direct resource link in .card-title plus a top-layer Path popover trigger.
    await expect(card.locator('.card-title a.resource-name-path-link')).toHaveCount(0);
    const pathBtn = card.locator('button.resource-name-path-simple-trigger');
    await pathBtn.focus();
    await expect(pathBtn).toBeVisible();
    const pathBtnLabel = await pathBtn.getAttribute('aria-label');
    expect(pathBtnLabel?.startsWith('Path')).toBe(true);

    // Clicking Path opens the native top-layer popover outside the clipped card.
    await pathBtn.click();
    const popover = page.locator(`#resource-path-popover-${deepId}`);
    await expect(popover).toBeVisible();
    await expectNoViolations(page, { include: [`#resource-path-popover-${deepId}`] });

    // R5-11: Moving focus out of the popover onto another thumbnail auto-closes the popover so it cannot obscure the lightbox.
    const siblingThumb = page.locator(`article.resource-card a[data-lightbox-item][data-resource-id="${siblingId}"]`);
    await siblingThumb.focus();
    await expect(popover).toBeHidden();

    // Re-open Path popover and click through to fizz prefix.
    await pathBtn.focus();
    await pathBtn.click();
    await expect(popover).toBeVisible();
    const fizzLink = popover.locator('a.resource-name-path-link', { hasText: /^fizz$/ });
    await expect(fizzLink).toBeVisible();
    await fizzLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).searchParams.get('NamePrefix')).toBe(`${prefixRoot}/bar/fizz/`);

    // Direct resource link in the revealed caption still navigates to /resource?id=...
    await page.goto(`/resources/simple?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await page.waitForLoadState('load');
    const captionLink = page.locator(`article.resource-card .card-title a[href="/resource?id=${deepId}"]`);
    await captionLink.focus();
    await expect(captionLink).toBeVisible();
    await captionLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).pathname).toBe('/resource');
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(deepId));

    // Plain (non-path) card in simple mode emits no Path popover trigger.
    await page.goto(`/resources/simple?Name=${encodeURIComponent(`plain-${prefixRoot.slice(6)}`)}`);
    await page.waitForLoadState('load');
    const plainCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${plainId}"]`),
    });
    await expect(plainCard.locator('button.resource-name-path-simple-trigger')).toHaveCount(0);

    // R7-12 & R8-6 (WCAG 2.2 1.4.13): Hover-revealed AND focus-within-revealed overlays on desktop are dismissible with Escape.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/resources/simple?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await page.waitForLoadState('load');
    const hoverCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${deepId}"]`),
    });
    const hoverPathBtn = hoverCard.locator('button.resource-name-path-simple-trigger');
    await hoverCard.hover();
    await expect(hoverPathBtn).toHaveCSS('opacity', '1');
    await page.keyboard.press('Escape');
    await expect(hoverPathBtn).toHaveCSS('opacity', '0');
    await expect(hoverPathBtn).toHaveCSS('pointer-events', 'none');

    // Keyboard-focus thumbnail without hover -> Escape hides Path button and caption while thumbnail keeps focus.
    await page.mouse.move(0, 0);
    const thumbLink = hoverCard.locator('.card-image a[data-lightbox-item]');
    await thumbLink.focus();
    await expect(hoverPathBtn).toHaveCSS('opacity', '1');
    await page.keyboard.press('Escape');
    await expect(hoverPathBtn).toHaveCSS('opacity', '0');
    await expect(hoverCard.locator('.card-header')).toHaveCSS('opacity', '0');
    await expect(thumbLink).toBeFocused();
  });

  test('contact sheet exposes immediately visible Path button and unobstructed thumbnail on touch devices without hover', async ({ browser, baseURL }) => {
    const touchContext = await browser.newContext({
      baseURL,
      hasTouch: true,
      isMobile: true,
      viewport: { width: 390, height: 844 },
    });
    const page = await touchContext.newPage();
    try {
      await page.goto(`/resources/simple?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
      await page.waitForLoadState('load');

      const card = page.locator('article.resource-card', {
        has: page.locator(`a[href="/resource?id=${deepId}"]`),
      });
      const pathBtn = card.locator('button.resource-name-path-simple-trigger');
      await expect(pathBtn).toBeVisible();

      // Without any prior hover, Path button must already have opacity 1 and pointer-events auto and pass hit-testing.
      const touchBtnState = await pathBtn.evaluate((el) => {
        const style = window.getComputedStyle(el);
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return {
          opacity: style.opacity,
          pointerEvents: style.pointerEvents,
          hitMatches: hit === el || el.contains(hit),
        };
      });
      expect(touchBtnState.opacity).toBe('1');
      expect(touchBtnState.pointerEvents).toBe('auto');
      expect(touchBtnState.hitMatches).toBe(true);

      // First tap on Path opens the top-layer popover immediately.
      await pathBtn.tap();
      const popover = page.locator(`#resource-path-popover-${deepId}`);
      await expect(popover).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(popover).toBeHidden();

      // First tap on the center of the thumbnail opens the lightbox without being intercepted.
      const thumbImg = card.locator('.card-image a[data-lightbox-item]');
      await thumbImg.tap();
      await expect(page.locator('[role="dialog"]').first()).toBeVisible();
    } finally {
      await touchContext.close();
    }
  });

  test('trailing-slash names keep directory destinations consistent and expose a direct resource link', async ({ page }) => {
    await page.goto(`/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/trailing-dir/`)}`);
    await page.waitForLoadState('load');

    const card = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${trailingSlashId}"]`),
    });
    const subDirLink = card.locator('.card-title a.resource-name-path-link', { hasText: 'sub-dir' });
    await expect(subDirLink).toHaveAttribute('href', `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/trailing-dir/sub-dir/`)}`);

    const openLink = card.locator(`.card-title a.resource-name-path-open-link[href="/resource?id=${trailingSlashId}"]`);
    await expect(openLink).toBeVisible();
    await openLink.click();
    await page.waitForLoadState('load');
    expect(new URL(page.url()).pathname).toBe('/resource');
    expect(new URL(page.url()).searchParams.get('id')).toBe(String(trailingSlashId));

    await page.goto(`/resources?NamePrefix=${encodeURIComponent('/single-trailing-')}`);
    await page.waitForLoadState('load');
    const singleCard = page.locator('article.resource-card', {
      has: page.locator(`a[href="/resource?id=${singleTrailingId}"]`),
    });
    await expect(singleCard.locator('.card-title a.resource-name-path-link')).toHaveCount(1);
    await expect(singleCard.locator(`.card-title a.resource-name-path-open-link[href="/resource?id=${singleTrailingId}"]`)).toBeVisible();
  });

  test('timeline preview fragment does not emit /resources.body prefix links and syncs mode changes into prefix bar', async ({ page }) => {
    await page.goto(`/resources/timeline?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    await page.waitForLoadState('load');

    const prefixBar = page.getByTestId('name-prefix-bar');
    await expect(prefixBar).toBeVisible();
    const parentHref = await prefixBar.locator('a.resource-name-path-link').first().getAttribute('href');
    expect(parentHref).toContain('/resources/timeline?');
    expect(parentHref).not.toContain('.body');

    // R7-11: Switching timeline mode updates parent & Clear links in the prefix bar.
    const updatedModeBtn = page.getByRole('button', { name: 'Updated', exact: true });
    if (await updatedModeBtn.count()) {
      await updatedModeBtn.click();
      await expect
        .poll(async () => new URL((await prefixBar.locator('a.resource-name-path-link').first().getAttribute('href'))!, page.url()).searchParams.get('timelineMode'))
        .toBe('updated');
      const clearHref = await prefixBar.locator('a', { hasText: /Clear/i }).first().getAttribute('href');
      expect(new URL(clearHref!, page.url()).searchParams.get('timelineMode')).toBe('updated');
    }

    const bodyResp = await page.request.get(`/resources.body?NamePrefix=${encodeURIComponent(`${prefixRoot}/bar/`)}`);
    expect(bodyResp.ok()).toBe(true);
    const bodyHtml = await bodyResp.text();
    expect(bodyHtml).not.toContain('/resources.body?');
    expect(bodyHtml).not.toContain('data-testid="name-prefix-bar"');
    expect(bodyHtml).not.toContain('class="mrql-bar');
  });

  test('inline rename no-ops on trailing whitespace and CR/LF/CRLF, supports plain<->path, and updates clipboard copy and lightbox', async ({ page, apiClient }) => {
    let editNamePosts = 0;
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/v1/resource/editName')) {
        editNamePosts++;
      }
    });

    // Intercept clipboard writes before navigating so Copy Name can be verified deterministically in headless Chromium (R3-8).
    await page.addInitScript(() => {
      (window as any).__copiedText = '';
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: {
          writeText: async (text: string) => {
            (window as any).__copiedText = text;
          },
        },
      });
    });

    // 1. Opening and tabbing out of the editor must send zero POSTs for trailing space, LF, CR, and CRLF,
    // and clicking Copy Name BEFORE any editing must copy exact raw bytes (including CR and CRLF).
    for (const [id, expected] of [
      [trailingSpaceId, `${prefixRoot}/ws/keep-space.jpg `],
      [lfNameId, `${prefixRoot}/ws/keep-lf.jpg\n`],
      [crNameId, `${prefixRoot}/ws/keep-cr.jpg\r`],
      [crlfNameId, `${prefixRoot}/ws/keep-crlf.jpg\r\n`],
    ] as const) {
      await page.goto(`/resource?id=${id}`);
      await page.waitForLoadState('load');
      await page.locator('[aria-label="Resource metadata"] button[aria-label="Copy Name"]').click();
      expect(
        await page.evaluate(() => (window as any).__copiedText),
        `Copy Name before edit for ${JSON.stringify(expected)}`,
      ).toBe(expected);

      const editor = page.locator('h1 inline-edit').first();
      await editor.locator('button.edit-button').click();
      await editor.locator('input').press('Tab');
      await page.waitForTimeout(200);
      expect(editNamePosts, `no-op edit for ${JSON.stringify(expected)}`).toBe(0);
      expect((await apiClient.getResource(id)).Name).toBe(expected);
    }

    // 2. Plain -> path -> plain -> path without reload, plus live Copy Name clipboard & lightbox sync.
    const sample = path.join(__dirname, '../test-assets/sample-image.png');
    const renameRun = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
    const created = await apiClient.createResource({
      filePath: uniqueAssetFile(sample),
      name: `plain-start-${renameRun}.jpg`,
    });
    createdIds.push(created.ID);

    await page.goto(`/resource?id=${created.ID}`);
    await page.waitForLoadState('load');

    const heading = page.locator('h1#page-title');
    const inlineEdit = heading.locator('inline-edit').first();
    const metaName = page.locator('[aria-label="Resource metadata"] [data-entity-field="name"]');
    const copyNameBtn = page.locator('[aria-label="Resource metadata"] button[aria-label="Copy Name"]');
    const previewLink = page.getByTestId('resource-main-preview');
    const openOriginal = page.getByTestId('resource-open-original');

    const renameTo = async (nextName: string) => {
      await inlineEdit.locator('button.edit-button').click();
      const input = inlineEdit.locator('input');
      await input.fill(nextName);
      await input.press('Enter');
      await expect
        .poll(async () => (await apiClient.getResource(created.ID)).Name, { timeout: 10000 })
        .toBe(nextName);
    };

    // plain -> path
    const path1 = `/rename-a-${renameRun}/dir1/item.jpg`;
    await renameTo(path1);
    const href1 = `/resources?NamePrefix=${encodeURIComponent(`/rename-a-${renameRun}/dir1/`)}`;
    await expect(heading.locator('a.resource-name-path-link', { hasText: 'dir1' })).toHaveAttribute('href', href1);
    await expect(metaName.locator('a.resource-name-path-link', { hasText: 'dir1' })).toHaveAttribute('href', href1);
    await expect(previewLink).toHaveAttribute('data-resource-name', path1);
    await expect(openOriginal).toHaveAttribute('aria-label', `Open original file for ${path1}`);

    // Actually click Copy Name and assert clipboard holds the renamed path (not the stale server-rendered name).
    await copyNameBtn.click();
    expect(await page.evaluate(() => (window as any).__copiedText)).toBe(path1);

    // path -> plain
    const plain2 = `plain-mid-${renameRun}.jpg`;
    await renameTo(plain2);
    await expect(heading.locator('a.resource-name-path-link')).toHaveCount(0);
    await expect(heading).toContainText(plain2);
    await expect(metaName.locator('a.resource-name-path-link')).toHaveCount(0);
    await copyNameBtn.click();
    expect(await page.evaluate(() => (window as any).__copiedText)).toBe(plain2);

    // plain -> path again
    const path3 = `/rename-b-${renameRun}/dir2/final.jpg`;
    await renameTo(path3);
    const href3 = `/resources?NamePrefix=${encodeURIComponent(`/rename-b-${renameRun}/dir2/`)}`;
    await expect(heading.locator('a.resource-name-path-link', { hasText: 'dir2' })).toHaveAttribute('href', href3);
    await expect(metaName.locator('a.resource-name-path-link', { hasText: 'dir2' })).toHaveAttribute('href', href3);
    await copyNameBtn.click();
    expect(await page.evaluate(() => (window as any).__copiedText)).toBe(path3);

    // Lightbox opens with the updated name immediately without reloading.
    await previewLink.click();
    await expect(page.locator('[role="dialog"]').first()).toHaveAttribute('aria-label', path3);

    // R6-10: Pressing Escape in the lightbox name editor on a CRLF resource must NOT persist a stripped name.
    await page.goto(`/resource?id=${crlfNameId}`);
    await page.waitForLoadState('load');
    const crlfExpected = `${prefixRoot}/ws/keep-crlf.jpg\r\n`;
    const postsBeforeLightboxEscape = editNamePosts;
    await page.getByTestId('resource-main-preview').click();
    await expect(page.locator('[role="dialog"]').first()).toBeVisible();
    await page.keyboard.press('e');
    const lbCrlfInput = page.locator('#lightbox-edit-name');
    await expect(lbCrlfInput).toBeVisible();
    await lbCrlfInput.focus();
    await page.keyboard.press('Escape');
    await page.waitForTimeout(200);
    expect(editNamePosts).toBe(postsBeforeLightboxEscape);
    expect((await apiClient.getResource(crlfNameId)).Name).toBe(crlfExpected);

    // Return to `created` to test reverse lightbox -> detail live sync (R4-4).
    await page.goto(`/resource?id=${created.ID}`);
    await page.waitForLoadState('load');
    await previewLink.click();
    await expect(page.locator('[role="dialog"]').first()).toHaveAttribute('aria-label', path3);

    // R4-4: Reverse direction — rename inside lightbox edit panel, close lightbox, and verify detail heading,
    // metadata path links, and Copy Name all reflect the new path without reloading.
    await page.keyboard.press('e');
    const lightboxNameInput = page.locator('#lightbox-edit-name');
    await expect(lightboxNameInput).toBeVisible();
    const pathFromLightbox = `/rename-lb-${renameRun}/lbdir/synced.jpg`;
    await lightboxNameInput.fill(pathFromLightbox);
    await lightboxNameInput.press('Enter');
    await expect
      .poll(async () => (await apiClient.getResource(created.ID)).Name, { timeout: 10000 })
      .toBe(pathFromLightbox);

    // Close lightbox and verify detail page synced live.
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await expect(page.locator('[role="dialog"]').first()).toBeHidden();

    const lbHref = `/resources?NamePrefix=${encodeURIComponent(`/rename-lb-${renameRun}/lbdir/`)}`;
    await expect(heading.locator('a.resource-name-path-link', { hasText: 'lbdir' })).toHaveAttribute('href', lbHref);
    await expect(metaName.locator('a.resource-name-path-link', { hasText: 'lbdir' })).toHaveAttribute('href', lbHref);
    await expect(previewLink).toHaveAttribute('data-resource-name', pathFromLightbox);
    await copyNameBtn.click();
    expect(await page.evaluate(() => (window as any).__copiedText)).toBe(pathFromLightbox);
  });

  test('MRQL bar keeps an untouched lowercase sortBy and cleanly replaces it when ordering changes (R10-3, R11-4, #241)', async ({ page }) => {
    const startUrl = `/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/`)}&sortBy=name+desc`;
    const firstResp = await page.goto(startUrl);
    expect(firstResp?.status()).toBe(200);
    await page.waitForLoadState('load');

    const mrqlSubmit = page.locator('.mrql-bar button[type="submit"]');
    await expect(mrqlSubmit).toBeVisible();

    // 1. Untouched submit must keep the sort. The server reads sortBy
    // case-insensitively, so the bar imports it as ORDER BY name DESC (#241)
    // and writes it back as the canonical SortBy; the rows keep the server's
    // name-descending order.
    const shownOrder = async () => [...new Set(await page.locator('[data-resource-id]')
      .evaluateAll((els) => els.map((el) => Number(el.getAttribute('data-resource-id')))))];
    const apiResp = await page.request.get(
      `/v1/resources?NamePrefix=${encodeURIComponent(`${prefixRoot}/`)}&SortBy=${encodeURIComponent('name desc')}`,
    );
    expect(apiResp.status()).toBe(200);
    const nameDescOrder = ((await apiResp.json()) as { ID: number }[]).map((r) => r.ID);
    expect(nameDescOrder.length).toBeGreaterThan(1);
    expect(await shownOrder()).toEqual(nameDescOrder);
    await expect(page.locator('.mrql-bar input[name="mrql"]')).toHaveValue(/ORDER BY name DESC/);
    await Promise.all([
      page.waitForNavigation({ waitUntil: 'load' }),
      mrqlSubmit.click(),
    ]);
    const untouchedParams = new URL(page.url()).searchParams;
    expect(untouchedParams.get('NamePrefix')).toBe(`${prefixRoot}/`);
    expect(untouchedParams.getAll('sortBy')).toEqual([]);
    expect(untouchedParams.getAll('SortBy')).toEqual(['name desc']);
    expect(await shownOrder()).toEqual(nameDescOrder);

    // 2. Explicitly typing an ORDER BY in MRQL must replace lowercase sortBy with canonical SortBy and return 200 (not 400).
    const mrqlInput = page.locator('.mrql-bar input[name="mrql"]');
    await expect(mrqlInput).toBeVisible();
    await mrqlInput.fill('ORDER BY created DESC');
    const [orderedResp] = await Promise.all([
      page.waitForResponse((res) => res.url().includes('/resources?') && res.request().isNavigationRequest()),
      mrqlSubmit.click(),
    ]);
    await page.waitForLoadState('load');
    expect(orderedResp.status()).toBe(200);
    const orderedParams = new URL(page.url()).searchParams;
    expect(orderedParams.get('NamePrefix')).toBe(`${prefixRoot}/`);
    expect(orderedParams.getAll('sortBy')).toEqual([]);
    expect(orderedParams.getAll('SortBy')).toEqual(['created_at desc']);
  });
});
