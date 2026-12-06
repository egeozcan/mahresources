import { test, expect } from '../fixtures/base.fixture';
import path from 'path';
import fs from 'fs';
import { uniquifyBuffer } from '../helpers/unique-upload';

test.describe('Fork a resource version', () => {
  test('Fork on an older version opens a new resource holding that version', async ({ apiClient, page, request, baseURL }) => {
    const runId = Date.now();
    const category = await apiClient.createCategory(`Fork Category ${runId}`, 'fork test');
    const owner = await apiClient.createGroup({ name: `Fork Owner ${runId}`, categoryId: category.ID });
    const source = await apiClient.createResource({
      filePath: path.join(__dirname, '../test-assets/sample-image-10.png'),
      name: `Fork Source ${runId}`,
      description: `fork description ${runId}`,
      ownerId: owner.ID,
    });

    const v2Bytes = uniquifyBuffer(fs.readFileSync(path.join(__dirname, '../test-assets/sample-image-12.png')));
    const upload = await request.post(`${baseURL}/v1/resource/versions?resourceId=${source.ID}`, {
      multipart: { file: { name: 'v2.png', mimeType: 'image/png', buffer: v2Bytes } },
    });
    expect(upload.ok()).toBeTruthy();

    await page.goto(`/resource?id=${source.ID}`);
    const v1Row = page.locator('[data-resource-version]', { hasText: 'v1' }).first();
    const fork = v1Row.getByRole('button', { name: 'Fork version 1 into a new resource' });
    await fork.scrollIntoViewIfNeeded();
    await fork.click();

    await expect(page).not.toHaveURL(new RegExp(`[?&]id=${source.ID}(&|$)`));
    await expect(page).toHaveURL(/\/resource\?id=\d+/);
    const forkId = Number(new URL(page.url()).searchParams.get('id'));
    expect(forkId).not.toBe(source.ID);

    // One version, so the panel starts collapsed.
    const summary = page.locator('summary', { hasText: 'Versions (1)' });
    await expect(summary).toBeVisible();
    await summary.click();
    await expect(page.getByText(`Forked from resource #${source.ID} version 1`)).toBeVisible();

    const forked = await (await request.get(`${baseURL}/v1/resource?id=${forkId}`)).json();
    expect(forked.Name).toBe(`Fork Source ${runId}`);
    expect(forked.Description).toBe(`fork description ${runId}`);
    expect(forked.OwnerId).toBe(owner.ID);

    // The source still has both versions.
    const sourceVersions = await (await request.get(`${baseURL}/v1/resource/versions?resourceId=${source.ID}`)).json();
    expect(sourceVersions).toHaveLength(2);
  });
});
