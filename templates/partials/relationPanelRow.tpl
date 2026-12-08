{# One relation row in the group page's panel. Every control targets row.Subject (R2). Needs `row`, `dir`, `group`, `canEdit`. #}
<li id="relation-{{ row.Subject.ID }}" class="relation-row" tabindex="-1">
    <div class="relation-row__main">
        {% if dir == "outgoing" %}
        {% include "/partials/relationLine.tpl" with from=group to=row.Other type=row.Subject.RelationType self="from" endpointLinks=true %}
        {% else %}
        {% include "/partials/relationLine.tpl" with from=row.Other to=group type=row.Subject.RelationType self="to" endpointLinks=true %}
        {% endif %}
        {% if row.Subject.Name or row.Subject.Description %}
        <div class="relation-row__text">{% if row.Subject.Name %}<strong>{{ row.Subject.Name }}</strong>{% endif %}{% if row.Subject.Name and row.Subject.Description %}<span x-data x-show="$store.savedSetting.localSettings.showDescriptions ?? true" aria-hidden="true"> · </span>{% endif %}{% if row.Subject.Description %}{% include "/partials/description.tpl" with description=row.Subject.Description descriptionEntity=row.Subject preview=true %}{% endif %}</div>
        {% endif %}
        {% if row.Reverse %}
        <div class="relation-row__paired" x-data>
            {% if row.ReverseHasText %}<a href="/relation?id={{ row.Reverse.ID }}">paired with: {{ row.Reverse.RelationType.Name }}<span class="sr-only">, {{ row.ReverseSentence }}</span></a>{% else %}paired with: {{ row.Reverse.RelationType.Name }}{% endif %}
            {% if row.ReverseHasText %}<span class="relation-row__reverse-text" data-title-name="{{ row.Reverse.Name }}" data-title-full="{{ row.Reverse.Name }}{% if row.Reverse.Name %}: {% endif %}{{ row.Reverse.Description|strip_template_comments }}" :title="($store.savedSetting.localSettings.showDescriptions ?? true) ? $el.dataset.titleFull : $el.dataset.titleName">{% if row.Reverse.Name %}&ldquo;{{ row.Reverse.Name }}&rdquo;{% endif %}<span x-show="$store.savedSetting.localSettings.showDescriptions ?? true">{% if row.Reverse.Name %} {% endif %}{{ row.Reverse.Description|strip_template_comments }}</span></span>{% endif %}
        </div>
        {% endif %}
        {% with entity=row.Other %}
        {% custom_css entity %}
        {% if entity.Category.CustomPanelSummary or entity.Category.CustomSummary %}
        {% card_entity entity %}
        <div class="relation-row__summary" data-entity='{% card_entity_attr %}' x-data="{ entity: JSON.parse($el.dataset.entity) }">
            {% if entity.Category.CustomPanelSummary %}{% process_shortcodes entity.Category.CustomPanelSummary entity %}{% else %}{% process_shortcodes entity.Category.CustomSummary entity %}{% endif %}
        </div>
        {% endcard_entity %}
        {% endif %}
        {% endwith %}
    </div>
    <div class="relation-row__controls">
        <a class="relation-row__action" href="/relation?id={{ row.Subject.ID }}">Details<span class="sr-only"> relation: {{ row.Sentence }}</span></a>
        {% if canEdit %}
        <a class="relation-row__action" href="/relation/edit?id={{ row.Subject.ID }}&redirect=%2Fgroup%3Fid%3D{{ group.ID }}%23relation-{{ row.Subject.ID }}">Edit<span class="sr-only"> relation: {{ row.Sentence }}</span></a>
        {% with deleteAction="/v1/relation/delete?Id="|add:row.Subject.ID|add:"&redirect=%2Fgroup%3Fid%3D"|add:group.ID|add:"%23relations" deleteLabel="Delete relation: "|add:row.Sentence %}
        {% include "/partials/form/deleteButton.tpl" with action=deleteAction ariaLabel=deleteLabel confirmMessage=row.DeleteConfirm confirmLiteral=true quiet=true small=true %}
        {% endwith %}
        {% endif %}
    </div>
</li>
