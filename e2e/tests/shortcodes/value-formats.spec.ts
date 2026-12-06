/**
 * E2E tests for the value formats: a category header formats the group's
 * Meta and fields through [meta inline], [property], [item], [calc] and
 * [mrql value=], in text and inside a quoted attribute, and the template
 * editor warns about an unknown format.
 */
import { test, expect } from '../../fixtures/base.fixture';
import { openTemplateSectionsOnLoad } from '../../helpers/template-sections';

const META = {
  published: 1733493780,
  price: 1234.5,
  photos: 3,
  runtime: 5400,
  done: true,
  source: 'https://www.example.com:8080/a/b',
  colors: ['red', 'green', 'blue', 'cyan', 'plum'],
  qty: 3,
  unit_price: 12.5,
};

function header(groupName: string): string {
  return `<div class="vf-test">
<span class="vf-unix">[meta path="published" inline="true" format="unix" tz="Europe/Berlin"]</span>
<span class="vf-attr" title="[meta path='published' inline='true' format='unix' layout='Jan 2, 2006']">t</span>
<span class="vf-relative">[meta path="published" inline="true" format="relative"]</span>
<span class="vf-currency">[meta path="price" inline="true" format="currency" code="EUR" position="after" thousands="." point=","]</span>
<span class="vf-plural">[meta path="photos" inline="true" format="plural" one="photo"]</span>
<span class="vf-duration">[meta path="runtime" inline="true" format="duration" style="clock"]</span>
<span class="vf-yesno">[meta path="done" inline="true" format="yesno" yes="Finished"]</span>
<span class="vf-host">[meta path="source" inline="true" format="host"]</span>
<span class="vf-list">[meta path="colors" inline="true" format="list" max="3" last=" and "]</span>
<span class="vf-upper">[property path="Name" format="upper"]</span>
<span class="vf-initials">[property path="Name" format="initials"]</span>
<ol class="vf-each">[each path="colors"]<li>[item index="true" format="ordinal"] [item format="title"]</li>[/each]</ol>
<span class="vf-calc">[calc expr="meta.qty * meta.unit_price" format="currency" code="GBP"]</span>
<span class="vf-mrql">[mrql query='type = group AND name = "${groupName}"' scope="global" value="count" format="plural" one="match"]</span>
</div>`;
}

test.describe('value formats', () => {
  let categoryId: number;
  let groupId: number;

  test.beforeAll(async ({ apiClient }) => {
    const stamp = Date.now();
    const groupName = `ada king lovelace ${stamp}`;
    categoryId = (await apiClient.createCategory(`Value Formats ${stamp}`, 'Category for value format E2E', {
      CustomHeader: header(groupName),
    })).ID;
    groupId = (await apiClient.createGroup({ name: groupName, categoryId, meta: JSON.stringify(META) })).ID;
  });

  test.afterAll(async ({ apiClient }) => {
    if (groupId) await apiClient.deleteGroup(groupId).catch(() => {});
    if (categoryId) await apiClient.deleteCategory(categoryId).catch(() => {});
  });

  test('formats values in text and inside an attribute', async ({ page }) => {
    await page.goto(`/group?id=${groupId}`);
    await page.waitForLoadState('load');

    const block = page.locator('.vf-test').first();
    await expect(block.locator('.vf-unix')).toHaveText('2024-12-06 15:03');
    await expect(block.locator('.vf-attr')).toHaveAttribute('title', 'Dec 6, 2024');
    await expect(block.locator('.vf-relative')).toHaveText(/^\d+ (years?|months?) ago$/);
    await expect(block.locator('.vf-currency')).toHaveText('1.234,50 €');
    await expect(block.locator('.vf-plural')).toHaveText('3 photos');
    await expect(block.locator('.vf-duration')).toHaveText('1:30:00');
    await expect(block.locator('.vf-yesno')).toHaveText('Finished');
    await expect(block.locator('.vf-host')).toHaveText('example.com');
    await expect(block.locator('.vf-list')).toHaveText('red, green, blue and 2 more');
    await expect(block.locator('.vf-upper')).toHaveText(/^ADA KING LOVELACE \d+$/);
    await expect(block.locator('.vf-initials')).toHaveText('AL');
    await expect(block.locator('.vf-each li')).toHaveText(['1st Red', '2nd Green', '3rd Blue', '4th Cyan', '5th Plum']);
    await expect(block.locator('.vf-calc')).toHaveText('£37.50');
    await expect(block.locator('.vf-mrql')).toHaveText('1 match');
    await expect(block.locator('.shortcode-error, .mrql-error')).toHaveCount(0);
  });
});

test.describe('value format lint', () => {
  test.beforeEach(async ({ page }) => { await openTemplateSectionsOnLoad(page); });

  test('an unknown format gets a warning, a known one none', async ({ page }) => {
    await page.goto('/category/new');
    await page.waitForLoadState('load');

    const editor = page.locator('.cm-content[aria-label="Custom Header"]');
    await expect(editor).toBeVisible({ timeout: 10000 });
    const scope = page.locator('div', { has: page.locator('input[name="CustomHeader"]') });

    await editor.click();
    await page.keyboard.type('[property path="Name" format="upper"]');
    await page.waitForTimeout(1200);
    await expect(scope.locator('.cm-lint-marker-warning, .cm-lint-marker-error')).toHaveCount(0);

    await page.keyboard.type(' [property path="Name" format="shouty"]');
    await expect(scope.locator('.cm-lint-marker-warning').first()).toBeVisible({ timeout: 10000 });
  });
});
