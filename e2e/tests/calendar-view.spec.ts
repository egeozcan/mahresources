/** The calendar view of the notes, groups and resources lists. */
import path from 'path';
import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures/a11y.fixture';

const suffix = () => `${Date.now()}${Math.floor(Math.random() * 1000)}`;
const day = (page: Page, date: string) => page.locator(`[data-calendar-day="${date}"]`);
const params = (page: Page) => new URL(page.url()).searchParams;

test('a reader switches to the calendar, picks a metadata key and opens a day', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const type = await apiClient.createNoteType(`Visits ${id}`);
  for (const [name, when] of [['Late', '2026-03-04T18:00'], ['Early', '2026-03-04T08:30'], ['Noon', '2026-03-04T12:00'], ['Night', '2026-03-04T23:59'], ['Next month', '2026-04-10']]) {
    await apiClient.createNote({ name: `${name} ${id}`, noteTypeId: type.ID, meta: JSON.stringify({ [`visit${id}`]: when }) });
  }
  await page.goto(`/notes?NoteTypeId=${type.ID}`);
  await page.getByRole('link', { name: 'Calendar', exact: true }).click();
  await expect(page).toHaveURL(/\/notes\/calendar\?/);
  const form = page.getByRole('form', { name: 'Month and date of the calendar' });
  await expect(form.getByLabel('Date', { exact: true })).toHaveValue('created');

  // The select alone goes nowhere; the key is a suggestion, and Show applies it.
  await form.getByLabel('Date', { exact: true }).selectOption('other');
  await expect(form.locator(`datalist option[value="visit${id}"]`)).toBeAttached();
  await form.getByLabel('Metadata key').fill(`visit${id}`);
  await form.getByLabel('Month', { exact: true }).fill('2026-03');
  await form.getByRole('button', { name: 'Show' }).click();
  await expect(page.getByRole('heading', { name: 'March 2026' })).toBeVisible();
  expect(params(page).get('calendarDate')).toBe(`meta.visit${id}`);
  expect(params(page).get('NoteTypeId')).toBe(String(type.ID));
  await expect(form.getByLabel('Date', { exact: true })).toHaveValue(`meta.visit${id}`);

  const fourth = day(page, '2026-03-04');
  await expect(fourth.locator('.calendar-view-link')).toHaveText([`Early ${id}`, `Noon ${id}`, `Late ${id}`]);
  await expect(fourth.getByRole('link', { name: '+1 more on Wednesday, 4 March' })).toBeVisible();
  await expect(day(page, '2026-03-05').getByRole('link')).toHaveCount(0);
  await checkA11y();

  // The day's list holds exactly the counted notes, survives a filter, and can be left.
  await fourth.getByRole('link', { name: '4 notes on Wednesday, 4 March' }).click();
  await expect(page.locator('.note-card')).toHaveCount(4);
  await expect(page.locator('[data-calendar-day-notice]')).toContainText(`whose “visit${id}” is 2026-03-04`);
  await checkA11y();
  await page.locator('aside input[name="Name"]').fill(`Noon ${id}`);
  await page.getByRole('button', { name: 'Apply Filters' }).click();
  await expect(page.locator('.note-card')).toHaveCount(1);
  expect(params(page).get('calendarDay')).toBe('2026-03-04');
  await page.goBack();
  await page.getByRole('link', { name: 'Remove the day' }).click();
  await expect(page.locator('.note-card')).toHaveCount(5);

  // Back on the calendar the month and the key are still there.
  await page.getByRole('link', { name: 'Calendar', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'March 2026' })).toBeVisible();
  await page.getByRole('link', { name: 'Next month, April 2026' }).click();
  await expect(day(page, '2026-04-10')).toContainText(`Next month ${id}`);
  await page.getByRole('link', { name: 'Next month, May 2026' }).click();
  await expect(page.locator('.calendar-view-empty')).toContainText(`No notes in May 2026 by “visit${id}”.`);
  await page.getByRole('link', { name: 'Earlier: April 2026' }).click();
  await expect(page.getByRole('heading', { name: 'April 2026' })).toBeVisible();
});

