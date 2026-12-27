{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css note %}{% endblock %}

{% block body %}
    {% plugin_slot "note_detail_before" %}
    <div x-data="{ entity: {{ note|json }} }" data-paste-context='{"type":"note","id":{{ note.ID }},"ownerId":{{ note.OwnerId|default:"null" }},"name":"{{ note.Name|escapejs }}"}'>
        {% process_shortcodes note.NoteType.CustomHeader note %}
    </div>

    {% with editUrl="/note/edit?id="|add:stringId(note.ID) %}
    {% include "/partials/entitySchemaConflictBanner.tpl" with conflictEditUrl=editUrl %}
    {% endwith %}

    <div class="meta-strip">
        {% if sc.Timestamps %}
        {% if note.StartDate %}
        <div class="meta-strip-item">
            <span class="meta-strip-label">Started</span>
            <span class="meta-strip-value">{{ dereference(note.StartDate)|date:"2006-01-02 15:04" }}</span>
        </div>
        {% endif %}
        {% if note.EndDate %}
        <div class="meta-strip-item">
            <span class="meta-strip-label">Ended</span>
            <span class="meta-strip-value">{{ dereference(note.EndDate)|date:"2006-01-02 15:04" }}</span>
        </div>
        {% endif %}
        {% endif %}
        <div class="meta-strip-item">
            <a class="text-amber-700 hover:text-amber-800 text-sm font-medium" href="/note/text?id={{ note.ID }}">Wide display</a>
        </div>
    </div>

    {% if sc.Content %}
    {# Show the description unless a TEXT block already mirrors it (keeps it visible for notes that have only non-text blocks). #}
    {# A custom description template is the note type author's own layout: it stays above the sheet. The built-in description belongs to the sheet (blockEditor.tpl, leadDescription). #}
    {% if note.NoteType.CustomDetailDescription|wordcount %}
        {% include "/partials/description.tpl" with description=note.Description descriptionEntity=note customDescription=note.NoteType.CustomDetailDescription descriptionEditUrl="/v1/note/editDescription" descriptionEditId=note.ID preview=false %}
        {% include "/partials/blockEditor.tpl" with noteId=note.ID blocks=note.Blocks note=note %}
    {% elif !note.HasTextBlock %}
        {% include "/partials/blockEditor.tpl" with noteId=note.ID blocks=note.Blocks note=note leadDescription=true %}
    {% else %}
        {% include "/partials/blockEditor.tpl" with noteId=note.ID blocks=note.Blocks note=note %}
    {% endif %}
    {% endif %}

    {% include "/partials/entitySlot.tpl" with slot=note.NoteType.CustomDetailBody slotEntity=note slotClass="custom-detail-body mb-6" %}

    {# CustomRelatedEntities stands in for the two panels below, once, while either of them would show. #}
    {% if note.NoteType.CustomRelatedEntities|wordcount %}
    {% if sc.Groups || sc.Resources %}
    {% include "/partials/entitySlot.tpl" with slot=note.NoteType.CustomRelatedEntities slotEntity=note slotClass="custom-related-entities mb-6" %}
    {% endif %}
    {% else %}
    {% if sc.Groups %}
    {% include "/partials/seeAll.tpl" with entities=note.Groups subtitle="Groups" formAction="/groups" formID=note.ID formParamName="notes" templateName="group" %}
    {% endif %}
    {% if sc.Resources %}
    {% include "/partials/seeAll.tpl" with entities=note.Resources subtitle="Resources" formAction="/resources" addAction="/resource/new" addFormSecondParamName="ownerId" addFormSecondParamValue=note.OwnerId formID=note.ID formParamName="notes" templateName="resource" %}
    {% endif %}
    {% endif %}
    {# CustomDetailFooter: the per-note counterpart of the note_detail_after plugin slot below it. Entity-bound, so [meta]/[property] resolve against this note. #}
    <div x-data="{ entity: {{ note|json }} }">
        {% process_shortcodes note.NoteType.CustomDetailFooter note %}
    </div>
    {% plugin_slot "note_detail_after" %}
{% endblock %}

{% block sidebar %}
    {% comment %}KAN-6: Unescaped CustomSidebar HTML is by design. Mahresources is a personal information
    management application designed to run on private/internal networks with no authentication
    layer. All users are trusted, and CustomSidebar is an intentional extension point for
    admin-authored HTML templates.{% endcomment %}
    <div class="sidebar-group">
        <div x-data="{ entity: {{ note|json }} }">
            {% process_shortcodes note.NoteType.CustomSidebar note %}
        </div>
        {% if sc.Owner %}{% include "/partials/ownerDisplay.tpl" with owner=note.Owner %}{% endif %}
    </div>

    {% if sc.NoteTypeLink %}
    {% if note.NoteType %}
    <div class="sidebar-group">
        {% include "/partials/sideTitle.tpl" with title="Note Type" %}
        <a href="/noteType?id={{ note.NoteType.ID }}" class="text-amber-700 hover:underline">{{ note.NoteType.Name }}</a>
    </div>
    {% endif %}
    {% endif %}

    {% if sc.Tags %}
    <div class="sidebar-group">
        {% include "/partials/tagList.tpl" with tags=note.Tags addTagUrl='/v1/notes/addTags' removeTagUrl='/v1/notes/removeTags' id=note.ID usage='note' %}
    </div>
    {% endif %}

    {% if sc.MetaSchemaDisplay %}
    {% if note.NoteType.MetaSchema && note.Meta %}
    <div class="sidebar-group">
        <schema-editor mode="display"
            schema='{{ note.NoteType.MetaSchema }}'
            value='{{ note.Meta|json }}'
            name="{{ note.NoteType.Name }}"
            entity-type="note"
            entity-id="{{ note.ID }}">
        </schema-editor>
    </div>
    {% endif %}
    {% endif %}

    {% if sc.MetaJson %}
    <div class="sidebar-group">
        {% include "/partials/json.tpl" with jsonData=note.Meta %}
    </div>
    {% endif %}

    {% if sc.Share %}
    <div class="sidebar-group">
        {% include "/partials/noteShare.tpl" with note=note shareEnabled=shareEnabled shareConfigured=shareConfigured shareBaseUrl=shareBaseUrl shareUrlConfigured=shareUrlConfigured canShare=canShare %}
    </div>
    {% endif %}

    <div class="sidebar-group">
        {% include "partials/pluginActionsSidebar.tpl" with entityId=note.ID entityType="note" %}
        {% plugin_slot "note_detail_sidebar" %}
    </div>

    {% if note.GUID %}
    <div class="sidebar-group">
        <button type="button" class="text-xs text-stone-600 break-all cursor-pointer text-left bg-transparent border-0 p-0 w-full" title="Click to copy GUID" onclick="navigator.clipboard.writeText({{ note.GUID|json }})">
            GUID: {{ note.GUID }}
        </button>
    </div>
    {% endif %}
    {% include "/partials/entitySlot.tpl" with slot=note.NoteType.CustomSidebarFooter slotEntity=note slotClass="sidebar-group custom-sidebar-footer" %}
{% endblock %}
