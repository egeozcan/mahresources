{% if parsedQuery.NamePrefix %}
<div class="name-prefix-bar" data-testid="name-prefix-bar">
    <span class="name-prefix-bar-label">Name prefix:</span>
    <span class="name-prefix-bar-value">{{ parsedQuery.NamePrefix|activeNamePrefixPath:path }}</span>
    <a href="{{ clearNamePrefixUrl|default:path }}" class="name-prefix-bar-clear" aria-label="Clear name prefix filter">Clear</a>
</div>
{% endif %}
