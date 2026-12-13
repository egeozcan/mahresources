/**
 * Per-worker ephemeral server management.
 *
 * Each Playwright worker starts its own mahresources server, eliminating
 * all cross-worker database contention.
 *
 * SQLite mode (default): each worker gets its own ephemeral SQLite database —
 * a per-PID file under /tmp in WAL mode (see MemoryDB in
 * application_context/context.go), not an in-memory one, despite `-memory-db`.
 * Postgres mode (PG_DSN env var set): each worker creates its own database
 * in the shared Postgres testcontainer and starts a server against it.
 */
import { spawn, ChildProcess, execSync } from 'child_process';
import * as net from 'net';
import * as path from 'path';
import * as fs from 'fs';

const PROJECT_ROOT = path.resolve(__dirname, '../..');
const SERVER_BINARY = path.join(PROJECT_ROOT, 'mahresources');

export interface ServerDatabase {
  type: 'sqlite' | 'postgres';
  /** Empty only for the default server-managed ephemeral SQLite database. */
  dsn: string;
}

export interface ServerInfo {
  port: number;
  sharePort: number;
  /** null when using an external server (BASE_URL env var) */
  proc: ChildProcess | null;
  /** Present for servers started by this harness; absent for external BASE_URL servers. */
  database?: ServerDatabase;
}

/**
 * Ask the OS for a free port by binding to port 0.
 */
export async function findAvailablePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      if (addr && typeof addr !== 'string') {
        const port = addr.port;
        server.close(() => resolve(port));
      } else {
        reject(new Error('Could not get port'));
      }
    });
    server.on('error', reject);
  });
}

/**
 * Poll until the server is accepting TCP connections on `port`.
 *
 * Uses a TCP-level probe rather than `fetch()` because Node's undici client
 * keeps connections alive in a per-process agent pool even after the response
 * resolves. Those idle keep-alive sockets hold a server-side connection open
 * on the same event loop as the test worker and cause `mr docs check-examples`
 * to deadlock on subsequent HTTP requests. A raw TCP probe opens and closes
 * cleanly without holding any state.
 */
export async function waitForServer(port: number, timeout = 30000): Promise<void> {
  const startTime = Date.now();
  while (Date.now() - startTime < timeout) {
    const ready = await new Promise<boolean>((resolve) => {
      const socket = net.createConnection({ host: '127.0.0.1', port }, () => {
        socket.end();
        resolve(true);
      });
      socket.once('error', () => {
        socket.destroy();
        resolve(false);
      });
    });
    if (ready) return;
    await new Promise(r => setTimeout(r, 200));
  }
  throw new Error(`Server on port ${port} did not start within ${timeout}ms`);
}

/**
 * Create a unique per-worker Postgres database in the shared container.
 * Uses the testpg binary's createdb subcommand.
 * Returns the DSN for the new database.
 */
function createWorkerDatabase(adminDsn: string): string {
  const testpgBinary = path.join(PROJECT_ROOT, 'testpg');
  const attempts = 3;
  let lastError = '';

  for (let attempt = 1; attempt <= attempts; attempt++) {
    try {
      const result = execSync(`"${testpgBinary}" createdb "${adminDsn}"`, {
        stdio: ['pipe', 'pipe', 'pipe'],
        // 30s, not 10s. CREATE DATABASE is cheap, but this runs while four
        // workers are starting Chromium and four Go servers against one
        // postmaster, and a timeout here used to cost test isolation silently.
        timeout: 30000,
      });
      return result.toString().trim();
    } catch (err: any) {
      lastError = err.stderr?.toString() || err.message;
      console.error(
        `[server-manager] createdb attempt ${attempt}/${attempts} failed: ${lastError}`,
      );
    }
  }

  // Fail loudly rather than falling back to the shared admin DSN.
  //
  // The fallback used to be silent: on any failure — most plausibly the timeout,
  // and most plausibly under exactly the load worth measuring — every affected
  // worker got the *same* database. Four workers then contended on one database
  // and interfered with each other's fixtures, which surfaces as unrelated specs
  // going flaky. Nothing failed, and no report could show it, so a run that had
  // quietly lost its isolation was indistinguishable from one that had not.
  //
  // That makes it a measurement hazard rather than merely a robustness gap: the
  // deferred-work item this harness sits under (docs/deferred-work.md item 6) is
  // about not adopting a contention fix on the strength of a number nobody can
  // trust. A suite that degrades silently produces exactly that number.
  throw new Error(
    `[server-manager] could not create an isolated worker database after ${attempts} attempts: ${lastError}\n` +
      'Refusing to fall back to the shared admin DSN: workers would silently share one ' +
      'database, and the cross-talk would surface as unrelated specs going flaky.',
  );
}

