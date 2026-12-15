import { spawn, ChildProcessWithoutNullStreams } from 'child_process';
import * as fs from 'fs';
import * as path from 'path';

/**
 * Drives `mr mcp` the way an MCP client does: JSON-RPC over the binary's stdin
 * and stdout. The client speaks protocol 2025-11-25 and advertises form
 * elicitation, so a destructive call reaches it as an elicitation/create
 * request from the bridge, which `answer` decides.
 *
 * It takes the binary path and the server URL as arguments and imports nothing
 * from a fixture, so any Playwright project can use it.
 */
export type ElicitAnswer = 'accept' | 'decline' | 'cancel' | ((message: string) => 'accept' | 'decline' | 'cancel');

function newestGoFile(dir: string): { file: string; mtimeMs: number } | null {
  let best: { file: string; mtimeMs: number } | null = null;
  const walk = (d: string) => {
    for (const entry of fs.readdirSync(d, { withFileTypes: true })) {
      const full = path.join(d, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.name.endsWith('.go')) {
        const mtimeMs = fs.statSync(full).mtimeMs;
        if (!best || mtimeMs > best.mtimeMs) best = { file: full, mtimeMs };
      }
    }
  };
  walk(dir);
  return best;
}

/**
 * Throws when the binary is older than the newest .go file under cmdDir: a
 * stale ./mr silently tests yesterday's bridge.
 */
export function assertBinaryIsFresh(binary: string, cmdDir: string): void {
  const stat = fs.statSync(binary);
  const newest = newestGoFile(cmdDir);
  if (newest && newest.mtimeMs > stat.mtimeMs) {
    throw new Error(
      `${binary} is older than ${newest.file}; rebuild it with "npm run build-cli" before running the MCP specs`,
    );
  }
}

export class StdioClient {
  private proc: ChildProcessWithoutNullStreams;
  private buf = '';
  private nextId = 1;
  private pending = new Map<number, (msg: any) => void>();
  elicitations: string[] = [];
  stderr = '';

  /**
   * `env` is merged over the process environment: MR_TOKEN makes the session a
   * bearer-token one, the way an agent runs against a server with sign-in on.
   */
  constructor(binary: string, serverUrl: string, private answer: ElicitAnswer = 'accept', env: Record<string, string> = {}) {
    this.proc = spawn(binary, ['--server', serverUrl, 'mcp'], { stdio: ['pipe', 'pipe', 'pipe'], env: { ...process.env, ...env } });
    this.proc.stdout.setEncoding('utf-8');
    this.proc.stdout.on('data', (chunk: string) => this.onData(chunk));
    this.proc.stderr.setEncoding('utf-8');
    this.proc.stderr.on('data', (chunk: string) => { this.stderr += chunk; });
  }

  private onData(chunk: string) {
    this.buf += chunk;
    let nl: number;
    while ((nl = this.buf.indexOf('\n')) >= 0) {
      const line = this.buf.slice(0, nl).trim();
      this.buf = this.buf.slice(nl + 1);
      if (!line) continue;
      const msg = JSON.parse(line);
      if (msg.method === 'elicitation/create') {
        this.elicitations.push(msg.params.message);
        const verdict = typeof this.answer === 'function' ? this.answer(msg.params.message) : this.answer;
        const result = verdict === 'accept' ? { action: 'accept', content: { confirm: true } } : { action: verdict };
        this.send({ jsonrpc: '2.0', id: msg.id, result });
      } else if (msg.id !== undefined && this.pending.has(msg.id)) {
        this.pending.get(msg.id)!(msg);
        this.pending.delete(msg.id);
      }
    }
  }

  private send(msg: object) {
    this.proc.stdin.write(JSON.stringify(msg) + '\n');
  }

  request(method: string, params: object = {}, timeoutMs = 20000): Promise<any> {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error(`timeout waiting for ${method}`)), timeoutMs);
      this.pending.set(id, (msg) => { clearTimeout(timer); resolve(msg); });
      this.send({ jsonrpc: '2.0', id, method, params });
    });
  }

  async initialize() {
    const init = await this.request('initialize', {
      protocolVersion: '2025-11-25',
      capabilities: { elicitation: { form: {} } },
      clientInfo: { name: 'mcp-e2e', version: '1' },
    });
    this.send({ jsonrpc: '2.0', method: 'notifications/initialized' });
    return init;
  }

  /** Calls a tool and returns its result; throws on a JSON-RPC error. */
  async call(name: string, args: object = {}, timeoutMs = 30000): Promise<{ isError?: boolean; text: string }> {
    const msg = await this.request('tools/call', { name, arguments: args }, timeoutMs);
    if (msg.error) throw new Error(`${name}: ${JSON.stringify(msg.error)}`);
    const text = (msg.result.content ?? []).map((c: any) => c.text ?? '').join('\n');
    return { isError: msg.result.isError, text };
  }

  /** Calls a tool that must succeed and parses its JSON answer. */
  async json(name: string, args: object = {}): Promise<any> {
    const res = await this.call(name, args);
    if (res.isError) throw new Error(`${name} failed: ${res.text}`);
    return JSON.parse(res.text);
  }

  close() {
    this.proc.stdin.end();
    this.proc.kill();
  }
}
