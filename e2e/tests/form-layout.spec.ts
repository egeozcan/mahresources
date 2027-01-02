/**
 * A category lays out the create and edit form through its Section Config ("form"): fields under
 * another name, folded into "More fields", or not shown.
 * See docs/plans/2027-01-02-edit-forms.md.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures/a11y.fixture';

const suffix = () => `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
const config = (fields: object, title = '') => JSON.stringify({ form: { title, fields } });
const schema = JSON.stringify({ type: 'object', properties: { size: { type: 'string' } } });

async function pick(page: Page, combobox: string, name: string) {
  const input = page.getByRole('combobox', { name: combobox, exact: true });
  await input.click();
  await input.fill(name);
  await page.getByRole('option', { name }).first().click();
}
const more = (page: Page) => page.getByTestId('form-more-fields');

test('a group form follows its category, keeps what it hides and saves it', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const cat = await apiClient.createCategory(`Laid out ${id}`, '', {
    MetaSchema: schema,
    SectionConfig: config({
      category: { state: 'more' }, name: { label: 'What' }, url: { state: 'off' }, tags: { state: 'more', label: 'Labels' },
      groups: { state: 'off' }, owner: { label: 'Who does it' },
    }, 'Details'),
  });
  const plain = await apiClient.createCategory(`Plain ${id}`);
  const tag = await apiClient.createTag(`Tag ${id}`);
  const group = await apiClient.createGroup({ name: `Group ${id}`, categoryId: cat.ID, url: 'https://example.org/kept', tags: [tag.ID] });

  await page.goto(`/group/edit?id=${group.ID}`);
  await expect(page.getByRole('heading', { name: 'Details' })).toBeVisible();
  await expect(page.getByLabel('What')).toHaveValue(`Group ${id}`);
  await expect(page.getByRole('combobox', { name: 'Who does it' })).toBeVisible();
  await expect(page.locator('#entity-form').getByText('Relations', { exact: true })).toBeHidden();
  // The URL is "off" but has a value, so it is not hidden without a word; Groups is empty.
  await expect(more(page).locator('summary')).toHaveText('More fields: Category, URL, Labels');
  await expect(page.getByLabel('URL')).toBeHidden();
  await checkA11y();

  await more(page).locator('summary').click();
  await expect(page.getByLabel('URL')).toHaveValue('https://example.org/kept');
  await expect(more(page).getByRole('button', { name: `Remove Tag ${id}` })).toBeVisible();
  await page.evaluate(() => window.scrollTo(0, 0)); // or the sticky navigation covers a toolbar
  await checkA11y();

  // Without a layout the form is as it always was, and the field being used stays put.
  await page.goto(`/group/new?categoryId=${plain.ID}`);
  await expect(page.getByLabel('URL')).toBeVisible();
  await expect(more(page)).toBeHidden();

  await page.goto(`/group/edit?id=${group.ID}`);
  await page.locator('#entity-form button[type=submit]').click();
  await page.waitForURL(/\/group\?id=/);
  const saved = await apiClient.getGroup(group.ID);
  expect(saved.URL).toBeTruthy();
  expect(JSON.stringify(saved.Tags)).toContain(`Tag ${id}`);
  expect(saved.CategoryId).toBe(cat.ID);
});

test('choosing a category lays the form out at once, and another one undoes it', async ({ page, apiClient }) => {
  const id = suffix();
  await apiClient.createCategory(`First ${id}`, '', { MetaSchema: schema, SectionConfig: config({ category: { state: 'more' }, url: { state: 'off' }, owner: { label: 'Holder' } }, 'Facts') });
  await apiClient.createCategory(`Second ${id}`, '', { MetaSchema: schema, SectionConfig: config({ tags: { state: 'more' } }) });
  await page.goto('/group/new');
  await page.getByLabel('Name').fill('kept while choosing');
  await pick(page, 'Category', `First ${id}`);
  await expect(page.getByRole('heading', { name: 'Facts' })).toBeVisible();
  await expect(page.getByLabel('URL')).toBeHidden();
  await expect(page.getByRole('combobox', { name: 'Holder' })).toBeVisible();
  await expect(more(page)).toBeHidden(); // the category stays where somebody is choosing it
  await page.getByRole('button', { name: `First ${id}` }).first().click();
  await expect(page.getByLabel('URL')).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Owner' })).toBeVisible();
  await pick(page, 'Category', `Second ${id}`);
  await expect(more(page).locator('summary')).toHaveText('More fields: Tags');
  await expect(page.getByRole('heading', { name: 'Meta Data (Schema Enforced)' })).toBeVisible();
  await expect(page.getByLabel('Name')).toHaveValue('kept while choosing');
});

test('note and resource forms are laid out too, and pickers work inside More fields', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  await apiClient.createTag(`Inside ${id}`);
  const type = await apiClient.createNoteType(`Note kind ${id}`, '', {
    SectionConfig: config({ startDate: { state: 'off' }, endDate: { state: 'more', label: 'Until' }, tags: { state: 'more' }, category: { state: 'more' }, name: { state: 'off', label: 'What' } }),
  });
  await page.goto(`/note/new?noteTypeId=${type.ID}`);
  await expect(page.getByLabel('What')).toBeVisible();
  await expect(page.getByLabel('Start Date')).toBeHidden();
  await more(page).locator('summary').click();
  await expect(page.getByLabel('Until')).toBeVisible();
  await pick(page, 'Tags', `Inside ${id}`);
  await page.getByLabel('What').fill(`Note ${id}`);
  await page.locator('#entity-form button[type=submit]').click();
  await page.waitForURL(/\/note\?id=/);
  await expect(page.getByRole('link', { name: `Inside ${id}` }).first()).toBeVisible();

  // Chosen in the form, not only opened with.
  await page.goto('/note/new');
  await expect(page.getByLabel('Start Date')).toBeVisible();
  await pick(page, 'Note Type', `Note kind ${id}`);
  await expect(page.getByLabel('Start Date')).toBeHidden();

  const rc = await apiClient.createResourceCategory(`File kind ${id}`, '', {
    SectionConfig: config({ series: { state: 'off' }, notes: { state: 'more' }, category: { state: 'more' }, owner: { label: 'Holder' } }),
  });
  await page.goto(`/resource/new?ResourceCategoryId=${rc.ID}`);
  await expect(page.getByRole('combobox', { name: 'Holder' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Series' })).toBeHidden();
  await expect(more(page).locator('summary')).toHaveText('More fields: Notes, Resource Category');
  await checkA11y();
  await page.goto('/resource/new');
  await pick(page, 'Resource Category', `File kind ${id}`);
  await expect(page.getByRole('combobox', { name: 'Holder' })).toBeVisible();
});

test('a folded field that the browser refuses opens More fields', async ({ page, apiClient }) => {
  const id = suffix();
  const cat = await apiClient.createCategory(`Refused ${id}`, '', { SectionConfig: config({ url: { state: 'more' } }) });
  await page.goto(`/group/new?categoryId=${cat.ID}`);
  await page.getByLabel('Name').fill('x');
  await more(page).locator('summary').click();
  await page.getByLabel('URL').fill('not an address');
  await more(page).locator('summary').click();
  await expect(page.getByLabel('URL')).toBeHidden();
  await page.locator('#entity-form button[type=submit]').click();
  await expect(page.getByLabel('URL')).toBeVisible();
  await expect(page).toHaveURL(/\/group\/new/);
});

test('the category editor sets the layout, by keyboard too', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const cat = await apiClient.createCategory(`Editor ${id}`, '', { SectionConfig: '{"tags":false,"form":{"fields":{"groups":{"state":"off"}}}}' });
  await page.goto(`/category/edit?id=${cat.ID}`);
  const part = page.getByRole('group', { name: 'Create and edit form' });
  await expect(part.getByRole('radiogroup', { name: 'Where Groups goes' }).getByRole('radio', { name: 'Hidden' })).toBeChecked();
  await part.getByRole('radiogroup', { name: 'Where URL goes' }).getByRole('radio', { name: 'Shown' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(part.getByRole('radiogroup', { name: 'Where URL goes' }).getByRole('radio', { name: 'More fields' })).toBeChecked();
  await part.getByRole('textbox', { name: 'Another name for Owner' }).fill('Holder');
  await part.getByLabel('Heading of the metadata').fill('Facts');
  await checkA11y();
  await page.getByRole('button', { name: /^(Save|Submit)/ }).first().click();
  await page.waitForURL(/\/category\?id=/);
  const saved = (await apiClient.getCategories()).find((c: { ID: number }) => c.ID === cat.ID) as any;
  const stored = typeof saved.sectionConfig === 'string' ? JSON.parse(saved.sectionConfig) : saved.sectionConfig;
  expect(stored.tags).toBe(false);
  expect(stored.form).toEqual({ title: 'Facts', fields: { groups: { state: 'off' }, url: { state: 'more' }, owner: { label: 'Holder' } } });
});

test('a schema groups its fields, keeps what it does not draw, and opens a group that blocks the save', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const cat = await apiClient.createCategory(`Grouped ${id}`, '', {
    MetaSchema: JSON.stringify({
      type: 'object',
      'x-form': { groups: [{ key: 'repeat', title: 'More about repeating' }, { key: 'auto', title: 'Filled in' }], extra: 'more' },
      properties: {
        due: { type: 'string', format: 'date', title: 'Due', 'x-form': { width: 'half' } },
        time: { type: 'string', title: 'Time', 'x-form': { width: 'half' } },
        every: { type: 'integer', title: 'Every', minimum: 1, 'x-concrete': true, 'x-form': { group: 'repeat' } },
        last: { type: 'string', title: 'Last done', readOnly: true, 'x-form': { group: 'auto' } },
        undo: { type: 'object', 'x-form': { hidden: true } },
      },
    }),
  });
  const meta = { due: '2027-01-05', every: 2, last: 'yesterday', undo: { a: [1] }, legacy: 'kept' };
  const group = await apiClient.createGroup({ name: `Grouped ${id}`, categoryId: cat.ID, meta: JSON.stringify(meta) });
  await page.goto(`/group/edit?id=${group.ID}`);
  const repeat = page.locator('details[data-form-group="repeat"]');
  await expect(repeat.locator('summary')).toHaveText('More about repeating (1 filled)');
  const [due, time] = [await page.getByLabel('Due').boundingBox(), await page.getByLabel('Time').boundingBox()];
  expect(Math.abs(due!.y - time!.y)).toBeLessThan(4);
  await checkA11y();

  // The message of a field in a closed group is out of sight, so the save opens it and goes there.
  await repeat.locator('summary').click();
  await page.getByLabel('Every').fill('-1');
  await repeat.locator('summary').click();
  await page.locator('#entity-form button[type=submit]').click();
  await expect(page.getByLabel('Every')).toBeFocused();
  await expect(repeat).toHaveAttribute('open', '');
  await checkA11y();
  await page.getByLabel('Every').fill('3');

  await page.locator('details[data-form-group="auto"] summary').click();
  await expect(page.locator('[data-field-path="last"]')).toContainText('yesterday');
  await expect(page.locator('[data-field-path="last"] input')).toHaveCount(0);
  await expect(page.locator('details[data-form-extra] summary')).toHaveText('Other fields (1 filled)');

  await page.setViewportSize({ width: 390, height: 844 });
  expect((await page.getByLabel('Time').boundingBox())!.y).toBeGreaterThan((await page.getByLabel('Due').boundingBox())!.y + 20);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

  await page.locator('#entity-form button[type=submit]').click();
  await page.waitForURL(/\/group\?id=/);
  expect((await apiClient.getGroup(group.ID) as any).Meta).toEqual({ ...meta, every: 3 });
});
