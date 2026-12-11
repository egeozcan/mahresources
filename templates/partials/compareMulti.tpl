{# A Version Comparison of three to six images (CONTEXT.md), on the multi-slot #}
{# path of compare_slots.go. Every slot is an image, so there is no text, PDF #}
{# or binary comparator. There is no page Swap: y11n's Base and Compare #}
{# pickers and Flip choose and exchange any two. There is no Merge: merging #}
{# three or more resources at once is a separate feature. #}
<div class="compare-page" x-data="compareView({})" data-compare-slots="{{ slots|length }}">
    <p x-data="reductionBackLink" x-show="href" x-cloak class="compare-back">
        <a :href="href" x-text="label" data-testid="compare-back-to-reduction"></a>
    </p>
    <nav class="compare-breadcrumb" aria-label="Breadcrumb">
        <a href="/resources">Resources</a>
        <span aria-hidden="true">/</span>
        <span>Image comparison</span>
    </nav>

    {# One row per slot, in slot order. The picker moves only its own slot. #}
    <ol class="compare-slot-list" aria-label="Images being compared">
        {% for picker in compareSlotView.Pickers %}
        <li class="compare-slot-row" data-compare-slot="{{ picker.Slot }}">
            <span class="compare-slot-index" aria-hidden="true">{{ picker.Slot }}</span>
            <a href="/resource?id={{ picker.ResourceID }}" class="compare-slot-name">{{ picker.Label }}</a>
            <select class="compare-version-select compare-slot-version" aria-label="Version for {{ picker.Label }}"
                    @change="setSlotVersion({{ picker.Slot }}, $event.target.value)">
                {% for option in picker.Options %}
                <option value="{{ option.VersionNumber }}" {% if option.VersionNumber == picker.VersionNumber %}selected{% endif %}>{{ option.Label }}</option>
                {% endfor %}
            </select>
        </li>
        {% endfor %}
    </ol>

    <div class="compare-summary mb-4">
        <span class="compare-stat">
            <span class="compare-stat-label">Images</span>
            {{ slots|length }}
        </span>
        {# Changed Pixels describes one pair, so it names it. The pair comes with #}
        {# the measurement (comparePixelDiffStore.js); see compare.tpl for why this #}
        {# is not a live region. #}
        <span class="compare-stat compare-stat--wrap" x-show="$store.comparePixelDiff.label !== null" x-cloak>
            <span class="compare-stat-label">Changed pixels</span>
            <span x-show="$store.comparePixelDiff.pair" x-text="'(' + $store.comparePixelDiff.pair + ')'"></span>
            <span x-text="$store.comparePixelDiff.label" class="font-medium"></span>
        </span>
    </div>

    <details open class="mb-6">
        <summary class="cursor-pointer text-sm font-medium text-stone-600 mb-3 select-none font-mono">Metadata</summary>
        {# The page clips horizontal overflow, so six columns scroll here instead, #}
        {# from the keyboard too: the region takes focus, and a Copy button #}
        {# reached by Tab is scrolled fully in (compareView.revealInRegion). #}
        <div class="compare-meta-table-wrap" role="region" aria-label="Metadata" tabindex="0"
             @pointerdown="pointerHeld = true" @pointerup.window="pointerHeld = false" @pointercancel.window="pointerHeld = false" @blur.window="pointerHeld = false"
             @focusin="revealInRegion($el, $event.target)">
            <table class="compare-meta-table">
                <thead>
                    <tr>
                        <th scope="col"><span class="sr-only">Field</span></th>
                        {% for slot in slots %}<th scope="col">{{ slot.Label }}</th>{% endfor %}
                    </tr>
                </thead>
                <tbody>
                    {% for row in compareSlotView.Rows %}
                    <tr data-meta-row="{{ row.Key }}"{% if row.Differs %} class="compare-meta-row--diff"{% endif %}>
                        <th scope="row">
                            {{ row.Label }}
                            {% if row.Differs %}<span class="compare-meta-differs">Differs</span>{% endif %}
                        </th>
                        {% for cell in row.Cells %}
                        <td>
                            {% if row.Key == "hash" %}
                            {# The value and the button's name are read out of the element, never #}
                            {# written into the expression: escaping for HTML is not escaping for #}
                            {# JavaScript (see compare.tpl). #}
                            <span class="compare-hash" x-data="{ copied: false, timer: 0 }">
                                <code x-ref="hash">{{ cell.Value }}</code>
                                <button type="button" class="compare-copy-btn" data-label="Copy hash of {{ cell.SlotLabel }}"
                                        @click="copied = await copyText($refs.hash.textContent.trim()); clearTimeout(timer); timer = setTimeout(() => copied = false, 1600)"
                                        aria-label="Copy hash of {{ cell.SlotLabel }}"
                                        :aria-label="copied ? 'Hash copied' : $el.dataset.label">
                                    <span x-text="copied ? 'Copied' : 'Copy'">Copy</span>
                                </button>
                            </span>
                            {% elif cell.Href %}
                            <a href="{{ cell.Href }}" class="text-teal-800 hover:underline">{{ cell.Value }}</a>
                            {% elif row.Key == "comment" %}
                            {% if cell.Value %}&ldquo;{{ cell.Value }}&rdquo;{% else %}<span class="text-stone-500">None</span>{% endif %}
                            {% else %}
                            {{ cell.Value }}
                            {% endif %}
                        </td>
                        {% endfor %}
                    </tr>
                    {% endfor %}
                </tbody>
            </table>
        </div>
    </details>

    {% include "/partials/compareImage.tpl" %}
</div>
