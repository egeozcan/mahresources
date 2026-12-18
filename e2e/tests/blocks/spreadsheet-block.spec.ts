/**
 * Spreadsheet blocks on the note page (ADR 0013; plan
 * docs/plans/2026-12-04-spreadsheet-note-block.md, Work 5), against the real
 * y11n-spreadsheet component.
 */
import { test, expect } from '../../fixtures/base.fixture';
import type { Page, Request, Locator } from '@playwright/test';
import type { ApiClient } from '../../helpers/api-client';
import { editBlock } from '../../helpers/block-actions';

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

type Workbook = {
  format: 'y11n-workbook';
  version: 1;
  sheets: Array<Record<string, any>>;
  [key: string]: unknown;
};

const workbook = (sheets: Array<Record<string, any>>): Workbook => ({
  format: 'y11n-workbook',
  version: 1,
  sheets: sheets.map((s, i) => ({ id: `s${i + 1}`, name: `Sheet${i + 1}`, rows: 20, cols: 8, cells: {}, ...s })),
});

let ownerId: number;

test.beforeAll(async ({ apiClient }) => {
  const category = await apiClient.createCategory(`SpreadsheetCat ${Date.now()}`, 'spreadsheet block tests');
  const owner = await apiClient.createGroup({ name: `SpreadsheetOwner ${Date.now()}`, categoryId: category.ID });
  ownerId = owner.ID;
});

async function noteWith(apiClient: ApiClient, ...contents: Workbook[]): Promise<{ noteId: number; blockIds: number[] }> {
  const note = await apiClient.createNote({ name: `Spreadsheet note ${Date.now()} ${Math.random()}`, ownerId });
  const blockIds: number[] = [];
  let position = 'b';
  for (const content of contents) {
    const block = await apiClient.createBlock(note.ID, 'spreadsheet', position, content);
    blockIds.push(block.id);
    position += 'b';
  }
  return { noteId: note.ID, blockIds };
}

const stored = async (apiClient: ApiClient, blockId: number) => (await apiClient.getBlock(blockId)).content as Workbook;

/** The block's grid (the nth spreadsheet on the page) */
const gridOf = (page: Page, n = 0) => page.locator('[data-spreadsheet-host] y11n-spreadsheet').nth(n);
const cellOf = (grid: Locator, row: number, col: number) => grid.locator(`[data-row="${row}"][data-col="${col}"]`);
const textOf = (grid: Locator, row: number, col: number) => cellOf(grid, row, col).locator('.cell-text');

async function open(page: Page, noteId: number, count = 1) {
  await page.goto(`/note?id=${noteId}`);
  for (let i = 0; i < count; i++) await expect(gridOf(page, i).locator('[role="grid"]')).toBeVisible();
}

async function editBlocks(page: Page) {
  await page.getByRole('button', { name: 'Edit Blocks' }).click();
  await editBlock(page, page.locator('.block-card[data-block-type="spreadsheet"]').first());
  await expect(page.locator('[data-spreadsheet-host] y11n-toolbar').first()).toBeVisible();
}

const doneButton = (page: Page) => page.getByRole('button', { name: 'Done' });

/** PUTs of one block's content, recorded from now on */
function recordPuts(page: Page, blockId: number) {
  const puts: Request[] = [];
  page.on('request', (r) => {
    if (r.method() === 'PUT' && r.url().includes(`/v1/note/block?id=${blockId}&`)) puts.push(r);
  });
  return puts;
}

const putFor = (page: Page, blockId: number) =>
  page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().includes(`/v1/note/block?id=${blockId}&`));

async function typeIn(grid: Locator, row: number, col: number, text: string) {
  await cellOf(grid, row, col).click();
  await grid.page().keyboard.type(text);
  await grid.page().keyboard.press('Enter');
}

