{% extends "/layouts/gallery.tpl" %}

{% block head %}{% custom_css resources %}{% endblock %}

{# The contact-sheet mode is server-rendered so its layout is correct before JS. #}
{% block bodyClass %} simple{% endblock %}

{% block top %}
    <div class="my-4">{% include "/partials/boxSelect.tpl" with options=displayOptions %}</div>
    {% include "/partials/timelineBucketNotice.tpl" %}
    {% include "/partials/calendarDayNotice.tpl" %}
    {% include "/partials/customListHeader.tpl" %}
    {% if !isBodyFragment %}{% include "/partials/mrqlBar.tpl" with entity="resource" %}{% endif %}
    {% include "/partials/namePrefixBar.tpl" %}
{% endblock %}
{% block bottom %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}

{% block gallery %}
    {% for entity in resources %}
        {% include "/partials/resource.tpl" with simpleMode=true %}
    {% empty %}
        {% include "/partials/listEmpty.tpl" with label="resources" createUrl="/resource/new" %}
    {% endfor %}
{% endblock %}
