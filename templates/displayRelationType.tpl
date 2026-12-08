{% extends "/layouts/base.tpl" %}

{% block body %}

{% include "/partials/subtitle.tpl" with title=relationType.Name alternativeTitle="RelationType" %}
{% include "/partials/description.tpl" with description=relationType.Description descriptionEntity=relationType descriptionEditUrl="/v1/relationType/editDescription" descriptionEditId=relationType.ID %}

{% with canEdit=(not authEnabled or currentUser.CanEditorWrite) counted=relationCount|default_if_none:"none" %}
<div class="detail-panel relation-shape">
    <div class="detail-panel-header">
        <h3 class="detail-panel-title">Shape</h3>
    </div>
    <div class="detail-panel-body space-y-2">
        <p>{% include "/partials/relationLine.tpl" with from=relationType.FromCategory to=relationType.ToCategory type=relationType kind="type" endpointLinks=true %}</p>
        {% if relationType.BackRelation %}
        <p class="text-sm text-stone-600">Reverse type:</p>
        <p>{% include "/partials/relationLine.tpl" with from=relationType.BackRelation.FromCategory to=relationType.BackRelation.ToCategory type=relationType.BackRelation kind="type" endpointLinks=true typeLink=true %}</p>
        {% else %}
        <p class="text-sm text-stone-600">No reverse type</p>
        {% endif %}
        {% if counted != "none" %}
        <p class="relation-shape__count text-sm font-mono">{{ relationCount }} relation{{ relationCount|pluralize }}</p>
        {% if reverseRelationCount|default_if_none:"none" != "none" %}
        <p class="relation-shape__reverse-count text-sm font-mono text-stone-600">{{ reverseRelationCount }} relation{{ reverseRelationCount|pluralize }} of its reverse type</p>
        {% endif %}
        {% endif %}
        <p class="flex flex-wrap gap-x-4 gap-y-2 text-sm">
            <a class="text-amber-700 hover:text-amber-900 underline" href="/relations?GroupRelationTypeId={{ relationType.ID }}">See relations of this type<span aria-hidden="true"> &rarr;</span></a>
            {% if canEdit and relationType.FromCategory and relationType.ToCategory %}<a class="text-amber-700 hover:text-amber-900 underline" href="/relation/new?GroupRelationTypeId={{ relationType.ID }}">Add relation of this type</a>{% endif %}
        </p>
    </div>
</div>
{% endwith %}

{% endblock %}

{% block sidebar %}
{% endblock %}
