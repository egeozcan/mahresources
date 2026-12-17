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
    await expect(item).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
  }
}
