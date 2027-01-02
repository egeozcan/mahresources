import { FakeAI, photo, test, expect } from '../../fixtures/agent.fixture';
import {
  Elsewhere, access, addViewed, answered, box, cards, log, offerAssistant, openChat, openNewChat, panel, press, say, sayWithAccess, script, told, trigger,
} from '../../fixtures/assistant.fixture';

// The chat with the assistant (docs/architecture/assistant.md) against a provider in this
// process. What it may read, by account and kind of access, is tested over HTTP in
// server/api_tests/assistant_test.go.

let ai: FakeAI;
test.beforeAll(async () => { ai = await FakeAI.start(); });
test.afterAll(async () => { await ai.stop(); });
test.beforeEach(async ({ request, baseURL }) => {
  ai.reset();
  await offerAssistant(request, baseURL!, ai);
});

const unique = (name: string) => `${name} ${Date.now()}-${Math.floor(Math.random() * 1e4)}`;
type Api = import('../../helpers/api-client').ApiClient;

async function kitchen(apiClient: Api) {
  const category = await apiClient.createCategory(unique('Kitchen things'));
  const name = unique('Recipes');
  const group = await apiClient.createGroup({ name, categoryId: category.ID, description: 'What we cook.' });
  const linked = await apiClient.createNote({ name: unique('Shopping list'), groups: [group.ID] });
  await apiClient.createNote({ name: unique('Lasagne'), ownerId: group.ID, description: 'Bake it for an hour.' });
  await apiClient.createNote({ name: unique('Soup'), ownerId: group.ID });
  return { category, group, name, linked };
}

test.describe('what it can read', () => {
  test('nothing goes along unasked, and the access window says what would', async ({ page, apiClient }) => {
    const { group, name } = await kitchen(apiClient);
    script(ai, { text: 'Hello.' }, { text: 'Two recipes.' });
    await page.goto(`/group?id=${group.ID}`);
    await openNewChat(page);

    const suggestion = page.getByTestId('assistant-suggestion');
    await expect(suggestion).toContainText(`You are viewing ${name}`);
    await say(page, 'Hi');
    await answered(page);
    expect(told(ai)).not.toContain(name);

    await addViewed(page);
    await expect(suggestion).toBeHidden();
    await say(page, 'Which recipes are there?');
    await expect(access(page)).toBeVisible();
    await expect(access(page)).toContainText('The group and all that is in it: 1 group and 2 notes.');
    await expect(access(page)).toContainText('your own model, fake at 127.0.0.1');
    await expect(page.getByTestId('assistant-access-sum')).toHaveText('New for this chat: 1 group and 2 notes.');
    await access(page).getByRole('checkbox').check();
    await expect(page.getByTestId('assistant-access-sum')).toHaveText('New for this chat: 1 group and 3 notes.');

    // Left, the message waits, and nothing was sent.
    await page.keyboard.press('Escape');
    await expect(access(page)).toBeHidden();
    await expect(box(page)).toHaveValue('Which recipes are there?');
    await expect(box(page)).toBeFocused();
    await expect(panel(page)).toBeVisible();
    expect(ai.requests).toHaveLength(1);

    await sayWithAccess(page, 'Which recipes are there?');
    await answered(page);
    await expect(log(page)).toContainText('Two recipes.');
    expect(told(ai)).toContain(name);
    await expect(log(page).getByRole('link', { name })).toBeVisible();

    await page.getByTestId('assistant-access-list').locator('summary').click();
    await panel(page).getByRole('button', { name: `Remove ${name} from the chat` }).click();
    await expect(page.getByTestId('assistant-access-list')).toBeHidden();
    await expect(suggestion).toBeVisible();
  });

  test('items are added by the picker, all with a tag as well', async ({ page, apiClient }) => {
    const { category } = await kitchen(apiClient);
    const tag = await apiClient.createTag(unique('nature'));
    const wood = await apiClient.createGroup({ name: unique('Wood'), categoryId: category.ID, tags: [tag.ID] });
    await apiClient.createNote({ name: unique('Secret of the wood'), ownerId: wood.ID });
    await page.goto('/notes');
    await openNewChat(page);
    await expect(page.getByTestId('assistant-suggestion')).toBeHidden();
    await panel(page).getByRole('button', { name: 'Add…' }).click();
    await panel(page).getByRole('button', { name: 'All with a tag' }).click();
    const picker = page.locator('[aria-labelledby="entity-picker-title"]');
    await picker.getByRole('textbox', { name: 'Name', exact: true }).fill(tag.Name);
    await picker.getByRole('checkbox', { name: `Select ${tag.Name}` }).check();
    await picker.getByRole('button', { name: /^(Confirm|Add|Select)/ }).last().click();
    await expect(page.getByTestId('assistant-attached')).toContainText(`Tagged ${tag.Name}`);
    await say(page, 'What is this?');
    await expect(access(page)).toContainText('All that has this tag: 1 group. Of a group only the group itself, not what is in it.');
  });
});

