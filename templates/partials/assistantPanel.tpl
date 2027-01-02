{# The chat with the assistant (src/components/assistant/assistantPanel.js): its button in the header, and the window beside or over the page. Everything a model or a site wrote is bound with x-text, or is HTML the server cleaned (setHTML). #}
<div x-data="assistantPanel()" class="relative" data-testid="assistant-root"
     data-user="{% if currentUser %}{{ currentUser.UserID }}{% else %}0{% endif %}"{% if mainEntity and mainEntityType %} data-viewed-kind="{{ mainEntityType }}" data-viewed-id="{{ mainEntity.ID }}"{% endif %}>
    <button type="button" class="inline-flex items-center gap-2 rounded border border-stone-300 bg-white px-2 py-1.5 text-sm font-medium text-stone-800 hover:bg-stone-50 focus:outline-hidden focus:ring-2 focus:ring-amber-700"
            @click="toggle($event)" :aria-expanded="isOpen.toString()" :aria-controls="isOpen ? 'assistant-panel' : null" title="Chat with the assistant" data-testid="assistant-trigger">
        <svg aria-hidden="true" class="h-5 w-5 text-stone-700" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.7" d="M4 5h16v11H10l-5 4v-4H4z" /></svg>
        <span class="sr-only sm:not-sr-only">Chat</span>
    </button>

    <template x-if="isOpen">
        {# Not in .overlays: beside the page, what opens from the header (search, menu) lies over it (index.css .assistant-panel). #}
        <template x-teleport="body">
            {# Over the page it is a dialog that holds focus, as Jobs is; beside the page it is a region of it. #}
            <div class="contents">
            <div x-show="!wide" class="fixed inset-0 z-40 bg-black/20" aria-hidden="true" @click="close()"></div>
            <section id="assistant-panel" class="assistant-panel" data-testid="assistant-panel" aria-labelledby="assistant-heading"
                     :role="wide ? 'region' : 'dialog'" :aria-modal="wide ? null : 'true'" x-trap.noreturn="isOpen && !wide && !review"
                     @keydown.escape="if (!wide) close()" @scroll.self="scrolled($el)"
                     @dragenter="dragged($event)" @dragover="dragged($event)" @drop="dragged($event)" @dragleave="if (!$el.contains($event.relatedTarget)) dropping = false">
                <div class="sr-only" role="status" aria-live="polite" x-text="said" data-testid="assistant-status"></div>

                <div class="assistant-bar">
                    <h2 id="assistant-heading" class="font-mono text-lg font-semibold text-stone-900">Chat</h2>
                    <div class="ml-auto flex items-center gap-1">
                        <button type="button" class="assistant-button" @click="newChat()" x-show="page === 'chats' || chat">New chat</button>
                        {# x-if: it takes focus as it comes back, and x-show would show it only a frame later. #}
                        <template x-if="page === 'chat'"><button type="button" class="assistant-button" @click="openChats()" data-assistant-chats>Chats</button></template>
                        <button type="button" class="assistant-button" @click="back()" x-show="page === 'chats'">Back</button>
                        <button type="button" @click="close()" class="rounded p-1.5 text-stone-600 hover:text-stone-900 focus:outline-hidden focus:ring-2 focus:ring-amber-700" aria-label="Close chat">
                            <svg aria-hidden="true" class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18 18 6M6 6l12 12" /></svg>
                        </button>
                    </div>
                </div>

                <template x-if="page === 'chats'">
                    <div class="assistant-scroll p-3" data-testid="assistant-chats">
                        <h3 id="assistant-chats-title" class="mb-2 text-sm font-semibold text-stone-800">Your chats</h3>
                        <p x-show="!chats.length" class="text-sm text-stone-600">There are none yet.</p>
                        <p x-show="problem" x-text="problem" role="alert" class="assistant-problem"></p>
                        <ul class="divide-y divide-stone-200">
                            <template x-for="row in chats" :key="row.id">
                                <li class="flex items-center gap-2 py-1">
                                    <button type="button" @click="pick(row.id)" :aria-current="chat && chat.id === row.id ? 'true' : null"
                                            class="min-w-0 flex-1 rounded px-2 py-1.5 text-left hover:bg-stone-100 aria-[current=true]:bg-amber-50 focus:outline-hidden focus:ring-2 focus:ring-amber-700">
                                        <span class="block truncate text-sm font-medium text-stone-900" x-text="row.title"></span>
                                        <span class="block text-xs text-stone-600"><span x-text="formatLocalTime(row.lastUsedAt)"></span><span x-show="row.running">, answering</span></span>
                                    </button>
                                    <button type="button" @click="deleteChat(row, $event)" class="assistant-button" :aria-label="'Delete ' + row.title">Delete</button>
                                </li>
                            </template>
                        </ul>
                    </div>
                </template>

                <template x-if="page === 'chat'">
                    <div class="flex min-h-0 flex-1 flex-col">
                        {% include "/partials/assistantAccess.tpl" %}

                        <div id="assistant-log" class="assistant-scroll" tabindex="0" role="region" aria-label="Conversation" :aria-busy="(running || sending).toString()" data-testid="assistant-log"
                             @scroll="scrolled($el)" @pointerdown="stick = false" @keydown="stick = false">
                            <div class="space-y-4 p-3" x-init="watchLog($el)">
                            <p x-show="loading && !chat" class="text-sm text-stone-600">Loading…</p>
                            <div x-show="!loading && !chat" class="space-y-2 text-sm text-stone-700" data-testid="assistant-empty">
                                <p>Ask anything. The assistant sees nothing of your library until you add it to the chat: a group with all that is in it, a note, a resource, or everything with a tag.</p>
                                <p>It asks you before it saves or changes anything, and before it opens a link.</p>
                            </div>
                            <template x-for="entry in (chat ? chat.entries : [])" :key="entry.key">
                                <article :aria-labelledby="'assistant-entry-' + entry.key" :data-role="entry.role" data-testid="assistant-entry">
                                    <template x-if="entry.role === 'user'">
                                        <div class="ml-8 rounded-lg bg-amber-50 px-3 py-2 ring-1 ring-amber-200">
                                            <h4 :id="'assistant-entry-' + entry.key" class="sr-only" x-text="'You, ' + formatLocalTime(entry.at)"></h4>
                                            <p x-show="entry.text" x-text="entry.text" class="whitespace-pre-wrap break-words text-sm text-stone-900"></p>
                                            <ul x-show="entry.access || entry.files" class="mt-1 space-y-1 text-xs text-stone-700">
                                                <template x-for="item in (entry.access || [])" :key="item.type + item.id">
                                                    <li><span x-text="item.type === 'tag' ? 'Added everything tagged ' : 'Added '"></span><a :href="pageOf(item)" class="underline" x-text="item.name"></a></li>
                                                </template>
                                                <template x-for="file in (entry.files || [])" :key="file.id">
                                                    <li>
                                                        <a :href="'/v1/assistant/files/' + file.id" target="_blank" rel="noopener" class="underline">
                                                            <template x-if="file.kind === 'image'"><img :src="'/v1/assistant/files/' + file.id" alt="" loading="lazy" class="mb-1 max-h-40 max-w-full rounded"></template><span x-text="file.name"></span></a>
                                                    </li>
                                                </template>
                                            </ul>
                                        </div>
                                    </template>
                                    <template x-if="entry.role === 'assistant'">
                                        <div class="space-y-2">
                                            <h4 :id="'assistant-entry-' + entry.key" class="text-xs font-semibold text-stone-600">Assistant <span class="font-normal" x-text="formatLocalTime(entry.at)"></span></h4>
                                            {% include "/partials/assistantParts.tpl" %}
                                        </div>
                                    </template>
                                </article>
                            </template>

                            <div x-show="running" class="space-y-2" data-testid="assistant-live">
                                <ul x-show="live.steps.length" class="list-none text-xs text-stone-600">
                                    <template x-for="(step, i) in live.steps" :key="i"><li x-text="step" class="break-words"></li></template>
                                </ul>
                                <div class="assistant-text" x-effect="setHTML($el, live.html)"></div>
                                <p class="flex items-center gap-2 text-xs text-stone-600"><span aria-hidden="true" class="h-2 w-2 rounded-full bg-amber-600 motion-safe:animate-pulse"></span><span x-text="connection || 'Working…'"></span></p>
                            </div>

                            <div x-show="!running && chat && ['failed', 'interrupted', 'stopped'].includes(chat.state)" class="rounded border border-amber-300 bg-amber-50 p-2 text-sm text-amber-900" data-testid="assistant-ended">
                                <p x-text="chat && (chat.problem || (chat.state === 'stopped' ? 'You stopped this answer.' : 'The server was restarted during this answer.'))"></p>
                                <button type="button" class="assistant-button mt-1" @click="carryOn()" x-text="chat && chat.state === 'stopped' ? 'Go on' : 'Try again'"></button>
                            </div>
                            </div>
                        </div>

                        {% include "/partials/assistantComposer.tpl" %}
                    </div>
                </template>
                <div x-show="dropping" x-cloak class="pointer-events-none absolute inset-0 flex items-center justify-center border-2 border-dashed border-amber-700 bg-amber-50/90 text-sm font-medium text-amber-900" aria-hidden="true">Drop files to attach them</div>
                {% include "/partials/assistantAccessDialog.tpl" %}
            </section>
            </div>
        </template>
    </template>
</div>
