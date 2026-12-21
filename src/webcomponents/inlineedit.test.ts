// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import { resetResourceNameMutationQueues } from './resourceNamePath.js';
import './inlineedit.js';

afterEach(() => {
  resetResourceNameMutationQueues();
  vi.unstubAllGlobals();
  document.body.replaceChildren();
  document.title = '';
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

it('syncs <inline-edit> heading, metadata path links, Copy Name sources, preview, and title on lightbox inline-edit:saved without POSTing or looping', () => {
  const fetchSpy = vi.fn();
  vi.stubGlobal('fetch', fetchSpy);
  document.title = 'plain.jpg - mahresources';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=42" data-raw-name="plain.jpg" data-raw-name-json="&quot;plain.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">plain.jpg</span>
      </inline-edit>
    </h1>
    <span data-entity-field="name" data-resource-path-links="true" data-raw-name="plain.jpg" data-raw-name-json="&quot;plain.jpg&quot;">plain.jpg</span>
    <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="42" data-resource-name="plain.jpg">
      <img data-resource-preview-img alt="Preview of plain.jpg" src="/preview" />
      <span class="sr-only" data-resource-preview-sr-label> Preview of plain.jpg</span>
    </a>
    <a data-testid="resource-open-original" aria-label="Open original file for plain.jpg">Open original</a>
  `;

  const editor = document.querySelector('inline-edit') as HTMLElement & { _value: string };
  const display = editor.querySelector('[slot="display"]')!;
  const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
  const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;
  const img = preview.querySelector<HTMLImageElement>('[data-resource-preview-img]')!;
  const srOnly = preview.querySelector<HTMLElement>('[data-resource-preview-sr-label]')!;
  const openOriginal = document.querySelector<HTMLElement>('[data-testid="resource-open-original"]')!;

  let savedEventsSeen = 0;
  const countSaved = () => { savedEventsSeen += 1; };
  window.addEventListener('inline-edit:saved', countSaved);

  try {
    // 1. plain -> path
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '42',
        field: 'name',
        value: '/alpha/beta/1.jpg',
        source: 'lightbox',
      },
    }));
    expect(savedEventsSeen).toBe(1);
    expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Falpha%2F',
      '/resources?NamePrefix=%2Falpha%2Fbeta%2F',
    ]);
    expect(display.textContent).toBe('/alpha/beta/1.jpg');
    expect(editor.dataset.rawName).toBe('/alpha/beta/1.jpg');
    expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/alpha/beta/1.jpg');
    expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Falpha%2F',
      '/resources?NamePrefix=%2Falpha%2Fbeta%2F',
    ]);
    expect(meta.dataset.rawName).toBe('/alpha/beta/1.jpg');
    expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('/alpha/beta/1.jpg');
    expect(preview.dataset.resourceName).toBe('/alpha/beta/1.jpg');
    expect(img.alt).toBe('Preview of /alpha/beta/1.jpg');
    expect(srOnly.textContent).toBe(' Preview of /alpha/beta/1.jpg');
    expect(openOriginal.getAttribute('aria-label')).toBe('Open original file for /alpha/beta/1.jpg');
    expect(document.title).toBe('/alpha/beta/1.jpg - mahresources');

    // 2. path -> new path (including U+FFFD preserved losslessly in Copy Name JSON)
    const nextPath = '/gamma/delta-\uFFFD/file.png';
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '42',
        field: 'name',
        value: nextPath,
        source: 'lightbox',
      },
    }));
    expect(savedEventsSeen).toBe(2);
    expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Fgamma%2F',
      `/resources?NamePrefix=${encodeURIComponent('/gamma/delta-\uFFFD/')}`,
    ]);
    expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
      '/resources?NamePrefix=%2Fgamma%2F',
      `/resources?NamePrefix=${encodeURIComponent('/gamma/delta-\uFFFD/')}`,
    ]);
    expect(JSON.parse(editor.dataset.rawNameJson!)).toBe(nextPath);
    expect(JSON.parse(meta.dataset.rawNameJson!)).toBe(nextPath);
    expect(editor._value).toBe(nextPath);

    // 3. path -> name with CR/LF and U+FFFD (falls back to plain text, preserves exact Copy Name JSON)
    const crlfName = '/gamma/line1\r\nline2\uFFFD/file.png';
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '42',
        field: 'name',
        value: crlfName,
        source: 'lightbox',
      },
    }));
    expect(savedEventsSeen).toBe(3);
    expect(display.querySelectorAll('a')).toHaveLength(0);
    expect(meta.querySelectorAll('a')).toHaveLength(0);
    expect(JSON.parse(editor.dataset.rawNameJson!)).toBe(crlfName);
    expect(JSON.parse(meta.dataset.rawNameJson!)).toBe(crlfName);
    expect(editor._value).toBe(crlfName);

    // 4. -> plain
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '42',
        field: 'name',
        value: 'ordinary.jpg',
        source: 'lightbox',
      },
    }));
    expect(savedEventsSeen).toBe(4);
    expect(display.querySelectorAll('a')).toHaveLength(0);
    expect(display.textContent).toBe('ordinary.jpg');
    expect(meta.querySelectorAll('a')).toHaveLength(0);
    expect(meta.textContent).toBe('ordinary.jpg');
    expect(meta.dataset.rawName).toBe('ordinary.jpg');
    expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('ordinary.jpg');
    expect(preview.dataset.resourceName).toBe('ordinary.jpg');
    expect(document.title).toBe('ordinary.jpg - mahresources');

    // Opening the inline editor afterward preloads the latest synced name.
    const root = editor.shadowRoot!;
    root.querySelector('button')!.click();
    expect(root.querySelector('input')!.value).toBe('ordinary.jpg');

    expect(fetchSpy).not.toHaveBeenCalled();
  } finally {
    window.removeEventListener('inline-edit:saved', countSaved);
  }
});

it('does not overwrite main resource detail UI when lightbox renames a different resource on the same page', () => {
  document.title = 'main.jpg - mahresources';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=42" data-raw-name="main.jpg" data-raw-name-json="&quot;main.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">main.jpg</span>
      </inline-edit>
    </h1>
    <span data-entity-field="name" data-resource-path-links="true" data-raw-name="main.jpg" data-raw-name-json="&quot;main.jpg&quot;">main.jpg</span>
    <a data-lightbox-item data-testid="resource-main-preview" data-resource-id="42" data-resource-name="main.jpg">
      <img data-resource-preview-img alt="Preview of main.jpg" src="/preview" />
    </a>
    <a data-testid="resource-open-original" aria-label="Open original file for main.jpg">Open original</a>
    <a data-lightbox-item data-resource-id="99" data-resource-name="sibling.jpg"></a>
  `;

  const editor = document.querySelector('inline-edit')!;
  const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
  const preview = document.querySelector<HTMLElement>('[data-testid="resource-main-preview"]')!;
  const openOriginal = document.querySelector<HTMLElement>('[data-testid="resource-open-original"]')!;
  const sibling = document.querySelector<HTMLElement>('[data-lightbox-item][data-resource-id="99"]')!;

  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '99',
      field: 'name',
      value: '/sib/renamed.jpg',
      source: 'lightbox',
    },
  }));

  expect(editor.dataset.rawName).toBe('main.jpg');
  expect(meta.dataset.rawName).toBe('main.jpg');
  expect(preview.dataset.resourceName).toBe('main.jpg');
  expect(openOriginal.getAttribute('aria-label')).toBe('Open original file for main.jpg');
  expect(document.title).toBe('main.jpg - mahresources');
  expect(sibling.dataset.resourceName).toBe('/sib/renamed.jpg');
});

