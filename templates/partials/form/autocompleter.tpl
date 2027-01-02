{# `profile` names the explicit selector profile this field uses and takes domain inputs #}
{# (entity/usage) rather than endpoints. Every profile renders identical markup, hidden #}
{# controls, ids and ARIA relationships. #}
<div
        x-data="{% if profile == 'single' %}singleEntitySelector{% elif profile == 'multi' %}multiEntitySelector{% elif profile == 'creatable' %}creatableEntitySelector{% elif profile == 'tag' %}tagFieldSelector{% elif profile == 'tagEditor' %}tagEditorSelector{% endif %}({
        {% if entity %}entity: {{ entity|json }},{% endif %}
        {% if usage %}{% if profile == 'tag' or profile == 'tagEditor' %}usage: {{ usage|json }},{% else %}tagSuggestions: { usage: {{ usage|json }} },{% endif %}{% endif %}
        selected: {{ selectedItems|json }} || [],
        {# The tag editor persists each association immediately, so it needs the endpoints #}
        {# and the owning entity rather than a form to submit. #}
        {% if profile == 'tagEditor' %}addUrl: '{{ addUrl }}', removeUrl: '{{ removeUrl }}', entityId: {{ entityId }},{% endif %}
        {% if not standalone %}form: { name: {{ elName|json }}, minimum: parseInt({{ min|json }}) || 0 },{% endif %}
        {% if max %}maximum: parseInt({{ max|json }}) || 0,{% endif %}
        {% if categoryDecoration %}categoryDecoration: true,{% endif %}
        {% if parameters %}parameters: () => ({{ parameters }}),{% endif %}
        {# Finding 94: a merge form offered the entity being merged *into* as one of #}
        {# the things to merge, so an impossible merge could be built and the server #}
        {# answered `winner cannot also be the loser` with a 400. `excludeIds` is a  #}
        {# JS list expression, evaluated per search — the bulk toolbar's winner      #}
        {# picker has to exclude whatever rows are ticked right now.                 #}
        {% if excludeIds %}excludeValues: () => ([{{ excludeIds }}]),{% endif %}
        {# `onChange` names a method on an enclosing x-data, called with the change record. #}
        {# Wrapped in an arrow so the name is resolved when the change happens rather than #}
        {# while this x-data is being evaluated, which is before the enclosing scope is #}
        {# necessarily on Alpine's data stack. A field on a form omits it. #}
        {% if onChange %}onChange: (change) => {{ onChange }}(change),{% endif %}
    })"
        data-selector-field="{{ elName }}"
        data-selector-profile="{{ profile }}"
        data-selector-title="{{ title }}"
        class="relative w-full"
>
    {# Finding 58: min=1 already told this partial the field is required — the #}
    {# relation-type form passes it for both From Category and To Category, and the #}
    {# server rejects a submit without them — but nothing was ever marked. Only the #}
    {# Name field (a different partial) rendered the "*"/Required pair, so a #}
    {# screen-reader user got no warning before submitting and no aria-invalid #}
    {# afterwards. The marker is derived from min rather than a new parameter so #}
    {# every existing call site that already declares a minimum gets it. #}
    {# One fallback id for the static ids and the bound ones: with no id (or one the context provider dropped) both would otherwise disagree. #}
    {% with id=id|default:"autocompleter" isRequired=min|default:0 %}
    {% if title %}
    <label class="block text-xs font-mono font-medium text-stone-600 mt-2" id="{{ id }}-label" for="{{ id }}"><span data-form-label>{{ title }}</span>{% if isRequired %} <span class="text-red-700" aria-hidden="true">*</span>{% endif %}</label>
    {% endif %}
    {% if isRequired %}<span class="text-xs font-sans text-stone-500" id="{{ id }}-required">Required</span>{% endif %}
    {% include "/partials/form/formParts/errorMessage.tpl" %}
    <template x-if="!addModeForTag">
        <div>
            <div class="flex items-center gap-1">
            <input
                    id="{{ id }}"
                    x-ref="autocompleter"
                    type="text"
                    class="focus:ring-1 focus:ring-amber-600 focus:border-amber-600 block w-full min-w-0 text-sm border-stone-300 rounded mt-1"
                    x-bind="inputEvents"
                    x-init="setTimeout(() => { addModeForTag !== false && $el.focus(); }, 1)"
                    autocomplete="off"
                    {# A hint, never the accessible name — that is the label above. Useful #}
                    {# where the field carries no visible label of its own. #}
                    {% if placeholder %}placeholder="{{ placeholder }}"{% endif %}
                    role="combobox"
                    aria-autocomplete="list"
                    :aria-expanded="dropdownActive && (results.length > 0 || createCandidate)"
                    aria-controls="{{ id }}-listbox"
                    {% if title %}aria-labelledby="{{ id }}-label"{% endif %}
                    {% if isRequired %}aria-required="true"{% endif %}
                    {# `describedBy` names a hint rendered outside the partial. #}
                    {# aria-invalid is bound, not static: it has to become true when the #}
                    {# server rejects the submit and errorMessage is populated. #}
                    :aria-invalid="errorMessage ? 'true' : null"
                    {# A caller with `help` gets the error id, the Required id and the help id, in that order; #}
                    {# every other caller keeps the single-id expression below. #}
                    {% if help %}:aria-describedby="[errorMessage ? {{ id|json }} + '-error' : null, {% if isRequired %}{{ id|json }} + '-required'{% else %}null{% endif %}, {{ id|json }} + '-help'].filter(Boolean).join(' ')"
                    {% else %}:aria-describedby="errorMessage ? {{ id|json }} + '-error' : {% if isRequired %}{{ id|json }} + '-required'{% elif describedBy %}{{ describedBy|json }}{% else %}null{% endif %}"{% endif %}
                    aria-owns="{{ id }}-listbox"
                    :aria-activedescendant="selectedIndex >= 0 ? {{ id|json }} + '-result-' + selectedIndex : null"
            >
            {% include "/partials/form/entityBrowseButton.tpl" %}
            </div>
            {% include "/partials/form/formParts/dropDownResults.tpl" with action="pushVal" %}
            {% include "/partials/form/formParts/dropDownSelectedResults.tpl" %}
        </div>
    </template>
    <template x-if="addModeForTag">
        <div class="flex gap-2 items-stretch justify-between mt-2">
            <button
                    type="button"
                    class="
                    border border-transparent shadow-sm text-sm font-mono font-medium rounded-md text-white bg-amber-700
                    hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600
                    inline-flex justify-center items-center py-1 px-2"
                    x-text="'Add ' + addModeForTag + '?'"
                    x-init="setTimeout(() => $el.focus(), 1)"
                    @click="addVal"
                    @keydown.escape.prevent="exitAdd"
                    @keydown.enter.prevent="addVal"
                    @keyup.prevent=""
            ></button>
            <button
                    type="button"
                    class="
                    border border-transparent shadow-sm text-sm font-mono font-medium rounded-md text-white bg-red-700
                    hover:bg-red-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-red-600
                    inline-flex justify-center items-center py-1 px-2"
                    x-ref="cancelAdd"
                    @click="exitAdd"
                    @keydown.escape.prevent="exitAdd"
            >Cancel</button>
        </div>
    </template>
    {% if help %}<p class="text-xs font-sans text-stone-500 mt-1" id="{{ id }}-help">{{ help }}</p>{% endif %}
    {% if not standalone %}<template x-for="(result, index) in selectedResults">
        <input type="hidden" name="{{ elName }}" :value="result.ID">
    </template>
    <input type="hidden" name="{{ elName }}" value="" :disabled="selectedResults.length > 0">{% endif %}
</div>
{% endwith %}
