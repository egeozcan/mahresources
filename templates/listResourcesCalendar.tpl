{# The timeline page with a month in place of the chart: the sidebar is the same. #}
{% extends "/listResourcesTimeline.tpl" %}

{% block body %}
    {% include "/partials/customListHeader.tpl" %}
    {% include "/partials/mrqlBar.tpl" with entity="resource" %}
    {% include "/partials/namePrefixBar.tpl" %}
    {% include "/partials/calendar.tpl" with entity="resource" %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}
