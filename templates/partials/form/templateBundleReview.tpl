{# The whole-template draft review, inside the generator (templateBundleGenerate.tpl). #}
{# A generated draft is held here until Apply; nothing reaches an editor before. #}
{# Each returned section is one line; a changed one is a disclosure holding its issues, a static preview, one note line, and its code behind "Show code". #}
<template x-if="pendingDraft">
    {# tabindex -1: the end-of-run notice's Review button moves focus here. #}
    <section class="mt-3 rounded-md border border-stone-300 border-l-4 bg-white p-3 space-y-3 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
             :class="draftOutcome() === 'ready' ? 'border-l-green-700' : 'border-l-amber-600'"
             tabindex="-1" data-generation-review :data-outcome="draftOutcome()"
             data-testid="template-bundle-review" aria-labelledby="tb-review-heading">
        {# One line from 640px up (the sample name truncates), so its height matches the fixed scroll padding in index.css. Sticky below the site header (2.25rem tall, z-40) from 640px up, so Apply stays reachable while the sections scroll; on a narrow screen it would wrap and take too much of the height. index.css widens scroll-padding while it is on the page, so focus never lands under it. #}
        <div class="sm:sticky sm:top-10 sm:z-30 -mx-3 -mt-3 px-3 py-2 bg-white border-b border-stone-200 rounded-t-md flex flex-wrap sm:flex-nowrap items-center gap-x-3 gap-y-2" data-testid="template-bundle-review-bar">
            <h4 id="tb-review-heading" class="text-sm font-semibold font-mono sm:shrink-0 sm:whitespace-nowrap"
                :class="draftOutcome() === 'ready' ? 'text-green-800' : 'text-amber-800'"
                x-text="draftOutcome() === 'ready' ? 'Draft ready' : 'Draft needs review'"></h4>
            <span class="text-sm font-mono text-stone-600 mr-auto min-w-0">Not applied yet</span>
            <div class="flex flex-wrap sm:flex-nowrap sm:shrink-0 gap-2">
                <button type="button" x-show="canApplyDraft()" @click="applyPendingDraft()" data-testid="template-bundle-apply"
                        class="inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-white bg-amber-700 border border-transparent rounded-md hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Apply</button>
                <button type="button" @click="discardPendingDraft()" data-testid="template-bundle-discard"
                        class="inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-stone-700 bg-stone-100 border border-stone-300 rounded-md hover:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Discard</button>
            </div>
        </div>
        {# Below the bar, not in it: the bar stays one line, and the sample a draft rendered against must never be cut off (a later "Preview against" change does not re-render it). #}
        <p x-show="pendingDraft.entityLabel" class="text-sm text-stone-600 break-words" data-testid="template-bundle-review-entity"
           x-text="'Previewed against ' + pendingDraft.entityLabel + '.'"></p>
        <p x-show="pendingDraft.explanation" class="text-sm text-stone-600" x-text="pendingDraft.explanation"></p>
        <p x-show="pendingDraft.failedSlots.length" data-testid="template-bundle-failed-slots" role="status" class="text-sm font-mono text-amber-800"
           x-text="'Could not generate: ' + pendingDraft.failedSlots.join(', ') + '. ' + (pendingDraft.failedSlots.length === 1 ? 'It was' : 'They were') + ' left as ' + (pendingDraft.failedSlots.length === 1 ? 'it is' : 'they are') + '; generate ' + (pendingDraft.failedSlots.length === 1 ? 'it' : 'them') + ' on their own.'"></p>
        <ul x-show="pendingDraft.issues.length" class="text-sm font-mono text-red-700 list-disc pl-5" data-testid="template-bundle-review-issues">
            <template x-for="(issue, i) in pendingDraft.issues" :key="i">
                <li x-text="issue.message"></li>
            </template>
        </ul>
        {# The totals: the only place unchanged and not-applied sections are counted. #}
        <p data-testid="template-bundle-summary" class="text-sm font-mono font-medium text-stone-700" x-text="'Before and after: ' + draftSummaryLine()"></p>
        <ul class="space-y-2" data-testid="template-bundle-sections-review">
            <template x-for="section in pendingDraft.sections" :key="section.key">
                <li class="min-w-0" :data-testid="'template-bundle-section-review-' + section.key" :data-kind="section.kind">
                    {# An unchanged section is one plain line. #}
                    <template x-if="section.kind === 'unchanged' && !section.hasIssue">
                        <p class="flex flex-wrap gap-x-2 px-3 py-1 text-sm font-mono text-stone-600">
                            <span class="font-medium text-stone-700" x-text="section.label"></span>
                            <template x-for="field in section.fields" :key="field">
                                <span :data-testid="'template-bundle-summary-row-' + field" x-text="(field !== section.fields[0] ? '· ' : '') + (field !== section.key ? 'CSS ' : '') + (field !== section.key && pendingDraft.summaries[field].status === 'unchanged' ? 'unchanged' : pendingDraft.summaries[field].short)"></span>
                            </template>
                        </p>
                    </template>
                    <template x-if="section.kind !== 'unchanged' || section.hasIssue">
                        <details class="template-cluster" :open="pendingDraft.openSections.includes(section.key)" :data-testid="'template-bundle-section-details-' + section.key">
                            <summary class="flex-wrap gap-x-2">
                                <span class="text-sm font-mono font-medium text-stone-900" x-text="section.label"></span>
                                <template x-for="field in section.fields" :key="field">
                                    <span :data-testid="'template-bundle-summary-row-' + field" class="text-sm font-mono"
                                          :class="['cleared', 'blocked'].includes(pendingDraft.summaries[field].status) ? 'text-red-800' : 'text-stone-600'"
                                          x-text="(field !== section.fields[0] ? '· ' : '') + (field !== section.key ? 'CSS ' : '') + (field !== section.key && pendingDraft.summaries[field].status === 'unchanged' ? 'unchanged' : pendingDraft.summaries[field].short)"></span>
                                </template>
                                <span x-show="section.fields.some((field) => draftWarnings(pendingDraft.slots[field], field.endsWith('CSS')).length)"
                                      class="text-sm font-mono text-amber-800">· runs code once applied</span>
                            </summary>
                            <div class="px-3 space-y-2">
                                <template x-for="field in section.fields" :key="field">
                                    <div>
                                        <ul x-show="(pendingDraft.slotIssues[field] || []).length" class="text-sm font-mono text-red-700 list-disc pl-5">
                                            <template x-for="(issue, i) in (pendingDraft.slotIssues[field] || [])" :key="i">
                                                <li x-text="issue.message"></li>
                                            </template>
                                        </ul>
                                        <p x-show="pendingDraft.blocked.includes(field)" :data-testid="'template-bundle-blocked-' + field" class="text-sm font-mono text-red-700" x-text="blockedReason(field)"></p>
                                    </div>
                                </template>
                                <template x-if="section.kind === 'changed' && section.key === 'CustomCSS'">
                                    <p class="text-sm text-stone-600">Shared CSS styles every slot; their previews show it after Apply.</p>
                                </template>
                                {# The static draft preview: sandbox="" (no scripts), a CSP inside the frame, and HTML rebuilt from an allow-list (src/components/draftPreviewClean.js). #}
                                <template x-if="section.kind === 'changed' && section.key !== 'CustomCSS'">
                                    <div class="rounded-md border border-stone-300 overflow-hidden focus-within:ring-2 focus-within:ring-amber-600"
                                         :data-testid="'template-bundle-draft-preview-' + section.key"
                                         x-data="slotPreview({ entityType: '{{ tpEntityType }}', slot: section.key, previewPath: '{{ tpPreviewPath }}', categoryId: {{ tpCarrierId|default:"null" }}, fields: pendingDraft.previewFields, static: true, entityId: pendingDraft.entityId })">
                                        <div class="flex flex-wrap items-center gap-2 px-3 py-1.5 border-b border-stone-200 bg-stone-50">
                                            <p class="text-sm font-mono font-semibold text-stone-700 mr-auto">
                                                <span x-text="'Draft preview of ' + section.label"></span><span x-show="rendersAgainstCarrier()" class="font-normal text-stone-600"> against this category</span><span x-show="incomplete" class="font-normal text-amber-800"> (static, incomplete)</span>
                                            </p>
                                            <div class="ml-auto flex flex-wrap items-center justify-end gap-2 min-w-0">
                                            <span x-show="loading" role="status" class="text-sm text-stone-600 font-mono">Rendering…</span>
                                            <button type="button" @click="tall = !tall" :aria-pressed="tall.toString()" :data-testid="'template-bundle-draft-taller-' + section.key"
                                                    class="inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 aria-pressed:bg-stone-200 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Taller<span class="sr-only" x-text="' draft preview of ' + section.label"></span></button>
                                            <button type="button" x-show="error || keepRefresh" @click="keepRefresh = true; refresh()" @blur="keepRefresh = false" :aria-label="'Refresh the draft preview of ' + section.label"
                                                    class="inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Refresh</button>
                                            </div>
                                        </div>
                                        <p x-show="error" x-text="error" role="alert" class="text-sm text-red-700 font-mono px-3 py-2"></p>
                                        <div class="preview-clip" :class="tall ? '' : 'is-short'">
                                        <iframe x-ref="frame" sandbox="" :title="'Draft preview of ' + section.label"
                                                class="block w-full bg-white border-0" :class="tall ? 'h-64' : (large ? 'h-48' : 'h-32')"></iframe>
                                        </div>
                                        <ul x-show="renderErrors.length" class="border-t border-red-200 bg-red-50 px-3 py-2 space-y-1">
                                            <template x-for="(re, idx) in renderErrors" :key="idx">
                                                <li class="text-sm font-mono text-red-800"><span class="font-semibold" x-text="re.label"></span><span x-text="(re.count > 1 ? ' (×' + re.count + ')' : '') + (re.detail ? ': ' : '')"></span><span class="whitespace-pre-wrap break-words" x-text="re.detail"></span></li>
                                            </template>
                                        </ul>
                                        <p class="border-t border-stone-200 px-3 py-1.5 text-sm text-stone-600" data-testid="template-bundle-draft-note"
                                           x-text="staticNote()"></p>
                                    </div>
                                </template>
                                <details class="template-cluster" :data-testid="'template-bundle-show-code-' + section.key">
                                    <summary class="text-sm">Show code</summary>
                                    <div class="px-3 space-y-3">
                                        <template x-for="field in section.fields" :key="field">
                                            <div :data-testid="'template-bundle-review-slot-' + field" class="min-w-0">
                                                <p class="text-sm font-mono font-medium text-stone-700" x-text="field"></p>
                                                <p x-show="draftWarnings(pendingDraft.slots[field], field.endsWith('CSS')).length" class="text-sm font-mono text-amber-800"
                                                   x-text="'Runs code once applied: ' + draftWarnings(pendingDraft.slots[field], field.endsWith('CSS')).join(', ') + ' (highlighted).'"></p>
                                                {% include "/partials/form/templateDraftDiff.tpl" with rows="pendingDraft.diffs[field]" test_id="'template-bundle-diff-' + field" label="field" %}
                                                <pre tabindex="0" role="region" :aria-label="'Draft text of ' + field" :data-testid="'template-bundle-review-text-' + field" class="mt-1 max-h-40 overflow-auto rounded border border-stone-200 bg-stone-50 p-2 text-xs font-mono whitespace-pre-wrap break-all focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"><template x-for="(segment, i) in draftSegments(pendingDraft.slots[field] || '(empty)', field.endsWith('CSS'))" :key="i"><span :class="segment.flagged ? 'bg-amber-200 text-stone-900 outline outline-1 outline-amber-700' : ''" x-text="segment.text"></span></template></pre>
                                            </div>
                                        </template>
                                    </div>
                                </details>
                            </div>
                        </details>
                    </template>
                </li>
            </template>
        </ul>
        <div class="flex flex-wrap gap-2" x-show="pendingDraft.sections.length > 3">
            <button type="button" x-show="canApplyDraft()" @click="applyPendingDraft()" data-testid="template-bundle-apply-end"
                    class="inline-flex items-center px-3 py-1.5 text-sm font-mono font-medium text-white bg-amber-700 border border-transparent rounded-md hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Apply</button>
        </div>
    </section>
</template>
