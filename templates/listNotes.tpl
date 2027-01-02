{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css notes %}{% endblock %}

{% block prebody %}
    {% include "/partials/boxSelect.tpl" with options=displayOptions %}
    {% include "/partials/bulkEditorNote.tpl" %}
{% endblock %}

{% block body %}
    {% include "/partials/timelineBucketNotice.tpl" %}
    {% include "/partials/calendarDayNotice.tpl" %}
    {% include "/partials/customListHeader.tpl" %}
    {% include "/partials/mrqlBar.tpl" with entity="note" %}
    {% plugin_slot "note_list_before" %}
    <section class="list-container"{% if owners && owners|length == 1 %} data-paste-context='{"type":"group","id":{{ owners.0.ID }},"name":"{{ owners.0.Name|escapejs }}"}'{% endif %}>
    {% for entity in notes %}
        {% include "/partials/note.tpl" with selectable=true %}
    {% empty %}
        {% include "/partials/listEmpty.tpl" with label="notes" createUrl="/note/new" %}
    {% endfor %}
    </section>
    {% plugin_slot "note_list_after" %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}

{% block sidebar %}
    <form class="flex gap-2 items-start flex-col w-full" aria-label="Filter notes">
        {% include "/partials/form/timelineBucketInputs.tpl" %}
        {% include "/partials/form/calendarInputs.tpl" %}
        <div class="filter-controls-scroll">
        {% if parsedQuery.MRQL %}<input type="hidden" name="mrql" value="{{ parsedQuery.MRQL }}">{% endif %}
        {% if popularTags %}
        <div class="sidebar-group">
            {% include "/partials/sideTitle.tpl" with title="Tags" %}
            <div class="tags mb-2 gap-1 flex flex-wrap" x-data="{ activeFilterTags: [] }" @mrql-tags-change.window="activeFilterTags = $event.detail.names || []">
                {% for tag in popularTags %}
                <a class="no-underline" data-filter-tag-name="{{ tag.Name }}" data-filter-tag-id="{{ tag.Id }}" href='{{ withQuery("tags", stringId(tag.Id), true) }}'>
                    {% include "partials/tag.tpl" with name=tag.Name count=tag.Count active=hasQuery("tags", stringId(tag.Id)) reactiveActive=true %}
                </a>
                {% endfor %}
            </div>
        </div>
        {% endif %}
        <div class="sidebar-group">
            {% include "/partials/sideTitle.tpl" with title="Sort" %}
            {% include "/partials/form/multiSortInput.tpl" with name='SortBy' values=sortValues %}
        </div>
        <div class="sidebar-group">
            {% include "/partials/sideTitle.tpl" with title="Filter" %}
            {% include "/partials/form/textInput.tpl" with name='Name' label='Name' value=queryValues.Name.0 %}
            {% include "/partials/form/textInput.tpl" with name='Description' label='Text' value=queryValues.Description.0 %}
            {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='tag' usage='note' elName='tags' title='Tags' selectedItems=tags id=getNextId("autocompleter") %}
            {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='group' categoryDecoration=true elName='groups' title='Groups' selectedItems=groups id=getNextId("autocompleter") %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true max=1 elName='ownerId' title='Owner' selectedItems=owners id=getNextId("autocompleter") %}
            {% include "/partials/form/autocompleter.tpl" with profile='single' entity='noteType' elName='NoteTypeId' title='Note Type' selectedItems=noteTypes max=1 id=getNextId("autocompleter") %}
            {% include "/partials/form/schemaSearchFields.tpl" with elName='NoteTypeId' existingMetaQuery=parsedQuery.MetaQuery initialCategories=noteTypes id=getNextId("schemaSearch") %}
            {% include "/partials/form/freeFields.tpl" with name="MetaQuery" url='/v1/notes/meta/keys' fields=parsedQuery.MetaQuery id=getNextId("freeField") %}
            {% include "/partials/form/dateInput.tpl" with name='StartDateBefore' label='Start Date Before' value=queryValues.StartDateBefore.0 %}
            {% include "/partials/form/dateInput.tpl" with name='StartDateAfter' label='Start Date After' value=queryValues.StartDateAfter.0 %}
            {% include "/partials/form/dateInput.tpl" with name='EndDateBefore' label='End Date Before' value=queryValues.EndDateBefore.0 %}
            {% include "/partials/form/dateInput.tpl" with name='EndDateAfter' label='End Date After' value=queryValues.EndDateAfter.0 %}
            {# Shared is tri-state: Shared=false lists only unshared notes, which this checkbox cannot show (#240). The MRQL bar folds the clause into its query; the input has no name, so it is never a form value. #}
            {% if parsedQuery.Shared == false %}<input type="hidden" data-mrql-clause="shared = false">{% endif %}
            {% include "/partials/form/checkboxInput.tpl" with name='Shared' label='Shared Only' value=parsedQuery.Shared id=getNextId("Shared") %}
            {% include "/partials/form/checkboxInput.tpl" with name='HasSchemaConflict' label='Has Schema Conflict' value=parsedQuery.HasSchemaConflict id=getNextId("HasSchemaConflict") %}
        </div>
        </div>
        {% include "/partials/form/searchButton.tpl" %}
    </form>
{% endblock %}
