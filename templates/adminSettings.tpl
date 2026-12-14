{% extends "/layouts/base.tpl" %}

{% block topSkiplinks %}
<nav aria-label="Skip links">
<a href="#settings-search" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:p-4 focus:bg-white focus:text-amber-700">Skip to settings search</a>
<a href="#section-{{ settingsSections.0.ID }}-heading" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:p-4 focus:bg-white focus:text-amber-700">Skip to settings list</a>
</nav>
{% endblock %}

{% block body %}
<div class="lg:grid lg:grid-cols-[15rem_minmax(0,1fr)] lg:gap-6 lg:items-start" data-testid="admin-settings"
     x-data="settingsPage()" @settings:ai-ready="onAIReady($event)">
  {# The rail: search, filter and section nav. Sticky beside the list at lg, a block above it below lg. #}
  <aside class="lg:sticky lg:top-12 lg:self-start lg:max-h-[calc(100vh-4rem)] lg:overflow-y-auto p-1 space-y-3 mb-6 lg:mb-0">
    <div role="search" aria-label="Settings">
      <label for="settings-search" class="block text-sm font-medium text-stone-800">Find a setting</label>
      <input type="search" id="settings-search" autocomplete="off" spellcheck="false"
             x-model="query" @input="onSearchInput()"
             @keydown.enter.prevent="focusFirstResult()" @keydown.escape.prevent="onEscape()"
             placeholder="timeout, upload, 403…"
             class="mt-1 w-full border border-stone-300 rounded px-2 py-1.5 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
    </div>
    <p id="settings-search-message" class="text-sm text-stone-700 min-h-[1.25rem]" role="status" aria-live="polite" x-text="message"></p>
    <a href="#" x-show="filtering && hasResult" style="display:none" @click.prevent="focusFirstResult()"
       class="sr-only focus:not-sr-only focus:block focus:p-1 text-sm text-amber-800 underline focus:outline-hidden focus:ring-2 focus:ring-amber-500">Jump to first result</a>
    <label class="flex items-center gap-2 text-sm text-stone-800">
      <input type="checkbox" x-model="onlyChanged" @change="toggleChanged()" data-testid="settings-only-changed"
             class="h-6 w-6 rounded border-stone-300 text-amber-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
      Only changed from default
    </label>
    <button type="button" class="lg:hidden inline-flex items-center min-h-[1.5rem] px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-500"
            :aria-expanded="navOpen ? 'true' : 'false'" aria-expanded="false" aria-controls="settings-nav-list" @click="navOpen = !navOpen">
      Sections ({% if bootOnly %}{{ settingsSections|length|add:3 }}{% else %}{{ settingsSections|length|add:2 }}{% endif %})
    </button>
    <nav aria-label="Settings sections">
      <ul id="settings-nav-list" class="hidden lg:block space-y-0.5 text-sm" :class="navOpen && 'block!'">
        {% for sec in settingsSections %}
        <li x-show="navVisible('{{ sec.ID }}')">
          <a href="#section-{{ sec.ID }}" @click="jump($event, 'section-{{ sec.ID }}')"
             class="flex justify-between gap-2 min-h-[1.5rem] items-center rounded px-1 text-stone-800 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500"
             data-nav-label="{{ sec.Heading }}" aria-label="{{ sec.Heading }}, {{ sec.Rows|length }} settings"
             :aria-label="$el.dataset.navLabel + ', ' + navCount('{{ sec.ID }}', {{ sec.Rows|length }})">
            <span>{{ sec.Heading }}</span><span class="text-xs text-stone-600 whitespace-nowrap" aria-hidden="true" x-text="navCount('{{ sec.ID }}', {{ sec.Rows|length }})">{{ sec.Rows|length }} settings</span>
          </a>
        </li>
        {% endfor %}
        <li x-show="navVisible('ai')">
          <a href="#section-ai" @click="jump($event, 'section-ai')"
             class="flex justify-between gap-2 min-h-[1.5rem] items-center rounded px-1 text-stone-800 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500"
             :aria-label="'AI generation' + (filtering ? ', ' + navCount('ai', 0) : '')">
            <span>AI generation</span><span class="text-xs text-stone-600 whitespace-nowrap" aria-hidden="true" x-text="filtering ? navCount('ai', 0) : ''"></span>
          </a>
          <ul class="pl-3 space-y-0.5" x-show="aiReady" style="display:none">
            <li x-show="navVisible('ai-models')"><a href="#ai-models" @click="jump($event, 'ai-models')" class="flex min-h-[1.5rem] items-center rounded px-1 text-stone-700 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500">Models</a></li>
            <li x-show="navVisible('ai-runs')"><a href="#ai-runs" @click="jump($event, 'ai-runs')" class="flex min-h-[1.5rem] items-center rounded px-1 text-stone-700 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500">Generation runs</a></li>
            <li x-show="navVisible('ai-endpoint')"><a href="#ai-endpoint" @click="jump($event, 'ai-endpoint')" class="flex min-h-[1.5rem] items-center rounded px-1 text-stone-700 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500">Custom endpoint</a></li>
            <li x-show="navVisible('ai-keys')"><a href="#ai-keys" @click="jump($event, 'ai-keys')" class="flex min-h-[1.5rem] items-center rounded px-1 text-stone-700 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500">API keys</a></li>
          </ul>
        </li>
        <li x-show="navVisible('index-builds')">
          <a href="#section-index-builds" @click="jump($event, 'section-index-builds')"
             class="flex justify-between gap-2 min-h-[1.5rem] items-center rounded px-1 text-stone-800 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500"
             :aria-label="'Metadata index builds' + (filtering ? ', ' + navCount('index-builds', 1) : '')">
            <span>Metadata index builds</span><span class="text-xs text-stone-600 whitespace-nowrap" aria-hidden="true" x-text="filtering ? navCount('index-builds', 1) : ''"></span>
          </a>
        </li>
        {% if bootOnly %}
        <li x-show="navVisible('restart')">
          <a href="#section-restart" @click="jump($event, 'section-restart')"
             class="flex justify-between gap-2 min-h-[1.5rem] items-center rounded px-1 text-stone-800 hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-amber-500"
             :aria-label="'Requires restart, ' + navCount('restart', {{ bootOnly|length }})" aria-label="Requires restart, {{ bootOnly|length }} settings">
            <span>Requires restart</span><span class="text-xs text-stone-600 whitespace-nowrap" aria-hidden="true" x-text="navCount('restart', {{ bootOnly|length }})">{{ bootOnly|length }} settings</span>
          </a>
        </li>
        {% endif %}
      </ul>
    </nav>
  </aside>

  <div class="space-y-6 min-w-0">
    <header class="space-y-1">
      {# Finding 110: partials/title.tpl renders the page <h1> from pageTitle ("Settings"); this stays an <h2>. #}
      <h2 class="text-lg font-semibold font-mono text-stone-800">Runtime Settings</h2>
      <p class="text-sm text-stone-600">
        No restart needed. Each setting says when a change takes effect.
        {% if docsLinksEnabled %}
        <a href="{{ docsURL("configuration/runtime-settings") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Runtime settings docs</a>
        {% endif %}
      </p>
    </header>

    <div x-show="filtering && !hasResult" style="display:none" class="rounded-lg bg-white border border-stone-200 p-5 text-sm text-stone-700 space-y-2" data-testid="settings-empty-state">
      <p x-text="message"></p>
      <button type="button" x-show="query.trim() !== ''" @click="clearSearch()"
              class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-500">Clear search</button>
      <button type="button" x-show="query.trim() === '' && onlyChanged" @click="showAll()"
              class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-amber-500">Show all settings</button>
    </div>

    {% for sec in settingsSections %}
    <section id="section-{{ sec.ID }}" data-settings-section="{{ sec.ID }}" aria-labelledby="section-{{ sec.ID }}-heading"
             class="rounded-lg bg-white border border-stone-200 p-5">
      <h2 id="section-{{ sec.ID }}-heading" tabindex="-1" class="text-base font-semibold text-stone-800 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500">{{ sec.Heading }}</h2>
      <a href="#settings-nav-list" @click.prevent="backToSections()" class="lg:hidden inline-block mt-1 text-xs text-amber-800 underline rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500">Back to sections</a>
      <div class="space-y-4 mt-4">
        {% for row in sec.Rows %}
        <div id="row-{{ row.Key }}" class="border border-stone-200 rounded-md p-4"
             data-setting-key="{{ row.Key }}"
             data-testid="setting-row-{{ row.Key }}"
             data-settings-item
             data-search-text="{{ row.SearchText }}"
             data-search-visible="{{ row.SearchVisible }}"
             data-search-more="{{ row.SearchMore }}"
             data-changed="{% if row.Overridden %}true{% else %}false{% endif %}"
             :data-changed="overridden ? 'true' : 'false'"
             x-data="settingRow({{ row|json }})">
          <div class="flex flex-wrap items-center gap-2">
            <label for="setting-{{ row.Key }}" class="text-sm font-medium text-stone-800">{% if row.FlagLabel %}{{ row.FlagLabel }}{% else %}{{ row.Label }}{% endif %}</label>
            <span x-show="overridden"{% if not row.Overridden %} style="display:none"{% endif %} class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800">Changed from default</span>
          </div>
          <p class="text-sm text-stone-600 mt-0.5">{{ row.SummaryText }}</p>
          {# Finding 33: Enter in a value must save, so the controls sit in a form with a type="submit" Save (two text inputs block implicit submission otherwise). #}
          {# novalidate is load-bearing (finding 115): native min/max validation would block save() and the row's own announced message. #}
          <form class="mt-2 flex flex-wrap gap-2 items-center" novalidate @submit.prevent="save()">
            {% if row.Format == "flag" %}
            <input type="checkbox" id="setting-{{ row.Key }}" x-model="checked" @keydown.enter.prevent="save()"
                   aria-describedby="hint-{{ row.Key }}"{% if row.Unavailable %} disabled{% endif %}
                   class="h-6 w-6 rounded border-stone-300 text-amber-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500" />
            <span class="text-sm text-stone-700" aria-hidden="true" x-text="checked ? 'On' : 'Off'"></span>
            {% else %}
            {# ws3 finding 115 pins these two literals: :type="inputType" and the 'number' in :step (counts are number inputs). #}
            <input id="setting-{{ row.Key }}"
                   :type="inputType"
                   :min="inputMin"
                   :max="inputMax"
                   :step="inputType === 'number' ? '1' : null"
                   x-model="value"
                   class="border border-stone-300 rounded px-2 py-1 text-sm flex-1 min-w-[10rem] font-mono focus:outline-hidden focus:ring-2 focus:ring-amber-500"
                   aria-describedby="hint-{{ row.Key }}" />
            {% if row.Unit %}<span class="text-sm text-stone-600">{{ row.Unit }}</span>{% endif %}
            {% endif %}
            <input type="text"
                   placeholder="Reason (optional)"
                   x-model="reason"
                   x-show="showReason"{% if not row.Overridden %} style="display:none"{% endif %}
                   class="border border-stone-300 rounded px-2 py-1 text-sm w-48 focus:outline-hidden focus:ring-2 focus:ring-amber-500"
                   :aria-label="'Reason for ' + (row.flagLabel || label)" />
            <button type="submit"{% if row.Unavailable %} disabled aria-disabled="true"{% endif %}
                    class="inline-flex items-center px-3 py-1 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 disabled:opacity-50 disabled:cursor-not-allowed">
              Save
            </button>
            <template x-if="overridden">
              <button type="button"
                      @click="reset()"
                      class="inline-flex items-center px-3 py-1 text-sm font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-stone-400">
                Reset
              </button>
            </template>
          </form>
          {% if row.Unavailable %}<p class="text-xs text-stone-700 mt-1" data-testid="setting-unavailable-{{ row.Key }}">{{ row.Reason }}</p>{% endif %}
          <p id="hint-{{ row.Key }}" class="text-xs text-stone-600 mt-1">
            <span x-show="!overridden">Current: <span x-text="currentText"></span> (the startup default)</span>
            <span x-show="overridden" style="display:none">Current: <span x-text="currentText"></span> · Default (set at startup): <span x-text="defaultText"></span><span x-show="changedAgo"> · changed <span x-text="changedAgo"></span></span></span>
            <span x-show="boundsText"> · Allowed: <span x-text="boundsText"></span></span>
            {% if row.Format == "bytes" %}<span> · 1 KB = 1024 bytes here</span>{% endif %}
            {% if row.EmptyMeans %}<span x-show="current !== ''"> · Empty = {{ row.EmptyMeans }}</span>{% endif %}
            <span x-show="echo" class="block text-stone-800" x-text="echo"></span>
          </p>
          <div class="text-xs mt-1 min-h-[1.25rem]" role="status" aria-live="polite">
            <span x-show="flash" x-text="flash" class="text-green-700"></span>
            <span x-show="error" x-text="error" class="text-red-700"></span>
          </div>
          <details data-more-detail class="text-xs text-stone-600">
            <summary @click="releaseDetails($event)" class="cursor-pointer w-fit min-h-[1.5rem] rounded text-stone-700 focus:outline-hidden focus:ring-2 focus:ring-amber-500">More detail</summary>
            <div class="mt-1 space-y-1 pl-3 border-l border-stone-200">
              <p>{{ row.Description }}</p>
              {% if row.FlagLabel %}<p>Setting: {{ row.Label }} (On = 1, Off = 0)</p>{% endif %}
              <p>Setting key: <code class="font-mono">{{ row.Key }}</code></p>
              <p>{% if row.BootFlag %}Set at startup with <code class="font-mono">{{ row.BootFlag }}</code>{% if row.EnvVar %} or the <code class="font-mono">{{ row.EnvVar }}</code> environment variable{% endif %}.{% else %}Runtime only, no startup flag.{% endif %}</p>
              {% if row.TakesEffect %}<p>Takes effect: {{ row.TakesEffect }}</p>{% endif %}
              <p>Default = the value this server started with (flag, environment variable or built-in default).</p>
              <p x-show="overridden && updatedAt" style="display:none">Last change: <span x-text="updatedAt ? new Date(updatedAt).toLocaleString() : ''"></span><span x-show="lastReason">, reason: <span x-text="lastReason"></span></span></p>
              {% if docsLinksEnabled %}<p><a href="{{ docsURL("configuration/runtime-settings") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Runtime settings docs</a></p>{% endif %}
            </div>
          </details>
        </div>
        {% endfor %}
      </div>
    </section>
    {% endfor %}

    {% include "/partials/aiSettings.tpl" %}

    <section id="section-index-builds" data-settings-section="index-builds" class="rounded-lg bg-white border border-stone-200 p-5" aria-labelledby="metadata-index-heading" x-data="metadataIndexBuildStatus()">
      <div data-settings-item tabindex="-1" class="rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500"
           data-search-text="metadata index builds configure indexed keys in the resource-category, group-category, or note-type editor, alongside its metadata schema. saved changes are picked up in the background."
           data-search-visible="metadata index builds configure indexed keys in the resource-category, group-category, or note-type editor, alongside its metadata schema. saved changes are picked up in the background.">
        <h2 id="metadata-index-heading" tabindex="-1" class="text-base font-semibold text-stone-800 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500">Metadata index builds</h2>
        <p class="text-sm text-stone-600">Configure indexed keys in the resource-category, group-category, or note-type editor, alongside its metadata schema. Saved changes are picked up in the background.</p>
        <p class="text-sm mt-2" role="status" aria-live="polite" x-text="message"></p>
        <p class="text-xs text-stone-600" x-show="checkedAt" x-text="'Last checked: ' + checkedAt"></p>
      </div>
    </section>
    <script>
    window.metadataIndexBuildStatus = function () {
      return {
        message: 'Checking index builds…', checkedAt: '', timer: null, controller: null, disposed: false,
        init() { this.poll(); },
        destroy() { this.disposed = true; clearTimeout(this.timer); this.controller?.abort(); },
        async poll() {
          this.controller = new AbortController();
          try {
            const res = await fetch('/v1/admin/settings/metadata-index-status', {signal: this.controller.signal});
            if (!res.ok) throw new Error('HTTP ' + res.status);
            const status = await res.json();
            this.message = status.state === 'failed' ? 'Index update failed: ' + status.error + '. Retrying automatically.' : status.state + ': ' + (status.detail || 'Waiting to start');
            this.checkedAt = status.checkedAt ? new Date(status.checkedAt).toLocaleString() : '';
          } catch (e) { if (!this.disposed) this.message = 'Could not load index status: ' + e.message; }
          finally { if (!this.disposed) this.timer = setTimeout(() => this.poll(), 3000); }
        },
      };
    };
    </script>

    {% if bootOnly %}
    <section id="section-restart" data-settings-section="restart" aria-labelledby="section-restart-heading" class="rounded-lg bg-white border border-stone-200 p-5">
      <h2 id="section-restart-heading" tabindex="-1" class="text-base font-semibold text-stone-800 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-500">Requires restart</h2>
      <p class="text-sm text-stone-600 mt-1">Read once at startup. Change the flag or environment variable, then restart.</p>
      <div class="mt-4 space-y-3">
        {% for f in bootOnly %}
        <div data-testid="boot-row-{{ f.Slug }}" data-settings-item tabindex="-1"
             data-search-text="{{ f.SearchText }}"
             class="border border-stone-200 rounded-md p-3 text-sm focus:outline-hidden focus:ring-2 focus:ring-amber-500">
          <p class="font-medium text-stone-800">{{ f.Label }}: <span class="font-mono text-stone-900">{{ f.Value }}</span></p>
          <p class="text-stone-600">{{ f.SummaryText }}</p>
          <p class="text-xs text-stone-600">How to change: <code class="font-mono">{{ f.HowTo }}</code>, then restart.</p>
        </div>
        {% endfor %}
      </div>
    </section>
    {% endif %}
  </div>
</div>
{% endblock %}
