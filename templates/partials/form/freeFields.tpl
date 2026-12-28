<div
        class="w-full"
        x-data="freeFields({
            fields: {{ fields|json }} || [],
            name: '{{ name }}',
            url: '{{ url }}',
            jsonOutput: '{{ jsonOutput }}' || false,
            id: '{{ id }}',
            title: '{{ fieldsTitle }}' || 'Meta',
            fromJSON: {{ fromJSON|json }} || '',
        })"
        role="group"
        :aria-label="title"
>
    <p x-text="title" id="{{ id }}-title" class="block text-xs font-mono font-medium text-stone-600 mt-2"></p>
    <template x-if="isJsonOutput">
        <input type="hidden" :name="name" :value="jsonText">
    </template>
    <template x-if="url">
        <datalist id="listData_{{ id }}">
            <template x-for="(field, index) in remoteFields" :key="index">
                <option :value="field.Key" />
            </template>
        </datalist>
    </template>
    <template x-for="(field, index) in fields" :key="field._uid ?? index">
        <div class="w-full mb-2" role="group" :aria-label="'Field ' + (index + 1)">
            <template x-if="field.name && field.value && !isJsonOutput">
                <input type="hidden" :name="name + '.' + index" :value="generateParamNameForMeta(field)">
            </template>
            <div class="relative w-full flex gap-2" :class="isStackedRow(field) ? 'flex-col' : 'items-start'">
                <div class="flex gap-2 items-center" :class="isStackedRow(field) ? 'w-full' : 'flex-1 min-w-0'">
                    <input
                        x-model="field.name"
                        @input="onKeyInput(field)"
                        @blur="onKeyBlur(field, $event)"
                        list="listData_{{ id }}"
                        type="text"
                        :aria-label="'Field ' + (index + 1) + ' name'"
                        :id="'{{ id }}-field-' + (field._uid ?? index) + '-name'"
                        class="flex-shrink w-full focus:ring-1 focus:ring-amber-600 focus:border-amber-600 text-sm border-stone-300 rounded mt-1"
                    >
                    <template x-if="isStackedRow(field) && isJsonOutput">
                        <button
                            type="button"
                            @click="removeField(field)"
                            :aria-label="'Remove field ' + (field.name || (index + 1))"
                            class="mt-1 px-2 py-1 text-xs font-bold text-red-600 border border-stone-300 rounded hover:bg-red-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 shrink-0"
                        >&times;</button>
                    </template>
                </div>
                <template x-if="!isJsonOutput">
                    <select
                            x-model="field.operation"
                            :aria-label="'Field ' + (index + 1) + ' comparison operator'"
                            :id="'{{ id }}-field-' + (field._uid ?? index) + '-op'"
                            class="flex-shrink w-full focus:ring-1 focus:ring-amber-600 focus:border-amber-600 text-sm border-stone-300 rounded mt-1"
                    >
                        <option value="EQ" aria-label="equals">=</option>
                        <option value="LI" aria-label="like, contains">LIKE</option>
                        <option value="NE" aria-label="not equals">&lt;&gt;</option>
                        <option value="NL" aria-label="not like, does not contain">NOT LIKE</option>
                        <option value="GT" aria-label="greater than">&gt;</option>
                        <option value="GE" aria-label="greater than or equal">&gt;=</option>
                        <option value="LT" aria-label="less than">&lt;</option>
                        <option value="LE" aria-label="less than or equal">&lt;=</option>
                    </select>
                </template>
                <div :class="isStackedRow(field) ? 'w-full' : 'flex-1 min-w-0'">
                    <template x-if="activeEditorFor(field)">
                        <plugin-meta-editor-host
                            x-effect="syncHostProps($el, field)"
                            mode="free"
                            label-id=""
                            description-id=""
                            @editor-value-change="handleCustomValueChange(field, $event)"
                            @editor-ui-change="handleCustomUIChange(field, $event)"
                            @editor-fallback="handleCustomFallback(field, $event)"
                            @editor-mounted="handleCustomMounted(field, $event)"
                        ></plugin-meta-editor-host>
                    </template>
                    <template x-if="!activeEditorFor(field)">
                        <div>
                            <input
                                type="text"
                                x-model="field.value"
                                @input="onRawValueInput(field)"
                                data-freefield-raw-value="1"
                                :aria-label="'Field ' + (index + 1) + ' value'"
                                :id="'{{ id }}-field-' + (field._uid ?? index) + '-value'"
                                class="focus:ring-1 focus:ring-amber-600 focus:border-amber-600 block text-sm border-stone-300 rounded mt-1"
                                :class="isJsonOutput && 'w-full'"
                            >
                            <template x-if="field._latchedEditor && field._rawOverride">
                                <button
                                    type="button"
                                    data-meta-editor-toggle="custom"
                                    @click="switchToCustom(field)"
                                    class="mt-1 text-xs font-mono text-amber-700 hover:text-amber-900 underline underline-offset-2 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 rounded px-1"
                                    x-text="'Use ' + field._latchedEditor.label"
                                ></button>
                            </template>
                            <template x-if="field._failedLabel">
                                <p role="status" class="text-xs text-amber-800 mt-1" x-text="'Custom editor ' + field._failedLabel + ' could not load — using default editor.'"></p>
                            </template>
                        </div>
                    </template>
                </div>
                <template x-if="!isStackedRow(field) && isJsonOutput">
                    <button
                        type="button"
                        @click="removeField(field)"
                        :aria-label="'Remove field ' + (field.name || (index + 1))"
                        class="mt-1 px-2 py-1 text-xs font-bold text-red-600 border border-stone-300 rounded hover:bg-red-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600 shrink-0"
                    >&times;</button>
                </template>
            </div>
        </div>
    </template>
    <button
        type="button"
        @click.prevent="addField()"
        aria-label="Add new field"
        class="
            mt-1.5 inline-flex items-center gap-0.5
            text-xs font-mono font-medium text-stone-500 hover:text-amber-700
            focus:outline-hidden focus:text-amber-700 transition-colors duration-100">
        + Add Field
    </button>
</div>