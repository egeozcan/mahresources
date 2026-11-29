{# Paste/Drop Upload Modal #}
<div x-data="{ rendered: false }"
     x-effect="if ($store.pasteUpload.isOpen) rendered = true"
     x-show="$store.pasteUpload.isOpen"
     x-cloak
     x-transition:enter="transition ease-out duration-200"
     x-transition:enter-start="opacity-0"
     x-transition:enter-end="opacity-100"
     x-transition:leave="transition ease-in duration-150"
     x-transition:leave-start="opacity-100"
     x-transition:leave-end="opacity-0"
     class="fixed inset-0 z-50 overflow-y-auto"
     role="dialog"
     aria-modal="true"
     aria-labelledby="paste-upload-title"
     data-upload-concurrency="{{ uploadConcurrency }}"
     @keydown.escape.window="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.close()">
    {# The dialog's contents are rendered on its first open, not with the page:    #}
    {# binding them made every page's Alpine start slower, and most pages never     #}
    {# open it. Once rendered they stay, hidden by x-show, exactly as before. The   #}
    {# display:contents wrapper keeps min-h-full below measuring against the root.  #}
    <template x-if="rendered"><div class="contents">
    {# Backdrop #}
    <div class="fixed inset-0 bg-black bg-opacity-50 transition-opacity"
         tabindex="-1"
         @click="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.close()"></div>

    {# Modal content #}
    <div class="flex min-h-full items-center justify-center p-4">
        <div class="relative bg-white rounded-lg shadow-xl w-full max-w-2xl max-h-[80vh] flex flex-col"
             @click.stop
             x-trap.noscroll="$store.pasteUpload.isOpen && !$store.entityPicker.isOpen">
            {# Header #}
            <div class="flex items-center justify-between px-4 py-3 border-b border-stone-200">
                {# Finding 144: this read "Upload to " + (name || 'Unknown'), and the #}
                {# store's context is null until a paste actually happens — so the #}
                {# heading was the literal "Upload to Unknown" on every page that #}
                {# includes this partial (resource, group and note detail alike), and #}
                {# stayed that way for any paste context that carries no name. There #}
                {# is no target to name in that state, so the heading does not invent #}
                {# one. #}
                <h2 id="paste-upload-title" class="text-lg font-semibold text-stone-900">
                    <span x-text="$store.pasteUpload.context?.name ? 'Upload to ' + $store.pasteUpload.context.name : 'Upload files'"></span>
                </h2>
                <button @click="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.close()"
                        :disabled="$store.pasteUpload.state === 'uploading'"
                        class="text-stone-400 hover:text-stone-600 disabled:opacity-50 disabled:cursor-not-allowed"
                        aria-label="Close">
                    <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"/>
                    </svg>
                </button>
            </div>

            {# Body (scrollable) #}
            <div class="flex-1 overflow-y-auto p-4 space-y-4">
                {# ARIA live region for screen readers #}
                <span class="sr-only" aria-live="polite" aria-atomic="true"
                      x-text="$store.pasteUpload.state === 'uploading'
                          ? $store.pasteUpload.uploadProgress
                          : $store.pasteUpload.items.length + ' items ready to upload'"></span>

                {# Byte progress for the whole run. A progressbar only while bytes move; #}
                {# the live region above announces the file count, not every percent.    #}
                <div x-show="$store.pasteUpload.state === 'uploading'" x-cloak data-testid="paste-upload-progress">
                    <div class="w-full bg-stone-200 rounded-full h-2"
                         role="progressbar"
                         aria-valuemin="0"
                         aria-valuemax="100"
                         :aria-valuenow="$store.pasteUpload.progress().percent"
                         :aria-valuetext="$store.pasteUpload.progressText()"
                         aria-label="Upload progress">
                        <div class="bg-amber-700 h-2 rounded-full transition-all duration-300"
                             :style="'width: ' + $store.pasteUpload.progress().percent + '%'"></div>
                    </div>
                    <p class="mt-1 text-xs text-stone-600" x-text="$store.pasteUpload.progressText()"></p>
                </div>

                {# Success banner #}
                <div x-show="$store.pasteUpload.state === 'success'"
                     x-cloak
                     class="p-3 bg-amber-50 border border-amber-200 rounded-md text-sm text-amber-700 flex items-center gap-2"
                     role="status">
                    <svg class="w-4 h-4 flex-shrink-0" fill="currentColor" viewBox="0 0 20 20">
                        <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z" clip-rule="evenodd"/>
                    </svg>
                    <span x-text="$store.pasteUpload.uploadProgress"></span>
                </div>

                {# Error message #}
                <div x-show="$store.pasteUpload.errorMessage"
                     x-cloak
                     class="p-3 bg-red-50 border border-red-200 rounded-md text-sm text-red-700"
                     role="alert">
                    <span x-text="$store.pasteUpload.errorMessage"></span>
                </div>

                {# Item rows #}
                <template x-for="(item, index) in $store.pasteUpload.items" :key="index">
                    <div class="flex items-center gap-3 p-3 border rounded-lg transition-colors duration-200"
                         :class="{
                             'border-red-300 bg-red-50': item.error && item.error !== 'done',
                             'border-amber-300 bg-amber-50': item.error === 'done',
                             'border-stone-200': !item.error
                         }">
                        {# Preview column #}
                        <div class="w-16 h-16 flex-shrink-0 bg-stone-100 rounded overflow-hidden flex items-center justify-center">
                            <template x-if="item.type === 'image'">
                                <img :src="item.previewUrl" :alt="item.name" class="w-full h-full object-cover" loading="lazy" decoding="async">
                            </template>
                            <template x-if="item.type === 'file'">
                                <svg class="w-8 h-8 text-stone-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M7 21h10a2 2 0 002-2V9.414a1 1 0 00-.293-.707l-5.414-5.414A1 1 0 0012.586 3H7a2 2 0 00-2 2v14a2 2 0 002 2z"/>
                                </svg>
                            </template>
                            <template x-if="item.type === 'text' || item.type === 'html'">
                                <div class="w-full h-full p-1 text-xs text-stone-500 overflow-hidden leading-tight"
                                     x-text="(item._snippet || '').substring(0, 80)"></div>
                            </template>
                        </div>

                        {# Name input #}
                        <div class="flex-1 min-w-0">
                            <p x-show="$store.pasteUpload.structured() && item.dirPath?.length > 0"
                               x-cloak
                               class="mb-1 text-xs font-mono text-stone-600 truncate"
                               x-text="(item.dirPath || []).join('/') + '/'"></p>
                            <input type="text"
                                   x-model="item.name"
                                   :disabled="$store.pasteUpload.state === 'uploading'"
                                   :aria-label="'Name for item ' + (index + 1)"
                                   class="w-full px-2 py-1.5 text-sm border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600 disabled:bg-stone-100 disabled:cursor-not-allowed">
                            {# Per-item error text #}
                            <template x-if="item.error && item.error !== 'done'">
                                <p class="mt-1 text-xs text-red-700">
                                    <span x-text="item.error"></span>
                                    <template x-if="item.errorResourceId">
                                        <span> &mdash;
                                            <a :href="'/resource?id=' + item.errorResourceId"
                                               class="text-amber-700 hover:text-amber-800 underline font-medium"
                                               target="_blank"
                                               @click.stop>View existing resource</a>
                                        </span>
                                    </template>
                                </p>
                            </template>
                        </div>

                        {# Remove button #}
                        <button @click="$store.pasteUpload.removeItem(index)"
                                :disabled="$store.pasteUpload.state === 'uploading'"
                                class="flex-shrink-0 p-1 text-stone-400 hover:text-red-700 disabled:opacity-50 disabled:cursor-not-allowed"
                                :aria-label="'Remove ' + item.name">
                            <svg class="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"/>
                            </svg>
                        </button>
                    </div>
                </template>

                {# Folder options: only when a dropped folder is in the batch. The x-if is #}
                {# tied to isOpen so the selector inside is rebuilt, not left showing a #}
                {# category the store has already forgotten. #}
                <template x-if="$store.pasteUpload.isOpen && $store.pasteUpload.foldersApply()">
                    <div x-show="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.state !== 'success'"
                         class="space-y-3 pt-2 border-t border-stone-200">
                        <p class="text-sm font-medium text-stone-700">Folders</p>
                        <label class="flex items-center gap-2 text-sm text-stone-700">
                            <input type="checkbox"
                                   x-model="$store.pasteUpload.keepStructure"
                                   class="rounded border-stone-300 text-amber-700 focus:ring-amber-600">
                            Keep folder structure
                        </label>
                        <template x-if="$store.pasteUpload.structured() && $store.pasteUpload.folderSummary()">
                            <p class="text-xs text-stone-600" x-text="$store.pasteUpload.folderSummary()"></p>
                        </template>
                        <div x-show="$store.pasteUpload.keepStructure"
                             x-data="singleEntitySelector({
                                 entity: 'category',
                                 onChange: (change) => $store.pasteUpload.groupCategoryId = change.current[0]?.raw.ID || null,
                             })"
                             class="relative w-full">
                            <label class="block text-xs text-stone-500 font-mono mb-1">Group category (for new folder groups)</label>
                            <div class="relative">
                                <div class="flex items-center gap-1">
                                <input x-ref="autocompleter"
                                       type="text"
                                       x-bind="inputEvents"
                                       class="w-full min-w-0 px-2 py-1.5 text-sm border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600"
                                       placeholder="Search group categories..."
                                       aria-label="Search group categories"
                                       autocomplete="off">
                                {% include "/partials/form/entityBrowseButton.tpl" %}
                                </div>
                                {% include "/partials/form/formParts/dropDownResults.tpl" with action="pushVal" id="paste-upload-group-category" title="Group category" %}
                                {% include "/partials/form/formParts/dropDownSelectedResults.tpl" %}
                            </div>
                        </div>
                    </div>
                </template>

                {# Shared metadata section #}
                <div x-show="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.state !== 'success' && $store.pasteUpload.items.length > 0"
                     class="space-y-3 pt-2 border-t border-stone-200">
                    <p class="text-sm font-medium text-stone-700">Shared metadata</p>

                    {# Tags autocompleter #}
                    <div x-data="tagFieldSelector({
                             usage: 'resource',
                             onChange: (change) => $store.pasteUpload.tags = change.current.map(option => option.raw.ID),
                         })"
                         class="relative w-full">
                        <label class="block text-xs text-stone-500 font-mono mb-1">Tags</label>
                        <div class="relative">
                            <template x-if="!addModeForTag">
                                <div class="flex items-center gap-1">
                                <input x-ref="autocompleter"
                                       type="text"
                                       x-bind="inputEvents"
                                       class="w-full min-w-0 px-2 py-1.5 text-sm border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600"
                                       placeholder="Search tags..."
                                       aria-label="Search tags"
                                       autocomplete="off">
                                {% include "/partials/form/entityBrowseButton.tpl" %}
                                </div>
                            </template>
                            <template x-if="addModeForTag">
                                <div class="flex gap-2 items-stretch">
                                    <button type="button"
                                            class="flex-1 px-2 py-1.5 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600"
                                            x-text="'Add ' + addModeForTag + '?'"
                                            x-init="setTimeout(() => $el.focus(), 1)"
                                            @keydown.escape.prevent="exitAdd"
                                            @keydown.enter.prevent="addVal"
                                            @click="addVal"></button>
                                    <button type="button"
                                            class="px-2 py-1.5 text-sm text-stone-600 bg-stone-100 rounded hover:bg-stone-200"
                                            @click="exitAdd">Cancel</button>
                                </div>
                            </template>
                            {% include "/partials/form/formParts/dropDownResults.tpl" with action="pushVal" id="paste-upload-tags" title="Tags" %}
                            {% include "/partials/form/formParts/dropDownSelectedResults.tpl" %}
                        </div>
                    </div>

                    {# Category autocompleter #}
                    <div x-data="singleEntitySelector({
                             entity: 'resourceCategory',
                             onChange: (change) => $store.pasteUpload.categoryId = change.current[0]?.raw.ID || null,
                         })"
                         class="relative w-full">
                        <label class="block text-xs text-stone-500 font-mono mb-1">Category</label>
                        <div class="relative">
                            <div class="flex items-center gap-1">
                            <input x-ref="autocompleter"
                                   type="text"
                                   x-bind="inputEvents"
                                   class="w-full min-w-0 px-2 py-1.5 text-sm border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600"
                                   placeholder="Search categories..."
                                   aria-label="Search categories"
                                   autocomplete="off">
                            {% include "/partials/form/entityBrowseButton.tpl" %}
                            </div>
                            {% include "/partials/form/formParts/dropDownResults.tpl" with action="pushVal" id="paste-upload-category" title="Category" %}
                            {% include "/partials/form/formParts/dropDownSelectedResults.tpl" %}
                        </div>
                    </div>

                    {# Series autocompleter #}
                    <div x-data="creatableEntitySelector({
                             entity: 'series',
                             onChange: (change) => $store.pasteUpload.seriesId = change.current[0]?.raw.ID || null,
                         })"
                         class="relative w-full">
                        <label class="block text-xs text-stone-500 font-mono mb-1">Series</label>
                        <div class="relative">
                            <template x-if="!addModeForTag">
                                <div class="flex items-center gap-1">
                                <input x-ref="autocompleter"
                                       type="text"
                                       x-bind="inputEvents"
                                       class="w-full min-w-0 px-2 py-1.5 text-sm border border-stone-300 rounded focus:ring-amber-600 focus:border-amber-600"
                                       placeholder="Search or create series..."
                                       aria-label="Search or create series"
                                       autocomplete="off">
                                {% include "/partials/form/entityBrowseButton.tpl" %}
                                </div>
                            </template>
                            <template x-if="addModeForTag">
                                <div class="flex gap-2 items-stretch">
                                    <button type="button"
                                            class="flex-1 px-2 py-1.5 text-sm font-medium text-white bg-amber-700 rounded hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600"
                                            x-text="'Add ' + addModeForTag + '?'"
                                            x-init="setTimeout(() => $el.focus(), 1)"
                                            @keydown.escape.prevent="exitAdd"
                                            @keydown.enter.prevent="addVal"
                                            @click="addVal"></button>
                                    <button type="button"
                                            class="px-2 py-1.5 text-sm text-stone-600 bg-stone-100 rounded hover:bg-stone-200"
                                            @click="exitAdd">Cancel</button>
                                </div>
                            </template>
                            {% include "/partials/form/formParts/dropDownResults.tpl" with action="pushVal" id="paste-upload-series" title="Series" %}
                            {% include "/partials/form/formParts/dropDownSelectedResults.tpl" %}
                        </div>
                    </div>
                </div>
            </div>

            {# Footer #}
            <div class="flex items-center justify-between px-4 py-3 border-t border-stone-200 bg-stone-50">
                {# Left: status text #}
                <span class="text-sm text-stone-600">
                    <template x-if="$store.pasteUpload.state === 'uploading'">
                        <span x-text="$store.pasteUpload.uploadProgress"></span>
                    </template>
                    <template x-if="$store.pasteUpload.state === 'success'">
                        <span class="text-amber-700" x-text="$store.pasteUpload.uploadProgress"></span>
                    </template>
                    <template x-if="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.state !== 'success'">
                        <span x-text="$store.pasteUpload.items.length + ' item' + ($store.pasteUpload.items.length !== 1 ? 's' : '')"></span>
                    </template>
                </span>

                {# Right: Cancel + Upload buttons #}
                <div class="flex gap-2">
                    <button @click="$store.pasteUpload.state !== 'uploading' && $store.pasteUpload.close()"
                            :disabled="$store.pasteUpload.state === 'uploading'"
                            type="button"
                            class="px-4 py-2 text-sm font-medium text-stone-700 bg-white border border-stone-300 rounded-md hover:bg-stone-50 disabled:opacity-50 disabled:cursor-not-allowed">
                        Cancel
                    </button>
                    <button @click="$store.pasteUpload.upload()"
                            :disabled="$store.pasteUpload.state === 'uploading' || $store.pasteUpload.state === 'success' || $store.pasteUpload.items.length === 0"
                            type="button"
                            class="inline-flex items-center gap-2 px-4 py-2 text-sm font-medium text-white bg-amber-700 rounded-md hover:bg-amber-800 disabled:opacity-50 disabled:cursor-not-allowed">
                        {# Spinner SVG during uploading #}
                        <svg x-show="$store.pasteUpload.state === 'uploading'"
                             x-cloak
                             class="animate-spin h-4 w-4" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                        </svg>
                        <span x-text="$store.pasteUpload.state === 'error' ? 'Retry' : 'Upload'"></span>
                    </button>
                </div>
            </div>
        </div>
    </div>
    </div></template>
</div>

{# Drop overlay: decorative. The modal that opens on drop announces the result. #}
{# pointer-events is inline because `.overlays > *` in index.css sets it back to auto and outranks the utility class. #}
<div x-data
     data-testid="drop-overlay"
     aria-hidden="true"
     x-show="$store.pasteUpload.dragActive"
     x-cloak
     style="pointer-events: none"
     class="fixed inset-0 z-40 flex items-center justify-center bg-amber-50/80 border-4 border-dashed border-amber-700">
    <p class="px-6 py-4 bg-white border-2 border-amber-700 text-lg font-semibold text-stone-900"
       x-text="$store.pasteUpload.dragTarget ? 'Drop files or folders to upload to ' + $store.pasteUpload.dragTarget : 'Drop files or folders to upload'"></p>
</div>

{# Info toast (OUTSIDE the modal, at bottom of page) #}
<div x-data
     x-show="$store.pasteUpload.infoMessage"
     x-cloak
     x-transition:enter="transition ease-out duration-300"
     x-transition:enter-start="opacity-0 translate-y-2"
     x-transition:enter-end="opacity-100 translate-y-0"
     x-transition:leave="transition ease-in duration-200"
     x-transition:leave-start="opacity-100 translate-y-0"
     x-transition:leave-end="opacity-0 translate-y-2"
     class="fixed bottom-20 left-1/2 -translate-x-1/2 z-50 px-4 py-2 bg-stone-800 text-white text-sm rounded-lg shadow-lg"
     role="status"
     aria-live="polite">
    <span x-text="$store.pasteUpload.infoMessage"></span>
</div>
