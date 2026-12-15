{# with block= shareToken= : a note app on the share page. The frame holds the app and carries data-src, not src: the host script starts it after it is counting loads, as the owner previews do, so a slow host script never leaves a frame running unwatched. Without JavaScript it never starts and the noscript line says why; everything around it is host chrome, inside one named section so axe's region and landmark-unique rules find no stray content. #}
<section class="note-app" aria-label="{{ block.App.Label }}" data-note-app data-app-state="{{ block.App.Status }}" data-call-url="/s/{{ shareToken }}/app/{{ block.ID }}/call">
    <h2 class="note-app-title">{{ block.App.Title }}</h2>
    <a class="note-app-skip" href="#note-app-after-{{ block.ID }}">Skip past app</a>
    <p class="note-app-status" role="status" data-app-status>{% if block.App.Status == "unpublished" %}This app hasn't been published yet.{% elif block.App.Status == "paused" %}Paused: this app is not accepting data right now.{% else %}Loading app…{% endif %}</p>
    <button type="button" class="note-app-button" data-app-reload hidden>Reload app</button>
    <iframe class="note-app-frame" title="{{ block.App.Label }}" sandbox="allow-scripts allow-forms" data-src="/s/{{ shareToken }}/app/{{ block.ID }}/frame" height="320"></iframe>
    <noscript><p class="note-app-status">This app needs JavaScript.</p></noscript>
    <div class="note-app-messages" role="region" aria-label="Messages from {{ block.App.Label }}">
        <p class="note-app-live" role="status" data-app-live></p>
        <p class="note-app-live" role="alert" data-app-alert></p>
        <div class="note-app-toast" data-app-toast hidden>
            <span class="note-app-toast-text" data-app-toast-text></span>
            <button type="button" class="note-app-button" data-app-toast-dismiss>Dismiss</button>
        </div>
    </div>
    <div id="note-app-after-{{ block.ID }}" tabindex="-1" class="note-app-after"></div>
</section>
