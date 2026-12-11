{# The whole-template generator, in the Templates section after "Preview against", whose entity it sends as the sample. Include with carrier = category | resourceCategory | noteType. #}
{# A second mount of templateBundle (role 'generate'): its init only lists the sections and checks the schema; reuse lives in templateBundleTools.tpl. #}
<div class="border-l-4 border-amber-600 bg-amber-50/40 pl-4 pr-3 py-3 space-y-2"
     x-data="templateBundle({ carrier: '{{ carrier }}', role: 'generate' })"
     @focusin="refreshSchemaNotice()"
     data-testid="template-bundle-generator" data-generation-host>
    <h3 id="editor-generate" tabindex="-1" class="text-base font-semibold text-stone-900 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Generate templates with AI</h3>
    <label class="block text-sm font-mono font-medium text-stone-700" for="tb-generate-prompt">Describe the templates you want</label>
    <div class="flex flex-wrap items-start gap-2">
        <textarea id="tb-generate-prompt" x-model="generationPrompt" rows="2" x-ref="bundlePrompt"
                  data-testid="template-bundle-generate-prompt"
                  aria-describedby="tb-generate-help"
                  class="flex-1 min-w-[min(100%,20rem)] field-sizing-content rounded-md border-stone-300 text-sm focus:border-amber-500 focus:ring-amber-500"
                  placeholder="e.g. A recipe card with the cooking time, a photo, and a list of ingredients"></textarea>
        <button type="button" @click="generateBundle()" :disabled="generating"
                x-ref="bundleGenerate"
                data-testid="template-bundle-generate-button"
                :aria-busy="generating.toString()"
                class="shrink-0 inline-flex items-center px-4 py-2 text-sm font-mono font-medium text-amber-800 bg-white border border-amber-700 rounded-md hover:bg-amber-50 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer">
            <span x-text="generating ? 'Generating…' : 'Generate templates'">Generate templates</span>
        </button>
    </div>
    <p id="tb-generate-help" class="text-sm text-stone-600">Shows exactly what would go to the AI provider (this description, the Meta schema, a sample entity) and sends it only when you approve. Nothing is filled until you press Apply.</p>
    <p x-show="schemaEmpty" x-cloak data-testid="template-generate-schema-notice" class="text-sm text-amber-800">The Meta schema has no fields yet, so generated templates can rely only on built-in fields and on whatever the sample entities hold. <a href="#editor-metadata" class="underline decoration-amber-400 hover:decoration-amber-800 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Add fields under Metadata</a></p>
    <details class="template-cluster" data-testid="template-bundle-sections" x-show="sections.length">
        <summary class="gap-2">
            <span class="text-sm font-mono">Choose sections</span>
            <span class="text-xs font-mono text-stone-600" x-text="selectedSections.length ? selectedSections.length + ' selected' : 'Generator chooses'">Generator chooses</span>
        </summary>
        <div class="px-3 pb-3 space-y-2">
            <p class="text-sm text-stone-600">Writes several sections at once. Each slot also has its own Generate. Leave all unticked to let the generator choose; each section is written together with its CSS, and Shared CSS only gains new rules after your existing CSS.</p>
            <fieldset>
                <legend class="sr-only">Sections to generate</legend>
                <div class="space-y-3">
                    <template x-for="group in sectionGroups" :key="group.name">
                        <fieldset class="min-w-0">
                            <legend class="mb-1 text-xs font-mono font-semibold uppercase tracking-wider text-stone-700" x-text="group.name" x-show="group.name"></legend>
                            <div class="grid grid-cols-1 gap-x-4 gap-y-1 sm:grid-cols-2 lg:grid-cols-3">
                                <template x-for="section in group.sections" :key="section.field">
                                    <label class="flex min-w-0 items-center gap-2 text-sm text-stone-700 min-h-6">
                                        <input type="checkbox" :value="section.field" x-model="selectedSections"
                                               :data-testid="'template-bundle-section-' + section.field"
                                               class="shrink-0 rounded border-stone-300 text-amber-700 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-1 focus-visible:ring-amber-600">
                                        <span class="min-w-0 break-words" x-text="section.label"></span>
                                    </label>
                                </template>
                            </div>
                        </fieldset>
                    </template>
                </div>
            </fieldset>
        </div>
    </details>
    {% include "/partials/form/templateRunProgress.tpl" with name="bundle" field_id="tb-run" %}
    {# Always mounted: focus waits here while a sent generation runs (Generate is disabled). #}
    <p x-text="message" role="status" x-ref="bundleStatus" tabindex="-1" data-testid="template-bundle-status"
       class="text-sm font-mono empty:hidden focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"
       :class="messageKind === 'warn' ? 'text-amber-800' : 'text-stone-600'"></p>
    {% include "/partials/form/templateBundleReview.tpl" %}
    <template x-if="groundingChanged">
        <button type="button" @click="generateBundle()" data-testid="template-bundle-review-again"
                class="px-2 py-1 text-xs font-mono text-stone-700 bg-white border border-stone-300 rounded-md hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Review again</button>
    </template>
</div>
