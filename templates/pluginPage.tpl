{% extends "/layouts/base.tpl" %}
{% block body %}
    {% if pluginNotFound %}
    <div data-testid="plugin-not-found" class="bg-white rounded-md shadow p-4 mb-4">
        {% if pluginNotFound.KnownPlugin %}
        {% if pluginNotFound.Path %}
        <p class="text-stone-700 mb-3">There is no page <span class="font-mono">{{ pluginNotFound.Path }}</span> in {{ pluginNotFound.Label }}.</p>
        {% else %}
        <p class="text-stone-700 mb-3">{{ pluginNotFound.Label }} has no home page.</p>
        {% endif %}
        {% if pluginNotFound.Entries %}
        <ul class="list-disc pl-5 space-y-1">
            {% for entry in pluginNotFound.Entries %}
            <li><a class="text-amber-700 underline hover:text-amber-900" href="{{ entry.URL }}">{{ entry.Title }}</a></li>
            {% endfor %}
        </ul>
        {% endif %}
        {% else %}
        <p class="text-stone-700">There is no plugin or page at this address. <a class="text-amber-700 underline hover:text-amber-900" href="/plugins">Browse plugin pages</a>.</p>
        {% endif %}
    </div>
    {% elif pluginHome %}
    <div data-testid="plugin-home">
        {% if pluginHome.Entries %}
        <h2 class="sr-only">Pages</h2>
        <ul role="list" class="grid gap-4 sm:grid-cols-2">
            {% for entry in pluginHome.Entries %}
            <li class="plugin-home-card bg-white rounded-md shadow p-4">
                <h3 class="font-semibold"><a class="text-amber-700 underline hover:text-amber-900" href="{{ entry.URL }}">{{ entry.Title }}</a></h3>
                {% if entry.Description %}<p class="text-sm text-stone-600">{{ entry.Description }}</p>{% endif %}
            </li>
            {% endfor %}
        </ul>
        {% endif %}
        {% if pluginHome.HasDocs %}
        <section class="mt-6" aria-labelledby="plugin-home-docs">
            <h2 id="plugin-home-docs" class="text-lg font-semibold text-stone-900"><a class="text-amber-700 underline hover:text-amber-900" href="{{ pluginHome.DocsURL }}">Documentation</a></h2>
        </section>
        {% endif %}
    </div>
    {% elif pluginError %}
    <div class="bg-red-50 border border-red-200 rounded p-4 mb-4" role="alert">
        <h2 class="text-red-800 font-semibold mb-1">Plugin Error</h2>
        <p class="text-red-700 text-sm">{{ pluginError }}</p>
    </div>
    {% else %}
    {{ pluginContent | safe }}
    {% endif %}
{% endblock %}
