{# The parts of an answer; entry in scope. They are groups, not regions: a chat would fill a list of landmarks. #}
<template x-for="part in entry.parts" :key="part.key">
    <div :data-part="part.type" data-testid="assistant-part">
        <template x-if="part.type === 'text'">
            <div>
                <div class="assistant-text" x-effect="setHTML($el, part.html)"></div>
                <p x-show="part.cutOff" x-text="part.cutOff" class="text-xs text-amber-900"></p>
            </div>
        </template>

        <template x-if="part.type === 'steps'">
            <details class="text-xs text-stone-600">
                <summary class="cursor-pointer focus:outline-hidden focus:ring-2 focus:ring-amber-700" x-text="part.steps.length === 1 ? part.steps[0] : part.steps.length + ' steps'"></summary>
                <ol class="ml-4 list-decimal"><template x-for="(step, i) in part.steps" :key="i"><li x-text="step" class="break-words"></li></template></ol>
            </details>
        </template>

        <template x-if="part.type === 'table'">
            <div class="space-y-1">
                {% include "/partials/assistantTable.tpl" with of="part" %}
                <div class="flex flex-wrap items-start gap-2">
                    <button type="button" class="assistant-button" @click="downloadTable(part)" :aria-label="'Download ' + part.title + ' as CSV'">Download CSV</button>
                    {% include "/partials/assistantSave.tpl" with one=true %}
                </div>
            </div>
        </template>

        <template x-if="part.type === 'chart'">
            <div class="space-y-1">
                <div x-data="assistantChart" class="mrql-chart" role="group" :aria-label="part.title" data-testid="assistant-chart">
                    <h5 class="text-sm font-semibold text-stone-900" x-text="part.title"></h5>
                    <p class="mrql-chart__message" x-show="model && model.type === 'none'" x-text="model && model.message"></p>
                    <div x-show="model && model.type !== 'none'">
                        <label class="text-xs" x-show="model && model.measures && model.measures.length > 1">Show
                            <select x-model="measureName" @change="setMeasure()" class="rounded border-stone-400 py-0.5 text-xs">
                                <template x-for="m in (model && model.measures ? model.measures : [])" :key="m"><option :value="m" x-text="m"></option></template>
                            </select>
                        </label>
                        <div class="mrql-chart__plot" data-chart-plot>
                            <div class="mrql-chart__canvas" @mousemove="pointer($event)" @click="pointer($event)" @mouseleave="leave()">
                                <svg x-ignore aria-hidden="true" focusable="false" class="mrql-chart__svg"></svg>
                                <div role="group" tabindex="0" aria-roledescription="chart" :aria-label="part.title + '. Arrow keys move between the values.'" class="mrql-chart__overlay" @keydown="key($event)" @blur="blur()"></div>
                                <div class="mrql-chart__tooltip" data-chart-tooltip x-show="tooltipOpen" :style="{ left: tooltipLeft, top: tooltipTop, transform: tooltipTransform }" x-text="tooltipText"></div>
                            </div>
                        </div>
                        <div role="status" aria-live="polite" class="sr-only" x-text="liveText"></div>
                    </div>
                </div>
                <details class="text-xs text-stone-700">
                    <summary class="cursor-pointer focus:outline-hidden focus:ring-2 focus:ring-amber-700">The numbers</summary>
                    {% include "/partials/assistantTable.tpl" with of="part" %}
                </details>
                {% include "/partials/assistantSave.tpl" with one=true %}
            </div>
        </template>

        <template x-if="part.type === 'html'">
            <div class="space-y-1" x-data="{ tall: false }">
                <h5 class="text-sm font-semibold text-stone-900" x-text="part.title"></h5>
                {# No scripts, no forms, nothing from outside (htmlDocument). #}
                <iframe sandbox="" :srcdoc="htmlDocument(part.source)" :title="part.title" class="w-full rounded border border-stone-300 bg-white" :class="tall ? 'h-[70vh]' : 'h-72'"></iframe>
                <p class="text-xs text-stone-600">This is a still picture of the page. Its scripts run once you save it as a note app and open it.</p>
                <div class="flex flex-wrap items-start gap-2">
                    <button type="button" class="assistant-button" @click="tall = !tall" :aria-pressed="tall.toString()">Taller</button>
                    <button type="button" class="assistant-button" @click="downloadPage(part)" :aria-label="'Download ' + part.title + ' as HTML'">Download HTML</button>
                    {% include "/partials/assistantSave.tpl" with one=true asApp=true %}
                </div>
            </div>
        </template>

        <template x-if="part.type === 'entities'">
            <div>
            <h5 x-show="part.title" x-text="part.title" class="text-sm font-semibold text-stone-900"></h5>
            <ul class="space-y-1 text-sm">
                <template x-for="item in part.items" :key="item.type + item.id">
                    <li class="flex flex-wrap items-center gap-2">
                        <template x-if="item.type === 'resource' && !item.gone"><img :src="'/v1/resource/preview?width=96&id=' + item.id" alt="" loading="lazy" class="h-12 w-12 rounded bg-stone-100 object-cover"></template>
                        <span class="text-xs text-stone-600" x-text="kindOf(item)"></span>
                        <template x-if="!item.gone"><a :href="pageOf(item)" class="text-amber-800 underline" x-text="item.name"></a></template>
                        <template x-if="item.gone"><span class="text-stone-600" x-text="(item.name || 'item ' + item.id) + ' (not there any more)'"></span></template></li>
                </template>
            </ul>
            </div>
        </template>

        <template x-if="part.type === 'card'">
            <div>
                {% include "/partials/assistantCard.tpl" %}
                <template x-if="endsCards(entry, part)">
                    <label class="mt-2 flex items-start gap-2 text-sm text-stone-800">
                        <input type="checkbox" x-model="goOn" class="mt-0.5 rounded border-stone-400 text-amber-700 focus:ring-amber-700" data-testid="assistant-go-on">
                        <span>Tell the assistant when I have decided, and let it go on<span x-show="!goOn" class="block text-xs text-stone-600">Nothing is sent now. It hears of your decision with your next message.</span></span>
                    </label>
                </template>
            </div>
        </template>
    </div>
</template>
<template x-if="entry.saves">{% include "/partials/assistantSave.tpl" with one=false %}</template>