it('preserves active user input while updating originalValue when an external inline-edit:saved arrives mid-edit', () => {
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=42" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">old.jpg</span>
      </inline-edit>
    </h1>
  `;
  const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean };
  const root = editor.shadowRoot!;
  const display = editor.querySelector('[slot="display"]')!;

  root.querySelector('button')!.click();
  const input = root.querySelector('input')!;
  input.value = 'user-draft';

  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '42',
      field: 'name',
      value: '/external/renamed.jpg',
      source: 'lightbox',
    },
  }));

  // Active edit must remain intact.
  expect(editor.isEditing).toBe(true);
  expect(input.value).toBe('user-draft');

  // Cancelling with Escape reverts to the new external value and its path links.
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
  expect(editor.isEditing).toBe(false);
  expect(editor.dataset.rawName).toBe('/external/renamed.jpg');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/external/renamed.jpg');
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%2Fexternal%2F',
  ]);
});

it('restores focus to matching prefix link when a delayed inline rename replaces a focused directory link', async () => {
  let finish!: (response: Response) => void;
  const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(resolve => { finish = resolve; }));
  vi.stubGlobal('fetch', fetchSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=5" data-raw-name="/alpha/beta/old.jpg" data-raw-name-json="&quot;/alpha/beta/old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">
          <span class="resource-name-path">
            <span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Falpha%2F">alpha</a><span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Falpha%2Fbeta%2F">beta</a><span class="resource-name-path-sep">/</span><span class="resource-name-path-leaf">old.jpg</span>
          </span>
        </span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  pencil.click();
  const input = root.querySelector('input')!;
  input.value = '/alpha/gamma/new.jpg';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  expect(root.activeElement).toBe(pencil);

  // User Shift+Tabs onto the surviving /alpha/ directory link while the POST is in flight.
  const oldAlphaLink = display.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Falpha%2F"]')!;
  oldAlphaLink.focus();
  expect(document.activeElement).toBe(oldAlphaLink);

  finish(new Response('{}'));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  const newAlphaLink = display.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Falpha%2F"]')!;
  expect(newAlphaLink).not.toBe(oldAlphaLink);
  expect(oldAlphaLink.isConnected).toBe(false);
  expect(newAlphaLink.isConnected).toBe(true);
  expect(document.activeElement).toBe(newAlphaLink);
});

it.each([
  ['path to plain name', 'plain.jpg'],
  ['path to different branch', '/delta/epsilon/new.jpg'],
])('restores focus to edit button instead of BODY when delayed rename removes focused directory link (%s)', async (_label, nextName) => {
  let finish!: (response: Response) => void;
  const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(resolve => { finish = resolve; }));
  vi.stubGlobal('fetch', fetchSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=5" data-raw-name="/alpha/beta/old.jpg" data-raw-name-json="&quot;/alpha/beta/old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">
          <span class="resource-name-path">
            <span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Falpha%2F">alpha</a><span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Falpha%2Fbeta%2F">beta</a><span class="resource-name-path-sep">/</span><span class="resource-name-path-leaf">old.jpg</span>
          </span>
        </span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  pencil.click();
  const input = root.querySelector('input')!;
  input.value = nextName;
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

  const oldBetaLink = display.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Falpha%2Fbeta%2F"]')!;
  oldBetaLink.focus();
  expect(document.activeElement).toBe(oldBetaLink);

  finish(new Response('{}'));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  expect(document.activeElement).not.toBe(document.body);
  expect(root.activeElement).toBe(pencil);
});

it('leaves focus untouched when user focuses outside the heading during a delayed rename', async () => {
  let finish!: (response: Response) => void;
  const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(resolve => { finish = resolve; }));
  vi.stubGlobal('fetch', fetchSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=5" data-raw-name="/alpha/beta/old.jpg" data-raw-name-json="&quot;/alpha/beta/old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">
          <span class="resource-name-path">
            <span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Falpha%2F">alpha</a><span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Falpha%2Fbeta%2F">beta</a><span class="resource-name-path-sep">/</span><span class="resource-name-path-leaf">old.jpg</span>
          </span>
        </span>
      </inline-edit>
    </h1>
    <button id="outside-control" type="button">Outside</button>
  `;

  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const outsideBtn = document.querySelector<HTMLButtonElement>('#outside-control')!;

  pencil.click();
  const input = root.querySelector('input')!;
  input.value = 'plain.jpg';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

  outsideBtn.focus();
  expect(document.activeElement).toBe(outsideBtn);

  finish(new Response('{}'));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  expect(document.activeElement).toBe(outsideBtn);
});

it('updates document.title when renaming a whitespace-bearing old name whose HTML title collapsed whitespace', async () => {
  const fetchSpy = vi.fn().mockImplementation(() => Promise.resolve(new Response('{}')));
  vi.stubGlobal('fetch', fetchSpy);

  document.title = 'Mahresources - old/abc.png';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=11" data-raw-name="  old/abc.png  " data-raw-name-json="&quot;  old/abc.png  &quot;" data-resource-path-heading="true">
        <span slot="display">  old/abc.png  </span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector<HTMLElement>('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;

  pencil.click();
  const input = root.querySelector('input')!;
  expect(input.value).toBe('  old/abc.png  ');
  input.value = 'new/abc.png';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  expect(document.title).toBe('Mahresources - new/abc.png');
  expect(editor.dataset.rawName).toBe('new/abc.png');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('new/abc.png');

  // Also verify suffix-format title and internal whitespace collapse while keeping raw attributes untrimmed.
  document.title = 'old abc.png - mahresources';
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '11',
      field: 'name',
      value: '  next   name.png  ',
      previous: '  old   \t abc.png  ',
      source: 'lightbox',
    },
  }));
  expect(document.title).toBe('next name.png - mahresources');
  expect(editor.dataset.rawName).toBe('  next   name.png  ');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('  next   name.png  ');
});

