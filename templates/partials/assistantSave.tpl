{# Saves an answer, or with `one` the part in scope alone, as a note; with `asApp` as a note app. #}
<div x-data="assistantSave({% if one %}part{% endif %})" class="flex flex-wrap items-center gap-2 text-sm" data-testid="assistant-save">
    {# x-if: it takes focus as it comes back, and x-show would show it only a frame later. #}
    <template x-if="!saving"><button type="button" class="assistant-button" @click="start()"{% if one %} :aria-label="'Save ' + part.title + ' as a {% if asApp %}note app{% else %}note{% endif %}'"{% endif %}>{% if asApp %}Save as note app{% elif one %}Save as note{% else %}Save answer as note{% endif %}</button></template>
    <template x-if="saved"><span data-saved>Saved: <a :href="pageOf(saved)" class="text-amber-800 underline" x-text="name"></a></span></template>
    <template x-if="saving">
        <form class="w-full space-y-2 rounded border border-stone-300 bg-stone-50 p-2" @submit.prevent="save()" @keydown.escape.stop="cancel()">
            <label class="block text-xs font-medium text-stone-800">Name of the note <input type="text" x-model="name" required maxlength="500" class="mt-0.5 block w-full rounded border-stone-400 text-sm focus:border-amber-700 focus:ring-amber-700"></label>
            <p class="flex flex-wrap items-center gap-2 text-xs"><span x-text="place ? 'In ' + place.name : 'In no group'"></span>
                <button type="button" class="assistant-button" @click="choosePlace($event)">Choose group</button>
                <button type="button" class="assistant-button" x-show="place" @click="place = null">No group</button></p>
            <p x-show="warning" x-text="warning" role="alert" class="rounded border border-amber-300 bg-amber-50 p-2 text-amber-900"></p>
            <p x-show="refused" x-text="refused" role="alert" class="assistant-problem"></p>
            <div class="flex gap-2">
                <button type="submit" class="assistant-button assistant-button--primary" :aria-disabled="busy.toString()" x-text="warning ? 'Save anyway' : 'Save'"></button>
                <button type="button" class="assistant-button" @click="cancel()">Cancel</button>
            </div>
        </form>
    </template>
</div>