/** Bootstrap admin credentials for auth-enabled test servers. */
export const AUTH_ADMIN_USERNAME = 'admin';
export const AUTH_ADMIN_PASSWORD = 'adminpw1';

export interface StartServerOptions {
  /** Enable user accounts + RBAC and bootstrap an admin (admin/adminpw1). */
  auth?: boolean;
  /** Use a persistent SQLite database so command consent can be recorded. */
  sqliteDsn?: string;
  /** Trusted executable path for deterministic plugin-command fixtures. */
  pluginCommandPath?: string;
  /** IANA zone the server runs in (its TZ); the machine's zone when unset. */
  timezone?: string;
  /** Extra environment variables for the server process, over the harness's own. */
  env?: Record<string, string>;
  /** Plugin directory, instead of e2e/test-plugins: for specs that install into it. */
  pluginPath?: string;
}

/**
 * Spawn a mahresources server on the given ports.
 * Uses Postgres if PG_DSN env var is set, otherwise ephemeral SQLite.
 */
/**
 * Create a saved-SQL read-only role for a migrated worker database, with the
 * SQL `mahresources -print-readonly-role-sql` prints. Returns the DSN that
 * connects as it.
 */
function createReadOnlyRole(workerDsn: string): string {
  const testpgBinary = path.join(PROJECT_ROOT, 'testpg');
  try {
    return execSync(`"${testpgBinary}" readonly-role "${workerDsn}"`, {
      stdio: ['pipe', 'pipe', 'pipe'],
      timeout: 30000,
    }).toString().trim();
  } catch (err: any) {
    throw new Error(`[server-manager] could not create the read-only role: ${err.stderr?.toString() || err.message}`);
  }
}

/** A migrated Postgres worker database and its read-only role, for the restart. */
interface PostgresTarget {
  dsn: string;
  readOnlyDsn: string;
}

