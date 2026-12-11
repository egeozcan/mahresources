{# Template reuse tools. Include with carrier = category | resourceCategory | noteType. Client-side form-filling only; nothing saves until submit. #}
{# The section's heading sits beside the panel, not in its summary: a heading inside a <summary> is flattened by several browser and screen-reader pairs. #}
{# Open on create pages, where starting from something matters most; closed on edit, and announceRevision opens it when a revision load reports here. #}
<section id="editor-start" aria-labelledby="editor-start-h" class="space-y-2">
<h2 id="editor-start-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Reuse a template</h2>
<details class="template-panel rounded-lg border border-stone-200 bg-stone-50/50"{% if not editing %} open{% endif %}
          x-data="templateBundle({ carrier: '{{ carrier }}' })"
          data-testid="template-bundle-tools" data-generation-host>
    <summary>Preset, copy or bundle file</summary>
    <div class="px-4 pb-4 sm:px-6 sm:pb-6 space-y-4">
    {# What this form applied; each entry posts with the save as revisionApplied. #}
    <template x-for="entry in appliedEntries" :key="entry">
        <input type="hidden" name="revisionApplied" :value="entry">
    </template>
    <p x-show="revisionNotice" x-text="revisionNotice" role="status" tabindex="-1" x-ref="revisionNotice" data-testid="revision-load-notice"
       class="border-l-4 border-t-4 p-3 text-sm focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
       :class="revisionNoticeKind === 'warn' ? 'border-red-700 bg-red-50 text-red-900' : 'border-green-700 bg-green-50 text-green-900'"></p>
    <p class="text-sm text-stone-600">Fill this form from an existing template, a preset, or an exported bundle. Nothing is saved until you submit.</p>

    <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div>
            <label class="block text-sm font-mono font-medium text-stone-700 mb-1" for="tb-preset">Start from preset</label>
            <div class="flex flex-wrap gap-2">
                <select id="tb-preset" x-model="presetChoice"
                        class="flex-1 min-w-0 basis-full sm:basis-0 max-w-full rounded-md border-stone-300 text-sm font-mono focus:border-amber-500 focus:ring-amber-500">
                    <option value="">Choose a preset…</option>
                    <template x-for="p in presetOptions" :key="p.name">
                        <option :value="p.name" x-text="p.title || p.name"></option>
                    </template>
                </select>
                <button type="button" @click="applyPreset()" :disabled="!presetChoice"
                        data-testid="tb-apply-preset"
                        class="shrink-0 inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-white bg-amber-700 border border-transparent rounded-md hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer">Apply</button>
            </div>
        </div>

        <div>
            <label class="block text-sm font-mono font-medium text-stone-700 mb-1" for="tb-copy">Copy from existing</label>
            <div class="flex flex-wrap gap-2">
                <select id="tb-copy" x-model="copyChoice"
                        class="flex-1 min-w-0 basis-full sm:basis-0 max-w-full rounded-md border-stone-300 text-sm font-mono focus:border-amber-500 focus:ring-amber-500">
                    <option value="">Choose a source…</option>
                    <template x-for="(cfg, key) in carriers" :key="key">
                        <optgroup :label="cfg.label + (key === carrier ? ' (this type)' : '')">
                            <template x-for="src in sources[key]" :key="key + ':' + (src.ID || src.id)">
                                <option :value="key + ':' + (src.ID || src.id)" x-text="src.Name || src.name"></option>
                            </template>
                        </optgroup>
                    </template>
                </select>
                <button type="button" @click="copyFrom()" :disabled="!copyChoice"
                        class="shrink-0 inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded-md hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer">Copy</button>
            </div>
        </div>
    </div>

    <div class="flex flex-wrap items-center gap-3 pt-1">
        <button type="button" @click="exportBundle()"
                class="inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded-md hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">
            Export bundle
        </button>
        <label class="inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded-md hover:bg-stone-200 focus-within:ring-2 focus-within:ring-offset-1 focus-within:ring-amber-600 focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-transparent cursor-pointer">
            Import bundle
            <input type="file" accept="application/json,.json" class="sr-only" @change="importBundle($event)">
        </label>
    </div>

    {# Always mounted: the reuse actions report here. #}
    <p x-text="message" role="status" x-ref="bundleStatus" tabindex="-1" data-testid="template-bundle-reuse-status"
       class="text-xs font-mono empty:hidden focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
       :class="messageKind === 'warn' ? 'text-amber-700' : 'text-stone-500'"></p>
    </div>
</details>
</section>
