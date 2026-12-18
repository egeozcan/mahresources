import { test, expect } from '../fixtures/base.fixture';
import { fillCodeMirror } from '../helpers/codemirror';

test('preview, save, clear and restore a card title with its CSS', async ({ apiClient, page }) => {
  const cat = await apiClient.createCategory(`Recordings ${Date.now()}`);
  const group = await apiClient.createGroup({ name: 'Nocturne', categoryId: cat.ID, meta: '{"artist":"Arden"}' });
  const other = await apiClient.createCategory(`Scores ${Date.now()}`, undefined, {
    CustomSummary: '<span class="record-title">Score available</span>',
  });
  const score = await apiClient.createGroup({ name: 'Prelude', categoryId: other.ID });
  const title = '<strong class="record-title">[meta path="artist" inline="true"] · [property path="Name"]</strong>';
  const css = '.record-title { color: rgb(31, 57, 82); }';
  const edit = `/category/edit?id=${cat.ID}`;
  const list = `/groups?categories=${cat.ID}&categories=${other.ID}`;
  const slot = page.locator('[data-template-cluster="CustomCardTitle"]');
  const summary = slot.locator('> summary');
  const htmlEditor = slot.locator('.cm-content[aria-label="Custom Card Title"]');
  const cssEditor = slot.locator('.cm-content[aria-label="Custom Card Title CSS"]');
  const link = page.locator(`.card-title a[href="/group?id=${group.ID}"]`);
  async function save() {
    await page.locator('#template-editor-form').getByRole('button', { name: 'Save', exact: true }).click();
    await page.waitForURL(/\/category\?id=/);
  }

  await page.goto(edit);
  await summary.click();
  await fillCodeMirror(htmlEditor, title);
  await slot.locator('[data-slot-css] > summary').click();
  await fillCodeMirror(cssEditor, css);
  await slot.locator('iframe').scrollIntoViewIfNeeded();
  const sample = slot.frameLocator('iframe').locator('.record-title');
  await expect(sample).toHaveText('Arden · Nocturne');
  await expect(sample).toHaveCSS('color', 'rgb(31, 57, 82)');
  await save();
  await page.goto(list);
  await expect(link).toHaveAccessibleName('Arden · Nocturne');
  await expect(link.locator('.record-title')).toHaveCSS('color', 'rgb(31, 57, 82)');

  await page.goto(edit);
  await summary.click();
  await expect(htmlEditor).toHaveText(title);
  await fillCodeMirror(htmlEditor, '');
  await expect(summary).toHaveAccessibleName('Card Title, CSS only');
  await save();
  await page.goto(list);
  await expect(link).toHaveAccessibleName('Nocturne');
  await expect(link.locator('.record-title')).toHaveCount(0);
  // Even with the title cleared, paired CSS still styles matching classes across the page.
  await expect(page.locator(`.card-title a[href="/group?id=${score.ID}"]`)).toHaveAccessibleName('Prelude');
  await expect(page.getByText('Score available')).toHaveCSS('color', 'rgb(31, 57, 82)');

  await page.goto(edit);
  await summary.click();
  await page.getByTestId('slot-history-CustomCardTitle').click();
  const dialog = page.getByRole('dialog', { name: 'History of Custom Card Title' });
  await dialog.getByTestId('slot-history-rev-2').check();
  const previous = dialog.frameLocator('iframe[title="Preview of revision #2"]').locator('.record-title');
  await expect(previous).toHaveText('Arden · Nocturne');
  await expect(previous).toHaveCSS('color', 'rgb(31, 57, 82)');
  await dialog.getByRole('button', { name: 'Apply #2 to the editor' }).click();
  await expect(htmlEditor).toHaveText(title);
  await save();
  await page.goto(list);
  await expect(link).toHaveAccessibleName('Arden · Nocturne');
});

test('copying a resource category into a category keeps shared replacements and drops both preview pairs', async ({ page }) => {
  const response = await page.request.post('/v1/resourceCategory', {
    form: {
      name: `Albums ${Date.now()}`,
      CustomDetailDescription: 'By [property path="Name"]',
      CustomDetailDescriptionCSS: '.credit { color: navy; }',
      CustomDetailPreview: 'Album cover',
      CustomDetailPreviewCSS: '.cover { color: red; }',
      CustomCardPreview: 'Track artwork',
      CustomCardPreviewCSS: '.art { color: blue; }',
    },
  });
  expect(response.ok()).toBeTruthy();
  const rc = await response.json();
  await page.goto('/category/new');
  await page.locator('#tb-copy').selectOption(`resourceCategory:${rc.ID}`);
  await page.getByTestId('template-bundle-tools').getByRole('button', { name: 'Copy', exact: true }).click();
  await expect(page.locator('input[name="CustomDetailDescription"]')).toHaveValue('By [property path="Name"]');
  await expect(page.locator('input[name="CustomDetailDescriptionCSS"]')).toHaveValue('.credit { color: navy; }');
  const exported = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Export bundle' }).click();
  const stream = await (await exported).createReadStream();
  let json = '';
  for await (const chunk of stream) json += chunk;
  expect(JSON.parse(json).slots).toMatchObject({
    detailDescription: 'By [property path="Name"]',
    detailDescriptionCSS: '.credit { color: navy; }',
    detailPreview: '', detailPreviewCSS: '', cardPreview: '', cardPreviewCSS: '',
  });
});

test('both the live and revision previews explain why a title will fall back', async ({ apiClient, page }) => {
  const response = await page.request.post('/v1/category', {
    form: { name: `Title warnings ${Date.now()}`, CustomDetailTitle: '<button>Play</button>' },
  });
  expect(response.ok()).toBeTruthy();
  const cat = await response.json();
  await apiClient.createGroup({ name: 'Andante', categoryId: cat.ID });
  await page.goto(`/category/edit?id=${cat.ID}`);
  const slot = page.locator('[data-template-cluster="CustomDetailTitle"]');
  await slot.locator('> summary').click();
  await slot.locator('iframe').scrollIntoViewIfNeeded();
  await expect(slot.locator('[data-slot-preview]')).toContainText('The built-in title will appear');
  await page.getByTestId('slot-history-CustomDetailTitle').click();
  const dialog = page.getByRole('dialog', { name: 'History of Custom Detail Title' });
  await dialog.getByTestId('slot-history-rev-1').check();
  await expect(dialog.getByRole('list', { name: 'Template issues' })).toContainText('The built-in title will appear');
});
