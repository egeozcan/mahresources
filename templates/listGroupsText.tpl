{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css groups %}{% endblock %}

{% block prebody %}
    {% include "/partials/boxSelect.tpl" with options=displayOptions %}
    {% include "/partials/bulkEditorGroup.tpl" %}
{% endblock %}

{% block body %}
    {% include "/partials/timelineBucketNotice.tpl" %}
    {% include "/partials/calendarDayNotice.tpl" %}
    {% include "/partials/customListHeader.tpl" %}
    {% include "/partials/mrqlBar.tpl" with entity="group" %}
    <div class="flex flex-col gap-4 items-container">
        {% for entity in groups %}
            {% include "/partials/group.tpl" with selectable=true fullText=true %}
        {% empty %}
            {% include "/partials/listEmpty.tpl" with label="groups" createUrl="/group/new" %}
        {% endfor %}
    </div>
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}


{% block sidebar %}
    <form class="flex gap-2 items-start flex-col w-full" aria-label="Filter groups">
        {% include "/partials/form/timelineBucketInputs.tpl" %}
        {% include "/partials/form/calendarInputs.tpl" %}
        <div class="filter-controls-scroll">
        {% if parsedQuery.MRQL %}<input type="hidden" name="mrql" value="{{ parsedQuery.MRQL }}">{% endif %}
        {% include "/partials/sideTitle.tpl" with title="Sort" %}
        {% include "/partials/form/multiSortInput.tpl" with name='SortBy' values=sortValues %}
        {% include "/partials/sideTitle.tpl" with title="Filter" %}
        {% include "/partials/form/textInput.tpl" with name='Name' label='Name' value=queryValues.Name.0 %}
        {% include "/partials/form/checkboxInput.tpl" with name='SearchParentsForName' label='Search Parents For Name' value=parsedQuery.SearchParentsForName id=getNextId("SearchParentsForName") %}
        {% include "/partials/form/checkboxInput.tpl" with name='SearchChildrenForName' label='Search Children For Name' value=parsedQuery.SearchChildrenForName id=getNextId("SearchChildrenForName") %}
        {% include "/partials/form/textInput.tpl" with name='Description' label='Description' value=queryValues.Description.0 %}
        {% include "/partials/form/textInput.tpl" with name='URL' label='URL' value=queryValues.URL.0 %}

        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='tag' usage='group' elName='tags' title='Tags' selectedItems=tags id=getNextId("autocompleter") %}
        {% include "/partials/form/checkboxInput.tpl" with name='SearchParentsForTags' label='Search Parents For Tags' value=parsedQuery.SearchParentsForTags id=getNextId("SearchParentsForTags") %}
        {% include "/partials/form/checkboxInput.tpl" with name='SearchChildrenForTags' label='Search Children For Tags' value=parsedQuery.SearchChildrenForTags id=getNextId("SearchChildrenForTags") %}

        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='category' elName='categories' title='Categories' selectedItems=categories id=getNextId("autocompleter") %}
        {% include "/partials/form/schemaSearchFields.tpl" with elName='categories' existingMetaQuery=parsedQuery.MetaQuery initialCategories=categories id=getNextId("schemaSearch") %}
        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='note' elName='notes' title='Notes' selectedItems=notes id=getNextId("autocompleter") %}
        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='resource' elName='resources' title='Resources' selectedItems=resources id=getNextId("autocompleter") %}
        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='group' categoryDecoration=true elName='groups' title='Groups' selectedItems=groupsSelection id=getNextId("autocompleter") %}
        {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true max=1 elName='ownerId' title='Owner' selectedItems=owners id=getNextId("autocompleter") %}
        {% include "/partials/form/freeFields.tpl" with name="MetaQuery" url='/v1/groups/meta/keys' fields=parsedQuery.MetaQuery id=getNextId("freeField") %}
        {% include "/partials/form/dateInput.tpl" with name='CreatedBefore' label='Created Before' value=queryValues.CreatedBefore.0 %}
        {% include "/partials/form/dateInput.tpl" with name='CreatedAfter' label='Created After' value=queryValues.CreatedAfter.0 %}
        </div>
        {% include "/partials/form/searchButton.tpl" %}
    </form>
{% endblock %}
