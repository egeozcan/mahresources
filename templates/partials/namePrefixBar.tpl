{% if parsedQuery.NamePrefix && !isBodyFragment %}
<div class="name-prefix-bar" data-testid="name-prefix-bar">
    <span class="name-prefix-bar-label">Name prefix:</span>
    <span class="name-prefix-bar-value">{% if activeNamePrefixHTML %}{{ activeNamePrefixHTML|safe }}{% else %}{{ parsedQuery.NamePrefix|activeNamePrefixPath:path }}{% endif %}</span>
    <a href="{{ clearNamePrefixUrl|default:path }}" class="name-prefix-bar-clear" aria-label="Clear name prefix filter">Clear</a>
</div>
{% endif %}