test('created, updated and a note\'s own dates each place it', async ({ page, apiClient }) => {
  const id = suffix();
  const type = await apiClient.createNoteType(`Dates ${id}`);
  const note = await apiClient.createNote({ name: `Trip ${id}`, noteTypeId: type.ID, startDate: '2026-03-04T23:30', endDate: '2026-03-09T01:00' });
  const show = async (date: string, month: string) => {
    await page.goto(`/notes/calendar?NoteTypeId=${type.ID}&calendarMonth=${month}`);
    await page.getByLabel('Date', { exact: true }).selectOption(date);
    await page.getByRole('button', { name: 'Show', exact: true }).click();
    await expect.poll(() => params(page).get('calendarDate')).toBe(date);
  };
  await show('startDate', '2026-03');
  await expect(day(page, '2026-03-04').getByRole('link', { name: `Trip ${id}` })).toHaveAttribute('href', `/note?id=${note.ID}`);
  await show('endDate', '2026-03');
  await expect(day(page, '2026-03-09')).toContainText(`Trip ${id}`);
  await expect(day(page, '2026-03-04')).not.toContainText(`Trip ${id}`);

  await page.getByRole('link', { name: 'Today', exact: true }).click();
  await page.getByLabel('Date', { exact: true }).selectOption('created');
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await expect(page.locator('.calendar-view-day[aria-current="date"]')).toContainText(`Trip ${id}`);
  // An unedited note has no updated date.
  await page.getByLabel('Date', { exact: true }).selectOption('updated');
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await expect(page.locator('.calendar-view-empty')).toContainText('No note in this list has that date.');
});

for (const entity of ['group', 'resource'] as const) {
  test(`a ${entity} category sets the calendar's entries and the date it opens on`, async ({ page, apiClient, checkA11y }) => {
    const id = suffix();
    const options = {
      SectionConfig: JSON.stringify({ calendarDate: 'meta.due' }),
      CustomCalendarEntry: `<a class="mine-${id}" href="/${entity}?id=[property path="ID"]"><strong x-text="entity.Meta.room"></strong> [property path="Name"]</a>`,
      CustomCalendarEntryCSS: `.mine-${id} { color: rgb(0, 0, 128); display: inline-block; min-height: 24px; }`,
    };
    const meta = JSON.stringify({ due: '2026-03-04', room: 'R2' });
    let filter: string, created: { ID: number };
    if (entity === 'group') {
      const category = await apiClient.createCategory(`Rooms ${id}`, '', options);
      created = await apiClient.createGroup({ name: `Visit ${id}`, categoryId: category.ID, meta });
      filter = `categories=${category.ID}`;
    } else {
      const category = await apiClient.createResourceCategory(`Rooms ${id}`, '', options);
      created = await apiClient.createResource({ filePath: path.join(__dirname, '../test-assets/sample-image.png'), name: `Visit ${id}`, resourceCategoryId: category.ID, meta });
      filter = `ResourceCategoryId=${category.ID}`;
    }
    await page.goto(`/${entity}s/calendar?${filter}&calendarMonth=2026-03`);
    const entry = day(page, '2026-03-04').getByRole('link', { name: `R2 Visit ${id}` });
    await expect(entry).toHaveCSS('color', 'rgb(0, 0, 128)');
    await expect(day(page, '2026-03-04').locator('.calendar-view-link')).toHaveCount(0);
    await checkA11y();
    await entry.click();
    await expect(page).toHaveURL(new RegExp(`/${entity}\\?id=${created.ID}$`));
  });
}

