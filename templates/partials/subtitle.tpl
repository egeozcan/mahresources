<h2 class="inline-block
    {% if small %}text-xl
    {% else %}text-2xl
    {% endif %}
    font-bold leading-7 text-stone-900 max-w-full wrap-anywhere sm:truncate pb-2"
    title="{% if title %}{{ title }}{% else %}{{ alternativeTitle }}{% endif %}"
>
    {% if title %}{{ title }}{% else %}{{ alternativeTitle }}{% endif %}
</h2>