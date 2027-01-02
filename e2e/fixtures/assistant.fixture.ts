/**
 * What the specs of the chat with the assistant share: a provider that answers from this
 * process as scripted, word by word and with calls of tools, a site it may ask to load from,
 * and the ways a person moves in the chat window.
 */
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import { FakeAI } from './agent.fixture';

/** One answer of the provider: its text, and the tools it calls. */
export interface Step {
  text?: string;
  calls?: Array<[name: string, args: object]>;
  /** An HTTP status, in place of an answer. */
  fails?: number;
  /** Ends the answer only once this has come about. */
  until?: Promise<unknown>;
}

/** Scripts the provider: one step for each request, the last one for all that follow. */
export function script(ai: FakeAI, ...steps: Step[]) {
  let at = 0;
  ai.reply = async (_request, response: ServerResponse) => {
    const step = steps[Math.min(at++, steps.length - 1)];
    if (step.fails) {
      response.writeHead(step.fails, { 'Content-Type': 'application/json' });
      response.end(JSON.stringify({ error: { message: 'broken on purpose' } }));
      return;
    }
    response.writeHead(200, { 'Content-Type': 'text/event-stream' });
    const send = (delta: object, finish_reason: string | null = null) =>
      response.write(`data: ${JSON.stringify({ choices: [{ index: 0, delta, finish_reason }] })}\n\n`);
    for (const word of (step.text ?? '').split(/(?<= )/)) send({ content: word });
    await step.until;
    step.calls?.forEach(([name, args], index) => send({
      tool_calls: [{ index, id: `call_${at}_${index}`, type: 'function', function: { name, arguments: JSON.stringify(args) } }],
    }));
    send({}, step.calls ? 'tool_calls' : 'stop');
    response.end('data: [DONE]\n\n');
  };
}

/** All that the provider was told in its last request. */
export const told = (ai: FakeAI) => JSON.stringify(ai.requests.at(-1));

/** Another site, which counts what asks it for anything. */
export class Elsewhere {
  readonly asked: string[] = [];
  private server!: Server;

  static async start(answer: (request: IncomingMessage, response: ServerResponse) => void = (_, response) => { response.end('ok'); }): Promise<Elsewhere> {
    const site = new Elsewhere();
    site.server = createServer((request, response) => {
      site.asked.push(request.url!);
      answer(request, response);
    });
    await new Promise<void>((resolve) => { site.server.listen(0, '0.0.0.0', resolve); });
    return site;
  }

  get port() {
    return (this.server.address() as AddressInfo).port;
  }

  async stop() {
    this.server.closeAllConnections();
    await new Promise((resolve) => { this.server.close(resolve); });
  }
}

/** Points the assistant at the fake provider. `headers` carries the CSRF token where sign-in is on. */
export async function offerAssistant(request: APIRequestContext, baseURL: string, ai: FakeAI, headers: Record<string, string> = {}) {
  const response = await request.put(`${baseURL}/v1/admin/settings`, {
    headers,
    data: { values: { ai_custom_base_url: ai.baseURL, ai_assistant_custom_model: 'fake', ai_assistant_custom_input: 'images_pdf', ai_assistant_provider: 'custom' } },
  });
  expect(response.ok(), await response.text()).toBe(true);
}

export const panel = (page: Page) => page.getByTestId('assistant-panel');
export const log = (page: Page) => page.getByTestId('assistant-log');
export const box = (page: Page) => panel(page).getByLabel('Message to the assistant');
export const access = (page: Page) => page.getByRole('dialog', { name: 'Let the assistant read this?' });
export const cards = (page: Page) => page.getByTestId('assistant-card');
export const trigger = (page: Page) => page.getByTestId('assistant-trigger');

export async function openChat(page: Page) {
  await trigger(page).click();
  await expect(box(page)).toBeVisible();
  await expect(page.getByTestId('assistant-goes-to')).toContainText('fake');
  await expect(log(page).getByText('Loading…')).toBeHidden();
}

/** Opens a chat of its own, whatever other tests left. */
export async function openNewChat(page: Page) {
  await openChat(page);
  const button = panel(page).getByRole('button', { name: 'New chat' });
  if (await button.isVisible()) await button.click();
  await expect(page.getByTestId('assistant-title')).toHaveText('New chat');
}

export async function say(page: Page, text: string) {
  await box(page).fill(text);
  await box(page).press('Enter');
}

/** Waits until the answer is written. One condition: between the steps of a turn each half of it is true. */
export async function answered(page: Page) {
  await expect(page.locator('#assistant-log[aria-busy="false"]:has(article:last-of-type[data-role="assistant"])')).toBeVisible();
}

/** Adds what the page shows to the next message. */
export async function addViewed(page: Page) {
  await page.getByTestId('assistant-suggestion').getByRole('button').click();
}

/** Sends a message that adds access, through the access window. */
export async function sayWithAccess(page: Page, text: string) {
  await say(page, text);
  await access(page).getByRole('button', { name: 'Add and send' }).click();
  await expect(access(page)).toBeHidden();
}

export const press = (card: Locator, name: string | RegExp) => card.getByRole('button', { name, exact: true }).click();
