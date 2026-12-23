/**
 * Every template and Markdown preview scrolls with the keyboard. Desktop Chrome runs
 * a sandboxed frame in its own process and Tab passes over one that holds nothing
 * focusable, so each preview document has a focusable body with its own focus ring.
 * The draft preview has its own spec (template-draft-preview-a11y.spec.ts).
 */
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/a11y.fixture';
import { openTemplateSectionsOnLoad } from '../../helpers/template-sections';

const LONG = '<p>Line</p>'.repeat(60);

/** From `before`, the control that precedes the frame, Tab in, scroll, and Shift+Tab back. */
async function scrollsWithTheKeyboard(page: Page, before: Locator, frame: Locator) {
  const body = frame.contentFrame().locator('body');
  await expect(body.getByText('Line').first()).toBeVisible();
  await before.focus();
  await page.keyboard.press('Tab');
  await expect(body).toBeFocused();
  await expect.poll(() => body.evaluate((b) => getComputedStyle(b, '::after').outlineColor)).toBe('rgb(217, 119, 6)');
  await page.keyboard.press('PageDown');
  await expect.poll(() => body.evaluate(() => window.scrollY)).toBeGreaterThan(0);
  await page.keyboard.press('Shift+Tab');
  await expect(before).toBeFocused();
}

test('the live slot preview scrolls with the keyboard, and its links come next', async ({ page, apiClient, checkA11y }) => {
  await openTemplateSectionsOnLoad(page);
  const category = await apiClient.createCategory(`Preview keys ${Date.now()}`, '', { CustomHeader: `${LONG}<a href="#x">In the preview</a>` });
  await apiClient.createGroup({ name: `Preview keys group ${Date.now()}`, categoryId: category.ID });
  await page.goto(`/category/edit?id=${category.ID}`);
  const preview = page.locator('[data-slot-preview="CustomHeader"]');
  await preview.scrollIntoViewIfNeeded();
  const frame = preview.locator('iframe');
  await scrollsWithTheKeyboard(page, preview.getByRole('button', { name: 'Refresh the preview' }), frame);
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(frame.contentFrame().getByRole('link', { name: 'In the preview' })).toBeFocused();
  await checkA11y();
});

test('a revision render scrolls with the keyboard', async ({ page, apiClient }) => {
  const name = `Revision keys ${Date.now()}`;
  const category = await apiClient.createCategory(name, '', { CustomHeader: LONG });
  await apiClient.createGroup({ name: `Revision keys group ${Date.now()}`, categoryId: category.ID });
  const saved = await page.request.post('/v1/category', { form: { ID: String(category.ID), name, CustomHeader: `${LONG}<p>two</p>` } });
  expect(saved.ok()).toBeTruthy();
  await page.goto(`/category/revisions?id=${category.ID}`);
  await page.getByTestId('revision-compare-1').click();
  const render = page.getByTestId('revision-render-from-CustomHeader');
  await render.scrollIntoViewIfNeeded();
  await scrollsWithTheKeyboard(page, render.getByRole('button', { name: 'Refresh the render' }), render.locator('iframe'));
});

test('the Markdown preview scrolls with the keyboard', async ({ page, apiClient }) => {
  const note = await apiClient.createNote({ name: `Markdown keys ${Date.now()}`, description: 'Line\n\n'.repeat(60) });
  await page.goto(`/note/edit?id=${note.ID}`);
  const field = page.locator('[data-markdown-field="Description"]');
  const toggle = field.getByRole('button', { name: 'Preview' });
  await expect(field.locator('.cm-content')).toBeVisible();
  await toggle.click();
  await scrollsWithTheKeyboard(page, toggle, field.locator('iframe[data-markdown-preview]'));
});

test('the Markdown preview of an inline description scrolls with the keyboard and keeps the edit open', async ({ page, apiClient }) => {
  const note = await apiClient.createNote({ name: `Inline keys ${Date.now()}`, description: 'Line\n\n'.repeat(60) });
  await page.goto(`/note?id=${note.ID}`);
  await page.locator('[data-description-display]').first().dblclick();
  const region = page.locator('[data-description-editor]');
  await expect(region.locator('.cm-content')).toBeFocused();
  const toggle = region.getByRole('button', { name: 'Preview' });
  await toggle.click();
  await scrollsWithTheKeyboard(page, toggle, region.locator('iframe[data-markdown-preview]'));
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(region.getByRole('button', { name: 'Save' })).toBeFocused();
});

test('an inline edit opened again right after Tab stays open', async ({ page, apiClient }) => {
  const note = await apiClient.createNote({ name: `Inline again ${Date.now()}`, description: 'Line' });
  await page.goto(`/note?id=${note.ID}`);
  const display = page.locator('[data-description-display]').first();
  await display.dblclick();
  const region = page.locator('[data-description-editor]');
  await expect(region.locator('.cm-content')).toBeFocused();
  await region.getByRole('button', { name: 'Preview' }).click();
  await expect(region.locator('iframe').contentFrame().getByText('Line')).toBeVisible();
  await page.keyboard.press('Tab');
  await page.evaluate(() => {
    const cancel = [...document.querySelectorAll<HTMLElement>('[data-description-editor] button')].find((b) => b.textContent?.trim() === 'Cancel');
    cancel!.click();
    return new Promise<void>((done) => requestAnimationFrame(() => {
      document.querySelector('[data-description-display]')!.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
      done();
    }));
  });
  await expect(region).toBeVisible();
  await page.waitForTimeout(400); // longer than the editor waits to learn where focus went
  await expect(region).toBeVisible();
});