it('preserves focus across server-rendered + space encoding and JS %20 encoding on directory path links', async () => {
  let finish!: (response: Response) => void;
  const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(resolve => { finish = resolve; }));
  vi.stubGlobal('fetch', fetchSpy);

  // Server-rendered href uses Go url.QueryEscape (+ for spaces).
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=21" data-raw-name="/foo bar/old.jpg" data-raw-name-json="&quot;/foo bar/old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">
          <span class="resource-name-path">
            <span class="resource-name-path-sep">/</span><a class="resource-name-path-link" href="/resources?NamePrefix=%2Ffoo+bar%2F">foo bar</a><span class="resource-name-path-sep">/</span><span class="resource-name-path-leaf">old.jpg</span>
          </span>
        </span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  pencil.click();
  const input = root.querySelector('input')!;
  input.value = '/foo bar/new.jpg';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

  const oldLink = display.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Ffoo+bar%2F"]')!;
  oldLink.focus();
  expect(document.activeElement).toBe(oldLink);

  finish(new Response('{}'));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  // JS renderer emits encodeURIComponent (%20 for spaces), yet focus matches by decoded NamePrefix.
  const newLink = display.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Ffoo%20bar%2F"]')!;
  expect(newLink).not.toBeNull();
  expect(newLink).not.toBe(oldLink);
  expect(oldLink.isConnected).toBe(false);
  expect(newLink.isConnected).toBe(true);
  expect(document.activeElement).toBe(newLink);
});

it('preserves meaningful leading/trailing whitespace on actual resource-name inline edits', async () => {
  const fetchSpy = vi.fn().mockImplementation(() => Promise.resolve(new Response('{}')));
  vi.stubGlobal('fetch', fetchSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=31" data-raw-name="  album/old.jpg" data-raw-name-json="&quot;  album/old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">  album/old.jpg</span>
      </inline-edit>
    </h1>
    <span data-entity-field="name" data-resource-path-links="true" data-raw-name="  album/old.jpg" data-raw-name-json="&quot;  album/old.jpg&quot;">  album/old.jpg</span>
  `;

  const editor = document.querySelector<HTMLElement>('inline-edit')!;
  const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  pencil.click();
  const input = root.querySelector('input')!;
  expect(input.value).toBe('  album/old.jpg');
  input.value = '  album/new.jpg';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  expect(fetchSpy).toHaveBeenCalledTimes(1);
  const [, init] = fetchSpy.mock.calls[0];
  expect((init.body as FormData).get('name')).toBe('  album/new.jpg');

  expect(editor.dataset.rawName).toBe('  album/new.jpg');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('  album/new.jpg');
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => [a.textContent, a.getAttribute('href')])).toEqual([
    ['  album', '/resources?NamePrefix=%20%20album%2F'],
  ]);
  expect(JSON.parse(meta.dataset.rawNameJson!)).toBe('  album/new.jpg');
  expect([...meta.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%20%20album%2F',
  ]);
});

it.each([
  ['whitespace-only', '   '],
  ['empty', ''],
])('shows visible and announced error on %s resource-name submit without POSTing, and lets Escape cancel cleanly', (_label, badInput) => {
  const fetchSpy = vi.fn();
  const announceSpy = vi.fn();
  vi.stubGlobal('fetch', fetchSpy);
  vi.stubGlobal('mahAnnounce', announceSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=32" data-raw-name="  album/old.jpg" data-raw-name-json="&quot;  album/old.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">  album/old.jpg</span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector('inline-edit') as HTMLElement & { _value: string; isEditing: boolean };
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;

  pencil.click();
  const input = root.querySelector('input')!;
  input.value = badInput;
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

  // Must not POST; must keep stored value unchanged, stay in edit mode with user's attempted input, and show + announce error.
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor._value).toBe('  album/old.jpg');
  expect(editor.dataset.rawName).toBe('  album/old.jpg');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('  album/old.jpg');
  expect(editor.isEditing).toBe(true);
  expect(root.querySelector('input')).toBe(input);
  expect(input.value).toBe(badInput);
  expect(input.getAttribute('aria-invalid')).toBe('true');
  expect(input.getAttribute('aria-describedby')).toBe('inline-edit-error');
  const errorEl = root.querySelector('[data-inline-edit-error]')!;
  expect(errorEl).not.toBeNull();
  expect(errorEl.textContent).toBe('Name must not be empty');
  expect(announceSpy).toHaveBeenCalledWith('Name must not be empty', { assertive: true });

  // Pressing Escape cancels cleanly, clearing the error and returning focus to the pencil button.
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
  expect(editor.isEditing).toBe(false);
  expect(root.querySelector('[data-inline-edit-error]')).toBeNull();
  expect(editor._value).toBe('  album/old.jpg');
  expect(root.activeElement).toBe(pencil);
});

it('does not auto-resubmit a rejected draft on repeated blur, while explicit Enter or user edits submit again (R9-1)', async () => {
  const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
  const announceSpy = vi.fn();
  const sentNames: string[] = [];
  const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
    const val = String((init?.body as FormData).get('name') ?? '');
    sentNames.push(val);
    if (sentNames.length <= 2) {
      return Promise.resolve(new Response(JSON.stringify({ error: 'name rejected' }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' },
      }));
    }
    return Promise.resolve(new Response('{}', { status: 200 }));
  });
  vi.stubGlobal('fetch', fetchSpy);
  vi.stubGlobal('mahAnnounce', announceSpy);

  try {
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=71" data-raw-name="orig.jpg" data-raw-name-json="&quot;orig.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">orig.jpg</span>
        </inline-edit>
      </h1>
    `;

    const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean; _value: string };
    const root = editor.shadowRoot!;
    const pencil = root.querySelector('button')!;

    pencil.click();
    const input = root.querySelector('input')!;
    input.value = '/bad/attempt.jpg';
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

    await vi.waitFor(() => expect(root.querySelector('[data-inline-edit-error]')?.textContent).toBe('name rejected'));
    expect(sentNames).toEqual(['/bad/attempt.jpg']);
    expect(editor.isEditing).toBe(true);

    // Repeated blur events on the unchanged rejected draft must send ZERO additional POSTs.
    input.dispatchEvent(new Event('blur'));
    input.dispatchEvent(new Event('blur'));
    input.dispatchEvent(new Event('blur'));
    await Promise.resolve();
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(sentNames).toEqual(['/bad/attempt.jpg']);
    expect(editor.isEditing).toBe(true);
    expect(root.querySelector('[data-inline-edit-error]')?.textContent).toBe('name rejected');

    // Explicit Enter intentionally retries the rejected draft.
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(2));
    await vi.waitFor(() => expect(editor.isEditing).toBe(true));
    expect(sentNames).toEqual(['/bad/attempt.jpg', '/bad/attempt.jpg']);

    // Blur again after the second rejection still must NOT auto-resubmit.
    input.dispatchEvent(new Event('blur'));
    await Promise.resolve();
    expect(fetchSpy).toHaveBeenCalledTimes(2);

    // Modifying the draft clears the rejected marker so blur submits the edited value.
    input.value = '/good/fixed.jpg';
    input.dispatchEvent(new Event('input'));
    input.dispatchEvent(new Event('blur'));
    await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(3));
    await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

    expect(sentNames).toEqual(['/bad/attempt.jpg', '/bad/attempt.jpg', '/good/fixed.jpg']);
    expect(editor.isEditing).toBe(false);
    expect(root.querySelector('[data-inline-edit-error]')).toBeNull();
    expect(editor.dataset.rawName).toBe('/good/fixed.jpg');
  } finally {
    errorSpy.mockRestore();
  }
});

