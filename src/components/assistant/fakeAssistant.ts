// What tests of the chat need: /v1/assistant with answers queued per route, and a component
// with the few things Alpine gives it.
import { vi } from 'vitest';

export type Answer = { status?: number; body?: unknown } | 'offline' | 'silent';

export const HERE = { provider: 'custom', model: 'm', host: 'here.example', label: 'Here', unencrypted: false, images: true, pdf: true };
export const THERE = { ...HERE, provider: 'openai', host: 'there.example', label: 'There' };

export const chat = (more: any = {}) => ({
    id: 7, title: 'Recipes', state: '', problem: '', target: HERE, revision: 1, access: [], domains: [], entries: [], ...more,
});

export function fakeAssistant() {
    const answers: Record<string, Answer[]> = {};
    const calls: { route: string; body: any }[] = [];
    vi.stubGlobal('fetch', vi.fn((url: string, init: any = {}) => {
        const path = url.replace('/v1/assistant', '');
        const route = `${init.method || 'GET'} ${path.split('?')[0]}`;
        calls.push({ route: `${init.method || 'GET'} ${path}`, body: typeof init.body === 'string' ? JSON.parse(init.body) : init.body });
        const queue = answers[route] || [];
        // The last answer stays.
        const answer = queue.length > 1 ? queue.shift()! : queue[0] ?? { status: 404, body: { code: 'gone', error: 'It is not there.' } };
        return new Promise<Response>((resolve, reject) => {
            init.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
            if (answer === 'offline') reject(new TypeError('Failed to fetch'));
            else if (answer !== 'silent') resolve(new Response(JSON.stringify(answer.body ?? {}), { status: answer.status ?? 200 }));
        });
    }));
    return {
        calls,
        routes: () => calls.map((call) => call.route),
        last: (start: string) => calls.filter((call) => call.route.startsWith(start)).at(-1),
        answer(route: string, ...queue: Answer[]) { answers[route] = queue; },
    };
}

/** A component outside Alpine: watchers run when `changed` says so. */
export function mount<T extends object>(component: T, scope: object = {}) {
    const watchers: Record<string, (() => void)[]> = {};
    const mounted: any = Object.defineProperties({}, {
        ...Object.getOwnPropertyDescriptors(scope),
        ...Object.getOwnPropertyDescriptors(component),
    });
    Object.assign(mounted, {
        $el: document.getElementById('root'),
        $root: document.getElementById('root'),
        $watch: (name: string, run: () => void) => { (watchers[name] ||= []).push(run); },
        $nextTick: async (run?: () => void) => { await Promise.resolve(); run?.(); },
        $store: { confirmDialog: { ask: vi.fn(async () => true) }, entityPicker: { open: vi.fn() } },
        changed: () => Object.values(watchers).flat().forEach((run) => run()),
    });
    mounted.init?.();
    return mounted;
}
