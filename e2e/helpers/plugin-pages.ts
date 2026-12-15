import type { ApiClient } from './api-client';

/**
 * Plugins the structured plugin page specs enable. Together they list well over
 * 12 entries in the Plugins dropdown (test-pages 6, test-pages-lite 2,
 * test-banner 3, ketchup 1, project-management 1, location-history 1,
 * fal-ai 1), so the filter renders. Generated documentation is not counted.
 */
export const NAV_PLUGINS = [
  'test-pages',
  'test-pages-lite',
  'test-banner',
  'ketchup',
  'project-management',
  'location-history',
  'fal-ai',
];

export const TEST_PAGES_ENTRIES = [
  { title: 'Overview', url: '/plugins/test-pages' },
  { title: 'Legacy', url: '/plugins/test-pages/legacy' },
  { title: `Beta Quote' "<b>`, url: '/plugins/test-pages/beta' },
  { title: 'Alpha', url: '/plugins/test-pages/alpha' },
  { title: 'Reports', url: '/plugins/test-pages/reports' },
  { title: 'Monthly reports', url: '/plugins/test-pages/reports/monthly' },
];

export interface PluginStateSnapshot {
  enabled: Record<string, boolean>;
}

async function snapshot(apiClient: ApiClient): Promise<PluginStateSnapshot> {
  const plugins = await apiClient.getPlugins();
  const enabled: Record<string, boolean> = {};
  for (const p of plugins) enabled[p.name] = !!p.enabled;
  return { enabled };
}

/**
 * Enables the named plugins (test-banner needs its required setting first) and
 * returns the enabled-state they had before, for restorePlugins.
 */
export async function enablePlugins(apiClient: ApiClient, names: string[]): Promise<PluginStateSnapshot> {
  const before = await snapshot(apiClient);
  for (const name of names) {
    if (name === 'test-banner') {
      await apiClient.savePluginSettings('test-banner', {
        banner_text: 'Plugin Banner Active',
        api_key: 'test-key-123',
        show_banner: true,
        mode: 'simple',
        count: 5,
      });
    }
    if (!before.enabled[name]) await apiClient.enablePlugin(name);
  }
  return before;
}

/** Puts every plugin back to the enabled-state in the snapshot. */
export async function restorePlugins(apiClient: ApiClient, before: PluginStateSnapshot | undefined): Promise<void> {
  if (!before) return;
  const now = await snapshot(apiClient);
  for (const [name, wasEnabled] of Object.entries(before.enabled)) {
    if (now.enabled[name] && !wasEnabled) {
      try {
        await apiClient.disablePlugin(name);
      } catch {
        // A plugin another one depends on is disabled in a later pass.
      }
    }
  }
}