it('does not steal focus from an open modal on failed save and clears rejected state on external commit (R9-1)', async () => {
  const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
  let rejectSave!: (res: Response) => void;
  const fetchSpy = vi.fn().mockImplementationOnce(() => new Promise<Response>(r => { rejectSave = r; }));
  vi.stubGlobal('fetch', fetchSpy);

  try {
    document.title = 'orig.jpg - mahresources';
    document.body.innerHTML = `
      <h1 id="page-title">
        <inline-edit name="name" post="/v1/resource/editName?id=72" data-raw-name="orig.jpg" data-raw-name-json="&quot;orig.jpg&quot;" data-resource-path-heading="true">
          <span slot="display">orig.jpg</span>
        </inline-edit>
      </h1>
      <div id="modal" role="dialog" aria-modal="true">
        <input id="modal-input" type="text" value="orig.jpg" />
      </div>
    `;

    const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean; _value: string };
    const root = editor.shadowRoot!;
    const pencil = root.querySelector('button')!;
    const modalInput = document.querySelector<HTMLInputElement>('#modal-input')!;

    pencil.click();
    const input = root.querySelector('input')!;
    input.value = '/failed/a.jpg';
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

    // Focus moves into the open modal while the heading POST is still in flight.
    modalInput.focus();
    expect(document.activeElement).toBe(modalInput);

    // Heading POST fails while the modal is open: must NOT steal focus from modalInput.
    rejectSave(new Response(JSON.stringify({ error: 'server rejected A' }), {
      status: 400,
      headers: { 'Content-Type': 'application/json' },
    }));
    await vi.waitFor(() => expect(root.querySelector('[data-inline-edit-error]')?.textContent).toBe('server rejected A'));
    expect(document.activeElement).toBe(modalInput);
    expect(fetchSpy).toHaveBeenCalledTimes(1);

    // External commit B clears the rejected heading draft, error UI, and edit mode cleanly.
    window.dispatchEvent(new CustomEvent('inline-edit:saved', {
      detail: {
        entityType: 'resource',
        entityId: '72',
        field: 'name',
        value: '/committed/b.jpg',
        previous: 'orig.jpg',
        source: 'lightbox',
      },
    }));

    expect(editor.isEditing).toBe(false);
    expect(root.querySelector('[data-inline-edit-error]')).toBeNull();
    expect(root.querySelector('input')).toBeNull();
    expect(editor._value).toBe('/committed/b.jpg');
    expect(editor.dataset.rawName).toBe('/committed/b.jpg');
    expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/committed/b.jpg');
    expect(document.title).toBe('/committed/b.jpg - mahresources');
    expect(document.activeElement).toBe(modalInput);
    expect(fetchSpy).toHaveBeenCalledTimes(1);
  } finally {
    errorSpy.mockRestore();
  }
});

