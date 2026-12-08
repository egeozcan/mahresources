{% extends "/layouts/base.tpl" %}

{% block body %}
    <div class="list-container">
        {% for relationType in relationTypes %}
            <article class="card relation-type-card">
                <h2 class="card-title card-title--simple">
                    {% include "/partials/relationLine.tpl" with from=relationType.FromCategory to=relationType.ToCategory type=relationType kind="type" typeLink=true %}
                </h2>
                {% if relationType.BackRelation %}<p class="relation-type-card__reverse wrap-anywhere text-sm text-stone-600">reverse: {{ relationType.BackRelation.Name }}</p>{% endif %}
                {% if relationType.Description %}
                <div class="card-description">
                    {% include "/partials/description.tpl" with description=relationType.Description preview=true %}
                </div>
                {% endif %}
            </article>
        {% empty %}
            {% include "/partials/listEmpty.tpl" with label="relation types" createUrl="/relationType/new" %}
        {% endfor %}
    </div>
{% endblock %}

{% block sidebar %}
    <div class="sidebar-group">
        {% include "/partials/sideTitle.tpl" with title="Filter" %}
        <form class="flex gap-2 items-start flex-col w-full" aria-label="Filter relation types">
            <div class="filter-controls-scroll">
            {% include "/partials/form/textInput.tpl" with name='Name' label='Name' value=queryValues.Name.0 %}
            {% include "/partials/form/textInput.tpl" with name='Description' label='Description' value=queryValues.Description.0 %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='category' elName='FromCategory' title='From Category' max=1 selectedItems=fromCategories id=getNextId("autocompleter") %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='category' elName='ToCategory' title='To Category' max=1 selectedItems=toCategories id=getNextId("autocompleter") %}
            </div>
            {% include "/partials/form/searchButton.tpl" %}
        </form>
    </div>
{% endblock %}