test('the calendar date is set in the category form, which says when it cannot be read', async ({ page, apiClient }) => {
  const id = suffix();
  const category = await apiClient.createCategory(`Form ${id}`);
  await apiClient.createGroup({ name: `Member ${id}`, categoryId: category.ID, meta: JSON.stringify({ due: '2026-03-04' }) });
  await page.goto(`/category/edit?id=${category.ID}`);
  const field = page.getByLabel('Calendar date', { exact: true });
  const ignored = page.getByText('The calendar cannot read this date');
  await field.fill('due');
  await expect(ignored).toBeVisible();
  await field.fill('meta.due');
  await expect(ignored).toBeHidden();
  await page.getByRole('button', { name: 'Save', exact: true }).first().click();
  await page.waitForURL(/\/category\?id=/);
  await page.goto(`/groups/calendar?categories=${category.ID}&calendarMonth=2026-03`);
  await expect(day(page, '2026-03-04')).toContainText(`Member ${id}`);
});

test('a saved search brings the calendar back', async ({ page, apiClient }) => {
  const id = suffix();
  await apiClient.createNote({ name: `Saved ${id}`, meta: JSON.stringify({ due: '2026-03-04' }) });
  await page.goto(`/notes/calendar?name=Saved+${id}&calendarMonth=2026-03&calendarDate=meta.due`);
  const region = page.getByRole('region', { name: 'Saved searches', exact: true });
  await region.getByRole('button', { name: 'Saved searches', exact: true }).click();
  await region.getByRole('button', { name: 'Save current search', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Save current search', exact: true });
  await dialog.getByLabel('Name', { exact: true }).fill(`March ${id}`);
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(dialog).toBeHidden();
  await page.goto('/notes');
  await region.getByRole('button', { name: 'Saved searches', exact: true }).click();
  await region.getByRole('link', { name: `March ${id}`, exact: true }).click();
  await expect(page).toHaveURL(/\/notes\/calendar\?/);
  await expect(day(page, '2026-03-04')).toContainText(`Saved ${id}`);
});

test('a narrow screen lists only the days that have items, and every control is large enough', async ({ page, apiClient, checkA11y }) => {
  const id = suffix();
  const long = `Quarterly_planning_${'x'.repeat(60)}_${id}`;
  for (let i = 0; i < 5; i++) await apiClient.createNote({ name: `${long} ${i}`, meta: JSON.stringify({ due: '2026-03-04' }) });
  const address = `/notes/calendar?name=${id}&calendarMonth=2026-03&calendarDate=meta.due`;
  const tooSmall = () => page.locator('#calendar').evaluate((root) =>
    [...root.querySelectorAll('a, button, input, select')]
      .filter((el) => (el as HTMLElement).offsetParent !== null)
      .map((el) => ({ text: el.textContent!.trim().slice(0, 30), box: el.getBoundingClientRect() }))
      .filter(({ box }) => box.width < 24 || box.height < 24)
      .map(({ text, box }) => `${text} ${Math.round(box.width)}x${Math.round(box.height)}`));
  await page.goto(address);
  await expect(day(page, '2026-03-05')).toBeVisible();
  expect(await tooSmall()).toEqual([]);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(address);
  await expect(day(page, '2026-03-04')).toContainText('Wednesday, 4 March');
  await expect(day(page, '2026-03-05')).toBeHidden();
  expect(await tooSmall()).toEqual([]);
  // html and body clip what is too wide, so only body.scrollWidth tells.
  const width = () => page.evaluate(() => document.body.scrollWidth);
  expect(await width()).toBeLessThanOrEqual(390);
  await checkA11y();

  // Resources have the most views to switch between.
  for (const entity of ['resources', 'notes', 'groups']) {
    for (const path of [`/${entity}`, `/${entity}/timeline`, `/${entity}/calendar`]) {
      await page.goto(path);
      await expect(page.getByRole('link', { name: 'Calendar', exact: true })).toBeInViewport({ ratio: 1 });
      expect(await width(), path).toBeLessThanOrEqual(390);
    }
  }
});
