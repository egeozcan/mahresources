{# A note app block on the note page. with block (Alpine) canShare shareBaseUrl shareUrlConfigured. #}
{# Alpine expressions here avoid double braces: pongo2 would read them. Logic lives in src/components/blocks/blockApp.js. #}
{% if canShare %}
<div x-data="blockApp(() => block, {
        canEdit: true,
        shareBaseUrl: '{{ shareBaseUrl|default:''|escapejs }}',
        shareUrlConfigured: {% if shareUrlConfigured %}true{% else %}false{% endif %},
        assetVersion: '{{ assetVersion|escapejs }}',
        isFirstApp: () => (blocks.find(b => b.type === 'app') || {}).id === block.id
    })" class="note-app-block space-y-4" data-testid="note-app-block" role="group" :aria-labelledby="'note-app-title-' + block.id">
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
            <template x-if="hasPublished">
                <section data-note-app data-app-state="live" x-init="attachPreview($el, 'published')" aria-label="Live preview" class="space-y-1">
                    <p class="text-xs text-stone-700">Live preview: writes are real.<span x-show="view.approvingTakesOverShare"> Previewing with your rights; visitors use <span x-text="view.sharerName"></span>'s.</span></p>
                    <p class="text-sm text-stone-700" role="status" data-app-status></p>
                    <button type="button" data-app-reload hidden class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Reload app</button>
                    <iframe :title="'Live preview of ' + view.title" sandbox="allow-scripts allow-forms" class="block w-full h-80 border border-stone-300 bg-white"
                            :src="frameBase + '&mode=published'" :data-block-id="block.id" data-preview-mode="published" height="320"></iframe>
                    <div role="region" :aria-label="'Messages from ' + view.title">
                        <p class="sr-only" role="status" data-app-live></p>
                        <div data-app-toast hidden class="fixed bottom-4 left-4 right-4 z-50 mx-auto max-w-xl flex flex-wrap items-center justify-between gap-3 bg-white text-stone-900 border-2 border-amber-700 rounded-lg shadow-lg px-4 py-3">
                            <span aria-hidden="true" data-app-toast-text></span>
                            <button type="button" data-app-toast-dismiss class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Dismiss</button>
                        </div>
                    </div>
                </section>
            </template>

            {# Draft preview: sample data only, inert until the owner chooses to interact. #}
            <template x-if="draftLoaded">
                <section x-show="draftOpen" data-note-app data-app-state="live" x-init="attachPreview($el, 'draft')" aria-label="Draft preview" class="space-y-1 border border-dashed border-stone-400 rounded p-2" data-testid="app-draft-preview">
                    <p class="text-sm font-semibold text-stone-900" x-show="!hasPublished">Not published yet: showing your draft with sample data</p>
                    <p class="text-xs text-stone-700" data-testid="app-draft-label">Draft with sample data. Not the live app; don't type real information here.</p>
                    <div class="flex flex-wrap gap-2">
                        <button type="button" x-show="!draftInteractive" @click="draftInteractive = true" class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-600">Interact with draft</button>
                        <button type="button" x-show="!hasPublished" @click="openApprove({ names: null, opener: $el })" class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Review and publish</button>
                    </div>
                    <p class="text-sm text-stone-700" role="status" data-app-status></p>
                    <button type="button" data-app-reload hidden class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Reload app</button>
                    <iframe :title="'Draft preview of ' + view.title" sandbox="allow-scripts allow-forms" class="block w-full h-80 border border-stone-300 bg-white" :inert="!draftInteractive"
                            :src="frameBase + '&mode=draft'" :data-block-id="block.id" data-preview-mode="draft" height="320"></iframe>
                    <div role="region" :aria-label="'Messages from the draft of ' + view.title">
                        <p class="sr-only" role="status" data-app-live></p>
                        <div data-app-toast hidden class="fixed bottom-4 left-4 right-4 z-50 mx-auto max-w-xl flex flex-wrap items-center justify-between gap-3 bg-white text-stone-900 border-2 border-amber-700 rounded-lg shadow-lg px-4 py-3">
                            <span aria-hidden="true" data-app-toast-text></span>
                            <button type="button" data-app-toast-dismiss class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Dismiss</button>
                        </div>
                    </div>
                </section>
            </template>
            <button type="button" x-show="hasPublished" @click="draftOpen ? draftOpen = false : showDraft()" :aria-expanded="draftOpen.toString()"
                    class="px-3 py-1 text-sm rounded border border-stone-300 bg-white text-stone-800 hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-600"
                    x-text="draftOpen ? 'Hide draft preview' : 'Show draft preview'"></button>

            {# ---- The Exposure panel ---- #}
            <section :aria-labelledby="'note-app-exposure-' + block.id" class="border border-stone-200 rounded-lg bg-stone-50" data-testid="app-exposure">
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
                        <template x-if="view.shared && !view.paused">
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
                                                    <input type="checkbox" :checked="permits(g, perm)" :disabled="busy" @change="togglePermission(g, perm, $event.target)" class="rounded border-stone-400">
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
                                                                <input type="checkbox" :checked="f.private" :disabled="f.private || busy" @change="makeFieldPrivate(g, f.name)" class="rounded border-stone-400">
                                                                <span x-text="'Write-only: ' + f.name + ' (never shown to visitors)'"></span>
                                                            </label>
                                                        </template>
                                                        <button type="button" :disabled="busy" @click="removeField(g, typeof f === 'string' ? f : f.name)"
                                                                :aria-label="'Remove field ' + (typeof f === 'string' ? f : f.name) + ' from ' + g.label"
                                                                class="px-2 py-0.5 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Remove field</button>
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
                                            <button type="button" :disabled="busy" @click="lowerLimit(g)" :aria-label="'Lower the limit of ' + g.label"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Lower</button>
                                        </div>

                                        <div class="flex flex-wrap gap-2">
                                            <button type="button" x-show="isCollection(g) && g.config.listScope === 'all' && permits(g, 'list')" :disabled="busy" @click="narrowScope(g, 'listScope')"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Show visitors only their own entries</button>
                                            <button type="button" x-show="isCollection(g) && g.config.editScope === 'all' && (permits(g, 'update') || permits(g, 'delete'))" :disabled="busy" @click="narrowScope(g, 'editScope')"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Let visitors change only their own entries</button>
                                            <button type="button" x-show="g.kind === 'query' && g.config.total" :disabled="busy" @click="hideTotal(g)"
                                                    class="px-2 py-1 text-xs rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Stop showing the total</button>
                                        </div>
                                    </div>
                                </details>

                                <div class="flex flex-wrap gap-2">
                                    <button type="button" x-show="g.state === 'pending'" @click="openApprove({ names: [g.name], opener: $el })" :aria-label="'Approve ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Approve</button>
                                    <button type="button" x-show="g.state === 'disabled'" @click="openApprove({ names: [g.name], opener: $el })" :aria-label="'Enable ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Enable</button>
                                    <button type="button" x-show="g.state === 'enabled'" :disabled="busy" @click="disableGrant(g)" :aria-label="'Disable ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Disable</button>
                                    <button type="button" :disabled="busy" @click="removeGrant(g)" :aria-label="'Remove ' + g.label"
                                            class="px-3 py-1 text-sm rounded border border-red-700 bg-white text-red-800 hover:bg-red-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-600">Remove</button>
                                </div>
                            </li>
                        </template>
                    </ul>

                    <div class="flex flex-wrap gap-2" role="group" aria-label="Sharing and pausing">
                        <button type="button" x-show="!view.shared" :disabled="busy" @click="share()"
                                class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Share</button>
                        <button type="button" x-show="view.shared" :disabled="busy" @click="rotate()"
                                class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Rotate link</button>
                        <button type="button" x-show="view.shared" :disabled="busy" @click="stopSharing()"
                                class="px-3 py-1 text-sm rounded border border-red-700 bg-white text-red-800 hover:bg-red-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-600">Stop sharing</button>
                        <button type="button" x-show="!view.paused" :disabled="busy" @click="pause()"
                                class="px-3 py-1 text-sm rounded border border-stone-400 bg-white text-stone-800 hover:bg-stone-50 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-stone-600">Pause all</button>
                        <button type="button" x-show="view.paused" :disabled="busy" @click="resume()"
                                class="px-3 py-1 text-sm rounded border border-amber-700 bg-amber-700 text-white hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Resume</button>
                    </div>

                    <p role="status" aria-live="polite" data-testid="app-message" class="min-h-[1.25rem]" :class="messageIsError ? 'text-red-800' : 'text-stone-800'" x-text="message"></p>
                    <p x-show="authOff" class="text-xs text-stone-700">With authentication off, anyone who can reach this server's API can approve grants.</p>
                </div>
            </section>

            {# ---- The Approve dialog ---- #}
            <template x-if="approve.open">
                <div class="fixed inset-0 z-50 flex items-center justify-center p-4" @keydown.escape.window="closeApprove()">
                    <div class="absolute inset-0 bg-black/50"></div>
                    <div x-init="mountApprove($el)" role="dialog" aria-modal="true" :aria-labelledby="'note-app-approve-title-' + block.id" data-testid="app-approve-dialog"
                         class="relative flex flex-col max-h-full w-full max-w-2xl bg-white rounded-xl shadow-2xl ring-1 ring-black/5 overflow-hidden">
                        <div class="px-5 pt-5 pb-3 overflow-y-auto space-y-3 text-sm text-stone-800">
                            <h2 :id="'note-app-approve-title-' + block.id" data-approve-heading tabindex="-1" class="text-lg font-medium font-mono text-stone-900 focus:outline-hidden" x-text="'Approve ' + view.title"></h2>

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
                                Visitors will act as you (currently <span x-text="view.sharerName"></span>). Grants <span x-text="view.sharerName"></span> approved will need approval again unless you approve them here.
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
                                            <input type="checkbox" x-model="approve.selected[g.name]" class="mt-1 rounded border-stone-400">
                                            <span class="font-semibold" x-text="g.label"></span>
                                        </label>
                                        <div class="pl-6 space-y-1">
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

                            <p x-show="approve.error" role="alert" class="text-red-800 bg-red-50 border border-red-200 rounded p-2" x-text="approve.error"></p>
                            <p x-show="approveBlockedBy" class="text-xs text-stone-700" x-text="approveBlockedBy"></p>
                        </div>
                        <div class="flex shrink-0 justify-end gap-2 px-5 py-4 bg-stone-50 border-t border-stone-100">
                            <button type="button" @click="closeApprove()" class="py-2 px-4 border border-stone-300 text-sm font-medium font-mono rounded-md text-stone-700 bg-white hover:bg-stone-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-stone-500">Cancel</button>
                            <button type="button" :disabled="!!approveBlockedBy || approve.busy" @click="doApprove()" data-testid="app-approve-confirm"
                                    class="py-2 px-4 text-sm font-medium font-mono rounded-md text-white bg-amber-700 hover:bg-amber-800 disabled:opacity-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-amber-600">Approve</button>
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
