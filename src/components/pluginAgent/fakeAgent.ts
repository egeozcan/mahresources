// The two sides the review window talks to, as tests need them: the server's routes
// (answers queued per route, calls recorded) and the sandboxed frame, which happy-dom
// does not load.
import { vi } from 'vitest';

export type Answer = { status?: number; body?: unknown } | 'offline' | 'silent';

export function fakeAgent() {
    const answers: Record<string, Answer[]> = {};
    const calls: { route: string; method: string; body: any; keepalive: boolean; url: string }[] = [];
    const frames: HTMLIFrameElement[] = [];
    const frameWindow = { location: { replace: vi.fn() }, postMessage: vi.fn() };

    // Not a real <iframe>: happy-dom would report every address it does not load.
    const create = document.createElement.bind(document);
    vi.spyOn(document, 'createElement').mockImplementation(((tag: string, options?: any) => {
        if (tag !== 'iframe') return create(tag, options);
        const frame = Object.assign(create('fake-frame'), { src: '', contentWindow: frameWindow, tabIndex: 0 });
        frames.push(frame as unknown as HTMLIFrameElement);
        return frame;
    }) as any);

    const fetchMock = vi.fn((url: string, init: any = {}) => {
        const route = /\/agent\/(\w+)/.exec(url)![1];
        const body = typeof init.body === 'string' ? JSON.parse(init.body) : init.body;
        calls.push({ route, method: init.method, body, keepalive: !!init.keepalive, url });
        const queue = answers[route] || [];
        // The last answer stays: a poll goes on getting it.
        const answer = queue.length > 1 ? queue.shift()! : queue[0] ?? { body: {} };
        return new Promise<Response>((resolve, reject) => {
            init.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
            if (answer === 'offline') reject(new TypeError('Failed to fetch'));
            else if (answer !== 'silent') {
                resolve(new Response(answer.body === undefined ? '<html></html>' : JSON.stringify(answer.body), { status: answer.status ?? 200 }));
            }
        });
    });
    vi.stubGlobal('fetch', fetchMock);

    return {
        calls,
        frameWindow,
        get frame() { return frames[0]; },
        frames,
        answer(route: string, ...queue: Answer[]) { answers[route] = queue; },
        routes: () => calls.map((call) => call.route),
        count: (route: string) => calls.filter((call) => call.route === route).length,
        last: (route: string) => calls.filter((call) => call.route === route).at(-1),
        /** What the frame's own script does: a message whose source is the frame's window. */
        say(message: object, source: unknown = frameWindow) {
            const event = new Event('message');
            Object.assign(event, { data: { mahAgent: 1, ...message }, source, origin: 'null' });
            window.dispatchEvent(event);
        },
    };
}

export const settle = () => vi.advanceTimersByTimeAsync(0);
export const seconds = (n: number) => vi.advanceTimersByTimeAsync(n * 1000);
export const theDialog = () => document.querySelector('dialog.agent-window') as HTMLDialogElement;
export const theLine = () => {
    const panel = theDialog()?.querySelector('.agent-window-panel') as HTMLElement;
    return panel && !panel.hidden ? panel.querySelector('[role="status"]')!.textContent : null;
};
export const theButton = (name: string) =>
    [...theDialog().querySelectorAll('button')].find((button) => !button.hidden && button.textContent === name) as HTMLButtonElement;
