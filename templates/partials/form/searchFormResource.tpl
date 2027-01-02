<form class="flex gap-2 items-start flex-col w-full" aria-label="Filter resources">
    {% include "/partials/form/timelineBucketInputs.tpl" %}
    {% include "/partials/form/calendarInputs.tpl" %}
    <div class="filter-controls-scroll">
    {# Preserve the package 5 MRQL filter bar value when refining sidebar filters. #}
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
        {% include "/partials/form/textInput.tpl" with name='NamePrefix' label='Name Prefix' value=parsedQuery.NamePrefix %}
        {% include "/partials/form/textInput.tpl" with name='Description' label='Description' value=queryValues.Description.0 %}
        {% include "/partials/form/textInput.tpl" with name='OriginalName' label='Original Name' value=queryValues.OriginalName.0 %}
        {% include "/partials/form/textInput.tpl" with name='Hash' label='Hash' value=queryValues.Hash.0 %}
        {% include "/partials/form/textInput.tpl" with name='ContentType' label='Content Type' value=queryValues.ContentType.0 %}
        {% include "/partials/form/textInput.tpl" with name='OriginalLocation' label='Original Location' value=queryValues.OriginalLocation.0 %}
        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='tag' usage='resource' elName='tags' title='Tags' selectedItems=tags id=getNextId("autocompleter") %}
        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='note' elName='notes' title='Notes' selectedItems=notes id=getNextId("autocompleter") %}
        {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='group' categoryDecoration=true elName='groups' title='Groups' selectedItems=groups id=getNextId("autocompleter") %}
        {% include "/partials/form/autocompleter.tpl" with profile='single' entity='group' categoryDecoration=true max=1 elName='ownerId' title='Owner' selectedItems=owner id=getNextId("autocompleter") %}
        {% include "/partials/form/checkboxInput.tpl" with name='IncludeSubgroups' label='Include subgroups' value=parsedQuery.IncludeSubgroups id=getNextId("IncludeSubgroups") %}
        {% include "/partials/form/autocompleter.tpl" with profile='single' entity='resourceCategory' max=1 elName='ResourceCategoryId' title='Resource Category' selectedItems=selectedResourceCategory id=getNextId("autocompleter") %}
        {% include "/partials/form/schemaSearchFields.tpl" with elName='ResourceCategoryId' existingMetaQuery=parsedQuery.MetaQuery initialCategories=selectedResourceCategory id=getNextId("schemaSearch") %}
        {% include "/partials/form/freeFields.tpl" with name="MetaQuery" url='/v1/resources/meta/keys' fields=parsedQuery.MetaQuery id=getNextId("freeField") %}
        {% include "/partials/form/dateInput.tpl" with name='CreatedBefore' label='Created Before' value=queryValues.CreatedBefore.0 %}
        {% include "/partials/form/dateInput.tpl" with name='CreatedAfter' label='Created After' value=queryValues.CreatedAfter.0 %}
        {% include "/partials/form/textInput.tpl" with name='MinWidth' label='Min Width' value=queryValues.MinWidth.0 %}
        {% include "/partials/form/textInput.tpl" with name='MaxWidth' label='Max Width' value=queryValues.MaxWidth.0 %}
        {% include "/partials/form/textInput.tpl" with name='MinHeight' label='Min Height' value=queryValues.MinHeight.0 %}
        {% include "/partials/form/textInput.tpl" with name='MaxHeight' label='Max Height' value=queryValues.MaxHeight.0 %}
        {% include "/partials/form/checkboxInput.tpl" with name='ShowWithSimilar' label='Show Only With Existing Similar Images' value=parsedQuery.ShowWithSimilar id=getNextId("ShowWithSimilar") %}
        {% include "/partials/form/checkboxInput.tpl" with name='Untagged' label='Only Untagged' value=parsedQuery.Untagged id=getNextId("Untagged") %}
        {% include "/partials/form/checkboxInput.tpl" with name='HasSchemaConflict' label='Has Schema Conflict' value=parsedQuery.HasSchemaConflict id=getNextId("HasSchemaConflict") %}
    </div>
    </div>
    {% include "/partials/form/searchButton.tpl" %}
</form>
