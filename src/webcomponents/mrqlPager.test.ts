// @vitest-environment happy-dom

// [mrql pager="true"]: what differs from [calendar], whose test covers the
// shared round trip. Pagers can sit inside another pager's results, and several
// share a page.
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

const reloadInto = vi.fn();
vi.mock('./deferredShortcodes.js', () => ({ reloadInto: (...args: any[]) => reloadInto(...args) }));

let announce: ReturnType<typeof vi.fn>;

beforeAll(async () => {
  await import('./mrqlPager.js');
});

beforeEach(() => {
  announce = vi.fn();
  (window as any).mahAnnounce = announce;
  reloadInto.mockReset();
});

afterEach(() => {
  document.body.innerHTML = '';
});

function pager(page: string, { prev = true, next = true, body = 'rows' } = {}) {
  const bar =
    prev || next
      ? `<nav class="mrql-pager-bar" aria-label="Result pages">` +
        (prev ? `<button type="button" data-mrql-page="prev">Previous</button>` : '') +
        `<span>${page}</span>` +
        (next ? `<button type="button" data-mrql-page="next">Next</button>` : '') +
        `</nav>`
      : '';
  return (
    `<mrql-pager data-status="Showing ${page}"` +
    (prev ? ` data-prev-token="prev-of-${page}"` : '') +
    (next ? ` data-next-token="next-of-${page}"` : '') +
    `><div class="mrql-results">${body}</div>${bar}</mrql-pager>`
  );
}

function landing(html: string) {
  reloadInto.mockImplementation(async (_host: HTMLElement, content: HTMLElement, _token: string, _stale: any, beforeSwap: (html: string) => boolean) => {
    if (beforeSwap(html) === false) return false;
    content.innerHTML = html;
    return true;
  });
}

// As a browser inserts parsed markup: each element connects with its children.
function show(html: string) {
  const parsed = document.createElement('template');
  parsed.innerHTML = html;
  document.body.append(parsed.content);
}

const settle = () => new Promise((r) => setTimeout(r, 0));
const pagers = () => Array.from(document.querySelectorAll<HTMLElement>('mrql-pager'));
const button = (host: Element, dir: string) => host.querySelector<HTMLButtonElement>(`:scope > nav > [data-mrql-page="${dir}"]`)!;
const labels = () => Array.from(document.querySelectorAll('nav')).map((n) => n.getAttribute('aria-label'));

