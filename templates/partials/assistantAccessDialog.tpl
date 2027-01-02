{# The access window: what the assistant can read in addition once the message is sent. #}
<dialog id="assistant-access" class="assistant-dialog" aria-modal="true" aria-labelledby="assistant-access-heading" @cancel.prevent="closeReview(null)" @keydown.escape.stop.prevent="closeReview(null)" data-testid="assistant-access">
    <template x-if="review">
        <div class="flex max-h-[85dvh] flex-col">
            <div class="border-b border-stone-200 px-4 py-3">
                <h2 id="assistant-access-heading" class="text-lg font-semibold text-stone-900">Let the assistant read this?</h2>
                <p class="mt-1 text-sm text-stone-700">It goes to <span class="font-medium" x-text="target.label + ', ' + target.model"></span> at <span class="font-mono text-xs" x-text="target.host"></span>.
                    <span x-show="target.unencrypted" class="font-medium text-red-800">The connection is not encrypted: what is sent can be read on the way.</span></p>
            </div>
            <div class="min-h-0 flex-1 overflow-y-auto px-4 py-3" tabindex="0" role="region" aria-label="What is added">
                <ul class="space-y-3">
                    <template x-for="row in review.items" :key="row.kind + row.id">
                        <li data-testid="assistant-access-row">
                            <p class="font-medium text-stone-900" x-text="row.kind === 'tag' ? 'Everything tagged ' + row.name : row.name"></p>
                            <p class="text-sm text-stone-700" x-text="accessWords(row)"></p>
                            <label class="mt-1 flex items-start gap-2 text-sm text-stone-800">
                                <input type="checkbox" class="mt-0.5 rounded border-stone-400 text-amber-700 focus:ring-amber-700" :checked="row.related" :disabled="row.linkedTooMany" @change="setRelated(row, $event.target.checked)">
                                <span x-text="linkedWords(row)"></span>
                            </label>
                        </li>
                    </template>
                </ul>
            </div>
            <div class="border-t border-stone-200 px-4 py-3">
                <p role="status" class="text-sm text-stone-900" data-testid="assistant-access-sum" x-text="review.busy ? 'Counting…' : 'New for this chat: ' + countWords(review.added) + '.'"></p>
                <p class="text-xs text-stone-600">This chat keeps it until you remove it. What is put there later can be read as well.</p>
                <p x-show="review.problem" x-text="review.problem" role="alert" class="assistant-problem mt-1"></p>
                <div class="mt-3 flex justify-end gap-2">
                    <button type="button" class="assistant-button" @click="closeReview(null)" autofocus>Cancel</button>
                    <button type="button" class="assistant-button assistant-button--primary" @click="confirmReview()" :aria-disabled="review.busy.toString()">Add and send</button>
                </div>
            </div>
        </div>
    </template>
</dialog>
