// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import './inlineedit.js';

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

it('keeps focus but prevents overlapping saves of a custom heading', async () => {
  let finish!: (response: Response) => void;
  const post = new Promise<Response>(resolve => { finish = resolve; });
  vi.stubGlobal('fetch', vi.fn().mockReturnValueOnce(post).mockResolvedValue(new Response('', { status: 503 })));
  document.body.innerHTML = '<inline-edit name="name" post="/rename" data-raw-name="A"><span slot="display">Custom A</span></inline-edit>';
  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  pencil.click();
  const input = root.querySelector('input')!;
  input.value = 'B';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  expect(root.activeElement).toBe(pencil);
  pencil.click();
  expect(root.querySelector('input')).toBeNull();
  expect(pencil.getAttribute('aria-disabled')).toBe('true');
  finish(new Response('{}'));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));
  expect(editor.getAttribute('data-raw-name')).toBe('B');
  pencil.click();
  expect(root.querySelector('input')!.value).toBe('B');
});
