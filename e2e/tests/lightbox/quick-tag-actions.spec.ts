import path from 'path';
import type { Locator, Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import { expectComponentNoViolations } from '../../helpers/accessibility/axe-helper';
import { seedQuickTags } from '../../helpers/quick-tags';

test.describe('Quick tag actions', () => {
  const run = Date.now();
  const tags: { ID: number, Name: string }[] = [];
  let categoryId: number, ownerId: number, first: number, second: number;
  const panelSelector = '[data-quick-tag-panel]';
  const detailsFor = (id: number) => (url: URL) =>
    url.pathname === '/resource.json' && url.searchParams.get('id') === String(id);

  test.beforeAll(async ({ apiClient }) => {
    categoryId = (await apiClient.createCategory(`Quick actions ${run}`)).ID;
    ownerId = (await apiClient.createGroup({ name: `Quick actions ${run}`, categoryId })).ID;
    for (let i = 0; i < 12; i++) tags.push(await apiClient.createTag(`Landscape ${i} — ${run}`));
    const create = async (n: number) => (await apiClient.createResource({
      filePath: path.join(__dirname, `../../test-assets/sample-image-${n}.png`),
      name: `Photo ${n} ${run}`, ownerId,
    })).ID;
    // The gallery is newest first.
    second = await create(2);
    first = await create(3);
  });

  test.beforeEach(async ({ apiClient, page }) => {
    await apiClient.removeTagsFromResources([first], tags.map(t => t.ID));
    await apiClient.addTagsToResources([first], [tags[0].ID]);
    await apiClient.addTagsToResources([second], tags.map(t => t.ID));
    await page.goto(`/resources?OwnerId=${ownerId}`);
    const slots = [0, 1, 2, 3].map(() => Array(9).fill(null));
    const saved = tags.map(t => ({ id: t.ID, name: t.Name }));
    slots[0][6] = saved.slice(0, 5);
    slots[0][7] = [saved[5]];
    slots[0][0] = saved.slice(0, 10);
    slots[1][0] = [saved[0]];
    slots[1][6] = [saved[10]];
    slots[2].fill([saved[1]]);
    await seedQuickTags(page, {
      version: 3, quickSlots: slots, panelNames: [null, 'Travel'],
      recentTags: [{ ...saved[11], ts: Date.now() }],
    });
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of [first, second]) if (id) await apiClient.deleteResource(id);
    if (ownerId) await apiClient.deleteGroup(ownerId);
    if (categoryId) await apiClient.deleteCategory(categoryId);
    for (const t of tags) await apiClient.deleteTag(t.ID);
  });

  async function open(page: Page, pageSize = 2, resourceId = first) {
    await page.goto(`/resources?OwnerId=${ownerId}&pageSize=${pageSize}&sort=ID&order=desc`);
    await page.locator(`[data-lightbox-item][data-resource-id="${resourceId}"]`).first().click();
    await page.locator('[data-edit-tags-toggle]').click();
    const panel = page.locator(panelSelector);
    await expect(panel.locator('[data-tag-editor-input]')).toBeVisible();
    await expect(panel.locator('[data-quick-slot-cell]')).toHaveCount(9);
    await panel.evaluate(el => Promise.allSettled(el.getAnimations({ subtree: true }).map(a => a.finished)));
    return panel;
  }

  async function track(target: Locator) {
    // Record actual hit testing across paints. Repeated locator.click() would
    // scroll and re-aim at a moving target, hiding the regression.
    return target.evaluateHandle(el => {
      const panel = el.closest<HTMLElement>('[data-quick-tag-panel]')!;
      const box = el.getBoundingClientRect();
      const x = box.left + box.width / 2, y = box.top + box.height / 2;
      const top = panel.scrollTop, pageY = window.scrollY;
      let drift = 0, missed = false;
      function sample() {
        const rect = el.getBoundingClientRect();
        drift = Math.max(drift, Math.abs(panel.scrollTop - top), Math.abs(window.scrollY - pageY),
          Math.abs(rect.left - box.left), Math.abs(rect.top - box.top));
        missed ||= !el.contains(document.elementFromPoint(x, y));
        frame = requestAnimationFrame(sample);
      }
      let frame = requestAnimationFrame(sample);
      return { x, y, stop() { cancelAnimationFrame(frame); return { drift, missed }; } };
    });
  }

  async function expectStable(tracker: Awaited<ReturnType<typeof track>>) {
    const result = await tracker.evaluate(t => t.stop());
    expect(result.drift).toBeLessThanOrEqual(1);
    expect(result.missed).toBe(false);
  }

  test('late suggestions and repeated clicks leave the same slot under the mouse', async ({ page }) => {
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/resource/suggestedTags?*', async route => {
      await gate;
      await route.fulfill({ json: { suggestions: tags.slice(1, 9) } });
    });
    const panel = await open(page);
    const slot = panel.locator('[data-quick-slot="7"]');
    const tracker = await track(slot);
    const { x, y } = await tracker.evaluate(({ x, y }) => ({ x, y }));
    await page.mouse.move(x, y);
    release();
    await expect(panel.locator('[data-suggested-tag]')).toHaveCount(8);
    await expect(slot).toBeInViewport();
    await page.mouse.click(x, y);
    await expect(slot).toHaveAttribute('aria-label', 'Remove ' + tags[5].Name);
    await expect(slot).not.toHaveAttribute('aria-busy', 'true');
    await page.mouse.click(x, y);
    await expect(slot).toHaveAttribute('aria-label', 'Add ' + tags[5].Name);
    await expectStable(tracker);
  });

  test('one click adds only missing tags, stays put and Undo keeps the original', async ({ page, apiClient }) => {
    const panel = await open(page);
    const add = panel.locator('[data-quick-add-all="6"]');
    const writes: string[] = [];
    page.on('request', req => {
      if (req.url().endsWith('/resources/addTags')) writes.push(req.postData()!);
    });
    const ids = async () => (await apiClient.getResource(first)).Tags?.map(t => t.ID).sort((a, b) => a - b);
    await expect(add).toHaveText('Add all');
    const tracker = await track(add);
    await add.click();
    await expect(panel.locator('[data-collection-drawer]')).toHaveCount(0);
    await expect(add).toBeFocused();
    await expect(add).toBeDisabled();
    await expect(add).toHaveText('✓ Added');
    await expect.poll(ids).toEqual(tags.slice(0, 5).map(t => t.ID));
    await page.keyboard.press('Enter');
    await panel.getByRole('button', { name: 'Undo last tag change' }).click();
    await expect.poll(ids).toEqual([tags[0].ID]);
    expect(writes).toHaveLength(1);
    expect([...writes[0].matchAll(/name="EditedId"\r\n\r\n(\d+)/g)].map(m => Number(m[1]))).toEqual(tags.slice(1, 5).map(t => t.ID));
    await expect(add).toBeEnabled();
    await expectStable(tracker);
  });

  test('Undo preserves external tags even when another edit invalidates the cached refresh', async ({ page, apiClient }) => {
    const panel = await open(page);
    await panel.getByRole('button', { name: 'Next image' }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);
    await apiClient.addTagsToResources([first], [tags[1].ID]);
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route(detailsFor(first), async route => {
      await gate;
      await route.continue();
    });
    await panel.getByRole('button', { name: 'Previous image', exact: true }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
    await expect(panel).toHaveAttribute('aria-busy', 'true');
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.click();
    // A selector write makes the refresh ineligible to replace live details.
    // The slot still needs an accepted read before computing its undo batch.
    await page.evaluate(tag => (window as any).Alpine.store('lightbox').saveTagAddition(tag), tags[10]);
    release();
    await expect(add).toHaveText('✓ Added');
    await panel.getByRole('button', { name: 'Undo last tag change' }).click();
    await expect.poll(async () => (await apiClient.getResource(first)).Tags?.map(t => t.ID).sort((a, b) => a - b))
      .toEqual([tags[0].ID, tags[1].ID, tags[10].ID]);
  });

  test('Undo skips a tag whose pending removal failed while Add all was pressed', async ({ page, apiClient }) => {
    const panel = await open(page);
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/resources/removeTags', async route => {
      await gate;
      await route.fulfill({ status: 400 });
    }, { times: 1 });
    await panel.getByRole('button', { name: 'Remove tag ' + tags[0].Name }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(0);
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.click();
    release();
    await expect(add).toHaveText('✓ Added');
    await panel.getByRole('button', { name: 'Undo last tag change' }).click();
    await expect.poll(async () => (await apiClient.getResource(first)).Tags?.map(t => t.ID)).toEqual([tags[0].ID]);
  });

  test('Flow waits for a pending tag and includes it in Add all if its first save fails', async ({ page, apiClient }) => {
    await page.route('**/v1/resource/suggestedTags?*', route => route.fulfill({ json: { suggestions: [tags[1]] } }));
    const panel = await open(page);
    await panel.getByRole('button', { name: /Auto-advance/ }).click();
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/resources/addTags', async route => {
      await gate;
      await route.fulfill({ status: 400 });
    }, { times: 1 });
    await panel.locator('[data-suggested-tag]').click();
    await expect(panel.locator('.tag-pop')).toHaveCount(2);
    await panel.locator('[data-quick-add-all="6"]').click();
    release();
    await expect(panel).toContainText('2 / 2');
    const saved = (await apiClient.getResource(first)).Tags?.map(t => t.ID).sort((a, b) => a - b);
    expect(saved).toEqual(tags.slice(0, 5).map(t => t.ID));
  });

  test('retry after a failed write waits for the rollback refresh before calculating Undo', async ({ page, apiClient }) => {
    const panel = await open(page);
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route(detailsFor(first), async route => {
      await gate;
      await route.continue();
    });
    await page.route('**/v1/resources/addTags', route => route.fulfill({ status: 400 }), { times: 1 });
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.click();
    await expect(panel.locator('[data-write-error="tags"]')).toBeVisible();
    await expect(panel).toHaveAttribute('aria-busy', 'true');
    await apiClient.addTagsToResources([first], [tags[1].ID]);
    await add.click();
    release();
    await expect(add).toHaveText('✓ Added');
    await panel.getByRole('button', { name: 'Undo last tag change' }).click();
    await expect.poll(async () => (await apiClient.getResource(first)).Tags?.map(t => t.ID).sort((a, b) => a - b))
      .toEqual([tags[0].ID, tags[1].ID]);
  });

  test('a failed refresh leaves the cached image visible and Add all retries safely', async ({ page, apiClient }) => {
    const panel = await open(page);
    await panel.getByRole('button', { name: 'Next image' }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);
    await apiClient.addTagsToResources([first], tags.slice(1, 5).map(t => t.ID));
    await page.route(detailsFor(first), route => route.fulfill({ status: 500 }), { times: 1 });
    await panel.getByRole('button', { name: 'Previous image', exact: true }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
    await expect(panel).toHaveAttribute('aria-busy', 'false');
    await expect(panel.getByRole('button', { name: 'Refresh failed. Retry' })).toBeVisible();
    const writes: string[] = [];
    page.on('request', req => {
      if (req.url().endsWith('/resources/addTags')) writes.push(req.url());
    });
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.click();
    await expect(add).toHaveText('✓ Added');
    await expect(panel.locator('.tag-pop')).toHaveCount(5);
    expect(writes).toHaveLength(0);
  });

  test('a failed keyboard add rolls back in place, and Flow advances only on retry', async ({ page }) => {
    const panel = await open(page);
    await panel.getByRole('button', { name: /Auto-advance/ }).click();
    const overview = panel.locator('[data-tag-overview]');
    await expect(overview.locator('[data-suggested-tag]').first()).toBeVisible();
    await overview.evaluate(el => { el.scrollTop = el.scrollHeight; });
    expect(await overview.evaluate(el => el.scrollTop)).toBeGreaterThan(0);
    await page.route('**/v1/resources/addTags', route => route.fulfill({ status: 400 }), { times: 1 });
    const add = panel.locator('[data-quick-add-all="6"]');
    const tracker = await track(add);
    await add.press('Enter');
    await expect(panel.locator('[data-write-error="tags"]')).toBeInViewport();
    await expect(add).toHaveText('Add all');
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
    await expect(panel.getByRole('button', { name: 'Previous image', exact: true })).toBeDisabled();
    await expectStable(tracker);
    await add.click();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);
    await expect(panel.getByRole('button', { name: 'Next image' })).toBeDisabled();
  });

  test('the same digit on two tabs can save independently', async ({ page, apiClient }) => {
    const panel = await open(page);
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/resources/addTags', async route => {
      await gate;
      await route.continue();
    }, { times: 1 });
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.click();
    await expect(add).toHaveText('Saving…');
    await panel.locator('[data-quick-tab="1"]').click();
    const single = panel.locator('[data-quick-slot="6"]');
    await expect(single).toHaveAccessibleName('Add ' + tags[10].Name);
    await single.click();
    await expect(single).toHaveText(/Added/);
    await panel.locator('[data-quick-tab="0"]').click();
    await expect(add).toHaveText('Saving…');
    release();
    await expect(add).toHaveText('✓ Added');
    const saved = (await apiClient.getResource(first)).Tags?.map(t => t.ID).sort((a, b) => a - b);
    expect(saved).toEqual([...tags.slice(0, 5), tags[10]].map(t => t.ID));
  });

  test('late Flow completion respects a manual trip away and back', async ({ page }) => {
    const panel = await open(page);
    await panel.getByRole('button', { name: /Auto-advance/ }).click();
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/resources/addTags', async route => {
      await gate;
      await route.continue();
    });
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.click();
    await expect(add).toHaveText('Saving…');
    await expect(panel.locator('.tag-pop')).toHaveCount(5);
    await panel.getByRole('button', { name: 'Next image' }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);
    await panel.getByRole('button', { name: 'Previous image', exact: true }).click();
    await expect(panel).toContainText('1 / 2');
    release();
    await expect(panel.locator('.tag-pop')).toHaveCount(5);
    await expect(panel).toContainText('1 / 2');
  });

  test('an Add click while the next image loads never removes an existing tag', async ({ page }) => {
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    // Hold prefetch too, so no cached copy can settle the decision.
    await page.route(detailsFor(second), async route => {
      await gate;
      await route.continue();
    });
    const panel = await open(page);
    const slot = panel.locator('[data-quick-slot="7"]');
    const writes: string[] = [];
    page.on('request', req => {
      if (req.url().endsWith('/resources/removeTags')) writes.push(req.url());
    });
    await panel.getByRole('button', { name: 'Next image' }).click();
    await expect(panel).toContainText('Loading tags');
    await expect(slot).toHaveAccessibleName('Add ' + tags[5].Name);
    await slot.click();
    await expect(slot).toHaveAttribute('aria-busy', 'true');
    release();
    await expect(slot).not.toHaveAttribute('aria-busy', 'true');
    expect(writes).toHaveLength(0);
    await expect(slot).toHaveAccessibleName('Remove ' + tags[5].Name);
  });

  for (const control of ['slot', 'drawer tag', 'drawer collection']) {
    for (const press of ['mouse', 'Space']) {
      test(`a refresh between pressing and releasing Add on a ${control} with ${press} cannot remove tags`, async ({ page }) => {
        let release!: () => void;
        const gate = new Promise<void>(resolve => { release = resolve; });
        await page.route(detailsFor(second), async route => {
          await gate;
          await route.continue();
        });
        const panel = await open(page);
        await panel.getByRole('button', { name: 'Next image' }).click();
        await expect(panel).toContainText('Loading tags');
        if (control !== 'slot') await panel.locator('[data-quick-slot="6"]').click();
        const drawer = panel.locator('[data-collection-drawer]');
        const button = control === 'slot' ? panel.locator('[data-quick-slot="7"]')
          : control === 'drawer tag' ? drawer.locator('li button').first()
          : drawer.getByRole('button', { name: /all 5$/ });
        await expect(button).toHaveAccessibleName(/^Add /);
        const removals: string[] = [];
        page.on('request', req => {
          if (req.url().endsWith('/resources/removeTags')) removals.push(req.url());
        });
        if (press === 'mouse') {
          await button.hover();
          await page.mouse.down();
        } else {
          await button.focus();
          await page.keyboard.down('Space');
        }
        release();
        await expect(button).toHaveAccessibleName(/^Remove /);
        if (press === 'mouse') await page.mouse.up();
        else await page.keyboard.up('Space');
        await expect(panel).toHaveAttribute('aria-busy', 'false');
        expect(removals).toHaveLength(0);
        await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);

        // A fresh press on the now-visible Remove still works.
        const removed = page.waitForResponse('**/v1/resources/removeTags');
        if (press === 'mouse') await button.click();
        else await button.press('Space');
        expect((await removed).ok()).toBe(true);
        await expect(panel.locator('.tag-pop')).toHaveCount(tags.length - (control === 'drawer collection' ? 5 : 1));
      });
    }
  }

  test('holding Add all across a Flow step never tags the next image', async ({ apiClient, page }) => {
    await apiClient.removeTagsFromResources([second], [tags[1].ID]);
    const panel = await open(page);
    await panel.getByRole('button', { name: /Auto-advance/ }).click();
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/v1/resources/addTags', async route => {
      await gate;
      await route.continue();
    }, { times: 1 });
    const single = panel.locator('[data-quick-slot="7"]');
    await single.click();
    await expect(single).toHaveAttribute('aria-busy', 'true');
    const add = panel.locator('[data-quick-add-all="6"]');
    await add.hover();
    await page.mouse.down();
    release();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length - 1);
    await expect(add).toHaveText('Add all');
    await page.mouse.up();
    await expect(add).toHaveText('Add all');
    expect((await apiClient.getResource(second)).Tags?.map(t => t.ID)).not.toContain(tags[1].ID);
  });

  test('panel navigation crosses a page boundary without moving the slots', async ({ page }) => {
    const panel = await open(page, 1);
    const next = panel.getByRole('button', { name: 'Next image' });
    const prev = panel.getByRole('button', { name: 'Previous image', exact: true });
    await expect(prev).toBeDisabled();
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/resources.json?*', async route => {
      await gate;
      await route.continue();
    });
    const tracker = await track(panel.locator('[data-quick-slot="7"]'));
    await next.click();
    await expect(next).toBeDisabled();
    await expect(prev).toBeDisabled();
    await expect(next).toBeFocused();
    release();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);
    await expect(next).toBeDisabled();
    await expect(next).toBeFocused();
    await prev.click();
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
    await expect(prev).toBeFocused();
    await expectStable(tracker);
  });

  test('Flow preserves a page failure announcement and the option to try again', async ({ page }) => {
    const panel = await open(page, 1);
    await panel.getByRole('button', { name: /Auto-advance/ }).click();
    await page.route('**/resources.json?*', route => route.fulfill({ status: 500 }), { times: 1 });
    await panel.locator('[data-quick-add-all="6"]').click();
    await expect.poll(() => page.evaluate(() =>
      (window as any).Alpine.store('lightbox').liveRegion?.textContent)).toBe('Failed to load more items');
    await panel.getByRole('button', { name: 'Next image' }).click();
    await expect(panel.locator('.tag-pop')).toHaveCount(tags.length);
  });

  test('closing Edit Tags cancels a Flow step still waiting for the next page', async ({ page }) => {
    const panel = await open(page, 1);
    await panel.getByRole('button', { name: /Auto-advance/ }).click();
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/resources.json?*', async route => {
      await gate;
      await route.continue();
    });
    await panel.locator('[data-quick-add-all="6"]').click();
    await expect(panel.getByRole('button', { name: 'Next image' })).toBeDisabled();
    await panel.getByRole('button', { name: 'Close edit tags panel' }).click();
    release();
    await page.locator('[data-edit-tags-toggle]').click();
    await expect(panel).toContainText('1 / 2');
    await expect(panel.locator('.tag-pop')).toHaveCount(5);
  });

  test('Repeat cannot start a write after Edit Tags has closed', async ({ page }) => {
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route(detailsFor(first), async route => {
      await gate;
      await route.continue();
    });
    const panel = await open(page, 2, second);
    await page.getByRole('button', { name: 'Resource info', exact: true }).click();
    await panel.getByRole('button', { name: 'Previous image', exact: true }).click();
    await expect(panel).toContainText('Loading tags');
    const writes: string[] = [];
    page.on('request', req => {
      if (req.url().endsWith('/resources/addTags')) writes.push(req.url());
    });
    await panel.getByRole('button', { name: /Repeat previous/ }).click();
    await panel.getByRole('button', { name: 'Close edit tags panel' }).click();
    release();
    await expect(panel).toBeHidden();
    await page.locator('[data-edit-tags-toggle]').click();
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
    expect(writes).toHaveLength(0);
  });

  test('RECENT keeps new tags available when settings failed to load', async ({ page }) => {
    await page.route('**/v1/account/settings', route => route.fulfill({ status: 503 }));
    await page.route('**/v1/resource/suggestedTags?*', route => route.fulfill({ json: { suggestions: [tags[1]] } }));
    const panel = await open(page);
    await panel.locator('[data-suggested-tag]').click();
    await panel.locator('[data-quick-tab="4"]').click();
    await expect(panel.locator('[data-save-recent]').first()).toBeDisabled();
    await expect(panel).toContainText('Reload to save');
    await expect(panel.locator('[data-quick-slot]').first()).toContainText(tags[1].Name);
  });

  test('RECENT saves into a named panel without swapping, tagging or losing focus', async ({ page, apiClient }) => {
    const panel = await open(page);
    const recent = panel.locator('[data-quick-tab="4"]');
    const save = panel.locator('[data-save-recent="0"]');
    await panel.locator('[data-quick-tab="2"]').click();
    await recent.click();
    await expect(save).toBeDisabled();
    await expect(panel).toContainText('is full');
    const travel = panel.locator('[data-quick-tab="1"]');
    await travel.click();
    await recent.click();
    await expect(save).toHaveText('Save → X2');
    await expect(save).toHaveAccessibleName(`Save ${tags[11].Name} to Travel slot 2`);
    await expectComponentNoViolations(page, panelSelector);
    // Saving switches tabs under the pointer. The second click would hit
    // Travel slot 1 and remove its tag from this image.
    const box = (await save.boundingBox())!;
    await page.mouse.dblclick(box.x + box.width / 2, box.y + box.height / 2, { delay: 80 });
    const saved = panel.locator('[data-quick-slot="1"]');
    await expect(saved).toBeFocused();
    await expect(saved).toContainText(tags[11].Name);
    await expect.poll(async () => (await (await page.request.get('/v1/account/settings')).json())
      .quickTags.quickSlots[1][1]).toEqual([{ id: tags[11].ID, name: tags[11].Name }]);
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
    await open(page);
    await travel.click();
    await expect(saved).toContainText(tags[11].Name);
    await expect(panel.locator('[data-quick-slot="0"]')).toContainText(tags[0].Name);
    await recent.click();
    await expect(save).toHaveCount(0);
    expect((await apiClient.getResource(first)).Tags?.map(t => t.ID)).toEqual([tags[0].ID]);
  });

  for (const field of ['slot', 'image']) {
    test(`clicking back into the ${field} tag search keeps suggestions open through mouse release`, async ({ page }) => {
      const panel = await open(page);
      if (field === 'slot') await panel.locator('[data-quick-slot-add="6"]').click();
      const editor = panel.locator(field === 'slot' ? '[data-slot-editor]' : '[data-tag-overview]');
      const input = editor.getByRole('combobox');
      const list = editor.locator('[role="listbox"]');
      await input.focus();
      await expect(list).toBeVisible();
      await input.blur();
      await expect(list).toBeHidden();

      // Focus can show the previous results before mouseup. A final visibility
      // check alone would miss a dismissal followed by the search reopening it.
      const transitions = await list.evaluateHandle(el => {
        const states: string[] = [];
        el.addEventListener('beforetoggle', event => states.push((event as ToggleEvent).newState));
        return states;
      });
      await input.hover();
      await page.mouse.down();
      await expect(list).toBeVisible();
      await page.mouse.up();
      await expect(list.locator('[aria-selected="true"]')).toBeVisible();
      if (field === 'slot') {
        const option = list.getByRole('option').first();
        const name = await option.innerText();
        await option.click();
        await expect(editor.getByRole('list', { name: 'Tags in this slot' })).toContainText(name);
        await expect(list.getByRole('option', { name, exact: true })).toHaveCount(0);
        await expect(list).toBeVisible();
      }
      expect(await transitions.jsonValue()).toEqual(['open']);
      await expect(input).toBeFocused();
      await input.press('Escape');
      await expect(list).toBeHidden();
    });

    test(`scrolling the ${field} search out of view clears the suggestions from the header`, async ({ page }) => {
      await page.setViewportSize({ width: 1280, height: 520 });
      const panel = await open(page);
      if (field === 'slot') await panel.locator('[data-quick-slot-add="6"]').click();
      const editor = panel.locator(field === 'slot' ? '[data-slot-editor]' : '[data-tag-overview]');
      const input = editor.getByRole('combobox');
      const list = editor.locator('[role="listbox"]');
      await input.focus();
      await expect(list).toBeVisible();
      await list.hover();
      await page.mouse.wheel(0, 40);
      await expect.poll(() => list.evaluate(el => el.scrollTop)).toBeGreaterThan(0);
      await expect(input).toBeFocused();
      await input.hover();
      await page.mouse.wheel(0, 200);
      const undo = panel.getByRole('button', { name: 'Undo last tag change' });
      await expect.poll(async () => {
        const box = (await input.boundingBox())!;
        return box.y + box.height;
      }).toBeLessThan((await undo.boundingBox())!.y);
      await expect(list).toBeHidden();
      await expect(editor).toBeVisible();
      await undo.click({ trial: true });
    });
  }

  test('320px panel has separate click targets, keyboard access and no horizontal spill', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 740 });
    const panel = await open(page);
    const tile = panel.locator('[data-quick-slot-tile="6"]');
    const edit = tile.locator('[data-quick-slot-add]');
    const clear = tile.getByRole('button', { name: 'Clear slot 7' });
    for (const action of [edit, clear, tile.locator('[data-quick-add-all]')]) {
      const box = (await action.boundingBox())!;
      expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(28);
    }
    expect(await panel.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0);
    await expectComponentNoViolations(page, panelSelector);
    await edit.click();
    await expect(panel.locator('[data-slot-editor] input[role="combobox"]')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(edit).toBeFocused();
    await clear.click();
    await expect(panel.locator('[data-quick-slot-empty="6"]')).toBeVisible();
    await expect(panel.locator('[data-collection-drawer]')).toHaveCount(0);
    await expect(panel.locator('.tag-pop')).toHaveCount(1);
  });

  test('drawer choices stay put and a wheel scroll after opening wins', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 520 });
    const panel = await open(page);
    const pageY = await page.evaluate(() => window.scrollY);
    await page.keyboard.press('1');
    const drawer = panel.locator('[data-collection-drawer]');
    await expect(drawer).toBeVisible();
    const choice = drawer.locator('li button').nth(1);
    await expect(choice).toBeInViewport({ ratio: 1 });
    const tracker = await track(choice);
    await choice.click();
    await expect(choice).toHaveAccessibleName('Remove ' + tags[1].Name);
    await expect(panel.locator('.tag-pop')).toHaveCount(2);
    await expectStable(tracker);
    await page.keyboard.press('Escape');
    await expect(drawer).toHaveCount(0);
    const before = await panel.evaluate(el => el.scrollTop);
    await page.mouse.move(150, 360);
    await page.keyboard.press('1');
    // Sample consecutive paints as soon as the drawer is inserted. Polling
    // for the final position could let an animation finish between polls.
    const positions = await drawer.evaluate(async el => {
      const panel = el.closest('[data-quick-tag-panel]')!;
      const positions = [];
      for (let i = 0; i < 3; i++) {
        await new Promise<number>(requestAnimationFrame);
        positions.push(panel.scrollTop);
      }
      return positions;
    });
    const revealed = positions[0];
    expect(revealed).toBeGreaterThan(before);
    expect(positions).toEqual([revealed, revealed, revealed]);
    await page.mouse.wheel(0, -85);
    await expect.poll(() => panel.evaluate(el => el.scrollTop)).toBeLessThan(revealed);
    // Sample past the old 180ms reveal, which kept overwriting the user's wheel.
    await page.waitForTimeout(220);
    expect(await panel.evaluate(el => el.scrollTop)).toBeLessThan(revealed);
    expect(await page.evaluate(() => window.scrollY)).toBe(pageY);
  });
});