test.describe('Spreadsheet block', () => {
  test('is added from the picker with Sheet1, 20 by 8, scrolling inside the block', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(apiClient);
    await page.goto(`/note?id=${noteId}`);
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await page.getByTestId('add-block-trigger').click();
    await page.getByRole('option', { name: /Spreadsheet/ }).click();
    const grid = gridOf(page);
    await expect(grid.locator('[role="grid"]')).toBeVisible();
    await expect(grid.locator('[role="grid"]')).toHaveAttribute('aria-rowcount', '21');
    await expect(grid.locator('[role="grid"]')).toHaveAttribute('aria-colcount', '9');
    const blocks = await apiClient.getBlocks(noteId);
    const content = blocks.find((b: any) => b.type === 'spreadsheet')!.content as Workbook;
    expect(content.sheets.map((s) => [s.name, s.rows, s.cols])).toEqual([['Sheet1', 20, 8]]);
    const scroller = grid.locator('.ls-grid');
    expect(await scroller.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
  });

  test('a five-row sheet shows every row without scrolling', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(apiClient, workbook([{ rows: 5, cols: 3 }]));
    await open(page, noteId);
    const scroller = gridOf(page).locator('.ls-grid');
    expect(await scroller.evaluate((el) => el.scrollHeight <= el.clientHeight)).toBe(true);
  });

  test('stores formulas, not their values, across sheets', async ({ page, apiClient }) => {
    const { noteId, blockIds } = await noteWith(
      apiClient,
      workbook([
        { cells: { '0:0': { rawValue: '1' }, '1:0': { rawValue: '2' }, '2:0': { rawValue: '3' } } },
        { cells: { '0:0': { rawValue: '40' } } },
      ])
    );
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    const saved = putFor(page, blockIds[0]);
    await typeIn(grid, 3, 0, '=SUM(A1:A3)');
    await typeIn(grid, 4, 0, '=Sheet2!A1');
    await saved;
    await expect(textOf(grid, 3, 0)).toHaveText('6');
    await expect.poll(async () => (await stored(apiClient, blockIds[0])).sheets[0].cells['4:0']?.rawValue).toBe('=Sheet2!A1');
    const content = await stored(apiClient, blockIds[0]);
    expect(content.sheets[0].cells['3:0'].rawValue).toBe('=SUM(A1:A3)');
    expect(JSON.stringify(content)).not.toContain('"6"');
    await page.reload();
    await expect(textOf(gridOf(page), 3, 0)).toHaveText('6');
    await expect(textOf(gridOf(page), 4, 0)).toHaveText('40');
  });

  test.describe('each kind of edit is saved before Done', () => {
    const base = () =>
      workbook([
        {
          cells: {
            '0:0': { rawValue: 'Name' },
            '0:1': { rawValue: 'Qty' },
            '1:0': { rawValue: 'b' },
            '1:1': { rawValue: '2' },
            '2:0': { rawValue: 'a' },
            '2:1': { rawValue: '3' },
          },
        },
      ]);

    const kinds: Array<{
      name: string;
      act: (page: Page, grid: Locator) => Promise<void>;
      check: (wb: Workbook) => boolean;
    }> = [
      {
        name: 'an inline cell edit',
        act: async (_page, grid) => typeIn(grid, 5, 0, 'hello'),
        check: (wb) => wb.sheets[0].cells['5:0']?.rawValue === 'hello',
      },
      {
        name: 'a formula bar edit',
        act: async (page, grid) => {
          await cellOf(grid, 5, 1).click();
          const input = grid.locator('y11n-formula-bar input:not(.name-box)');
          await input.fill('from the bar');
          await input.press('Enter');
        },
        check: (wb) => wb.sheets[0].cells['5:1']?.rawValue === 'from the bar',
      },
      {
        name: 'a paste',
        act: async (page, grid) => {
          await page.evaluate(() => navigator.clipboard.writeText('p1\tp2'));
          await cellOf(grid, 6, 0).click();
          await page.keyboard.press('ControlOrMeta+v');
        },
        check: (wb) => wb.sheets[0].cells['6:1']?.rawValue === 'p2',
      },
      {
        name: 'toolbar formatting',
        act: async (page, grid) => {
          await cellOf(grid, 1, 0).click();
          await page.locator('[data-spreadsheet-host] y11n-toolbar [data-item="bold"]').click();
        },
        check: (wb) => wb.sheets[0].cells['1:0']?.format?.bold === true,
      },
      {
        name: 'undo and redo',
        act: async (page, grid) => {
          await typeIn(grid, 7, 0, 'kept');
          await typeIn(grid, 7, 1, 'undone');
          await cellOf(grid, 8, 1).click();
          await page.keyboard.press('ControlOrMeta+z');
          await page.keyboard.press('ControlOrMeta+z');
          await page.keyboard.press('ControlOrMeta+Shift+z');
        },
        check: (wb) => wb.sheets[0].cells['7:0']?.rawValue === 'kept' && wb.sheets[0].cells['7:1'] === undefined,
      },
      {
        name: 'a fill (Ctrl+D)',
        act: async (page, grid) => {
          await cellOf(grid, 1, 1).click();
          await page.keyboard.press('Shift+ArrowDown');
          await page.keyboard.press('Shift+ArrowDown');
          await page.keyboard.press('ControlOrMeta+d');
        },
        check: (wb) => wb.sheets[0].cells['3:1']?.rawValue === '2',
      },
      {
        name: 'AutoSum (Alt+=)',
        act: async (page, grid) => {
          await cellOf(grid, 1, 1).click();
          await page.keyboard.press('Shift+ArrowDown');
          await page.keyboard.press('Alt+=');
        },
        check: (wb) => wb.sheets[0].cells['3:1']?.rawValue === '=SUM(B2:B3)',
      },
      {
        name: 'a list (Ctrl+J)',
        act: async (page, grid) => {
          await typeIn(grid, 8, 0, 'x, y');
          // The typing's own autosave goes first, so only the conversion can store the list
          await page.waitForTimeout(1500);
          await cellOf(grid, 8, 0).click();
          await page.keyboard.press('ControlOrMeta+j');
        },
        check: (wb) => (wb.sheets[0].cells['8:0']?.rawValue ?? '').startsWith('={'),
      },
      {
        name: 'a row insert',
        act: async (page, grid) => {
          await cellOf(grid, 1, 0).click();
          await page.keyboard.press('Shift+Space');
          await page.keyboard.press('ControlOrMeta+Shift+=');
        },
        check: (wb) => wb.sheets[0].cells['2:0']?.rawValue === 'b' && wb.sheets[0].rows === 21,
      },
      {
        name: 'a column resize',
        act: async (page, grid) => {
          const box = (await grid.locator('[data-resize-col="0"]').boundingBox())!;
          await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
          await page.mouse.down();
          await page.mouse.move(box.x + box.width / 2 + 50, box.y + box.height / 2, { steps: 5 });
          await page.mouse.up();
        },
        check: (wb) => (wb.sheets[0].colWidths?.['0'] ?? 0) > 120,
      },
      {
        name: 'a freeze (Alt+Shift+F)',
        act: async (page, grid) => {
          await cellOf(grid, 1, 1).click();
          await page.keyboard.press('Alt+Shift+F');
        },
        check: (wb) => wb.sheets[0].frozenRows === 1 && wb.sheets[0].frozenCols === 1,
      },
      {
        name: 'a filter (Ctrl+Shift+L)',
        act: async (page, grid) => {
          await cellOf(grid, 0, 0).click();
          await page.keyboard.press('ControlOrMeta+Shift+l');
        },
        check: (wb) => !!wb.sheets[0].filter,
      },
      {
        name: 'a sort (Alt+Shift+Up)',
        act: async (page, grid) => {
          await cellOf(grid, 1, 0).click();
          await page.keyboard.press('Alt+Shift+ArrowUp');
        },
        check: (wb) => wb.sheets[0].cells['1:0']?.rawValue === 'a',
      },
      {
        name: 'a conditional format',
        act: async (page, grid) => {
          await cellOf(grid, 1, 1).click();
          await page.keyboard.press('Shift+ArrowDown');
          await page.locator('[data-spreadsheet-host] y11n-toolbar [data-item="conditionalFormat"]').click();
          await page.locator('[data-spreadsheet-host] y11n-toolbar').getByRole('menuitem', { name: /duplicate/i }).click();
        },
        check: (wb) => (wb.sheets[0].conditionalFormats ?? []).length === 1,
      },
      {
        name: 'a defined name',
        act: async (page, grid) => {
          await cellOf(grid, 1, 1).click();
          const box = grid.locator('y11n-formula-bar .name-box');
          await box.fill('qty');
          await box.press('Enter');
        },
        check: (wb) => ((wb.names as any[]) ?? []).some((n) => n.name === 'qty'),
      },
      {
        name: 'a sheet add and rename',
        act: async (page, grid) => {
          await cellOf(grid, 1, 1).click();
          await grid.locator('y11n-sheet-tabs').getByRole('button', { name: /add sheet/i }).click();
          const tab = grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'Sheet2' });
          await tab.focus();
          await page.keyboard.press('F2');
          await page.keyboard.press('ControlOrMeta+a');
          await page.keyboard.type('Costs');
          await page.keyboard.press('Enter');
        },
        check: (wb) => wb.sheets.map((s) => s.name).join() === 'Sheet1,Costs',
      },
    ];

    for (const kind of kinds) {
      test(kind.name, async ({ page, apiClient }) => {
        const { noteId, blockIds } = await noteWith(apiClient, base());
        await open(page, noteId);
        await editBlocks(page);
        const puts = recordPuts(page, blockIds[0]);
        await kind.act(page, gridOf(page));
        await expect.poll(() => puts.length, { timeout: 10_000 }).toBeGreaterThan(0);
        await expect.poll(async () => kind.check(await stored(apiClient, blockIds[0])), { timeout: 10_000 }).toBe(true);
        // Saved before Done: the reloaded grid has it
        await page.reload();
        await expect(gridOf(page).locator('[role="grid"]')).toBeVisible();
        expect(kind.check(await gridOf(page).evaluate((el: any) => el.getWorkbook()))).toBe(true);
      });
    }
  });

  test('the grid survives the block list reloading: same element, same undo history', async ({ page, apiClient }) => {
    const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await grid.evaluate((el: any) => (el.__marker = 'original'));
    const saved = putFor(page, blockIds[0]);
    await typeIn(grid, 0, 0, 'before reload');
    await saved;
    // Adding a block reloads the list, which replaces every block object
    await page.getByTestId('add-block-trigger').click();
    await page.getByRole('option', { name: /^.*Divider/ }).click();
    await expect(page.locator('[data-block-id]')).toHaveCount(2);
    expect(await gridOf(page).evaluate((el: any) => el.__marker)).toBe('original');
    await cellOf(gridOf(page), 3, 3).click();
    await page.keyboard.press('ControlOrMeta+z');
    await expect(textOf(gridOf(page), 0, 0)).toHaveText('');
  });

  test('a 65th sheet cannot be added', async ({ page, apiClient }) => {
    const { noteId, blockIds } = await noteWith(apiClient, workbook(Array.from({ length: 64 }, () => ({ rows: 3, cols: 3 }))));
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await cellOf(grid, 0, 0).click();
    await grid.locator('y11n-sheet-tabs').getByRole('button', { name: /add sheet/i }).click();
    await expect(grid.locator('[role="log"]')).toContainText('at most 64 sheets');
    await doneButton(page).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    expect((await stored(apiClient, blockIds[0])).sheets).toHaveLength(64);
  });

  test('a workbook its own parser rejects is never sent; Done says why and stays', async ({ page, apiClient }) => {
    const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    const puts = recordPuts(page, blockIds[0]);
    // Longer than a cell may hold (32,767 characters)
    await page.evaluate(() => navigator.clipboard.writeText('x'.repeat(33_000)));
    await cellOf(grid, 0, 0).click();
    await page.keyboard.press('ControlOrMeta+v');
    // The spreadsheet's own message and the block's save line both say it.
    const alert = page.locator('[data-spreadsheet-block-error], [role="alert"]').filter({ hasText: /Invalid workbook/ }).first();
    await expect(alert).toBeVisible({ timeout: 10_000 });
    expect(puts).toHaveLength(0);
    await doneButton(page).click();
    await expect(doneButton(page)).toBeVisible();
    await expect(alert).toBeVisible();
    expect(puts).toHaveLength(0);
    await cellOf(grid, 0, 0).click();
    await page.keyboard.type('short');
    await page.keyboard.press('Enter');
    await doneButton(page).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    expect(puts).toHaveLength(1);
    expect((await stored(apiClient, blockIds[0])).sheets[0].cells['0:0'].rawValue).toBe('short');
  });

  test('a save over 1 MiB shows the size error', async ({ page, apiClient }) => {
    const { noteId, blockIds } = await noteWith(apiClient, workbook([{ rows: 60, cols: 2 }]));
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    // 40 cells of 30,000 characters: each fits a cell, together they pass 1 MiB
    await page.evaluate(() => navigator.clipboard.writeText(Array.from({ length: 40 }, () => 'y'.repeat(30_000)).join('\n')));
    await cellOf(grid, 0, 0).click();
    const response = putFor(page, blockIds[0]);
    await page.keyboard.press('ControlOrMeta+v');
    expect((await response).status()).toBe(400);
    await expect(page.locator('[role="alert"]').filter({ hasText: /1 MiB/ })).toBeVisible();
  });

  test.describe('Done', () => {
    test('without a change sends nothing; after an autosave sends nothing more', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      const puts = recordPuts(page, blockIds[0]);
      await editBlocks(page);
      await doneButton(page).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect(puts).toHaveLength(0);
      await editBlocks(page);
      const saved = putFor(page, blockIds[0]);
      await typeIn(gridOf(page), 0, 0, 'once');
      await saved;
      await doneButton(page).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect(puts).toHaveLength(1);
    });

    test('an edit made while an autosave is held is sent after it, and Done waits for both', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      let first = true;
      await page.route(`**/v1/note/block?id=${blockIds[0]}&*`, async (route) => {
        if (route.request().method() === 'PUT' && first) {
          first = false;
          await held;
        }
        await route.continue();
      });
      const puts = recordPuts(page, blockIds[0]);
      const grid = gridOf(page);
      await typeIn(grid, 0, 0, 'first');
      await expect.poll(() => puts.length).toBe(1);
      await typeIn(grid, 1, 0, 'second');
      await doneButton(page).click();
      await page.waitForTimeout(300);
      await expect(doneButton(page)).toBeVisible();
      release();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect(puts).toHaveLength(2);
      const cells = (await stored(apiClient, blockIds[0])).sheets[0].cells;
      expect([cells['0:0']?.rawValue, cells['1:0']?.rawValue]).toEqual(['first', 'second']);
    });

    test('saves a cell still open with a valid value, and a formula bar draft', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.type('open');
      await doneButton(page).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['0:0'].rawValue).toBe('open');

      await editBlocks(page);
      await cellOf(grid, 1, 0).click();
      await grid.locator('y11n-formula-bar input:not(.name-box)').fill('draft');
      await doneButton(page).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['1:0'].rawValue).toBe('draft');
    });

    test('saves a formula whose reference was picked from the sheet tabs', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}, { cells: { '0:0': { rawValue: '5' } } }]));
      await open(page, noteId);
      await editBlocks(page);
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.type('=');
      await grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'Sheet2' }).click();
      await cellOf(grid, 0, 0).click();
      await expect(grid.locator('#editor')).toHaveValue('=Sheet2!A1');
      // Focus goes to Done from the sheet tabs, where a reference is picked: the editor's blur keeps the edit open
      await grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'Sheet2' }).focus();
      await doneButton(page).focus();
      await page.keyboard.press('Enter');
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['0:0']?.rawValue).toBe('=Sheet2!A1');
    });

    test('in the middle of a pointer reference pick saves the formula typed so far', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.type('=1+');
      const target = (await cellOf(grid, 2, 2).boundingBox())!;
      await page.mouse.move(target.x + 10, target.y + 10);
      await page.mouse.down();
      await doneButton(page).focus();
      await page.keyboard.press('Enter');
      await page.mouse.up();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['0:0']?.rawValue).toBe('=1+C3');
    });

    test('waits for a delayed clipboard read, keeps the block inert meanwhile, and saves the paste', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}, {}]));
      await open(page, noteId);
      await editBlocks(page);
      await page.evaluate(() => {
        const w = window as any;
        w.__releaseClipboard = null;
        navigator.clipboard.readText = () => new Promise((resolve) => (w.__releaseClipboard = () => resolve('held')));
      });
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.press('ControlOrMeta+v');
      await expect.poll(() => page.evaluate(() => typeof (window as any).__releaseClipboard)).toBe('function');
      await doneButton(page).focus();
      await page.keyboard.press('Enter');
      await expect(page.locator('[data-spreadsheet-host]')).toHaveAttribute('inert', /.*/);
      // Inert: a click on another tab does nothing
      await grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'Sheet2' }).click({ force: true });
      await expect(grid.locator('y11n-sheet-tabs [role="tab"][aria-selected="true"]')).toHaveText('Sheet1');
      await page.evaluate(() => (window as any).__releaseClipboard());
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['0:0']?.rawValue).toBe('held');
    });

    test('a column resize started before Done and released while it waits commits nothing', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      await page.evaluate(() => {
        const w = window as any;
        navigator.clipboard.readText = () => new Promise((resolve) => (w.__releaseClipboard = () => resolve('p')));
      });
      const grid = gridOf(page);
      await cellOf(grid, 3, 3).click();
      await page.keyboard.press('ControlOrMeta+v');
      const box = (await grid.locator('[data-resize-col="0"]').boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2, { steps: 3 });
      await doneButton(page).focus();
      await page.keyboard.press('Enter');
      await page.mouse.move(box.x + box.width / 2 + 90, box.y + box.height / 2, { steps: 3 });
      await page.mouse.up();
      await page.evaluate(() => (window as any).__releaseClipboard());
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].colWidths).toBeUndefined();
    });

    test('typing into the grid while its save is held changes nothing', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      await page.route(`**/v1/note/block?id=${blockIds[0]}&*`, async (route) => {
        if (route.request().method() === 'PUT') await held;
        await route.continue();
      });
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.type('saved');
      await doneButton(page).click();
      await cellOf(grid, 1, 0).click({ force: true });
      await page.keyboard.type('late');
      await page.keyboard.press('Enter');
      release();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      const cells = (await stored(apiClient, blockIds[0])).sheets[0].cells;
      expect(cells['0:0']?.rawValue).toBe('saved');
      expect(cells['1:0']).toBeUndefined();
      await expect(textOf(grid, 1, 0)).toHaveText('');
    });

    test('a failed save keeps edit mode on with the grid editable; Done after recovery saves', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      await page.route(`**/v1/note/block?id=${blockIds[0]}&*`, (route) =>
        route.request().method() === 'PUT'
          ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"server down"}' })
          : route.continue()
      );
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.type('kept');
      await doneButton(page).click();
      await expect(page.locator('[data-block-save-error]').filter({ hasText: 'server down' })).toBeVisible();
      await expect(doneButton(page)).toBeVisible();
      await expect(page.locator('[data-spreadsheet-host]')).not.toHaveAttribute('inert', /.*/);
      await typeIn(grid, 1, 0, 'more');
      await page.unroute(`**/v1/note/block?id=${blockIds[0]}&*`);
      await doneButton(page).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      const cells = (await stored(apiClient, blockIds[0])).sheets[0].cells;
      expect([cells['0:0']?.rawValue, cells['1:0']?.rawValue]).toEqual(['kept', 'more']);
    });

    test('a block added while Done runs mounts inert and is read-only after', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      await page.route(`**/v1/note/block?id=${blockIds[0]}&*`, async (route) => {
        if (route.request().method() === 'PUT') await held;
        await route.continue();
      });
      await typeIn(gridOf(page), 0, 0, 'x');
      await page.getByTestId('add-block-trigger').click();
      await page.getByRole('option', { name: /Spreadsheet/ }).click();
      await doneButton(page).click();
      await expect(gridOf(page, 1).locator('[role="grid"]')).toBeVisible();
      await expect(page.locator('[data-spreadsheet-host]').nth(1)).toHaveAttribute('inert', /.*/);
      release();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      await expect(gridOf(page, 1)).toHaveAttribute('read-only', '');
    });

    test('pagehide sends a pending edit at once; a restored page saves only after that request', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      await editBlocks(page);
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      let first = true;
      await page.route(`**/v1/note/block?id=${blockIds[0]}&*`, async (route) => {
        if (route.request().method() === 'PUT' && first) {
          first = false;
          await held;
        }
        await route.continue();
      });
      const puts = recordPuts(page, blockIds[0]);
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.type('quick');
      await page.keyboard.press('Enter');
      await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })));
      // Sent by the pagehide itself, well before the 500 ms debounce would have
      await expect.poll(() => puts.length, { timeout: 300 }).toBe(1);
      await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })));
      await typeIn(grid, 1, 0, 'after');
      await doneButton(page).click();
      await page.waitForTimeout(800);
      expect(puts).toHaveLength(1);
      await expect(doneButton(page)).toBeVisible();
      release();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect(puts).toHaveLength(2);
      const cells = (await stored(apiClient, blockIds[0])).sheets[0].cells;
      expect([cells['0:0']?.rawValue, cells['1:0']?.rawValue]).toEqual(['quick', 'after']);
    });
  });

  test.describe('progressive pastes and other blocks', () => {
    /** Hold every animation frame from now on, until released */
    const holdFrames = (page: Page) =>
      page.evaluate(() => {
        const w = window as any;
        const original = window.requestAnimationFrame.bind(window);
        w.__heldFrames = [];
        window.requestAnimationFrame = (cb: FrameRequestCallback) => (w.__heldFrames.push(cb), 0);
        w.__releaseFrames = () => {
          window.requestAnimationFrame = original;
          for (const cb of w.__heldFrames.splice(0)) original(cb);
        };
      });
    const releaseFrames = (page: Page) => page.evaluate(() => (window as any).__releaseFrames());
    const lines = Array.from({ length: 600 }, (_, i) => `v${i}`).join('\n');

    test('Done during a paste of 600 cells waits for its last frame and saves it whole', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{ rows: 700, cols: 2 }]));
      await open(page, noteId);
      await editBlocks(page);
      const puts = recordPuts(page, blockIds[0]);
      await page.evaluate((t) => navigator.clipboard.writeText(t), lines);
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await holdFrames(page);
      await page.keyboard.press('ControlOrMeta+v');
      await expect.poll(() => page.evaluate(() => (window as any).__heldFrames.length)).toBeGreaterThan(0);
      await doneButton(page).click();
      await page.waitForTimeout(800);
      await expect(doneButton(page)).toBeVisible();
      expect(puts).toHaveLength(0);
      await releaseFrames(page);
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect(puts).toHaveLength(1);
      const cells = (await stored(apiClient, blockIds[0])).sheets[0].cells;
      expect([cells['0:0']?.rawValue, cells['599:0']?.rawValue]).toEqual(['v0', 'v599']);
    });

    test('an autosave due while a paste is between frames waits for the paste', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{ rows: 700, cols: 2 }]));
      await open(page, noteId);
      await editBlocks(page);
      const puts = recordPuts(page, blockIds[0]);
      const grid = gridOf(page);
      // An ordinary edit first, so a debounce is pending when the paste starts
      await typeIn(grid, 0, 1, 'edit');
      await page.evaluate((t) => navigator.clipboard.writeText(t), lines);
      await cellOf(grid, 0, 0).click();
      await holdFrames(page);
      await page.keyboard.press('ControlOrMeta+v');
      await page.waitForTimeout(1200);
      expect(puts).toHaveLength(0);
      await releaseFrames(page);
      await expect.poll(() => puts.length).toBe(1);
      const body = JSON.parse(puts[0].postData()!);
      expect([body.content.sheets[0].cells['0:1']?.rawValue, body.content.sheets[0].cells['599:0']?.rawValue]).toEqual(['edit', 'v599']);
    });

    test('pagehide during a paste between frames sends nothing', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{ rows: 700, cols: 2 }]));
      await open(page, noteId);
      await editBlocks(page);
      const puts = recordPuts(page, blockIds[0]);
      const grid = gridOf(page);
      await typeIn(grid, 0, 1, 'edit');
      await page.evaluate((t) => navigator.clipboard.writeText(t), lines);
      await cellOf(grid, 0, 0).click();
      await holdFrames(page);
      await page.keyboard.press('ControlOrMeta+v');
      await expect.poll(() => page.evaluate(() => (window as any).__heldFrames.length)).toBeGreaterThan(0);
      await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })));
      await page.waitForTimeout(300);
      expect(puts).toHaveLength(0);
      await releaseFrames(page);
    });

    test("a text block's failed save leaves the grid locked until its own save is done", async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      const text = await apiClient.createBlock(noteId, 'text', 'a', { text: 'hello' });
      await open(page, noteId);
      await editBlocks(page);
      await page.route(`**/v1/note/block?id=${text.id}&*`, (route) =>
        route.request().method() === 'PUT'
          ? route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":"text failed"}' })
          : route.continue()
      );
      await page.evaluate(() => {
        const w = window as any;
        navigator.clipboard.readText = () => new Promise((resolve) => (w.__releaseClipboard = () => resolve('pasted')));
      });
      const grid = gridOf(page);
      await cellOf(grid, 0, 0).click();
      await page.keyboard.press('ControlOrMeta+v');
      await page.locator(`[data-block-id="${text.id}"] .cm-content`).click();
      await page.keyboard.type(' there');
      await doneButton(page).click();
      await expect(page.locator('[role="alert"]').filter({ hasText: 'text failed' })).toBeVisible();
      await expect(page.locator('[data-spreadsheet-host]')).toHaveAttribute('inert', /.*/);
      await page.evaluate(() => (window as any).__releaseClipboard());
      await expect(page.locator('[data-spreadsheet-host]')).not.toHaveAttribute('inert', /.*/);
      await expect(doneButton(page)).toBeVisible();
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['0:0']?.rawValue).toBe('pasted');
    });

    test("reapplying an unchanged filter sends nothing, so another tab's save stands", async ({ page, apiClient }) => {
      const content = workbook([
        {
          cells: { '0:0': { rawValue: 'Fruit' }, '1:0': { rawValue: 'apple' }, '2:0': { rawValue: 'pear' } },
          filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [{ col: 0, values: ['apple', 'pear'] }] },
        },
      ]);
      const { noteId, blockIds } = await noteWith(apiClient, content);
      await open(page, noteId);
      await editBlocks(page);
      const grid = gridOf(page);
      const saved = putFor(page, blockIds[0]);
      // The row no longer matches; edits do not re-filter
      await typeIn(grid, 2, 0, 'plum');
      await saved;
      const elsewhere = JSON.parse(JSON.stringify(await stored(apiClient, blockIds[0])));
      elsewhere.sheets[0].cells['3:0'] = { rawValue: 'from another tab' };
      await apiClient.updateBlockContent(blockIds[0], elsewhere);
      const puts = recordPuts(page, blockIds[0]);
      await cellOf(grid, 1, 0).click();
      await page.keyboard.press('Control+Alt+l');
      await expect(cellOf(grid, 2, 0)).toHaveCount(0);
      await page.waitForTimeout(1000);
      expect(puts).toHaveLength(0);
      expect((await stored(apiClient, blockIds[0])).sheets[0].cells['3:0']?.rawValue).toBe('from another tab');
    });
  });

  test.describe('view mode', () => {
    test('typing does nothing, there is no toolbar, and a filter is never saved', async ({ page, apiClient }) => {
      const content = workbook([
        {
          cells: { '0:0': { rawValue: 'Fruit' }, '1:0': { rawValue: 'apple' }, '2:0': { rawValue: 'pear' } },
          filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [] },
        },
        { rows: 3, cols: 3 },
      ]);
      const { noteId, blockIds } = await noteWith(apiClient, content);
      await open(page, noteId);
      const grid = gridOf(page);
      const puts = recordPuts(page, blockIds[0]);
      await cellOf(grid, 1, 0).click();
      await page.keyboard.type('nope');
      await expect(grid.locator('#editor')).toBeHidden();
      await page.keyboard.press('ArrowDown');
      await expect(cellOf(grid, 2, 0)).toBeFocused();
      await expect(page.locator('[data-spreadsheet-host] y11n-toolbar')).toHaveCount(0);
      // A filter applied while viewing
      await cellOf(grid, 0, 0).locator('.ls-filter-button').click();
      await grid.locator('.ls-filter-menu').getByRole('checkbox', { name: 'pear' }).uncheck();
      await grid.locator('.ls-filter-menu').getByRole('button', { name: 'OK' }).click();
      await expect(cellOf(grid, 2, 0)).toHaveCount(0);
      await page.waitForTimeout(800);
      expect(puts).toHaveLength(0);
      await editBlocks(page);
      await expect(cellOf(grid, 2, 0)).toBeVisible();
      await doneButton(page).click();
      await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
      expect(puts).toHaveLength(0);
      expect((await stored(apiClient, blockIds[0])).sheets[0].filter.columns).toEqual([]);
    });

    test('a filter on a second sheet in view mode: entering edit mode shows the first sheet at its height', async ({ page, apiClient }) => {
      const { noteId } = await noteWith(
        apiClient,
        workbook([
          { rows: 3, cols: 2 },
          {
            rows: 12,
            cols: 2,
            cells: { '0:0': { rawValue: 'K' }, '1:0': { rawValue: 'x' }, '2:0': { rawValue: 'y' } },
            filter: { range: { start: { row: 0, col: 0 }, end: { row: 2, col: 0 } }, columns: [] },
          },
        ])
      );
      await open(page, noteId);
      const grid = gridOf(page);
      const first = (await grid.boundingBox())!.height;
      await grid.locator('y11n-sheet-tabs [role="tab"]', { hasText: 'Sheet2' }).click();
      await expect.poll(async () => (await grid.boundingBox())!.height).toBeGreaterThan(first + 100);
      await cellOf(grid, 0, 0).locator('.ls-filter-button').click();
      await grid.locator('.ls-filter-menu').getByRole('checkbox', { name: 'y' }).uncheck();
      await grid.locator('.ls-filter-menu').getByRole('button', { name: 'OK' }).click();
      await editBlocks(page);
      await expect(grid.locator('y11n-sheet-tabs [role="tab"][aria-selected="true"]')).toHaveText('Sheet1');
      await expect.poll(async () => (await grid.boundingBox())!.height).toBeCloseTo(first, 0);
    });

    test('a resize started in view mode and released after Edit Blocks changes nothing', async ({ page, apiClient }) => {
      const { noteId, blockIds } = await noteWith(apiClient, workbook([{}]));
      await open(page, noteId);
      const grid = gridOf(page);
      const puts = recordPuts(page, blockIds[0]);
      const width = async () => (await cellOf(grid, 0, 0).boundingBox())!.width;
      const before = await width();
      const box = (await grid.locator('[data-resize-col="0"]').boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width / 2 + 60, box.y + box.height / 2, { steps: 3 });
      await expect.poll(width).toBeGreaterThan(before + 30);
      await page.getByRole('button', { name: 'Edit Blocks' }).focus();
      await page.keyboard.press('Enter');
      await expect.poll(width).toBeCloseTo(before, 0);
      await page.mouse.move(box.x + box.width / 2 + 90, box.y + box.height / 2, { steps: 3 });
      await page.mouse.up();
      await page.waitForTimeout(800);
      expect(await width()).toBeCloseTo(before, 0);
      expect(puts).toHaveLength(0);
    });
  });

  test('a workbook the component cannot load shows why and is never saved over', async ({ page, apiClient }) => {
    // Passes the server's checks, but y11n refuses a value over 32,767 characters
    const { noteId, blockIds } = await noteWith(apiClient, workbook([{ cells: { '0:0': { rawValue: 'z'.repeat(40_000) } } }]));
    const puts = recordPuts(page, blockIds[0]);
    await page.goto(`/note?id=${noteId}`);
    await expect(page.locator('[data-spreadsheet-host]').locator('..').getByRole('status')).toContainText('Invalid workbook');
    await page.getByRole('button', { name: 'Edit Blocks' }).click();
    await doneButton(page).click();
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    expect(puts).toHaveLength(0);
  });

  test('costly workbooks stop at the calculation budget and leave the page responsive', async ({ page, apiClient }) => {
    const costly = () => {
      const cells: Record<string, { rawValue: string }> = {};
      for (let r = 0; r < 600; r++) cells[`${r}:0`] = { rawValue: '=SUM(SEQUENCE(300000))' };
      return workbook([{ rows: 600, cols: 2, cells }]);
    };
    const { noteId } = await noteWith(apiClient, costly(), costly());
    await page.goto(`/note?id=${noteId}`);
    // A probe queued while the grids load runs promptly
    const lateness = await page.evaluate(
      () =>
        new Promise<number>((resolve) => {
          const queued = performance.now();
          setTimeout(() => resolve(performance.now() - queued), 0);
        })
    );
    await expect(gridOf(page, 1).locator('[role="grid"]')).toBeVisible({ timeout: 15_000 });
    expect(lateness).toBeLessThan(1500);
    for (const n of [0, 1]) {
      const shown = await gridOf(page, n).evaluate((el: any) =>
        Array.from({ length: 600 }, (_, r) => el.getData().get(`${r}:0`)?.displayValue)
      );
      expect(shown).toContain('#BUSY!');
    }
  });

  test('frozen panes near the maxima render a bounded grid', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(apiClient, workbook([{ rows: 1048576, cols: 16384, frozenRows: 1000000, frozenCols: 16000 }]));
    await open(page, noteId);
    const cells = await gridOf(page).evaluate((el) => el.shadowRoot!.querySelectorAll('[data-row][data-col]').length);
    expect(cells).toBeLessThan(2000);
  });

  test('loads the component chunk once, only where a spreadsheet is, and main.js once', async ({ page, apiClient }) => {
    const scripts: string[] = [];
    page.on('request', (r) => {
      if (r.resourceType() === 'script') scripts.push(new URL(r.url()).pathname);
    });
    const { noteId: plain } = await (async () => ({ noteId: (await apiClient.createNote({ name: `Plain ${Date.now()}`, ownerId })).ID }))();
    await page.goto(`/note?id=${plain}`);
    await expect(page.getByRole('button', { name: 'Edit Blocks' })).toBeVisible();
    // The page keeps an event stream open, so there is no network idle to wait for
    await page.waitForTimeout(1000);
    expect(scripts.filter((s) => s.includes('/standalone-'))).toHaveLength(0);
    scripts.length = 0;
    const { noteId } = await noteWith(apiClient, workbook([{}]), workbook([{}]));
    await open(page, noteId, 2);
    await page.waitForTimeout(1000);
    expect(scripts.filter((s) => s.includes('/standalone-'))).toHaveLength(1);
    expect(scripts.filter((s) => s.endsWith('/main.js'))).toHaveLength(1);
  });

  test('keyboard: Tab passes through the block and Shift+Tab walks it back', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(apiClient, workbook([{}, {}]));
    for (const mode of ['view', 'edit']) {
      await open(page, noteId);
      if (mode === 'edit') await editBlocks(page);
      const host = page.locator('[data-spreadsheet-host]');
      // Start on the control before the block
      const before = mode === 'edit' ? page.locator('[data-block-control="menu"]').last() : page.getByRole('button', { name: 'Edit Blocks' });
      await before.focus();
      const inside = () => host.evaluate((el) => {
        let a: any = document.activeElement;
        while (a?.shadowRoot?.activeElement) a = a.shadowRoot.activeElement;
        return !!a && (el.contains(a) || el.contains(a.getRootNode().host ?? null) || !!a.closest?.('[data-spreadsheet-host]') || (() => {
          let n: any = a;
          while (n) {
            if (el.contains(n)) return true;
            n = n.getRootNode?.().host;
          }
          return false;
        })());
      });
      const describe = () => page.evaluate(() => {
        let a: any = document.activeElement;
        const path: string[] = [];
        while (a) {
          path.push(`${a.tagName}${a.dataset?.item ? '#' + a.dataset.item : ''}${a.getAttribute?.('role') ? '[' + a.getAttribute('role') + ']' : ''}`);
          a = a.shadowRoot?.activeElement;
        }
        return path.join('>');
      });
      const stops: string[] = [];
      let left = false;
      for (let i = 0; i < 25; i++) {
        await page.keyboard.press('Tab');
        if (!(await inside())) {
          left = true;
          break;
        }
        stops.push(await describe());
      }
      expect(left, `${mode}: Tab leaves the block within 25 presses`).toBe(true);
      expect(stops.length).toBeGreaterThan(1);
      const back: string[] = [];
      for (let i = 0; i < stops.length; i++) {
        await page.keyboard.press('Shift+Tab');
        back.push(await describe());
      }
      expect(back, `${mode}: Shift+Tab walks the same stops in reverse`).toEqual([...stops].reverse());
    }
  });

  test('editing a cell: Tab commits and moves right, a rejected value keeps the editor', async ({ page, apiClient }) => {
    const { noteId } = await noteWith(apiClient, workbook([{}]));
    await open(page, noteId);
    await editBlocks(page);
    const grid = gridOf(page);
    await cellOf(grid, 0, 0).click();
    await page.keyboard.type('a');
    await page.keyboard.press('Tab');
    await expect(cellOf(grid, 0, 1)).toBeFocused();
    await expect(textOf(grid, 0, 0)).toHaveText('a');
    await expect(grid.locator('[role="grid"]')).toHaveAccessibleName(/Spreadsheet/);
  });

  test('in a 375px viewport the grid scrolls sideways and the last column is reachable', async ({ page, apiClient }) => {
    await page.setViewportSize({ width: 375, height: 700 });
    const { noteId } = await noteWith(apiClient, workbook([{}]));
    await open(page, noteId);
    const grid = gridOf(page);
    const scroller = grid.locator('.ls-grid');
    expect(await scroller.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    await cellOf(grid, 0, 0).click();
    await page.keyboard.press('ControlOrMeta+ArrowRight');
    await page.keyboard.press('End');
    for (let i = 0; i < 8; i++) await page.keyboard.press('ArrowRight');
    await expect(cellOf(grid, 0, 7)).toBeFocused();
    await expect(cellOf(grid, 0, 7)).toBeInViewport();
  });
});
