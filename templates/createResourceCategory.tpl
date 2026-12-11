{% extends "/layouts/base.tpl" %}

{% block contentModifier %} content--editor-nav{% endblock %}

{% block sidebarLabel %}On this page{% endblock %}

{# Before the sidebar in the tab order: base.tpl renders this block ahead of the content grid. #}
{% block skiplinks %}
<nav aria-label="Skip links">
<a href="#editor-details-h" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:p-4 focus:bg-white focus:text-amber-700">Skip to the editor</a>
</nav>
{% endblock %}

{% block sidebar %}
{% include "/partials/form/templateEditorNav.tpl" %}
{% endblock %}

{% block body %}
{% if resourceCategory.ID && queryValues.loadRevision.0 %}
<p id="revision-preload-status" role="status" data-testid="revision-preload-status" class="mb-4 border-l-4 border-t-4 border-green-700 bg-green-50 p-3 text-sm text-green-900">Loading revision #{{ queryValues.loadRevision.0 }}. The form is locked until it arrives.</p>
<noscript><p class="mb-4 text-sm">Loading a revision needs JavaScript. <a href="/resourceCategory/edit?id={{ resourceCategory.ID }}">Open the editor without it</a>.</p></noscript>
{% endif %}
<form id="template-editor-form" class="space-y-2" method="post" action="/v1/resourceCategory"{% if resourceCategory.ID && queryValues.loadRevision.0 %} inert aria-busy="true" data-revision-locked{% endif %}>
    {% if resourceCategory.ID %}
    <input type="hidden" value="{{ resourceCategory.ID }}" name="ID">
    {% endif %}
    {% if resourceCategory.ID %}
    <p class="text-sm"><a href="/resourceCategory/revisions?id={{ resourceCategory.ID }}" data-testid="template-history-link" class="text-amber-700 underline decoration-amber-300 hover:decoration-amber-700 rounded focus:outline-hidden focus:ring-2 focus:ring-amber-600">View template history</a></p>
    {% endif %}

    <section id="editor-details" aria-labelledby="editor-details-h">
        <h2 id="editor-details-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Details</h2>
        {% include "/partials/form/createFormTextInput.tpl" with title="Name" name="name" value=resourceCategory.Name required=true %}
        {% include "/partials/form/createFormMarkdownInput.tpl" with title="Description" name="Description" value=resourceCategory.Description shortcodes=true previewUrl="/v1/resourceCategory/previewDescription" previewId=resourceCategory.ID %}
        {% include "/partials/form/createFormTextareaInput.tpl" with title="Auto-Detect Rules" name="AutoDetectRules" value=resourceCategory.AutoDetectRules big=true %}
    </section>

    {% include "/partials/form/templateBundleTools.tpl" with carrier="resourceCategory" editing=resourceCategory.ID %}

    {% with tpEntityType="resource" tpPreviewPath="/v1/resourceCategory/previewTemplate" tpGeneratePath="/v1/resourceCategory/generateTemplate" tpApiPrefix="/v1/resourceCategory" tpCarrierId=resourceCategory.ID %}
    <section id="editor-templates" aria-labelledby="editor-templates-h" class="space-y-2" x-data="{ showTemplateDocs: false }">
        <h2 id="editor-templates-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Templates</h2>

        <div class="text-sm text-stone-600">
            <p>HTML templates rendered in specific slots of detail and list views for resources in this category.</p>
            <button type="button"
                    @click="showTemplateDocs = !showTemplateDocs"
                    class="mt-1 text-sm text-amber-700 hover:text-amber-900 font-mono flex items-center gap-1 cursor-pointer"
                    :aria-expanded="showTemplateDocs.toString()"
                    aria-controls="rc-template-docs-panel">
                <svg :class="showTemplateDocs && 'rotate-90'" class="w-4 h-4 transition-transform" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/>
                </svg>
                Reference
            </button>
            {% if docsLinksEnabled %}
            <div class="mt-1 flex flex-wrap gap-3 text-xs">
                <a href="{{ docsURL("features/custom-templates") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Custom templates docs</a>
                <a href="{{ docsURL("features/shortcodes") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Shortcodes docs</a>
                <a href="{{ docsURL("features/meta-schemas") }}" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Meta schemas docs</a>
            </div>
            {% endif %}
        </div>

        <div x-show="showTemplateDocs" x-collapse id="rc-template-docs-panel"
             class="text-sm text-stone-600 bg-white border border-stone-200 rounded-md p-4 space-y-3 font-sans">
            <div>
                <h3 class="font-semibold text-stone-700">Slot Locations</h3>
                <p class="text-xs text-stone-600 mt-1">Each slot below renders against one <b>resource</b>, so <code class="bg-stone-100 px-1 rounded">[meta]</code> and <code class="bg-stone-100 px-1 rounded">[property]</code> read that resource — except the two list slots, which render against the category itself. Leave a slot empty to keep the built-in appearance.</p>
                <h4 class="font-medium text-stone-600 mt-3 first:mt-1">Detail page</h4>
                <dl class="mt-1 space-y-1 text-xs">
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Header</dt>
                        <dd>Top of the resource detail page, above the description</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Sidebar</dt>
                        <dd>The resource detail page sidebar, and the lightbox panel unless Custom Lightbox is set</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Preview</dt>
                        <dd>Sidebar, directly above the built-in preview image — for file types it cannot show (PDF, 3D, audio, an embed). Adds to that image rather than replacing it; the Preview Image section toggle still governs the image itself</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Detail Footer</dt>
                        <dd>Bottom of the resource detail page, below every built-in section</dd>
                    </div>
                </dl>
                <h4 class="font-medium text-stone-600 mt-3 first:mt-1">Cards and previews</h4>
                <dl class="mt-1 space-y-1 text-xs">
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Summary</dt>
                        <dd>On resource cards in list views, below the title</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Avatar</dt>
                        <dd>Shown next to the category name on resource cards — a resource keeps its thumbnail, so there is no initials avatar to replace</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Hover Card</dt>
                        <dd>The small card shown when a resource link is hovered. <b>Falls back to Custom Summary when empty</b>, so set it only when hover should differ from the list card</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Panel Summary</dt>
                        <dd>Replaces Custom Summary on resource cards inside another entity's detail page panels, such as a parent group's Own Entities and Related Entities. <b>Falls back to Custom Summary when empty</b>. List pages, the dashboard, MRQL results and hover cards never use it</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Lightbox</dt>
                        <dd>The lightbox details panel, which is dark and narrow. <b>Falls back to Custom Sidebar when empty</b></dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom Table Cell</dt>
                        <dd>One extra cell per row in the resources details table, added only when the list is filtered to exactly this category. Output the cell body, not a <code class="bg-stone-100 px-1 rounded">&lt;td&gt;</code></dd>
                    </div>
                </dl>
                <h4 class="font-medium text-stone-600 mt-3 first:mt-1">List pages</h4>
                <p class="text-xs text-stone-600">Rendered against the category itself, not a resource: <code class="bg-stone-100 px-1 rounded">[property path="Name"]</code> is the category name, <code class="bg-stone-100 px-1 rounded">[meta]</code> is empty, and <code class="bg-stone-100 px-1 rounded">[mrql]</code> runs at global scope.</p>
                <dl class="mt-1 space-y-1 text-xs">
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom List Header</dt>
                        <dd>Above the results on resource list pages filtered to exactly this category</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom List Footer</dt>
                        <dd>Below the results on the same pages, above the pager</dd>
                    </div>
                </dl>
                <h4 class="font-medium text-stone-600 mt-3 first:mt-1">Query results and styling</h4>
                <dl class="mt-1 space-y-1 text-xs">
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom MRQL Result</dt>
                        <dd>Server-rendered template for a resource of this category in <code class="bg-stone-100 px-1 rounded">[mrql]</code> results; Alpine directives are not available</dd>
                    </div>
                    <div class="flex gap-2">
                        <dt class="font-medium text-stone-700 min-w-[8.5rem]">Custom CSS</dt>
                        <dd>CSS injected as a <code class="bg-stone-100 px-1 rounded">&lt;style&gt;</code> block on every page that shows one of this category's templates: the detail page, its cards anywhere, hover cards, the lightbox, list headers and footers, and MRQL result cards. Styles every slot above</dd>
                    </div>
                </dl>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Shortcodes</h3>
                <p class="text-xs text-stone-600 mt-1">Type <code class="bg-stone-100 px-1 rounded">[</code> in any template editor for autocomplete; hover a shortcode for its full attribute list.</p>
                <div class="mt-1 space-y-3 text-xs">
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[meta path="dotted.path"]</code>
                        &mdash; render a metadata field value. Renders an element by default (schema-aware, optionally editable); add <code class="bg-stone-100 px-1 rounded">inline="true"</code> for the bare value, which is what an HTML attribute needs.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">path</b> (required) dot-notation into Meta JSON
                            &middot; <b class="text-stone-500">inline</b>="true" render the bare value instead of the element &mdash; the only form usable inside an HTML attribute
                            &middot; <b class="text-stone-500">editable</b>="true" show edit button (ignored with inline)
                            &middot; <b class="text-stone-500">hide-empty</b>="true" hide when absent
                            &middot; <b class="text-stone-500">default</b>="text" fallback when the value is missing
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            With <b class="text-stone-500">inline</b>: <b class="text-stone-500">format</b>="date|relative|currency|plural|&hellip;" a <a href="#value-formats-ref" class="underline">value format</a>
                            &middot; <b class="text-stone-500">layout</b>="Jan 2, 2006"
                            &middot; <b class="text-stone-500">raw</b>="true" skip HTML escaping (never inside an attribute &mdash; an unescaped quote closes it early)
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Inline emits the stored value, not the element's rendering of it. The display rules the
                            element applies do not apply here: a labeled enum renders its stored value and not its
                            label, a boolean renders
                            <code class="bg-stone-100 px-1 rounded">true</code>/<code class="bg-stone-100 px-1 rounded">false</code>
                            and not Yes/No, and an <code class="bg-stone-100 px-1 rounded">x-display</code> renderer does
                            not run. That is what the mode is for:
                            <code class="bg-stone-100 px-1 rounded">data-status="[meta path='status' inline='true']"</code>
                            has to carry the key a CSS rule or a script was written against, not a label an operator can
                            rename in the schema. Use the element form where you want the label.
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Escaping keeps the value inside a <i>quoted</i> attribute and no further. It does not make a
                            <code class="bg-stone-100 px-1 rounded">javascript:</code> value safe as a whole
                            <code class="bg-stone-100 px-1 rounded">href</code>, survive an
                            <code class="bg-stone-100 px-1 rounded">on*</code> handler, contain a value in an unquoted
                            attribute, or stop CSS injection in <code class="bg-stone-100 px-1 rounded">style</code>.
                            The editor warns on those four. Metadata is written by anyone who can edit the entity.
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[meta path="status"]
[meta path="camera.model" editable="true"]
[meta path="location.city" hide-empty="true"]
[meta path="camera.iso" default="Auto"]
&lt;div class="flex gap-4"&gt;
  &lt;strong&gt;Camera:&lt;/strong&gt; [meta path="camera.model"]
  &lt;strong&gt;ISO:&lt;/strong&gt; [meta path="camera.iso" hide-empty="true"]
&lt;/div&gt;
&lt;a href="/x/[meta path='slug' inline='true']" title="[meta path='blurb' inline='true']"&gt;in an attribute&lt;/a&gt;
[meta path="published" inline="true" format="date"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[datetime path="event.start" editable="true"]</code>
                        &mdash; display/edit a date or time Meta field, preserving its format and offset.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">layout</b>="January 2, 2006 at 15:04" custom display
                            &middot; <b class="text-stone-500">input-layout</b>="02/01/2006" custom storage format
                            &middot; invalid values display unchanged; editing starts at the schema default.
                        </span>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[pills path="priority" editable="true"]</code>
                        &mdash; pill selector from a schema enum; override with <code>options='["Low","Medium","High"]'</code>. Selection saves immediately.
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[property path="FieldName"]</code>
                        &mdash; render a struct field of the resource. Output is HTML-escaped by default.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">path</b> (required) field name or dot path (e.g. <span class="font-mono">Owner.Name</span>)
                            &middot; <b class="text-stone-500">raw</b>="true" skip HTML escaping &mdash; the value then becomes real markup, and whoever can edit the entity chooses it, so use it only where the field is authored by someone you would trust with this template
                            &middot; <b class="text-stone-500">format</b>="date|relative|currency|plural|&hellip;" a <a href="#value-formats-ref" class="underline">value format</a>
                            &middot; <b class="text-stone-500">layout</b>="Jan 2, 2006" custom time layout
                            &middot; <b class="text-stone-500">default</b>="text" fallback when empty
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Fields: <span class="font-mono">ID, Name, Description, CreatedAt, UpdatedAt, OriginalName, ContentType, FileSize, Width, Height, ResourceCategoryId, OwnerId, Meta</span>
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[property path="Name"]
[property path="OriginalName"]
[property path="FileSize" format="filesize"]
&lt;span class="text-stone-600"&gt;[property path="Width"]&times;[property path="Height"]&lt;/span&gt;</code></pre>
                    </div>
                    <div id="value-formats-ref">
                        <span class="font-medium text-stone-700">Value formats</span>
                        : <b class="text-stone-500">format</b>= on [property], [meta inline], [item] and [mrql value=]; the number formats also on [calc]. Each brings its own attributes. A value the format cannot read renders unchanged; in [calc] it renders default=.
                        <br><span class="text-stone-600 ml-4">
                            Time: <span class="font-mono">date datetime time</span> (<b class="text-stone-500">tz</b>)
                            &middot; <span class="font-mono">unix</span> (<b class="text-stone-500">unit</b>=s|ms, <b class="text-stone-500">tz</b>, <b class="text-stone-500">layout</b>)
                            &middot; <span class="font-mono">relative</span> 3 days ago (<b class="text-stone-500">precision</b>)
                            &middot; <span class="font-mono">age</span>
                            &middot; <span class="font-mono">duration</span> 1h 30m (<b class="text-stone-500">unit</b>, <b class="text-stone-500">style</b>=short|long|clock, <b class="text-stone-500">precision</b>)
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Numbers: <span class="font-mono">number grouped percent</span> (<b class="text-stone-500">decimals</b>, <b class="text-stone-500">thousands</b>, <b class="text-stone-500">point</b>)
                            &middot; <span class="font-mono">currency</span> (<b class="text-stone-500">code</b>=EUR, <b class="text-stone-500">symbol</b>, <b class="text-stone-500">position</b>=after)
                            &middot; <span class="font-mono">compact</span> 1.2K
                            &middot; <span class="font-mono">ordinal</span> 2nd
                            &middot; <span class="font-mono">plural</span> (<b class="text-stone-500">one</b>, <b class="text-stone-500">other</b>, <b class="text-stone-500">zero</b>)
                            &middot; <span class="font-mono">pad</span> (<b class="text-stone-500">width</b>)
                            &middot; <span class="font-mono">filesize</span>
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            Text: <span class="font-mono">yesno</span> (<b class="text-stone-500">yes</b>, <b class="text-stone-500">no</b>)
                            &middot; <span class="font-mono">upper lower title</span>
                            &middot; <span class="font-mono">truncate</span> (<b class="text-stone-500">length</b>, <b class="text-stone-500">ellipsis</b>)
                            &middot; <span class="font-mono">initials</span> (<b class="text-stone-500">max</b>)
                            &middot; <span class="font-mono">host</span> (<b class="text-stone-500">www</b>=keep)
                            &middot; <span class="font-mono">list</span> (<b class="text-stone-500">sep</b>, <b class="text-stone-500">last</b>, <b class="text-stone-500">max</b>, <b class="text-stone-500">more</b>)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[meta path="published_at" inline="true" format="unix" layout="Jan 2, 2006"]
[property path="UpdatedAt" format="relative"]
[meta path="price" inline="true" format="currency" code="EUR" position="after"]
[meta path="photo_count" inline="true" format="plural" one="photo" zero="No photos"]
[property path="Tags" format="list" max="3" last=" and "]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[excerpt words="30" more="Read more"]</code>
                        &mdash; a short plain-text preview of the resource's Description. Markdown, HTML, mentions and shortcodes are stripped (nothing in it runs), and the text is cut at a word boundary with an ellipsis. Always escaped. Never runs a query: put it inside [mrql] or [using] to preview a related entity.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">words</b>="1&ndash;200" (default 30)
                            &middot; <b class="text-stone-500">field</b>="Name" another string field instead
                            &middot; <b class="text-stone-500">path</b>="meta.path" a Meta string instead
                            &middot; <b class="text-stone-500">more</b>="Read more" link to the resource when the text was cut (not inside an attribute)
                            &middot; <b class="text-stone-500">default</b>="text" when there is nothing to show
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[excerpt words="25" more="Read more"]
[excerpt path="summary" words="15" default="No summary"]
&lt;span title="[excerpt words='25']"&gt;[property path="Name"]&lt;/span&gt;</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[calc expr="…"]</code>
                        &mdash; compute a number from <span class="font-mono">meta.path</span>, numeric fields (<span class="font-mono">property.Field</span>) and, inside [each], <span class="font-mono">item</span> / <span class="font-mono">item.path</span>. Operators <span class="font-mono">+ - * / %</span> and parentheses; functions <span class="font-mono">min max abs round coalesce</span>. Renders bare, escaped text, so it also works in quoted attributes. Never runs a query.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">decimals</b>="0&ndash;10"
                            &middot; <b class="text-stone-500">format</b>="number|grouped|percent" or a number <a href="#value-formats-ref" class="underline">value format</a> (currency, compact, duration, &hellip;)
                            &middot; <b class="text-stone-500">default</b>="text" when a value is missing or not a number, or on division by zero
                            &middot; only keys of ASCII letters, digits and _, not starting with a digit, can be referenced
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[calc expr="property.Width * property.Height / 1000000" decimals="2"]
[calc expr="meta.qty * meta.unit_price * (1 - coalesce(meta.discount, 0))" decimals="2" default="not set"]
&lt;meter min="0" max="1" value="[calc expr='meta.spent / meta.budget' default='0']" aria-label="Budget used"&gt;[calc expr='meta.spent / meta.budget' format='percent' decimals='0' default='unknown']&lt;/meter&gt;</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[mrql query='...']</code>
                        &mdash; inline MRQL query results.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">query</b> or <b class="text-stone-500">saved</b> (one required) MRQL expression or saved query name
                        </span>
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">format</b>=table|list|compact|custom
                            &middot; <b class="text-stone-500">limit</b>=20
                            &middot; <b class="text-stone-500">buckets</b>=5 (for GROUP BY)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[mrql query='type = resource AND tags = "photos"']
[mrql query='type = note AND created > -7d' format="table" limit="10"]
[mrql query='type = resource AND contentType ~ "image/*"' format="list" limit="5"]
[mrql query='type = group AND category = 3 GROUP BY meta.status' buckets="10"]
[mrql saved="recent-uploads" format="compact"]</code></pre>
                        <p class="mt-1 text-stone-600">
                            <b class="text-stone-500">scope</b>=entity|parent|root|global
                            &mdash; filter to a group subtree. Default: <code class="bg-stone-100 px-1 rounded">entity</code> (owning group).
                            An explicit <code class="bg-stone-100 px-1 rounded">SCOPE</code> clause in the query takes precedence.
                            Nests up to 10 levels deep inside Custom MRQL Result templates.
                        </p>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[conditional path="..." eq="..."]…[/conditional]</code>
                        &mdash; render the inner content only when a condition holds. Test a <b class="text-stone-500">path</b> (Meta), <b class="text-stone-500">field</b> (struct field), or <b class="text-stone-500">mrql</b> result count.
                        <br><span class="text-stone-600 ml-4">
                            Operators: <span class="font-mono">eq neq gt lt gte lte in contains matches empty not-empty</span>
                            &middot; <b class="text-stone-500">combine</b>="all"|"any" (AND / OR)
                            &middot; add <b class="text-stone-500">[elseif …]</b> / <b class="text-stone-500">[else]</b> branches
                            &middot; numbered suffixes (<span class="font-mono">path2, eq2…</span>) add conditions
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[conditional path="rating" not-empty="true"]
  Rated: [meta path="rating"]
[/conditional]
[conditional path="tier" eq="gold"]Gold[elseif path="tier" eq="silver"]Silver[else]Basic[/conditional]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[each path="arrayPath"]…[item]…[/each]</code>
                        &mdash; iterate an array in Meta, rendering the block once per element. Reference the element with <code class="bg-stone-100 px-1 rounded">[item]</code> (<code class="bg-stone-100 px-1 rounded">[item path="field"]</code> for objects, <code class="bg-stone-100 px-1 rounded">[item index="true"]</code> for its 1-based position). An optional <code class="bg-stone-100 px-1 rounded">[else]</code> branch renders when the array is empty.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[each path="ingredients"]
  &lt;li&gt;[item path="name"] &mdash; [item path="qty" default="?"]&lt;/li&gt;
[else]
  &lt;li&gt;No items&lt;/li&gt;
[/each]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[relations]</code>
                        &mdash; the entities linked to this resource: its groups and notes, as nested lists with one run per kind, each a link to the entity at the far end. A resource has no typed relations or linked resources; those kinds render a comment. Use it, not [mrql], to list linked entities. As a block, each entry renders the body, where [item] reads <span class="font-mono">Kind Type EntityType EntityID EntityName EntityCategory EntityMeta.path</span>; wrap the body in [using type-item="EntityType" id-item="EntityID"] to read the far entity in full. One page-query budget unit per kind listed.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">kind</b>="typed|links|groups|resources|notes" (links)
                            &middot; <b class="text-stone-500">type</b>="exact type name" (typed only)
                            &middot; <b class="text-stone-500">direction</b>="out|in" (out)
                            &middot; <b class="text-stone-500">limit</b>="1–100" (20)
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[relations]
[relations kind="notes"]
  &lt;a href="/note?id=[item path='EntityID']"&gt;[item path="EntityName"]&lt;/a&gt; [item path="EntityMeta.status"]
[else]No notes[/relations]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[link to="self"]</code>
                        &mdash; resolve a detail-page URL. Inline it renders just the URL; as a block it wraps its content in an anchor.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">to</b>="self|owner|root|category"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>&lt;a href="[link]" class="underline"&gt;[property path="Name"]&lt;/a&gt;
[link to="owner"]Back to group[/link]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[partial name="kebab-name"]</code>
                        &mdash; expand a reusable Template Partial by name, rendered with the current entity so its own shortcodes resolve here. Manage these under Template Partials.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[partial name="status-badge"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[lazy]…[/lazy]</code>
                        &mdash; defer the inner content: it renders on the server only when the block scrolls into view, keeping expensive shortcodes (especially [mrql]) out of the initial page load. Ideal for per-card slots on long lists.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[lazy][mrql query='type = "resource"' format="list"][/lazy]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[details summary="…"]…[/details]</code>
                        &mdash; a keyboard- and screen-reader-accessible disclosure; the inner content renders on the server only the first time it is opened.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">summary</b>="label" &nbsp; <b class="text-stone-500">open</b>="true|false"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[details summary="Nutrition"][meta path="calories"] kcal[/details]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[tabs]…[/tabs]</code>
                        &mdash; alternative sections in one place, as an accessible tab set: each [tab label="…"]…[/tab] directly inside it is one tab, and the first is open on load. Put lazy="true" on later tabs holding [mrql] or a gallery: they render on the server only when first opened. Without JavaScript the tabs show stacked under their labels.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">label</b>="name of the tab list" &middot; on [tab]: <b class="text-stone-500">label</b>="…" <b class="text-stone-500">lazy</b>="true|false"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[tabs label="Views"]
[tab label="Overview"][property path="Description"][/tab]
[tab label="Files" lazy="true"][mrql query='type = "resource"' format="list"][/tab]
[/tabs]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[inspect]</code>
                        &mdash; authoring aid for the live preview: a collapsed panel listing the Meta paths, entity fields and, at the top level of an [each] body, the element's [item] paths available at that point, each with a copyable shortcode. Renders nothing outside the preview.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">path</b>="project.budget" limits the Meta section to one subtree
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[inspect]
[inspect path="project"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[adjacent]</code>
                        &mdash; Previous and Next links to this entity's siblings in creation order: the same owner (or none) and the same category, or with series="true" the other members of a resource's Series. Only siblings the viewer may see are linked; with none it renders nothing. One page-query budget unit each, so prefer CustomHeader or CustomSidebar.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">series</b>="true|false" (resources only)
                            &middot; <b class="text-stone-500">label</b>="accessible name of the navigation landmark"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[adjacent]
[adjacent series="true" label="Pages"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[similar]</code>
                        &mdash; thumbnails of the resources that look like this one (stored perceptual-hash pairs), nearest first, each with a Duplicate or Similar badge, its distance and a Compare link. Renders nothing when there are none. Resources only; one page-query budget unit, so prefer CustomSidebar, CustomLightbox or CustomDetailFooter.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">max-distance</b>="0–11"
                            &middot; <b class="text-stone-500">limit</b>="1–24" (8)
                            &middot; <b class="text-stone-500">size</b>="sm|md|lg"
                            &middot; <b class="text-stone-500">label</b>="caption and accessible name"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[similar]
[similar max-distance="2" limit="12" size="sm" label="Possible duplicates"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[calendar]</code>
                        &mdash; one month as a grid (Monday first) of the entities an MRQL filter matches, placed by a date field: each day's count, a link to that day's list and up to 3 linked titles, with Prev/Next buttons that change the month in place. One page-query budget unit (two for a month of more than 100), so prefer CustomSidebar or CustomHeader to a per-card slot.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">mrql</b>="filter with one type = …" (required)
                            &middot; <b class="text-stone-500">date</b>="created|updated|meta.path" (created)
                            &middot; <b class="text-stone-500">month</b>="current|YYYY-MM"
                            &middot; <b class="text-stone-500">scope</b>="global|parent|root|ID"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[calendar mrql='type = "resource"' date="created" scope="parent"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[pivot]</code>
                        &mdash; a cross-tab of two fields over the entities an MRQL filter matches: a count (or a sum) in each cell, with row, column and grand totals, and each count linking to the MRQL page for exactly that cell. One aggregated query and one page-query budget unit, so prefer CustomHeader or CustomSidebar to a per-card slot.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">query</b>="filter with one type = &hellip;" (required)
                            &middot; <b class="text-stone-500">rows</b>, <b class="text-stone-500">cols</b>="meta.path|field|owner|tags|created.year" (required)
                            &middot; <b class="text-stone-500">value</b>="count|sum" with <b class="text-stone-500">field</b>
                            &middot; <b class="text-stone-500">scope</b>="global|parent|root|ID"
                            &middot; <b class="text-stone-500">max-rows</b>="1&ndash;50" (20)
                            &middot; <b class="text-stone-500">max-cols</b>="1&ndash;20" (10)
                            &middot; <b class="text-stone-500">rows-label</b>, <b class="text-stone-500">cols-label</b>, <b class="text-stone-500">caption</b>
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[pivot query="type = resource" rows="contentType" cols="created.year" scope="parent"]
[pivot query="type = resource" rows="contentType" cols="owner" value="sum" field="fileSize" scope="parent"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[reload]</code>
                        &mdash; a button that re-renders content in place, without navigating. It refreshes the innermost [lazy], [details] or [autorefresh] block around it, or the whole custom-content slot when it sits outside both. Self-closing renders a circular-arrow icon; wrap a body to use that as the button face instead.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">label</b>="accessible name"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[lazy][reload label="Refresh tasks"][mrql query='type = "note"' format="list"][/lazy]
[reload]Refresh[/reload]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[autorefresh]…[/autorefresh]</code>
                        &mdash; re-renders its body in place whenever an inline editor ([meta], [pills] or [datetime] with editable) saves this entity, or saves anything inside the block. Wrap only what depends on the edited values: an editor inside the body closes when it refreshes. Share pages and the live preview render it once.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">on</b>="edit"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[pills path="status" editable="true"]
[autorefresh][conditional path="status" eq="done"]Done[/conditional][/autorefresh]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[action plugin="…" name="…"]</code>
                        &mdash; a button that runs a plugin action (mah.action) on this entity as the person who clicks it, with the action's confirmation first. When the run succeeds it refreshes the [autorefresh] blocks for this entity and the one it sits in. Renders nothing for viewers who cannot run the action, in Descriptions under login, on share pages and in the live preview.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">plugin</b>="name" &nbsp; <b class="text-stone-500">name</b>="action id" &nbsp; <b class="text-stone-500">label</b>="button text" &nbsp; <b class="text-stone-500">confirm</b>="question" &nbsp; <b class="text-stone-500">param-&lt;name&gt;</b>="value"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[action plugin="fal-ai" name="upscale" label="Upscale (Topaz)" param-model="topaz"]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[using type="group" id="…"]…[else]…[/using]</code>
                        &mdash; render the body with another group, resource or note as the entity, so every shortcode inside reads that entity. Name the target with exactly one source. An optional <code class="bg-stone-100 px-1 rounded">[else]</code> branch renders when there is no target or you cannot see it.
                        <br><span class="text-stone-600 ml-4">
                            <b class="text-stone-500">id</b>="42" &nbsp; <b class="text-stone-500">id-path</b>="meta.path" &nbsp; <b class="text-stone-500">id-prop</b>="OwnerId" &nbsp; <b class="text-stone-500">rel</b>="owner|root" &nbsp; <b class="text-stone-500">query</b>="MRQL" &nbsp; <b class="text-stone-500">type</b>="group|resource|note"
                        </span>
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[using rel="owner"]
  &lt;a href="[link]"&gt;[property path="Name"]&lt;/a&gt;: [meta path="status" inline="true"]
[else]
  No owner
[/using]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[comment]…[/comment]</code>
                        &mdash; comment out part of the template. The server removes everything inside before any shortcode runs, so none of it is rendered. An HTML comment still runs its shortcodes and is sent to the browser. Comments nest; the opener accepts attributes such as reason="…" and ignores them; it ends at its first ] and fits on one line.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[comment reason="old sidebar"]
  &lt;aside&gt;[mrql query='type = "note"' format="list"]&lt;/aside&gt;
[/comment]</code></pre>
                    </div>
                    <div>
                        <code class="bg-stone-100 px-1 rounded">[plugin:name:shortcode attr="val"]</code>
                        &mdash; render a plugin-provided shortcode. See each plugin's docs page for available shortcodes.
                        <pre class="mt-1 bg-stone-50 border border-stone-200 rounded p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words"><code>[plugin:meta-editors:star-rating path="rating"]
[plugin:meta-editors:slider path="progress" min="0" max="100"]</code></pre>
                    </div>
                </div>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">HTML &amp; Styling</h3>
                <p class="text-xs">Raw HTML and <a href="https://tailwindcss.com/docs" target="_blank" rel="noopener" class="text-amber-700 hover:text-amber-900 underline">Tailwind CSS</a> utility classes are fully supported.</p>
            </div>
            <div>
                <h3 class="font-semibold text-stone-700">Alpine.js</h3>
                <p class="text-xs">
                    An <code class="bg-stone-100 px-1 rounded">entity</code> variable with the full resource object is available at render time, e.g.
                    <code class="bg-stone-100 px-1 rounded">x-text="entity.Name"</code> or
                    <code class="bg-stone-100 px-1 rounded">x-show="entity.Meta?.status"</code>.
                </p>
            </div>
        </div>

        {% include "/partials/form/templatePreviewContext.tpl" %}
        {% include "/partials/form/templateBundleGenerate.tpl" with carrier="resourceCategory" %}
        <details class="template-cluster" data-template-cluster="CustomHeader" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Header</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomHeader', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Header and CSS" name="CustomHeader" field_id="CustomHeader" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Header" name="CustomHeader" value=resourceCategory.CustomHeader mode="html" description="Top of the resource detail page, above the description." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Header CSS" name="CustomHeaderCSS" value=resourceCategory.CustomHeaderCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomHeader" label="Custom Header" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomDetailFooter" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Detail Footer</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomDetailFooter', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Detail Footer and CSS" name="CustomDetailFooter" field_id="CustomDetailFooter" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Detail Footer" name="CustomDetailFooter" value=resourceCategory.CustomDetailFooter mode="html" description="Bottom of the resource detail page, below every built-in section." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Detail Footer CSS" name="CustomDetailFooterCSS" value=resourceCategory.CustomDetailFooterCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomDetailFooter" label="Custom Detail Footer" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomSidebar" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Sidebar</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomSidebar', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Sidebar and CSS" name="CustomSidebar" field_id="CustomSidebar" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Sidebar" name="CustomSidebar" value=resourceCategory.CustomSidebar mode="html" description="The resource detail page sidebar. Also the lightbox panel, unless Custom Lightbox is set." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Sidebar CSS" name="CustomSidebarCSS" value=resourceCategory.CustomSidebarCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomSidebar" label="Custom Sidebar" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomPreview" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Preview</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomPreview', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Preview and CSS" name="CustomPreview" field_id="CustomPreview" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Preview" name="CustomPreview" value=resourceCategory.CustomPreview mode="html" description="Sidebar, directly above the built-in preview image — for file types it cannot show (PDF, 3D, audio, an embed). It adds to the preview image rather than replacing it." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Preview CSS" name="CustomPreviewCSS" value=resourceCategory.CustomPreviewCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomPreview" label="Custom Preview" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomLightbox" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Lightbox</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomLightbox', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Lightbox and CSS" name="CustomLightbox" field_id="CustomLightbox" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Lightbox" name="CustomLightbox" value=resourceCategory.CustomLightbox mode="html" description="The lightbox details panel, which is dark and narrow. Falls back to Custom Sidebar when empty." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Lightbox CSS" name="CustomLightboxCSS" value=resourceCategory.CustomLightboxCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomLightbox" label="Custom Lightbox" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomSummary" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Summary</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomSummary', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Summary and CSS" name="CustomSummary" field_id="CustomSummary" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Summary" name="CustomSummary" value=resourceCategory.CustomSummary mode="html" description="On resource cards in list views, below the title." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Summary CSS" name="CustomSummaryCSS" value=resourceCategory.CustomSummaryCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomSummary" label="Custom Summary" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomAvatar" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Avatar</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomAvatar', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Avatar and CSS" name="CustomAvatar" field_id="CustomAvatar" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Avatar" name="CustomAvatar" value=resourceCategory.CustomAvatar mode="html" description="Shown next to the category name on resource cards. Resources keep their thumbnail — there is no initials avatar to replace." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Avatar CSS" name="CustomAvatarCSS" value=resourceCategory.CustomAvatarCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomAvatar" label="Custom Avatar" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomHoverCard" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Hover Card</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomHoverCard', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Hover Card and CSS" name="CustomHoverCard" field_id="CustomHoverCard" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Hover Card" name="CustomHoverCard" value=resourceCategory.CustomHoverCard mode="html" description="The hover card shown when a resource link is hovered. Falls back to Custom Summary when empty, so set it only when hover should differ from the card." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Hover Card CSS" name="CustomHoverCardCSS" value=resourceCategory.CustomHoverCardCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomHoverCard" label="Custom Hover Card" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomPanelSummary" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Panel Summary</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomPanelSummary', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Panel Summary and CSS" name="CustomPanelSummary" field_id="CustomPanelSummary" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Panel Summary" name="CustomPanelSummary" value=resourceCategory.CustomPanelSummary mode="html" description="Replaces Custom Summary on resource cards inside another entity's detail page panels. Falls back to Custom Summary when empty, so set it only when those cards should differ from the list card." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Panel Summary CSS" name="CustomPanelSummaryCSS" value=resourceCategory.CustomPanelSummaryCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomPanelSummary" label="Custom Panel Summary" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomCell" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom Table Cell</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomCell', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom Table Cell and CSS" name="CustomCell" field_id="CustomCell" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Table Cell" name="CustomCell" value=resourceCategory.CustomCell mode="html" description="One extra cell per row in the resources details table, and only when the list is filtered to exactly this category. Output the cell body, not a &lt;td&gt;." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom Table Cell CSS" name="CustomCellCSS" value=resourceCategory.CustomCellCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomCell" label="Custom Table Cell" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomListHeader" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom List Header</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomListHeader', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom List Header and CSS" name="CustomListHeader" field_id="CustomListHeader" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom List Header" name="CustomListHeader" value=resourceCategory.CustomListHeader mode="html" description="Top of resource list pages filtered to exactly this category. Rendered against the category itself, not a resource: [property path=&quot;Name&quot;] is the category name, [meta] is empty, and [mrql] runs at global scope." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom List Header CSS" name="CustomListHeaderCSS" value=resourceCategory.CustomListHeaderCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomListHeader" label="Custom List Header" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomListFooter" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom List Footer</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomListFooter', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom List Footer and CSS" name="CustomListFooter" field_id="CustomListFooter" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom List Footer" name="CustomListFooter" value=resourceCategory.CustomListFooter mode="html" description="Bottom of resource list pages filtered to exactly this category, below the results. Rendered against the category itself, not a resource: [property path=&quot;Name&quot;] is the category name, [meta] is empty, and [mrql] runs at global scope." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom List Footer CSS" name="CustomListFooterCSS" value=resourceCategory.CustomListFooterCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomListFooter" label="Custom List Footer" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomMRQLResult" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Custom MRQL Result</summary>
        <p class="text-xs text-stone-500">Generate updates this template and its CSS together. Review both before saving.</p>
        <div x-data="templateGeneration({ fieldName: 'CustomMRQLResult', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Custom MRQL Result and CSS" name="CustomMRQLResult" field_id="CustomMRQLResult" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom MRQL Result" name="CustomMRQLResult" value=resourceCategory.CustomMRQLResult mode="html" description="Server-rendered in [mrql] results. Shortcodes work; Alpine directives do not." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom MRQL Result CSS" name="CustomMRQLResultCSS" value=resourceCategory.CustomMRQLResultCSS mode="css" description="Global styles for this template slot. Use distinctive class names to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomMRQLResult" label="Custom MRQL Result" %}
        </details>
        <details class="template-cluster" data-template-cluster="CustomEntityPickerResult" @template-slot-changed="$el.open = true" @input="$el.open = true">
        <summary>Entity Picker Result</summary>
        <div x-data="templateGeneration({ fieldName: 'CustomEntityPickerResult', mode: 'html' })">
        {% include "/partials/form/templateGenerationControls.tpl" with title="Entity Picker Result and CSS" name="CustomEntityPickerResult" field_id="CustomEntityPickerResult" %}
        </div>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Entity Picker Result" name="CustomEntityPickerResult" value=resourceCategory.CustomEntityPickerResult mode="html" description="Content of one resource result in the entity picker. Leave empty for the default card. The host owns selection controls; use shortcodes, not Alpine directives." shortcodes=true generate=false %}
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Entity Picker Result CSS" name="CustomEntityPickerResultCSS" value=resourceCategory.CustomEntityPickerResultCSS mode="css" description="Global styles loaded with shared CustomCSS in the picker. Target .entity-picker-result to avoid affecting other page content." shortcodes=true generate=false %}
        {% include "/partials/form/slotPreview.tpl" with slot="CustomEntityPickerResult" label="Entity Picker Result" %}
        </details>
        {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Custom CSS" name="CustomCSS" value=resourceCategory.CustomCSS mode="css" description="Injected as a &lt;style&gt; block on every page that shows one of this category's templates: the detail page, its cards anywhere, hover cards, the lightbox, list headers and footers, and MRQL result cards. Styles every slot above." shortcodes=true generate=true %}
        <div class="flex flex-wrap justify-end gap-2">{% include "/partials/form/slotHistoryButton.tpl" with slot="CustomCSS" label="Custom CSS" %}</div>
    </section>
    {% include "/partials/form/slotHistoryDialog.tpl" %}
    {% endwith %}

    <section id="editor-metadata" aria-labelledby="editor-metadata-h" class="scroll-mt-12">
        <h2 id="editor-metadata-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Metadata</h2>
        {# Findings 19/101: `flex-1` is `flex: 1 1 0%` with the flex default          #}
        {# min-width:auto, so this column could not shrink below the CodeMirror        #}
        {# editor's min-content width — measured 1098px wide inside a 358px row, which #}
        {# is what made body.scrollWidth 1198 against a 390px viewport while html and  #}
        {# body are both overflow-x:hidden, so nothing past x=390 could be reached at  #}
        {# all. min-w-0 lets it shrink; flex-wrap drops the Visual Editor button onto  #}
        {# its own row rather than off the side.                                       #}
        <div class="flex flex-wrap gap-2 items-start">
            <div class="flex-1 min-w-0 basis-full sm:basis-0">
                {% include "/partials/form/createFormCodeEditorInput.tpl" with title="Meta JSON Schema" name="MetaSchema" value=resourceCategory.MetaSchema mode="json" id="rcMetaSchemaTextarea" generate=true %}
            </div>
            {% include "/partials/form/schemaEditorModal.tpl" with textareaId="rcMetaSchemaTextarea" %}
        </div>

        {% include "/partials/form/metadataIndexes.tpl" with metadataIndexes=resourceCategory.MetadataIndexes %}
    </section>


    <section id="editor-layout" aria-labelledby="editor-layout-h">
        <h2 id="editor-layout-h" tabindex="-1" class="text-lg font-semibold font-mono text-stone-900 border-b border-stone-300 pb-1 mt-10 mb-4 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-600">Section visibility</h2>
        {% include "/partials/sectionConfigForm.tpl" with sectionConfigValue=resourceCategory.SectionConfig sectionConfigType="resource" %}
    </section>

    {% include "/partials/form/createFormSubmit.tpl" %}
</form>
{% endblock %}
