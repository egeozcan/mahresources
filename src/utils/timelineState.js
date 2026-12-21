export const TIMELINE_PARAMS = ['timelineMode', 'timelineGranularity', 'timelineAnchor'];

export function deleteParamCaseInsensitive(params, targetName) {
    const lower = targetName.toLowerCase();
    for (const key of Array.from(params.keys())) {
        if (key.toLowerCase() === lower) {
            params.delete(key);
        }
    }
}

function getParamCaseInsensitive(params, targetName) {
    if (params.has(targetName)) {
        return params.get(targetName);
    }
    const lower = targetName.toLowerCase();
    for (const [key, value] of params.entries()) {
        if (key.toLowerCase() === lower) {
            return value;
        }
    }
    return null;
}

export function readTimelineState(search, today = new Date().toISOString().slice(0, 10)) {
    const params = new URLSearchParams(search);
    const mode = getParamCaseInsensitive(params, 'timelineMode');
    const granularity = getParamCaseInsensitive(params, 'timelineGranularity');
    const anchor = getParamCaseInsensitive(params, 'timelineAnchor') || '';
    const validDate = /^\d{4}-\d{2}-\d{2}$/.test(anchor)
        && !Number.isNaN(Date.parse(anchor))
        && new Date(anchor).toISOString().slice(0, 10) === anchor;
    return {
        timelineMode: mode === 'updated' ? 'updated' : 'created',
        granularity: ['week', 'month', 'year'].includes(granularity)
            ? granularity : 'month',
        anchor: validDate ? anchor : today,
    };
}

function resolveTimelineParams(stateOrUrl) {
    if (stateOrUrl instanceof URLSearchParams) {
        return Object.fromEntries(
            TIMELINE_PARAMS.map((name) => [name, getParamCaseInsensitive(stateOrUrl, name) || '']),
        );
    }
    if (stateOrUrl instanceof URL) {
        return resolveTimelineParams(stateOrUrl.searchParams);
    }
    if (typeof stateOrUrl === 'string') {
        if (stateOrUrl.startsWith('?')) {
            return resolveTimelineParams(new URLSearchParams(stateOrUrl));
        }
        try {
            return resolveTimelineParams(new URL(stateOrUrl, window.location.href).searchParams);
        } catch {
            return resolveTimelineParams(new URLSearchParams(stateOrUrl));
        }
    }
    if (stateOrUrl && typeof stateOrUrl === 'object') {
        return {
            timelineMode: stateOrUrl.timelineMode || '',
            timelineGranularity: stateOrUrl.timelineGranularity || stateOrUrl.granularity || '',
            timelineAnchor: stateOrUrl.timelineAnchor || stateOrUrl.anchor || '',
        };
    }
    return resolveTimelineParams(new URLSearchParams(window.location.search));
}

export function syncNamePrefixBarTimelineLinks(stateOrUrl) {
    if (typeof document === 'undefined' || typeof window === 'undefined') return;
    const links = document.querySelectorAll('[data-testid="name-prefix-bar"] a[href]');
    const expandButtons = document.querySelectorAll(
        '[data-testid="name-prefix-bar"] button.resource-name-path-expand, [data-testid="name-prefix-bar"] [data-path-query]',
    );
    if (!links.length && !expandButtons.length) return;

    const resolved = resolveTimelineParams(stateOrUrl);
    for (const link of links) {
        const rawHref = link.getAttribute('href');
        if (!rawHref) continue;
        let url;
        try {
            url = new URL(rawHref, window.location.href);
        } catch {
            continue;
        }
        TIMELINE_PARAMS.forEach((name) => deleteParamCaseInsensitive(url.searchParams, name));
        deleteParamCaseInsensitive(url.searchParams, 'page');
        for (const name of TIMELINE_PARAMS) {
            const val = resolved[name];
            if (typeof val === 'string' && val !== '') {
                url.searchParams.set(name, val);
            }
        }
        link.setAttribute('href', url.pathname + (url.search || '') + (url.hash || ''));
    }

    for (const btn of expandButtons) {
        const qParams = new URLSearchParams(btn.getAttribute('data-path-query') || '');
        TIMELINE_PARAMS.forEach((name) => deleteParamCaseInsensitive(qParams, name));
        deleteParamCaseInsensitive(qParams, 'page');
        for (const name of TIMELINE_PARAMS) {
            const val = resolved[name];
            if (typeof val === 'string' && val !== '') {
                qParams.set(name, val);
            }
        }
        const serialized = qParams.toString();
        if (serialized) {
            btn.setAttribute('data-path-query', serialized);
        } else {
            btn.removeAttribute('data-path-query');
        }
    }
}

// Chart state belongs in the URL so saved searches and ordinary links agree.
// Mirror it into the native GET form as well; MRQL submissions already keep URL state.
export function writeTimelineState(state) {
    const params = new URLSearchParams(window.location.search);
    const values = [state.timelineMode, state.granularity, state.anchor];
    const form = document.querySelector('aside form[aria-label^="Filter"]');
    TIMELINE_PARAMS.forEach((name, i) => {
        deleteParamCaseInsensitive(params, name);
        params.set(name, values[i]);
        if (!form) return;
        let input = form.querySelector(`input[name="${name}"]`);
        if (!input) {
            input = document.createElement('input');
            input.type = 'hidden';
            input.name = name;
            form.append(input);
        }
        input.value = values[i];
    });
    window.history.replaceState(window.history.state, '', `${window.location.pathname}?${params}${window.location.hash}`);
    syncNamePrefixBarTimelineLinks(params);
}
