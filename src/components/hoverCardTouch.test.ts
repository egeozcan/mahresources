// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { abortableFetchMock } = vi.hoisted(() => ({ abortableFetchMock: vi.fn() }));

vi.mock('../index.js', () => ({ abortableFetch: abortableFetchMock }));

import { setupHoverCard } from './hoverCard.js';

describe('hoverCard and the pointer', () => {
  let teardown: (() => void) | null = null;
  let link: HTMLAnchorElement;

  beforeEach(() => {
    vi.useFakeTimers();
    abortableFetchMock.mockReset();
    abortableFetchMock.mockReturnValue({ abort: vi.fn(), ready: new Promise(() => {}) });
    link = document.createElement('a');
    link.href = '/note?id=7';
    document.body.replaceChildren(link);
    teardown = setupHoverCard();
  });

  afterEach(() => {
    teardown?.();
    teardown = null;
    vi.useRealTimers();
    document.body.replaceChildren();
  });

  const send = (event: Event) => link.dispatchEvent(event);
  const pointer = (type: string, pointerType: string) => send(new PointerEvent(type, { bubbles: true, pointerType }));
  const over = () => send(new MouseEvent('mouseover', { bubbles: true }));
  const opened = () => {
    vi.advanceTimersByTime(1000);
    return abortableFetchMock.mock.calls.length > 0;
  };

  it('opens nothing for the mouseover and the focus that follow a tap', () => {
    pointer('pointerdown', 'touch');
    over();
    send(new FocusEvent('focusin', { bubbles: true }));
    expect(opened()).toBe(false);
  });

  it('opens nothing when the page moves a link under the place last tapped', () => {
    pointer('pointerdown', 'touch');
    vi.advanceTimersByTime(5000);
    pointer('pointerover', 'mouse');
    over();
    expect(opened()).toBe(false);
  });

  it('opens again once a mouse moves', () => {
    pointer('pointerdown', 'touch');
    pointer('pointermove', 'mouse');
    over();
    expect(opened()).toBe(true);
  });

  it('opens nothing when the page moves a link under a mouse that lies still', () => {
    document.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse' }));
    over();
    expect(opened()).toBe(false);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    over();
    expect(opened()).toBe(false);
    pointer('pointermove', 'mouse');
    over();
    expect(opened()).toBe(true);
  });

  it('opens again for focus moved with the keyboard', () => {
    pointer('pointerdown', 'touch');
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
    send(new FocusEvent('focusin', { bubbles: true }));
    expect(opened()).toBe(true);
  });
});
