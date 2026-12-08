{# `confirmMessage` names the action and its blast radius. Without it the form   #}
{# falls back to confirmAction's default, which is deliberately generic — a page #}
{# that knows what will be destroyed should say so (findings 98/140).            #}
{# `confirmLiteral` carries the message in data-confirm-message (HTML-escaped,   #}
{# not escapejs, which mangles characters outside the BMP) and tells             #}
{# confirmAction not to resolve {count}/{s}/{winner} in it: a name may contain   #}
{# them. `quiet` is the low-emphasis row variant (red text on white, filled on   #}
{# hover and focus). A quiet control renders disabled and confirmAction's init     #}
{# enables it, so a click before the bundle runs cannot POST a delete with no    #}
{# dialog (R4-1); without JavaScript it stays disabled. `ariaLabel` must start     #}
{# with the visible value.              #}
<form method="post" x-data="confirmAction({% if confirmLiteral %}{ literal: true }{% elif confirmMessage %}{ message: '{{ confirmMessage|escapejs }}' }{% endif %})"{% if confirmLiteral and confirmMessage %} data-confirm-message="{{ confirmMessage }}"{% endif %} x-bind="events" action="{{ action }}">
    <input type="submit" class="
    inline-flex justify-center
    {% if small %}py-1 px-2
    {% else %}py-2 px-4
    {% endif %}
    {% if quiet %}border border-red-700 text-red-700 bg-white hover:bg-red-700 hover:text-white focus:bg-red-700 focus:text-white
    {% else %}border border-transparent text-white bg-red-700 hover:bg-red-800
    {% endif %}
    shadow-sm text-sm font-mono font-medium rounded-md
    focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-red-600"
    value="{% if text %}{{ text }}{% else %}Delete{% endif %}"
    {% if ariaLabel %}aria-label="{{ ariaLabel }}"{% endif %}
    {% if quiet %}disabled data-enable-on-confirm-init{% endif %}
    >
    {% if id %}
    <input type="hidden" name="id" value="{{ id }}">
    {% endif %}
</form>