function startServerProcessWithDatabase(
  port: number,
  sharePort: number,
  opts: StartServerOptions = {},
  pgTarget?: PostgresTarget,
): { proc: ChildProcess; database: ServerDatabase } {
  const pgDsn = process.env.PG_DSN;
  let database: ServerDatabase;

  // Auth-enabled servers bootstrap an admin so the per-role specs can log in and
  // create the other roles. A no-op for the default (auth-off) suites.
  const authArgs = opts.auth
    ? ['-auth', `-create-admin-user=${AUTH_ADMIN_USERNAME}`, `-create-admin-password=${AUTH_ADMIN_PASSWORD}`]
    : [];

  let args: string[];
  // BH-033: ephemeral test servers set SHARE_PUBLIC_URL to the actual
  // share-server origin so the note-sharing UI renders the Copy URL
  // button path (the pre-BH-033 bind-address fallback path the tests
  // were written against). Without this flag set the sidebar shows the
  // "URL base is not configured" warning instead, which is correct
  // production behaviour but doesn't match the existing test expectations.
  const sharePublicURL = `http://127.0.0.1:${sharePort}`;
  // The harness fetches from its own server: the "resource from URL" regression
  // test downloads ${baseURL}/public/favicon/favicon-32x32.png, which resolves
  // to loopback. -allow-private-fetch denies every private address by default,
  // so a deployment that fetches from itself has to say so — and this one does.
  const allowPrivateFetch = '-allow-private-fetch=127.0.0.1,::1';

  if (pgDsn) {
    // Postgres mode: create a per-worker database, or restart on the one the
    // first boot migrated. Only the restart has a read-only role to hand
    // saved SQL; see startServer.
    const workerDsn = pgTarget?.dsn ?? createWorkerDatabase(pgDsn);
    database = { type: 'postgres', dsn: workerDsn };
    args = [
      '-db-type=POSTGRES',
      `-db-dsn=${workerDsn}`,
      `-db-readonly-dsn=${pgTarget?.readOnlyDsn ?? workerDsn}`,
      `-bind-address=:${port}`,
      `-share-port=${sharePort}`,
      '-share-bind-address=127.0.0.1',
      `-share-public-url=${sharePublicURL}`,
      '-memory-fs',
      '-hash-worker-disabled',
      '-thumb-worker-disabled',
      '-skip-version-migration',
      // The CLI suites drive `mr mcp` against the MCP endpoint.
      '-mcp',
      `-plugin-path=${opts.pluginPath ?? './e2e/test-plugins'}`,
      allowPrivateFetch,
      ...authArgs,
    ];
  } else {
    // SQLite ephemeral mode (default). Command-lifecycle specs opt into a
    // temporary persistent database because executable consent must survive.
    database = { type: 'sqlite', dsn: opts.sqliteDsn || '' };
    args = [
      ...(opts.sqliteDsn
        ? ['-db-type=SQLITE', `-db-dsn=${opts.sqliteDsn}`, '-memory-fs']
        : ['-ephemeral']),
      `-bind-address=:${port}`,
      `-share-port=${sharePort}`,
      '-share-bind-address=127.0.0.1',
      `-share-public-url=${sharePublicURL}`,
      '-hash-worker-disabled',
      '-thumb-worker-disabled',
      '-skip-version-migration',
      // The CLI suites drive `mr mcp` against the MCP endpoint.
      '-mcp',
      // 2, not 1. Every flake observed across the 2026-07-29 UI bug hunt was
      // `TimeoutError: page.goto: Timeout 15000ms exceeded`, and the count
      // tracked machine load precisely: 0 on an idle machine, 3 moderately
      // loaded, 12 straight after another agent's two full suites, with
      // wall-clock stretching 12.8m -> 27.1m in step.
      //
      // With one connection every request that touches SQLite serialises against
      // every other request on this worker's server, including the background
      // reads a page render fans out over — so a page under contention does not
      // slow down gracefully, it queues. AGENTS.md has recommended 2 for the E2E
      // harness since before this file existed; the 1 here was never argued for.
      //
      // Raising `navigationTimeout` instead was considered and rejected: it would
      // make the suite less able to notice a genuine slowdown, which is the
      // opposite of what a timeout is for.
      '-max-db-connections=2',
      `-plugin-path=${opts.pluginPath ?? './e2e/test-plugins'}`,
      allowPrivateFetch,
      ...authArgs,
    ];
  }
  if (opts.pluginCommandPath) {
    args.push(`-plugin-command-path=${opts.pluginCommandPath}`);
  }

  // Isolate the spawned server from developer-specific .env config.
  //
  // BH-023: the server calls godotenv.Load(".env") at startup, which reads
  // the developer's local .env (commonly copied from .env.template and
  // containing FILE_ALT_COUNT=1 + FILE_ALT_NAME_1=some_key +
  // FILE_ALT_PATH_1=/some/folder). godotenv does not override an env var
  // that is already set, so passing FILE_ALT_COUNT=0 here neutralizes the
  // .env fallback. Without this, the Storage <select> on /resource/new
  // renders a phantom "some_key" option and tests that expect no alt-fs
  // (e.g. c7-bh023-alt-fs-select-visible.spec.ts) fail inconsistently
  // depending on whether the developer has a populated .env.
  // Plugin-command startup validates every trusted executable directory.
  // Developer PATH values commonly contain stale macOS Cryptex entries, and a
  // test server must not inherit that machine-specific trust boundary. Command
  // fixtures may still override this with the explicit flag above.
  const deterministicCommandPath = process.platform === 'win32'
    ? path.dirname(process.execPath)
    : '/usr/bin:/bin';
  const childEnv: NodeJS.ProcessEnv = {
    ...process.env,
    FILE_ALT_COUNT: '0',
    // A provider key so the template generator exists and a dry run can be answered. A dry run
    // calls no provider; every test that reaches the provider stubs the route.
    DEEPSEEK_API_KEY: 'e2e-fixture-key-never-sent',
    // ...and nothing may leave the machine: the provider client uses http.DefaultClient, which
    // honours these, so a request that reached the provider would be refused at a dead proxy.
    HTTPS_PROXY: 'http://127.0.0.1:9',
    HTTP_PROXY: 'http://127.0.0.1:9',
    NO_PROXY: 'localhost,127.0.0.1,::1',
    PLUGIN_COMMAND_PATH: deterministicCommandPath,
    // This harness starts a fresh, single-process database, so no pre-fence
    // writer can still be attached while the startup migration advances the
    // writer epoch and retires legacy plaintext inputs.
    JOB_MIGRATION_WRITERS_DRAINED: '1',
    // The Job control plane refuses to start a deployment that could accept
    // durable secret work with no replay key it will still hold after a restart:
    // PostgreSQL for the multi-process reason, and a persistent SQLite database
    // with no data root to keep a private key file in. The harness runs both of
    // those shapes — a per-worker PostgreSQL database, and an opt-in persistent
    // SQLite database — and neither is a multi-process deployment, so one fixed
    // test key is the honest configuration. It is a fixture value, never a
    // production key.
    JOB_REPLAY_KEY: 'ZTJlLWhhcm5lc3MtcmVwbGF5LWtleS0zMmJ5dGUhISE=',
    // Each worker owns a new isolated database and has no older process to
    // drain. Attest that fact so startup can complete plaintext retirement.
    JOB_MIGRATION_WRITERS_DRAINED: '1',
  };
  if (opts.timezone) {
    childEnv.TZ = opts.timezone;
  }
  Object.assign(childEnv, opts.env);
  for (const key of Object.keys(childEnv)) {
    if (key.startsWith('FILE_ALT_NAME_') || key.startsWith('FILE_ALT_PATH_')) {
      delete childEnv[key];
    }
  }

  // Discard server stdout/stderr at the kernel level.
  //
  // Using 'pipe' here created a deadlock: cli-doctest's test body is a
  // single `spawnSync(mr, ['docs', 'check-examples', ...])` which blocks
  // the Playwright worker's event loop until `mr` exits. During that
  // blocked window Node cannot drain the server's stdout/stderr pipes.
  // The server emits ~700 KB of GORM logs over a full doctest run; once
  // the 16 KB kernel pipe buffer fills, the server blocks on its next
  // `write()` and stops responding to HTTP requests — deadlocking `mr`
  // and the spawnSync that's waiting on it.
  //
  // Piping to /dev/null via 'ignore' sidesteps the pump entirely.
  //
  // E2E_SERVER_LOG_DIR opts into keeping each server's output, one file per
  // port, with SQL slower than 500ms logged too: a request that stalls for
  // seconds in one run out of several leaves no trace otherwise. A file is not a
  // pipe, so nothing has to drain it. The slow-query log also writes a warning
  // to the application log, so a gate run leaves the variable unset.
  const logDir = process.env.E2E_SERVER_LOG_DIR;
  let out: 'ignore' | number = 'ignore';
  if (logDir) {
    args.push('-db-slow-query-threshold=500ms');
    fs.mkdirSync(logDir, { recursive: true });
    out = fs.openSync(path.join(logDir, `server-${port}.log`), 'a');
  }
  const proc = spawn(SERVER_BINARY, args, {
    cwd: PROJECT_ROOT,
    stdio: ['ignore', out, out],
    detached: false,
    env: childEnv,
  });
  if (typeof out === 'number') {
    // The child holds its own copy of the descriptor.
    fs.closeSync(out);
  }
  proc.on('error', (err) => {
    console.error(`[worker server :${port}] spawn error:`, err.message);
  });

  return { proc, database };
}

