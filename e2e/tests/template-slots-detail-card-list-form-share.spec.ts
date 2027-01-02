/**
 * The slots inside a detail page, at the bottom of cards, on an empty list,
 * above the entity forms and on the public share page.
 * See docs/plans/2026-12-23-more-template-slots.md.
 */
import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures/a11y.fixture';

const suffix = () => `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;

async function pick(page: Page, combobox: string, name: string) {
  const input = page.getByRole('combobox', { name: combobox });
  await input.click();
  await input.fill(name);
  await page.getByRole('option', { name }).first().click();
}

test('a group page shows the body, replaces Related Entities and ends the sidebar with the footer', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const cat = await apiClient.createCategory(`Slots detail ${id}`, '', {
    CustomDetailBody: '<h2>Spec sheet</h2><p x-text="\'Alpine \' + entity.Name"></p>',
    CustomDetailBodyCSS: '.custom-detail-body h2 { font-style: italic; }',
    CustomRelatedEntities: '<p>My own related list</p>',
    CustomSidebarFooter: '<p>Sidebar end</p>',
  });
  const group = await apiClient.createGroup({ name: `Slots group ${id}`, categoryId: cat.ID });
  await page.goto(`/group?id=${group.ID}`);
  await expect(page.locator('.custom-detail-body')).toContainText(`Alpine Slots group ${id}`);
  await expect(page.getByRole('heading', { name: 'Spec sheet' })).toHaveCSS('font-style', 'italic');
  // A set slot is content, so the section is open without a click.
  await expect(page.locator('.custom-related-entities')).toBeVisible();
  await expect(page.locator('.custom-sidebar-footer')).toContainText('Sidebar end');
  await checkA11y();
});

test('a card ends with its footer, and an empty list shows the author\'s text and Clear filters', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const cat = await apiClient.createCategory(`Slots list ${id}`, '', {
    CustomCardFooter: '<p>Card end [property path="Name"]</p>',
    CustomListEmpty: '<p>No books in [property path="Name"].</p>',
    CustomListEmptyCSS: '.custom-list-empty { color: rgb(0, 0, 128); }',
  });
  await apiClient.createGroup({ name: `Slots card ${id}`, categoryId: cat.ID });
  await page.goto(`/groups?categories=${cat.ID}`);
  await expect(page.locator('.custom-card-footer')).toHaveText(`Card end Slots card ${id}`);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/groups?categories=${cat.ID}&name=nothing-has-this-name`);
  const empty = page.locator('.custom-list-empty');
  await expect(empty).toHaveText(`No books in Slots list ${id}.`);
  await expect(empty).toHaveCSS('color', 'rgb(0, 0, 128)');
  await expect(page.getByRole('link', { name: 'Clear filters', exact: true }).first()).toBeVisible();
  await expect(page.getByText('No groups match')).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  await checkA11y();
});

test('the resources table heads its extra column with the author\'s text', async ({ page, apiClient }) => {
  const id = suffix();
  const rc = await apiClient.createResourceCategory(`Slots table ${id}`, '', { CustomCell: 'x', CustomCellHeader: '<strong>Rating</strong>' });
  await page.goto(`/resources/details?resourceCategoryId=${rc.ID}`);
  await expect(page.getByRole('columnheader', { name: 'Rating', exact: true })).toBeVisible();
  await expect(page.getByRole('columnheader', { name: 'Custom', exact: true })).toHaveCount(0);
});

test('the form guide follows the category picker and cannot submit the form', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  await apiClient.createCategory(`Guide books ${id}`, '', {
    CustomFormGuide: '<p>Use the cover title.</p><p x-data="{ n: 1 }"><button type="submit" @click="n++">More</button> <output x-text="n"></output></p>',
    CustomFormGuideCSS: '.custom-form-guide p { color: rgb(0, 0, 128); }',
  });
  const films = await apiClient.createCategory(`Guide films ${id}`, '', { CustomFormGuide: '<p>Add the release year.</p>' });
  await apiClient.createCategory(`Guide none ${id}`);

  await page.goto('/group/new');
  const mount = page.getByTestId('form-guide');
  await expect(mount).toBeHidden();

  await pick(page, 'Category', `Guide books ${id}`);
  const guide = page.getByRole('region', { name: `Guide for Guide books ${id}` });
  await expect(guide).toContainText('Use the cover title.');
  await expect(guide.locator('p').first()).toHaveCSS('color', 'rgb(0, 0, 128)');
  await expect(page.locator('[aria-live]').filter({ hasText: `Guide for Guide books ${id} shown above the form` })).toHaveCount(1);
  // Alpine runs in the loaded guide, and its submit button has no form to submit.
  await guide.getByRole('button', { name: 'More' }).click();
  await expect(guide.locator('output')).toHaveText('2');
  await expect(page).toHaveURL(/\/group\/new$/);
  await checkA11y();

  await page.getByRole('button', { name: `Remove Guide books ${id}` }).click();
  await expect(mount).toBeHidden();
  await pick(page, 'Category', `Guide none ${id}`);
  await expect(mount).toBeHidden();

  // The server fills it for a category the page opens with.
  await page.goto(`/group/new?categoryId=${films.ID}`);
  await expect(page.getByRole('region', { name: `Guide for Guide films ${id}` })).toContainText('Add the release year.');
});

