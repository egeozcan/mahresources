{% extends "/layouts/base.tpl" %}

{% block body %}

    {# The relation read aloud: the h1 (title.tpl) is the Name, or "Relation from X to Y" for an unnamed one, and does not carry the type or the links. #}
    <h2 class="relation-sentence{% if not relation.Name %} relation-sentence--quiet{% endif %}">
        {% include "/partials/relationLine.tpl" with from=relation.FromGroup to=relation.ToGroup type=relation.RelationType endpointLinks=true typeLink=true %}
    </h2>
    {% include "/partials/description.tpl" with description=relation.Description descriptionEntity=relation descriptionEditUrl="/v1/relation/editDescription" descriptionEditId=relation.ID %}

    <div class="detail-panel">
        <div class="detail-panel-body">
            <div class="flex flex-wrap gap-4 items-start">
                <div class="flex-1 min-w-[200px]">
                    <h3 class="sidebar-group-title">From Group</h3>
                    {% include "partials/group.tpl" with entity=groupFrom relation=relation noRelationBadge=true cardHeadingLevel=4 noDescription=true noRelDescription=true noTag=true tagBaseUrl="/groups" %}
                </div>
                <div class="flex-1 min-w-[200px]">
                    <h3 class="sidebar-group-title">To Group</h3>
                    {% include "partials/group.tpl" with entity=groupTo relation=relation noRelationBadge=true cardHeadingLevel=4 reverse=true noDescription=true noRelDescription=true noTag=true tagBaseUrl="/groups" %}
                </div>
            </div>
        </div>
    </div>

{% endblock %}

{% block sidebar %}
    <div class="sidebar-group">
        {% include "/partials/sideTitle.tpl" with title="Type" %}
        {% if relation.RelationType %}
        <p class="mb-1 wrap-anywhere"><a class="card-badge card-badge--relation" href="/relationType?id={{ relation.RelationType.ID }}">{{ relation.RelationType.Name }}</a></p>
        <p class="text-sm text-stone-700 wrap-anywhere">{% if relation.RelationType.FromCategory %}{{ relation.RelationType.FromCategory.Name }}{% else %}(no category){% endif %} <span class="sr-only">to</span><span aria-hidden="true">&rarr;</span> {% if relation.RelationType.ToCategory %}{{ relation.RelationType.ToCategory.Name }}{% else %}(no category){% endif %}</p>
        {% else %}
        <p class="text-sm text-stone-600">(missing type)</p>
        {% endif %}
    </div>
    {% if relation.RelationType.BackRelationId %}
    <div class="sidebar-group">
        {% include "/partials/sideTitle.tpl" with title="Reverse row" %}
        {% if reverse %}
        <div class="text-sm mb-2">
            {% include "/partials/relationLine.tpl" with from=relation.ToGroup to=relation.FromGroup type=reverse.RelationType typeLink=true %}
        </div>
        <p class="text-sm mb-1"><a class="text-amber-700 hover:text-amber-900 underline" href="/relation?id={{ reverse.ID }}">Open reverse relation</a></p>
        <p class="text-sm text-stone-600">Deleted with this relation.</p>
        {% else %}
        <p class="text-sm text-stone-600">This relation has no reverse row.</p>
        {% endif %}
    </div>
    {% endif %}
{% endblock %}
