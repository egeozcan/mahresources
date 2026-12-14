import AxeBuilder from '@axe-core/playwright';
import type { Locator, Page } from '@playwright/test';
import { test, expect, createEntriesGroup, createSharedApp, RSVP_HTML, type NoteAppServer } from '../fixtures/note-app.fixture';
import { WCAG_AA_TAGS } from '../helpers/accessibility/axe-helper';

// The entries dialog of a note app (docs/plans/2026-12-14-note-apps.md, milestone 5c): the owner
// sees every field including the write-only ones, pages through them, jumps to the notes, and
// cleans up the test entries the preview made without touching visitors' entries.

interface EntriesApp { noteId: number; blockId: number; token: string; groupId: number; groupName: string; }

async function entriesApp(server: NoteAppServer): Promise<EntriesApp> {
  const group: any = await createEntriesGroup(server, 'Party 2027');
  const app = await createSharedApp(server, {
    title: 'RSVP', html: RSVP_HTML,
    grants: [{
      name: 'rsvps', kind: 'collection', label: 'Party RSVPs',
      config: {
        groupId: group.ID, titleField: 'name', permissions: ['list', 'create'], listScope: 'own', editScope: 'own', maxEntries: 200,
        fields: [
          { name: 'name', type: 'string', required: true, maxLength: 80 },
          { name: 'email', type: 'string', maxLength: 120, private: true },
          { name: 'going', type: 'enum', options: ['yes', 'no', 'maybe'], searchable: true },
        ],
      },
    }],
  });
  return { noteId: app.noteId, blockId: app.blockId, token: app.token, groupId: group.ID, groupName: group.Name };
}

const visitorCreate = async (server: NoteAppServer, app: EntriesApp, fields: Record<string, unknown>) => {
  const res = await server.request.post(`${server.shareURL}/s/${app.token}/app/${app.blockId}/call`, { data: { grant: 'rsvps', op: 'create', args: { fields } } });
  expect(res.ok(), await res.text()).toBe(true);
};
const previewCreate = async (server: NoteAppServer, app: EntriesApp, fields: Record<string, unknown>) => {
  const res = await server.request.post('/v1/note/app/call', { data: { blockId: app.blockId, mode: 'published', grant: 'rsvps', op: 'create', args: { fields } } });
  expect(res.ok(), await res.text()).toBe(true);
};
const entriesView = async (server: NoteAppServer, app: EntriesApp, extra = '') =>
  (await server.request.get(`/v1/note/app/entries?blockId=${app.blockId}&grant=rsvps${extra}`)).json();

const grantRow = (page: Page) => page.getByTestId('app-exposure').getByTestId('app-grant').first();
const dialogOf = (page: Page) => page.getByRole('dialog', { name: 'Entries of Party RSVPs' });

async function openDialog(page: Page, app: EntriesApp) {
  await page.goto(`/note?id=${app.noteId}`);
  const open = grantRow(page).getByRole('button', { name: 'View entries of Party RSVPs' });
  await open.focus();
  await open.press('Enter');
  const dialog = dialogOf(page);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByTestId('app-entries-count')).toBeVisible();
  return dialog;
}

