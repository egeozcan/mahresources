// copyText puts text on the clipboard and reports whether it got there. It
// uses the async Clipboard API when the page has it and falls back to a
// hidden textarea and execCommand('copy') (plain-HTTP deployments have no
// navigator.clipboard). It never falls back to prompt(): the caller says
// "Copy failed" instead.
export async function copyText(text) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        try {
            await navigator.clipboard.writeText(text);
            return true;
        } catch {
            // Permission refused or not a secure context: try the fallback.
        }
    }
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.top = '-1000px';
    area.style.opacity = '0';
    const previous = document.activeElement;
    document.body.appendChild(area);
    area.select();
    let ok = false;
    try {
        ok = document.execCommand('copy');
    } catch {
        ok = false;
    } finally {
        area.remove();
        if (previous && typeof previous.focus === 'function') previous.focus();
    }
    return ok;
}
