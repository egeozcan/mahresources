{# A note app block on the note page. with block (Alpine) canWrite shareBaseUrl shareUrlConfigured. #}
{# Alpine expressions here avoid double braces: pongo2 would read them. Logic lives in src/components/blocks/blockApp.js. #}
{% if canWrite %}
<div x-data="blockApp(() => block, {
        canEdit: true,
        shareBaseUrl: '{{ shareBaseUrl|default:''|escapejs }}',
        shareUrlConfigured: {% if shareUrlConfigured %}true{% else %}false{% endif %},
        assetVersion: '{{ assetVersion|escapejs }}',
        isFirstApp: () => (blocks.find(b => b.type === 'app') || {}).id === block.id,
        appBlocks: () => blocks.filter(b => b.type === 'app'),
        isEditing: () => blockEditing(block.id),
        registerSaveHandlers: (handlers) => registerSaveHandlers(block.id, handlers)
    })" @note-share-changed.window="shareChangedElsewhere($event)" class="note-app-block space-y-4" data-testid="note-app-block" role="group" :aria-labelledby="'note-app-title-' + block.id">
    <h3 :id="'note-app-title-' + block.id" class="text-lg font-semibold font-mono text-stone-900" x-text="view ? view.title : ((block.content || {}).title || 'App')"></h3>
    <p x-show="loading" class="text-sm text-stone-600" role="status">Loading app…</p>
    <p x-show="loadError" x-cloak role="alert" class="text-sm text-red-800 bg-red-50 border border-red-200 rounded p-2" x-text="loadError"></p>

    <template x-if="view">
        <div class="space-y-4">

            {# Inert grants first: a grant that stopped working is never a footnote. #}
            <template x-if="inertGrants.length > 0">
                <div class="border-l-4 border-amber-700 bg-amber-50 text-amber-950 p-3 text-sm" data-testid="app-inert-banner">
                    <p class="font-semibold" x-text="inertGrants.length === 1 ? '1 grant isn\'t working for visitors:' : inertGrants.length + ' grants aren\'t working for visitors:'"></p>
                    <ul class="list-disc pl-5 mt-1">
                        <template x-for="g in inertGrants" :key="g.id">
                            <li><span class="font-medium" x-text="g.label"></span>: <span x-text="g.problem"></span></li>
                        </template>
                    </ul>
                </div>
            </template>

            {# Published preview: the published code against live grants, as visitors run it. #}
            <template x-if="hasPublished && liveShown">
                <section data-note-app data-app-state="live" x-init="attachPreview($el, 'published')" :aria-label="'Live preview of ' + appLabel" class="space-y-1">
                    <p class="text-xs text-stone-700">Live preview: writes are real.<span x-show="view.approvingTakesOverShare"> Previewing with your rights; visitors use <span x-text="view.sharerName"></span>'s.</span></p>
                    <p class="text-sm text-stone-700" role="status" data-app-status></p>
                    <button type="button" data-app-reload hidden class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Reload app</button>
                    <iframe :title="'Live preview of ' + appLabel" sandbox="allow-scripts allow-forms" class="block w-full h-80 border border-stone-300 bg-white"
                            :data-src="frameBase + '&mode=published'" :data-block-id="block.id" data-preview-mode="published" height="320"></iframe>
                    <div role="region" :aria-label="'Messages from ' + appLabel">
                        <p class="sr-only" role="status" data-app-live></p>
                        <p class="sr-only" role="alert" data-app-alert></p>
                        <div data-app-toast hidden class="fixed bottom-4 left-4 right-4 z-50 mx-auto max-w-xl flex flex-wrap items-center justify-between gap-3 bg-white text-stone-900 border-2 border-amber-700 rounded-lg shadow-lg px-4 py-3">
                            <span data-app-toast-text></span>
                            <button type="button" data-app-toast-dismiss class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Dismiss</button>
                        </div>
                    </div>
                </section>
            </template>

            {# Draft preview: sample data only, inert until the owner chooses to interact. #}
            <template x-if="draftLoaded">
                <section x-show="draftOpen" :id="'note-app-draft-' + block.id" data-note-app data-app-state="live" x-init="attachPreview($el, 'draft')" :aria-label="'Draft preview of ' + appLabel" class="space-y-1 border border-dashed border-stone-400 rounded p-2" data-testid="app-draft-preview">
                    <p class="text-sm font-semibold text-stone-900" x-show="!hasPublished">Not published yet: showing your draft with sample data</p>
                    <p class="text-xs text-stone-700" data-testid="app-draft-label">Draft with sample data. Not the live app; don't type real information here.</p>
                    <div class="flex flex-wrap gap-2">
                        <button type="button" x-show="!draftInteractive" @click="interactWithDraft()" class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-600">Interact with draft</button>
                        <button type="button" @click="runDraft()" data-testid="app-run-draft" class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-600">Run draft</button>
                        <button type="button" x-show="!hasPublished" @click="openApprove({ names: null, opener: $el })" class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Review and publish</button>
                    </div>
                    <p class="text-sm text-stone-700" role="status" data-app-status></p>
                    <button type="button" data-app-reload hidden class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Reload app</button>
                    <iframe :title="'Draft preview of ' + appLabel" sandbox="allow-scripts allow-forms" class="block w-full h-80 border border-stone-300 bg-white" :inert="!draftInteractive"
                            :data-src="frameBase + '&mode=draft'" :data-block-id="block.id" data-preview-mode="draft" height="320"></iframe>
                    <div role="region" :aria-label="'Messages from the draft of ' + appLabel">
                        <p class="sr-only" role="status" data-app-live></p>
                        <p class="sr-only" role="alert" data-app-alert></p>
                        <div data-app-toast hidden class="fixed bottom-4 left-4 right-4 z-50 mx-auto max-w-xl flex flex-wrap items-center justify-between gap-3 bg-white text-stone-900 border-2 border-amber-700 rounded-lg shadow-lg px-4 py-3">
                            <span data-app-toast-text></span>
                            <button type="button" data-app-toast-dismiss class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Dismiss</button>
                        </div>
                    </div>
                </section>
            </template>
            <button type="button" x-show="hasPublished" @click="draftOpen ? draftOpen = false : showDraft()" :aria-expanded="draftOpen.toString()"
                    class="px-3 py-1 text-sm rounded border border-stone-300 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-600"
                    x-text="draftOpen ? 'Hide draft preview' : 'Show draft preview'"></button>

            {# ---- Edit mode: the code and the grants ---- #}
            <template x-if="editing">
                <div class="space-y-4" data-testid="app-editors">
                    <section :aria-label="'App code of ' + appLabel" class="border border-stone-300 rounded-lg p-3 space-y-2 bg-white">
                        <h3 :id="'note-app-code-heading-' + block.id" class="m-0 text-sm font-semibold font-mono text-stone-900">App code</h3>
                        <p class="text-xs text-stone-700 m-0">Saving changes the draft only. Visitors keep running the published version until you review and publish.</p>
                        <div>
                            <label :for="'note-app-title-input-' + block.id" class="block text-xs font-medium text-stone-800">Title</label>
                            <input :id="'note-app-title-input-' + block.id" type="text" x-model="editor.title" maxlength="120" data-testid="app-title-input"
                                   class="w-full px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                        </div>
                        <div>
                            <label :for="'note-app-html-' + block.id" class="block text-xs font-medium text-stone-800">HTML, CSS and JS (a body fragment)</label>
                            <textarea :id="'note-app-html-' + block.id" x-model="editor.html" rows="14" spellcheck="false" data-testid="app-html-input"
                                      :aria-describedby="'note-app-html-size-' + block.id + (editor.errors.length ? ' note-app-html-errors-' + block.id : '')"
                                      :aria-invalid="(editor.errors.length > 0).toString()"
                                      class="w-full px-2 py-1 border border-stone-400 rounded font-mono text-xs leading-relaxed focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"></textarea>
                            <p :id="'note-app-html-size-' + block.id" class="text-xs m-0" :class="htmlTooLarge ? 'text-red-800 font-medium' : 'text-stone-700'" data-testid="app-html-size"
                               x-text="htmlSizeText + (htmlTooLarge ? ': too large to save' : '')"></p>
                        </div>
                        <div x-show="editor.errors.length > 0" :id="'note-app-html-errors-' + block.id" role="alert" data-testid="app-lint-errors" class="border-l-4 border-red-700 bg-red-50 p-2 text-sm text-red-950">
                            <p class="m-0 font-semibold">These problems block saving:</p>
                            <ul class="list-disc pl-5 m-0">
                                <template x-for="(f, i) in editor.errors" :key="i"><li x-text="(f.line ? 'Line ' + f.line + ': ' : '') + f.message"></li></template>
                            </ul>
                        </div>
                        <template x-if="view.lint.warnings.length > 0">
                            <details data-testid="app-lint-warnings">
                                <summary class="cursor-pointer text-sm py-1 text-stone-900" x-text="view.lint.warnings.length + (view.lint.warnings.length === 1 ? ' lint warning' : ' lint warnings') + ' in the saved draft'"></summary>
                                <ul class="list-disc pl-5 text-sm m-0">
                                    <template x-for="(f, i) in view.lint.warnings" :key="i"><li x-text="(f.line ? 'Line ' + f.line + ': ' : '') + f.message"></li></template>
                                </ul>
                            </details>
                        </template>
                        <div class="flex flex-wrap items-center gap-2">
                            <button type="button" @click="saveCode()" :disabled="editor.busy || htmlTooLarge || !codeDirty" data-testid="app-save-code"
                                    class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Save code</button>
                            <p role="status" data-testid="app-code-status" class="m-0 text-sm" :class="editor.statusIsError ? 'text-red-800' : 'text-stone-800'" x-text="editor.status"></p>
                            <button type="button" x-show="editor.conflict" @click="loadCurrentCode()" data-testid="app-load-current-code"
                                    class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Load current code</button>
                        </div>
                    </section>

                    <section :aria-label="'Grants (JSON) of ' + appLabel" class="border border-stone-300 rounded-lg p-3 space-y-2 bg-white">
                        <h3 :id="'note-app-grants-heading-' + block.id" class="m-0 text-sm font-semibold font-mono text-stone-900">Grants (JSON)</h3>
                        <p class="text-xs text-stone-700 m-0">What the app may read and write, as a list of {name, kind, label, config}. A new grant, or a change that gives visitors more, saves as pending and needs your approval. Narrowing keeps a grant's state. Adding <code>"searchable": true</code> to a field adds that answer to what global search finds; private fields can't be searchable.</p>
                        <div>
                            <label :for="'note-app-grants-json-' + block.id" class="block text-xs font-medium text-stone-800">Grants as JSON</label>
                            <textarea :id="'note-app-grants-json-' + block.id" x-model="grantsEditor.text" rows="12" spellcheck="false" data-testid="app-grants-input"
                                      :aria-describedby="grantsEditor.errors.length ? 'note-app-grants-errors-' + block.id : null"
                                      :aria-invalid="(grantsEditor.errors.length > 0).toString()"
                                      class="w-full px-2 py-1 border border-stone-400 rounded font-mono text-xs leading-relaxed focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600"></textarea>
                        </div>
                        <div x-show="grantsEditor.errors.length > 0" :id="'note-app-grants-errors-' + block.id" role="alert" data-testid="app-grants-errors" class="border-l-4 border-red-700 bg-red-50 p-2 text-sm text-red-950">
                            <p class="m-0 font-semibold">These problems need fixing:</p>
                            <ul class="list-disc pl-5 m-0">
                                <template x-for="(er, i) in grantsEditor.errors" :key="i"><li><span x-show="er.path" class="font-mono" x-text="er.path + ': '"></span><span x-text="er.message"></span></li></template>
                            </ul>
                        </div>
                        <div class="flex flex-wrap items-center gap-2">
                            <button type="button" @click="reviewGrants()" :disabled="grantsEditor.busy" data-testid="app-review-grants"
                                    class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Review changes</button>
                            <button type="button" @click="saveGrantsText()" :disabled="grantsEditor.busy || !grantsDirty" data-testid="app-save-grants"
                                    class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Save grants</button>
                            <p role="status" data-testid="app-grants-status" class="m-0 text-sm" :class="grantsEditor.statusIsError ? 'text-red-800' : 'text-stone-800'" x-text="grantsEditor.status"></p>
                            <button type="button" x-show="grantsEditor.conflict" @click="loadCurrentGrants()" data-testid="app-load-current-grants"
                                    class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Load current grants</button>
                        </div>
                        <template x-if="grantsReviewIsCurrent">
                            <div data-testid="app-grants-review" class="border border-stone-300 rounded p-2 space-y-2 bg-stone-50 text-sm">
                                <p class="m-0 font-semibold">What saving would do</p>
                                <template x-if="grantsEditor.review.takenOffline.length > 0">
                                    <p class="m-0 border-l-4 border-amber-700 bg-amber-50 text-amber-950 p-2" data-testid="app-review-offline"
                                       x-text="'Saving this takes ' + grantsEditor.review.takenOffline.map((n) => '\'' + reviewLabel(n) + '\'').join(', ') + ' offline for visitors until you approve ' + (grantsEditor.review.takenOffline.length === 1 ? 'it' : 'them') + ' again.'"></p>
                                </template>
                                <ul class="list-none p-0 m-0 space-y-2">
                                    <template x-for="r in grantsEditor.review.grants" :key="r.name">
                                        <li class="border border-stone-200 bg-white rounded p-2" data-testid="app-review-grant">
                                            <p class="m-0 font-medium"><span x-text="reviewLabel(r.name)"></span>: <span data-testid="app-review-change" x-text="changeText(r.change)"></span></p>
                                            <template x-for="(line, li) in r.summary.lines" :key="li">
                                                <p class="m-0" :class="line.strong ? 'font-bold' : ''" x-text="line.text"></p>
                                            </template>
                                            <pre x-show="r.summary.mrql" class="m-0 p-2 bg-stone-100 rounded text-xs whitespace-pre-wrap break-words" x-text="r.summary.mrql"></pre>
                                            <p x-show="r.willCreateGroup" class="m-0 text-xs" x-text="'Creates the group \'' + r.willCreateGroup + '\' when saved.'"></p>
                                        </li>
                                    </template>
                                </ul>
                                <template x-if="grantsEditor.strip">
                                    <p class="m-0" data-testid="app-review-strip" x-text="'Saving also asks to remove the private fields from ' + (grantsEditor.strip.entries || 'the') + ' entry notes: nothing marks them private once the grant stops declaring them. The notes stay.'"></p>
                                </template>
                                <template x-if="grantsEditor.drop">
                                    <p class="m-0" data-testid="app-review-drop" x-text="'Saving also asks to unlink ' + (grantsEditor.drop.entries || 'the') + ' entries from the app, because the grant that holds them is removed: they leave your entries view and visitors can no longer edit their own. The notes stay.'"></p>
                                </template>
                                <template x-if="grantsEditor.review.removed.length > 0">
                                    <p class="m-0" x-text="'Removes ' + grantsEditor.review.removed.map((n) => '\'' + reviewLabel(n) + '\'').join(', ') + '. Entries visitors already saved stay as notes: nothing is deleted.'"></p>
                                </template>
                            </div>
                        </template>
                    </section>
                </div>
            </template>

            {# ---- The Exposure panel ---- #}
            <section :aria-label="'Exposure of ' + appLabel" class="border border-stone-200 rounded-lg bg-stone-50" data-testid="app-exposure">
                <h4 :id="'note-app-exposure-' + block.id" class="m-0">
                    <button type="button" @click="panelOpen = !panelOpen" :aria-expanded="panelOpen.toString()" :aria-controls="'note-app-exposure-body-' + block.id"
                            class="flex w-full items-center justify-between px-3 py-2 text-left text-sm font-semibold font-mono text-stone-900 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-stone-600">
                        <span>Exposure</span>
                        <span aria-hidden="true" x-text="panelOpen ? '−' : '+'"></span>
                    </button>
                </h4>
                <div :id="'note-app-exposure-body-' + block.id" x-show="panelOpen" class="px-3 pb-3 space-y-3 text-sm text-stone-800">

                    <p data-testid="app-status" class="font-medium">
                        <span x-text="statusHeading"></span>
                        <template x-if="view.shared && !view.paused && shareLink">
                            <span><a :href="shareLink" class="text-amber-800 underline break-all" x-text="shareLink"></a>
                                (<button type="button" @click="copyLink()" class="text-amber-800 underline focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Copy</button>).</span>
                        </template>
                    </p>

                    <p x-show="hasPublished && view.draftDiffersFromPublished" data-testid="app-draft-note">
                        Visitors see the version published on <span x-text="publishedOn"></span>. Your changes are a draft.
                        <button type="button" @click="openApprove({ names: null, opener: $el })" class="ml-1 px-2 py-0.5 rounded border border-amber-700 bg-amber-700 text-white text-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Review and publish</button>
                    </p>
                    <p x-show="!hasPublished">This app has not been published, so visitors see "This app hasn't been published yet."</p>

                    {# What else the share shows, once for the whole note. #}
                    <div x-show="cfg.isFirstApp()" data-testid="app-share-exposure">
                        <p>Visitors see the note name and the apps below, nothing else.</p>
                        <template x-if="view.exposure.notShared.length > 0">
                            <div>
                                <p class="font-medium mt-1">Not shared while this note has an app</p>
                                <ul class="list-disc pl-5">
                                    <template x-for="(item, i) in view.exposure.notShared" :key="i">
                                        <li><span x-text="item.kind"></span>: <span x-text="item.label"></span></li>
                                    </template>
                                </ul>
                            </div>
                        </template>
                        <p x-show="view.exposure.noteHookPlugins.length > 0" data-testid="app-share-hook-plugins">
                            Enabled plugins with note hooks: <span x-text="view.exposure.noteHookPlugins.join(', ')"></span>.
                            What visitors submit is an ordinary note write, so those plugins see it.
                        </p>
                    </div>

                    <template x-if="view.check && view.check.findings.length > 0">
                        <div data-testid="app-runtime-warnings">
                            <p class="font-medium">Runtime accessibility warnings</p>
                            <ul class="list-disc pl-5">
                                <template x-for="(f, i) in view.check.findings" :key="i">
                                    <li><span x-text="ruleText(f.rule)"></span> (<span x-text="f.count"></span>)</li>
                                </template>
                            </ul>
                        </div>
                    </template>
                    <p x-show="healthLine" class="text-xs text-stone-700" x-text="healthLine"></p>

                    <p x-show="view.grants.length === 0">No grants: visitors can look at the app but it reads and writes nothing.</p>

                    <ul class="space-y-3 list-none p-0">
                        <template x-for="g in view.grants" :key="g.id">
                            <li class="border border-stone-200 bg-white rounded p-3 space-y-2" data-testid="app-grant" :data-grant-name="g.name">
                                <div class="flex flex-wrap items-center gap-2">
                                    <h5 class="m-0 text-sm font-semibold text-stone-900" x-text="g.label"></h5>
                                    <span data-testid="app-grant-state" class="px-2 py-0.5 rounded text-xs font-medium border"
                                          :class="g.state === 'enabled' ? (g.problem ? 'bg-amber-100 text-amber-950 border-amber-700' : 'bg-green-100 text-green-950 border-green-700') : (g.state === 'disabled' ? 'bg-stone-100 text-stone-800 border-stone-500' : 'bg-amber-50 text-amber-950 border-amber-600')"
                                          x-text="grantStateText(g)"></span>
                                    <span x-show="g.labelChangedSinceApproval" class="text-xs text-amber-900">Label changed since approval</span>
                                </div>
                                <p x-show="g.problem" class="text-amber-950 bg-amber-50 border border-amber-300 rounded p-2" x-text="g.problem"></p>
                                <div class="space-y-1">
                                    <template x-for="(line, li) in g.summary.lines" :key="li">
                                        <p class="m-0" :class="line.strong ? 'font-bold' : ''" x-text="line.text"></p>
                                    </template>
                                    <pre x-show="g.summary.mrql" class="m-0 p-2 bg-stone-100 rounded text-xs whitespace-pre-wrap break-words" x-text="g.summary.mrql"></pre>
                                </div>
                                <p x-show="authOff && g.kind === 'query'" class="text-xs text-amber-950">Runs with full access: authentication is off.</p>
                                <p x-show="entryCountText(g)" class="text-xs text-stone-700" data-testid="app-grant-count" x-text="entryCountText(g)"></p>
                                <p class="text-xs text-stone-700" x-text="approvalText(g)"></p>

                                <details class="text-sm">
                                    <summary class="cursor-pointer inline-block py-1 px-1 mb-1 text-amber-900 font-medium focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Narrow this grant</summary>
                                    <div class="mt-2 space-y-3">
                                        <fieldset x-show="isCollection(g)" class="border border-stone-200 rounded p-2">
                                            <legend class="px-1 text-xs font-medium">What visitors can do</legend>
                                            <template x-for="perm in ['list', 'create', 'update', 'delete']" :key="perm">
                                                <label class="mr-4 inline-flex items-center gap-1">
                                                    <input type="checkbox" :checked="permits(g, perm)" :aria-disabled="busy" @change="togglePermission(g, perm, $event.target)" class="rounded border-stone-400">
                                                    <span x-text="perm"></span>
                                                </label>
                                            </template>
                                            <p class="text-xs text-stone-600 mt-1">Unchecking saves at once. Checking turns the grant back to pending until you approve it.</p>
                                        </fieldset>

                                        <div x-show="(g.config.fields || []).length > 0">
                                            <p class="text-xs font-medium">Fields</p>
                                            <ul class="list-none p-0 m-0 space-y-1">
                                                <template x-for="f in (g.config.fields || [])" :key="typeof f === 'string' ? f : f.name">
                                                    <li class="flex flex-wrap items-center gap-3">
                                                        <span class="font-mono" x-text="typeof f === 'string' ? f : f.name"></span>
                                                        <template x-if="typeof f !== 'string'">
                                                            <span class="text-xs text-stone-600" x-text="f.type + (f.required ? ', required' : '')"></span>
                                                        </template>
                                                        <template x-if="typeof f !== 'string'">
                                                            <label class="inline-flex items-center gap-1">
                                                                <input type="checkbox" :checked="f.private" :aria-disabled="f.private || busy" @change="makeFieldPrivate(g, f.name, $el)" class="rounded border-stone-400">
                                                                <span x-text="'Write-only: ' + f.name + ' (never shown to visitors)'"></span>
                                                            </label>
                                                        </template>
                                                        <button type="button" :aria-disabled="busy" @click="removeField(g, typeof f === 'string' ? f : f.name)" :data-app-field-remove="typeof f === 'string' ? f : f.name"
                                                                :aria-label="'Remove field ' + (typeof f === 'string' ? f : f.name) + ' from ' + g.label"
                                                                class="px-2 py-0.5 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Remove field</button>
                                                    </li>
                                                </template>
                                            </ul>
                                        </div>

                                        <div class="flex flex-wrap items-end gap-2">
                                            <div>
                                                <label :for="'note-app-limit-' + block.id + '-' + g.name" class="block text-xs font-medium" x-text="limitLabel(g)"></label>
                                                <input :id="'note-app-limit-' + block.id + '-' + g.name" type="number" min="1" x-model.number="limitDrafts[g.name]" :disabled="busy"
                                                       class="w-28 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                            </div>
                                            <button type="button" :aria-disabled="busy" @click="lowerLimit(g)" :aria-label="'Lower the limit of ' + g.label"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Lower</button>
                                        </div>

                                        <div class="flex flex-wrap gap-2">
                                            <button type="button" x-show="isCollection(g) && g.config.listScope === 'all' && permits(g, 'list')" :aria-disabled="busy" @click="narrowScope(g, 'listScope')"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Show visitors only their own entries</button>
                                            <button type="button" x-show="isCollection(g) && g.config.editScope === 'all' && (permits(g, 'update') || permits(g, 'delete'))" :aria-disabled="busy" @click="narrowScope(g, 'editScope')"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Let visitors change only their own entries</button>
                                            <button type="button" x-show="g.kind === 'query' && g.config.total" :aria-disabled="busy" @click="hideTotal(g)"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Stop showing the total</button>
                                        </div>
                                    </div>
                                </details>

                                <details class="text-sm" x-show="g.kind === 'collection' || g.kind === 'query'">
                                    <summary class="cursor-pointer inline-block py-1 px-1 mb-1 text-amber-900 font-medium focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Widen this grant</summary>
                                    <div class="mt-2 space-y-3" x-show="widen[g.name]">
                                        <p class="text-xs text-stone-700 m-0">Each of these saves the grant as pending: nothing changes for visitors until you approve it. <span x-show="g.state === 'enabled'">Saving takes it offline until then.</span></p>

                                        <fieldset x-show="isCollection(g) && missingPermissions(g).length > 0" class="border border-stone-200 rounded p-2">
                                            <legend class="px-1 text-xs font-medium">Let visitors do more</legend>
                                            <template x-for="perm in missingPermissions(g)" :key="perm">
                                                <label class="mr-4 inline-flex items-center gap-1">
                                                    <input type="checkbox" :aria-disabled="busy" @change="togglePermission(g, perm, $event.target)" class="rounded border-stone-400">
                                                    <span x-text="'Allow visitors to ' + perm"></span>
                                                </label>
                                            </template>
                                        </fieldset>

                                        <div class="flex flex-wrap items-end gap-2">
                                            <div>
                                                <label :for="'note-app-raise-' + block.id + '-' + g.name" class="block text-xs font-medium" x-text="'Raise ' + (g.kind === 'collection' ? 'the entry cap' : 'rows per page') + ' above ' + g.config[limitKey(g)]"></label>
                                                <input :id="'note-app-raise-' + block.id + '-' + g.name" type="number" min="1" x-model="widen[g.name].limit" :disabled="busy" data-testid="app-raise-input"
                                                       class="w-28 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                            </div>
                                            <button type="button" :aria-disabled="busy" @click="raiseLimit(g)" :aria-label="'Raise the limit of ' + g.label"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Raise</button>
                                        </div>

                                        <fieldset x-show="isCollection(g)" class="border border-stone-200 rounded p-2 space-y-2">
                                            <legend class="px-1 text-xs font-medium">Add a field</legend>
                                            <div class="flex flex-wrap gap-3">
                                                <div>
                                                    <label :for="'note-app-nf-name-' + block.id + '-' + g.name" class="block text-xs font-medium">New field name</label>
                                                    <input :id="'note-app-nf-name-' + block.id + '-' + g.name" type="text" x-model="widen[g.name].name" maxlength="40" autocomplete="off"
                                                           class="w-40 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                                </div>
                                                <div>
                                                    <label :for="'note-app-nf-type-' + block.id + '-' + g.name" class="block text-xs font-medium">New field type</label>
                                                    <select :id="'note-app-nf-type-' + block.id + '-' + g.name" x-model="widen[g.name].type"
                                                            class="px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                                        <option value="string">string (one line)</option>
                                                        <option value="text">text (many lines)</option>
                                                        <option value="number">number</option>
                                                        <option value="boolean">boolean</option>
                                                        <option value="enum">enum (choose one)</option>
                                                        <option value="date">date</option>
                                                    </select>
                                                </div>
                                                <div x-show="widen[g.name].type === 'string' || widen[g.name].type === 'text'">
                                                    <label :for="'note-app-nf-len-' + block.id + '-' + g.name" class="block text-xs font-medium">Longest allowed, in characters</label>
                                                    <input :id="'note-app-nf-len-' + block.id + '-' + g.name" type="number" min="1" x-model="widen[g.name].maxLength"
                                                           class="w-28 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                                </div>
                                                <div x-show="widen[g.name].type === 'enum'">
                                                    <label :for="'note-app-nf-opts-' + block.id + '-' + g.name" class="block text-xs font-medium">Options, separated by commas</label>
                                                    <input :id="'note-app-nf-opts-' + block.id + '-' + g.name" type="text" x-model="widen[g.name].options"
                                                           class="w-48 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                                </div>
                                                <div x-show="widen[g.name].type === 'number'">
                                                    <label :for="'note-app-nf-min-' + block.id + '-' + g.name" class="block text-xs font-medium">Smallest allowed number</label>
                                                    <input :id="'note-app-nf-min-' + block.id + '-' + g.name" type="number" x-model="widen[g.name].min"
                                                           class="w-28 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                                </div>
                                                <div x-show="widen[g.name].type === 'number'">
                                                    <label :for="'note-app-nf-max-' + block.id + '-' + g.name" class="block text-xs font-medium">Largest allowed number</label>
                                                    <input :id="'note-app-nf-max-' + block.id + '-' + g.name" type="number" x-model="widen[g.name].max"
                                                           class="w-28 px-2 py-1 border border-stone-400 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                                </div>
                                            </div>
                                            <div class="flex flex-wrap items-center gap-4">
                                                <label class="inline-flex items-center gap-1"><input type="checkbox" x-model="widen[g.name].required" class="rounded border-stone-400"> <span>New field is required</span></label>
                                                <label class="inline-flex items-center gap-1"><input type="checkbox" x-model="widen[g.name].private" class="rounded border-stone-400"> <span>New field is write-only (never shown to visitors)</span></label>
                                                <button type="button" :aria-disabled="busy" @click="addField(g)" :aria-label="'Add the field to ' + g.label" data-testid="app-add-field"
                                                        class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Add field</button>
                                            </div>
                                        </fieldset>
                                    </div>
                                </details>

                                <div class="flex flex-wrap gap-2">
                                    <button type="button" x-show="g.state === 'pending'" data-app-grant-action="approve" @click="openApprove({ names: [g.name], opener: $el })" :aria-label="'Approve ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Approve</button>
                                    <button type="button" x-show="g.state === 'disabled'" data-app-grant-action="enable" @click="openApprove({ names: [g.name], opener: $el })" :aria-label="'Enable ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Enable</button>
                                    <button type="button" x-show="g.state === 'enabled'" data-app-grant-action="disable" :disabled="busy" @click="disableGrant(g)" :aria-label="'Disable ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Disable</button>
                                    <button type="button" x-show="isCollection(g)" @click="openEntries(g, $el)" :aria-label="'View entries of ' + g.label" data-testid="app-view-entries"
                                            class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">View entries</button>
                                    <button type="button" data-app-grant-action="remove" :disabled="busy" @click="removeGrant(g)" :aria-label="'Remove ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-red-700 bg-white text-red-800 hover:bg-red-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-600">Remove</button>
                                </div>
                            </li>
                        </template>
                    </ul>

                    <div class="flex flex-wrap gap-2" role="group" aria-label="Sharing and pausing">
                        <button type="button" x-show="!view.shared" data-app-action="share" :disabled="busy" @click="share()"
                                class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Share</button>
                        <button type="button" x-show="view.shared" data-app-action="rotate" :aria-disabled="busy" @click="rotate()"
                                class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 aria-disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Rotate link</button>
                        <button type="button" x-show="view.shared" data-app-action="stop-sharing" :disabled="busy" @click="stopSharing()"
                                class="px-3 py-1 text-sm rounded border border-red-700 bg-white text-red-800 hover:bg-red-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-600">Stop sharing</button>
                        <button type="button" x-show="!view.paused" data-app-action="pause" :disabled="busy" @click="pause()"
                                class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Pause all</button>
                        <button type="button" x-show="view.paused" data-app-action="resume" :disabled="busy" @click="resume()"
                                class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Resume</button>
                    </div>

                    <p role="status" aria-live="polite" data-testid="app-message" class="min-h-[1.25rem]" :class="messageIsError ? 'text-red-800' : 'text-stone-800'" x-text="message"></p>
                    <p x-show="authOff" class="text-xs text-stone-700">With authentication off, anyone who can reach this server's API can approve grants.</p>
                </div>
            </section>

            {# ---- The Approve dialog ---- #}
            <template x-if="approve.open">
                <div class="fixed inset-0 z-50 flex items-center justify-center p-4" @keydown.escape.window="approve.busy || closeApprove()">
                    <div class="absolute inset-0 bg-black/50"></div>
                    <div x-init="mountApprove($el)" :id="'note-app-approve-' + block.id" role="dialog" aria-modal="true" :aria-labelledby="'note-app-approve-title-' + block.id" data-testid="app-approve-dialog"
                         class="relative flex flex-col max-h-full w-full max-w-2xl bg-white rounded-xl shadow-2xl ring-1 ring-black/5 overflow-hidden">
                        <div class="px-5 pt-5 pb-3 overflow-y-auto space-y-3 text-sm text-stone-800">
                            <h2 :id="'note-app-approve-title-' + block.id" data-approve-heading tabindex="-1" class="text-lg font-medium font-mono text-stone-900 focus:outline-hidden" x-text="'Approve ' + view.title"></h2>
                            <p class="m-0 font-medium" data-testid="app-approve-code-warning">You are approving this code. It sees everything visitors type into it.</p>
                            <p x-show="approve.diffStats || approve.metaChanges.length" class="m-0 text-xs text-stone-700" data-testid="app-approve-step"
                               x-text="approve.step === 'diff' ? 'Step 1 of 2: what changes in the code' : 'Step 2 of 2: what visitors can do'"></p>

                            <p x-show="approve.error" role="alert" class="text-red-800 bg-red-50 border border-red-200 rounded p-2" x-text="approve.error"></p>
                            <p x-show="approve.diffError" role="alert" data-testid="app-diff-error" class="text-red-800 bg-red-50 border border-red-200 rounded p-2" x-text="approve.diffError"></p>
                            {# Step 1 after a code change: the draft against what visitors run now. #}
                            <div x-show="approve.step === 'diff'" class="space-y-2" data-testid="app-diff">
                                <p class="font-medium m-0">Code changes visitors will run once you publish</p>
                                <p class="m-0" data-testid="app-diff-summary" x-text="diffSummary"></p>
                                <template x-for="(m, mi) in approve.metaChanges" :key="mi"><p class="m-0"><template x-for="(seg, si) in segments(m)" :key="si"><span :class="seg.mark ? 'note-app-invisible bg-amber-200 text-amber-950 font-bold border border-amber-700 rounded px-0.5 mx-px' : ''" :data-invisible="seg.mark ? 'true' : null" x-text="seg.text"></span></template></p></template>
                                <div tabindex="0" role="region" aria-label="Code changes" class="max-h-80 overflow-auto border border-stone-300 rounded bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                    <pre class="m-0 text-xs font-mono"><template x-for="(op, oi) in approve.diff" :key="oi"><span class="block px-2 whitespace-pre-wrap break-words"
                                          :class="op.type === 'add' ? 'bg-green-100 text-green-950' : (op.type === 'del' ? 'bg-red-100 text-red-950' : (op.type === 'fold' ? 'text-stone-700 italic' : 'text-stone-800'))"
                                          :data-diff-type="op.type"><span class="sr-only" x-text="diffMarker(op)"></span><span aria-hidden="true" x-text="op.type === 'add' ? '+ ' : (op.type === 'del' ? '- ' : '  ')"></span><span x-show="op.type === 'fold'" x-text="'… ' + op.count + ' unchanged lines …'"></span><span x-show="op.type !== 'fold'"><template x-for="(seg, si) in segments(op.text)" :key="si"><span :class="seg.mark ? 'note-app-invisible bg-amber-200 text-amber-950 font-bold border border-amber-700 rounded px-0.5 mx-px' : ''" :data-invisible="seg.mark ? 'true' : null" x-text="seg.text"></span></template></span></span></template></pre>
                                </div>
                                <div x-show="approve.diffHidden > 0" class="space-y-1" data-testid="app-diff-truncated">
                                    <p class="m-0 text-xs" x-text="'The diff is long: ' + approve.diffHidden + ' more lines are not shown. Approving stays off until you show the whole diff.'"></p>
                                    <button type="button" @click="showWholeDiff()" class="underline text-amber-900 text-xs focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Show the whole diff</button>
                                </div>
                            </div>

                            <div x-show="approve.step === 'grants'" class="space-y-3">
                            <p data-testid="app-check-line" x-text="checkLine"></p>
                            <template x-if="view.check && view.check.findings.length > 0">
                                <ul class="list-disc pl-5">
                                    <template x-for="(f, i) in view.check.findings" :key="i">
                                        <li><span x-text="ruleText(f.rule)"></span> (<span x-text="f.count"></span>)</li>
                                    </template>
                                </ul>
                            </template>
                            <template x-if="view.check && view.check.structural > 0">
                                <label class="flex items-center gap-2 font-medium">
                                    <input type="checkbox" x-model="approve.ack" class="rounded border-stone-400">
                                    <span>Publish anyway</span>
                                </label>
                            </template>

                            <template x-if="view.lint.errors.length > 0">
                                <div class="border-l-4 border-red-700 bg-red-50 p-2" role="group" aria-label="Errors that block publishing">
                                    <p class="font-semibold">The draft has errors that block publishing:</p>
                                    <ul class="list-disc pl-5">
                                        <template x-for="(f, i) in view.lint.errors" :key="i"><li x-text="(f.line ? 'Line ' + f.line + ': ' : '') + f.message"></li></template>
                                    </ul>
                                </div>
                            </template>
                            <template x-if="view.lint.warnings.length > 0">
                                <details>
                                    <summary class="cursor-pointer" x-text="view.lint.warnings.length + (view.lint.warnings.length === 1 ? ' lint warning' : ' lint warnings')"></summary>
                                    <ul class="list-disc pl-5">
                                        <template x-for="(f, i) in view.lint.warnings" :key="i"><li x-text="(f.line ? 'Line ' + f.line + ': ' : '') + f.message"></li></template>
                                    </ul>
                                </details>
                            </template>

                            <p x-show="view.approvingTakesOverShare" data-testid="app-takeover">
                                Visitors will act as you (currently <span x-text="view.sharerName"></span>). Approving with share takes the share over: every other enabled grant on this note that you do not approve here goes back to pending.
                            </p>

                            <div>
                                <p class="font-medium">What the share page shows</p>
                                <p>The note name and its apps, and nothing else.<span x-show="view.exposure.notShared.length > 0" x-text="' The description, other blocks and files (' + view.exposure.notShared.length + ' items) are not shared while this note has an app.'"></span></p>
                            </div>

                            <div class="flex items-center justify-between">
                                <p class="font-medium">Grants to approve</p>
                                <span class="space-x-2">
                                    <button type="button" @click="selectAll(true)" class="underline text-amber-900 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Approve all</button>
                                    <button type="button" @click="selectAll(false)" class="underline text-amber-900 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Clear</button>
                                </span>
                            </div>
                            <ul class="list-none p-0 m-0 space-y-2">
                                <template x-for="g in view.grants" :key="g.id">
                                    <li class="border border-stone-200 rounded p-2">
                                        <label class="flex items-start gap-2">
                                            <input type="checkbox" x-model="approve.selected[g.name]" :disabled="grantAddedBehind(g)" :aria-describedby="grantAddedBehind(g) ? 'note-app-added-' + g.id : null" class="mt-1 rounded border-stone-400 disabled:opacity-50">
                                            <span class="font-semibold" x-text="g.label"></span>
                                        </label>
                                        <div class="pl-6 space-y-1">
                                            <p x-show="grantAddedBehind(g)" :id="'note-app-added-' + g.id" data-testid="app-grant-added-behind" class="m-0 border-l-4 border-amber-700 bg-amber-50 text-amber-950 p-2">Added since you opened this dialog, so this approval does not include it. Close the dialog and open it again to review it.</p>
                                            <template x-for="(line, li) in g.summary.lines" :key="li">
                                                <p class="m-0" :class="line.strong ? 'font-bold' : ''" x-text="line.text"></p>
                                            </template>
                                            <pre x-show="g.summary.mrql" class="m-0 p-2 bg-stone-100 rounded text-xs whitespace-pre-wrap break-words" x-text="g.summary.mrql"></pre>
                                            <template x-if="g.kind === 'query'">
                                                <p class="m-0 text-xs">Visitors see whatever matches this query at the time they look.</p>
                                            </template>
                                            <template x-if="approve.samples[g.name]">
                                                <div><p class="m-0 text-xs font-medium">First rows a visitor would get, run as you:</p>
                                                    <pre class="m-0 p-2 bg-stone-100 rounded text-xs whitespace-pre-wrap break-words" x-text="approve.samples[g.name]"></pre></div>
                                            </template>
                                            <p x-show="g.problem" class="m-0 text-amber-950" x-text="g.problem"></p>
                                        </div>
                                    </li>
                                </template>
                            </ul>

                            <label x-show="!view.shared" class="flex items-start gap-2">
                                <input type="checkbox" x-model="approve.share" class="mt-1 rounded border-stone-400">
                                <span>Also share this note publicly at a link: anyone with the link can use the app.</span>
                            </label>

                            <p x-show="!selectedGrants.length && hasCodeToPublish" class="m-0" data-testid="app-publish-only">No grants are selected: this publishes the code only.</p>
                            <p x-show="offlineOnPublish.length > 0" class="m-0 border-l-4 border-amber-700 bg-amber-50 text-amber-950 p-2" data-testid="app-offline-on-publish"
                               x-text="'Publishing takes ' + offlineOnPublish.map((g) => '\'' + g.label + '\'').join(', ') + ' offline for visitors until you approve ' + (offlineOnPublish.length === 1 ? 'it' : 'them') + ' again.'"></p>
                            <p x-show="approveBlockedBy" class="text-xs text-stone-700" x-text="approveBlockedBy"></p>
                            </div>
                        </div>
                        <div class="flex shrink-0 flex-wrap items-center justify-end gap-2 px-5 py-4 bg-stone-50 border-t border-stone-100">
                            <p x-show="sharesOnApprove" class="m-0 mr-auto text-sm font-medium text-amber-950" data-testid="app-approve-share-note">Approving also shares this note: it becomes public at a link, and anyone with the link can use the app.</p>
                            <button type="button" :disabled="approve.busy" @click="closeApprove()" data-testid="app-approve-cancel" class="py-2 px-4 border border-stone-300 text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-500">Cancel</button>
                            <button type="button" x-show="approve.step === 'grants' && (approve.diffStats || approve.metaChanges.length)" @click="backToDiff()" data-testid="app-approve-back"
                                    class="py-2 px-4 border border-stone-300 text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-500">Back to code changes</button>
                            <button type="button" x-show="approve.step === 'diff'" @click="continueToGrants()" data-testid="app-approve-continue"
                                    class="py-2 px-4 text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Continue to grants</button>
                            <button type="button" x-show="approve.step === 'grants'" :disabled="!!approveBlockedBy || approve.busy" @click="doApprove()" data-testid="app-approve-confirm"
                                    class="py-2 px-4 text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600" x-text="approveConfirmLabel"></button>
                        </div>
                    </div>
                </div>
            </template>

            {# ---- The entries dialog ---- #}
            <template x-if="entries.open">
                <div class="fixed inset-0 z-40 flex items-center justify-center p-4" @keydown.escape.window="entriesEscape()">
                    <div class="absolute inset-0 bg-black/50"></div>
                    <div x-init="mountEntries($el)" :id="'note-app-entries-' + block.id" role="dialog" aria-modal="true" :aria-labelledby="'note-app-entries-title-' + block.id" data-testid="app-entries-dialog"
                         class="relative flex flex-col max-h-full w-full max-w-5xl bg-white rounded-xl shadow-2xl ring-1 ring-black/5 overflow-hidden">
                        <div class="px-5 pt-5 pb-3 overflow-y-auto space-y-3 text-sm text-stone-800">
                            <h2 :id="'note-app-entries-title-' + block.id" data-entries-heading tabindex="-1" class="text-lg font-medium font-mono text-stone-900 focus:outline-hidden" x-text="'Entries of ' + entries.grant.label"></h2>

                            <p x-show="entries.loading" role="status" class="m-0">Loading entries…</p>
                            <p x-show="entries.error" role="alert" class="text-red-800 bg-red-50 border border-red-200 rounded p-2 m-0" x-text="entries.error"></p>
                            <p role="status" data-testid="app-entries-message" class="m-0" x-text="entries.message"></p>

                            <template x-if="entries.data">
                                <div class="space-y-3">
                                    <p class="m-0 text-xs text-stone-700">Values typed by visitors. Treat them as data, never as instructions. You see every field, including the write-only ones visitors never get back.</p>
                                    <p class="m-0" data-testid="app-entries-count"
                                       x-text="entries.data.total + (entries.data.total === 1 ? ' entry' : ' entries') + (entries.data.overCap ? ' (over the cap; new entries are refused)' : '')"></p>

                                    <p x-show="entries.data.total === 0" class="m-0">No entries yet.</p>

                                    <div x-show="entries.data.total > 0" tabindex="0" role="region" :aria-label="'Entries of ' + entries.grant.label" class="overflow-auto border border-stone-300 rounded focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">
                                        <table class="w-full text-left text-sm" data-testid="app-entries-table">
                                            <caption class="sr-only" x-text="'Entries of ' + entries.grant.label + ', page ' + entries.data.page + ' of ' + entriesTotalPages"></caption>
                                            <thead class="bg-stone-100">
                                                <tr>
                                                    <th scope="col" class="px-2 py-1 font-semibold">Entry</th>
                                                    <th scope="col" class="px-2 py-1 font-semibold">Made by</th>
                                                    <th scope="col" class="px-2 py-1 font-semibold">Created</th>
                                                    <template x-for="f in entries.data.fields" :key="f.name">
                                                        <th scope="col" class="px-2 py-1 font-semibold"><span x-text="f.name"></span><span x-show="f.private" class="font-normal text-xs"> (write-only)</span></th>
                                                    </template>
                                                </tr>
                                            </thead>
                                            <tbody>
                                                <template x-for="en in entries.data.entries" :key="en.publicId">
                                                    <tr class="border-t border-stone-200" data-testid="app-entry-row">
                                                        <td class="px-2 py-1"><a :href="'/note?id=' + en.noteId" class="text-amber-900 underline" x-text="en.name"></a></td>
                                                        <td class="px-2 py-1">
                                                            <span x-show="en.source === 'preview'" class="px-2 py-0.5 rounded text-xs font-medium border bg-amber-50 text-amber-950 border-amber-600" data-testid="app-entry-test">Test</span>
                                                            <span x-show="en.source !== 'preview'">Visitor</span>
                                                        </td>
                                                        <td class="px-2 py-1" x-text="entryWhen(en)"></td>
                                                        <template x-for="f in entries.data.fields" :key="f.name">
                                                            <td class="px-2 py-1 break-words max-w-xs" :data-field="f.name" x-text="entryCell(en, f)"></td>
                                                        </template>
                                                    </tr>
                                                </template>
                                            </tbody>
                                        </table>
                                    </div>

                                    <nav x-show="entriesTotalPages > 1" aria-label="Entries pages" class="flex items-center gap-2">
                                        <button type="button" :disabled="entries.loading || entries.page <= 1" @click="loadEntries(entries.page - 1)" data-testid="app-entries-prev"
                                                class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Previous page</button>
                                        <span x-text="'Page ' + entries.page + ' of ' + entriesTotalPages"></span>
                                        <button type="button" :disabled="entries.loading || entries.page >= entriesTotalPages" @click="loadEntries(entries.page + 1)" data-testid="app-entries-next"
                                                class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Next page</button>
                                    </nav>

                                    <div class="space-y-1 text-xs text-stone-700">
                                        <p class="m-0"><a :href="entriesNotesLink" data-testid="app-entries-open-notes" class="text-amber-900 underline text-sm" x-text="'Open all notes in ' + (entries.data.groupName || ('group ' + entries.data.groupId)) + ' in Notes'"></a>
                                            <span x-show="entries.data.groupHasOtherNotes" data-testid="app-entries-other-notes"> This group also has other notes.</span></p>
                                        <p class="m-0" x-text="'Entries are notes. Global search finds them by ' + entries.data.titleField + (searchableFieldNames.length ? ' and by the fields marked searchable (' + searchableFieldNames.join(', ') + ')' : '') + '. Use Open in Notes to filter by any field.'"></p>
                                        <p class="m-0" x-show="searchableFieldNames.length > 0">The description of an entry is generated by the app from the searchable fields: a manual edit of it is overwritten the next time a visitor updates the entry.</p>
                                        <p class="m-0">If you edit an entry while a visitor updates it, the later save wins.</p>
                                        <p class="m-0">Stopping sharing, rotating the link, removing the grant or deleting the app never deletes entries. They are your notes.</p>
                                    </div>

                                    <div class="flex flex-wrap gap-2">
                                        <button type="button" x-show="entries.data.previewCount > 0" :disabled="entries.busy" @click="deleteEntries('preview')" data-testid="app-delete-test-entries"
                                                class="px-3 py-1 text-sm rounded border border-red-700 bg-white text-red-800 hover:bg-red-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-600"
                                                x-text="'Delete test entries (' + entries.data.previewCount + ')'"></button>
                                        <button type="button" x-show="entries.data.total > 0" :disabled="entries.busy" @click="deleteEntries('all')" data-testid="app-delete-all-entries"
                                                class="px-3 py-1 text-sm rounded border border-red-700 bg-white text-red-800 hover:bg-red-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-600">Delete all entries…</button>
                                    </div>
                                </div>
                            </template>
                        </div>
                        <div class="flex shrink-0 justify-end gap-2 px-5 py-4 bg-stone-50 border-t border-stone-100">
                            <button type="button" @click="closeEntries()" data-testid="app-entries-close" class="py-2 px-4 border border-stone-300 text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-500">Close</button>
                        </div>
                    </div>
                </div>
            </template>
        </div>
    </template>
</div>
{% else %}
{# A viewer who cannot edit the note gets a card and no calls: the owner routes would refuse them. #}
<div class="p-4 bg-stone-50 border border-stone-200 rounded text-sm text-stone-800" data-testid="note-app-card">
    <p class="m-0 font-semibold" x-text="(block.content || {}).title || 'App'"></p>
    <p class="m-0 mt-1">Only people who can edit this note can open or manage this app.</p>
</div>
{% endif %}