describe('mrql-pager', () => {
  it('swaps in the next page, keeps focus on Next and announces the range', async () => {
    show(pager('1-2 of 9', { prev: false }));
    landing(pager('3-4 of 9'));
    button(pagers()[0], 'next').click();
    await settle();
    expect(reloadInto.mock.calls[0][2]).toBe('next-of-1-2 of 9');
    expect(pagers()).toHaveLength(1);
    expect(document.activeElement).toBe(button(pagers()[0], 'next'));
    expect(announce).toHaveBeenCalledWith('Showing 3-4 of 9', { assertive: false });
  });

  it('moves focus to the bar when the button used is gone', async () => {
    show(pager('1-2 of 3', { prev: false }));
    landing(pager('3 of 3', { next: false }));
    button(pagers()[0], 'next').click();
    await settle();
    expect(document.activeElement).toBe(document.querySelector('nav'));
  });

  it('moves focus into the block when one page is left and the bar is gone', async () => {
    show(pager('3 of 3', { next: false }));
    landing(pager('1-2 of 2', { prev: false, next: false }));
    button(pagers()[0], 'prev').click();
    await settle();
    expect(pagers()[0].contains(document.activeElement)).toBe(true);
  });

  it('keeps the page, untouched, when the response is an error', async () => {
    show(pager('1-2 of 9', { prev: false }));
    const results = document.querySelector('.mrql-results');
    landing('<div class="mrql-results mrql-error">no such column</div>');
    button(pagers()[0], 'next').click();
    await settle();
    expect(document.querySelector('.mrql-results')).toBe(results);
    expect(document.activeElement).toBe(button(pagers()[0], 'next'));
    expect(announce).toHaveBeenCalledWith('Could not load these results', { assertive: true });
  });

  it('swaps only the pager whose button was used', async () => {
    show(`${pager('1-2 of 9', { prev: false })}<div>${pager('1-5 of 50', { prev: false })}</div>`);
    const first = pagers()[0];
    landing(pager('6-10 of 50'));
    button(pagers()[1], 'next').click();
    await settle();
    expect(reloadInto.mock.calls[0][2]).toBe('next-of-1-5 of 50');
    expect(pagers()[0]).toBe(first);
    expect(pagers()[1].dataset.status).toBe('Showing 6-10 of 50');
  });

  it('works for a pager inside another pager\'s results', async () => {
    const inner = `<article>${pager('1-3 of 7', { prev: false })}</article>`;
    show(pager('1-2 of 9', { prev: false, body: inner }));
    const [outer, nested] = pagers();
    landing(pager('4-6 of 7'));
    button(nested, 'next').click();
    await settle();
    expect(reloadInto).toHaveBeenCalledTimes(1);
    expect(reloadInto.mock.calls[0][0]).toBe(nested);

    // A new outer page: focus stays on the outer Next, not on the one inside.
    landing(pager('3-4 of 9', { body: `<article>${pager('1-3 of 8', { prev: false })}</article>` }));
    button(outer, 'next').click();
    await settle();
    expect(reloadInto).toHaveBeenCalledTimes(2);
    expect(document.activeElement).toBe(button(pagers()[0], 'next'));
    landing(pager('4-6 of 8'));
    button(pagers()[1], 'next').click();
    await settle();
    expect(reloadInto).toHaveBeenCalledTimes(3);
    expect(pagers()[1].dataset.status).toBe('Showing 4-6 of 8');
  });

  it('gives each bar on the page its own name, and keeps it over a swap', async () => {
    show(pager('1-2 of 9', { prev: false }) + pager('1-5 of 50', { prev: false }) + pager('all', { prev: false, next: false }));
    expect(labels()).toEqual(['Result pages', 'Result pages (2)']);
    landing(pager('3-4 of 9'));
    button(pagers()[0], 'next').click();
    await settle();
    expect(labels()).toEqual(['Result pages', 'Result pages (2)']);
    landing(pager('6-10 of 50'));
    button(pagers()[1], 'next').click();
    await settle();
    expect(labels()).toEqual(['Result pages', 'Result pages (2)']);
  });

  it('keeps the names apart when a region around the bars is rendered again', async () => {
    const region = (page: string) => `<section>${pager(page, { prev: false })}${pager(`${page}0`, { prev: false })}</section>`;
    show(pager('all of 4', { prev: false }) + region('1-2 of 9'));
    const names = ['Result pages', 'Result pages (2)', 'Result pages (3)'];
    expect(labels()).toEqual(names);
    // As [autorefresh] and [reload] do it.
    const fresh = document.createElement('template');
    fresh.innerHTML = region('1-2 of 8');
    document.querySelector('section')!.replaceChildren(...fresh.content.firstElementChild!.childNodes);
    expect(labels()).toEqual(names);
    // As a page morph does it: the elements stay, with the server's names.
    document.querySelectorAll('nav').forEach((nav) => nav.setAttribute('aria-label', 'Result pages'));
    pagers().forEach((el) => (el as any).refreshFromMorph(el));
    await settle();
    expect(labels()).toEqual(names);
  });

  describe('when the reader moved on while the page was loading', () => {
    let answer: (html: string) => void;
    let fail: (e: Error) => void;

    // The round trip ends only when the test says so.
    function pending() {
      reloadInto.mockImplementation((_host: HTMLElement, content: HTMLElement, _token: string, _stale: any, beforeSwap: (html: string) => boolean) =>
        new Promise((resolve, reject) => {
          fail = reject;
          answer = (html) => {
            if (beforeSwap(html) === false) return resolve(false);
            content.innerHTML = html;
            resolve(true);
          };
        }));
    }

    function pressPrevThenLeave() {
      show(`${pager('5-6 of 9')}<button id="other">Other</button>`);
      pending();
      const prev = button(pagers()[0], 'prev');
      prev.focus();
      prev.click();
      const other = document.getElementById('other')!;
      other.focus();
      return other;
    }

    it('leaves focus where they went, and still says what is shown', async () => {
      const other = pressPrevThenLeave();
      answer(pager('3-4 of 9'));
      await settle();
      expect(pagers()[0].dataset.status).toBe('Showing 3-4 of 9');
      expect(document.activeElement).toBe(other);
      expect(announce).toHaveBeenCalledWith('Showing 3-4 of 9', { assertive: false });
    });

    it.each(['an error marker', 'a lost connection'])('leaves it there after %s too', async (how) => {
      const other = pressPrevThenLeave();
      if (how === 'a lost connection') fail(new Error('offline'));
      else answer('<div class="mrql-error">no such column</div>');
      await settle();
      expect(document.activeElement).toBe(other);
      expect(announce).toHaveBeenCalledWith('Could not load these results', { assertive: true });
    });

    it('moves it to the new button when they only moved inside the block', async () => {
      show(pager('5-6 of 9', { body: '<a href="/note?id=1">A note</a>' }));
      pending();
      button(pagers()[0], 'next').click();
      document.querySelector('a')!.focus();
      answer(pager('7-8 of 9'));
      await settle();
      expect(document.activeElement).toBe(button(pagers()[0], 'next'));
    });
  });
});
