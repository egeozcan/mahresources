import type { Page } from '@playwright/test';
import { test, expect } from '../../fixtures/base.fixture';
import path from 'path';

// Enter accepts the highlighted suggestion while the bar's suggestion list is open,
// and the list opens on its own once a completion request answers: after a whole
// expression it offers AND and OR with the first highlighted. A test that submits
// with Enter therefore answers completion with nothing, or its Enter would accept
// AND instead of submitting whenever the answer arrived first.
async function withoutSuggestions(page: Page) {
  await page.route('**/v1/mrql/complete', route => route.fulfill({
    status: 200, contentType: 'application/json', body: JSON.stringify({ suggestions: [] }),
  }));
}

// Package 5a: the MRQL filter bar on the list pages.
test.describe('MRQL list-page filter bar', () => {
  let runId: string;
  let vacTag: number;
  let workTag: number;
  let groupId: number;
  let groupCategoryId: number;
  let alternateGroupCategoryId: number;
  let vacName: string;
  let workName: string;
  let vacId: number;
  let workId: number;

  test.beforeAll(async ({ apiClient }) => {
    runId = `${Date.now()}-${Math.random().toString(36).substring(2, 8)}`;
    vacTag = (await apiClient.createTag(`barvac-${runId}`)).ID;
    workTag = (await apiClient.createTag(`barwork-${runId}`)).ID;
    const cat = await apiClient.createCategory(`bar-cat-${runId}`, 'bar test category');
    const alternateCat = await apiClient.createCategory(
      `bar-alt-cat-${runId}`, 'alternate bar test category',
    );
    groupCategoryId = cat.ID;
    alternateGroupCategoryId = alternateCat.ID;
    groupId = (await apiClient.createGroup({ name: `bar-group-${runId}`, categoryId: cat.ID })).ID;

    vacName = `bar-vac-${runId}`;
    workName = `bar-work-${runId}`;
    // Distinct image files so content-hash dedup doesn't merge them.
    const vacRes = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-10.png'),
      name: vacName,
      ownerId: groupId,
    });
    const workRes = await apiClient.createResource({
      filePath: path.join(__dirname, '../../test-assets/sample-image-11.png'),
      name: workName,
      ownerId: groupId,
    });
    vacId = vacRes.ID;
    workId = workRes.ID;
    // createResource ignores `tags`; associate them explicitly.
    await apiClient.addTagsToResources([vacRes.ID], [vacTag]);
    await apiClient.addTagsToResources([workRes.ID], [workTag]);
  });

  test('filter narrows the resource list and submits via the bar', async ({ page }) => {
    await withoutSuggestions(page);
    await page.goto('/resources');
    const input = page.locator('.mrql-bar input[role="combobox"]');
    await expect(input).toBeVisible();

    await input.fill(`tags = "barvac-${runId}"`);
    await input.press('Enter');

    await page.waitForURL(/mrql=/);
    await expect(page.locator(`a[title="${vacName}"]`)).toBeVisible();
    await expect(page.locator(`a[title="${workName}"]`)).toHaveCount(0);
  });

  test('keeps representable sidebar filters and MRQL in sync', async ({ page }) => {
    await page.goto('/resources?Name=summer');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const name = page.locator('form[aria-label="Filter resources"] input[name="Name"]');

    await expect(bar).toHaveValue('name ~ "*summer*"');
    await bar.fill('name ~ "*winter*" AND width >= 900');
    await expect(name).toHaveValue('winter');
    await expect(page.locator('form[aria-label="Filter resources"] input[name="MinWidth"]')).toHaveValue('900');

    await name.fill('autumn');
    await expect(bar).toHaveValue('name ~ "*autumn*" AND width >= 900');
  });

  // Issue #239: the sidebar Name filter is a literal substring match, so an
  // unchanged bar submit must keep `*` literal and keep edge whitespace.
  test('an unchanged bar submit keeps literal Name filters literal', async ({ page, apiClient }) => {
    await withoutSuggestions(page);
    const names = {
      star: `lit-${runId}*.png`,
      notStar: `lit-${runId}X.png`,
      space: `ws-${runId} x.png`,
      noSpace: `ws-${runId}x.png`,
    };
    const assets = ['sample-image-12.png', 'sample-image-13.png', 'sample-image-14.png', 'sample-image-15.png'];
    for (const [i, name] of Object.values(names).entries()) {
      await apiClient.createResource({ filePath: path.join(__dirname, '../../test-assets', assets[i]), name });
    }
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const nameInput = page.locator('form[aria-label="Filter resources"] input[name="Name"]');

    for (const { filter, match, other } of [
      { filter: `${runId}*`, match: names.star, other: names.notStar },
      { filter: `${runId} `, match: names.space, other: names.noSpace },
    ]) {
      await page.goto('/resources?Name=' + encodeURIComponent(filter));
      await expect(page.locator(`a[title="${match}"]`)).toBeVisible();
      await expect(page.locator(`a[title="${other}"]`)).toHaveCount(0);

      await expect(bar).not.toHaveValue('');
      await Promise.all([page.waitForURL(/mrql=/), bar.press('Enter')]);
      await expect(page.locator(`a[title="${match}"]`)).toBeVisible();
      await expect(page.locator(`a[title="${other}"]`)).toHaveCount(0);
      await expect(nameInput).toHaveValue(filter);
    }
  });

  test('immediate MRQL submit replaces a stale schema bootstrap category', async ({ page }) => {
    await withoutSuggestions(page);
    await page.goto(
      `/groups?categories=${groupCategoryId}&mrql=${encodeURIComponent(`category = ${groupCategoryId}`)}`,
    );
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const expected = `category = ${alternateGroupCategoryId}`;

    // Submit before the debounced MRQL-to-form synchronization can replace the
    // sidebar chip. Navigation must derive its bootstrap ID from MRQL itself.
    await bar.fill(expected);
    await Promise.all([
      page.waitForURL((url) => url.searchParams.get('mrql') === expected),
      bar.press('Enter'),
    ]);

    const url = new URL(page.url());
    expect(url.searchParams.getAll('categories')).toEqual([String(alternateGroupCategoryId)]);
  });

  test('round-trips resource original location', async ({ page }) => {
    await page.goto('/resources');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const originalLocation = page.locator(
      'form[aria-label="Filter resources"] input[name="OriginalLocation"]',
    );

    await originalLocation.fill('/archive/2026');
    await expect(bar).toHaveValue('originalLocation ~ "*/archive/2026*"');

    await bar.fill('originalLocation ~ "*camera*"');
    await expect(originalLocation).toHaveValue('camera');
  });

  test('round-trips note schedule and shared-only controls', async ({ page }) => {
    await page.goto('/notes');
    const form = page.locator('form[aria-label="Filter notes"]');
    const bar = page.locator('.mrql-bar input[role="combobox"]');

    await form.locator('input[name="StartDateAfter"]').fill('2026-07-01');
    await form.locator('input[name="EndDateBefore"]').fill('2026-08-31');
    await form.locator('input[name="Shared"]').check();
    await expect(bar).toHaveValue(
      'startDate >= "2026-07-01" AND endDate <= "2026-08-31" AND shared = true',
    );

    await bar.fill(
      'startDate <= "2026-07-31" AND endDate >= "2026-08-01" AND shared = true ' +
      'ORDER BY meta.rating DESC, name ASC',
    );
    await expect(form.locator('input[name="StartDateBefore"]')).toHaveValue('2026-07-31');
    await expect(form.locator('input[name="EndDateAfter"]')).toHaveValue('2026-08-01');
    await expect(form.locator('input[name="Shared"]')).toBeChecked();
    await expect(form.getByLabel('Sort column 1')).toHaveValue('__meta__');
    await expect(form.getByLabel('Custom property name for sort 1')).toHaveValue('rating');
    await expect(form.getByLabel('Sort column 2')).toHaveValue('name');
  });

  // Issue #240: an explicit false boolean filter rendered its checkbox checked,
  // so the bar read the predicate back and an unchanged submit inverted it.
  test('explicit false boolean filters stay off in the form and the bar', async ({ page }) => {
    await withoutSuggestions(page);
    await page.goto(
      `/resources?ShowWithSimilar=false&Untagged=0&IncludeSubgroups=false&mrql=${encodeURIComponent(`name = "${vacName}"`)}`,
    );
    const sidebar = page.locator('form[aria-label="Filter resources"]');
    const bar = page.locator('.mrql-bar input[role="combobox"]');

    for (const name of ['ShowWithSimilar', 'Untagged', 'IncludeSubgroups']) {
      await expect(sidebar.locator(`input[name="${name}"]`)).not.toBeChecked();
    }
    await expect(bar).toHaveValue(`name = "${vacName}"`);
    // The resource is tagged: an inverted Untagged would hide it.
    await expect(page.locator(`a[title="${vacName}"]`)).toBeVisible();

    await Promise.all([
      page.waitForURL((url) => !url.searchParams.has('Untagged')),
      bar.press('Enter'),
    ]);
    await expect(bar).toHaveValue(`name = "${vacName}"`);
    await expect(page.locator(`a[title="${vacName}"]`)).toBeVisible();
  });

  // Shared=false lists only unshared notes, a state the "Shared Only" checkbox
  // cannot show. The bar carries it as `shared = false`; resetting to the form
  // values drops it, and it never sticks to the checkbox.
  test('keeps an unshared-only Shared=false filter in the bar', async ({ page, apiClient }) => {
    await withoutSuggestions(page);
    const sharedName = `bar-shared-${runId}`;
    const plainName = `bar-plain-${runId}`;
    const shared = await apiClient.createNote({ name: sharedName });
    await apiClient.createNote({ name: plainName });
    await apiClient.shareNote(shared.ID);
    const names = `name = "${sharedName}" OR name = "${plainName}"`;
    const expected = `(${names}) AND shared = false`;

    await page.goto(`/notes?Shared=false&mrql=${encodeURIComponent(names)}`);
    const sidebar = page.locator('form[aria-label="Filter notes"]');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const box = sidebar.locator('input[name="Shared"]');
    await expect(bar).toHaveValue(expected);
    await expect(page.locator('.note-card', { hasText: plainName })).toBeVisible();
    await expect(page.locator('.note-card', { hasText: sharedName })).toHaveCount(0);

    await Promise.all([
      page.waitForURL((url) => url.searchParams.get('mrql') === expected && !url.searchParams.has('Shared')),
      bar.press('Enter'),
    ]);
    await expect(page.locator('.note-card', { hasText: plainName })).toBeVisible();
    await expect(page.locator('.note-card', { hasText: sharedName })).toHaveCount(0);

    await page.goto('/notes?Shared=0');
    await expect(bar).toHaveValue('shared = false');
    await expect(sidebar).toHaveAttribute('aria-disabled', 'true');
    await page.locator('.mrql-bar button', { hasText: 'Use form values' }).click();
    await expect(bar).toHaveValue('');
    await expect(box).toBeEnabled();
    await expect(box).not.toBeChecked();

    await bar.fill('shared = true');
    await expect(box).toBeChecked();
    await box.uncheck();
    await expect(bar).toHaveValue('');
  });

  test('preserves null metadata when another metadata row changes', async ({ page }) => {
    await page.goto('/resources');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    await bar.fill('meta.rating < 5 AND meta.missing IS NULL');

    const form = page.locator('form[aria-label="Filter resources"]');
    await expect(form.getByLabel('Field 2 value')).toHaveValue('null');
    await form.getByLabel('Field 1 value').fill('4');
    await expect(bar).toHaveValue('meta.rating < 4 AND meta.missing IS NULL');
  });

  test('uses tag names when the sidebar autocompleter changes', async ({ page }) => {
    await page.goto('/resources');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const tagsField = page.locator('form[aria-label="Filter resources"] label', { hasText: 'Tags' }).locator('..');
    const tagsInput = tagsField.locator('input[role="combobox"]');

    await tagsInput.fill(`barvac-${runId}`);
    await tagsField.locator('[role="option"]', { hasText: `barvac-${runId}` }).click();

    await expect(bar).toHaveValue(`tags = "barvac-${runId}"`);
    await expect(tagsField.locator(`button[aria-label="Remove barvac-${runId}"]`)).toBeVisible();
  });

  test('merges a quick tag into the current MRQL and form', async ({ page }) => {
    await page.goto('/resources');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    // Keep this state live/unsaved: the quick-tag click must not fall back to
    // the stale href generated when the page first rendered.
    await bar.fill('name ~ "*bar-*"');

    const expected = `name ~ "*bar-*" AND tags = "barvac-${runId}"`;
    await Promise.all([
      page.waitForURL((url) => url.searchParams.get('mrql') === expected),
      page
        .locator('form[aria-label="Filter resources"] .tags a', { hasText: `barvac-${runId}` })
        .click(),
    ]);

    await expect(bar).toHaveValue(expected);
    const tagsField = page.locator('form[aria-label="Filter resources"] label', { hasText: 'Tags' }).locator('..');
    await expect(tagsField.locator(`button[aria-label="Remove barvac-${runId}"]`)).toBeVisible();
  });

  test('an active quick tag toggles off in MRQL and the form', async ({ page }) => {
    const tag = `barvac-${runId}`;
    await page.goto('/resources?mrql=' + encodeURIComponent(`tags = "${tag}"`));
    const form = page.locator('form[aria-label="Filter resources"]');
    const bar = page.locator('.mrql-bar input[role="combobox"]');

    await Promise.all([
      page.waitForURL((url) => !url.searchParams.has('mrql')),
      form.locator('.tags a', { hasText: tag }).click(),
    ]);
    await expect(bar).toHaveValue('');
    await expect(form.locator(`button[aria-label="Remove ${tag}"]`)).toHaveCount(0);
  });

  test('resolves an exact owner and tag name hidden by a page of longer matches', async ({ page, apiClient }) => {
    // Created first, so a newest-first substring search would list every decoy
    // below before it, and only one page of those is returned.
    const owner = `lookup-owner-${runId}`;
    const tag = `lookup-tag-${runId}`;
    await apiClient.createGroup({ name: owner, categoryId: groupCategoryId });
    await apiClient.createTag(tag);
    for (let i = 0; i < 55; i++) {
      await apiClient.createGroup({ name: `${owner} decoy ${i}`, categoryId: groupCategoryId });
      await apiClient.createTag(`${tag} decoy ${i}`);
    }

    const query = `owner = "${owner.toUpperCase()}" AND tags = "${tag}"`;
    await page.goto('/resources?mrql=' + encodeURIComponent(query));
    const sidebar = page.locator('form[aria-label="Filter resources"]');

    // The owner chip names the group and its category.
    await expect(sidebar.locator(`button[aria-label="Remove ${owner} (bar-cat-${runId})"]`)).toBeVisible();
    await expect(sidebar.locator(`button[aria-label="Remove ${tag}"]`)).toBeVisible();
    await expect(sidebar).toHaveAttribute('aria-disabled', 'false');
    await expect(page.locator('.mrql-bar [role="status"]')).toBeHidden();
  });

  test('locks the form for richer MRQL and offers the lossy form reset', async ({ page }) => {
    await page.goto('/resources?Name=keep-me');
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const sidebar = page.locator('form[aria-label="Filter resources"]');

    await bar.fill('name ~ "*keep-me*" OR tags = "special"');
    await expect(sidebar.locator('input[name="Name"]')).toBeDisabled();
    await expect(page.locator('.mrql-bar [role="status"]')).toContainText('cannot represent');
    await expect(page.locator('.mrql-bar button', { hasText: 'Use form values' })).toBeVisible();
    await expect(sidebar.locator('input[name="Name"]')).toHaveCSS('background-color', 'rgb(245, 245, 244)');

    await page.locator('.mrql-bar button', { hasText: 'Use form values' }).click();
    await expect(sidebar.locator('input[name="Name"]')).toBeEnabled();
    await expect(bar).toHaveValue('name ~ "*keep-me*"');
  });

  test('lossy reset clears partially applied relation controls', async ({ page }) => {
    await page.goto('/notes?SortBy=' + encodeURIComponent("meta->>'priority' asc"));
    const bar = page.locator('.mrql-bar input[role="combobox"]');
    const sidebar = page.locator('form[aria-label="Filter notes"]');

    await bar.fill('groups = "does-not-exist" AND noteType = 1');
    await expect(sidebar).toHaveAttribute('aria-disabled', 'true');
    await page.locator('.mrql-bar button', { hasText: 'Use form values' }).click();

    await expect(bar).toHaveValue('ORDER BY meta.priority ASC');
    const noteType = sidebar.locator('label', { hasText: 'Note Type' }).locator('..');
    await expect(noteType.locator('button[aria-label^="Remove"]')).toHaveCount(0);
    await expect(sidebar.locator('input[name="NoteTypeId"]')).toHaveValue('');
  });

  test('invalid metadata keys fail visibly instead of silently disappearing', async ({ page }) => {
    await page.goto('/groups');
    const form = page.locator('form[aria-label="Filter groups"]');
    await form.getByRole('button', { name: 'Add new field' }).click();
    await form.getByLabel('Field 1 name').fill('project status');
    await form.getByLabel('Field 1 value').fill('active');

    await expect(form).toHaveAttribute('aria-disabled', 'true');
    await expect(page.locator('.mrql-bar [role="status"]')).toContainText('cannot represent');
  });

  // #245: MRQL's AND binds tighter than OR, so the bar must keep a top-level
  // OR from the URL grouped when it adds the sidebar's filters, or submitting
  // the bar unchanged would apply a broader query than the page showed.
  test('a top-level OR URL filter stays grouped with sidebar filters', async ({ page }) => {
    await withoutSuggestions(page);
    const expr = `tags = "barvac-${runId}" OR tags = "barwork-${runId}"`;
    await page.goto(`/resources?mrql=${encodeURIComponent(expr)}&Name=${encodeURIComponent(workName)}`);
    const bar = page.locator('.mrql-bar input[role="combobox"]');

    // The server applies (vac OR work) AND name ~ work: only the work resource.
    await expect(page.locator(`a[title="${workName}"]`)).toBeVisible();
    await expect(page.locator(`a[title="${vacName}"]`)).toHaveCount(0);
    await expect(bar).toHaveValue(`(${expr}) AND name ~ "*${workName}*"`);

    // Submitting the bar unchanged applies the same query, now from MRQL alone.
    await bar.press('Enter');
    await page.waitForURL((url) => !url.searchParams.has('Name') && url.searchParams.has('mrql'));
    await expect(page.locator(`a[title="${workName}"]`)).toBeVisible();
    await expect(page.locator(`a[title="${vacName}"]`)).toHaveCount(0);
  });

  // #256: the AND inside `x BETWEEN lo AND hi` joins the bounds. Split there,
  // the two shared upper bounds deduplicated into one and the bar's query no
  // longer parsed.
  test('BETWEEN URL filters stay whole with sidebar filters', async ({ page }) => {
    await withoutSuggestions(page);
    const [lo, hi] = [Math.min(vacId, workId), Math.max(vacId, workId)];
    const expr = `id BETWEEN ${lo} AND ${hi} AND id NOT BETWEEN ${workId} AND ${workId}`;
    await page.goto(`/resources?mrql=${encodeURIComponent(expr)}&Name=${encodeURIComponent('bar-')}`);
    const bar = page.locator('.mrql-bar input[role="combobox"]');

    await expect(page.locator(`a[title="${vacName}"]`)).toBeVisible();
    await expect(page.locator(`a[title="${workName}"]`)).toHaveCount(0);
    await expect(bar).toHaveValue(`${expr} AND name ~ "*bar-*"`);

    await bar.press('Enter');
    await page.waitForURL((url) => !url.searchParams.has('Name') && url.searchParams.has('mrql'));
    await expect(page.locator('.mrql-bar [role="alert"]')).toBeHidden();
    await expect(page.locator(`a[title="${vacName}"]`)).toBeVisible();
    await expect(page.locator(`a[title="${workName}"]`)).toHaveCount(0);
  });

  test('display-option and sidebar links preserve the mrql parameter', async ({ page }) => {
    const expr = `tags = "barvac-${runId}"`;
    await page.goto('/resources?mrql=' + encodeURIComponent(expr));

    // The sidebar filter form carries the current filter as a hidden input.
    const hidden = page.locator('form[aria-label="Filter resources"] input[type="hidden"][name="mrql"]');
    await expect(hidden).toHaveValue(expr);

    // Display-option links are generated from the request URL and keep ?mrql.
    const detailsLink = page.locator('a', { hasText: 'Details' }).first();
    await expect(detailsLink).toHaveAttribute('href', /mrql=/);
  });

  test('invalid expression shows an error and zero results (fail-closed)', async ({ page }) => {
    await page.goto('/resources?mrql=' + encodeURIComponent('tags = "x" ORDER BY name'));
    // Fail-closed banner (server-rendered into the component, shown via x-text).
    const banner = page.locator('.mrql-bar [role="alert"]');
    await expect(banner).toBeVisible();
    await expect(banner).toContainText(/not allowed in a filter expression/i);
    // Zero results: the previously-created resource must not appear.
    await expect(page.locator(`a[title="${vacName}"]`)).toHaveCount(0);
  });

  test('autocomplete popup appears and applies a suggestion', async ({ page }) => {
    await page.goto('/resources');
    const input = page.locator('.mrql-bar input[role="combobox"]');
    await input.click();
    await input.pressSequentially('ta', { delay: 30 });

    const listbox = page.locator('.mrql-bar [role="listbox"]');
    await expect(listbox).toBeVisible({ timeout: 3000 });
    const tagsOption = listbox.locator('[role="option"]', { hasText: 'tags' }).first();
    await expect(tagsOption).toBeVisible();
    await tagsOption.click();
    await expect(input).toHaveValue(/^tags/);
  });

  test('"Edit in MRQL editor" link round-trips the entity type', async ({ page }) => {
    await page.goto('/resources');
    const input = page.locator('.mrql-bar input[role="combobox"]');
    await input.fill('tags = "vacation"');

    const link = page.locator('.mrql-bar a', { hasText: 'Edit in MRQL editor' });
    const href = await link.getAttribute('href');
    expect(href).toContain('/mrql?q=');
    expect(decodeURIComponent(href || '')).toContain('type = resource AND (tags = "vacation")');
  });

  test('the bar is an accessible combobox', async ({ page }) => {
    await page.goto('/resources');
    const input = page.locator('.mrql-bar input[role="combobox"]');
    await expect(input).toHaveAttribute('aria-autocomplete', 'list');
    await expect(input).toHaveAttribute('aria-expanded', 'false');
    // A labelling <label for> ties to the input id.
    const id = await input.getAttribute('id');
    await expect(page.locator(`label[for="${id}"]`)).toHaveCount(1);

    await input.click();
    await input.pressSequentially('tags', { delay: 30 });
    const listbox = page.locator('.mrql-bar [role="listbox"]');
    await expect(listbox).toBeVisible({ timeout: 3000 });
    await expect(input).toHaveAttribute('aria-expanded', 'true');
    await expect(input).toHaveAttribute('aria-activedescendant', /mrql-bar/);
  });
});
