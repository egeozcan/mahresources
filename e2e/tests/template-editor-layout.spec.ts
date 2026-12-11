/**
 * Layout of the three template carrier editors (category, resource category,
 * note type): the whole-template generator lives in the Templates section,
 * next to the "Preview against" picker it sends its sample from, and the reuse
 * panel holds only preset, copy and the bundle file. See
 * docs/plans/2026-12-11-category-template-editor-ux.md.
 */
import { test, expect } from '../fixtures/base.fixture';

const EDITORS = ['/category/new', '/resourceCategory/new', '/noteType/new'];

for (const path of EDITORS) {
  test.describe(`${path} layout`, () => {
    test('the generator is in the Templates section, visible without opening anything', async ({ page }) => {
      await page.goto(path);
      const templates = page.locator('#editor-templates');
      await expect(templates.getByRole('heading', { level: 2, name: 'Templates' })).toBeVisible();
      await expect(templates.getByRole('heading', { level: 3, name: 'Generate templates with AI' })).toBeVisible();

      const prompt = page.getByTestId('template-bundle-generate-prompt');
      await expect(prompt).toBeVisible();
      await expect(page.getByLabel('Describe the templates you want')).toBeVisible();
      await expect(templates.getByTestId('template-bundle-generate-prompt')).toHaveCount(1);
      await expect(templates.getByRole('button', { name: 'Generate templates', exact: true })).toBeVisible();

      // The generator comes after "Preview against", whose entity it sends.
      const order = await page.evaluate(() => {
        const picker = document.querySelector('#editor-templates [data-template-preview-context]');
        const gen = document.querySelector('[data-testid="template-bundle-generate-prompt"]');
        return !!picker && !!gen && !!(picker.compareDocumentPosition(gen) & Node.DOCUMENT_POSITION_FOLLOWING);
      });
      expect(order, 'generator follows the Preview against picker').toBe(true);
    });

    test('the reuse panel holds preset, copy and the bundle file, and no generation controls', async ({ page }) => {
      await page.goto(path);
      const reuse = page.locator('#editor-start');
      await expect(reuse.getByRole('heading', { level: 2, name: 'Reuse a template' })).toBeVisible();
      const panel = page.getByTestId('template-bundle-tools');
      await expect(panel.locator('> summary')).toHaveText('Preset, copy or bundle file');
      await expect(panel.getByTestId('template-bundle-generate-prompt')).toHaveCount(0);
      await expect(panel.getByTestId('template-bundle-generate-button')).toHaveCount(0);
      await expect(panel.locator('#tb-preset')).toHaveCount(1);
      await expect(panel.locator('#tb-copy')).toHaveCount(1);
      // Open on a create page.
      await expect(panel).toHaveJSProperty('open', true);
      await expect(panel.getByRole('button', { name: 'Export bundle' })).toBeVisible();
      await expect(panel.getByText('Import bundle')).toBeVisible();
    });

    test('an empty Meta schema is called out in the generator, once', async ({ page }) => {
      await page.goto(path);
      const notice = page.getByTestId('template-generate-schema-notice');
      await expect(notice).toBeVisible();
      await expect(notice).toContainText('The Meta schema has no fields yet');
      await expect(notice.getByRole('link', { name: 'Add fields under Metadata' })).toHaveAttribute('href', '#editor-metadata');
    });
  });
}

test('the schema notice is absent when the category has a schema, and returns when it is emptied', async ({ page, apiClient }) => {
  const cat = await apiClient.createCategory(`Layout Schema ${Date.now()}`, undefined, {
    MetaSchema: JSON.stringify({ type: 'object', properties: { cookingTime: { type: 'number' } } }),
  });
  await page.goto(`/category/edit?id=${cat.ID}`);
  await expect(page.getByTestId('template-bundle-generate-prompt')).toBeVisible();
  await expect(page.getByTestId('template-generate-schema-notice')).toBeHidden();

  // Replace the schema with one that has no properties, then come back to the generator.
  await page.evaluate(() => {
    const input = document.querySelector('[name="MetaSchema"]') as HTMLInputElement | HTMLTextAreaElement;
    input.value = '{"type":"object"}';
  });
  await page.getByTestId('template-bundle-generate-prompt').focus();
  await expect(page.getByTestId('template-generate-schema-notice')).toBeVisible();
});
