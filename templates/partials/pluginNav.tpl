{# Plugin page header extras: the description under the h1 and the strip of sibling pages. #}
{# Plugin-supplied strings go only into text nodes and quoted attributes (autoescape).    #}
{% if pluginPageDescription %}
<p class="plugin-page-description" data-testid="plugin-page-description">{{ pluginPageDescription }}</p>
{% endif %}
{% if pluginHome and pluginHome.Version %}
<p class="plugin-page-version">Version {{ pluginHome.Version }}</p>
{% endif %}
{% if pluginNav and pluginNav.ShowStrip %}
{# x-data gives the inline x-init an Alpine scope; the init centres the current entry in the strip without moving the window or focus. #}
{# Chrome scrolls a focused element into view only when none of it shows, so a link half behind the edge kept its focus ring clipped; focusin reveals the whole link. #}
<nav aria-label="{{ pluginNav.Label }} pages" class="plugin-page-nav" data-testid="plugin-page-nav" x-data
     @focusin="$event.target.scrollIntoView({ block: 'nearest', inline: 'nearest' })"
     x-init="const cur = $el.querySelector('[aria-current=page]'); if (cur) $el.scrollLeft = cur.offsetLeft - ($el.clientWidth - cur.offsetWidth) / 2">
    <ul role="list" class="plugin-page-nav-list">
        {% for entry in pluginNav.Entries %}
        <li><a href="{{ entry.URL }}" class="plugin-page-nav-link{% if entry.Current %} plugin-page-nav-link--current{% endif %}"{% if entry.Current %} aria-current="page"{% endif %}>{{ entry.Title }}</a></li>
        {% endfor %}
    </ul>
</nav>
{% endif %}
