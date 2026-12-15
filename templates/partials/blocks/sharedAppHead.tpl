{# Styles and the host bridge for the apps on a share page. Plain CSS here, not Tailwind, so the chrome never depends on the stylesheet scan finding classes in public/noteAppHost.js. #}
<style>
.note-app { margin: 0 0 1.5rem; }
.note-app-title { margin: 0 0 0.5rem; font-size: 1.25rem; font-weight: 700; color: #1c1917; }
.note-app-status { margin: 0.25rem 0; font-size: 0.875rem; color: #44403c; }
.note-app-status:empty { display: none; }
.note-app-frame { display: block; width: 100%; height: 320px; border: 0; background: #ffffff; }
.note-app-skip { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0; }
.note-app-skip:focus { position: static; width: auto; height: auto; margin: 0 0 0.5rem; padding: 0.25rem 0.5rem; overflow: visible; clip: auto; display: inline-block; background: #ffffff; color: #1c1917; border: 2px solid #92400e; border-radius: 0.25rem; }
.note-app-button { min-height: 24px; padding: 0.375rem 0.75rem; font: inherit; font-size: 0.875rem; color: #ffffff; background: #92400e; border: 1px solid #92400e; border-radius: 0.25rem; cursor: pointer; }
.note-app-button:focus-visible, .note-app-skip:focus-visible, .note-app-after:focus-visible { outline: 2px solid #1d4ed8; outline-offset: 2px; }
.note-app-after { height: 1px; }
.note-app-live { position: absolute; width: 1px; height: 1px; margin: -1px; padding: 0; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0; }
.note-app-toast { position: fixed; bottom: 1rem; left: 1rem; right: 1rem; z-index: 50; display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.75rem; max-width: 40rem; margin: 0 auto; padding: 0.75rem 1rem; background: #ffffff; color: #1c1917; border: 2px solid #92400e; border-radius: 0.5rem; box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2); }
.note-app-toast[hidden], .note-app-button[hidden] { display: none; }
.note-app-stopped { margin: 0.5rem 0; padding: 0.75rem 1rem; color: #1c1917; background: #fef3c7; border: 1px solid #92400e; border-radius: 0.25rem; }
@media (forced-colors: active) { .note-app-button, .note-app-toast { border: 1px solid CanvasText; } .note-app-button { background: ButtonFace; color: ButtonText; } }
@media (prefers-reduced-motion: reduce) { .note-app * { transition: none !important; animation: none !important; } }
</style>
<script src="/public/noteAppHost.js?v={{ assetVersion }}" defer></script>
<script>
document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('[data-note-app]').forEach(function (section) {
        var frame = section.querySelector('iframe');
        if (window.mahNoteAppHost) {
            window.mahNoteAppHost.attach(frame, section.getAttribute('data-call-url'), 'visitor');
            return;
        }
        // The host script did not load. The app would run with no bridge, so it is
        // taken off the page and the visitor can try again.
        if (frame) { frame.remove(); }
        var status = section.querySelector('[data-app-status]');
        if (status) { status.textContent = "This app didn't start."; }
        var reload = section.querySelector('[data-app-reload]');
        if (reload) {
            reload.hidden = false;
            reload.addEventListener('click', function () { window.location.reload(); });
        }
    });
});
</script>
