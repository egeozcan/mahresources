/**
 * E2E & WCAG accessibility tests for plugin-defined pattern-matched custom
 * metadata editors (mah.meta_editor) across schema-driven and free-form entity
 * edit forms (Group, Note, Resource).
 */
import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../../fixtures/base.fixture';

const SCREENSHOT_DIR = process.env.PME_SCREENSHOT_DIR || '';

test.describe('Plugin pattern-matched custom metadata editors', () => {
  let schemaCategoryId: number;
  let plainCategoryId: number;
  let noteTypeId: number;
  let resourceCategoryId: number;
  let groupId: number;
  let noteId: number;

  test.beforeAll(async ({ apiClient }) => {
    await apiClient.enablePlugin('meta-editors');

    const schema = JSON.stringify({
      type: 'object',
      properties: {
        rating: { type: 'integer', title: 'Quality Rating', minimum: 1, maximum: 5 },
        color: { type: 'string', title: 'Accent Color', description: 'Primary hex accent color' },
        location: {
          type: 'object',
          title: 'Headquarters',
          description: 'Geographic coordinates',
          properties: {
            lat: { type: 'number' },
            lng: { type: 'number' },
          },
        },
        keywords: {
          type: 'array',
          title: 'Keywords',
          items: { type: 'string' },
        },
        raw_color: {
          type: 'string',
          title: 'Raw Color (Opt-Out)',
          'x-editor': 'raw',
        },
      },
    });

    const schemaCat = await apiClient.createCategory(
      `MetaEditorSchemaCat ${Date.now()}`,
      'Schema category exercising pattern-matched plugin metadata editors',
      { MetaSchema: schema },
    );
    schemaCategoryId = schemaCat.ID;

    const plainCat = await apiClient.createCategory(
      `MetaEditorPlainCat ${Date.now()}`,
      'Schemaless category for free-form metadata editor tests',
    );
    plainCategoryId = plainCat.ID;

    const nt = await apiClient.createNoteType(
      `MetaEditorNoteType ${Date.now()}`,
      'Note type with pattern-matched metadata editors',
      {
        MetaSchema: JSON.stringify({
          type: 'object',
          properties: {
            rating: { type: 'integer', title: 'Rating', minimum: 1, maximum: 5 },
            color: { type: 'string', title: 'Color' },
          },
        }),
      },
    );
    noteTypeId = nt.ID;

    const rc = await apiClient.createResourceCategory(
      `MetaEditorResCat ${Date.now()}`,
      'Resource category with pattern-matched metadata editors',
      {
        MetaSchema: JSON.stringify({
          type: 'object',
          properties: {
            rating: { type: 'integer', title: 'Rating', minimum: 1, maximum: 5 },
          },
        }),
      },
    );
    resourceCategoryId = rc.ID;

    const group = await apiClient.createGroup({
      name: `MetaEditor Schema Group ${Date.now()}`,
      categoryId: schemaCategoryId,
      meta: JSON.stringify({
        rating: 3,
        color: '#2563eb',
        location: { lat: 48.8566, lng: 2.3522 },
        keywords: ['alpha', 'beta'],
        raw_color: 'plain-text',
      }),
    });
    groupId = group.ID;

    const note = await apiClient.createNote({
      name: `MetaEditor Schema Note ${Date.now()}`,
      description: 'Note testing auto-activated plugin metadata editors',
      noteTypeId,
      meta: JSON.stringify({ rating: 2, color: '#16a34a' }),
    });
    noteId = note.ID;
  });

  test.afterAll(async ({ apiClient }) => {
    try {
      if (groupId) await apiClient.deleteGroup(groupId);
      if (noteId) await apiClient.deleteNote(noteId);
      if (schemaCategoryId) await apiClient.deleteCategory(schemaCategoryId);
      if (plainCategoryId) await apiClient.deleteCategory(plainCategoryId);
      if (noteTypeId) await apiClient.deleteNoteType(noteTypeId);
      if (resourceCategoryId) await apiClient.deleteResourceCategory(resourceCategoryId);
    } finally {
      await apiClient.disablePlugin('meta-editors');
    }
  });

  test('activates all 4 pattern-matched editors on schema-driven Group edit, validates custom rules, saves structured JSON, and passes axe WCAG audit', async ({ page, apiClient }) => {
    await page.goto(`/group/edit?id=${groupId}`);

    // All 4 matching fields automatically mount their plugin editors, while raw_color opts out.
    const starHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:star-rating"]');
    const colorHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:color-swatch"]');
    const geoHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:geo-coords"]');
    const chipsHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:tag-chips"]');

    await expect(starHost.locator('.pme-star-btn')).toHaveCount(5);
    await expect(colorHost.locator('.pme-color-hex')).toHaveValue('#2563eb');
    await expect(geoHost.locator('.pme-geo-lat')).toHaveValue('48.8566');
    await expect(geoHost.locator('.pme-geo-lng')).toHaveValue('2.3522');
    await expect(chipsHost.locator('.pme-chip')).toHaveCount(2);

    // Explicit x-editor: "raw" stays a normal text input.
    const rawColorInput = page.locator('[data-field-path="raw_color"] input[type="text"]');
    await expect(rawColorInput).toHaveValue('plain-text');

    // Card accent border keeps left corners square.
    await expect(colorHost).toHaveClass(/rounded-l-none/);
    await expect(geoHost).toHaveClass(/rounded-l-none/);

    // Object-type field description renders without dangling aria-describedby.
    const geoDescId = await geoHost.getAttribute('aria-describedby');
    expect(geoDescId).toBeTruthy();
    await expect(page.locator(`#${geoDescId!.split(' ')[0]}`)).toContainText('Geographic coordinates');

    // Run axe-core WCAG accessibility check on the active custom editors.
    const axeResults = await new AxeBuilder({ page })
      .include('#entity-form')
      .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
      .analyze();
    expect(axeResults.violations, JSON.stringify(axeResults.violations, null, 2)).toEqual([]);

    // Capture live UI screenshot if requested.
    if (SCREENSHOT_DIR) {
      await page.screenshot({ path: `${SCREENSHOT_DIR}/schema-editors-active.png`, fullPage: true });
    }

    // 1) Custom validation: invalid hex blocks submit with inline role="alert" error.
    await colorHost.locator('.pme-color-hex').fill('not-a-hex');
    await geoHost.locator('.pme-geo-lat').fill('999');
    await page.locator('#entity-form button[type="submit"]').click();

    await expect(colorHost.locator('[role="alert"]')).toContainText('Enter a valid hex color');
    await expect(geoHost.locator('[role="alert"]')).toContainText('Latitude must be between -90 and 90');
    expect(page.url()).toContain('/group/edit');

    if (SCREENSHOT_DIR) {
      await page.screenshot({ path: `${SCREENSHOT_DIR}/schema-editors-validation.png`, fullPage: true });
    }

    // 2) Keyboard-only edits: arrow key on star-rating, valid swatch click, valid coords, add + remove chip.
    const thirdStar = starHost.locator('.pme-star-btn').nth(2);
    await thirdStar.focus();
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowRight');
    await expect(starHost.locator('.pme-star-readout')).toHaveText('5 / 5');

    await colorHost.locator('.pme-swatch-btn[data-color="#0f766e"]').click();
    await expect(colorHost.locator('.pme-color-hex')).toHaveValue('#0f766e');

    await geoHost.locator('.pme-geo-lat').fill('35.6762');
    await geoHost.locator('.pme-geo-lng').fill('139.6503');

    const chipInput = chipsHost.locator('.pme-chips-input');
    await chipInput.fill('gamma');
    await chipInput.press('Enter');
    await expect(chipsHost.locator('.pme-chip')).toHaveCount(3);

    // Removing first chip keeps focus inside widget (moves to next chip remove button, not body).
    await chipsHost.locator('.pme-chip-remove').first().click();
    await expect(chipsHost.locator('.pme-chip')).toHaveCount(2);
    const activeTag = await page.evaluate(() => document.activeElement?.className || '');
    expect(activeTag).toContain('pme-chip-remove');

    // 3) Toggle Default editor on composite geo-coords -> focus moves into default controls -> toggle back.
    await geoHost.locator('button[data-meta-editor-toggle="raw"]').click();
    const defaultLat = page.locator('[data-field-path="location"] [data-field-body] input[type="number"]').first();
    await expect(defaultLat).toHaveValue('35.6762');
    const focusedOnRaw = await page.evaluate(() => document.activeElement?.tagName);
    expect(focusedOnRaw).not.toBe('BODY');

    await page.locator('[data-field-path="location"] button[data-meta-editor-toggle="custom"]').click();
    await expect(geoHost.locator('.pme-geo-lat')).toHaveValue('35.6762');

    // 4) Submit and verify persisted structured JSON metadata!
    await Promise.all([
      page.waitForURL(/\/group\?id=/),
      page.locator('#entity-form button[type="submit"]').click(),
    ]);

    const updated = await apiClient.getGroup(groupId);
    const meta = typeof updated.Meta === 'string' ? JSON.parse(updated.Meta) : updated.Meta;
    expect(meta.rating).toBe(5);
    expect(meta.color).toBe('#0f766e');
    expect(meta.location).toEqual({ lat: 35.6762, lng: 139.6503 });
    expect(meta.keywords).toEqual(['beta', 'gamma']);
    expect(meta.raw_color).toBe('plain-text');
  });

  test('activates pattern-matched editors automatically on Note edit and Resource create forms', async ({ page, apiClient }) => {
    // Note edit form
    await page.goto(`/note/edit?id=${noteId}`);
    const noteStars = page.locator('[data-plugin-meta-editor="plugin:meta-editors:star-rating"]');
    const noteColor = page.locator('[data-plugin-meta-editor="plugin:meta-editors:color-swatch"]');
    await expect(noteStars.locator('.pme-star-readout')).toHaveText('2 / 5');
    await expect(noteColor.locator('.pme-color-hex')).toHaveValue('#16a34a');

    await noteStars.locator('.pme-star-btn').nth(3).click();
    await Promise.all([
      page.waitForURL(/\/note\?id=/),
      page.locator('#entity-form button[type="submit"]').click(),
    ]);
    const savedNote = await apiClient.getNote(noteId);
    const noteMeta = typeof savedNote.Meta === 'string' ? JSON.parse(savedNote.Meta) : savedNote.Meta;
    expect(noteMeta.rating).toBe(4);
    expect(noteMeta.color).toBe('#16a34a');

    // Resource create form pre-selected with resource category
    await page.goto(`/resource/new?ResourceCategoryId=${resourceCategoryId}`);
    const resStars = page.locator('[data-plugin-meta-editor="plugin:meta-editors:star-rating"]');
    await expect(resStars.locator('.pme-star-btn')).toHaveCount(5);
  });

  test('activates pattern-matched editors in free-form metadata on newly added rows and preserves key focus', async ({ page, apiClient }) => {
    const freeGroup = await apiClient.createGroup({
      name: `MetaEditor Free Group ${Date.now()}`,
      categoryId: plainCategoryId,
      meta: JSON.stringify({
        place: { lat: 51.5074, lng: -0.1278 },
      }),
    });

    try {
      await page.goto(`/group/edit?id=${freeGroup.ID}`);

      // Existing {lat, lng} object auto-matches geo-coords by shape!
      const geoHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:geo-coords"]');
      await expect(geoHost.locator('.pme-geo-lat')).toHaveValue('51.5074');

      // Clearing both inputs keeps geo-coords latched (does not unmount mid-edit).
      await geoHost.locator('.pme-geo-lat').fill('');
      await geoHost.locator('.pme-geo-lng').fill('');
      await expect(geoHost.locator('.pme-geo-lat')).toBeVisible();

      // Re-enter valid coordinates.
      await geoHost.locator('.pme-geo-lat').fill('40.7128');
      await geoHost.locator('.pme-geo-lng').fill('-74.006');

      // Click + Add Field, type "color" — key input stays focused when card layout activates!
      await page.getByRole('button', { name: 'Add new field' }).click();
      const keyInput = page.locator('input[aria-label="Field 2 name"]');
      await keyInput.focus();
      await keyInput.fill('color');
      await page.waitForTimeout(300);

      const stillFocusedOnKey = await page.evaluate(() => document.activeElement?.getAttribute('aria-label'));
      expect(stillFocusedOnKey).toBe('Field 2 name');

      const colorHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:color-swatch"]');
      await expect(colorHost.locator('.pme-color-hex')).toBeVisible();
      await colorHost.locator('.pme-swatch-btn[data-color="#dc2626"]').click();

      // Add a newly empty "rating" row and press Tab immediately (before the 200ms debounce):
      // focus must land inside the mounted star-rating widget, never on document.body!
      await page.getByRole('button', { name: 'Add new field' }).click();
      const ratingKey = page.locator('input[aria-label="Field 3 name"]');
      await ratingKey.focus();
      await ratingKey.fill('rating');
      await page.keyboard.press('Tab');

      const starHost = page.locator('[data-plugin-meta-editor="plugin:meta-editors:star-rating"]');
      await expect(starHost.locator('.pme-star-btn')).toHaveCount(5);
      await expect
        .poll(() => page.evaluate(() => document.activeElement?.className || ''))
        .toContain('pme-star-btn');
      await starHost.locator('.pme-star-btn').nth(3).click();

      if (SCREENSHOT_DIR) {
        await page.screenshot({ path: `${SCREENSHOT_DIR}/freeform-editors-active.png`, fullPage: true });
      }

      // Run axe check on free-form editors too.
      const axeFree = await new AxeBuilder({ page })
        .include('#entity-form')
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
        .analyze();
      expect(axeFree.violations, JSON.stringify(axeFree.violations, null, 2)).toEqual([]);

      await Promise.all([
        page.waitForURL(/\/group\?id=/),
        page.locator('#entity-form button[type="submit"]').click(),
      ]);

      const saved = await apiClient.getGroup(freeGroup.ID);
      const meta = typeof saved.Meta === 'string' ? JSON.parse(saved.Meta) : saved.Meta;
      expect(meta.place).toEqual({ lat: 40.7128, lng: -74.006 });
      expect(meta.color).toBe('#dc2626');
      expect(meta.rating).toBe(4);
    } finally {
      await apiClient.deleteGroup(freeGroup.ID);
    }
  });

  test('degrades gracefully to built-in default editor when render endpoint fails', async ({ page, apiClient }) => {
    const degradeGroup = await apiClient.createGroup({
      name: `MetaEditor Degrade Group ${Date.now()}`,
      categoryId: schemaCategoryId,
      meta: JSON.stringify({ color: '#0f766e', rating: 3 }),
    });

    try {
      await page.route('**/v1/plugins/meta-editors/meta-editor/render', (route) =>
        route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'simulated failure' }) }),
      );

      await page.goto(`/group/edit?id=${degradeGroup.ID}`);

      await expect(page.locator('[role="status"]').filter({ hasText: 'could not load — using default editor' }).first()).toBeVisible();
      // Existing value is still preserved in the fallback default input and form remains saveable.
      await expect(page.locator('[data-field-path="color"] input[type="text"]')).toHaveValue('#0f766e');
    } finally {
      await apiClient.deleteGroup(degradeGroup.ID);
    }
  });
});
