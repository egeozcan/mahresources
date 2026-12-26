{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css note %}{% endblock %}

{% block body %}
    {% plugin_slot "note_detail_before" %}
    {% process_shortcodes note.NoteType.CustomHeader note %}
    <a class="text-amber-700" href="/note?id={{ note.ID }}">Go back to the note</a>
    {% if sc.Content %}
    {# Show the description unless a text block already mirrors it (keeps it visible for notes that have only non-text blocks). #}
    {% if note.NoteType.CustomDetailDescription|wordcount %}
    {% include "/partials/description.tpl" with descriptionEntity=note customDescription=note.NoteType.CustomDetailDescription %}
    {% if note.Blocks && note.Blocks|length > 0 %}
        {% include "/partials/blockEditor.tpl" with noteId=note.ID blocks=note.Blocks note=note %}
    {% endif %}
    {% elif !note.HasTextBlock %}
    {# The description is the sheet's first section when there are blocks; with none it is the page's only content. #}
    {% if note.Blocks && note.Blocks|length > 0 %}
        {% include "/partials/blockEditor.tpl" with noteId=note.ID blocks=note.Blocks note=note leadDescriptionWide=true %}
    {% else %}
    {% autoescape off %}
        <div class="prose lg:prose-xl max-w-full font-sans">
        {{ note.Description|strip_template_comments|markdown2|sanitize_under_auth:authEnabled }}
        </div>
    {% endautoescape %}
    {% endif %}
    {% elif note.Blocks && note.Blocks|length > 0 %}
        {% include "/partials/blockEditor.tpl" with noteId=note.ID blocks=note.Blocks note=note %}
    {% endif %}
    {% endif %}
    {% include "/partials/entitySlot.tpl" with slot=note.NoteType.CustomDetailBody slotEntity=note slotClass="custom-detail-body mt-6" %}
    {% process_shortcodes note.NoteType.CustomDetailFooter note %}
    {% plugin_slot "note_detail_after" %}
{% endblock %}

{% block sidebar %}
    <div class="sidebar-group">
    {% include "partials/pluginActionsSidebar.tpl" with entityId=note.ID entityType="note" %}
    {% plugin_slot "note_detail_sidebar" %}
    </div>
    {% comment %}KAN-6: Unescaped CustomSidebar HTML is by design. Mahresources is a personal information
    management application designed to run on private/internal networks with no authentication
    layer. All users are trusted, and CustomSidebar is an intentional extension point for
    admin-authored HTML templates.{% endcomment %}
    <div x-data="{ entity: {{ note|json }} }">
        {% process_shortcodes note.NoteType.CustomSidebar note %}
    </div>
    {% if sc.Owner %}{% include "/partials/ownerDisplay.tpl" with owner=note.Owner %}{% endif %}
    {% if sc.NoteTypeLink %}
    {% if note.NoteType %}
    <div class="sidebar-group">
        {% include "/partials/sideTitle.tpl" with title="Note Type" %}
        <a href="/noteType?id={{ note.NoteType.ID }}" class="text-amber-700 hover:underline">{{ note.NoteType.Name }}</a>
    </div>
    {% endif %}
    {% endif %}
    {% if sc.Tags %}
    {% include "/partials/tagList.tpl" with tags=note.Tags addTagUrl='/v1/notes/addTags' removeTagUrl='/v1/notes/removeTags' id=note.ID usage='note' %}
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
    {% include "/partials/json.tpl" with jsonData=note.Meta %}
    {% endif %}
    {% include "/partials/entitySlot.tpl" with slot=note.NoteType.CustomSidebarFooter slotEntity=note slotClass="sidebar-group custom-sidebar-footer" %}
{% endblock %}
