import { test, expect } from '../../fixtures/base.fixture';

/**
 * x-collapse opens with overflow: hidden and is meant to clear it once the
 * panel is open. Alpine ends the transition on a timer of the transition's
 * length and cleared the overflow only if the panel's measured height had
 * already reached its full height. The CSS transition runs on the frame clock,
 * so when a frame came late the measurement was still short and the panel kept
 * overflow: hidden for good. That made the Reference panel's a11y scan wait
 * forever on Linux CI. Slowing the page's animations makes the late frame
 * certain instead of occasional.
 */
test('an x-collapse panel clears its overflow when it opens, even when frames lag behind the timer', async ({ page }) => {
  await page.goto('/category/new');
  await page.waitForLoadState('load');
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Animation.enable');
  await cdp.send('Animation.setPlaybackRate', { playbackRate: 0.5 });

  const reference = page.getByRole('button', { name: 'Reference' });
  const panel = page.locator('#cat-template-docs-panel');
  const overflow = () => panel.evaluate((el) => (el as HTMLElement).style.overflow);

  await reference.click();
  await expect(panel).toBeVisible();
  await expect.poll(overflow).toBe('');

  // Closing clips it again, and opening again clears it again
  await reference.click();
  await expect(panel).toBeHidden();
  expect(await overflow()).toBe('hidden');
  await reference.click();
  await expect.poll(overflow).toBe('');
});