it('syncs an untouched open heading editor on delayed lightbox completion so blur sends zero reverting POSTs (R10-1)', async () => {
  const sentNames: string[] = [];
  let resolveLightbox!: (res: Response) => void;
  const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
    const body = init?.body as FormData | undefined;
    sentNames.push(String(body?.get('Name') ?? body?.get('name') ?? ''));
    return new Promise<Response>(resolve => { resolveLightbox = resolve; });
  });
  vi.stubGlobal('fetch', fetchSpy);

  document.title = '/old/a.jpg - mahresources';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=81" data-raw-name="/old/a.jpg" data-raw-name-json="&quot;/old/a.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">/old/a.jpg</span>
      </inline-edit>
    </h1>
    <span data-entity-field="name" data-resource-path-links="true" data-raw-name="/old/a.jpg" data-raw-name-json="&quot;/old/a.jpg&quot;">/old/a.jpg</span>
  `;

  const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean; _value: string };
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  // 1. Simulated delayed lightbox rename POST (/old/a.jpg -> /new/a.jpg) is in flight.
  const lightboxReq = fetch('/v1/resource/editName?id=81', {
    method: 'POST',
    body: (() => { const fd = new FormData(); fd.append('Name', '/new/a.jpg'); return fd; })(),
  });
  expect(fetchSpy).toHaveBeenCalledTimes(1);

  // 2. User closes lightbox while pending and opens the heading editor WITHOUT typing.
  pencil.click();
  const input = root.querySelector('input')!;
  expect(editor.isEditing).toBe(true);
  expect(input.value).toBe('/old/a.jpg');

  // 3. Delayed lightbox rename completes and dispatches inline-edit:saved.
  resolveLightbox(new Response('{}', { status: 200 }));
  await lightboxReq;
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '81',
      field: 'name',
      value: '/new/a.jpg',
      previous: '/old/a.jpg',
      source: 'lightbox',
    },
  }));

  // Untouched open heading input updates in place to /new/a.jpg.
  expect(editor.isEditing).toBe(true);
  expect(input.value).toBe('/new/a.jpg');

  // 4. Blurring the untouched heading editor MUST NOT POST a reverting rename.
  input.dispatchEvent(new Event('blur'));
  await Promise.resolve();

  expect(fetchSpy).toHaveBeenCalledTimes(1);
  expect(sentNames).toEqual(['/new/a.jpg']);
  expect(editor.isEditing).toBe(false);
  expect(editor._value).toBe('/new/a.jpg');
  expect(editor.dataset.rawName).toBe('/new/a.jpg');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/new/a.jpg');
  expect(display.textContent).toBe('/new/a.jpg');
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%2Fnew%2F',
  ]);
  expect(document.title).toBe('/new/a.jpg - mahresources');
});

it('preserves a dirty heading draft when external lightbox rename completes, canceling to new value on Escape and submitting draft on blur (R10-1)', async () => {
  const sentNames: string[] = [];
  const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
    const body = init?.body as FormData;
    sentNames.push(String(body.get('name') ?? ''));
    return Promise.resolve(new Response('{}', { status: 200 }));
  });
  vi.stubGlobal('fetch', fetchSpy);

  document.title = '/old/a.jpg - mahresources';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=82" data-raw-name="/old/a.jpg" data-raw-name-json="&quot;/old/a.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">/old/a.jpg</span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean; _value: string };
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;

  // 1. Open heading editor and actively type /draft/a.jpg (fires real input event).
  pencil.click();
  const input = root.querySelector('input')!;
  input.value = '/draft/a.jpg';
  input.dispatchEvent(new Event('input'));

  // 2. External lightbox rename completes to /new/a.jpg -> user's dirty draft is preserved.
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '82',
      field: 'name',
      value: '/new/a.jpg',
      previous: '/old/a.jpg',
      source: 'lightbox',
    },
  }));
  expect(editor.isEditing).toBe(true);
  expect(input.value).toBe('/draft/a.jpg');

  // 3. Pressing Escape cancels back to /new/a.jpg with ZERO POSTs.
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
  await Promise.resolve();
  expect(fetchSpy).not.toHaveBeenCalled();
  expect(editor.isEditing).toBe(false);
  expect(editor._value).toBe('/new/a.jpg');
  expect(editor.dataset.rawName).toBe('/new/a.jpg');

  // 4. Open again, type /draft-submit/a.jpg, receive another external save /newer/a.jpg, then blur -> submits /draft-submit/a.jpg.
  pencil.click();
  const input2 = root.querySelector('input')!;
  input2.value = '/draft-submit/a.jpg';
  input2.dispatchEvent(new Event('input'));
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '82',
      field: 'name',
      value: '/newer/a.jpg',
      previous: '/new/a.jpg',
      source: 'lightbox',
    },
  }));
  expect(input2.value).toBe('/draft-submit/a.jpg');

  input2.dispatchEvent(new Event('blur'));
  await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(1));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  expect(sentNames).toEqual(['/draft-submit/a.jpg']);
  expect(editor._value).toBe('/draft-submit/a.jpg');
  expect(editor.dataset.rawName).toBe('/draft-submit/a.jpg');
});

it('rebuilds secondary detail-page card path links, plain->path upgrades, and popovers while leaving custom titles untouched and preserving focus (R11-5)', () => {
  document.title = 'main.jpg - mahresources';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=42" data-raw-name="main.jpg" data-raw-name-json="&quot;main.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">main.jpg</span>
      </inline-edit>
    </h1>
    <section id="notes-panel" class="list-container">
      <article class="card note-card">Note 1</article>
    </section>
    <section id="series-panel" class="list-container">
      <article id="sibling-card" class="card resource-card">
        <a data-lightbox-item data-resource-id="99" data-resource-name="/before/foo/file.png">Thumb</a>
        <h3 class="card-title">
          <span class="resource-name-path resource-name-path--card" data-resource-path-links="true" data-resource-path-id="99" data-resource-href="/resource?id=99">
            <span class="resource-name-path-dirs">
              <span class="resource-name-path-sep">/</span><a href="/resources?NamePrefix=%2Fbefore%2F" class="resource-name-path-link">before</a><span class="resource-name-path-sep">/</span><a href="/resources?NamePrefix=%2Fbefore%2Ffoo%2F" class="resource-name-path-link">foo</a><span class="resource-name-path-sep">/</span>
            </span>
            <span class="resource-name-path-target">
              <a href="/resource?id=99" class="resource-name-path-leaf-link">file.png</a>
            </span>
          </span>
        </h3>
        <button type="button" popovertarget="resource-path-popover-99" class="resource-name-path-simple-trigger" aria-label="Path segments for /before/foo/file.png">Path</button>
        <div id="resource-path-popover-99" popover="auto" class="resource-name-path-popover">
          <div class="resource-name-path-popover-body">
            <span class="resource-name-path resource-name-path--card" data-resource-path-links="true" data-resource-path-id="99" data-resource-href="/resource?id=99">
              <span class="resource-name-path-dirs">
                <span class="resource-name-path-sep">/</span><a href="/resources?NamePrefix=%2Fbefore%2F" class="resource-name-path-link">before</a><span class="resource-name-path-sep">/</span>
              </span>
              <span class="resource-name-path-target">
                <a href="/resource?id=99" class="resource-name-path-leaf-link">file.png</a>
              </span>
            </span>
          </div>
        </div>
      </article>
      <article id="plain-sibling-card" class="card resource-card">
        <h3 class="card-title">
          <a href="/resource?id=100" data-resource-path-links="true" data-resource-path-id="100" data-resource-href="/resource?id=100" title="plain.jpg">plain.jpg</a>
        </h3>
      </article>
      <article id="custom-title-card" class="card resource-card">
        <h3 class="card-title">
          <a href="/resource?id=99" title="/before/foo/file.png"><strong>Custom Styled 99</strong></a>
        </h3>
      </article>
    </section>
  `;

  const mainEditor = document.querySelector<HTMLElement>('inline-edit')!;
  const siblingCard = document.querySelector<HTMLElement>('#sibling-card')!;
  const customCardTitle = document.querySelector<HTMLElement>('#custom-title-card .card-title')!;
  const trigger99 = document.querySelector<HTMLButtonElement>('button[popovertarget="resource-path-popover-99"]')!;
  const popover99 = document.querySelector<HTMLElement>('#resource-path-popover-99')!;

  // Focus the /before/ directory link on the sibling card before renaming.
  const oldBeforeLink = siblingCard.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Fbefore%2F"]')!;
  oldBeforeLink.focus();
  expect(document.activeElement).toBe(oldBeforeLink);

  // 1. Path -> path rename on secondary sibling ID 99.
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '99',
      field: 'name',
      value: '/after/foo/file.png',
      previous: '/before/foo/file.png',
      source: 'lightbox',
    },
  }));

  // Main detail heading stays untouched.
  expect(mainEditor.dataset.rawName).toBe('main.jpg');
  expect(document.title).toBe('main.jpg - mahresources');

  // Sibling card path links and leaf href updated cleanly.
  const siblingTitle = siblingCard.querySelector<HTMLElement>('.card-title')!;
  expect([...siblingTitle.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%2Fafter%2F',
    '/resources?NamePrefix=%2Fafter%2Ffoo%2F',
  ]);
  const newLeaf99 = siblingTitle.querySelector<HTMLAnchorElement>('a.resource-name-path-leaf-link')!;
  expect(newLeaf99.getAttribute('href')).toBe('/resource?id=99');
  expect(newLeaf99.textContent).toBe('file.png');
  // Removed /before/ focus falls back to the sibling's leaf link instead of BODY.
  expect(document.activeElement).toBe(newLeaf99);

  // Contact-sheet trigger aria-label and popover body also updated.
  expect(trigger99.getAttribute('aria-label')).toBe('Path segments for /after/foo/file.png');
  expect([...popover99.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%2Fafter%2F',
    '/resources?NamePrefix=%2Fafter%2Ffoo%2F',
  ]);

  // Custom title card (without data-resource-path-links) stays completely untouched.
  expect(customCardTitle.innerHTML).toContain('<strong>Custom Styled 99</strong>');

  // 2. Surviving prefix link keeps focus across another path->path rename.
  const afterLink = siblingTitle.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Fafter%2F"]')!;
  afterLink.focus();
  expect(document.activeElement).toBe(afterLink);
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '99',
      field: 'name',
      value: '/after/bar/next.png',
      previous: '/after/foo/file.png',
      source: 'lightbox',
    },
  }));
  const survivingAfterLink = siblingTitle.querySelector<HTMLAnchorElement>('a[href="/resources?NamePrefix=%2Fafter%2F"]')!;
  expect(survivingAfterLink).not.toBe(afterLink);
  expect(document.activeElement).toBe(survivingAfterLink);

  // 3. Path -> plain downgrade on sibling ID 99 keeps sync attributes and moves focus to the plain <a>.
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '99',
      field: 'name',
      value: 'plain99.png',
      previous: '/after/bar/next.png',
      source: 'lightbox',
    },
  }));
  const plain99Link = siblingTitle.querySelector<HTMLAnchorElement>('a[data-resource-path-links="true"][data-resource-path-id="99"]')!;
  expect(plain99Link).not.toBeNull();
  expect(plain99Link.getAttribute('href')).toBe('/resource?id=99');
  expect(plain99Link.textContent).toBe('plain99.png');
  expect(document.activeElement).toBe(plain99Link);

  // 4. Plain -> path upgrade on secondary card ID 100 preserves focus onto the new leaf link.
  const plainCardTitle = document.querySelector<HTMLElement>('#plain-sibling-card .card-title')!;
  const plainLink100 = plainCardTitle.querySelector<HTMLAnchorElement>('a')!;
  plainLink100.focus();
  expect(document.activeElement).toBe(plainLink100);
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '100',
      field: 'name',
      value: '/upgraded/sub/photo.jpg',
      previous: 'plain.jpg',
      source: 'lightbox',
    },
  }));
  expect([...plainCardTitle.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%2Fupgraded%2F',
    '/resources?NamePrefix=%2Fupgraded%2Fsub%2F',
  ]);
  const upgradedLeaf100 = plainCardTitle.querySelector<HTMLAnchorElement>('a.resource-name-path-leaf-link')!;
  expect(upgradedLeaf100.getAttribute('href')).toBe('/resource?id=100');
  expect(upgradedLeaf100.textContent).toBe('photo.jpg');
  expect(document.activeElement).toBe(upgradedLeaf100);
});

