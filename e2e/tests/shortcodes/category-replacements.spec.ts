import path from 'path';
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';

async function openPreview(page: Page, link: Locator) {
  await expect(link).toHaveAccessibleName(/Preview of Northern Lights/);
  await expect(link.locator('img')).toHaveCount(0);
  await link.focus();
  await page.keyboard.press('Enter');
  const viewer = page.getByRole('dialog', { name: 'Northern Lights' });
  await expect(viewer).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(viewer).toBeHidden();
}

test('replaced resource card and detail page keep keyboard navigation and edit the stored name', async ({ apiClient, page }) => {
  const response = await page.request.post('/v1/resourceCategory', { form: {
    Name: `Record covers ${Date.now()}`,
    CustomCardTitle: '<b>[property path="Name"]</b> · [meta path="year" inline="true"]',
    CustomCardDescription: '<span x-text="entity.Meta.artist"></span>',
    CustomCardPreview: '<span class="cover">Side A</span>',
    CustomDetailTitle: '<em>[meta path="artist" inline="true"]</em> — [property path="Name"]',
    CustomDetailDescription: '<p>Recorded in [meta path="year" inline="true"]</p>',
    CustomDetailPreview: '<div class="cover">Album artwork</div>',
    CustomPreview: '<small>First pressing</small>',
    CustomCSS: '.cover { display:block; padding:24px; background:#174c44; color:white; }',
  } });
  expect(response.ok()).toBeTruthy();
  const rc = await response.json();
  const resource = await apiClient.createResource({
    name: 'Northern Lights', filePath: path.join(__dirname, '../../test-assets/sample-image-21.png'),
    resourceCategoryId: rc.ID, meta: '{"artist":"Arden Vale","year":2026}',
  });

  await page.goto(`/resources?resourceCategories=${rc.ID}`);
  const card = page.locator('.resource-card').filter({ has: page.locator(`[data-resource-id="${resource.ID}"]`) });
  const title = card.locator('.card-title a');
  await expect(title).toHaveAccessibleName('Northern Lights · 2026');
  await expect(card.locator('.card-description')).toHaveText('Arden Vale');
  await expect(card.locator('.card-image .cover')).toHaveText('Side A');
  await expectComponentNoViolations(page, `.resource-card:has([data-resource-id="${resource.ID}"])`);
  const checkbox = card.getByRole('checkbox', { name: 'Select Northern Lights' });
  await checkbox.focus();
  await page.keyboard.press('Space');
  await expect(checkbox).toBeChecked();
  await page.keyboard.press('Space');
  await expect(checkbox).not.toBeChecked();
  await openPreview(page, card.locator('.card-image a'));
  await title.focus();
  await page.keyboard.press('Enter');
  await page.waitForURL(`**/resource?id=${resource.ID}`);
  const heading = page.locator('#page-title');
  await expect(heading).toHaveAccessibleName(/Arden Vale — Northern Lights/);
  await expect(page.getByText('First pressing')).toBeVisible();
  await expect(page.getByText('Recorded in 2026')).toBeVisible();
  await expect(page.getByTestId('resource-main-preview').locator('.cover')).toHaveText('Album artwork');
  await openPreview(page, page.getByTestId('resource-main-preview'));
  await page.setViewportSize({ width: 390, height: 844 });
  await expectComponentNoViolations(page, '#page-title');
  const edit = heading.getByRole('button', { name: 'Edit name' });
  const input = heading.getByRole('textbox');
  await edit.focus();
  await page.keyboard.press('Enter');
  await expect(input).toHaveValue('Northern Lights');
  await input.fill('Discard');
  await page.keyboard.press('Escape');
  await expect(edit).toBeFocused();
  await expect(heading).toHaveAccessibleName(/Arden Vale — Northern Lights/);
  await page.keyboard.press('Enter');
  const longName = 'Afterglow'.repeat(10);
  await input.fill(longName);
  await page.keyboard.press('Enter');
  await expect(heading).toHaveAccessibleName(new RegExp('Arden Vale — ' + longName));
  await expect(edit).toBeFocused();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

  // A rejected save keeps the attempted name in the input and the last
  // accepted title in the display slot when the reader cancels.
  await page.route(`**/v1/resource/editName?id=${resource.ID}`, route =>
    route.fulfill({ status: 422, json: { error: 'Choose another name' } }), { times: 1 });
  await page.keyboard.press('Enter');
  await input.fill('Rejected');
  await page.keyboard.press('Enter');
  await expect(input).toHaveAttribute('aria-invalid', 'true');
  await expect(input).toHaveValue('Rejected');
  await page.keyboard.press('Escape');
  await expect(heading).toHaveAccessibleName(new RegExp('Arden Vale — ' + longName));

  // If the write succeeds and the follow-up read fails, show the saved name.
  const detail = `**/resource?id=${resource.ID}`;
  await page.route(detail, route => route.fulfill({ status: 503 }), { times: 1 });
  const refresh = page.waitForResponse(detail);
  await page.keyboard.press('Enter');
  await expect(input).toHaveValue(longName);
  await input.fill('Reprise');
  await page.keyboard.press('Enter');
  expect((await refresh).status()).toBe(503);
  await expect(heading).toHaveAccessibleName(/Reprise/);
  await expect(heading).not.toContainText('Arden Vale');
  await page.reload();
  await expect(heading).toHaveAccessibleName(/Arden Vale — Reprise/);
});

