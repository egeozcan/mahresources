import { expect, type Locator, type Page } from '@playwright/test';

/**
 * A block's card: a locator, or a block id. An index is not accepted, because the
 * card at an index changes as blocks move.
 */
export type BlockRef = Locator | number | string;

export type BlockAction = 'move-up' | 'move-down' | 'edit' | 'delete';

export function blockCard(page: Page, block: BlockRef): Locator {
  return typeof block === 'object' ? block : page.locator(`.block-card[data-block-id="${block}"]`);
}

/**
 * Open a block's action menu from its handle (a no-op when it is already open)
 * and return the menu.
 */
export async function openBlockMenu(page: Page, block: BlockRef): Promise<Locator> {
  const card = blockCard(page, block);
  const menu = card.getByRole('menu');
  if (!(await menu.isVisible())) {
    // Hover first: the handle of a block nobody is working on is clip-hidden, and
    // the pointer over the card is what draws it.
    await card.hover();
    await card.locator('[data-block-control="menu"]').click();
  }
  await expect(menu).toBeVisible();
  return menu;
}

/**
 * Do a block action the way a user does: open the block's menu from its handle,
 * then pick the item. Move up and Move down leave the menu open (so several moves
 * are one opening); this helper waits for focus to land back on the item and then
 * closes the menu, so the next call starts from a closed one. Delete opens the
 * confirm dialog, which the caller answers (acceptConfirm / dismissConfirm).
 */
export async function blockAction(page: Page, block: BlockRef, action: BlockAction): Promise<void> {
  const menu = await openBlockMenu(page, block);
  const item = menu.locator(`[role="menuitem"][data-block-control="${action}"]`);
  await item.click();
  if (action === 'move-up' || action === 'move-down') {
    // The click focuses the item at once, and the reload that follows moves the card's
    // node, which blurs the item until focus is restored a moment later. An Escape that
    // lands in that gap goes to the body, so press it until the menu closes.
    await expect(item).toBeFocused();
    await expect(async () => {
      await page.keyboard.press('Escape');
      await expect(menu).toBeHidden({ timeout: 500 });
    }).toPass({ timeout: 10_000 });
  }
}

/**
 * Start editing a widget block (table, calendar, gallery, references, spreadsheet,
 * app, plugin) the way a keyboard user does: focus its "Edit <type> block N" button
 * and press Enter. In edit mode a widget shows its view until it is worked on. A block
 * that is already being edited (one just inserted, a plugin or app block activated
 * earlier) has no button, so this does nothing for it. `ready`, when given, is waited
 * for as the sign that the edit UI is there.
 */
export async function editBlock(page: Page, block: BlockRef, ready?: Locator): Promise<void> {
  const card = blockCard(page, block);
  await expect(card).toBeVisible();
  const pill = card.locator('[data-block-edit-pill]');
  const shown = async () => (await pill.count()) > 0 && (await pill.evaluate((el) => getComputedStyle(el).display !== 'none'));
  // Right after Edit Blocks the pill's x-show may not have rendered yet. A block that is
  // already being edited never gets one, so give it a short grace period and move on.
  const deadline = Date.now() + 1500;
  let available = await shown();
  while (!available && Date.now() < deadline) {
    await page.waitForTimeout(50);
    available = await shown();
  }
  if (available) {
    await pill.focus();
    await page.keyboard.press('Enter');
    await expect(pill).toBeHidden();
  }
  if (ready) await expect(ready).toBeVisible();
}
