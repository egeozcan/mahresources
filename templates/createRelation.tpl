{% extends "/layouts/base.tpl" %}

{% block body %}
{% with canEdit=(not authEnabled or currentUser.CanEditorWrite) %}
<form class="space-y-8" method="post" action="{{ formAction }}">
    <input type="hidden" name="RelationSideFrom" value="0" >
    <input type="hidden" name="RelationSideTo" value="1" >
    {% if relation.ID > 0 %}
    <input type="hidden" value="{{ relation.ID }}" name="ID">
    {% endif %}
    <div class="space-y-8 sm:space-y-5">
        {% if relation.ID > 0 %}
        {# Type and groups are fixed once a relation exists: say what is being edited. #}
        <div class="relation-form-context space-y-2">
            <p class="text-sm">{% include "/partials/relationLine.tpl" with from=relation.FromGroup to=relation.ToGroup type=relation.RelationType typeLink=true %}</p>
            <p class="text-sm text-stone-600">Type and groups can't be changed. To relate different groups, delete this relation and create a new one.</p>
            {% if reverse %}
            <p class="text-sm text-stone-600 relation-form-reverse wrap-anywhere">This edits "{{ relation.FromGroup.Name|default:"unknown group" }} {{ relation.RelationType.Name|default:"unknown type" }} {{ relation.ToGroup.Name|default:"unknown group" }}". Its reverse row, "{{ relation.ToGroup.Name|default:"unknown group" }} {{ reverse.RelationType.Name|default:"unknown type" }} {{ relation.FromGroup.Name|default:"unknown group" }}", keeps its own name and description.{% if canEdit %} <a class="text-amber-700 hover:text-amber-900 underline" href="/relation/edit?id={{ reverse.ID }}{% if queryValues.redirect.0 and cancelUrl == queryValues.redirect.0 %}&redirect={{ cancelUrl|urlencode }}{% endif %}">Edit reverse</a>{% endif %}</p>
            {% endif %}
        </div>
        {% else %}
        {% if uncategorisedGroups %}
        <p class="relation-form-notice wrap-anywhere text-sm text-stone-800 bg-amber-50 border border-amber-300 rounded px-3 py-2">{% for g in uncategorisedGroups %}{{ g.Name }} has no category, so no relation type fits it. {% endfor %}{% if canEdit %}{% for g in uncategorisedGroups %}<a class="text-amber-800 hover:text-amber-900 underline font-medium" href="/group/edit?id={{ g.ID }}">Edit {{ g.Name }}</a>{% if not forloop.Last %} {% endif %}{% endfor %}{% else %}Ask an editor to set one.{% endif %}</p>
        {% endif %}
        <div class="mt-6 sm:mt-5 space-y-6 sm:space-y-5">
            <div class="mt-1 sm:mt-0 sm:col-span-2">
                <div>
                    {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true elName='FromGroupId' title='From Group' placeholder='Choose the From group' selectedItems=fromGroup min=1 max=1 parameters="selectorFormParameters({ RelationTypeId: 'GroupRelationTypeId', RelationSide: 'RelationSideFrom' }, $el)" id=getNextId("autocompleter") %}
                </div>
                <div>
                    {% include "/partials/form/autocompleter.tpl" with profile='single' entity='relationType' elName='GroupRelationTypeId' title='Type' placeholder='Choose a relation type' help="Only types that fit the chosen groups' categories are listed; a group without a category has none. A type with a reverse, like \"works at\" / \"employs\", also creates the reverse relation." selectedItems=relationType min=1 max=1 parameters="selectorFormParameters({ ForFromGroup: 'FromGroupId', ForToGroup: 'ToGroupId' }, $el)" id=getNextId("autocompleter") %}
                </div>
                <div>
                    {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true elName='ToGroupId' title='To Group' placeholder='Choose the To group' selectedItems=toGroup min=1 max=1 parameters="selectorFormParameters({ RelationTypeId: 'GroupRelationTypeId', RelationSide: 'RelationSideTo' }, $el)" id=getNextId("autocompleter") %}
                </div>
            </div>
        </div>
        {% endif %}
        {% include "/partials/form/createFormTextInput.tpl" with title="Name" name="name" value=relation.Name %}
        {% include "/partials/form/createFormMarkdownInput.tpl" with title="Description" name="Description" value=relation.Description previewUrl="/v1/relation/previewDescription" previewId=relation.ID %}
    </div>

    {% include "/partials/form/createFormSubmit.tpl" %}
</form>
{% endwith %}
{% endblock %}
