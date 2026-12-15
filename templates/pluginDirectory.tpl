{% extends "/layouts/base.tpl" %}
{% block body %}
    {% if pluginDirectory %}
    <div data-testid="plugin-directory" class="space-y-4">
        {% for plugin in pluginDirectory %}
        <section class="bg-white rounded-md shadow p-4" aria-labelledby="plugin-directory-{{ plugin.Name }}">
            <h2 id="plugin-directory-{{ plugin.Name }}" class="font-semibold"><a class="text-amber-700 underline hover:text-amber-900" href="{{ plugin.HomeURL }}">{{ plugin.Label }}</a></h2>
            {% if plugin.Description %}<p class="text-sm text-stone-600">{{ plugin.Description }}</p>{% endif %}
            <ul class="mt-2 list-disc pl-5 space-y-1">
                {% for entry in plugin.Entries %}
                <li><a class="text-amber-700 underline hover:text-amber-900" href="{{ entry.URL }}">{{ entry.Title }}</a></li>
                {% endfor %}
            </ul>
        </section>
        {% endfor %}
    </div>
    {% else %}
    <p data-testid="plugin-directory-empty" class="text-stone-700">No plugin pages are available.{% if pluginDirectoryCanManage %} <a class="text-amber-700 underline hover:text-amber-900" href="/plugins/manage">Manage plugins</a>{% endif %}</p>
    {% endif %}
{% endblock %}
