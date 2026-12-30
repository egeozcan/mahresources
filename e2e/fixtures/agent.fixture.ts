/**
 * What the specs of plugins' requests to an AI share: a provider that answers from this
 * process, the settings that point the server at it, and a way into the review window.
 */
import type { ServerResponse, Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { deflateSync, crc32 } from 'node:zlib';
import { expect, type APIRequestContext, type FrameLocator, type Page } from '@playwright/test';
import { test as base } from './base.fixture';
import { startServer, stopServer } from './server-manager';

/**
 * The base fixtures on a server of their own. An address may send ten requests in a minute, which
 * the specs together exceed, so each test comes from another one, through a proxy the server trusts.
 */
export const test = base.extend({
  workerServer: [async ({}, use) => {
    const server = await startServer(3, { env: { TRUST_PROXY_HEADERS: '1' } });
    await use(server);
    await stopServer(server.proc);
  }, { scope: 'worker', auto: true }],
  extraHTTPHeaders: async ({}, use) => use({ 'X-Forwarded-For': `192.0.2.${++address % 250}` }),
});
let address = 0;

export interface ProviderRequest {
  model: string;
  messages: Array<{ role: string; content: string | Array<{ type: string; text?: string; image_url?: { url: string } }> }>;
}

type Reply = (request: ProviderRequest, response: ServerResponse) => unknown;

/** A provider that counts what reaches it. `reply` answers a text, a promise of one, or by itself. */
export class FakeAI {
  readonly requests: ProviderRequest[] = [];
  /** Calls whose connection was closed before they were answered. */
  dropped = 0;
  reply: Reply | null = null;
  private server!: Server;

  static async start(): Promise<FakeAI> {
    const ai = new FakeAI();
    const { serve, answer } = await import('../../scripts/fake-ai-provider.mjs');
    ai.server = await serve(0, async (request: ProviderRequest, response: ServerResponse) => {
      ai.requests.push(request);
      response.on('close', () => { if (!response.writableFinished) ai.dropped++; });
      return ai.reply ? ai.reply(request, response) : answer(request);
    });
    return ai;
  }

  get baseURL() {
    return `http://127.0.0.1:${(this.server.address() as AddressInfo).port}/v1`;
  }

  /** The text of everything in one request. */
  text(at = -1): string {
    return this.requests.at(at)!.messages
      .flatMap(({ content }) => (typeof content === 'string' ? [content] : content.map((part) => part.text ?? '')))
      .join('\n');
  }

  reset() {
    this.requests.length = 0;
    this.dropped = 0;
    this.reply = null;
  }

  /** Holds each call until the returned function is called with its answer. */
  hold(): (text: string) => void {
    let release!: (text: string) => void;
    const answer = new Promise<string>((resolve) => { release = resolve; });
    this.reply = () => answer;
    return release;
  }

  async stop() {
    this.server.closeAllConnections();
    await new Promise((resolve) => { this.server.close(resolve); });
  }
}

export { expect };

/** Offers the fake provider to plugins, and nothing else. `headers` carries the CSRF token where sign-in is on. */
export async function offerToPlugins(request: APIRequestContext, baseURL: string, ai: FakeAI, headers: Record<string, string> = {}) {
  const response = await request.put(`${baseURL}/v1/admin/settings`, {
    headers,
    data: {
      values: {
        ai_custom_base_url: ai.baseURL, ai_plugin_custom_model: 'fake', ai_plugin_custom_input: 'images_pdf',
        ai_plugin_provider: 'custom', ai_plugin_also_offer: '',
      },
    },
  });
  expect(response.ok(), await response.text()).toBe(true);
}

export const dialog = (page: Page) => page.locator('dialog.agent-window');
export const review = (page: Page): FrameLocator => page.frameLocator('dialog.agent-window iframe');
export const sendButton = (page: Page) => review(page).getByRole('button', { name: /^(Send to|Stop it and send to)/ });

/** Waits until the window lets one send, and presses Send. */
export async function pressSend(page: Page) {
  await expect(sendButton(page)).toHaveAttribute('aria-disabled', 'false');
  await sendButton(page).click();
}

/** A picture with a colour of its own, so that no two uploads are the same file. */
export function png(width: number, height: number, [r, g, b] = [180, 60, 30]): Buffer {
  const chunk = (type: string, data: Buffer) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const out = Buffer.alloc(body.length + 8);
    out.writeUInt32BE(data.length, 0);
    body.copy(out, 4);
    out.writeUInt32BE(crc32(body), body.length + 4);
    return out;
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header.set([8, 2, 0, 0, 0], 8);
  const row = Buffer.concat([Buffer.from([0]), Buffer.concat(Array.from({ length: width }, () => Buffer.from([r, g, b])))]);
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(Buffer.concat(Array.from({ length: height }, () => row)))),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

export const photo = (name = 'card.png') => ({ name, mimeType: 'image/png', buffer: png(120, 80) });