test.describe('changes', () => {
  test('a photo of a recipe becomes a note of the recipe type, once it is allowed', async ({ page, apiClient }) => {
    const { group, name } = await kitchen(apiClient);
    const type = await apiClient.createNoteType(unique('Recipe'), 'A dish', {
      MetaSchema: JSON.stringify({ type: 'object', properties: { minutes: { type: 'integer' } } }),
    } as any);
    const dish = unique('Lasagne al forno');
    script(ai,
      { text: 'I see a recipe.', calls: [['propose_create', {
        type: 'note', name: dish, type_id: type.ID, owner_id: group.ID, metadata: { minutes: 60 }, tags: ['dinner'],
        blocks: [{ type: 'heading', content: { text: 'Method', level: 2 } }, { type: 'text', content: { text: 'Bake it **well**.' } }],
      }]] },
      { text: 'It is saved.' });
    await page.goto(`/group?id=${group.ID}`);
    await openNewChat(page);
    await page.getByTestId('assistant-file').setInputFiles(photo('recipe.png'));
    await expect(page.getByTestId('assistant-attached')).toContainText('recipe.png');
    await addViewed(page);
    await sayWithAccess(page, 'Save this');
    await answered(page);
    expect(told(ai)).toContain('data:image/');

    const card = cards(page);
    await expect(card.getByRole('heading', { name: 'Save a new note?' })).toBeVisible();
    await expect(card).toContainText(dish);
    await expect(card).toContainText('minutes');
    await expect(card).toContainText('dinner');
    await expect(card).toContainText(name);
    expect(await (await page.request.get(`/v1/notes?Name=${encodeURIComponent(dish)}`)).json()).toHaveLength(0);

    await press(card, 'Allow');
    await expect(card).toHaveAttribute('data-status', 'allowed');
    await expect(log(page)).toContainText('It is saved.');
    await expect(log(page).getByRole('img')).toHaveCount(0);
    const [note] = await (await page.request.get(`/v1/notes?Name=${encodeURIComponent(dish)}`)).json();
    expect(note).toMatchObject({ Name: dish, OwnerId: group.ID, NoteTypeId: type.ID, Meta: { minutes: 60 } });
    expect((await apiClient.getBlocks(note.ID)).map((block) => block.type)).toEqual(['heading', 'text']);
    await page.getByTestId('assistant-card-item').click();
    await expect(page.getByRole('heading', { level: 1 })).toContainText(dish);
    // It may read what it made.
    await expect(box(page)).toBeVisible();
    await expect(page.getByTestId('assistant-suggestion')).toBeHidden();
  });

  test('a quiet no is told with the next message', async ({ page, apiClient }) => {
    const { group } = await kitchen(apiClient);
    const before = (await (await page.request.get(`/v1/group?id=${group.ID}`)).json()).Description;
    script(ai, { calls: [['propose_edit', { type: 'group', id: group.ID, description: 'What nobody cooks.' }]] }, { text: 'Understood.' });
    await page.goto(`/group?id=${group.ID}`);
    await openNewChat(page);
    await addViewed(page);
    await sayWithAccess(page, 'Change it');
    await answered(page);
    const card = cards(page);
    await expect(card.locator('[data-op="delete"]')).toContainText('What we cook.');
    await expect(card.locator('[data-op="insert"]')).toContainText('What nobody cooks.');
    await page.getByTestId('assistant-go-on').uncheck();
    await expect(log(page)).toContainText('It hears of your decision with your next message.');
    await press(card, 'Deny');
    await expect(card).toHaveAttribute('data-status', 'denied');
    await expect(card.locator('[data-card-title]')).toBeFocused();
    await page.waitForTimeout(500);
    expect(ai.requests).toHaveLength(1);

    await say(page, 'And now?');
    await expect(log(page)).toContainText('Understood.');
    expect(ai.requests).toHaveLength(2);
    expect(told(ai)).toContain('did not allow');
    expect((await (await page.request.get(`/v1/group?id=${group.ID}`)).json()).Description).toBe(before);
  });

  test('a category is drafted and checked alone, and saved only when allowed', async ({ page, apiClient }) => {
    const { group, category } = await kitchen(apiClient);
    script(ai,
      { calls: [['get_type', { kind: 'category', id: category.ID }]] },
      { calls: [['check_template', { kind: 'category', id: category.ID, field: 'CustomSummary', content: '<b>[property path="Name"</b>' }]] },
      { calls: [['preview_template', { kind: 'category', id: category.ID, field: 'CustomSummary', content: '<b>[property path="Name"]</b>' }]] },
      { calls: [['propose_type', { kind: 'category', id: category.ID, fields: { CustomSummary: '<b>[property path="Name"]</b>' } }]] },
      { text: 'Done.' });
    await page.goto(`/group?id=${group.ID}`);
    await openNewChat(page);
    await addViewed(page);
    await sayWithAccess(page, 'Show the name in bold');
    await answered(page);
    expect(ai.requests).toHaveLength(4);
    const card = cards(page);
    await expect(card.getByRole('heading', { name: 'Change this category?' })).toBeVisible();
    await expect(card.locator('[data-op="insert"]')).toContainText('[property path="Name"]');
    const summary = async () => (await apiClient.getCategories()).find((c) => c.ID === category.ID)!.CustomSummary;
    expect(await summary()).toBeFalsy();
    await press(card, 'Allow');
    await expect(log(page)).toContainText('Done.');
    expect(await summary()).toBe('<b>[property path="Name"]</b>');
  });
});

