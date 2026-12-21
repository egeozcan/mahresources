{% extends "/layouts/base.tpl" %}

{% block prebody %}
    {% include "/partials/boxSelect.tpl" with options=displayOptions %}
{% endblock %}

{% block body %}
    {% include "/partials/customListHeader.tpl" %}
    {% if !isBodyFragment %}{% include "/partials/mrqlBar.tpl" with entity="resource" %}{% endif %}
    {% include "/partials/namePrefixBar.tpl" %}
    {% include "/partials/timeline.tpl" with entityApiUrl="/v1/resources" entityType="resources" entityDefaultView="/resources" %}
    {% include "/partials/customListFooter.tpl" %}
{% endblock %}

{% block sidebar %}
    {% include "/partials/form/searchFormResource.tpl" %}
{% endblock %}
