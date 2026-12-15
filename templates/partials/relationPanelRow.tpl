{# One relation row in the group page's panel. Every control targets row.Subject (R2). Needs `row`, `dir`, `group`, `canEdit`. #}
<li id="relation-{{ row.Subject.ID }}" class="relation-row" tabindex="-1">
    <div class="relation-row__main">
        {% if dir == "outgoing" %}
        {% include "/partials/relationLine.tpl" with from=group to=row.Other type=row.Subject.RelationType self="from" endpointLinks=true %}
        {% else %}
        {% include "/partials/relationLine.tpl" with from=row.Other to=group type=row.Subject.RelationType self="to" endpointLinks=true %}
        {% endif %}
        {% with visibleDescription=row.Subject.Description|strip_template_comments %}
        {% if row.Subject.Name or visibleDescription|wordcount %}
        <div class="relation-row__text">{% if row.Subject.Name %}<strong class="relation-row__name">{{ row.Subject.Name }}</strong>{% endif %}{% if visibleDescription|wordcount %}<div class="relation-row__desc">{% if row.Subject.Name %}<span x-data x-cloak x-show="$store.savedSetting.localSettings.showDescriptions ?? true" aria-hidden="true"> · </span>{% endif %}{% include "/partials/description.tpl" with description=row.Subject.Description descriptionEntity=row.Subject preview=true %}</div>{% endif %}</div>
        {% endif %}
        {% endwith %}
        {% if row.Reverse %}
        {% include "/partials/relationPairedLine.tpl" %}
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
        {% with deleteAction="/v1/relation/delete?Id="|add:stringId(row.Subject.ID)|add:"&redirect=%2Fgroup%3Fid%3D"|add:stringId(group.ID)|add:"%23relations" deleteLabel="Delete relation: "|add:row.Sentence %}
        {% include "/partials/form/deleteButton.tpl" with action=deleteAction ariaLabel=deleteLabel confirmMessage=row.DeleteConfirm confirmLiteral=true quiet=true small=true %}
        {% endwith %}
        {% endif %}
    </div>
</li>
