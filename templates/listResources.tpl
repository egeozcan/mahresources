{% extends "/layouts/base.tpl" %}

{% block head %}{% custom_css resources %}{% endblock %}

{% block prebody %}
    {% include "/partials/boxSelect.tpl" with options=displayOptions %}
    {% include "/partials/bulkEditorResource.tpl" %}
{% endblock %}

{% block body %}
    {% include "/partials/timelineBucketNotice.tpl" %}
    {% include "/partials/calendarDayNotice.tpl" %}
    {% include "/partials/customListHeader.tpl" %}
    {% if !isBodyFragment %}{% include "/partials/mrqlBar.tpl" with entity="resource" %}{% endif %}
    {% include "/partials/namePrefixBar.tpl" %}
    {% plugin_slot "resource_list_before" %}
    <section class="list-container"{% if owner && owner|length == 1 %} data-paste-context='{"type":"group","id":{{ owner.0.ID }},"name":"{{ owner.0.Name|escapejs }}"}'{% endif %}>
        {% for entity in resources %}
            {% include "/partials/resource.tpl" with selectable=true %}
        {% empty %}
            {% include "/partials/listEmpty.tpl" with label="resources" createUrl="/resource/new" %}
        {% endfor %}
    </section>
    {% plugin_slot "resource_list_after" %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}

{% block sidebar %}
    {% include "/partials/form/searchFormResource.tpl" %}
{% endblock %}