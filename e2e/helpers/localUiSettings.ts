import type { Page } from '@playwright/test';

/**
 * Keeps this page's UI-setting writes (the header Settings menu) out of the server. UI settings
 * are stored per account, and every E2E worker signs in as the same account, so a spec that
 * turns "Single-key viewer shortcuts" off would otherwise turn it off for pages other workers
 * load at the same moment. The page still applies the change; only the PUT is answered locally.
 */
export async function keepUiSettingsLocal(page: Page): Promise<void> {
  await page.route('**/v1/account/settings/uiSettings', (route) =>
    route.request().method() === 'PUT'
      ? route.fulfill({ status: 200, contentType: 'application/json', body: '{}' })
      : route.continue(),
  );
}
