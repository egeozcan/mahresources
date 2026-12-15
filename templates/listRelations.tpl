{% extends "/layouts/base.tpl" %}

{% block body %}
    <div class="items-container">
        {% if relations %}
        {% with rows=relations|relationListRows:reverses canEdit=(not authEnabled or currentUser.CanEditorWrite) back=returnUrl|urlencode %}
        {% if reverses %}<p class="relation-list-note text-sm text-stone-600 mb-3">A relation and its reverse are listed as separate rows when both match the current filters.</p>{% endif %}
        <ul class="relation-list" role="list">
            {% for row in rows %}
            <li class="relation-row relation-card">
                <div class="relation-row__main">
                    {% include "/partials/relationLine.tpl" with from=row.Subject.FromGroup to=row.Subject.ToGroup type=row.Subject.RelationType endpointLinks=true typeLink=true %}
                    {# The Name (a link) sits outside the clamp; only the noninteractive description preview is clamped. Separators follow the stripped description, so a comment-only one leaves no " · ". #}
                    {% with visibleDescription=row.Subject.Description|strip_template_comments %}
                    {% if row.Subject.Name or visibleDescription|wordcount %}
                    <div class="relation-row__text">{% if row.Subject.Name %}<a class="relation-row__name font-semibold text-amber-800 hover:text-amber-900 underline" href="/relation?id={{ row.Subject.ID }}">{{ row.Subject.Name }}</a>{% endif %}{% if visibleDescription|wordcount %}<div class="relation-row__desc">{% if row.Subject.Name %}<span x-data x-cloak x-show="$store.savedSetting.localSettings.showDescriptions ?? true" aria-hidden="true"> · </span>{% endif %}{% include "/partials/description.tpl" with description=row.Subject.Description descriptionEntity=row.Subject preview=true %}</div>{% endif %}</div>
                    {% endif %}
                    {% endwith %}
                    {% if row.Reverse %}
                    {% include "/partials/relationPairedLine.tpl" %}
                    {% endif %}
                </div>
                <div class="relation-row__controls">
                    <a class="relation-row__action" href="/relation?id={{ row.Subject.ID }}">Details<span class="sr-only"> relation: {{ row.Sentence }}</span></a>
                    {% if canEdit %}
                    <a class="relation-row__action" href="/relation/edit?id={{ row.Subject.ID }}&redirect={{ back }}">Edit<span class="sr-only"> relation: {{ row.Sentence }}</span></a>
                    {% with deleteAction="/v1/relation/delete?Id="|add:stringId(row.Subject.ID)|add:"&redirect="|add:back deleteLabel="Delete relation: "|add:row.Sentence %}
                    {% include "/partials/form/deleteButton.tpl" with action=deleteAction ariaLabel=deleteLabel confirmMessage=row.DeleteConfirm confirmLiteral=true quiet=true small=true %}
                    {% endwith %}
                    {% endif %}
                </div>
            </li>
            {% empty %}
            {# Unreachable: the if around this list shows listEmpty.tpl when there are no rows. #}
            {% endfor %}
        </ul>
        {% endwith %}
        {% else %}
            {% include "/partials/listEmpty.tpl" with label="relations" createUrl="/relation/new" %}
        {% endif %}
    </div>
{% endblock %}

{% block sidebar %}
    <div class="sidebar-group">
        {% include "/partials/sideTitle.tpl" with title="Filter" %}
        <form class="flex gap-2 items-start flex-col w-full" aria-label="Filter relations">
            <div class="filter-controls-scroll">
            {% include "/partials/form/textInput.tpl" with name='Name' label='Name' value=queryValues.Name.0 %}
            {% include "/partials/form/textInput.tpl" with name='Description' label='Description' value=queryValues.Description.0 %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='relationType' elName='GroupRelationTypeId' title='Type' max=1 selectedItems=fromTypes id=getNextId("autocompleter") %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true elName='FromGroupId' title='From Group' max=1 selectedItems=fromGroups id=getNextId("autocompleter") %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true elName='ToGroupId' title='To Group' max=1 selectedItems=toGroups id=getNextId("autocompleter") %}
            </div>
            {% include "/partials/form/searchButton.tpl" %}
        </form>
    </div>
{% endblock %}
