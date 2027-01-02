{# One field of the create and edit form: where it goes and what it is called. svKey: its key in the layout (src/components/formLayout.js). svLabel: its name on the form. svFixed: it can be renamed, not put away. The radios are detached from the form, as in stateSwitch.tpl. #}
<div class="sv-form-field" role="group" aria-label="{{ svLabel }} on the form">
    <span class="sv-form-name">{{ svLabel }}</span>
    {% if svFixed %}
    <span class="sv-tile-hint sv-form-fixed">Always shown</span>
    {% else %}
    <div class="sv-seg" role="radiogroup" aria-label="Where {{ svLabel }} goes">
        <label><input type="radio" class="sr-only" name="sv-form-{{ svKey }}-state" form="sv-detached" value="show" :checked="formState('{{ svKey }}') === 'show'" @change="setFormField('{{ svKey }}', 'state', 'show')"><span>Shown</span></label>
        <label><input type="radio" class="sr-only" name="sv-form-{{ svKey }}-state" form="sv-detached" value="more" :checked="formState('{{ svKey }}') === 'more'" @change="setFormField('{{ svKey }}', 'state', 'more')"><span>More fields</span></label>
        <label><input type="radio" class="sr-only" name="sv-form-{{ svKey }}-state" form="sv-detached" value="off" :checked="formState('{{ svKey }}') === 'off'" @change="setFormField('{{ svKey }}', 'state', 'off')"><span>Hidden</span></label>
    </div>
    {% endif %}
    <input type="text" form="sv-detached" autocomplete="off" aria-label="Another name for {{ svLabel }}" placeholder="{{ svLabel }}"
           :value="formLabel('{{ svKey }}')" @change="setFormField('{{ svKey }}', 'label', $event.target.value)"
           class="sv-form-input focus:ring-amber-600 focus:border-amber-600 rounded border-stone-300 text-sm">
</div>
