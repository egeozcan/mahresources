/** @vitest-environment happy-dom */
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { loadImageCompare } from './imageCompareLoader.js';

const TAG = 'y11n-image-compare';

/** A stand-in for the package: a registered class and its export */
function fakePackage(tag = TAG) {
  class FakeCompare extends HTMLElement {
    diffSummary: unknown = null;
  }
  if (!customElements.get(tag)) customElements.define(tag, FakeCompare);
  return { Y11nImageCompare: customElements.get(tag) };
}

function slotHtml(attrs: Record<string, string> = {}) {
  const base: Record<string, string> = {
    'data-label': 'Image comparison: A and B',
    'data-version-1': '11',
    'data-title-1': 'Version A',
    'data-version-2': '12',
    'data-title-2': 'Version B',
    ...attrs,
  };
  const attrText = Object.entries(base)
    .map(([k, v]) => `${k}="${v.replace(/"/g, '&quot;')}"`)
    .join(' ');
  return `<div class="compare-page"><div class="compare-image-slot" data-compare-image ${attrText}><p class="compare-image-failure" role="status"></p></div></div>`;
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('image compare loader', () => {
  let stop: (() => void) | undefined;
  beforeEach(() => {
    document.body.innerHTML = '';
  });
  afterEach(() => {
    stop?.();
    stop = undefined;
    vi.restoreAllMocks();
  });

  test('no placeholder: the importer is never called', async () => {
    const importer = vi.fn();
    stop = loadImageCompare(document, importer);
    await flush();
    expect(importer).not.toHaveBeenCalled();
  });

  test('a foreign y11n-image-compare elsewhere neither imports nor mounts', async () => {
    document.body.innerHTML = `<${TAG}></${TAG}><div class="compare-image-slot" data-compare-image data-version-1="1" data-version-2="2" data-title-1="a" data-title-2="b"></div>`;
    const importer = vi.fn();
    stop = loadImageCompare(document, importer);
    await flush();
    expect(importer).not.toHaveBeenCalled();
  });

  test('mounts the page placeholder once, with the documented attributes and figures; a copy is ignored', async () => {
    document.body.innerHTML = slotHtml() + slotHtml({ 'data-version-1': '21' });
    const importer = vi.fn(async () => fakePackage());
    stop = loadImageCompare(document, importer);
    await flush();
    await flush();
    expect(importer).toHaveBeenCalledTimes(1);
    const els = document.querySelectorAll(TAG);
    // Only the first placeholder owns the banner: a copy of the markup gets no second writer
    expect(els).toHaveLength(1);
    const el = els[0]!;
    expect(el.parentElement!.getAttribute('data-version-1')).toBe('11');
    expect(el.getAttribute('theme')).toBe('light');
    expect(el.hasAttribute('measure-diff')).toBe(true);
    expect(el.getAttribute('fit')).toBe('none');
    expect(el.getAttribute('fit-reference')).toBe('largest');
    expect(el.getAttribute('label')).toBe('Image comparison: A and B');
    const imgs = [...el.querySelectorAll('figure > img')];
    expect(imgs.map((i) => i.getAttribute('src'))).toEqual([
      '/v1/resource/version/file?versionId=11',
      '/v1/resource/version/file?versionId=12',
    ]);
    expect([...el.querySelectorAll('figcaption')].map((c) => c.textContent)).toEqual(['Version A', 'Version B']);
  });

  test('a morph that empties the fallback gets it back, from the current attributes', async () => {
    document.body.innerHTML = slotHtml();
    vi.spyOn(console, 'error').mockImplementation(() => {});
    stop = loadImageCompare(document, () => Promise.reject(new Error('chunk failed')));
    await flush();
    await flush();
    const slot = document.querySelector('.compare-image-slot')!;
    // What Alpine Morph does with incoming markup that holds only the empty placeholder
    slot.setAttribute('data-title-1', 'Renamed A');
    slot.querySelector('.compare-image-downloads')!.remove();
    slot.querySelector('.compare-image-failure')!.textContent = '';
    await flush();
    await flush();
    expect(slot.querySelector('.compare-image-failure')!.textContent).toBe('The image comparison could not load.');
    expect(slot.querySelector('.compare-image-downloads a')!.textContent).toBe('Download Renamed A');
  });

  test('a morph during the import mounts the attributes current when it resolves', async () => {
    document.body.innerHTML = slotHtml();
    let resolve!: (v: unknown) => void;
    stop = loadImageCompare(document, () => new Promise((r) => (resolve = r)));
    await flush();
    document.querySelector('.compare-image-slot')!.setAttribute('data-title-2', 'Renamed B');
    resolve(fakePackage());
    await flush();
    await flush();
    expect([...document.querySelectorAll('figcaption')].map((c) => c.textContent)).toEqual(['Version A', 'Renamed B']);
  });

  test('titles are set as text, never parsed as HTML', async () => {
    document.body.innerHTML = slotHtml({ 'data-title-1': '"><img src=x onerror=window.__xss=1>' });
    stop = loadImageCompare(document, async () => fakePackage());
    await flush();
    await flush();
    const caption = document.querySelector('figcaption')!;
    expect(caption.textContent).toBe('"><img src=x onerror=window.__xss=1>');
    expect(caption.children).toHaveLength(0);
    expect(document.querySelectorAll('figure img')).toHaveLength(2);
  });

  test('a rejected import logs, does not throw, and shows the fallback with download links', async () => {
    document.body.innerHTML = slotHtml();
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    stop = loadImageCompare(document, () => Promise.reject(new Error('chunk failed')));
    await flush();
    await flush();
    expect(error).toHaveBeenCalled();
    expect(document.querySelector('.compare-image-failure')!.textContent).toBe('The image comparison could not load.');
    const links = [...document.querySelectorAll<HTMLAnchorElement>('.compare-image-downloads a')];
    expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['Download Version A', '/v1/resource/version/file?versionId=11'],
      ['Download Version B', '/v1/resource/version/file?versionId=12'],
    ]);
    expect(document.querySelector(TAG)).toBeNull();
  });

  test('a conflicting registration creates no element and binds nothing', async () => {
    document.body.innerHTML = slotHtml();
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});
    const writes: unknown[] = [];
    class Other extends HTMLElement {}
    const tag = TAG;
    const registered = customElements.get(tag) ?? (customElements.define(tag, Other), Other);
    // The package's export is a different class than the one registered
    class PackageClass extends HTMLElement {}
    stop = loadImageCompare(document, async () => ({ Y11nImageCompare: PackageClass }), (l: unknown) => writes.push(l));
    await flush();
    await flush();
    expect(registered).toBeDefined();
    expect(document.querySelector(TAG)).toBeNull();
    expect(error.mock.calls.some((c) => String(c[0]).includes('registered by another script'))).toBe(true);
    expect(document.querySelector('.compare-image-failure')!.textContent).toBe('The image comparison could not load.');
    expect(writes).toEqual([]);
  });

  test('a placeholder removed while the import is pending is never mounted', async () => {
    document.body.innerHTML = slotHtml();
    let resolve!: (v: unknown) => void;
    stop = loadImageCompare(document, () => new Promise((r) => (resolve = r)));
    await flush();
    document.body.innerHTML = '';
    resolve(fakePackage());
    await flush();
    await flush();
    expect(document.querySelector(TAG)).toBeNull();
  });

  test('only the bound host writes the label: ready writes it, stale and unavailable clear it', async () => {
    document.body.innerHTML = slotHtml();
    const writes: unknown[] = [];
    stop = loadImageCompare(document, async () => fakePackage(), (l: unknown) => writes.push(l));
    await flush();
    await flush();
    const el = document.querySelector(TAG)!;
    const fire = (target: EventTarget, detail: unknown) =>
      target.dispatchEvent(new CustomEvent('y11n-diff-change', { detail, bubbles: true, composed: true }));
    fire(el, { status: 'ready', label: '50%' });
    fire(el, { status: 'stale', label: null });
    fire(el, { status: 'ready', label: '~0.4% (sampled)' });
    fire(el, { status: 'unavailable', label: null, reason: 'load-failed' });
    // A descendant's bubbling event and a document-level one are ignored
    fire(el.querySelector('figure')!, { status: 'ready', label: '99%' });
    fire(document, { status: 'ready', label: '98%' });
    expect(writes).toEqual(['50%', null, '~0.4% (sampled)', null]);
  });

  test('a host removed by a morph is disposed (label cleared) and the re-rendered placeholder remounts', async () => {
    document.body.innerHTML = slotHtml();
    const writes: unknown[] = [];
    const importer = vi.fn(async () => fakePackage());
    stop = loadImageCompare(document, importer, (l: unknown) => writes.push(l));
    await flush();
    await flush();
    const first = document.querySelector(TAG)!;
    first.remove();
    await flush();
    await flush();
    await flush();
    expect(writes).toContain(null);
    const second = document.querySelector(TAG);
    expect(second).not.toBeNull();
    expect(second).not.toBe(first);
    expect(importer).toHaveBeenCalledTimes(1);
  });

  describe('three to six slots', () => {
    const slots = (n: number, extra: Record<string, string> = {}) => {
      const attrs: Record<string, string> = {};
      for (let i = 1; i <= n; i++) {
        attrs[`data-version-${i}`] = String(100 + i);
        attrs[`data-title-${i}`] = `Image ${i}`;
      }
      return { ...attrs, ...extra };
    };
    const versionsOf = () => [...document.querySelectorAll<HTMLImageElement>(`${TAG} figure img`)]
      .map((img) => new URL(img.src, 'http://x').searchParams.get('versionId'));

    test('mounts every figure in slot order, up to six', async () => {
      document.body.innerHTML = slotHtml(slots(6));
      stop = loadImageCompare(document, async () => fakePackage());
      await flush();
      await flush();
      expect(versionsOf()).toEqual(['101', '102', '103', '104', '105', '106']);
      expect([...document.querySelectorAll(`${TAG} figcaption`)].map((c) => c.textContent))
        .toEqual(['Image 1', 'Image 2', 'Image 3', 'Image 4', 'Image 5', 'Image 6']);
    });

    test('a set with a gap, or past six, is refused whole, never mounted as a prefix', async () => {
      const importer = vi.fn(async () => fakePackage());
      const gap = slots(4);
      delete gap['data-version-3'];
      delete gap['data-title-3'];
      const untitled = slots(3);
      delete untitled['data-title-3'];
      for (const attrs of [gap, slots(7), untitled]) {
        stop?.();
        document.body.innerHTML = slotHtml(attrs);
        stop = loadImageCompare(document, importer);
        await flush();
        await flush();
        expect(document.querySelector(TAG)).toBeNull();
      }
    });

    test('the fallback lists a download for every slot', async () => {
      document.body.innerHTML = slotHtml(slots(6));
      vi.spyOn(console, 'error').mockImplementation(() => {});
      stop = loadImageCompare(document, () => Promise.reject(new Error('chunk failed')));
      await flush();
      await flush();
      expect([...document.querySelectorAll('.compare-image-downloads a')].map((a) => a.textContent))
        .toEqual(['Image 1', 'Image 2', 'Image 3', 'Image 4', 'Image 5', 'Image 6'].map((t) => `Download ${t}`));
    });

    test('Changed Pixels names the measured pair from the diff event, only past two', async () => {
      const writes: unknown[][] = [];
      document.body.innerHTML = slotHtml(slots(3));
      stop = loadImageCompare(document, async () => fakePackage(), (...args: unknown[]) => writes.push(args));
      await flush();
      await flush();
      const el = document.querySelector(TAG)!;
      const fire = (detail: unknown) => el.dispatchEvent(new CustomEvent('y11n-diff-change', { detail }));
      fire({ status: 'ready', label: '12%', baseIndex: 2, compareIndex: 0 });
      fire({ status: 'stale', label: null, baseIndex: 2, compareIndex: 0 });
      fire({ status: 'ready', label: '12%', baseIndex: 1, compareIndex: 2 });
      expect(writes).toEqual([['12%', 'Image 3 vs Image 1'], [null, null], ['12%', 'Image 2 vs Image 3']]);

      stop();
      writes.length = 0;
      document.body.innerHTML = slotHtml();
      stop = loadImageCompare(document, async () => fakePackage(), (...args: unknown[]) => writes.push(args));
      await flush();
      await flush();
      document.querySelector(TAG)!.dispatchEvent(new CustomEvent('y11n-diff-change', { detail: { status: 'ready', label: '50%', baseIndex: 0, compareIndex: 1 } }));
      expect(writes).toEqual([['50%', null]]);
    });
  });

  test('invalid placeholder inputs are not mounted', async () => {
    document.body.innerHTML = slotHtml({ 'data-version-1': '1; DROP' });
    const importer = vi.fn(async () => fakePackage());
    stop = loadImageCompare(document, importer);
    await flush();
    expect(document.querySelector(TAG)).toBeNull();
  });
});
