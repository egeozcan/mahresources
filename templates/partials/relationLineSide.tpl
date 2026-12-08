{# One side of a relation line; used only by relationLine.tpl. `sideGroup` is a group, or with kind="type" a category. #}
<span class="relation-line__side" data-side="{{ side }}">
{% if self == side %}<span class="relation-line__self" aria-hidden="true">this group</span><span class="sr-only">{% if sideGroup %}{{ sideGroup.Name }}{% else %}unknown group{% endif %}</span>
{% elif sideGroup %}
{% if endpointLinks %}<a class="relation-line__name" href="{% if kind == "type" %}/category{% else %}/group{% endif %}?id={{ sideGroup.ID }}">{{ sideGroup.Name }}</a>{% else %}<span class="relation-line__name">{{ sideGroup.Name }}</span>{% endif %}
{% if kind != "type" and sideGroup.Category %} {% if categoryLinks %}<a class="card-badge card-badge--category relation-line__category" href="/category?id={{ sideGroup.Category.ID }}"><span class="sr-only">({{ sideGroup.Category.Name }})</span><span aria-hidden="true">{{ sideGroup.Category.Name }}</span></a>{% else %}<span class="card-badge card-badge--category relation-line__category"><span class="sr-only">({{ sideGroup.Category.Name }})</span><span aria-hidden="true">{{ sideGroup.Category.Name }}</span></span>{% endif %}{% endif %}
{% else %}<span class="relation-line__missing">{% if kind == "type" %}(no category){% else %}(missing group){% endif %}</span>{% endif %}
</span>
