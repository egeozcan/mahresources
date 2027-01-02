{# Carries the calendar's month and date, and the day a list was opened from,   #}
{# through the sidebar filter form, so refining or re-sorting keeps them.       #}
{# calendarParams comes from StaticTemplateCtx (calendarSidebarParams).         #}
{% for p in calendarParams %}<input type="hidden" name="{{ p.Name }}" value="{{ p.Value }}">{% endfor %}
