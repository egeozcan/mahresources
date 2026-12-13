import AxeBuilder from '@axe-core/playwright';
import { test as base, expect, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { ServerInfo, startServer, stopServer } from '../../fixtures/server-manager';
import { acceptConfirm } from '../../helpers/confirm-dialog';

// Installing and updating a plugin from a git repository, through the manage
// page, against a server of its own: installing writes into the plugin
// directory, so this one gets an empty temporary directory rather than
// e2e/test-plugins. The repository is a local one, reached over git's file
// transport, which the server allows only because PLUGIN_GIT_SCHEMES says so.

type GitServer = ServerInfo & { baseURL: string; tempDir: string; repo: string };

const PLUGIN = 'gitdemo';

function git(repo: string, ...args: string[]): string {
  return execFileSync('git', ['-c', 'user.name=e2e', '-c', 'user.email=e2e@example.com', '-c', 'commit.gpgsign=false', ...args], {
    cwd: repo,
    env: { ...process.env, GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null' },
  }).toString().trim();
}

/** Commits a version of the plugin. Its page says which version is running. */
function publish(repo: string, version: string, capabilities: string[], initPrefix = ''): string {
  const caps = capabilities.map((c) => `"${c}"`).join(', ');
  writeFileSync(path.join(repo, 'plugin.lua'), `plugin = { name = "${PLUGIN}", version = "${version}", api_version = 1, capabilities = {${caps}} }
function init()
  ${initPrefix}
  mah.page("hello", function(ctx) return "<p data-testid='gitdemo-running'>running ${version}</p>" end)
end
`);
  git(repo, 'add', '-A');
  git(repo, 'commit', '--quiet', '-m', `v${version}`);
  return git(repo, 'rev-parse', 'HEAD');
}

const test = base.extend<{}, { gitServer: GitServer }>({
  gitServer: [async ({}, use) => {
    const tempDir = mkdtempSync(path.join(tmpdir(), 'mahresources-git-plugin-e2e-'));
    const pluginPath = path.join(tempDir, 'plugins');
    const repo = path.join(tempDir, 'repo');
    mkdirSync(pluginPath);
    mkdirSync(repo);
    git(repo, 'init', '--quiet', '-b', 'main', '.');
    publish(repo, '1.0.0', ['pages']);
    const server = await startServer(3, { pluginPath, env: { PLUGIN_GIT_SCHEMES: 'file' } });
    await use({ ...server, baseURL: `http://127.0.0.1:${server.port}`, tempDir, repo });
    await stopServer(server.proc);
    rmSync(tempDir, { recursive: true, force: true });
  }, { scope: 'worker', auto: true }],
  baseURL: async ({ gitServer }, use) => {
    await use(gitServer.baseURL);
  },
});

test.describe.configure({ mode: 'serial' });

async function openManage(page: Page) {
  await page.goto('/plugins/manage');
  await expect(page.getByTestId('plugin-git-install')).toBeVisible();
}

async function runningVersion(page: Page): Promise<string> {
  const res = await page.request.get(`/plugins/${PLUGIN}/hello`);
  if (!res.ok()) return `HTTP ${res.status()}`;
  const match = /running ([0-9.]+)/.exec(await res.text());
  return match ? match[1] : 'unknown';
}

async function checkForUpdates(page: Page) {
  await page.getByTestId(`plugin-check-updates-${PLUGIN}`).click();
  await expect(page.getByTestId(`plugin-update-${PLUGIN}`)).toBeVisible();
}

test.describe('plugins installed from git', () => {
  test('a refused install explains itself on the page', async ({ page }) => {
    await openManage(page);
    await page.getByTestId('plugin-git-url').fill('https://example.com/some/plugin.git');
    await page.getByTestId('plugin-git-install-submit').click();
    await expect(page.getByTestId('plugin-git-install-error')).toContainText('not allowed');
    await expect(page).toHaveURL(/\/plugins\/manage$/);
  });

  test('installs disabled, then enables and serves its page', async ({ page, gitServer }) => {
    await openManage(page);
    await page.getByTestId('plugin-git-url').fill(gitServer.repo);
    await page.getByTestId('plugin-git-install-submit').click();

    const card = page.getByTestId(`plugin-card-${PLUGIN}`);
    await expect(card).toBeVisible();
    await expect(page.getByTestId(`plugin-source-installed-${PLUGIN}`)).toContainText('v1.0.0');
    await expect(page.getByTestId(`plugin-source-track-${PLUGIN}`)).toContainText('branch main');
    await expect(page.getByTestId(`plugin-toggle-${PLUGIN}`)).toHaveText(/Enable/);

    await page.getByTestId(`plugin-toggle-${PLUGIN}`).click();
    await expect(page.getByTestId(`plugin-toggle-${PLUGIN}`)).toHaveText(/Disable/);
    expect(await runningVersion(page)).toBe('1.0.0');
  });

  test('an update asking for a new permission waits for approval, then goes live', async ({ page, gitServer }) => {
    publish(gitServer.repo, '2.0.0', ['pages', 'kv']);
    await openManage(page);
    await checkForUpdates(page);

    await expect(page.getByTestId(`plugin-update-badge-${PLUGIN}`)).toBeVisible();
    await expect(page.getByTestId('plugin-update-count')).toContainText('1');
    await expect(page.getByTestId(`plugin-update-permissions-${PLUGIN}`)).toBeVisible();
    await expect(page.getByTestId(`plugin-update-capability-${PLUGIN}-kv`)).toContainText('Store its own key-value data');
    // Still the old version until the operator approves.
    expect(await runningVersion(page)).toBe('1.0.0');

    const scan = await new AxeBuilder({ page }).analyze();
    expect(scan.violations).toEqual([]);

    // The API refuses the same update without the approval.
    const refused = await page.request.post('/v1/plugin/update', {
      form: { name: PLUGIN },
      headers: { Accept: 'application/json' },
    });
    expect(refused.status()).toBe(409);
    const body = await refused.json();
    expect(body.requiresPermissionApproval).toBe(true);
    expect(body.newPermissions.newCapabilities).toEqual(['kv']);

    await page.getByTestId(`plugin-update-submit-${PLUGIN}`).click();
    await expect(page.getByTestId(`plugin-source-installed-${PLUGIN}`)).toContainText('v2.0.0');
    await expect(page.getByTestId(`plugin-update-${PLUGIN}`)).toHaveCount(0);
    await expect(page.getByTestId('plugin-update-count')).toHaveCount(0);
    await expect(page.getByTestId(`plugin-toggle-${PLUGIN}`)).toHaveText(/Disable/);
    expect(await runningVersion(page)).toBe('2.0.0');
  });

  test('an update with no new permission applies on one click', async ({ page, gitServer }) => {
    publish(gitServer.repo, '3.0.0', ['pages', 'kv']);
    await openManage(page);
    await page.getByTestId('plugin-check-updates-all').click();
    await expect(page.getByTestId(`plugin-update-${PLUGIN}`)).toBeVisible();
    await expect(page.getByTestId(`plugin-update-permissions-${PLUGIN}`)).toHaveCount(0);
    await expect(page.getByTestId(`plugin-update-submit-${PLUGIN}`)).toHaveText(/Update to v3\.0\.0/);

    await page.getByTestId(`plugin-update-submit-${PLUGIN}`).click();
    await expect(page.getByTestId(`plugin-source-installed-${PLUGIN}`)).toContainText('v3.0.0');
    expect(await runningVersion(page)).toBe('3.0.0');
  });

  test('an update that fails to load is rolled back and says so', async ({ page, gitServer }) => {
    publish(gitServer.repo, '4.0.0', ['pages', 'kv'], 'error("broken release")');
    await openManage(page);
    await checkForUpdates(page);
    await page.getByTestId(`plugin-update-submit-${PLUGIN}`).click();

    await expect(page.getByTestId(`plugin-update-error-${PLUGIN}`)).toContainText('rolled back');
    await expect(page.getByTestId(`plugin-update-error-${PLUGIN}`)).toContainText('broken release');
    expect(await runningVersion(page)).toBe('3.0.0');
    await page.reload();
    await expect(page.getByTestId(`plugin-source-installed-${PLUGIN}`)).toContainText('v3.0.0');
    await expect(page.getByTestId(`plugin-toggle-${PLUGIN}`)).toHaveText(/Disable/);
  });

  test('uninstall is offered once disabled and removes the plugin', async ({ page }) => {
    await openManage(page);
    await expect(page.getByTestId(`plugin-uninstall-${PLUGIN}`)).toHaveCount(0);
    await page.getByTestId(`plugin-toggle-${PLUGIN}`).click();
    await expect(page.getByTestId(`plugin-toggle-${PLUGIN}`)).toHaveText(/Enable/);

    await page.getByTestId(`plugin-uninstall-${PLUGIN}`).click();
    expect(await acceptConfirm(page)).toContain(`Uninstall ${PLUGIN}?`);
    await expect(page.getByTestId(`plugin-card-${PLUGIN}`)).toHaveCount(0);
  });
});
