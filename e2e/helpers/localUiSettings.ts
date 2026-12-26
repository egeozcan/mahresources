import type { Page } from '@playwright/test';

/**
 * Keeps this page's UI-setting writes (the header Settings menu) out of the server. UI settings
 * are stored per account, and every E2E worker signs in as the same account, so a spec that
 * turns "Single-key viewer shortcuts" off would otherwise turn it off for pages other workers
 * load at the same moment. The page still applies the change; only the PUT is answered locally.
 * It is answered inside the page and not with page.route: an unsaved setting is sent once more
 * as the page closes, and by then a route no longer catches it.
 */
export async function keepUiSettingsLocal(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const realFetch = window.fetch;
    window.fetch = function (input, init) {
      if (init?.method === 'PUT' && String(input).endsWith('/v1/account/settings/uiSettings')) {
        return Promise.resolve(new Response('{}', { headers: { 'Content-Type': 'application/json' } }));
      }
      return realFetch.call(window, input, init);
    };
  });
}
