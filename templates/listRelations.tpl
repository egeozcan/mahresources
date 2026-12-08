{% extends "/layouts/base.tpl" %}

{% block body %}
    <div class="items-container">
        {% if relations %}
        {% with rows=relations|relationListRows:reverses canEdit=(not authEnabled or currentUser.CanEditorWrite) back=url|urlencode %}
        {% if reverses %}<p class="relation-list-note text-sm text-stone-600 mb-3">A relation and its reverse are listed as separate rows when both match the current filters.</p>{% endif %}
        <ul class="relation-list" role="list">
            {% for row in rows %}
            <li class="relation-row relation-card">
                <div class="relation-row__main">
                    {% include "/partials/relationLine.tpl" with from=row.Subject.FromGroup to=row.Subject.ToGroup type=row.Subject.RelationType endpointLinks=true typeLink=true %}
                    {% if row.Subject.Name or row.Subject.Description %}
                    <div class="relation-row__text">{% if row.Subject.Name %}<a class="font-semibold text-amber-800 hover:text-amber-900 underline" href="/relation?id={{ row.Subject.ID }}">{{ row.Subject.Name }}</a>{% endif %}{% if row.Subject.Name and row.Subject.Description %}<span x-data x-show="$store.savedSetting.localSettings.showDescriptions ?? true" aria-hidden="true"> · </span>{% endif %}{% if row.Subject.Description %}{% include "/partials/description.tpl" with description=row.Subject.Description descriptionEntity=row.Subject preview=true %}{% endif %}</div>
                    {% endif %}
                    {% if row.Reverse %}
                    <div class="relation-row__paired" x-data>
                        {% if row.ReverseHasText %}<a href="/relation?id={{ row.Reverse.ID }}">paired with: {{ row.Reverse.RelationType.Name }}<span class="sr-only">, {{ row.ReverseSentence }}</span></a>{% else %}paired with: {{ row.Reverse.RelationType.Name }}{% endif %}
                        {% if row.ReverseHasText %}<span class="relation-row__reverse-text" data-title-name="{{ row.Reverse.Name }}" data-title-full="{{ row.Reverse.Name }}{% if row.Reverse.Name %}: {% endif %}{{ row.Reverse.Description|strip_template_comments }}" :title="($store.savedSetting.localSettings.showDescriptions ?? true) ? $el.dataset.titleFull : $el.dataset.titleName">{% if row.Reverse.Name %}&ldquo;{{ row.Reverse.Name }}&rdquo;{% endif %}<span x-show="$store.savedSetting.localSettings.showDescriptions ?? true">{% if row.Reverse.Name %} {% endif %}{{ row.Reverse.Description|strip_template_comments }}</span></span>{% endif %}
                    </div>
                    {% endif %}
                </div>
                <div class="relation-row__controls">
                    <a class="relation-row__action" href="/relation?id={{ row.Subject.ID }}">Details<span class="sr-only"> relation: {{ row.Sentence }}</span></a>
                    {% if canEdit %}
                    <a class="relation-row__action" href="/relation/edit?id={{ row.Subject.ID }}&redirect={{ back }}">Edit<span class="sr-only"> relation: {{ row.Sentence }}</span></a>
                    {% with deleteAction="/v1/relation/delete?Id="|add:row.Subject.ID|add:"&redirect="|add:back deleteLabel="Delete relation: "|add:row.Sentence %}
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