test('questions are answered by choosing and in words', async ({ page }) => {
  script(ai, { text: 'First:', calls: [['ask_questions', { questions: [
    { question: 'Which dishes?', options: ['Lasagne', 'Soup', 'Pie'], multiple: true, free_text: true },
    { question: 'For how many?', options: ['Two', 'Four'] },
  ] }]] }, { text: 'Then four it is.' });
  await page.goto('/notes');
  await openNewChat(page);
  await say(page, 'Plan a dinner');
  const card = cards(page);
  const which = card.getByRole('group', { name: 'Which dishes?' });
  await which.getByRole('checkbox', { name: 'Lasagne' }).check();
  await which.getByRole('checkbox', { name: 'Pie' }).check();
  await which.getByLabel('In your own words').fill('And a salad');
  // Half an answer is still there after the list of chats, and after another page.
  await panel(page).getByRole('button', { name: 'Chats' }).click();
  await panel(page).getByRole('button', { name: 'Back' }).click();
  await expect(which.getByRole('checkbox', { name: 'Pie' })).toBeChecked();
  await page.goto('/groups');
  await expect(which.getByLabel('In your own words')).toHaveValue('And a salad');
  await card.getByRole('group', { name: 'For how many?' }).getByRole('radio', { name: 'Four' }).check();
  await press(card, 'Answer');
  await expect(log(page)).toContainText('Then four it is.');
  await expect(card).toContainText('Lasagne, Pie, And a salad');
  expect(told(ai)).toMatch(/Lasagne.*Pie.*And a salad.*Four/s);
});

