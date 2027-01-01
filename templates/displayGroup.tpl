{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css group %}{% endblock %}

{% block body %}
    {% plugin_slot "group_detail_before" %}
    <div x-data="{ entity: {{ group|json }} }" data-paste-context='{"type":"group","id":{{ group.ID }},"name":"{{ group.Name|escapejs }}"}'>
        {% process_shortcodes group.Category.CustomHeader group %}
    </div>

    {% with editUrl="/group/edit?id="|add:stringId(group.ID) %}
    {% include "/partials/entitySchemaConflictBanner.tpl" with conflictEditUrl=editUrl %}
    {% endwith %}

    {% if sc.Description %}
    {% include "/partials/description.tpl" with description=group.Description descriptionEntity=group customDescription=group.Category.CustomDetailDescription descriptionEditUrl="/v1/group/editDescription" descriptionEditId=group.ID %}
    {% endif %}

    {% if sc.MetaSchemaDisplay %}
    {% if group.Category.MetaSchema && group.Meta %}
    <schema-editor mode="display"
        schema='{{ group.Category.MetaSchema }}'
        value='{{ group.Meta|json }}'
        name="{{ group.Category.Name }}"
        entity-type="group"
        entity-id="{{ group.ID }}">
    </schema-editor>
    {% endif %}
    {% endif %}

    {% include "/partials/entitySlot.tpl" with slot=group.Category.CustomDetailBody slotEntity=group slotClass="custom-detail-body mb-6" %}

    {% if sc.Statistics.State != "off" and (group.Category.CustomStatistics|wordcount or groupStats) %}
    <details id="statistics" class="detail-collapsible mb-6" {% if sc.Statistics.State == "open" %}open{% elif sc.Statistics.State == "collapsed" %}{% elif group.Category.CustomStatistics|wordcount or (groupStats and groupStats.HasAny) %}open{% endif %}>
        <summary>Statistics</summary>
        <div class="detail-panel-body">
            {% if group.Category.CustomStatistics|wordcount %}
            {% include "/partials/entitySlot.tpl" with slot=group.Category.CustomStatistics slotEntity=group slotClass="custom-statistics" %}
            {% else %}
            {% include "/partials/groupStatistics.tpl" %}
            {% endif %}
        </div>
    </details>
    {% endif %}

    {# CustomOwnEntities counts as own content: it is what the section will render, so it drives the auto-open here and suppresses Related Entities' auto-open below, exactly as real owned entities do. #}
    {% with hasOwn=(group.OwnNotes || group.OwnGroups || group.OwnResources || group.Category.CustomOwnEntities) %}

    {% if sc.OwnEntities.State != "off" %}
    <details class="detail-collapsible mb-6" {% if sc.OwnEntities.State == "open" %}open{% elif sc.OwnEntities.State == "collapsed" %}{% elif hasOwn %}open{% endif %}>
        <summary>Own Entities</summary>
        <div class="detail-panel-body">
            {# CustomOwnEntities replaces the built-in card grids wholesale when set; the per-collection SectionConfig toggles below only govern the built-in body. #}
            {% if group.Category.CustomOwnEntities %}
            <div x-data="{ entity: {{ group|json }} }">
                {% process_shortcodes group.Category.CustomOwnEntities group %}
            </div>
            {% else %}
            {% if sc.OwnEntities.OwnNotes %}
            {% include "/partials/seeAll.tpl" with entities=group.OwnNotes subtitle="Notes" formAction="/notes" addAction="/note/new" formID=group.ID formParamName="ownerId" templateName="note" %}
            {% endif %}
            {% if sc.OwnEntities.OwnGroups %}
            {% include "/partials/seeAll.tpl" with entities=group.OwnGroups subtitle="Sub-Groups" formAction="/groups" addAction="/group/new" formID=group.ID formParamName="ownerId" templateName="group" %}
            {% endif %}
            {% if sc.OwnEntities.OwnResources %}
            {% include "/partials/seeAll.tpl" with entities=group.OwnResources subtitle="Resources" formAction="/resources" addAction="/resource/new" formID=group.ID formParamName="ownerId" templateName="resource" showUntaggedLink=true showReductionLink=true %}
            {% endif %}
            {% endif %}
        </div>
    </details>
    {% endif %}

    {% if sc.RelatedEntities.State != "off" %}
    {# A set CustomRelatedEntities is content of its own, so in the default state the section opens for it as Own Entities does for CustomOwnEntities. #}
    <details class="detail-collapsible mb-6" {% if sc.RelatedEntities.State == "open" %}open{% elif sc.RelatedEntities.State == "collapsed" %}{% elif !hasOwn || group.Category.CustomRelatedEntities|wordcount %}open{% endif %}>
        <summary>Related Entities</summary>
        <div class="detail-panel-body">
            {% if group.Category.CustomRelatedEntities|wordcount %}
            {% include "/partials/entitySlot.tpl" with slot=group.Category.CustomRelatedEntities slotEntity=group slotClass="custom-related-entities" %}
            {% else %}
            {% if sc.RelatedEntities.RelatedGroups %}
            {% include "/partials/seeAll.tpl" with entities=group.RelatedGroups subtitle="Related Groups" formAction="/groups" addAction="/group/new" formID=group.ID formParamName="groups" templateName="group" %}
            {% endif %}
            {% if sc.RelatedEntities.RelatedResources %}
            {% include "/partials/seeAll.tpl" with entities=group.RelatedResources subtitle="Related Resources" formAction="/resources" addAction="/resource/new" formID=group.ID formParamName="groups" addFormSecondParamName="ownerid" addFormSecondParamValue=group.OwnerId templateName="resource" %}
            {% endif %}
            {% if sc.RelatedEntities.RelatedNotes %}
            {% include "/partials/seeAll.tpl" with entities=group.RelatedNotes subtitle="Related Notes" formAction="/notes" addAction="/note/new" formID=group.ID formParamName="groups" templateName="note" %}
            {% endif %}
            {% endif %}
        </div>
    </details>
    {% endif %}

    {% endwith %}

    {% if sc.Relations.State != "off" %}
    {% include "/partials/groupRelations.tpl" %}
    {% endif %}
    {# CustomDetailFooter: the per-group counterpart of the group_detail_after plugin slot below it. Entity-bound, so [meta]/[property] resolve against this group. #}
    <div x-data="{ entity: {{ group|json }} }">
        {% process_shortcodes group.Category.CustomDetailFooter group %}
    </div>
    {% plugin_slot "group_detail_after" %}
{% endblock %}

{% block sidebar %}
    {% comment %}KAN-6: Unescaped CustomSidebar HTML is by design. Mahresources is a personal information
    management application designed to run on private/internal networks with no authentication
    layer. All users are trusted, and CustomSidebar is an intentional extension point for
    admin-authored HTML templates.{% endcomment %}
    <div class="sidebar-group">
        <div x-data="{ entity: {{ group|json }} }">
            {% process_shortcodes group.Category.CustomSidebar group %}
        </div>
        {% if sc.Owner %}{% if group.Owner %}{% include "/partials/ownerDisplay.tpl" with owner=group.Owner %}{% endif %}{% endif %}
        {% if sc.TreeLink %}<a href="/group/tree?containing={{ group.ID }}" class="block text-sm text-amber-700 hover:text-amber-900 mb-2">Show in Tree</a>{% endif %}
    </div>

    {% if sc.Tags %}
    <div class="sidebar-group">
        {% include "/partials/tagList.tpl" with tags=group.Tags addTagUrl='/v1/groups/addTags' removeTagUrl='/v1/groups/removeTags' id=group.ID usage='group' %}
    </div>
    {% endif %}

    {% if sc.MetaJson %}
    <div class="sidebar-group">
        {% include "/partials/json.tpl" with jsonData=group.Meta %}
    </div>
    {% endif %}

    {% if sc.Merge %}
    <div class="sidebar-group">
        <form
            x-data="confirmAction({ message: 'Selected groups will be deleted and merged to {{ group.Name|escapejs }}. Are you sure?', requireSelection: { field: 'losers' } })"
            action="/v1/groups/merge"
            :action="'/v1/groups/merge?redirect=' + encodeURIComponent(window.location.pathname + window.location.search)"
            method="post"
            x-bind="events"
        >
            <input type="hidden" name="winner" value="{{ group.ID }}">
            <p>Merge others with this group?</p>
            {# Finding 94, same shape as the tag page: the group being merged into was      #}
            {# offered as one of the groups to merge.                                       #}
            {% include "/partials/form/autocompleter.tpl" with profile='multi' entity='group' categoryDecoration=true elName='losers' title='Groups To Merge' excludeIds=group.ID id=getNextId("autocompleter") %}
            <p x-show="!hasSelection" x-cloak id="merge-group-hint" class="mt-2 text-xs text-stone-600">Choose at least one group to merge into this one.</p>
            <div class="mt-2">{% include "/partials/form/searchButton.tpl" with text="Merge" disabledWhen="!hasSelection" describedBy="merge-group-hint" %}</div>
        </form>
    </div>
    {% endif %}

    {% if sc.Clone %}
    <div class="sidebar-group">
        <form
            x-data="confirmAction({ message: 'Clone this group and all its associations?' })"
            action="/v1/group/clone"
            method="post"
            x-bind="events"
        >
            <input type="hidden" name="Id" value="{{ group.ID }}">
            <p>Clone group?</p>
            <div class="mt-2">{% include "/partials/form/searchButton.tpl" with text="Clone" %}</div>
        </form>
    </div>
    {% endif %}

    <div class="sidebar-group">
        {% include "partials/pluginActionsSidebar.tpl" with entityId=group.ID entityType="group" %}
        {% plugin_slot "group_detail_sidebar" %}
    </div>

    {% if group.GUID %}
    <div class="sidebar-group">
        <button type="button" class="text-xs text-stone-600 break-all cursor-pointer text-left bg-transparent border-0 p-0 w-full" title="Click to copy GUID" onclick="navigator.clipboard.writeText({{ group.GUID|json }})">
            GUID: {{ group.GUID }}
        </button>
    </div>
    {% endif %}
    {% include "/partials/entitySlot.tpl" with slot=group.Category.CustomSidebarFooter slotEntity=group slotClass="sidebar-group custom-sidebar-footer" %}
{% endblock %}
