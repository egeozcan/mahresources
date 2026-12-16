import { test, expect } from '../../fixtures/base.fixture';
import { uniquifyBuffer } from '../../helpers/unique-upload';
import fs from 'node:fs';
import path from 'node:path';

test('a paste upload refreshes the chart, data table and keyboard values together', async ({ apiClient, page }) => {
  const cat = await apiClient.createCategory(`Chart refresh ${Date.now()}`, '', {
    CustomHeader: '[chart title="File totals" query="type = resource GROUP BY contentType COUNT()"]',
  });
  const group = await apiClient.createGroup({ name: `Chart refresh ${Date.now()}`, categoryId: cat.ID });
  const filePath = path.join(__dirname, '../../test-assets/sample-image-2.png');
  const first = await apiClient.createResource({ filePath, name: 'First chart image', ownerId: group.ID });
  try {
    await page.goto(`/group?id=${group.ID}`);
    const chart = page.getByRole('region', { name: 'File totals' });
    await expect(chart.locator('figcaption')).toContainText('highest 1 at image/png');
    await page.evaluate((base64) => {
      const dt = new DataTransfer();
      const bytes = Uint8Array.from(atob(base64), c => c.charCodeAt(0));
      dt.items.add(new File([bytes], 'second-chart-image.png', { type: 'image/png' }));
      window.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }));
    }, uniquifyBuffer(fs.readFileSync(filePath)).toString('base64'));
    await page.locator('[aria-labelledby="paste-upload-title"]').getByRole('button', { name: 'Upload', exact: true }).click();
    await expect(chart.locator('tbody td').last()).toHaveText('2');
    await expect(chart.locator('figcaption')).toContainText('highest 2 at image/png');
    await expect(chart.locator('svg rect')).toBeVisible();
    await chart.getByRole('group', { name: /Bar chart/ }).press('Home');
    await expect(chart.getByRole('status')).toHaveText('image/png: 2');
  } finally {
    const pasted = (await apiClient.getResources()).find(r => r.Name === 'second-chart-image.png');
    if (pasted) await apiClient.deleteResource(pasted.ID);
    await apiClient.deleteResource(first.ID);
    await apiClient.deleteGroup(group.ID);
    await apiClient.deleteCategory(cat.ID);
  }
});
