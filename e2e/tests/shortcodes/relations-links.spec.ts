/**
 * E2E tests for [relations] on resources and notes, and for a group's links:
 * a resource lists its groups and notes by default, a note its groups and
 * resources, a group its related entities with kind="links", and
 * [using id-item] inside a [relations] body reads the far entity in full.
 */
import path from 'path';
import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../../fixtures/base.fixture';

test.describe('[relations] links on any entity', () => {
  const stamp = Date.now();
  const ids = { resources: [] as number[], notes: [] as number[], groups: [] as number[], categories: [] as number[], resourceCategories: [] as number[], noteTypes: [] as number[] };
  let trip: { ID: number; Name: string };
  let sibling: { ID: number; Name: string };
  let photo: { ID: number; Name: string };
  let packing: { ID: number; Name: string };
  let lonely: { ID: number; Name: string };

  test.beforeAll(async ({ apiClient, request }) => {
    const category = await apiClient.createCategory(`RelLinks Project ${stamp}`, 'projects', {
      CustomSidebar: '<div data-testid="group-links">[relations kind="links"]</div>',
    });
    ids.categories.push(category.ID);
    const resourceCategory = await apiClient.createResourceCategory(`RelLinks Photo ${stamp}`, 'photos', {
      CustomSidebar:
        '<div data-testid="resource-links">[relations]</div>' +
        '<div data-testid="resource-groups">[relations kind="groups"]' +
        '[using type-item="EntityType" id-item="EntityID"]<span class="far">[property path="Name"]: [meta path="status" inline="true"] ' +
        '[relations kind="notes"][else]no notes[/relations]</span>[/using]' +
        '[else]<p>No groups.</p>[/relations]</div>',
    });
    ids.resourceCategories.push(resourceCategory.ID);
    const noteType = await apiClient.createNoteType(`RelLinks Checklist ${stamp}`, 'checklists', {
      CustomSidebar:
        '<div data-testid="note-resources">[relations kind="resources"]<span class="row">[item path="EntityName"] ([item path="EntityType"])</span>[else]<p>No resources.</p>[/relations]</div>',
    });
    ids.noteTypes.push(noteType.ID);

    const tripGroup = await apiClient.createGroup({ name: `RelLinks Trip ${stamp}`, categoryId: category.ID, meta: JSON.stringify({ status: 'booked' }) });
    trip = { ID: tripGroup.ID, Name: tripGroup.Name };
    const siblingGroup = await apiClient.createGroup({ name: `RelLinks Sibling ${stamp}`, categoryId: category.ID, groups: [trip.ID] });
    sibling = { ID: siblingGroup.ID, Name: siblingGroup.Name };
    ids.groups.push(trip.ID, sibling.ID);

    const resource = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-21.png'),
      name: `RelLinks Photo ${stamp}`,
      resourceCategoryId: resourceCategory.ID,
    });
    photo = { ID: resource.ID, Name: resource.Name };
    const lonelyResource = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-22.png'),
      name: `RelLinks Lonely ${stamp}`,
      resourceCategoryId: resourceCategory.ID,
    });
    lonely = { ID: lonelyResource.ID, Name: lonelyResource.Name };
    ids.resources.push(photo.ID, lonely.ID);
    const addGroups = await request.post('/v1/resources/addGroups', { form: { ID: String(photo.ID), EditedId: String(trip.ID) } });
    expect(addGroups.ok()).toBeTruthy();

    const note = await apiClient.createNote({ name: `RelLinks Packing ${stamp}`, noteTypeId: noteType.ID, resources: [photo.ID], groups: [trip.ID] });
    packing = { ID: note.ID, Name: note.Name };
    ids.notes.push(packing.ID);
  });

  test.afterAll(async ({ apiClient }) => {
    for (const id of ids.notes) await apiClient.deleteNote(id).catch(() => {});
    for (const id of ids.resources) await apiClient.deleteResource(id).catch(() => {});
    for (const id of ids.groups) await apiClient.deleteGroup(id).catch(() => {});
    for (const id of ids.noteTypes) await apiClient.deleteNoteType(id).catch(() => {});
    for (const id of ids.resourceCategories) await apiClient.deleteResourceCategory(id).catch(() => {});
    for (const id of ids.categories) await apiClient.deleteCategory(id).catch(() => {});
  });

  test('a resource lists its groups and notes, and a link opens the note', async ({ page }) => {
    await page.goto(`/resource?id=${photo.ID}`);
    const links = page.getByTestId('resource-links');
    await expect(links.locator('.relations-shortcode__label')).toHaveText(['Groups', 'Notes']);
    const groups = links.locator('.relations-shortcode__type').nth(0).getByRole('list');
    await expect(groups.getByRole('link', { name: trip.Name })).toHaveAttribute('href', `/group?id=${trip.ID}`);
    await expect(groups.getByRole('listitem')).toContainText([`(RelLinks Project ${stamp})`]);
    const notes = links.locator('.relations-shortcode__type').nth(1).getByRole('list');
    await expect(notes.getByRole('listitem')).toHaveCount(1);
    await expect(notes.getByRole('listitem')).toContainText(`(RelLinks Checklist ${stamp})`);

    const axe = await new AxeBuilder({ page }).include('[data-testid="resource-links"]').analyze();
    expect(axe.violations).toEqual([]);

    await notes.getByRole('link', { name: packing.Name }).click();
    await expect(page).toHaveURL(new RegExp(`/note\\?id=${packing.ID}$`));
  });

  test('[using id-item] reads the far group, and a nested [relations] lists its links', async ({ page }) => {
    await page.goto(`/resource?id=${photo.ID}`);
    const far = page.getByTestId('resource-groups').locator('.relations-shortcode__entry .far');
    await expect(far).toHaveCount(1);
    await expect(far).toContainText(`${trip.Name}: booked`);
    await expect(far.getByRole('link', { name: packing.Name })).toHaveAttribute('href', `/note?id=${packing.ID}`);

    await page.goto(`/resource?id=${lonely.ID}`);
    await expect(page.getByTestId('resource-links').locator('.relations-shortcode')).toHaveCount(0);
    await expect(page.getByTestId('resource-groups')).toHaveText('No groups.');
  });

  test('a note lists its resources in a block body', async ({ page }) => {
    await page.goto(`/note?id=${packing.ID}`);
    const rows = page.getByTestId('note-resources').locator('.relations-shortcode__entry .row');
    await expect(rows).toHaveText([`${photo.Name} (resource)`]);
    await expect(page.getByTestId('note-resources').locator('.relations-shortcode__label')).toHaveText('Resources');
  });

  test('a group lists its related groups, resources and notes with kind="links"', async ({ page }) => {
    await page.goto(`/group?id=${sibling.ID}`);
    const siblingLinks = page.getByTestId('group-links');
    await expect(siblingLinks.locator('.relations-shortcode__label')).toHaveText(['Groups']);
    await expect(siblingLinks.getByRole('link', { name: trip.Name })).toHaveAttribute('href', `/group?id=${trip.ID}`);

    await page.goto(`/group?id=${trip.ID}`);
    const tripLinks = page.getByTestId('group-links');
    // Sibling names Trip as related, not the other way round: out lists nothing.
    await expect(tripLinks.locator('.relations-shortcode__label')).toHaveText(['Resources', 'Notes']);
    await expect(tripLinks.getByRole('link', { name: photo.Name })).toHaveAttribute('href', `/resource?id=${photo.ID}`);
    await expect(tripLinks.getByRole('link', { name: packing.Name })).toHaveAttribute('href', `/note?id=${packing.ID}`);
  });
});