test('a guide leaves with its styles, and does not move the picker the reader is using', async ({ page, apiClient }) => {
  const id = suffix();
  const red = 'rgb(200, 0, 0)';
  const blue = 'rgb(0, 0, 200)';
  await apiClient.createNoteType(`Style red ${id}`, '', { CustomFormGuide: '<p style="height: 400px">Red guide.</p>', CustomFormGuideCSS: `.custom-form-guide p { color: ${red}; } label { letter-spacing: 3px; }` });
  await apiClient.createNoteType(`Style blue ${id}`, '', { CustomFormGuide: '<p>Blue guide.</p>', CustomFormGuideCSS: `.custom-form-guide p { color: ${blue}; }` });
  await page.setViewportSize({ width: 1000, height: 600 });
  await page.goto('/note/new');
  const picker = page.getByRole('combobox', { name: 'Note Type' });
  const guide = page.getByTestId('form-guide').locator('p');
  const label = page.locator('#entity-form label').first();
  const spacing = await label.evaluate((el) => getComputedStyle(el).letterSpacing);
  await picker.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  expect(await page.locator('#entity-form').evaluate((el) => el.getBoundingClientRect().top)).toBeLessThan(0);
  const offsetOf = () => page.locator('#entity-form').evaluate((el) => Math.round(el.getBoundingClientRect().top));

  const before = await offsetOf();
  await pick(page, 'Note Type', `Style red ${id}`);
  await expect(guide).toHaveCSS('color', red);
  await expect(label).toHaveCSS('letter-spacing', '3px');
  expect(Math.abs((await offsetOf()) - before)).toBeLessThanOrEqual(2);

  for (const [from, to, color] of [['red', 'blue', blue], ['blue', 'red', red]]) {
    const remove = page.getByRole('button', { name: `Remove Style ${from} ${id}` });
    // Hovering does the scrolling that Playwright does before a click, so it is not measured.
    await remove.hover();
    const held = await offsetOf();
    await remove.click();
    await expect(page.getByTestId('form-guide')).toBeHidden();
    expect(Math.abs((await offsetOf()) - held)).toBeLessThanOrEqual(2);
    await expect(label).toHaveCSS('letter-spacing', spacing);
    await pick(page, 'Note Type', `Style ${to} ${id}`);
    await expect(guide).toHaveCSS('color', color);
    expect(Math.abs((await offsetOf()) - held)).toBeLessThanOrEqual(2);
  }
});

