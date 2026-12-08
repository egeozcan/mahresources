/**
 * Relations UX, relation detail page: the h2 sentence replaces the subtitle, the
 * From/To cards sit under it without an arrow or a relation badge, and the
 * sidebar says what the type is and where the reverse row is.
 * Plan: docs/plans/2026-12-08-relations-ux.md (Design 2).
 */
import { test, expect } from '../../fixtures/base.fixture';
import { acceptConfirm, confirmMessage, dismissConfirm } from '../../helpers/confirm-dialog';
import { seedAlice, reverseRowId, expectActionable, type AliceSeed } from '../../helpers/relations-ux';

test.describe('Relation detail page', () => {
  let s: AliceSeed;
  test.beforeAll(async ({ apiClient }) => { s = await seedAlice(apiClient); });

  test('the sentence is an h2 with linked groups, category parentheticals and a linked type', async ({ page }) => {
    await page.goto(`/relation?id=${s.rel.worksAt}`);
    const h2 = page.locator('main h2.relation-sentence');
    await expect(h2).toHaveCount(1);
    await expect(h2.locator('.relation-line__side[data-side="from"] a').first()).toHaveAttribute('href', `/group?id=${s.alice}`);
    await expect(h2.locator('.relation-line__side[data-side="to"] a').first()).toHaveAttribute('href', `/group?id=${s.acme}`);
    await expect(h2.locator('a.card-badge--relation')).toHaveText(s.types.worksAt);
    await expect(h2.locator('a.card-badge--relation')).toHaveAttribute('href', /^\/relationType\?id=\d+$/);
    // The category chip is a parenthetical for a screen reader: "Alice (Person) works at ...".
    await expect(h2).toHaveAccessibleName(`${s.names.alice} (RUX Person ${s.stamp}) ${s.types.worksAt} ${s.names.acme} (RUX Company ${s.stamp})`);
    await expect(h2.locator('svg[aria-hidden="true"]')).toHaveCount(1);
  });

  test('heading order: h1, h2 sentence, h3 From/To, h4 card titles; no arrow, no relation badge on the cards', async ({ page }) => {
    await page.goto(`/relation?id=${s.rel.worksAt}`);
    const heads = await page.locator('main h1, main h2, main h3, main h4, #page-title').evaluateAll((els) =>
      els.map((e) => `${e.tagName}:${(e.textContent ?? '').replace(/\s+/g, ' ').trim()}`));
    const wanted = heads.filter((h) => /^H[1-4]:/.test(h) && !/^H1:$/.test(h));
    const levels = wanted.map((h) => h.slice(0, 2));
    expect(levels.join(',')).toBe('H1,H2,H3,H4,H3,H4');
    const cards = page.locator('main article.card');
    await expect(cards).toHaveCount(2);
    await expect(cards.nth(0).locator('h4.card-title')).toHaveText(s.names.alice);
    await expect(cards.nth(1).locator('h4.card-title')).toHaveText(s.names.acme);
    await expect(page.locator('main article.card .card-badge--relation')).toHaveCount(0);
    await expect(page.locator('main .detail-panel svg')).toHaveCount(0);
    // The one description of the relation is on the page once.
    await expect(page.locator('main')).toContainText('Since 2021, robotics division');
  });

  test('sidebar: Type and the reverse row', async ({ page }) => {
    await page.goto(`/relation?id=${s.rel.worksAt}`);
    const typeH2 = page.locator('h2.sidebar-group-title', { hasText: /^\s*Type\s*$/ });
    await expect(typeH2).toHaveCount(1);
    const typeBlock = typeH2.locator('xpath=..');
    await expect(typeBlock.locator('a.card-badge--relation')).toHaveText(s.types.worksAt);
    // Direction is readable text ("to") with the visual arrow hidden from assistive technology.
    await expect(typeBlock).toContainText(`RUX Person ${s.stamp} to`);
    await expect(typeBlock).toContainText(`RUX Company ${s.stamp}`);
    await expect(typeBlock.locator('span.sr-only', { hasText: /^to$/ })).toHaveCount(1);
    await expect(typeBlock.locator('span[aria-hidden="true"]', { hasText: '→' })).toHaveCount(1);

    const reverseId = await reverseRowId(page.request, s.alice, s.acme);
    const revH2 = page.locator('h2.sidebar-group-title', { hasText: /^\s*Reverse row\s*$/ });
    await expect(revH2).toHaveCount(1);
    const revBlock = revH2.locator('xpath=..');
    await expect(revBlock).toContainText(`${s.names.acme}`);
    await expect(revBlock).toContainText(s.types.employs);
    await expect(revBlock.getByRole('link', { name: 'Open reverse relation' })).toHaveAttribute('href', `/relation?id=${reverseId}`);
    await expect(revBlock).toContainText('Deleted with this relation.');
  });

  test('a one-way type has a Type block and no Reverse row block', async ({ page }) => {
    await page.goto(`/relation?id=${s.rel.knowsBob}`);
    await expect(page.locator('h2.sidebar-group-title', { hasText: /^\s*Type\s*$/ })).toHaveCount(1);
    await expect(page.locator('h2.sidebar-group-title', { hasText: /Reverse row/ })).toHaveCount(0);
  });

  test('an unnamed relation keeps the h1 fallback and a quieter h2', async ({ page }) => {
    await page.goto(`/relation?id=${s.rel.worksAt}`);
    await expect(page.locator('#page-title')).toContainText(`Relation from ${s.names.alice} to ${s.names.acme}`);
    await expect(page.locator('h2.relation-sentence')).toHaveCSS('font-size', '16px');
    await expect(page.locator('h2.relation-sentence')).toHaveCSS('color', 'rgb(87, 83, 78)');
    // A named one has the larger h2 and its Name as h1.
    await page.goto(`/relation?id=${s.rel.caraKnows}`);
    await expect(page.locator('#page-title')).toContainText('College friends');
    await expect(page.locator('h2.relation-sentence')).toHaveCSS('font-size', '20px');
  });

  test('title-bar Delete shows the row confirm literally, with the reverse named', async ({ page, apiClient }) => {
    const x = await seedAlice(apiClient);
    await page.goto(`/relation?id=${x.rel.worksAt}`);
    const del = page.locator('section.title input[type="submit"][value="Delete"]');
    await del.click();
    expect(await confirmMessage(page)).toBe(`Delete "${x.names.alice} ${x.types.worksAt} ${x.names.acme}"? This also deletes its reverse, "${x.names.acme} ${x.types.employs} ${x.names.alice}".`);
    await dismissConfirm(page);
    await page.goto(`/relation?id=${x.rel.knowsBob}`);
    await page.locator('section.title input[type="submit"][value="Delete"]').click();
    expect(await confirmMessage(page)).toBe(`Delete "${x.names.alice} ${x.types.knows} ${x.names.bob}"?`);
    await acceptConfirm(page);
  });

  test('no horizontal overflow at 320px', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(`/relation?id=${s.rel.worksAt}`);
    expect(await page.evaluate(() => document.scrollingElement!.scrollWidth <= window.innerWidth)).toBe(true);
    // Not covered or clipped: the page's links and buttons pass actionability checks.
    const title = page.locator('section.title');
    for (const c of await title.locator('a, input[type="submit"], button').all()) await expectActionable(c);
    for (const c of await page.locator('.relation-line a:visible').all()) await expectActionable(c);
    // The sidebar is collapsed at this width: open the disclosure, then its links must be actionable too.
    await page.locator('#sidebar-disclosure > summary').click();
    const sidebar = page.locator('aside.sidebar');
    await expectActionable(sidebar.locator('a.card-badge--relation').first());
    await expectActionable(sidebar.getByRole('link', { name: 'Open reverse relation' }));
  });
});