test.describe('the entries dialog', () => {
  test('the owner sees every field, including write-only ones, and test entries are badged', async ({ page, appServer }) => {
    const app = await entriesApp(appServer);
    await visitorCreate(appServer, app, { name: 'Visitor Vera', email: 'vera@example.com', going: 'yes' });
    await previewCreate(appServer, app, { name: 'Test Tom', email: 'tom@example.com', going: 'no' });
    const dialog = await openDialog(page, app);

    await expect(dialog.getByTestId('app-entries-count')).toHaveText('2 entries');
    await expect(dialog.getByRole('columnheader', { name: 'email (write-only)' })).toBeVisible();
    const vera = dialog.getByTestId('app-entry-row').filter({ hasText: 'Visitor Vera' });
    await expect(vera.locator('[data-field="email"]')).toHaveText('vera@example.com');
    await expect(vera.locator('[data-field="going"]')).toHaveText('yes');
    await expect(vera.getByTestId('app-entry-test')).toBeHidden();
    await expect(vera.getByRole('link', { name: 'Visitor Vera' })).toHaveAttribute('href', /\/note\?id=\d+/);
    const tom = dialog.getByTestId('app-entry-row').filter({ hasText: 'Test Tom' });
    await expect(tom.getByTestId('app-entry-test')).toBeVisible();
    await expect(tom.locator('[data-field="email"]')).toHaveText('tom@example.com');

    await expect(dialog).toContainText('Entries are notes. Global search finds them by name and by the fields marked searchable (going). Use Open in Notes to filter by any field.');
    await expect(dialog).toContainText('a manual edit of it is overwritten the next time a visitor updates the entry');
    await expect(dialog).toContainText('If you edit an entry while a visitor updates it, the later save wins.');
    await expect(dialog).toContainText('never deletes entries');
    // Visitors never get the write-only value back.
    const seen = await appServer.request.post(`${appServer.shareURL}/s/${app.token}/app/${app.blockId}/call`, { data: { grant: 'rsvps', op: 'list', args: {} } });
    expect(await seen.text()).not.toContain('@example.com');
  });

  test('Open in Notes filters the notes list to the grant\'s group', async ({ page, appServer }) => {
    const app = await entriesApp(appServer);
    await previewCreate(appServer, app, { name: 'In the group' });
    const other = await appServer.api.createNote({ name: `Elsewhere ${Date.now()}` });
    const dialog = await openDialog(page, app);
    const link = dialog.getByTestId('app-entries-open-notes');
    await expect(link).toHaveText(`Open all notes in ${app.groupName} in Notes`);
    await expect(dialog.getByTestId('app-entries-other-notes')).toBeHidden();
    await link.click();
    await expect(page).toHaveURL(new RegExp(`/notes\\?ownerId=${app.groupId}`));
    await expect(page.getByRole('link', { name: 'In the group' })).toBeVisible();
    await expect(page.getByRole('link', { name: other.Name })).toHaveCount(0);

    // A note that is not an entry in the same group is flagged.
    await appServer.api.createNote({ name: `Plain in group ${Date.now()}`, ownerId: app.groupId });
    const again = await openDialog(page, app);
    await expect(again.getByTestId('app-entries-other-notes')).toBeVisible();
  });

  test('entries are paged, and Delete test entries removes only the preview-made ones', async ({ page, appServer }) => {
    const app = await entriesApp(appServer);
    await visitorCreate(appServer, app, { name: 'Visitor Vera' });
    for (let i = 0; i < 51; i++) await previewCreate(appServer, app, { name: `Test ${String(i).padStart(2, '0')}` });
    const dialog = await openDialog(page, app);

    await expect(dialog.getByTestId('app-entries-count')).toHaveText('52 entries');
    await expect(dialog.getByTestId('app-entry-row')).toHaveCount(50);
    await expect(dialog.getByText('Page 1 of 2', { exact: true })).toBeVisible();
    await expect(dialog.getByTestId('app-entries-prev')).toBeDisabled();
    const next = dialog.getByTestId('app-entries-next');
    await next.focus();
    await next.press('Enter');
    await expect(dialog.getByText('Page 2 of 2', { exact: true })).toBeVisible();
    await expect(dialog.getByTestId('app-entry-row')).toHaveCount(2);
    await expect(dialog.getByTestId('app-entries-next')).toBeDisabled();
    await dialog.getByTestId('app-entries-prev').click();
    await expect(dialog.getByText('Page 1 of 2', { exact: true })).toBeVisible();

    const del = dialog.getByTestId('app-delete-test-entries');
    await expect(del).toHaveText('Delete test entries (51)');
    await del.focus();
    await del.press('Enter');
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText(`Delete 51 test entries from '${app.groupName}'? Entries visitors made are not touched.`);
    // Cancelling deletes nothing.
    await confirm.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeVisible();
    expect((await entriesView(appServer, app)).total).toBe(52);

    await del.press('Enter');
    await confirm.getByRole('button', { name: 'Delete test entries' }).click();
    await expect(dialog.getByTestId('app-entries-message')).toHaveText('Deleted 51 test entries.');
    await expect(dialog.getByTestId('app-entries-count')).toHaveText('1 entry');
    await expect(dialog.getByTestId('app-entry-row')).toHaveCount(1);
    await expect(dialog.getByTestId('app-entry-row')).toContainText('Visitor Vera');
    await expect(del).toBeHidden();
    const left = await entriesView(appServer, app);
    expect(left.total).toBe(1);
    expect(left.entries[0].source).toBe('visitor');
    // The notes are gone, not just the rows.
    const notes = await (await appServer.request.get(`/v1/notes?ownerId=${app.groupId}`)).json();
    expect(notes).toHaveLength(1);
  });

  test('Delete all entries names the count and the group, and keeps the grant', async ({ page, appServer }) => {
    const app = await entriesApp(appServer);
    await visitorCreate(appServer, app, { name: 'Visitor Vera' });
    await previewCreate(appServer, app, { name: 'Test Tom' });
    const dialog = await openDialog(page, app);
    await dialog.getByTestId('app-delete-all-entries').click();
    const confirm = page.getByRole('alertdialog');
    await expect(confirm).toContainText(`Delete 2 entries from '${app.groupName}'?`);
    await confirm.getByRole('button', { name: 'Delete all entries' }).click();
    await expect(dialog.getByTestId('app-entries-message')).toHaveText('Deleted 2 entries.');
    await expect(dialog.getByText('No entries yet.')).toBeVisible();
    expect((await entriesView(appServer, app)).total).toBe(0);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(grantRow(page).getByTestId('app-grant-state')).toHaveText('Enabled');
    await expect(grantRow(page).getByTestId('app-grant-count')).toHaveText('0 of 200 used');
  });

  test('keyboard: Escape closes and returns focus, Tab stays inside; axe finds nothing', async ({ page, appServer }) => {
    await page.setViewportSize({ width: 1280, height: 1400 });
    const app = await entriesApp(appServer);
    await visitorCreate(appServer, app, { name: 'Visitor Vera', email: 'vera@example.com', going: 'yes' });
    await previewCreate(appServer, app, { name: 'Test Tom' });
    const dialog = await openDialog(page, app);
    await expect(dialog.getByRole('heading', { name: 'Entries of Party RSVPs' })).toBeFocused();
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press('Tab');
      expect(await dialog.evaluate((d) => d.contains(document.activeElement))).toBe(true);
    }
    const results = await new AxeBuilder({ page }).withTags(WCAG_AA_TAGS).include('[data-testid="app-entries-dialog"]').analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(' | ')}`)).toEqual([]);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(grantRow(page).getByRole('button', { name: 'View entries of Party RSVPs' })).toBeFocused();
  });
});