test('cards in a mixed panel use their own settings and never nest a keyboard target', async ({ page, apiClient }) => {
  const category = await apiClient.createCategory(`Collections ${Date.now()}`);
  const parent = await apiClient.createGroup({ name: `Library ${Date.now()}`, categoryId: category.ID });
  const makeType = async (label: string, title: string, visible: boolean) => {
    const response = await page.request.post('/v1/note/noteType', { form: {
      Name: label + Date.now(), CustomCardTitle: title, CustomCardDescription: '<i>Listen now</i>',
      CustomDetailDescription: '<em>Program notes</em>', SectionConfig: JSON.stringify({ content: visible }),
    } });
    expect(response.ok()).toBeTruthy();
    return (await response.json()).ID;
  };
  const songs = await makeType('Songs', '<strong>Song · [property path="Name"]</strong>', true);
  const hidden = await makeType('Hidden', '[pills path="status" options="A,B"]', false);
  const first = await apiClient.createNote({ name: 'Verse', noteTypeId: songs, ownerId: parent.ID });
  const second = await apiClient.createNote({ name: 'Chorus', noteTypeId: hidden, ownerId: parent.ID });
  const third = await apiClient.createNote({ name: 'Coda', ownerId: parent.ID });
  await apiClient.createBlock(first.ID, 'text', 'd', { text: 'Original block' });
  await page.goto(`/group?id=${parent.ID}`);
  const link = (id: number) => page.locator(`.note-card .card-title a[href="/note?id=${id}"]`);
  await expect(link(first.ID)).toHaveAccessibleName('Song · Verse');
  await expect(link(second.ID)).toHaveAccessibleName('Chorus');
  await expect(link(third.ID)).toHaveAccessibleName('Coda');
  await expect(page.locator('.note-card').getByText('Listen now')).toHaveCount(1);
  await expect(link(second.ID).locator('meta-shortcode, a, button, [tabindex]')).toHaveCount(0);
  for (const url of ['/note', '/note/text']) {
    await page.goto(`${url}?id=${first.ID}`);
    await expect(page.getByText('Program notes')).toBeVisible();
    await expect(page.locator('[data-text-block-rendered]')).toHaveText('Original block');
    await expect(page.locator('[data-description-display]')).toHaveCount(0);
  }
  await page.goto(`/note?id=${second.ID}`);
  await expect(page.getByText('Program notes')).toHaveCount(0);
});
