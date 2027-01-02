<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>{% if pageTitle %}{{ pageTitle }} - {% endif %}{{ title }}</title>
    <link rel="preconnect" href="https://fonts.googleapis.com">
    <link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
    {# Loaded as a non-blocking stylesheet: a render-blocking one also holds back #}
    {# main.js, which waits for every pending stylesheet, so a slow or unreachable  #}
    {# Google (a private network with no internet) delayed every page's scripts    #}
    {# until the request gave up. Text paints in the fallback font meanwhile, as    #}
    {# display=swap already allowed.                                               #}
    <link href="https://fonts.googleapis.com/css2?family=IBM+Plex+Mono:wght@400;500;600&family=IBM+Plex+Sans:wght@400;500;600&display=swap" rel="stylesheet" media="print" onload="this.media='all'">
    <link rel="stylesheet" href="/public/index.css?v={{ assetVersion }}">
    <link rel="stylesheet" href="/public/tailwind.css?v={{ assetVersion }}">
    <link rel="stylesheet" href="/public/jsonTable.css?v={{ assetVersion }}">
    <script type="module" src="/public/dist/main.js?v={{ assetVersion }}"></script>
    {# A press on a plugin's data-mah-agent form before main.js has run would send the form #}
    {# the native way and lose the chosen file. Hold it; setupPluginAgent takes it up.       #}
    <script>
        addEventListener('submit', function (e) {
            if (window.mahAgent || !e.target.hasAttribute('data-mah-agent')) return;
            e.preventDefault();
            window.mahAgentHeld = { form: e.target, submitter: e.submitter };
        }, true);
    </script>
    {% if assistantOpen %}
    {# A link in an answer could carry what the assistant read in its host's name, and the browser would look that up unasked. #}
    <meta http-equiv="x-dns-prefetch-control" content="off">
    {# The chat was open on the page before: keep its room from the first paint on (assistantPanel.js mark). #}
    <script>
        try {
            if (JSON.parse(sessionStorage.getItem('assistant:{% if currentUser %}{{ currentUser.UserID }}{% else %}0{% endif %}')).isOpen) document.documentElement.classList.add('assistant-open');
        } catch (e) { /* it was not */ }
    </script>
    {% endif %}
    <link rel="apple-touch-icon" sizes="57x57" href="/public/favicon/apple-icon-57x57.png">
    <link rel="apple-touch-icon" sizes="60x60" href="/public/favicon/apple-icon-60x60.png">
    <link rel="apple-touch-icon" sizes="72x72" href="/public/favicon/apple-icon-72x72.png">
    <link rel="apple-touch-icon" sizes="76x76" href="/public/favicon/apple-icon-76x76.png">
    <link rel="apple-touch-icon" sizes="114x114" href="/public/favicon/apple-icon-114x114.png">
    <link rel="apple-touch-icon" sizes="120x120" href="/public/favicon/apple-icon-120x120.png">
    <link rel="apple-touch-icon" sizes="144x144" href="/public/favicon/apple-icon-144x144.png">
    <link rel="apple-touch-icon" sizes="152x152" href="/public/favicon/apple-icon-152x152.png">
    <link rel="apple-touch-icon" sizes="180x180" href="/public/favicon/apple-icon-180x180.png">
    <link rel="icon" type="image/png" sizes="192x192"  href="/public/favicon/android-icon-192x192.png">
    <link rel="icon" type="image/png" sizes="32x32" href="/public/favicon/favicon-32x32.png">
    <link rel="icon" type="image/png" sizes="96x96" href="/public/favicon/favicon-96x96.png">
    <link rel="icon" type="image/png" sizes="16x16" href="/public/favicon/favicon-16x16.png">
    <meta name="msapplication-TileColor" content="#ffffff">
    <meta name="msapplication-TileImage" content="/public/favicon/ms-icon-144x144.png">
    <meta name="theme-color" content="#ffffff">
    {# CSRF synchronizer token: read by the JS fetch/form layer. Empty when auth is off. #}
    <meta name="csrf-token" content="{{ csrfToken|default:'' }}">
    {# The list page's row count, published for the mass-edit panel's "edit all N #}
    {# results" mode. 0 on pages that do not render a mass-edit panel.            #}
    <meta name="x-total-count" content="{{ totalCount|default:0 }}">
    <meta name="x-jobs-panel-finished-limit" content="{{ jobsPanelFinishedLimit|default:10 }}">
    <meta name="x-jobs-panel-rendered-at" content="{{ jobsPanelRenderedAt|default:'' }}">
    {% block head %}{% endblock %}
    {% plugin_slot "head" %}
</head>
{# `bodyClass` is server-rendered rather than a class a page adds from script:  #}
{# a page mode that only exists once JS has run is a page whose CSS is wrong    #}
{# for every reader with scripts blocked. /resources/simple uses it to activate #}
{# its contact-sheet layout before first paint. Overriders emit a leading space. #}
<body class="site bg-stone-50{% block bodyClass %}{% endblock %}">
    <a href="#main-content" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:p-4 focus:bg-white focus:text-amber-700">Skip to main content</a>
    {# A page's own skip links that belong beside the layout's, ahead of the header (the template editors' "Skip to the editor"). #}
    {% block topSkiplinks %}{% endblock %}
    {% plugin_slot "page_top" %}
    <header class="header flex items-center justify-between gap-2 px-2">
        {% include "/partials/menu.tpl" %}
        <div class="flex items-center gap-1 flex-shrink-0">
            {% include "/partials/globalSearch.tpl" %}
            {# Findings 83/102: the jobs trigger used to be a fixed bottom-right FAB #}
            {# that won the hit test over the pagination "Next" link on every        #}
            {# paginated page and over the /logs date picker at 1280x720. It is      #}
            {# header chrome now. Only the trigger is here: deferred-work item 7     #}
            {# teleports the panel it opens into `.overlays`, so the markup below is #}
            {# in the header but the dialog never renders in it.                     #}
            {% include "/partials/jobPanel.tpl" %}
            {% if assistantOpen %}{% include "/partials/assistantPanel.tpl" %}{% endif %}
            <div x-cloak x-data="{ active: false }" class="settings relative">
                <button class="p-1 text-lg" @click="active = !active" @click.outside="setTimeout(() => active = false, 100)" title="Settings" aria-label="Settings" :aria-expanded="active.toString()" aria-haspopup="true"><span aria-hidden="true">⚙</span></button>
                <div x-show="active" x-cloak class="absolute right-0 top-full mt-1 w-48 bg-white shadow-lg ring-1 ring-black/5 z-50 p-3 rounded">
                    <label class="flex justify-between items-center text-sm font-mono">
                        Show Descriptions
                        <input type="checkbox" name="showDescriptions" x-data x-init="$store.savedSetting.registerEl($root)" />
                    </label>
                    <label class="flex justify-between items-center text-sm font-mono mt-2">
                        Show Hover Previews
                        <input type="checkbox" name="showHoverPreviews" x-data x-init="$store.savedSetting.registerEl($root)" />
                    </label>
                    <label class="flex justify-between items-center text-sm font-mono mt-2" title="Letter and digit shortcuts in the media viewer (T, E, S, P, quick-tag keys, Space for next). Arrow keys, Enter, F2 and Escape keep working.">
                        Single-key viewer shortcuts
                        <input type="checkbox" name="lightboxSingleKeys" x-data x-init="$store.savedSetting.registerEl($root)" />
                    </label>
                    {% block settings %}{% endblock %}
                </div>
            </div>
            {% if currentUser %}
            <div x-cloak x-data="{ active: false }" class="account relative">
                <button class="p-1 text-sm font-mono" @click="active = !active" @click.outside="setTimeout(() => active = false, 100)" title="Account" aria-label="Account menu" :aria-expanded="active.toString()" aria-haspopup="true">{{ currentUser.Username }}</button>
                <div x-show="active" x-cloak class="absolute right-0 top-full mt-1 w-44 bg-white shadow-lg ring-1 ring-black/5 z-50 p-2 rounded text-sm">
                    <div class="px-1 py-1 text-stone-500 font-mono">{{ currentUser.Role }}</div>
                    <a href="/account" class="block px-1 py-1 rounded hover:bg-stone-100">Account</a>
                    <form method="POST" action="/logout">
                        <input type="hidden" name="csrf_token" value="{{ csrfToken }}">
                        <button type="submit" class="w-full text-left px-1 py-1 rounded hover:bg-stone-100">Sign out</button>
                    </form>
                </div>
            </div>
            {% endif %}
        </div>
        {% block header %}{% endblock %}
    </header>
    {% include "/partials/title.tpl" %}
    {# A page's own skip links, before the sidebar so a keyboard user reaches them first. #}
    {% block skiplinks %}{% endblock %}
    <div class="content pb-16{% if hideSidebar %} content--no-sidebar{% endif %}{% block contentModifier %}{% endblock %}" id="main-content">
        {# Findings 25/62/63/80: below 900px the sidebar simply stacks above the results #}
        {# at full height, so the first card sat at y=1745 on /groups, 1574 on /notes    #}
        {# and 2124 on /resources against an 844px viewport — two to two-and-a-half      #}
        {# screens of filter controls before any content. On a detail page the same      #}
        {# pattern put the note's own body at y=902.                                     #}
        {#                                                                              #}
        {# Collapsed behind a disclosure, per the decision in docs/todo.md: the existing #}
        {# <details class="detail-collapsible"> pattern, no source-order change, and     #}
        {# order:-1 kept so the collapsed control stays at the top.                      #}
        {#                                                                              #}
        {# The <aside class="sidebar"> is WRAPPED, not replaced: specs address it as     #}
        {# `aside, [role="complementary"]` without .first(), so replacing it or adding a #}
        {# second landmark would be a strict-mode violation. The wrapper class must also #}
        {# not contain "sidebar" — `[class*="sidebar"]` is a live locator in five specs  #}
        {# and would resolve to the wrapper, which precedes the aside in document order. #}
        <details id="sidebar-disclosure" class="detail-collapsible filter-disclosure" open>
            <summary class="filter-disclosure-summary">{% block sidebarLabel %}Filters and details{% endblock %}</summary>
            <aside class="sidebar"{% if savedSearchView %} data-list-sidebar{% endif %}>
            {# Saved searches belong to the filter controls they capture. Keeping #}
            {# this in the base layout makes it the first sidebar control on every #}
            {# registered list view, regardless of the page-specific filter form. #}
            {% if savedSearchView %}{% include "/partials/savedSearches.tpl" %}{% endif %}
            {% if mainEntity && (!sc || sc.Timestamps) %}
            <small class="min-w-0 whitespace-nowrap overflow-hidden overflow-ellipsis text-sm"><span class="text-stone-600 font-mono">Updated: </span>{{ mainEntity.UpdatedAt|date:"2006-01-02 15:04" }}</small>
            <small class="min-w-0 whitespace-nowrap overflow-hidden overflow-ellipsis text-sm"><span class="text-stone-600 font-mono">Created: </span>{{ mainEntity.CreatedAt|date:"2006-01-02 15:04" }}</small>
            {% endif %}
            {% plugin_slot "sidebar_top" %}
            {% block sidebar %}{% endblock %}
            {% plugin_slot "sidebar_bottom" %}
            </aside>
        </details>
        {# Collapse it before first paint on a narrow viewport.                          #}
        {#                                                                              #}
        {# It has to be script, and it has to be here rather than in the bundle. There   #}
        {# is no pure-CSS way to make a <details> behave as a plain container above a    #}
        {# breakpoint — ::details-content is Chrome-only — so `open` is the server        #}
        {# default (correct at desktop, and correct with JS disabled at every width,     #}
        {# which is the status quo rather than a regression) and this closes it when the #}
        {# viewport is narrow. Inline and parser-blocking so there is no flash of an     #}
        {# 1800px-tall sidebar before Alpine boots.                                      #}
        <script>
            (function () {
                var d = document.getElementById('sidebar-disclosure');
                if (!d || !window.matchMedia) return;
                var narrow = window.matchMedia('(max-width: 900px)');
                var sync = function () { d.open = !narrow.matches; };
                sync();
                // Re-syncs only when the breakpoint is crossed, which is the one moment
                // the previous state is certainly wrong.
                narrow.addEventListener('change', sync);
            })();
        </script>
        <main class="main">
            {% block prebody %}{% endblock %}
            {% if errorMessage %}
            <div class="rounded-md bg-red-50 p-4 mb-4" role="alert">
                <div class="flex">
                    <div class="flex-shrink-0">
                        <svg class="h-5 w-5 text-red-400" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
                            <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zM8.707 7.293a1 1 0 00-1.414 1.414L8.586 10l-1.293 1.293a1 1 0 101.414 1.414L10 11.414l1.293 1.293a1 1 0 001.414-1.414L11.414 10l1.293-1.293a1 1 0 00-1.414-1.414L10 8.586 8.707 7.293z" clip-rule="evenodd" />
                        </svg>
                    </div>
                    <div class="ml-3">
                        <h3 class="text-sm font-medium text-red-800">{{ errorMessage }}</h3>
                    </div>
                </div>
            </div>
            {% endif %}
            {% block body %}{% endblock %}
        </main>
    </div>
    {# The `sticky bottom-0` here was as inert as the header's declaration, for the #}
    {# identical reason (finding 120), and activating it was measured re-creating   #}
    {# finding 102: with the footer pinned, `elementFromPoint` over the /logs        #}
    {# "After" date input at 1280x720 returned an <a> from the pagination row        #}
    {# instead of the input. A bar pinned to the viewport bottom covers page content #}
    {# at *every* scroll offset, which is the same objection that moved the jobs     #}
    {# trigger out of the corner — so the declaration is dropped rather than made    #}
    {# to work. Pinned as a Go assertion, with this reason, in                       #}
    {# server/api_tests/ws10_global_chrome_test.go.                                  #}
    <footer class="footer bg-white">
        {% include "/partials/pagination.tpl" %}
        {% block footer %}{% endblock %}
        {% plugin_slot "page_bottom" %}
    </footer>
    <div class="overlays">
        {% include "/partials/lightbox.tpl" %}
        {% include "/partials/pasteUpload.tpl" %}
        {% include "/partials/pluginActionModal.tpl" %}
        {% include "/partials/massEditModal.tpl" %}
        {% include "partials/entityPicker.tpl" %}
        {% include "/partials/generationDisclosureDialog.tpl" %}
        {# Last, so that when it is open it is the last painted sibling in the      #}
        {# overlay layer. A destructive confirm can be raised from inside another   #}
        {# overlay — the block editor and the jobs panel both host destructive      #}
        {# actions — and it has to be on top of the thing that raised it. The store #}
        {# also makes every sibling here inert while it is open, so ordering is the #}
        {# paint story and inert is the interaction story.                          #}
        {#                                                                          #}
        {# Order alone is not enough, and was not: sibling order decides paint only #}
        {# among siblings at the same z-index, and the plugin action / mass edit    #}
        {# overlay (60) and the raised entity picker (70) sit above the confirm's   #}
        {# old z-50. It carries `.confirm-dialog-overlay` (90) for that reason.     #}
        {% include "/partials/confirmDialog.tpl" %}
        {% plugin_slot "scripts" %}
    </div>
</body>
</html>
