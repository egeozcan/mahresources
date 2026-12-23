{% extends "/shared/base.tpl" %}

{# customCSS/customHeader/customFooter are populated (already shortcode-processed, restricted mode) only when the note's type opted in via ApplyTemplatesToShares. #}
{# What this page renders is decided by SharedNoteExposure (exposure, showHeader, showDescription); every item carries data-share-item so a test can compare the page with the decision. #}
{% block head %}{% if customCSS %}<style>{{ customCSS|safe }}</style>{% endif %}{% if exposure.AppOnly %}{% include "/partials/blocks/sharedAppHead.tpl" %}{% endif %}{% endblock %}

{% block content %}
<main id="content" tabindex="-1" class="focus:outline-hidden">
{% if showHeader %}
<div class="custom-note-header mb-4" data-share-item="header">{{ customHeader|safe }}</div>
{% endif %}
<article class="bg-white rounded-lg shadow-sm p-6">
    <header class="mb-6">
        <h1 class="text-2xl font-bold text-stone-900 font-mono">{{ note.Name }}</h1>
        {# Show the description unless a text block already mirrors it (keeps it visible for notes that have only non-text blocks). #}
        {% if showDescription %}
        <div class="mt-4 prose prose-sm max-w-none text-stone-600 font-sans" data-share-item="description">
            {{ note.Description|strip_template_comments|markdown2|sanitize_html|safe }}
        </div>
        {% endif %}
    </header>

    {% if blocks && blocks|length > 0 %}
    <div class="space-y-4" x-data="{ shareToken: '{{ shareToken }}' }">
        {% for block in blocks %}
        <div data-share-item="block:{{ block.ID }}">
            {% include "/partials/blocks/sharedBlock.tpl" %}
        </div>
        {% endfor %}
    </div>
    {% endif %}
</article>
{% if showFooter %}
<div class="custom-note-footer mt-4" data-share-item="footer">{{ customFooter|safe }}</div>
{% endif %}
</main>

<footer class="mt-8 text-center text-sm text-stone-500">
    Shared via Mahresources
</footer>
{% endblock %}
