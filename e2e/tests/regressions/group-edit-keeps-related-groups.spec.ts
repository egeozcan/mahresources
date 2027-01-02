/**
 * Saving the edit form of a group unchanged keeps every related group.
 *
 * Bug (#278): the form was filled with only the first 50 of them, and saving
 * takes what the form holds as the whole list, so the others were unlinked.
 */
import { test, expect } from '../../fixtures/base.fixture';

const RELATED = 60;

test('a group with more than 50 related groups keeps them all when its form is saved', async ({ page, apiClient }) => {
  const category = await apiClient.createCategory(`Many related ${Date.now()}`, '');
  const related: number[] = [];
  for (let i = 0; i < RELATED; i++) {
    related.push((await apiClient.createGroup({ name: `Related ${i}`, categoryId: category.ID })).ID);
  }
  const hub = await apiClient.createGroup({ name: 'Hub', categoryId: category.ID, groups: related });

  const linked = async () => {
    const ids: number[] = [];
    for (const n of [1, 2]) {
      const response = await page.request.get(`/v1/groups?Groups=${hub.ID}&page=${n}`, { headers: { Accept: 'application/json' } });
      ids.push(...(await response.json()).map((g: { ID: number }) => g.ID));
    }
    return ids.sort((a, b) => a - b);
  };
  expect(await linked()).toEqual(related);

  await page.goto(`/group/edit?id=${hub.ID}`);
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await page.waitForURL(/\/group\?id=/);

  expect(await linked()).toEqual(related);
});
