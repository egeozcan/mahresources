import { test as base, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { CliRunner } from '../../helpers/cli-runner';
import { startServer, stopServer } from '../../fixtures/server-manager';

// `mr plugin install / check-updates / update / uninstall` against a server of
// its own: installing writes into the plugin directory, so this server gets an
// empty temporary one rather than e2e/test-plugins. The repository is local,
// reached over git's file transport, allowed by PLUGIN_GIT_SCHEMES=file.

const PLUGIN = 'cligit';

function git(repo: string, ...args: string[]): string {
  return execFileSync('git', ['-c', 'user.name=e2e', '-c', 'user.email=e2e@example.com', '-c', 'commit.gpgsign=false', ...args], {
    cwd: repo,
    env: { ...process.env, GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null' },
  }).toString().trim();
}

function publish(repo: string, version: string, capabilities: string[]): string {
  const caps = capabilities.map((c) => `"${c}"`).join(', ');
  writeFileSync(path.join(repo, 'plugin.lua'), `plugin = { name = "${PLUGIN}", version = "${version}", api_version = 1, capabilities = {${caps}} }
function init()
  mah.page("hello", function(ctx) return "<p>running ${version}</p>" end)
end
`);
  git(repo, 'add', '-A');
  git(repo, 'commit', '--quiet', '-m', `v${version}`);
  return git(repo, 'rev-parse', 'HEAD');
}

type GitCli = { cli: CliRunner; repo: string; baseURL: string };

const test = base.extend<{}, { gitCli: GitCli }>({
  gitCli: [async ({}, use) => {
    const tempDir = mkdtempSync(path.join(tmpdir(), 'mahresources-cli-git-plugin-'));
    const pluginPath = path.join(tempDir, 'plugins');
    const repo = path.join(tempDir, 'repo');
    mkdirSync(pluginPath);
    mkdirSync(repo);
    git(repo, 'init', '--quiet', '-b', 'main', '.');
    publish(repo, '1.0.0', ['pages']);
    const server = await startServer(3, { pluginPath, env: { PLUGIN_GIT_SCHEMES: 'file' } });
    const baseURL = `http://127.0.0.1:${server.port}`;
    const binaryPath = process.env.CLI_PATH || path.resolve(__dirname, '../../../mr');
    await use({ cli: new CliRunner(binaryPath, baseURL), repo, baseURL });
    await stopServer(server.proc);
    rmSync(tempDir, { recursive: true, force: true });
  }, { scope: 'worker' }],
});

test.describe.configure({ mode: 'serial' });

async function runningVersion(baseURL: string): Promise<string> {
  const res = await fetch(`${baseURL}/plugins/${PLUGIN}/hello`);
  if (!res.ok) return `HTTP ${res.status}`;
  const match = /running ([0-9.]+)/.exec(await res.text());
  return match ? match[1] : 'unknown';
}

test.describe('mr plugin install/update from git', () => {
  test('install arrives disabled, then enables', async ({ gitCli }) => {
    const { cli, repo, baseURL } = gitCli;
    const installed = cli.runOrFail('plugin', 'install', repo);
    expect(installed.stdout).toContain(`Installed ${PLUGIN} v1.0.0 (disabled)`);
    expect(await runningVersion(baseURL)).not.toMatch(/^[0-9]/);

    cli.runOrFail('plugin', 'enable', PLUGIN);
    expect(await runningVersion(baseURL)).toBe('1.0.0');

    const again = cli.run('plugin', 'install', repo);
    expect(again.exitCode).not.toBe(0);
  });

  test('check-updates reports up to date, then a new version', async ({ gitCli }) => {
    const { cli, repo } = gitCli;
    const upToDate = cli.runOrFail('plugin', 'check-updates', PLUGIN);
    expect(upToDate.stdout + upToDate.stderr).toContain(`${PLUGIN} v1.0.0: up to date`);

    publish(repo, '2.0.0', ['pages', 'kv']);
    const found = cli.runOrFail('plugin', 'check-updates');
    expect(found.stdout + found.stderr).toContain(`${PLUGIN} v1.0.0: update available: v2.0.0`);
  });

  test('an update asking for a new permission is refused until approved for its commit', async ({ gitCli }) => {
    const { cli, repo, baseURL } = gitCli;
    const commit = git(repo, 'rev-parse', 'HEAD');

    const refused = cli.run('plugin', 'update', PLUGIN);
    expect(refused.exitCode).not.toBe(0);
    expect(refused.stderr).toContain('v2.0.0 asks for more than was approved');
    const hint = /mr plugin update (\S+) --commit ([0-9a-f]{40}) --approval ([0-9a-f]{64}) --confirm-permissions/.exec(refused.stderr);
    expect(hint, refused.stderr).not.toBeNull();
    expect(hint![1]).toBe(PLUGIN);
    expect(hint![2]).toBe(commit);
    const approval = hint![3];
    expect(await runningVersion(baseURL)).toBe('1.0.0');

    const wrongCommit = cli.run('plugin', 'update', PLUGIN, '--commit', '0'.repeat(40), '--approval', approval, '--confirm-permissions');
    expect(wrongCommit.exitCode).not.toBe(0);
    const noToken = cli.run('plugin', 'update', PLUGIN, '--commit', commit, '--confirm-permissions');
    expect(noToken.exitCode).not.toBe(0);
    expect(await runningVersion(baseURL)).toBe('1.0.0');

    const approved = cli.runOrFail('plugin', 'update', PLUGIN, '--commit', commit, '--approval', approval, '--confirm-permissions');
    expect(approved.stdout).toContain(`Updated ${PLUGIN} from v1.0.0 to v2.0.0 (running).`);
    expect(await runningVersion(baseURL)).toBe('2.0.0');
  });

  test('an update with no new permissions applies without flags', async ({ gitCli }) => {
    const { cli, repo, baseURL } = gitCli;
    publish(repo, '2.1.0', ['pages', 'kv']);
    cli.runOrFail('plugin', 'check-updates', PLUGIN);
    const updated = cli.runOrFail('plugin', 'update', PLUGIN);
    expect(updated.stdout).toContain(`Updated ${PLUGIN} from v2.0.0 to v2.1.0 (running).`);
    expect(await runningVersion(baseURL)).toBe('2.1.0');

    const nothing = cli.run('plugin', 'update', PLUGIN);
    expect(nothing.exitCode).not.toBe(0);
  });

  test('uninstall refuses an enabled plugin and removes a disabled one', async ({ gitCli }) => {
    const { cli, baseURL } = gitCli;
    const refused = cli.run('plugin', 'uninstall', PLUGIN);
    expect(refused.exitCode).not.toBe(0);

    cli.runOrFail('plugin', 'disable', PLUGIN);
    const removed = cli.runOrFail('plugin', 'uninstall', PLUGIN, '--purge');
    expect(removed.stdout).toContain('Plugin uninstalled.');

    const list = JSON.parse(cli.runOrFail('plugins', 'list').stdout);
    const names = (Array.isArray(list) ? list : list?.plugins ?? []).map((p: { name: string }) => p.name);
    expect(names).not.toContain(PLUGIN);
    expect(await runningVersion(baseURL)).not.toMatch(/^[0-9]/);
  });
});
