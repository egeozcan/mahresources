{# Carries the timeline bar a list was drilled down from (#242) through the   #}
{# sidebar filter form, so refining or re-sorting the list keeps the bar.     #}
{# timelineBucket comes from StaticTemplateCtx (timelineBucketNotice); the    #}
{# notice above the list links to the list without it.                       #}
{% if timelineBucket %}{% for p in timelineBucket.params %}<input type="hidden" name="{{ p.Name }}" value="{{ p.Value }}">{% endfor %}{% endif %}
