{# The timeline page with a month in place of the chart: the sidebar is the same. #}
{% extends "/listGroupsTimeline.tpl" %}

{% block body %}
    {% include "/partials/customListHeader.tpl" %}
    {% include "/partials/mrqlBar.tpl" with entity="group" %}
    {% include "/partials/calendar.tpl" with entity="group" %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}
