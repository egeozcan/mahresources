{# The timeline page with a month in place of the chart: the sidebar is the same. #}
{% extends "/listNotesTimeline.tpl" %}

{% block body %}
    {% include "/partials/customListHeader.tpl" %}
    {% include "/partials/mrqlBar.tpl" with entity="note" %}
    {% include "/partials/calendar.tpl" with entity="note" %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}
