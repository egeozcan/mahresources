{# Where a message is written, with what goes along with it. #}
<div class="border-t border-stone-200 bg-stone-50 px-3 py-2" data-testid="assistant-composer">
    <p x-show="problem" role="alert" class="assistant-problem" data-testid="assistant-problem"><span x-text="problem"></span> <a x-show="signedOut" :href="signIn" class="font-medium underline">Sign in</a></p>

    <template x-if="suggestion">
        <div class="mb-2 flex items-center gap-2 rounded border border-stone-300 bg-white px-2 py-1 text-sm" data-testid="assistant-suggestion">
            <span class="min-w-0 flex-1 truncate"><span class="text-stone-600" x-text="suggestion.type === 'tag' ? 'You are viewing the tag' : 'You are viewing'"></span> <span class="font-medium" x-text="suggestion.name"></span></span>
            <button type="button" class="assistant-button" @click="addViewed()" :aria-label="(suggestion.type === 'tag' ? 'Add everything tagged ' : 'Add ') + suggestion.name + ' to the chat'" x-text="suggestion.type === 'tag' ? 'Add all with it' : 'Add to chat'"></button>
        </div>
    </template>

    <ul x-show="items.length || files.length" class="mb-2 flex flex-wrap gap-1" aria-label="Goes with your message" data-testid="assistant-attached">
        <template x-for="item in items" :key="item.kind + item.id">
            <li class="assistant-chip">
                <span class="truncate" x-text="(item.kind === 'tag' ? 'Tagged ' : '') + item.name"></span>
                <button type="button" @click="removeItem(item)" :aria-label="'Do not add ' + item.name" class="assistant-chip-remove"><span aria-hidden="true">×</span></button>
            </li>
        </template>
        <template x-for="file in files" :key="file.key">
            <li class="assistant-chip" :class="file.state === 'failed' ? 'assistant-chip--failed' : ''">
                <span class="truncate" x-text="file.name"></span>
                <span class="shrink-0 text-stone-600" x-show="file.state !== 'failed'" x-text="file.state === 'sending' ? 'Attaching…' : fileSize(file.size)"></span>
                <span role="alert" x-show="file.state === 'failed'" x-text="file.problem"></span>
                <button type="button" @click="removeFile(file)" :aria-label="'Remove ' + file.name" class="assistant-chip-remove"><span aria-hidden="true">×</span></button>
            </li>
        </template>
    </ul>

    <label for="assistant-text" class="sr-only">Message to the assistant</label>
    <textarea id="assistant-text" x-model="text" rows="3" autocomplete="off" placeholder="Write a message" aria-describedby="assistant-goes-to"
              @keydown.enter="keySend($event)" @paste="pasted($event)"
              class="block max-h-60 w-full resize-y rounded border-stone-400 text-sm focus:border-amber-700 focus:ring-amber-700"></textarea>

    <div class="mt-2 flex flex-wrap items-center gap-2">
        <button type="button" class="assistant-button" @click="adding = !adding" data-assistant-add :aria-expanded="adding.toString()" aria-controls="assistant-adding">Add…</button>
        <span x-show="blocked" x-text="blocked" class="text-xs text-stone-700"></span>
        <span class="ml-auto"></span>
        <button type="button" x-show="running" class="assistant-button" @click="stop()" data-assistant-stop>Stop</button>
        <button type="button" x-show="!running" class="assistant-button assistant-button--primary" @click="send()" :disabled="!canSend">Send</button>
    </div>
    <div id="assistant-adding" x-show="adding" role="group" aria-label="Add to the chat" class="mt-2 flex flex-wrap gap-1">
        <button type="button" class="assistant-button" @click="choose('group')">Group</button>
        <button type="button" class="assistant-button" @click="choose('note')">Note</button>
        <button type="button" class="assistant-button" @click="choose('resource')">Resource</button>
        <button type="button" class="assistant-button" @click="choose('tag')">All with a tag</button>
        <button type="button" class="assistant-button" @click="$refs.file.click()">File or picture</button>
        <input type="file" multiple x-ref="file" class="hidden" tabindex="-1" aria-hidden="true" @change="addFiles($event.target.files); $event.target.value = ''" data-chat-file data-testid="assistant-file">
    </div>

    <div id="assistant-goes-to" class="mt-1 text-xs text-stone-600" data-testid="assistant-goes-to">
        <template x-if="destinations.length > 1">
            <label>Goes to
                <select x-model.number="destination" @change="chooseTarget()" class="rounded border-stone-400 py-0.5 pl-1 pr-7 text-xs focus:border-amber-700 focus:ring-amber-700">
                    <template x-for="(d, i) in destinations" :key="i"><option :value="i" :selected="i === destination" x-text="d.label + ', ' + d.model"></option></template>
                </select>
            </label>
        </template>
        <template x-if="destinations.length === 1"><span x-text="'Goes to ' + target.label + ', ' + target.model"></span></template>
        <template x-if="target"><span x-text="' (' + target.host + ')' + (target.unencrypted ? '. The connection is not encrypted.' : '')"></span></template>
        <span x-show="!loading && !destinations.length && !problem">The assistant is switched off.</span>
    </div>
</div>
