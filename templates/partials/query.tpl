{% if entity %}
<article class="card query-card{% if selectable %} card--selectable{% endif %}" {% if selectable %}x-data="selectableItem({ itemId: {{ entity.ID }} })"{% endif %}>
    {% if selectable %}
        <input type="checkbox" :checked="selected() ? 'checked' : null" x-bind="events" aria-label="Select {{ entity.Name }}" class="card-checkbox focus:ring-amber-600 h-5 w-5 text-amber-700 border-stone-300 rounded">
    {% endif %}

    {# A bare x-data: the description wrapper's x-show needs an x-data ancestor, and on a non-selectable card this is the only one. #}
    <div x-data>
        {% with params=entity.Parameters %}
        <header class="card-header card-header--compact">
            <div class="card-title-section">
                <h2 class="card-title">
                    <a href="/query?id={{ entity.ID }}" title="{{ entity.Name }}">{{ entity.Name }}</a>
                </h2>
                <div class="card-meta">
                    <span class="card-meta-item">
                        <span class="card-meta-label">Updated:</span>
                        {{ entity.UpdatedAt|date:"2006-01-02 15:04" }}
                    </span>
                    <span class="card-meta-item">
                        <span class="card-meta-label">Created:</span>
                        {{ entity.CreatedAt|date:"2006-01-02 15:04" }}
                    </span>
                </div>
            </div>
            {% if canRunQueries && entity.HasText %}
            <div class="shrink-0">
                {# WCAG 2.5.3: the visible text "Run" is where the accessible name starts; the ellipsis means the page will ask for values first. #}
                <a href="/query?id={{ entity.ID }}&amp;run=1"
                   class="query-card-run inline-flex items-center justify-center min-w-[4.5rem] px-3 py-1.5 border border-transparent rounded-md shadow-sm text-xs font-mono font-medium text-white bg-amber-700 hover:bg-amber-800 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-amber-600"
                   aria-label="Run {{ entity.Name }}{% if params %}: enter parameters first{% endif %}">Run{% if params %}<span aria-hidden="true">…</span>{% endif %}</a>
            </div>
            {% endif %}
        </header>

        {% if !noDescription %}
        {% if entity.Description %}
        <div class="card-description" x-show="$store.savedSetting.localSettings.showDescriptions ?? true">
            {% include "partials/description.tpl" with description=entity.Description descriptionEntity=entity preview=true %}
        </div>
        {% endif %}
        {% if entity.HasText %}
        {% if params %}
        <div class="card-badges query-card-params">
            <span class="sr-only">Parameters:</span>
            {% for name in params|slice:":8" %}<span class="card-badge card-badge--muted">:{{ name }}</span>{% endfor %}
            {% if params|length > 8 %}<span class="card-badge card-badge--muted">+{{ params|slice:"8:"|length }} more</span>{% endif %}
        </div>
        {% endif %}
        {# Finding 82: SQL is code, not prose. It is rendered verbatim and never goes through partials/description.tpl's markdown filter, whose Smartypants turned '' into a curly quote and -- into an en dash. #}
        <div class="card-description">
            <pre class="query-card-sql{% if entity.Description %} query-card-sql--short{% endif %}"><code>{{ entity.Text|truncatechars:250 }}</code></pre>
        </div>
        {% endif %}
        {% endif %}
        {% endwith %}
    </div>
</article>
{% endif %}
