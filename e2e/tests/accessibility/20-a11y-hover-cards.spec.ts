/**
 * Phase 6 item 3 — hover-card previews.
 *
 * Functional coverage (hover-open, focus-open, Escape-dismiss, popover-hover
 * persistence) plus a WCAG 1.4.13 (content on hover or focus) axe pass with the
 * popover open. Uses the a11y fixture so both apiClient and checkComponentA11y
 * are available.
 */
import { test, expect } from '../../fixtures/a11y.fixture';

const POPOVER = '#hovercard-popover';

test.describe('Hover-card previews', () => {
  let groupId: number;
  let groupName: string;
  let categoryId: number;

  test.beforeAll(async ({ apiClient }) => {
    const stamp = Date.now();
    const cat = await apiClient.createCategory(`HoverCard Cat ${stamp}`, 'hover', {
      CustomSummary: '<div class="hc-sum">Summary of [property path="Name"]</div>',
    });
    categoryId = cat.ID;
    groupName = `HoverCard Group ${stamp}`;
    const group = await apiClient.createGroup({ name: groupName, categoryId: cat.ID });
    groupId = group.ID;
  });

  async function gotoList(page: any) {
    await page.goto('/groups');
    await page.waitForLoadState('load');
    // Wait for the delegated listener itself, not for `window.Alpine`: that is
    // assigned *before* Alpine.start() walks the document, and setupHoverCard used to
    // run after that walk — so a hover placed here landed before any listener existed
    // and the preview never opened. Nothing retries a missed hover, so the test failed
    // outright. Measured at 8772ab96: 10 of 21 runs at --workers=1 --repeat-each=3.
    await page.waitForFunction(() => document.documentElement.dataset.hovercardReady === '1');
    // And wait for the page to stop moving. The hover-intent timer is cancelled by the
    // mouseout that a reflow under a stationary pointer produces, and Alpine's x-cloak
    // removal plus deferred shortcode content both reflow the card list after load.
    await page.waitForFunction(() => document.querySelectorAll('[x-cloak]').length === 0);
    await page.waitForTimeout(250);
  }

  function titleLink(page: any) {
    return page.locator(`.card-title a[href="/group?id=${groupId}"]`).first();
  }

  test('opens on hover and shows the entity preview', async ({ page }) => {
    await gotoList(page);
    await titleLink(page).hover();
    const pop = page.locator(POPOVER);
    await expect(pop).toBeVisible({ timeout: 5000 });
    await expect(pop).toContainText(groupName);
    // CustomSummary machinery is reused in the fragment.
    await expect(pop.locator('.hc-sum')).toContainText(`Summary of ${groupName}`);
  });

  test('opens on keyboard focus', async ({ page }) => {
    await gotoList(page);
    await titleLink(page).focus();
    await expect(page.locator(POPOVER)).toBeVisible({ timeout: 5000 });
    await expect(page.locator(POPOVER)).toContainText(groupName);
  });

  test('Escape dismisses without moving the pointer', async ({ page }) => {
    await gotoList(page);
    await titleLink(page).hover();
    await expect(page.locator(POPOVER)).toBeVisible({ timeout: 5000 });
    await page.keyboard.press('Escape');
    await expect(page.locator(POPOVER)).toBeHidden();
  });

  test('stays open while the popover itself is hovered (hoverable + persistent)', async ({ page }) => {
    await gotoList(page);
    await titleLink(page).hover();
    const pop = page.locator(POPOVER);
    await expect(pop).toBeVisible({ timeout: 5000 });
    // Move the pointer from the trigger into the popover; it must not close.
    await pop.hover();
    await page.waitForTimeout(400); // longer than CLOSE_DELAY
    await expect(pop).toBeVisible();
    // The preview's own title link is a real navigable link.
    await expect(pop.locator(`a[href="/group?id=${groupId}"]`)).toBeVisible();
  });

  test('trigger is associated with the tooltip via aria-describedby while open', async ({ page }) => {
    await gotoList(page);
    const link = titleLink(page);
    await link.hover();
    await expect(page.locator(POPOVER)).toBeVisible({ timeout: 5000 });
    await expect(link).toHaveAttribute('aria-describedby', 'hovercard-popover');
    await expect(page.locator(POPOVER)).toHaveAttribute('role', 'tooltip');
  });

  test('respects the "Show hover previews" off-switch', async ({ page }) => {
    await gotoList(page);
    // Turn the setting off via the server-backed UI-settings store.
    await page.evaluate(() => {
      (window as any).Alpine.store('savedSetting').localSettings.showHoverPreviews = false;
    });
    await titleLink(page).hover();
    // Give the hover-intent timer more than enough time; the popover must not appear.
    await page.waitForTimeout(900);
    await expect(page.locator(POPOVER)).toBeHidden();
  });

  test('a tap opens no preview when the page then moves the focus to a link', async ({ browser, baseURL }) => {
    const context = await browser.newContext({ baseURL, hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });
    const phone = await context.newPage();
    await gotoList(phone);
    // As a list does that takes a row away and puts the focus on the next one.
    await phone.evaluate((id) => {
      const button = document.createElement('button');
      button.textContent = 'Take away';
      button.style.cssText = 'position:fixed;top:50%;left:0;z-index:9999;padding:1rem';
      button.addEventListener('click', () => setTimeout(() => {
        document.querySelector<HTMLElement>(`.card-title a[href="/group?id=${id}"]`)!.focus({ preventScroll: true });
      }, 50));
      document.body.append(button);
    }, groupId);
    await phone.getByRole('button', { name: 'Take away' }).tap();
    await expect(titleLink(phone)).toBeFocused();
    await phone.waitForTimeout(900); // longer than either delay and the fetch
    await expect(phone.locator(POPOVER)).toBeHidden();
    await context.close();
  });

  test('opens next to a clamped title, not below its hidden lines', async ({ page, apiClient }) => {
    // A long unbroken name (a URL, as resource names often are) wraps to many
    // lines inside the inline title link, and .card-title clamps it to two.
    // The link's bounding box still spans every hidden line, so a popover
    // placed under that box opened hundreds of pixels below the visible title.
    // Card names are cut at 200 characters, so a narrow window makes them wrap.
    const longName = `https://example.com/${'segment-'.repeat(30)}${Date.now()}`;
    const group = await apiClient.createGroup({ name: longName, categoryId });
    await page.setViewportSize({ width: 420, height: 900 });
    await gotoList(page);
    const link = page.locator(`.card-title a[href="/group?id=${group.ID}"]`).first();
    const title = link.locator('xpath=ancestor::*[contains(concat(" ", normalize-space(@class), " "), " card-title ")][1]');
    // Scroll the title into view, not the link: the link is taller than the
    // clamped title, so scrolling it in scrolls the title's own overflow too.
    // That scroll's event arrives after the hover below, and the hover card
    // closes on scroll, which cancelled the open every time on Linux.
    await title.scrollIntoViewIfNeeded();
    const linkBox = await link.boundingBox();
    const titleBox = await title.boundingBox();
    // The premise: the link is far taller than the clamped title it sits in.
    expect(linkBox!.height).toBeGreaterThan(titleBox!.height * 2);
    // Hover the first visible line.
    await page.mouse.move(titleBox!.x + 10, titleBox!.y + 5);
    const pop = page.locator(POPOVER);
    await expect(pop).toBeVisible({ timeout: 5000 });
    const popBox = await pop.boundingBox();
    const viewport = page.viewportSize()!;
    const below = popBox!.y >= titleBox!.y + titleBox!.height;
    if (below) {
      expect(popBox!.y - (titleBox!.y + titleBox!.height)).toBeLessThanOrEqual(16);
    } else {
      // Flipped above for lack of room: its bottom sits just over the title.
      expect(titleBox!.y - (popBox!.y + popBox!.height)).toBeLessThanOrEqual(16);
    }
    expect(popBox!.y + popBox!.height).toBeLessThanOrEqual(viewport.height);
  });

  test('has no axe violations with the popover open', async ({ page, checkComponentA11y }) => {
    await gotoList(page);
    await titleLink(page).hover();
    await expect(page.locator(POPOVER)).toBeVisible({ timeout: 5000 });
    await checkComponentA11y(POPOVER);
  });
});
