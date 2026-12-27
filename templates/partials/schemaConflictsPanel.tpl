{# Schema Conflicts panel rendered on Category, Resource Category, and Note Type detail pages #}
{% if schemaConflicts && (schemaConflicts.CheckState.HasConcrete || schemaConflicts.TotalConflicts > 0 || schemaConflicts.CheckState.Status == "pending" || schemaConflicts.CheckState.Status == "running" || schemaConflicts.CheckState.Status == "failed") %}
<section
    class="mb-6 border border-stone-200 border-l-4 rounded-r-lg bg-white p-4 {% if schemaConflicts.CheckState.Status == 'failed' %}border-l-red-600{% elif schemaConflicts.CheckState.Status == 'pending' || schemaConflicts.CheckState.Status == 'running' %}border-l-stone-400{% elif schemaConflicts.TotalConflicts > 0 %}border-l-amber-500{% else %}border-l-emerald-600{% endif %}"
    :class="status === 'failed' ? 'border-l-red-600' : (isScanning ? 'border-l-stone-400' : (totalConflicts > 0 ? 'border-l-amber-500' : 'border-l-emerald-600'))"
    aria-labelledby="schema-conflicts-heading"
    data-testid="schema-conflicts-panel"
    data-initial='{{ schemaConflicts|json }}'
    x-data="schemaConflictStatus({
        carrierApi: '{{ carrierApi }}',
        carrierId: {{ carrierId }},
        entityUrlBase: '{{ entityUrlBase }}',
        entityEditBase: '{{ entityEditBase }}',
        canRecheck: {{ canRecheckSchemaConflicts|yesno:'true,false' }},
        initialStatus: JSON.parse($el.dataset.initial).checkState.status,
        hasConcrete: JSON.parse($el.dataset.initial).checkState.hasConcrete,
        totalConflicts: JSON.parse($el.dataset.initial).totalConflicts,
        checkedCount: JSON.parse($el.dataset.initial).checkState.checkedCount ?? null,
        totalCount: JSON.parse($el.dataset.initial).checkState.totalCount ?? null,
        jobId: JSON.parse($el.dataset.initial).checkState.jobId || '',
        canViewJob: Boolean(JSON.parse($el.dataset.initial).checkState.canViewJob),
        lastError: JSON.parse($el.dataset.initial).checkState.lastError || '',
        hasMore: Boolean(JSON.parse($el.dataset.initial).hasMore),
        nextAfterId: JSON.parse($el.dataset.initial).nextAfterId || 0,
        conflicts: JSON.parse($el.dataset.initial).conflicts || [],
    })"
>
    <div class="flex flex-wrap items-center justify-between gap-3 mb-2">
        <div class="flex items-center gap-2">
            <h2 id="schema-conflicts-heading" class="text-sm font-semibold font-mono text-stone-900">Concrete Schema Conflicts</h2>
            <span
                class="inline-flex items-center px-2 py-0.5 rounded text-xs font-medium"
                :class="status === 'failed' ? 'bg-red-100 text-red-800' : (totalConflicts > 0 ? 'bg-amber-100 text-amber-900' : 'bg-emerald-100 text-emerald-800')"
                x-text="isScanning ? (status === 'pending' ? 'Queued' : 'Scanning') : (status === 'failed' ? 'Failed' : (totalConflicts === 0 ? 'All conforming' : totalConflicts + ' conflict' + (totalConflicts === 1 ? '' : 's')))"
            ></span>
        </div>
        <div class="flex items-center gap-3">
            <a
                x-show="totalConflicts > 0"
                href="{{ filterListUrl }}"
                class="text-xs font-medium text-amber-800 underline decoration-amber-300 hover:decoration-amber-800 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
            >Filter conflicting {{ entityPlural }}</a>
            <template x-if="canViewJob && jobId">
                <a
                    :href="'/job?id=' + encodeURIComponent(jobId)"
                    class="text-xs font-medium text-stone-700 underline decoration-stone-300 hover:decoration-stone-700 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
                >View check job</a>
            </template>
            {% if canRecheckSchemaConflicts %}
            <button
                type="button"
                @click="recheck()"
                :disabled="rechecking || isScanning"
                data-testid="recheck-schema-conflicts-btn"
                class="px-2.5 py-1 text-xs font-medium rounded border border-stone-300 bg-stone-50 text-stone-800 hover:bg-stone-100 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
            >
                <span x-text="rechecking ? 'Checking...' : 'Recheck'">Recheck</span>
            </button>
            {% endif %}
        </div>
    </div>

    <div role="status" aria-live="polite" class="sr-only" x-text="announcement"></div>

    <p x-show="isScanning" x-cloak class="text-xs text-stone-600 mb-2" x-text="progressText"></p>

    <div x-show="actionError" x-cloak role="alert" class="mb-2 text-xs text-red-800 bg-red-50 border border-red-200 rounded px-2.5 py-1.5" x-text="actionError"></div>
    <div x-show="status === 'failed' && lastError" x-cloak role="alert" class="mb-2 text-xs text-red-800 bg-red-50 border border-red-200 rounded px-2.5 py-1.5" x-text="lastError"></div>

    <template x-if="conflicts.length > 0">
        <div class="mt-3 divide-y divide-stone-100 border-t border-stone-200">
            <template x-for="c in conflicts" :key="c.entityId">
                <div class="py-2.5 flex flex-wrap items-start justify-between gap-2" data-testid="schema-conflict-row">
                    <div class="min-w-0 flex-1">
                        <a
                            :href="entityUrlBase + '?id=' + c.entityId"
                            class="text-sm font-medium text-stone-900 hover:text-amber-800 underline decoration-stone-300 hover:decoration-amber-700 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
                            x-text="c.entityName || ('#' + c.entityId)"
                        ></a>
                        <ul class="mt-1 space-y-0.5 text-xs text-stone-700 list-disc pl-4">
                            <template x-for="(v, idx) in (c.violations || [])" :key="idx">
                                <li class="break-words" x-text="formatViolation(v)"></li>
                            </template>
                        </ul>
                    </div>
                    {% if canWriteSchemaEntities %}
                    <a
                        :href="entityEditBase + '?id=' + c.entityId"
                        class="text-xs font-medium text-amber-800 hover:text-amber-900 underline decoration-amber-300 hover:decoration-amber-800 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 shrink-0"
                    >Fix</a>
                    {% endif %}
                </div>
            </template>
        </div>
    </template>

    <div x-show="hasMore" x-cloak class="mt-3 pt-2 border-t border-stone-100">
        <button
            type="button"
            @click="loadMore()"
            :disabled="loadingMore"
            class="text-xs font-medium text-amber-800 underline decoration-amber-300 hover:decoration-amber-800 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
            x-text="loadingMore ? 'Loading more...' : 'Load more conflicts'"
        ></button>
    </div>
</section>
{% endif %}
