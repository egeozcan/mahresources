{# One compared side of a changed slot on the History page, rendered by slotPreview.js from that side's fields: side ("from" or "to"); slot, diff and the page component in scope. Inside, slot is slotPreview's own: the slot name. #}
<section class="rounded-md border border-stone-300 overflow-hidden"
         x-data="slotPreview({ entityType: entityType, slot: slot.slot, previewPath: previewPath, categoryId: id, fields: diff.{{ side }}Editor })"
         :aria-label="'Render of ' + slot + ' at ' + {% if side == "from" %}'revision #' + diff.from{% else %}rightLabel().toLowerCase(){% endif %}"
         :data-testid="'revision-render-{{ side }}-' + slot">
    <div class="flex flex-wrap items-center gap-2 px-3 py-2 border-b border-stone-200 bg-stone-50">
        <h5 class="text-xs font-mono font-semibold text-stone-700 mr-auto" x-text="{% if side == "from" %}'Revision #' + diff.from{% else %}rightLabel(){% endif %}"></h5>
        <span x-show="loading" role="status" class="text-xs text-stone-600 font-mono">Rendering…</span>
        <button type="button" @click="refresh()" :aria-label="'Refresh the render of ' + slot + ' at ' + {% if side == "from" %}'revision #' + diff.from{% else %}rightLabel().toLowerCase(){% endif %}"
                class="inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Refresh</button>
    </div>

    <p x-show="waiting" class="text-xs text-stone-600 font-mono px-3 py-2">Choosing an entity to render against…</p>
    <p x-show="error" x-text="error" role="alert" class="text-xs text-red-700 font-mono px-3 py-2"></p>

    <iframe x-ref="frame" sandbox="allow-scripts" :title="'Render of ' + slot + ' at ' + {% if side == "from" %}'revision #' + diff.from{% else %}rightLabel().toLowerCase(){% endif %}" class="w-full h-64 bg-white border-0"></iframe>

    <p class="sr-only" aria-live="polite"
       x-text="renderErrors.length ? renderErrors.length + (renderErrors.length === 1 ? ' render error' : ' render errors') + ' in this render, listed below it.' : ''"></p>

    {# A failed shortcode shows only its name in the frame; the reason is in a hover-only title attribute. List each one in full. #}
    <div x-show="renderErrors.length" class="border-t border-red-200 bg-red-50 px-3 py-2">
        <h6 class="text-xs font-mono font-semibold text-red-800 mb-1">Render errors</h6>
        <ul class="space-y-1">
            <template x-for="(re, idx) in renderErrors" :key="idx">
                <li class="text-xs font-mono text-red-800">
                    <span class="font-semibold" x-text="re.label"></span><span x-text="(re.count > 1 ? ' (×' + re.count + ')' : '') + (re.detail ? ': ' : '')"></span><span class="whitespace-pre-wrap break-words" x-text="re.detail"></span>
                </li>
            </template>
        </ul>
    </div>
</section>