test('removing a guide the reader has partly scrolled past keeps the picker on the screen', async ({ page, apiClient }) => {
  const id = suffix();
  const category = await apiClient.createCategory(`Tall ${id}`, '', { CustomFormGuide: '<p style="height: 900px" x-data="{ open: true }"><span x-show="open">Tall guide.</span></p>' });
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/group/new?categoryId=${category.ID}`);
  const remove = page.getByRole('button', { name: `Remove Tall ${id}` });
  await page.evaluate(() => window.scrollTo(0, 500));
  // The top of the form is in view, the top of the guide is not.
  expect(await page.locator('#entity-form').evaluate((el) => el.getBoundingClientRect().top)).toBeGreaterThan(0);
  await remove.click();
  await expect(page.getByTestId('form-guide')).toBeHidden();
  await expect(page.getByRole('combobox', { name: 'Category' })).toBeInViewport();
  await pick(page, 'Category', `Tall ${id}`);
  await expect(page.getByText('Tall guide.')).toBeInViewport();
});

test('a link beside the picker says a guide is above, and leads to it', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const guide = '<p style="height: 400px">Read me first.</p><button type="button">In the guide</button>';
  await apiClient.createNoteType(`Cue <b> & ${id}`, '', { CustomFormGuide: guide });
  await apiClient.createNoteType(`Plain ${id}`);
  const resourceCategory = await apiClient.createResourceCategory(`Cue res ${id}`, '', { CustomFormGuide: guide });
  const link = page.locator('[data-form-guide-link]').getByRole('link');

  await page.goto('/note/new');
  await expect(link).toBeHidden();
  await pick(page, 'Note Type', `Plain ${id}`);
  await expect(link).toBeHidden();
  await page.getByRole('button', { name: `Remove Plain ${id}` }).click();
  // Scrolled down to the picker, where the guide opens out of sight.
  await page.getByRole('combobox', { name: 'Note Type' }).evaluate((el) => el.scrollIntoView({ block: 'center' }));
  await pick(page, 'Note Type', `Cue <b> & ${id}`);
  await expect(page.getByText('Read me first.')).not.toBeInViewport();
  await expect(link).toHaveText(`Guide for Cue <b> & ${id}, above the form`);
  await expect(link).toBeInViewport();
  await checkA11y();

  await link.focus();
  await page.keyboard.press('Enter');
  const region = page.getByRole('region', { name: `Guide for Cue <b> & ${id}` });
  await expect(region).toBeFocused();
  await expect(region.getByText('Read me first.')).toBeInViewport();
  await expect.poll(() => region.evaluate((el) => el.getBoundingClientRect().top)).toBeGreaterThanOrEqual(36);
  await page.keyboard.press('Tab');
  await expect(region.getByRole('button', { name: 'In the guide' })).toBeFocused();
  await expect(page).toHaveURL(/\/note\/new#form-guide$/);

  await page.getByRole('button', { name: `Remove Cue <b> & ${id}` }).click();
  await expect(link).toBeHidden();

  // The server renders it for a category the page opens with.
  await page.goto(`/resource/new?ResourceCategoryId=${resourceCategory.ID}`);
  await expect(link).toHaveText(`Guide for Cue res ${id}, above the form`);
  // The group form has its picker right under the guide.
  await page.goto('/group/new');
  await expect(page.locator('[data-form-guide-link]')).toHaveCount(0);
});

test('note and resource forms have a guide too', async ({ page, apiClient }) => {
  const id = suffix();
  await apiClient.createNoteType(`Guide type ${id}`, '', { CustomFormGuide: '<p>Note rules.</p>' });
  await apiClient.createResourceCategory(`Guide files ${id}`, '', { CustomFormGuide: '<p>File rules.</p>' });
  await page.goto('/note/new');
  await pick(page, 'Note Type', `Guide type ${id}`);
  await expect(page.getByRole('region', { name: `Guide for Guide type ${id}` })).toContainText('Note rules.');
  await page.goto('/resource/new');
  await pick(page, 'Resource Category', `Guide files ${id}`);
  await expect(page.getByRole('region', { name: `Guide for Guide files ${id}` })).toContainText('File rules.');
});

test('a share page uses the share header and footer', async ({ page, apiClient, workerServer, checkA11y }) => {
  const id = suffix();
  const type = await apiClient.createNoteType(`Share slots ${id}`, '', {
    ApplyTemplatesToShares: true,
    CustomHeader: '<p>Internal header</p>',
    CustomShareHeader: '<p>Welcome to [property path="Name"]</p>',
    CustomShareFooter: '<p>Printed on recycled pixels</p>',
    CustomShareFooterCSS: '.custom-note-footer p { color: rgb(0, 0, 128); }',
  });
  const note = await apiClient.createNote({ name: `Shared ${id}`, noteTypeId: type.ID });
  const shared = await (await page.request.post(`/v1/note/share?noteId=${note.ID}`)).json();
  await page.goto(`http://127.0.0.1:${workerServer.sharePort}/s/${shared.shareToken}`);
  await expect(page.getByText(`Welcome to Shared ${id}`)).toBeVisible();
  await expect(page.getByText('Printed on recycled pixels')).toHaveCSS('color', 'rgb(0, 0, 128)');
  await expect(page.getByText('Internal header')).toHaveCount(0);
  await checkA11y();
});

test('every new slot can be typed, previewed and saved from the note type form', async ({ page, apiClient }) => {
  const id = suffix();
  const type = await apiClient.createNoteType(`Edit slots ${id}`);
  await page.goto(`/noteType/edit?id=${type.ID}`);
  const slots: Record<string, string> = {
    CustomDetailBody: 'Custom Detail Body', CustomRelatedEntities: 'Custom Related Entities', CustomSidebarFooter: 'Custom Sidebar Footer',
    CustomCardFooter: 'Custom Card Footer', CustomCalendarEntry: 'Custom Calendar Entry', CustomListEmpty: 'Custom List Empty', CustomFormGuide: 'Custom Form Guide',
    CustomShareHeader: 'Custom Share Header', CustomShareFooter: 'Custom Share Footer',
  };
  for (const [slot, label] of Object.entries(slots)) {
    await page.locator(`[data-template-cluster="${slot}"] > summary`).click();
    await page.locator(`.cm-content[aria-label="${label}"]`).click();
    await page.keyboard.type(`text of ${slot}`);
  }
  // A carrier slot previews without an entity.
  const preview = page.locator('[data-slot-preview="CustomFormGuide"]');
  await preview.scrollIntoViewIfNeeded();
  await expect(preview.locator('iframe').contentFrame().locator('body')).toContainText('text of CustomFormGuide');
  await page.getByRole('button', { name: 'Save', exact: true }).first().click();
  await page.waitForURL(/\/noteType\?id=/);
  const saved = (await (await page.request.get(`/v1/note/noteTypes?name=${encodeURIComponent(`Edit slots ${id}`)}`)).json())[0];
  for (const slot of Object.keys(slots)) expect(saved[slot]).toBe(`text of ${slot}`);
});
