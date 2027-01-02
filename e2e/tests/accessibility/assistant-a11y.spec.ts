import { mergeTests } from '@playwright/test';
import { test as a11y } from '../../fixtures/a11y.fixture';
import { FakeAI, test as agent, expect } from '../../fixtures/agent.fixture';
import { access, addViewed, answered, cards, log, offerAssistant, openNewChat, panel, press, say, sayWithAccess, script } from '../../fixtures/assistant.fixture';

// The chat with the assistant, looked at by axe in each state it can be in, beside the page
// and over it.
const test = mergeTests(a11y, agent);

let ai: FakeAI;
test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });

for (const [where, viewport] of Object.entries({ 'beside the page': { width: 1400, height: 900 }, 'over the page': { width: 390, height: 780 } })) {
  test(`the chat has no violations ${where}`, async ({ page, request, baseURL, apiClient, checkA11y }) => {
    test.slow();
    ai.reset();
    await offerAssistant(request, baseURL!, ai);
    const stamp = `${Date.now()}-${viewport.width}`;
    const category = await apiClient.createCategory(`Chat a11y ${stamp}`);
    const group = await apiClient.createGroup({ name: `Recipes ${stamp}`, categoryId: category.ID, description: 'What we cook.' });
    const other = await apiClient.createNote({ name: `Linked ${stamp}`, groups: [group.ID] });
    script(ai,
      { text: '# Dishes\n\n## Warm\n\n- one\n- two\n\n> quoted\n\n`code` and [a link](https://example.com/)\n\n| A | B |\n|---|---|\n| 1 | 2 |', calls: [
        ['list_entities', { type: 'note' }],
        ['show_table', { title: 'Times', columns: ['Dish', 'Minutes'], rows: [['Lasagne', 60], ['Soup', 20]] }],
        ['show_chart', { title: 'Minutes by dish', label: 'Dish', measures: [{ name: 'Minutes' }, { name: 'Cost' }], rows: [['Lasagne', 60, 4], ['Soup', 20, 2]] }],
        ['show_html', { title: 'A page', html: '<h1>Still</h1><p>Text</p>' }],
        ['show_entities', { title: 'Found', items: [{ type: 'group', id: group.ID }] }],
        ['ask_questions', { questions: [{ question: 'Which?', options: ['A', 'B'], multiple: true, free_text: true }, { question: 'One?', options: ['X', 'Y'] }, { question: 'Why?' }] }],
        ['propose_create', { type: 'note', name: 'New one', description: '# Title\n\nText [mrql query="type = note"]', owner_id: group.ID, tags: ['fresh'], blocks: [{ type: 'table', content: { columns: ['A'], rows: [['1']] } }] }],
        ['propose_edit', { type: 'group', id: group.ID, name: 'Renamed', description: 'What we bake.' }],
        ['propose_type', { kind: 'category', id: category.ID, fields: { CustomSummary: '<b>[property path="Name"]</b>' } }],
        ['load_url', { url: 'https://example.com/a?b=c', reason: 'To read it.' }],
      ] },
      { fails: 401 });

    await page.setViewportSize(viewport);
    await page.goto(`/group?id=${group.ID}`);
    // Axe cannot run in a frame that runs no scripts, and waits for it for ever.
    const include = { include: ['#assistant-panel'], exclude: ['#assistant-log iframe'] };
    await openNewChat(page);
    await expect(page.getByTestId('assistant-suggestion')).toBeVisible();
    await panel(page).getByRole('button', { name: 'Add…' }).click();
    // The whole page: the chat is a part of it here.
    await checkA11y(viewport.width > 1200 ? undefined : include);

    await page.getByTestId('assistant-file').setInputFiles([{ name: 'a.zip', mimeType: 'application/zip', buffer: Buffer.from('PK\x03\x04') }, { name: 'a.txt', mimeType: 'text/plain', buffer: Buffer.from('Text') }]);
    await expect(page.getByTestId('assistant-attached').getByRole('alert').first()).toBeVisible();
    await addViewed(page);
    await checkA11y(include);
    await panel(page).getByRole('button', { name: 'Remove a.zip' }).click();
    await say(page, 'All of it');
    await expect(access(page)).toContainText('1 note more');
    await checkA11y({ include: ['#assistant-access'] });
    await page.keyboard.press('Escape');

    await sayWithAccess(page, 'All of it');
    await answered(page);
    await expect(cards(page)).toHaveCount(5);
    await expect(log(page)).toContainText('To read it.');
    await page.getByTestId('assistant-access-list').locator('summary').click();
    for (const summary of await log(page).locator('summary').all()) await summary.click();
    await checkA11y(include);
    await expect(log(page).locator('iframe')).toHaveAttribute('title', 'A page');

    await log(page).getByRole('button', { name: 'Save answer as note' }).click();
    await checkA11y(include);
    await log(page).getByLabel('Name of the note').press('Escape');
    await page.getByTestId('assistant-go-on').uncheck();
    for (const kind of ['url', 'questions']) await press(cards(page).and(page.locator(`[data-kind="${kind}"]`)), kind === 'url' ? 'Deny' : 'Skip');
    await expect(cards(page).and(page.locator('[data-status="skipped"]'))).toHaveCount(1);
    await say(page, 'Go on');
    await expect(page.getByTestId('assistant-ended')).toBeVisible();
    await checkA11y(include);

    await panel(page).getByRole('button', { name: 'Chats' }).click();
    await expect(page.getByTestId('assistant-chats').getByRole('listitem').first()).toBeVisible();
    await checkA11y(include);
    expect(other.ID).toBeGreaterThan(0);
  });
}
