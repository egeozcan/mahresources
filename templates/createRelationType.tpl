{% extends "/layouts/base.tpl" %}

{% block body %}
<form class="space-y-8" method="post" action="/v1/relationType{% if relationType.ID %}/edit{% endif %}">
    {% if relationType.ID %}
    <input type="hidden" value="{{ relationType.ID }}" name="ID">
    <div class="relation-form-context space-y-2">
        <p class="text-sm">{% include "/partials/relationLine.tpl" with from=relationType.FromCategory to=relationType.ToCategory type=relationType kind="type" endpointLinks=true %}</p>
        {% if relationType.BackRelation %}
        <p class="text-sm text-stone-600 wrap-anywhere">Reverse type: <a class="text-amber-700 hover:text-amber-900 underline" href="/relationType?id={{ relationType.BackRelation.ID }}">{{ relationType.BackRelation.Name }}</a></p>
        {% else %}
        <p class="text-sm text-stone-600">No reverse type.</p>
        {% endif %}
        <p class="text-sm text-stone-600">Categories and the reverse type can't be changed here.</p>
    </div>
    {% endif %}

    {% if !relationType.ID %}
    {% include "/partials/form/autocompleter.tpl" with profile='single' entity='category' elName='FromCategory' title='From Category' selectedItems=category min=1 max=1 id=getNextId("autocompleter") %}
    {% endif %}
    {% include "/partials/form/createFormTextInput.tpl" with title="Name" name="name" value=relationType.Name required=true %}
    {% if !relationType.ID %}
    {% include "/partials/form/autocompleter.tpl" with profile='single' entity='category' elName='ToCategory' title='To Category' selectedItems=category min=1 max=1 id=getNextId("autocompleter") %}
    {% include "/partials/form/createFormTextInput.tpl" with title="Reverse Relation Name" name="ReverseName" description="How it reads from the To side, e.g. \"employs\" for \"works at\". The same name with the same category on both sides makes a two-way type like \"knows\". Leave empty for one-way." %}
    {% endif %}
    {% include "/partials/form/createFormMarkdownInput.tpl" with title="Description" name="Description" value=relationType.Description previewUrl="/v1/relationType/previewDescription" previewId=relationType.ID %}
    {% include "/partials/form/createFormSubmit.tpl" %}

</form>
{% endblock %}
