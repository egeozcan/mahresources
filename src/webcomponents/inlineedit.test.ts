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

it('does not POST or strip whitespace when opening and exiting without editing a padded name', () => {
  const fetchSpy = vi.fn();
  vi.stubGlobal('fetch', fetchSpy);
  document.body.innerHTML = '<inline-edit name="name" post="/rename" data-raw-name="  /foo/path/img.jpg " data-resource-path-heading="true"><span slot="display">/foo/path/img.jpg </span></inline-edit>';
  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;

  // Open and blur without editing.
  pencil.click();
  const input = root.querySelector('input')!;
  expect(input.value).toBe('  /foo/path/img.jpg ');
  input.dispatchEvent(new Event('blur'));
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor.getAttribute('data-raw-name')).toBe('  /foo/path/img.jpg ');

  // Open again and press Enter without editing.
  pencil.click();
  const inputAgain = root.querySelector('input')!;
  expect(inputAgain.value).toBe('  /foo/path/img.jpg ');
  inputAgain.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor.getAttribute('data-raw-name')).toBe('  /foo/path/img.jpg ');
});

it.each([
  ['LF', '/foo/bar/leaf.jpg\n'],
  ['CR', '/foo/bar/leaf.jpg\r'],
  ['CRLF', '/foo/bar/leaf.jpg\r\n'],
  ['embedded CRLF', '/foo/bar\r\n/leaf.jpg'],
])('does not POST or mutate stored name containing %s when opened and blurred or submitted untouched', (_label, storedName) => {
  const fetchSpy = vi.fn();
  vi.stubGlobal('fetch', fetchSpy);

  const editor = document.createElement('inline-edit') as HTMLElement & { _value: string };
  editor.setAttribute('name', 'name');
  editor.setAttribute('post', '/rename');
  editor.setAttribute('data-raw-name', storedName);
  editor.setAttribute('data-resource-path-heading', 'true');
  const display = document.createElement('span');
  display.setAttribute('slot', 'display');
  display.textContent = storedName;
  editor.appendChild(display);
  document.body.appendChild(editor);

  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;

  // Ensure the input reflects real-browser single-line <input> CR/LF stripping
  // even if the test DOM does not strip on assignment.
  const inputEl = (editor as unknown as { inputElement: HTMLInputElement }).inputElement;
  const nativeValueDesc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!;
  Object.defineProperty(inputEl, 'value', {
    configurable: true,
    get() {
      return nativeValueDesc.get!.call(this);
    },
    set(v: string) {
      nativeValueDesc.set!.call(this, String(v).replace(/[\r\n]/g, ''));
    },
  });

  // Open and blur untouched.
  pencil.click();
  const input = root.querySelector('input')!;
  expect(input.value).toBe(storedName.replace(/[\r\n]/g, ''));
  input.dispatchEvent(new Event('blur'));
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor._value).toBe(storedName);
  expect(editor.getAttribute('data-raw-name')).toBe(storedName);

  // Open again and press Enter untouched.
  pencil.click();
  const inputAgain = root.querySelector('input')!;
  expect(inputAgain.value).toBe(storedName.replace(/[\r\n]/g, ''));
  inputAgain.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor._value).toBe(storedName);
  expect(editor.getAttribute('data-raw-name')).toBe(storedName);
});

it('transitions resource heading across plain -> path -> plain -> path without reload', async () => {
  const fetchSpy = vi.fn().mockImplementation(() => Promise.resolve(new Response('{}')));
  vi.stubGlobal('fetch', fetchSpy);
  document.body.innerHTML = '<inline-edit name="name" post="/v1/resource/editName?id=5" data-raw-name="plain.jpg" data-resource-path-heading="true"><span slot="display">plain.jpg</span></inline-edit>';
  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  async function renameTo(nextName: string) {
    pencil.click();
    const input = root.querySelector('input')!;
    input.value = nextName;
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));
    expect(editor.getAttribute('data-raw-name')).toBe(nextName);
  }

  // plain -> path
  await renameTo('/alpha/beta/1.jpg');
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => [
    a.textContent,
    a.getAttribute('href'),
    a.getAttribute('aria-label'),
  ])).toEqual([
    ['alpha', '/resources?NamePrefix=%2Falpha%2F', 'alpha — resources starting with /alpha/'],
    ['beta', '/resources?NamePrefix=%2Falpha%2Fbeta%2F', 'beta — resources starting with /alpha/beta/'],
  ]);
  expect(display.textContent).toBe('/alpha/beta/1.jpg');

  // path -> plain
  await renameTo('ordinary.jpg');
  expect(display.querySelectorAll('a')).toHaveLength(0);
  expect(display.textContent).toBe('ordinary.jpg');

  // plain -> path again
  await renameTo('photos/summer/2.png');
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=photos%2F',
    '/resources?NamePrefix=photos%2Fsummer%2F',
  ]);
  expect(display.textContent).toBe('photos/summer/2.png');

  // Zero page-reload fetches: only the 3 POST renames.
  expect(fetchSpy).toHaveBeenCalledTimes(3);
  expect(editor.getAttribute('data-raw-name-json')).toBe(JSON.stringify('photos/summer/2.png'));
});

it.each([
  ['CR', 'foo\r'],
  ['LF', 'foo\n'],
  ['CRLF', 'foo\r\n'],
  ['U+FFFD', 'foo\uFFFD'],
])('preserves exact %s name from data-raw-name-json even when HTML normalizes data-raw-name, no-ops on untouched blur, and updates both attributes on rename', async (_label, storedName) => {
  const fetchSpy = vi.fn().mockImplementation(() => Promise.resolve(new Response('{}')));
  vi.stubGlobal('fetch', fetchSpy);

  // Simulate HTML attribute normalization of CR/CRLF -> LF in data-raw-name,
  // while data-raw-name-json carries the exact JSON-escaped value.
  const htmlNormalized = storedName.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const escapedJsonAttr = JSON.stringify(storedName).replace(/"/g, '&quot;');
  document.body.innerHTML = `<inline-edit name="name" post="/v1/resource/editName?id=9" data-raw-name="${htmlNormalized}" data-raw-name-json="${escapedJsonAttr}" data-resource-path-heading="true"><span slot="display">${htmlNormalized}</span></inline-edit>`;

  const editor = document.querySelector('inline-edit') as HTMLElement & { _value: string; inputElement: HTMLInputElement };
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;

  expect(editor._value).toBe(storedName);

  // Mirror real-browser single-line <input> stripping of CR/LF.
  const inputEl = editor.inputElement;
  const nativeValueDesc = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!;
  Object.defineProperty(inputEl, 'value', {
    configurable: true,
    get() {
      return nativeValueDesc.get!.call(this);
    },
    set(v: string) {
      nativeValueDesc.set!.call(this, String(v).replace(/[\r\n]/g, ''));
    },
  });

  // Untouched open + blur must NOT POST and must preserve exact stored value.
  pencil.click();
  const input = root.querySelector('input')!;
  input.dispatchEvent(new Event('blur'));
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor._value).toBe(storedName);
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe(storedName);

  // Rename updates both data-raw-name and data-raw-name-json.
  pencil.click();
  const input2 = root.querySelector('input')!;
  input2.value = '/renamed/with-\uFFFD/file.jpg';
  input2.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));
  expect(fetchSpy).toHaveBeenCalledTimes(1);
  expect(editor.dataset.rawName).toBe('/renamed/with-\uFFFD/file.jpg');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/renamed/with-\uFFFD/file.jpg');
});
