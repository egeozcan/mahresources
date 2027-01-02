{# One card (src/components/assistant/assistantCard.js); part, chat and goOn in scope. #}
<div x-data="assistantCard" role="group" class="assistant-card" :class="isOpenCard ? 'assistant-card--open' : ''" :aria-labelledby="'assistant-card-' + card.id" :data-kind="card.kind" :data-status="card.status" data-testid="assistant-card">
    <h5 :id="'assistant-card-' + card.id" data-card-title class="text-sm font-semibold text-stone-900"><span x-text="title"></span> <span x-show="state" class="font-normal text-stone-600" x-text="'(' + state + ')'"></span></h5>

    <template x-if="card.kind === 'questions'">
        <div class="space-y-3">
            <template x-for="(question, q) in card.questions" :key="q">
                <div>
                    <template x-if="isOpenCard">
                        <fieldset class="space-y-1">
                            <legend class="text-sm font-medium text-stone-900" x-text="question.question"></legend>
                            <template x-for="(option, o) in (question.options || [])" :key="o">
                                <label class="flex items-start gap-2 text-sm text-stone-800">
                                    <input :type="question.multiple ? 'checkbox' : 'radio'" :name="'assistant-answer-' + card.id + '-' + q" :checked="answers[q].options.includes(o)" @change="setOption(q, o, $event.target.checked)"
                                           class="mt-0.5 border-stone-400 text-amber-700 focus:ring-amber-700" :class="question.multiple ? 'rounded' : ''">
                                    <span x-text="option"></span>
                                </label>
                            </template>
                            <template x-if="question.free_text || !(question.options || []).length">
                                <label class="block text-xs text-stone-700"><span x-text="(question.options || []).length ? 'In your own words' : 'Your answer'"></span>
                                    <textarea x-model="answers[q].text" rows="2" class="mt-0.5 block w-full rounded border-stone-400 text-sm focus:border-amber-700 focus:ring-amber-700"></textarea></label>
                            </template>
                        </fieldset>
                    </template>
                    <template x-if="!isOpenCard">
                        <p class="text-sm"><span class="block font-medium text-stone-900" x-text="question.question"></span><span class="text-stone-700" x-show="card.status === 'answered'" x-text="reply(q)"></span></p>
                    </template>
                </div>
            </template>
        </div>
    </template>

    <template x-if="card.kind === 'url'">
        <div class="space-y-1 text-sm">
            <p class="break-all rounded bg-stone-100 p-2 font-mono text-xs text-stone-900" x-text="card.url" data-testid="assistant-card-url"></p>
            <p x-show="card.reason" class="text-stone-700" x-text="card.reason"></p>
            <p x-show="isOpenCard" class="text-xs text-stone-600">The address itself can carry text of this chat to that site. Allow it if you know why it looks as it does.</p>
            <p x-show="!isOpenCard && card.domainWide" class="text-xs text-stone-600" x-text="'For all of ' + card.domain + ' in this chat.'"></p>
            <ul x-show="card.loaded" class="text-xs"><template x-for="file in (card.loaded || [])" :key="file.id"><li><a :href="'/v1/assistant/files/' + file.id" target="_blank" rel="noopener" class="underline" x-text="'What was loaded: ' + file.name"></a></li></template></ul>
        </div>
    </template>

    <template x-if="card.subject">
        <div class="space-y-2 text-sm">
            <p class="font-medium text-stone-900">
                <template x-if="card.subject.id && !card.subject.gone"><a :href="pageOf(card.subject)" class="text-amber-800 underline" x-text="card.subject.name"></a></template>
                <template x-if="!card.subject.id || card.subject.gone"><span x-text="card.subject.name"></span></template>
            </p>
            <dl class="space-y-2">
                <template x-for="(field, f) in (card.fields || [])" :key="f">
                    <div>
                        <dt class="text-xs font-semibold text-stone-600" x-text="field.label"></dt>
                        <dd>
                            <template x-if="field.html"><div class="assistant-text assistant-clip" tabindex="0" role="group" :aria-label="field.label" x-effect="setHTML($el, field.html)"></div></template>
                            <template x-if="field.source">
                                <details class="mt-1 text-xs text-stone-600">
                                    <summary class="cursor-pointer focus:outline-hidden focus:ring-2 focus:ring-amber-700">As it is stored</summary>
                                    <p class="assistant-clip whitespace-pre-wrap font-mono text-stone-900" tabindex="0" role="group" :aria-label="field.label + ', as it is stored'" x-text="field.source"></p>
                                </details>
                            </template>
                            <template x-if="field.diff">
                                <div class="assistant-diff assistant-clip" tabindex="0" role="group" :aria-label="'Changes of ' + field.label">
                                    <template x-for="(hunk, h) in field.diff" :key="h"><div :data-op="hunk.op"><span class="sr-only" x-text="{ insert: 'Added: ', delete: 'Removed: ' }[hunk.op] || ''"></span><span x-text="hunk.lines.join('\n')"></span></div></template>
                                </div>
                            </template>
                            <template x-if="field.columns">{% include "/partials/assistantTable.tpl" with of="field" %}</template>
                            <template x-if="!field.html && !field.diff && !field.columns">
                                <div>
                                    <template x-if="field.before"><p class="text-stone-600"><span class="sr-only">Before: </span><del class="whitespace-pre-wrap break-words" x-text="field.before"></del></p></template>
                                    <p class="whitespace-pre-wrap break-words text-stone-900" :class="field.code ? 'assistant-clip font-mono text-xs' : ''" :tabindex="field.code ? 0 : null"><span class="sr-only" x-show="field.before !== undefined">Now: </span><span x-text="field.text || 'nothing'"></span></p>
                                </div>
                            </template>
                        </dd>
                    </div>
                </template>
                <div x-show="card.tags">
                    <dt class="text-xs font-semibold text-stone-600">Tags</dt>
                    <dd class="flex flex-wrap gap-1"><template x-for="tag in (card.tags || [])" :key="tag.name"><span class="rounded bg-stone-100 px-1.5 py-0.5 text-xs" :class="tag.removed ? 'line-through' : ''" x-text="tag.name + (tag.new ? ' (a new tag)' : '') + (tag.removed ? ' (taken off)' : '')"></span></template></dd>
                </div>
                <div x-show="card.links">
                    <dt class="text-xs font-semibold text-stone-600">Links to</dt>
                    <dd><template x-for="link in (card.links || [])" :key="link.type + link.id"><p><a :href="pageOf(link)" class="text-amber-800 underline" x-text="link.name"></a><span x-show="link.removed"> (taken off)</span></p></template></dd>
                </div>
                <div x-show="card.files">
                    <dt class="text-xs font-semibold text-stone-600">Files</dt>
                    <dd><template x-for="file in (card.files || [])" :key="file.id"><p><a :href="'/v1/assistant/files/' + file.id" target="_blank" rel="noopener" class="underline" x-text="file.name"></a></p></template></dd>
                </div>
                <div x-show="isOpenCard && card.kind === 'create'">
                    <dt class="text-xs font-semibold text-stone-600">Save in</dt>
                    <dd class="flex flex-wrap items-center gap-2"><span x-text="group ? group.name : (card.ownerNeeded ? 'Choose a group of yours first' : 'No group')"></span>
                        <button type="button" class="assistant-button" @click="chooseOwner($event)">Choose group</button>
                        <button type="button" class="assistant-button" x-show="group && !card.ownerNeeded" @click="dropOwner()">No group</button></dd>
                </div>
            </dl>
            <p x-show="isOpenCard && card.kind === 'create'" class="text-xs text-stone-600">The assistant can read what you let it create, in this chat.</p>
        </div>
    </template>

    <ul x-show="card.warnings" class="space-y-1 text-sm text-amber-900" data-testid="assistant-card-warnings">
        <template x-for="(warning, w) in (card.warnings || [])" :key="w"><li class="rounded border border-amber-300 bg-amber-50 px-2 py-1" x-text="warning"></li></template>
    </ul>
    <p x-show="card.problem" x-text="card.problem" class="assistant-problem"></p>
    <p x-show="refused" x-text="refused" role="alert" class="assistant-problem"></p>
    <p x-show="card.notice" x-text="card.notice" class="text-sm text-amber-900"></p>
    <template x-if="card.item"><p class="text-sm"><span x-text="card.notice ? 'See ' : 'Saved: '"></span><a :href="pageOf(card.item)" class="text-amber-800 underline" x-text="card.item.name" data-testid="assistant-card-item"></a></p></template>

    <div x-show="isOpenCard" class="flex flex-wrap gap-2">
        <template x-if="card.kind === 'questions'">
            <div class="contents">
                <button type="button" class="assistant-button assistant-button--primary" @click="answer()" :aria-disabled="(!ready || !answered).toString()">Answer</button>
                <button type="button" class="assistant-button" @click="decide('skip')" :aria-disabled="(!ready).toString()">Skip</button>
            </div>
        </template>
        <template x-if="card.kind === 'url'">
            <div class="contents">
                <button type="button" class="assistant-button assistant-button--primary" @click="allow()" :aria-disabled="(!allowable).toString()">Allow once</button>
                <button type="button" class="assistant-button" @click="allow(true)" :aria-disabled="(!allowable).toString()" x-text="'Allow all of ' + card.domain + ' in this chat'"></button>
                <button type="button" class="assistant-button" @click="decide('deny')" :aria-disabled="(!ready).toString()">Deny</button>
                <button type="button" class="assistant-button" @click="decide('deny', { domain: true })" :aria-disabled="(!ready).toString()" x-text="'Deny all of ' + card.domain + ' in this chat'"></button>
            </div>
        </template>
        <template x-if="card.subject">
            <div class="contents">
                <button type="button" class="assistant-button assistant-button--primary" @click="allow()" :aria-disabled="(!allowable).toString()">Allow</button>
                <button type="button" class="assistant-button" @click="decide('deny')" :aria-disabled="(!ready).toString()">Deny</button>
            </div>
        </template>
    </div>
</div>