test.describe('what it shows', () => {
  test('nothing in an answer asks another site for anything, and no script runs', async ({ page }) => {
    const elsewhere = await Elsewhere.start();
    try {
      const at = `http://127.0.0.1:${elsewhere.port}`;
      script(ai,
        { text: `![a](${at}/a.png) <img src="${at}/b.png"> [click](${at}/c) \n\n<script>document.title='ran'</script>\n\n[mrql query="type = note"]`,
          calls: [['show_html', { title: 'A page', html: `<style>@import url(${at}/d.css);body{background:url(${at}/e.png)}</style><h1>Still</h1><img alt="" src="${at}/f.png">
            <a href="${at}/g">go</a><script>document.querySelector('h1').textContent = 'Moved'; fetch('${at}/h')</script>` }]] },
        { text: 'There.' });
      await page.goto('/notes');
      await openNewChat(page);
      await say(page, 'Show me');
      await expect(log(page)).toContainText('There.');
      const frame = log(page).frameLocator('iframe');
      await expect(frame.getByRole('heading', { name: 'Still' })).toBeVisible();
      await expect(log(page).locator('iframe')).toHaveAttribute('sandbox', '');
      await frame.getByText('go').click();
      await expect(frame.getByRole('heading', { name: 'Still' })).toBeVisible();
      // The link says where it leads.
      await expect(log(page).getByRole('link', { name: /click/ })).toContainText('127.0.0.1');
      await expect(log(page)).toContainText('[mrql query="type = note"]');
      await expect(page).not.toHaveTitle('ran');
      await page.waitForTimeout(300);
      expect(elsewhere.asked).toEqual([]);
    } finally {
      await elsewhere.stop();
    }
  });

  test('a table sorts and downloads, a chart is drawn with its numbers', async ({ page }) => {
    const rows = [['Lasagne', 60], ['Soup', 20], ['Bread', 180]];
    script(ai, { calls: [
      ['show_table', { title: 'Times', columns: ['Dish', 'Minutes'], rows }],
      ['show_chart', { title: 'Minutes by dish', label: 'Dish', measures: [{ name: 'Minutes' }], rows }],
    ] }, { text: 'There.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Show me');
    await expect(log(page)).toContainText('There.');
    const table = log(page).locator('[data-part="table"]');
    const first = table.locator('tbody tr').first();
    await expect(first).toContainText('Lasagne');
    await table.getByRole('button', { name: 'Minutes' }).click();
    await expect(first).toContainText('Soup');
    await expect(table.getByRole('columnheader', { name: 'Minutes' })).toHaveAttribute('aria-sort', 'ascending');
    const [download] = await Promise.all([page.waitForEvent('download'), table.getByRole('button', { name: 'Download Times as CSV' }).click()]);
    expect(download.suggestedFilename()).toBe('times.csv');

    const chart = log(page).locator('[data-part="chart"]');
    await chart.scrollIntoViewIfNeeded();
    const bars = chart.locator('svg rect, svg path');
    await expect(bars.first()).toBeVisible();
    expect((await bars.first().boundingBox())!.width).toBeGreaterThan(20);
    await chart.getByText('The numbers').click();
    await expect(chart.getByRole('cell', { name: '180' })).toBeVisible();
  });

  test('an answer is saved as a note, and a page as a note app', async ({ page }) => {
    script(ai, { text: 'The **whole** answer.', calls: [
      ['show_table', { title: 'Times', columns: ['Dish', 'Minutes'], rows: [['Soup', 20]] }],
      ['show_html', { title: 'Counter', html: '<button id="b">0</button><script>b.onclick = () => { b.textContent++ }</script>' }],
    ] }, { text: 'There.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Show me');
    await expect(log(page)).toContainText('There.');

    const app = unique('Counter');
    const part = log(page).locator('[data-part="html"]');
    await part.getByRole('button', { name: 'Save Counter as a note app' }).click();
    await part.getByLabel('Name of the note').press('Escape');
    await expect(part.getByRole('button', { name: 'Save Counter as a note app' })).toBeFocused();
    await page.keyboard.press('Enter');
    await part.getByLabel('Name of the note').fill(app);
    await part.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(part.getByRole('link', { name: app })).toBeFocused();

    const whole = unique('Answer');
    await log(page).getByRole('button', { name: 'Save answer as note' }).first().click();
    await log(page).getByLabel('Name of the note').fill(whole);
    await log(page).getByRole('button', { name: 'Save', exact: true }).click();
    const link = log(page).getByRole('link', { name: whole });
    await expect(link).toBeVisible();
    const id = new URL((await link.getAttribute('href'))!, page.url()).searchParams.get('id');
    const blocks = await (await page.request.get(`/v1/note/blocks?noteId=${id}`)).json();
    expect(blocks.map((block: any) => block.type)).toContain('table');
    await part.getByRole('link', { name: app }).click();
    await expect(page.getByRole('heading', { level: 1 })).toContainText(app);
  });
});

test.describe('links', () => {
  let site: Elsewhere;
  test.beforeEach(async () => {
    site = await Elsewhere.start((request, response) => {
      if (request.url === '/away') {
        response.writeHead(302, { Location: `http://127.0.0.1:${site.port}/there` });
        response.end();
        return;
      }
      response.setHeader('Content-Type', 'text/html');
      response.end(`<title>Page ${request.url}</title><p>The secret ingredient of ${request.url} is thyme.</p>`);
    });
  });
  test.afterEach(async () => { await site.stop(); });

  test('an address is loaded once it is allowed, and a whole domain for this chat', async ({ page }) => {
    const at = `http://localhost:${site.port}`;
    script(ai,
      { calls: [['load_url', { url: `${at}/one?q=pie`, reason: 'To read the recipe.' }]] },
      { calls: [['load_url', { url: `${at}/two`, reason: 'The next page.' }]] },
      { calls: [['load_url', { url: `${at}/three`, reason: 'And the last.' }]] },
      { calls: [['load_url', { url: `${at}/away`, reason: 'One more.' }]] },
      { text: 'Thyme.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Look it up');
    await expect(cards(page)).toHaveCount(1);
    await expect(page.getByTestId('assistant-card-url')).toHaveText(`${at}/one?q=pie`);
    await expect(cards(page)).toContainText('To read the recipe.');
    expect(site.asked).toEqual([]);
    await press(cards(page), 'Allow once');
    await expect(cards(page)).toHaveCount(2);
    expect(site.asked).toEqual(['/one?q=pie']);
    await press(cards(page).nth(1), 'Allow all of localhost in this chat');
    // The third goes without a question, and the fourth leads to another domain.
    await expect(log(page)).toContainText('Thyme.');
    expect(site.asked).toEqual(['/one?q=pie', '/two', '/three', '/away']);
    expect(told(ai)).toContain('The secret ingredient of /three is thyme.');
    expect(told(ai)).toContain('sends on to another domain');

    await page.getByTestId('assistant-access-list').locator('summary').click();
    await expect(page.getByTestId('assistant-access-list')).toContainText('Links allowed to localhost');
    await panel(page).getByRole('button', { name: 'Ask again about links to localhost' }).click();
    await expect(page.getByTestId('assistant-access-list')).toBeHidden();
  });

  test('a denied domain is not asked for again', async ({ page }) => {
    const at = `http://localhost:${site.port}`;
    script(ai, { calls: [['load_url', { url: `${at}/one`, reason: 'To read it.' }]] }, { calls: [['load_url', { url: `${at}/two`, reason: 'To read it.' }]] }, { text: 'Then not.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Look it up');
    await press(cards(page), 'Deny all of localhost in this chat');
    await expect(log(page)).toContainText('Then not.');
    await expect(cards(page).filter({ has: page.locator('button:visible') })).toHaveCount(0);
    expect(site.asked).toEqual([]);
  });
});

test.describe('the window', () => {
  test('stays beside the page while one browses, with what was not sent', async ({ page, apiClient }) => {
    const { group } = await kitchen(apiClient);
    await page.setViewportSize({ width: 1400, height: 900 });
    script(ai, { text: 'Hello.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Hi');
    await answered(page);
    await box(page).fill('Half a thought');
    const beside = async () => {
      const chat = (await panel(page).boundingBox())!;
      const main = (await page.locator('main').first().boundingBox())!;
      expect(main.x + main.width).toBeLessThanOrEqual(chat.x);
    };
    await beside();
    await page.goto(`/group?id=${group.ID}`);
    await expect(box(page)).toHaveValue('Half a thought');
    await expect(log(page)).toContainText('Hello.');
    await beside();
    await page.reload();
    await expect(box(page)).toHaveValue('Half a thought');
    await expect(box(page)).not.toBeFocused();
    await panel(page).getByRole('button', { name: 'Close chat' }).click();
    await expect(panel(page)).toBeHidden();
    await expect(trigger(page)).toBeFocused();
    await page.reload();
    await expect(trigger(page)).toBeVisible();
    await expect(panel(page)).toHaveCount(0);
  });

  test('takes turns with Jobs', async ({ page }) => {
    await page.goto('/notes');
    await openChat(page);
    await page.locator('.job-panel-trigger').click();
    await expect(page.getByTestId('job-panel-drawer')).toBeVisible();
    await expect(panel(page)).toHaveCount(0);
    await page.keyboard.press('Escape');
    await openChat(page);
    await expect(page.getByTestId('job-panel-drawer')).toBeHidden();
    await page.keyboard.press('Control+Shift+KeyD');
    await expect(page.getByTestId('job-panel-drawer')).toBeVisible();
    await expect(panel(page)).toHaveCount(0);
  });

  test('leaves the page as it was where it covers it, after Jobs took its place as well', async ({ page }) => {
    await page.setViewportSize({ width: 900, height: 500 });
    await page.goto('/notes');
    const scrolls = async () => {
      await page.mouse.move(300, 300);
      await page.mouse.wheel(0, 200);
      await page.waitForTimeout(200);
      const y = await page.evaluate(() => scrollY);
      await page.evaluate(() => scrollTo(0, 0));
      return y > 0;
    };
    await page.evaluate(() => { document.querySelector('main')!.style.minHeight = '3000px'; });
    await openChat(page);
    expect(await scrolls()).toBe(false);
    await page.keyboard.press('Control+Shift+KeyD');
    await expect(panel(page)).toHaveCount(0);
    await expect(page.getByTestId('job-panel-drawer').locator(':focus')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('job-panel-drawer')).toBeHidden();
    await expect.poll(scrolls).toBe(true);
  });

  test('lies under what opens from the header', async ({ page }) => {
    await page.setViewportSize({ width: 1200, height: 700 });
    await page.goto('/notes');
    await openChat(page);
    /** Whether all of it is on top, at its corners too. */
    const onTop = (selector: string) => page.locator(selector).first().evaluate((el) => {
      const { left, right, top, bottom } = el.getBoundingClientRect();
      return [[left + 5, top + 5], [right - 5, top + 5], [(left + right) / 2, (top + bottom) / 2]]
        .every(([x, y]) => el.contains(document.elementFromPoint(x, y)));
    });
    await page.keyboard.press('Control+k');
    await expect(page.locator('.global-search [role="dialog"] input')).toBeFocused();
    expect(await onTop('.global-search [role="dialog"]')).toBe(true);
    await page.keyboard.press('Escape');
    await page.locator('.navbar-toggle').click();
    await expect(page.locator('.navbar-mobile-close')).toBeFocused();
    expect(await onTop('.navbar-mobile-close')).toBe(true);
    await page.keyboard.press('Escape');
    await expect(panel(page)).toBeVisible();
  });

  test('keeps the focus in the message when what had it goes away', async ({ page, apiClient }) => {
    const note = await apiClient.createNote({ name: unique('Soup') });
    let finish!: () => void;
    script(ai, { text: 'It begins', until: new Promise<void>((resolve) => { finish = resolve; }) }, { text: 'Done.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Write');
    await expect(page.getByTestId('assistant-live')).toContainText('It begins');
    await panel(page).getByRole('button', { name: 'Stop' }).focus();
    finish();
    await answered(page);
    await expect(box(page)).toBeFocused();

    const add = async (name: string) => {
      await panel(page).getByRole('button', { name: 'Add…' }).click();
      await panel(page).getByRole('button', { name, exact: true }).click();
    };
    await add('Note');
    const picker = page.locator('[aria-labelledby="entity-picker-title"]');
    await picker.getByRole('textbox', { name: 'Name', exact: true }).fill(note.Name);
    await picker.getByRole('checkbox', { name: `Select ${note.Name}` }).check();
    await picker.getByRole('button', { name: /^(Confirm|Add|Select)/ }).last().click();
    await expect(page.getByTestId('assistant-attached')).toContainText(note.Name);
    await expect(picker).toBeHidden();
    await page.waitForTimeout(100);
    await expect(box(page)).toBeFocused();

    const choosing = page.waitForEvent('filechooser');
    await add('File or picture');
    await (await choosing).setFiles(photo('soup.png'));
    await expect(page.getByTestId('assistant-attached')).toContainText('soup.png');
    await expect(box(page)).toBeFocused();

    // What the person does meanwhile is left alone.
    await page.route('**/v1/assistant/messages', async (route) => { await new Promise((resolve) => setTimeout(resolve, 500)); await route.continue(); });
    await sayWithAccess(page, 'Go on');
    const name = page.locator('aside.sidebar').getByRole('searchbox', { name: 'Name', exact: true });
    await name.click();
    await expect(log(page)).toContainText('Done.');
    await expect(name).toBeFocused();
  });

  test('takes only the files that are meant for it', async ({ page }) => {
    await page.goto('/tags');
    await openNewChat(page);
    const paste = (selector: string) => page.evaluate((to) => {
      const data = new DataTransfer();
      data.items.add(new File(['x'], 'pasted.txt', { type: 'text/plain' }));
      (document.activeElement as HTMLElement).blur();
      document.querySelector(to)!.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
    }, selector);
    await paste('main');
    await page.waitForTimeout(300);
    await expect(page.getByTestId('assistant-attached')).toBeHidden();
    await page.keyboard.press('Escape');
    await paste('#assistant-text');
    await expect(page.getByTestId('assistant-attached')).toContainText('pasted.txt');
  });

  test('a sent message does not come back with the Back button', async ({ page }) => {
    script(ai, { text: 'Hello.' });
    await page.goto('/notes');
    await openNewChat(page);
    await box(page).fill('Hi there');
    await page.goto('/groups');
    await expect(box(page)).toHaveValue('Hi there');
    await box(page).press('Enter');
    await answered(page);
    await page.goBack();
    await expect(log(page)).toContainText('Hello.');
    await expect(box(page)).toHaveValue('');
  });

  test('covers the page on a phone, holds the focus, and leaves with Escape', async ({ page, apiClient }) => {
    const { group, name } = await kitchen(apiClient);
    await page.setViewportSize({ width: 390, height: 780 });
    script(ai, { text: 'Hello.' });
    await page.goto(`/group?id=${group.ID}`);
    await openNewChat(page);
    const dialog = page.getByRole('dialog', { name: 'Chat' });
    await expect(dialog).toHaveAttribute('aria-modal', 'true');
    expect((await dialog.boundingBox())!.width).toBe(390);
    for (let i = 0; i < 12; i++) {
      await page.keyboard.press('Tab');
      expect(await page.evaluate(() => !!document.activeElement?.closest('#assistant-panel'))).toBe(true);
    }
    await addViewed(page);
    await say(page, 'Hi');
    await expect(access(page)).toContainText(name);
    await page.keyboard.press('Escape');
    await expect(access(page)).toBeHidden();
    await expect(dialog).toBeVisible();
    await box(page).press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(trigger(page)).toBeFocused();
    // The picker and the questions of the page itself work above it.
    await openChat(page);
    await panel(page).getByRole('button', { name: 'Add…' }).click();
    await panel(page).getByRole('button', { name: 'Note', exact: true }).click();
    const picker = page.locator('[aria-labelledby="entity-picker-title"]');
    await picker.getByRole('textbox', { name: 'Name', exact: true }).fill('Lasagne');
    await expect(picker.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('Lasagne');
    await page.keyboard.press('Escape');
    await expect(picker).toBeHidden();
    await expect(dialog).toBeVisible();
    await expect(panel(page).getByRole('button', { name: 'Add…' })).toBeFocused();
  });

  test('fits a narrow and short window, with long names', async ({ page, apiClient }) => {
    const category = await apiClient.createCategory(unique('Long'));
    const group = await apiClient.createGroup({ name: unique('L'.repeat(150)), categoryId: category.ID });
    script(ai,
      { text: `See ${'x'.repeat(200)}`, calls: [['propose_edit', { type: 'group', id: group.ID, description: 'y'.repeat(300) }]] });
    await page.setViewportSize({ width: 320, height: 256 });
    await page.goto(`/group?id=${group.ID}`);
    await openNewChat(page);
    await addViewed(page);
    await say(page, 'Look');
    const window = access(page);
    await expect(window).toBeVisible();
    const wider = (el: Element) => [el, ...el.querySelectorAll('*')]
      .filter((e) => e.scrollWidth > e.clientWidth + 1 && e.clientWidth && getComputedStyle(e).overflowX !== 'hidden' && !e.matches('.sr-only, .sr-only *, input'))
      .map((e) => `${e.tagName}.${e.className}`);
    expect(await window.evaluate(wider)).toEqual([]);
    const rows = window.getByTestId('assistant-access-row').first();
    expect((await window.getByRole('region').boundingBox())!.height).toBeGreaterThanOrEqual((await rows.boundingBox())!.height);
    await window.getByRole('button', { name: 'Add and send' }).click();
    await answered(page);
    await expect(cards(page)).toBeVisible();
    expect(await panel(page).evaluate(wider)).toEqual([]);
  });

  test('lists the chats, goes on in one and deletes one', async ({ page }) => {
    script(ai, { text: 'First answer.' }, { text: 'Second answer.' }, { text: 'Third answer.' });
    await page.goto('/notes');
    await openNewChat(page);
    const [one, two] = [unique('First'), unique('Second')];
    await say(page, one);
    await expect(log(page)).toContainText('First answer.');
    await panel(page).getByRole('button', { name: 'New chat' }).click();
    await say(page, two);
    await expect(log(page)).toContainText('Second answer.');
    await expect(log(page)).not.toContainText('First answer.');

    await panel(page).getByRole('button', { name: 'Chats' }).click();
    const list = page.getByTestId('assistant-chats');
    await expect(list.getByRole('heading', { name: 'Your chats' })).toBeFocused();
    await expect(list.getByRole('listitem').first()).toContainText(two);
    await panel(page).getByRole('button', { name: 'Back' }).click();
    await expect(panel(page).getByRole('button', { name: 'Chats' })).toBeFocused();
    await page.keyboard.press('Enter');
    await list.getByRole('button', { name: new RegExp(`^${one}`) }).click();
    await expect(log(page)).toContainText('First answer.');
    await say(page, 'Go on');
    await expect(log(page)).toContainText('Third answer.');
    expect(told(ai)).toContain('First answer.');

    await panel(page).getByRole('button', { name: 'Chats' }).click();
    await list.getByRole('button', { name: `Delete ${one}` }).click();
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click();
    await expect(list).not.toContainText(one);
    await expect(list).toContainText(two);
    await page.reload();
    await expect(box(page)).toBeVisible();
    await expect(log(page)).not.toContainText('First answer.');
  });

  test('an answer goes on while the page changes, and can be stopped', async ({ page }) => {
    let finish!: () => void;
    const until = new Promise<void>((resolve) => { finish = resolve; });
    script(ai, { text: 'It begins', until }, { text: 'Second try', until: new Promise(() => {}) }, { text: 'All of it.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Write');
    await expect(page.getByTestId('assistant-live')).toContainText('It begins');
    await page.goto('/groups');
    await expect(page.getByTestId('assistant-live')).toContainText('It begins');
    finish();
    await answered(page);
    await expect(page.getByTestId('assistant-status')).toHaveText('The assistant has answered.');

    await say(page, 'Again');
    await expect(page.getByTestId('assistant-live')).toContainText('Second try');
    await panel(page).getByRole('button', { name: 'Stop' }).click();
    await expect(page.getByTestId('assistant-ended')).toContainText('You stopped this answer.');
    await panel(page).getByRole('button', { name: 'Go on' }).click();
    await expect(log(page)).toContainText('All of it.');
  });

  test('stays at the end while it grows, unless one has scrolled away or opened something', async ({ page }) => {
    const long = Array.from({ length: 60 }, (_, i) => `Line ${i}`).join('\n\n');
    script(ai, { text: long, calls: [['show_chart', { title: 'A chart', label: 'Dish', measures: [{ name: 'Minutes' }], rows: [['Soup', 20]] }]] }, { text: 'There.' }, { text: long });
    await page.goto('/notes');
    await openNewChat(page);
    await page.getByTestId('assistant-file').setInputFiles(photo('high.png'));
    await say(page, 'Write a lot');
    await answered(page);
    const left = () => log(page).evaluate((el) => Math.round(el.scrollHeight - el.scrollTop - el.clientHeight));
    await expect.poll(left).toBeLessThan(5);
    await page.reload();
    await expect(log(page)).toContainText('There.');
    await expect(log(page).locator('[data-part="chart"] svg rect, [data-part="chart"] svg path').first()).toBeVisible();
    await expect.poll(left).toBeLessThan(5);
    // Opened at the end, the numbers are where they were opened.
    const numbers = log(page).getByText('The numbers');
    const before = (await numbers.boundingBox())!.y;
    await numbers.click();
    await expect(log(page).getByRole('cell', { name: '20' })).toBeVisible();
    expect(Math.abs((await numbers.boundingBox())!.y - before)).toBeLessThan(5);
    await log(page).evaluate((el) => { el.scrollTop = 100; });
    await page.waitForTimeout(200);
    await box(page).fill('Draft');
    expect(await log(page).evaluate((el) => el.scrollTop)).toBe(100);
  });

  test('says what went wrong, and tries again', async ({ page }) => {
    script(ai, { fails: 401 }, { text: 'Now it works.' });
    await page.goto('/notes');
    await openNewChat(page);
    await say(page, 'Hi');
    await expect(page.getByTestId('assistant-ended')).toBeVisible();
    await expect(log(page)).not.toContainText('broken on purpose');
    await panel(page).getByRole('button', { name: 'Try again' }).click();
    await expect(log(page)).toContainText('Now it works.');
  });

  test('is not there while the assistant is off', async ({ page, request, baseURL }) => {
    await request.put(`${baseURL}/v1/admin/settings`, { data: { values: { ai_assistant_provider: 'off' } } });
    await page.goto('/notes');
    await expect(page.locator('.job-panel-trigger')).toBeVisible();
    await expect(trigger(page)).toHaveCount(0);
  });
});