export function startServerProcess(port: number, sharePort: number, opts: StartServerOptions = {}): ChildProcess {
  return startServerProcessWithDatabase(port, sharePort, opts).proc;
}

/**
 * Start an ephemeral server with retry on port conflicts.
 * Returns the running server info.
 */
export async function startServer(maxAttempts = 3, opts: StartServerOptions = {}): Promise<ServerInfo> {
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    const port = await findAvailablePort();
    const sharePort = await findAvailablePort();
    let { proc, database } = startServerProcessWithDatabase(port, sharePort, opts);

    try {
      // Postgres migration takes longer on first boot
      const timeout = process.env.PG_DSN ? 60000 : 20000;
      await waitForServer(port, timeout);
      if (database.type === 'postgres') {
        // Saved SQL on Postgres reads through DB_READONLY_DSN, and the server
        // refuses it under -auth (and warns on /queries without) unless that
        // role can read only the allowed tables. Its grants name tables the
        // first boot just created, so the role is made now and the server
        // restarted onto it, the order the role script documents: the check
        // runs at startup, and a failed verdict stands for a minute.
        await stopServer(proc);
        const readOnlyDsn = createReadOnlyRole(database.dsn);
        ({ proc, database } = startServerProcessWithDatabase(port, sharePort, opts, {
          dsn: database.dsn,
          readOnlyDsn,
        }));
        await waitForServer(port, timeout);
      }
      return { port, sharePort, proc, database };
    } catch (err) {
      // Server failed to start (port conflict or other issue) — kill and retry
      proc.kill('SIGKILL');
      if (attempt === maxAttempts) {
        throw new Error(
          `Failed to start ephemeral server after ${maxAttempts} attempts: ${err}`
        );
      }
    }
  }
  throw new Error('Unreachable');
}

/**
 * Gracefully stop a server process (SIGTERM → wait → SIGKILL).
 */
export async function stopServer(proc: ChildProcess | null): Promise<void> {
  if (!proc || proc.killed) return;
  proc.kill('SIGTERM');
  await new Promise<void>((resolve) => {
    proc.once('exit', () => resolve());
    setTimeout(() => resolve(), 5000);
  });
  if (!proc.killed) {
    try { proc.kill('SIGKILL'); } catch { /* already dead */ }
  }
}
