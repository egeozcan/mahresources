{# The day of the calendar view a list was opened from. No sidebar field shows #}
{# it, so say what narrows the list and offer it without the day. calendarDay  #}
{# comes from StaticTemplateCtx (calendarDayNotice).                            #}
{% if calendarDay %}
<p class="mb-4 text-sm text-stone-700" data-calendar-day-notice>
    Showing only the items {% if calendarDay.date == "created" %}created on{% elif calendarDay.date == "updated" %}updated on{% elif calendarDay.date == "startDate" %}that start on{% elif calendarDay.date == "endDate" %}that end on{% else %}whose “{{ calendarDay.key }}” is{% endif %}
    <time datetime="{{ calendarDay.day }}">{{ calendarDay.day }}</time>, one day of the calendar.
    <a href="{{ calendarDay.clearUrl }}" class="text-amber-700 hover:text-amber-900 underline">Remove the day</a>
</p>
{% endif %}
