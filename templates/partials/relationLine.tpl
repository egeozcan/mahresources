{# A relation as a sentence in reading order: From, type, To. The DOM order is the reading order; a category chip follows its group as a parenthetical for screen readers, and the arrow is decoration. #}

{# Parameters: #}
{# from, to        groups, or with kind="type" categories #}
{# type            the relation type (name and ID) #}
{# self            "from", "to" or empty: that side reads "this group" (aria-hidden) with the group's name for screen readers #}
{# kind            "type" when from/to are a type's categories #}
{# Link switches, each off unless passed: #}
{# endpointLinks   group names to /group?id= (kind="type": category names to /category?id=) #}
{# categoryLinks   category chips to /category?id= #}
{# typeLink        the type pill to /relationType?id= #}
{# A nil group reads "(missing group)", a nil type "(missing type)", neither a link. #}
{# Layout: .relation-line wraps; inside a query container narrower than 28rem the type takes its own line. #}
<span class="relation-line">
{% include "/partials/relationLineSide.tpl" with sideGroup=from side="from" %}
<span class="relation-line__type">
<span class="relation-line__rule" aria-hidden="true"></span>
{% if type %}{% if typeLink %}<a class="card-badge card-badge--relation" href="/relationType?id={{ type.ID }}">{{ type.Name }}</a>{% else %}<span class="card-badge card-badge--relation">{{ type.Name }}</span>{% endif %}{% else %}<span class="relation-line__missing">(missing type)</span>{% endif %}
<svg class="relation-line__arrow" aria-hidden="true" xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14"/><path d="m12 5 7 7-7 7"/></svg>
</span>
{% include "/partials/relationLineSide.tpl" with sideGroup=to side="to" %}
</span>
