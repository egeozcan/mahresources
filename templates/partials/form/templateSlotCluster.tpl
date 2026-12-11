{# One slot of the template carrier editors, a disclosure closed on load. Parameters: #}
{#   slot (CustomHeader), label (Header), title (the editor's name, Custom Header), hint (one line), description (HTML, what the slot is and where it renders), #}
{#   group (the group heading it sits under), value and cssValue (the saved template and CSS: the first status is rendered from them, in the browser #}
{#   the editors keep it current), usesSummary=true (Hover Card, Panel Summary: both empty means the Summary slot renders), cssOnly=true (Shared CSS: value is the CSS), #}
{#   cssDescription, extra (a partial included after the editor). tpEntityType, tpPreviewPath, tpCarrierId come from the enclosing with. #}
<details class="template-cluster" data-template-cluster="{{ slot }}" data-template-group="{{ group }}" data-template-label="{{ label }}"
         x-data="templateSlotCluster({ slot: '{{ slot }}'{% if usesSummary %}, usesSummary: true{% endif %}{% if cssOnly %}, cssOnly: true{% endif %} })"
         @template-slot-changed="changed($event)" @input="$el.open = true">
    {# No aria-label: the name is computed from the visible text, so it contains it (WCAG 2.5.3). The hint is the description. #}
    <summary aria-describedby="hint-{{ slot }}">
        <span class="slot-name">{{ label }}<span class="slot-sep">,</span></span>
        <span class="slot-pill" data-slot-status
              data-status="{% if value %}custom{% elif cssValue and not cssOnly %}css{% elif usesSummary and not cssOnly %}uses-summary{% else %}not-set{% endif %}"
              :data-status="status" x-text="label">{% if value %}Custom{% elif cssValue and not cssOnly %}CSS only{% elif usesSummary and not cssOnly %}Uses Summary{% else %}Not set{% endif %}</span>
        <span class="slot-hint" id="hint-{{ slot }}" aria-hidden="true">{{ hint }}</span>
    </summary>
    <div class="template-cluster-toolbar">
        <p class="template-cluster-desc">{{ description|safe }}</p>
        <div class="flex flex-wrap items-start gap-2 shrink-0">
            {% if not cssOnly %}
            <button type="button" @click="formatSlot()" data-testid="format-{{ slot }}"
                    class="inline-flex items-center px-2 py-1 text-xs font-mono font-medium text-stone-700 bg-white border border-stone-300 rounded hover:bg-stone-100 focus:outline-hidden focus:ring-2 focus:ring-offset-1 focus:ring-amber-600 cursor-pointer">Format<span class="sr-only"> {{ label }}</span></button>
            {% endif %}
            {% include "/partials/form/slotHistoryButton.tpl" with slot=slot label=title short=label %}
        </div>
    </div>
    {% if not cssOnly %}
    <div x-data="templateGeneration({ fieldName: '{{ slot }}', mode: 'html' })">
    {% include "/partials/form/templateGenerationControls.tpl" with title=title|add:" and CSS" name=slot field_id=slot genLabel=label %}
    </div>
    {% include "/partials/form/createFormCodeEditorInput.tpl" with title=title name=slot value=value mode="html" description="" shortcodes=true generate=false stacked=true hideFormat=true minLines=12 %}
    {% include "/partials/form/slotPreview.tpl" with slot=slot label=label %}
    <details class="template-cluster-css" data-slot-css="{{ slot }}"{% if cssValue %} open{% endif %}>
        <summary><span>CSS for this slot<span class="slot-sep">,</span></span> <span class="sr-only">{{ label }}</span></summary>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title=title|add:" CSS" name=slot|add:"CSS" value=cssValue mode="css" description=cssDescription|default:"Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false stacked=true minLines=8 %}
    </details>
    {% else %}
    {% include "/partials/form/createFormCodeEditorInput.tpl" with title=title name=slot value=value mode="css" description="" shortcodes=true generate=true genLabel=label stacked=true minLines=12 %}
    {% if extra %}{% include extra %}{% endif %}
    {% endif %}
</details>
