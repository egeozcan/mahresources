import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../../fixtures/base.fixture';

// The empty sheet with "Start writing", in view mode and in edit mode
// (docs/plans/2026-12-17-note-editing-ux.md, section 1, "Empty note").
const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

test.describe('Empty note sheet accessibility', () => {
  const noteIds: number[] = [];
  test.afterAll(async ({ apiClient }) => {
    for (const id of noteIds) await apiClient.deleteNote(id);
  });

  for (const withDescription of [false, true]) {
    test(`the empty sheet ${withDescription ? 'with a description ' : ''}has no axe violations in view and edit mode`, async ({ page, apiClient }) => {
      const note = await apiClient.createNote({ name: `Empty a11y ${Date.now()}`, ...(withDescription ? { description: 'A short description' } : {}) });
      noteIds.push(note.ID);
      await page.goto(`/note?id=${note.ID}`);
      await expect(page.getByRole('button', { name: 'Start writing' })).toBeVisible();
      const scan = async () => new AxeBuilder({ page }).include('.block-editor').withTags(TAGS).analyze();
      let results = await scan();
      expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.html.slice(0, 120)) })), null, 2)).toEqual([]);

      await page.getByRole('button', { name: 'Edit Blocks' }).click();
      await expect(page.getByTestId('add-block-trigger')).toBeVisible();
      results = await scan();
      expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.html.slice(0, 120)) })), null, 2)).toEqual([]);
    });
  }
});