it('submits an explicitly edited rename back to original value A after an intervening external commit B (R11-7)', async () => {
  const sentNames: string[] = [];
  let resolveExternalB!: (res: Response) => void;
  let resolveHeadingA!: (res: Response) => void;
  const fetchSpy = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
    const body = init?.body as FormData;
    sentNames.push(String(body.get('Name') ?? body.get('name') ?? ''));
    if (sentNames.length === 1) {
      return new Promise<Response>(r => { resolveExternalB = r; });
    }
    return new Promise<Response>(r => { resolveHeadingA = r; });
  });
  vi.stubGlobal('fetch', fetchSpy);

  document.title = '/orig/a.jpg - mahresources';
  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit name="name" post="/v1/resource/editName?id=85" data-raw-name="/orig/a.jpg" data-raw-name-json="&quot;/orig/a.jpg&quot;" data-resource-path-heading="true">
        <span slot="display">/orig/a.jpg</span>
      </inline-edit>
    </h1>
    <span data-entity-field="name" data-resource-path-links="true" data-raw-name="/orig/a.jpg" data-raw-name-json="&quot;/orig/a.jpg&quot;">/orig/a.jpg</span>
  `;

  const editor = document.querySelector('inline-edit') as HTMLElement & { isEditing: boolean; _value: string };
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;
  const meta = document.querySelector<HTMLElement>('[data-entity-field="name"]')!;

  // 1. Delayed external lightbox rename A -> B is in flight.
  const externalReq = fetch('/v1/resource/editName?id=85', {
    method: 'POST',
    body: (() => { const fd = new FormData(); fd.append('Name', '/external/b.jpg'); return fd; })(),
  });
  expect(sentNames).toEqual(['/external/b.jpg']);

  // 2. Open heading editor while A is still displayed and type draft C (dirty = true).
  pencil.click();
  const input = root.querySelector('input')!;
  expect(input.value).toBe('/orig/a.jpg');
  input.value = '/draft/c.jpg';
  input.dispatchEvent(new Event('input'));

  // 3. External rename B commits -> _originalValue becomes B while dirty draft C stays in input.
  resolveExternalB(new Response('{}', { status: 200 }));
  await externalReq;
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '85',
      field: 'name',
      value: '/external/b.jpg',
      previous: '/orig/a.jpg',
      source: 'lightbox',
    },
  }));
  expect(editor.isEditing).toBe(true);
  expect(input.value).toBe('/draft/c.jpg');

  // 4. User explicitly types original value A back and presses Enter -> MUST POST A (not silently discard!).
  input.value = '/orig/a.jpg';
  input.dispatchEvent(new Event('input'));
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));

  await vi.waitFor(() => expect(sentNames).toEqual(['/external/b.jpg', '/orig/a.jpg']));
  resolveHeadingA(new Response('{}', { status: 200 }));
  await vi.waitFor(() => expect(pencil.hasAttribute('aria-disabled')).toBe(false));

  expect(fetchSpy).toHaveBeenCalledTimes(2);
  expect(sentNames).toEqual(['/external/b.jpg', '/orig/a.jpg']);
  expect(editor._value).toBe('/orig/a.jpg');
  expect(editor.dataset.rawName).toBe('/orig/a.jpg');
  expect(JSON.parse(editor.dataset.rawNameJson!)).toBe('/orig/a.jpg');
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => a.getAttribute('href'))).toEqual([
    '/resources?NamePrefix=%2Forig%2F',
  ]);
  expect(meta.dataset.rawName).toBe('/orig/a.jpg');
  expect(document.title).toBe('/orig/a.jpg - mahresources');

  // 5. Conversely, editing to the ALREADY-committed value sends 0 extra POSTs.
  pencil.click();
  const input2 = root.querySelector('input')!;
  input2.value = '/temp/d.jpg';
  input2.dispatchEvent(new Event('input'));
  input2.value = '/orig/a.jpg';
  input2.dispatchEvent(new Event('input'));
  input2.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  await Promise.resolve();
  expect(fetchSpy).toHaveBeenCalledTimes(2);
});

it('reconciles contact-sheet card caption, Path trigger, popover, and focus across path<->plain transitions (R12-8)', () => {
  document.body.innerHTML = `
    <section class="list-container">
      <article id="simple-path-card" class="card resource-card">
        <div data-entity='{}'>
          <header class="card-header card-header--compact">
            <div class="card-title-section">
              <h2 class="card-title">
                <a href="/resource?id=51" data-resource-simple-caption="true" data-resource-path-id="51" title="/foo/bar/x.jpg">/foo/bar/x.jpg</a>
              </h2>
            </div>
          </header>
          <button type="button" popovertarget="resource-path-popover-51" class="resource-name-path-simple-trigger" aria-label="Path segments for /foo/bar/x.jpg">Path</button>
          <div id="resource-path-popover-51" popover="auto" class="resource-name-path-popover" role="region" aria-labelledby="resource-path-popover-title-51">
            <div class="resource-name-path-popover-header">
              <span id="resource-path-popover-title-51" class="resource-name-path-popover-title">Path segments</span>
              <button type="button" popovertarget="resource-path-popover-51" popovertargetaction="hide" class="resource-name-path-popover-close" aria-label="Close path segments">Close</button>
            </div>
            <div class="resource-name-path-popover-body">
              <span class="resource-name-path resource-name-path--card" data-resource-path-links="true" data-resource-path-id="51" data-resource-href="/resource?id=51">
                <span class="resource-name-path-dirs">
                  <span class="resource-name-path-sep">/</span><a href="/resources?NamePrefix=%2Ffoo%2F" class="resource-name-path-link">foo</a><span class="resource-name-path-sep">/</span><a href="/resources?NamePrefix=%2Ffoo%2Fbar%2F" class="resource-name-path-link">bar</a><span class="resource-name-path-sep">/</span>
                </span>
                <span class="resource-name-path-target">
                  <a href="/resource?id=51" class="resource-name-path-leaf-link">x.jpg</a>
                </span>
              </span>
            </div>
          </div>
        </div>
      </article>
      <article id="simple-plain-card" class="card resource-card">
        <div data-entity='{}'>
          <header class="card-header card-header--compact">
            <div class="card-title-section">
              <h2 class="card-title">
                <a href="/resource?id=52" data-resource-simple-caption="true" data-resource-path-id="52" title="plain.jpg">plain.jpg</a>
              </h2>
            </div>
          </header>
        </div>
      </article>
      <article id="simple-custom-card" class="card resource-card">
        <div data-entity='{}'>
          <header class="card-header card-header--compact">
            <div class="card-title-section">
              <h2 class="card-title">
                <a href="/resource?id=51" title="/foo/bar/x.jpg"><strong>Custom Title 51</strong></a>
              </h2>
            </div>
          </header>
        </div>
      </article>
    </section>
  `;

  const pathCard = document.querySelector<HTMLElement>('#simple-path-card')!;
  const pathCaption = pathCard.querySelector<HTMLAnchorElement>('[data-resource-simple-caption="true"]')!;
  const plainCard = document.querySelector<HTMLElement>('#simple-plain-card')!;
  const plainCaption = plainCard.querySelector<HTMLAnchorElement>('[data-resource-simple-caption="true"]')!;
  const customCard = document.querySelector<HTMLElement>('#simple-custom-card')!;

  // 1. Path -> plain: focus inside popover restores to caption, trigger + popover removed, custom card untouched.
  const popoverLink = pathCard.querySelector<HTMLAnchorElement>('#resource-path-popover-51 a.resource-name-path-link')!;
  popoverLink.focus();
  expect(document.activeElement).toBe(popoverLink);

  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '51',
      field: 'name',
      value: 'plain.jpg',
      previous: '/foo/bar/x.jpg',
      source: 'lightbox',
    },
  }));

  expect(pathCaption.textContent).toBe('plain.jpg');
  expect(pathCaption.getAttribute('title')).toBe('plain.jpg');
  expect(pathCard.querySelector('button.resource-name-path-simple-trigger')).toBeNull();
  expect(pathCard.querySelector('#resource-path-popover-51')).toBeNull();
  expect(document.activeElement).toBe(pathCaption);
  expect(customCard.querySelector('.card-title')!.innerHTML).toContain('<strong>Custom Title 51</strong>');
  expect(customCard.querySelector('button.resource-name-path-simple-trigger')).toBeNull();

  // 2. Plain -> path: caption updated, Path trigger and popover created after .card-header with clickable segments.
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '52',
      field: 'name',
      value: '/foo/bar/x.jpg',
      previous: 'plain.jpg',
      source: 'lightbox',
    },
  }));

  expect(plainCaption.textContent).toBe('/foo/bar/x.jpg');
  expect(plainCaption.getAttribute('title')).toBe('/foo/bar/x.jpg');
  const header52 = plainCard.querySelector('header.card-header')!;
  const trigger52 = plainCard.querySelector<HTMLButtonElement>('button.resource-name-path-simple-trigger')!;
  const popover52 = plainCard.querySelector<HTMLElement>('#resource-path-popover-52')!;
  expect(trigger52).not.toBeNull();
  expect(popover52).not.toBeNull();
  expect(header52.nextElementSibling).toBe(trigger52);
  expect(trigger52.nextElementSibling).toBe(popover52);
  expect(trigger52.getAttribute('popovertarget')).toBe('resource-path-popover-52');
  expect(trigger52.getAttribute('aria-label')).toBe('Path segments for /foo/bar/x.jpg');
  expect(trigger52.textContent).toBe('Path');
  expect(popover52.getAttribute('popover')).toBe('auto');
  expect(popover52.getAttribute('role')).toBe('region');
  expect(popover52.getAttribute('aria-labelledby')).toBe('resource-path-popover-title-52');
  expect(popover52.querySelector('#resource-path-popover-title-52')?.textContent).toBe('Path segments');
  expect(popover52.querySelector('button.resource-name-path-popover-close')?.getAttribute('popovertarget')).toBe('resource-path-popover-52');
  expect([...popover52.querySelectorAll('a.resource-name-path-link')].map(a => [a.textContent, a.getAttribute('href')])).toEqual([
    ['foo', '/resources?NamePrefix=%2Ffoo%2F'],
    ['bar', '/resources?NamePrefix=%2Ffoo%2Fbar%2F'],
  ]);
  const leaf52 = popover52.querySelector<HTMLAnchorElement>('a.resource-name-path-leaf-link')!;
  expect(leaf52.getAttribute('href')).toBe('/resource?id=52');
  expect(leaf52.textContent).toBe('x.jpg');

  // 3. Focusing the newly created trigger then downgrading back to plain moves focus to caption and removes trigger + popover.
  trigger52.focus();
  expect(document.activeElement).toBe(trigger52);
  window.dispatchEvent(new CustomEvent('inline-edit:saved', {
    detail: {
      entityType: 'resource',
      entityId: '52',
      field: 'name',
      value: 'back-to-plain.jpg',
      previous: '/foo/bar/x.jpg',
      source: 'lightbox',
    },
  }));
  expect(plainCaption.textContent).toBe('back-to-plain.jpg');
  expect(plainCaption.getAttribute('title')).toBe('back-to-plain.jpg');
  expect(plainCard.querySelector('button.resource-name-path-simple-trigger')).toBeNull();
  expect(plainCard.querySelector('#resource-path-popover-52')).toBeNull();
  expect(document.activeElement).toBe(plainCaption);
});

it('keeps clickable path links in resource custom-title heading when refreshTitle GET fails with 500 or rejects (R12-9)', async () => {
  const fetchSpy = vi.fn()
    // 1st rename POST succeeds, refresh GET returns 500
    .mockResolvedValueOnce(new Response('{}', { status: 200 }))
    .mockResolvedValueOnce(new Response('server error', { status: 500 }))
    // 2nd rename POST succeeds, refresh GET rejects with network error
    .mockResolvedValueOnce(new Response('{}', { status: 200 }))
    .mockRejectedValueOnce(new TypeError('network down'))
    // 3rd rename POST succeeds, refresh GET succeeds with custom title HTML
    .mockResolvedValueOnce(new Response('{}', { status: 200 }))
    .mockResolvedValueOnce(new Response(
      '<html><body><h1 id="page-title"><inline-edit post="/v1/resource/editName?id=61" name="name" data-raw-name="/ok/dir/z.jpg" data-raw-name-json="&quot;/ok/dir/z.jpg&quot;"><span slot="display"><em>Custom /ok/dir/z.jpg</em></span></inline-edit></h1></body></html>',
      { status: 200, headers: { 'Content-Type': 'text/html' } },
    ));
  vi.stubGlobal('fetch', fetchSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit post="/v1/resource/editName?id=61" name="name" data-refresh-title="true" data-entity-type="resource" data-field="name" data-raw-name="old.jpg" data-raw-name-json="&quot;old.jpg&quot;">
        <span slot="display"><em>Custom old.jpg</em></span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector<HTMLElement>('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  async function renameTo(nextName: string, expectedFetchCalls: number) {
    pencil.click();
    const input = root.querySelector('input')!;
    input.value = nextName;
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(expectedFetchCalls));
    // Flush microtasks so refreshTitle's catch/return settles.
    await new Promise((resolve) => setTimeout(resolve, 0));
  }

  // 1. Refresh GET returns 500 -> heading keeps clickable path links for foo and bar.
  await renameTo('/foo/bar/x.jpg', 2);
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => [a.textContent, a.getAttribute('href')])).toEqual([
    ['foo', '/resources?NamePrefix=%2Ffoo%2F'],
    ['bar', '/resources?NamePrefix=%2Ffoo%2Fbar%2F'],
  ]);
  expect(display.textContent).toBe('/foo/bar/x.jpg');

  // 2. Refresh GET rejects -> heading keeps clickable path links for baz and qux.
  await renameTo('/baz/qux/y.jpg', 4);
  expect([...display.querySelectorAll('a.resource-name-path-link')].map(a => [a.textContent, a.getAttribute('href')])).toEqual([
    ['baz', '/resources?NamePrefix=%2Fbaz%2F'],
    ['qux', '/resources?NamePrefix=%2Fbaz%2Fqux%2F'],
  ]);
  expect(display.textContent).toBe('/baz/qux/y.jpg');

  // 3. Refresh GET succeeds with valid custom title -> replaces fallback with refreshed custom title HTML.
  await renameTo('/ok/dir/z.jpg', 6);
  await vi.waitFor(() => expect(display.innerHTML).toBe('<em>Custom /ok/dir/z.jpg</em>'));
});

it('keeps plain text fallback on refreshTitle failure for non-resource custom-title headings (R12-9)', async () => {
  const fetchSpy = vi.fn()
    .mockResolvedValueOnce(new Response('{}', { status: 200 }))
    .mockResolvedValueOnce(new Response('server error', { status: 500 }));
  vi.stubGlobal('fetch', fetchSpy);

  document.body.innerHTML = `
    <h1 id="page-title">
      <inline-edit post="/v1/group/editName?id=7" name="name" data-raw-name="old" data-raw-name-json="&quot;old&quot;">
        <span slot="display"><em>Custom old</em></span>
      </inline-edit>
    </h1>
  `;

  const editor = document.querySelector<HTMLElement>('inline-edit')!;
  const root = editor.shadowRoot!;
  const pencil = root.querySelector('button')!;
  const display = editor.querySelector('[slot="display"]')!;

  pencil.click();
  const input = root.querySelector('input')!;
  input.value = '/foo/bar/x.jpg';
  input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
  await vi.waitFor(() => expect(fetchSpy).toHaveBeenCalledTimes(2));
  await new Promise((resolve) => setTimeout(resolve, 0));

  expect(display.querySelectorAll('a')).toHaveLength(0);
  expect(display.textContent).toBe('/foo/bar/x.jpg');
});
