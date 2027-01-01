package shortcodes

import "sync"

// BlockCapability describes whether a shortcode may or must use the paired
// block form ([name]...[/name]) versus the self-closing inline form ([name ...]).
type BlockCapability string

const (
	// BlockNo — inline-only. A closing tag is an error (e.g. [meta], [property]).
	BlockNo BlockCapability = "no"
	// BlockOptional — may be inline or block (e.g. [mrql]).
	BlockOptional BlockCapability = "optional"
	// BlockRequired — must be a block; the inline form renders nothing
	// (e.g. [conditional]).
	BlockRequired BlockCapability = "required"
)

// DocAttr describes a single shortcode attribute for documentation, linting,
// and autocomplete.
type DocAttr struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Default     string `json:"default,omitempty"`
	Description string `json:"description"`
	// Enum lists the closed set of valid values, when the attribute accepts a
	// fixed vocabulary (used for attr-value autocomplete). Empty means open.
	Enum []string `json:"enum,omitempty"`
	// Wildcard marks a prefix-matched attribute family, e.g. Name "param-"
	// matches "param-tag", "param-since", etc.
	Wildcard bool `json:"wildcard,omitempty"`
	// ValueModeEnum is the closed set for this attribute when the shortcode
	// also has value= ([mrql]'s format: the value formats instead of layouts).
	ValueModeEnum []string `json:"valueModeEnum,omitempty"`
}

// DocExample is a usage example for a shortcode.
type DocExample struct {
	Title string `json:"title,omitempty"`
	Code  string `json:"code"`
	Notes string `json:"notes,omitempty"`
}

// BuiltinDoc documents one built-in shortcode (meta, datetime, pills,
// property, excerpt, calc, mrql, conditional, link, each, item, partial, lazy,
// details, tabs, reload, autorefresh, action, using, inspect, adjacent,
// similar, thumbnail, gallery, calendar, pivot, chart, relations, comment).
type BuiltinDoc struct {
	Name        string          `json:"name"`
	Syntax      string          `json:"syntax"`
	Description string          `json:"description"`
	IsBlock     BlockCapability `json:"isBlock"`
	Attrs       []DocAttr       `json:"attrs"`
	Examples    []DocExample    `json:"examples"`
}

// BuiltinDocs returns machine-readable documentation for the built-in
// shortcodes. It is the single source of truth for both the docs endpoint and
// the linter's KnownShortcodes, so lint rules stay in sync with the docs.
//
// The table is built once (lint calls this per request) and each caller gets
// its own copy, so a caller that edits the result cannot change the next one.
func BuiltinDocs() []BuiltinDoc {
	builtinDocsOnce.Do(func() { builtinDocsCache = withValueFormatDocs(builtinDocsBase()) })
	return cloneBuiltinDocs(builtinDocsCache)
}

var (
	builtinDocsOnce  sync.Once
	builtinDocsCache []BuiltinDoc
)

func cloneBuiltinDocs(in []BuiltinDoc) []BuiltinDoc {
	out := make([]BuiltinDoc, len(in))
	for i, d := range in {
		d.Attrs = append([]DocAttr(nil), d.Attrs...)
		for j := range d.Attrs {
			d.Attrs[j].Enum = append([]string(nil), d.Attrs[j].Enum...)
			d.Attrs[j].ValueModeEnum = append([]string(nil), d.Attrs[j].ValueModeEnum...)
		}
		d.Examples = append([]DocExample(nil), d.Examples...)
		out[i] = d
	}
	return out
}

func builtinDocsBase() []BuiltinDoc {
	return []BuiltinDoc{
		{
			Name:        "meta",
			Syntax:      `[meta path="..."]`,
			Description: "Renders a value from the entity's Meta JSON at a dot-notation path. Optionally editable inline. By default it renders a <meta-shortcode> element, which cannot go inside an HTML attribute — use inline=\"true\" there to emit the bare value instead.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: true, Description: "Dot-notation path into the entity Meta, e.g. cooking.time."},
				{Name: "inline", Type: "boolean", Default: "false", Description: "When true, renders the bare value instead of the element — the only form usable inside an HTML attribute. Output is HTML-escaped unless raw is set, which keeps a value containing a quote inside a QUOTED attribute and nothing more — it does not make a javascript: URL safe in href, survive an on* handler, or contain a value in an unquoted attribute. The linter warns on those four shapes. format/layout/default/hide-empty apply as they do on [item]; editable is ignored, there being no widget to edit. What is emitted is the stored value, not the element's rendering of it: the display rules the element applies do not apply here, so a labeled enum renders its stored value and not its label, a boolean renders true/false and not Yes/No, and an x-display renderer does not run. That is what the mode is for, since the reason to reach for it is an attribute, a URL or a script: data-status=\"[meta path='status' inline='true']\" has to carry the key those were written against, not a label an operator can rename in the schema. Use the element form where you want the label.", Enum: []string{"true", "false"}},
				{Name: "editable", Type: "boolean", Default: "false", Description: "When true, renders an inline editor for the value. Ignored when inline is set.", Enum: []string{"true", "false"}},
				{Name: "raw", Type: "boolean", Default: "false", Description: "With inline, skips HTML escaping — same meaning as on [property] and [item]. Do not use inside an attribute: an unescaped quote closes it early. No effect without inline.", Enum: []string{"true", "false"}},
				{Name: "format", Type: "enum", Required: false, Description: "With inline, post-processes the value like [property]: date/datetime/time for timestamps (including RFC3339 strings, which is how a time lands in Meta), filesize for byte counts. No effect without inline.", Enum: []string{"date", "datetime", "time", "filesize"}},
				{Name: "layout", Type: "string", Required: false, Description: "With inline, a custom Go time layout (e.g. Jan 2, 2006) for a time value. Wins over date/datetime/time and reshapes unix; the other new value formats ignore it, while filesize, an unknown format and no format keep the older rule that it applies to any time value. No effect without inline."},
				{Name: "hide-empty", Type: "boolean", Default: "false", Description: "When true, renders nothing if the value is empty.", Enum: []string{"true", "false"}},
				{Name: "default", Type: "string", Required: false, Description: "Text rendered in place of the empty state when the value is missing. Ignored when hide-empty is set (hide wins)."},
			},
			Examples: []DocExample{
				{Title: "Show a meta value", Code: `[meta path="cooking.time"]`},
				{Title: "Editable field", Code: `[meta path="rating" editable="true"]`},
				{Title: "Fallback for missing value", Code: `[meta path="rating" default="Unrated"]`},
				{Title: "Inside an HTML attribute", Code: `<a href="/x/[meta path='slug' inline='true']" title="[meta path='blurb' inline='true']">Open</a>`},
				{Title: "Formatted inline value", Code: `[meta path="published" inline="true" format="date"]`},
			},
		},
		{
			Name:        "datetime",
			Syntax:      `[datetime path="..."]`,
			Description: "Displays and optionally edits a date/time Meta field. Preserves its stored date/time format and timezone offset; invalid values display unchanged and the editor starts from the field's schema default (or empty).",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: true, Description: "Dot-notation path into the entity Meta."},
				{Name: "editable", Type: "boolean", Default: "false", Description: "Enable the date/time picker with Save and Cancel.", Enum: []string{"true", "false"}},
				{Name: "layout", Type: "string", Description: "Custom display layout using Go tokens, e.g. January 2, 2006 at 15:04. Defaults to the stored format."},
				{Name: "input-layout", Type: "string", Description: "Custom storage layout for parsing and saving, e.g. 02/01/2006 15:04. Otherwise detects ISO dates, times and timestamps, then uses the schema format."},
				{Name: "hide-empty", Type: "boolean", Default: "false", Description: "Hide empty values outside edit mode.", Enum: []string{"true", "false"}},
				{Name: "default", Type: "string", Description: "Display text for empty values. Editor defaults come from the field schema."},
			},
			Examples: []DocExample{
				{Title: "Display a date/time", Code: `[datetime path="event.start"]`},
				{Title: "Edit a date/time", Code: `[datetime path="event.start" editable="true"]`},
				{Title: "Custom display", Code: `[datetime path="event.start" layout="January 2, 2006 at 15:04"]`},
				{Title: "Custom storage", Code: `[datetime path="deadline" editable="true" input-layout="02/01/2006"]`},
			},
		},
		{
			Name:        "pills",
			Syntax:      `[pills path="..." editable="true"]`,
			Description: "Displays a Meta field as a pill selector. Choices come from the field's enum or labeled oneOf schema unless options supplies a manual JSON array. The selected entry uses its x-color as a background tint and dark text color, defaulting to purple. Selecting a choice saves immediately when editable is true. Values retain their JSON types; public shares are read-only.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: true, Description: "Dot-notation path into the entity Meta."},
				{Name: "editable", Type: "boolean", Default: "false", Description: "Save immediately when a pill is selected.", Enum: []string{"true", "false"}},
				{Name: "options", Type: "string", Description: "Manual JSON array of scalar values or {value, label} objects. Overrides schema options. Values may be strings, numbers, booleans or null."},
				{Name: "hide-empty", Type: "boolean", Default: "false", Description: "Hide the selector when the stored value is empty. Leave false to allow setting an empty field.", Enum: []string{"true", "false"}},
			},
			Examples: []DocExample{
				{Title: "Schema enum", Code: `[pills path="priority" editable="true"]`},
				{Title: "Manual choices", Code: `[pills path="priority" editable="true" options='["Low","Medium","High"]']`},
				{Title: "Labels and typed values", Code: `[pills path="priority" editable="true" options='[{"value":1,"label":"Low"},{"value":2,"label":"Medium"},{"value":3,"label":"High"}]']`},
			},
		},
		{
			Name:        "property",
			Syntax:      `[property path="..."]`,
			Description: "Renders a scalar property of the entity itself (a struct field such as Name or Description), HTML-escaped by default. The path may traverse related structs and slices with dot notation (e.g. Owner.Name, Tags.0.Name). An Owner, Tags or (for resources) Series path that the page has not loaded loads that relation in one step for all cards of the page, or in [mrql] and [using] for all results, for one unit of the page query budget; Groups, Notes and Resources are never loaded there, use [relations]. A relation that could not be loaded renders a visible error, never the default.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: true, Description: "Entity field name or dot path, e.g. Name, Owner.Name, or Tags.0.Name."},
				{Name: "raw", Type: "boolean", Default: "false", Description: "When true, output is not HTML-escaped.", Enum: []string{"true", "false"}},
				{Name: "default", Type: "string", Required: false, Description: "Text rendered when the resolved value is empty."},
				{Name: "format", Type: "enum", Required: false, Description: "Post-processes the value. date/datetime/time format time fields; filesize humanizes integer byte counts. Unknown values and non-matching types pass through unchanged.", Enum: []string{"date", "datetime", "time", "filesize"}},
				{Name: "layout", Type: "string", Required: false, Description: "Custom Go time layout for time fields (e.g. Jan 2, 2006). Wins over date/datetime/time and reshapes unix; the other new value formats ignore it, while filesize, an unknown format and no format keep the older rule that it applies to any time value."},
			},
			Examples: []DocExample{
				{Title: "Entity name", Code: `[property path="Name"]`},
				{Title: "Related field", Code: `[property path="Owner.Name" default="Unassigned"]`},
				{Title: "Formatted date", Code: `[property path="CreatedAt" format="date"]`},
				{Title: "Tag names in query results", Code: `[mrql query="type = note"]<li>[property path="Name"]: [property path="Tags" format="list" default="no tags"]</li>[/mrql]`},
			},
		},
		{
			Name:        "excerpt",
			Syntax:      `[excerpt words="30"]`,
			Description: "Renders a short plain-text preview of the entity's Description, another string field (field=) or a Meta string (path=). It strips template comments and shortcodes without running them and shows mentions as their names. Bare Markdown link and image labels (including trailing whitespace) are preserved for Markdown. After Markdown conversion it drops HTML comments, tags and all attributes (including image alt text), and skips the contents of script, style, textarea, title, xmp, iframe, noembed, noframes, noscript, plaintext, template and elements with a hidden attribute. It does not apply CSS or other browser visibility rules. Text is cut to words= words and at most 12 Unicode code points per word, backing up over partial accents and joined emoji, then followed by an ellipsis when cut. Only the first 16 KiB is read; any preview from a longer source ends in an ellipsis. Text, including default=, is always HTML-escaped. Without more=, use it in text or inert quoted attributes (title, data-*, aria-label), not script-bearing attributes. A nonblank more= in an attribute name or value is a lint error because it can emit link markup. It never loads data: use it inside [using] or [mrql] to preview a related entity.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "words", Type: "number", Default: "30", Description: "Maximum number of words, a whole number from 1 to 200. Anything else falls back to 30; above 200 is clamped to 200."},
				{Name: "field", Type: "string", Default: "Description", Description: "One string field of this entity, e.g. Name or OriginalName. No dot paths: preview a related entity through [using]. Credential fields stay empty unless the reader may see them, as with [property]. Cannot be combined with path."},
				{Name: "path", Type: "string", Description: "Dot-notation path to a string in the entity Meta, e.g. recipe.intro. Any other JSON type renders the default. Cannot be combined with field."},
				{Name: "more", Type: "string", Description: "Visible label of a link to the entity's detail page, shown only when the text was cut. Its accessible name adds the entity's name (\"Read more: Sunset\"). Left out inside a [reload] button face, in hover cards and on the public share page."},
				{Name: "default", Type: "string", Description: "Text rendered, HTML-escaped, when there is no text to preview, including a source that is empty once stripped."},
			},
			Examples: []DocExample{
				{Title: "Description preview", Code: `[excerpt]`},
				{Title: "With a link", Code: `[excerpt words="20" more="Read more"]`},
				{Title: "A Meta string", Code: `[excerpt path="recipe.intro" words="15" default="No intro"]`},
				{Title: "Related notes", Code: `[mrql query="type = note ORDER BY updated DESC" limit="5"]<p><b>[property path="Name"]</b> [excerpt words="12"]</p>[/mrql]`},
				{Title: "Inside an attribute", Code: `<span title="[excerpt words='25']">[property path="Name"]</span>`, Notes: "Only without more=, which adds a link."},
			},
		},
		{
			Name:        "calc",
			Syntax:      `[calc expr="..."]`,
			Description: "Computes a number from this entity's Meta (meta.<path>), its numeric fields (property.<Path>) and, at the top level of the item branch of [each] or [relations] or in a [conditional] there, the current element (item or item.<path>), with + - * / % and parentheses and the functions min, max, abs, round(x[, digits]) and coalesce(a, b, …). It renders the bare number by default, so it works in text, table cells and quoted attributes such as <meter value=\"…\">; another format can add text (1h 30m, a currency symbol, plural words, separators), HTML-escaped, so quote the attribute. A Meta string counts only when it is wholly a decimal number of at most 64 bytes; a missing or non-numeric operand, division by zero or overflow gives no value, which renders the default unless coalesce catches it. A syntax error, an unknown name, a bad format or a bad decimals with number, grouped, percent or no format renders an error marker. It never runs a query. Only Meta keys of ASCII letters, digits and _ that do not start with a digit can be referenced. Limits: 512 bytes, 128 tokens, 32 levels of nesting, 32 references.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "expr", Type: "string", Required: true, Description: "The expression, e.g. meta.qty * meta.unit_price. Names are case-sensitive; numbers are plain decimals with no exponent. An item operand has no value outside the top-level item branch of [each] or [relations], including inside another block or in [else]."},
				{Name: "decimals", Type: "number", Description: "A whole number from 0 to 10: round half away from zero to exactly that many fraction digits, keeping trailing zeros (10 gives 10.00). Unset, number, grouped and percent round to 10 digits and drop trailing zeros; currency defaults to the code's decimals and compact to one digit. Only number, grouped, percent, currency and compact read it. An invalid value is an error marker with number, grouped, percent or no format, and is ignored with the other formats."},
				{Name: "format", Type: "enum", Default: "number", Description: "number is a plain decimal (1234567.89); grouped puts a comma between every three integer digits (1,234,567.89, not locale-aware); percent multiplies by 100 and appends % (0.256 gives 25.6%).", Enum: []string{"number", "grouped", "percent"}},
				{Name: "default", Type: "string", Description: "Text rendered, HTML-escaped and as written, when the expression has no numeric result or the format cannot show the result (pad on a fraction, unix out of range). Empty by default. Prefer words such as \"not set\" over a lone dash where the reader needs to know why the value is missing."},
			},
			Examples: []DocExample{
				{Title: "Line total", Code: `[calc expr="meta.qty * meta.unit_price" decimals="2"]`},
				{Title: "Optional discount", Code: `[calc expr="meta.qty * meta.unit_price * (1 - coalesce(meta.discount, 0))" decimals="2" default="not set"]`},
				{Title: "Inside [each]", Code: "<table>\n  <caption>Invoice lines</caption>\n  <tr><th scope=\"col\">Item</th><th scope=\"col\">Total</th></tr>\n  [each path=\"lines\"]\n  <tr><td>[item path=\"name\"]</td><td>[calc expr=\"item.qty * item.price\" decimals=\"2\"]</td></tr>\n  [/each]\n</table>"},
				{Title: "Percent in a meter", Code: `<meter min="0" max="1" value="[calc expr='meta.spent / meta.budget' default='0']" aria-label="Budget used">[calc expr='meta.spent / meta.budget' format='percent' decimals='0' default='unknown']</meter>`, Notes: "The aria-label names the meter and the fallback text carries the value, so the number is not conveyed by the bar alone."},
			},
		},
		{
			Name:        "mrql",
			Syntax:      `[mrql query="..."]`,
			Description: "Runs an MRQL query and renders the results. Provide either an inline query or a saved query name. Set value= for a single inline scalar, or wrap a block body for a custom item template with optional [header]/[footer]/[else] slots. [else] is a divider with no closing tag: write [else]…[/mrql], never [else]…[/else].",
			IsBlock:     BlockOptional,
			Attrs: []DocAttr{
				{Name: "query", Type: "string", Required: false, Description: "Inline MRQL expression. Required unless saved is set. $this.id, $this.name, $this.owner, $this.category and $this.meta.<path> are values of the entity the tag renders for. $this.owner and $this.category are IDs. With no value (no such key, no owner) the query does not run and the result is empty. $this does not work in CustomListHeader, CustomListFooter, CustomListEmpty, CustomFormGuide or CustomCellHeader, which have no current entity."},
				{Name: "saved", Type: "string", Required: false, Description: "Name of a saved MRQL query. Required unless query is set."},
				{Name: "value", Type: "string", Required: false, Description: "Inline scalar mode: renders a single escaped value with no wrapper. Use \"total\" for the number of matches (limit, and LIMIT or OFFSET in the query, do not change it), \"count\" for the number of returned rows (capped by limit), or a column name from an aggregated result. Conflicts with a block body."},
				{Name: "format", Type: "enum", Default: "auto", Description: "Result layout, or (with value=) the scalar's format like [property]: date/datetime/time/filesize. Auto-resolves to custom templates when available.", Enum: []string{"table", "list", "compact", "custom"}},
				{Name: "layout", Type: "string", Required: false, Description: "Custom Go time layout for a value= time scalar (e.g. Jan 2, 2006). Wins over date/datetime/time and reshapes unix; the other new value formats ignore it, while filesize, an unknown format and no format keep the older rule that it applies to any time value."},
				{Name: "columns", Type: "string", Required: false, Description: "With format=\"table\": up to 12 comma-separated columns. Every MRQL field of the entity, spelled as in the query, plus type, meta.<path> and <relation>.count. For an aggregated query, its output columns. Each owner, relation or count column loads once for all rows, for one unit of the page query budget."},
				{Name: "labels", Type: "string", Required: false, Description: "With columns: comma-separated headers by position. An empty one keeps the default header."},
				{Name: "limit", Type: "number", Default: "20", Description: "Maximum number of results. It replaces a LIMIT in the query."},
				{Name: "buckets", Type: "number", Default: "5", Description: "Bucket count for grouped (GROUP BY) results."},
				{Name: "scope", Type: "enum", Default: "entity", Description: "Group subtree to scope results to: entity (the current entity's group), parent, root, global, or a numeric group ID.", Enum: []string{"entity", "parent", "root", "global"}},
				{Name: "link-all", Type: "boolean", Default: "false", Description: "Appends a default \"View all →\" link (after results, before a custom [footer]) to the /mrql page for this query. In [header]/[footer]/[else] slots, the {link-all} placeholder expands to the bare URL.", Enum: []string{"true", "false"}},
				{Name: "pager", Type: "boolean", Default: "false", Description: "Shows one page of limit results and, when there are more, \"Showing 21-40 of 143\" with Previous and Next buttons that swap in another page. LIMIT in the query does not cap the pages. Not with value=, GROUP BY, aggregates or ORDER BY RANDOM().", Enum: []string{"true", "false"}},
				{Name: "page", Type: "number", Default: "1", Description: "The page pager=\"true\" shows first."},
				{Name: "param-", Type: "string", Wildcard: true, Description: "Binds an MRQL $name placeholder, e.g. param-tag=\"x\" fills $tag."},
			},
			Examples: []DocExample{
				{Title: "Inline query", Code: `[mrql query='type = resource AND tags = "draft"' format="list"]`},
				{Title: "Table with chosen columns", Code: `[mrql query='type = note' format="table" columns="name, startDate, meta.status, owner" labels="Task, Due, Status, Client"]`},
				{Title: "Notes this group owns", Code: `[mrql query='type = note AND owner = $this.id' format="list"]`},
				{Title: "Others with the same Meta value", Code: `[mrql query='type = group AND meta.client = $this.meta.client AND id != $this.id' scope="global"]`, Notes: "scope=\"global\" looks everywhere; the default scope is this entity's own group and what it owns."},
				{Title: "Inline total", Code: `[mrql query='type = resource' value="total" format="plural" one="file" other="files"]`, Notes: "Every match. value=\"count\" counts returned rows only, so it never passes limit."},
				{Title: "Saved query with params", Code: `[mrql saved="recent" param-since="-7d"]`},
				{Title: "Custom item template (block)", Code: "[mrql query='type = resource' limit=\"3\"]\n  <div>[property path=\"Name\"]</div>\n[/mrql]"},
				{Title: "Page through results", Code: "[mrql query='type = note ORDER BY created DESC' limit=\"12\" pager=\"true\"]\n  <div>[link][property path=\"Name\"][/link]</div>\n[/mrql]"},
				{Title: "Header / footer / empty slots", Code: "[mrql query='type = note AND tags = \"todo\"' link-all=\"true\"]\n  [header]<h4>TODO ({count} of {total})</h4>[/header]\n  <li>[property path=\"Name\"]</li>\n[else]\n  <p>Nothing to do 🎉</p>\n[/mrql]", Notes: "[header]/[footer] render once around results; [else] is the whole empty-state output. {count} = returned rows, {total} = true total (its presence triggers the count query)."},
			},
		},
		{
			Name:        "conditional",
			Syntax:      `[conditional path="..." eq="..."]...[/conditional]`,
			Description: "Renders its inner content only when a condition holds. Test a meta path, an entity field, an MRQL result count or, inside [each] and [relations], the current element (item) against one or more operators, or test for a tag with tag=, which takes no operator. Every operator present must pass (use combine=\"any\" for OR). Add numbered-suffix sources (path2, eq2, …) for extra conditions. Supports [elseif …] and [else] dividers inside the block; the first matching branch renders. [elseif] and [else] are dividers with no closing tag: never write [/elseif] or [/else], they render as literal text.",
			IsBlock:     BlockRequired,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: false, Description: "Meta path to test. Provide one of path / field / tag / mrql / item / stat."},
				{Name: "field", Type: "string", Required: false, Description: "Entity field name or dot path to test, e.g. Name or Owner.Name. Provide one of path / field / tag / mrql / item / stat."},
				{Name: "tag", Type: "string", Required: false, Description: "Tag name: true when the entity has a tag with exactly this name, ignoring case. A complete test, so no operator. One name per attribute; add a second as tag2."},
				{Name: "stat", Type: "enum", Required: false, Description: "Group statistic metric to test on a group entity (same metric names as [stats]). Supports numbered suffixes (stat2, stat3, …).", Enum: groupStatMetrics},
				{Name: "mrql", Type: "string", Required: false, Description: "MRQL query whose result count (or aggregate) is tested. Provide one of path / field / tag / mrql / item / stat. $this.id and the other $this values work as in [mrql query=]."},
				{Name: "item", Type: "string", Required: false, Description: `Dot-path into the current [each] element or [relations] entry to test, as [item path=] reads it; item="." is the element itself. path reads the page's Meta even inside a loop. Works directly in the item branch, before the loop's [else], and in a [conditional] there; elsewhere it is an error.`},
				{Name: "eq", Type: "string", Required: false, Description: "Condition: value equals this."},
				{Name: "neq", Type: "string", Required: false, Description: "Condition: value does not equal this."},
				{Name: "gt", Type: "number", Required: false, Description: "Condition: value is greater than this."},
				{Name: "lt", Type: "number", Required: false, Description: "Condition: value is less than this."},
				{Name: "gte", Type: "number", Required: false, Description: "Condition: value is greater than or equal to this."},
				{Name: "lte", Type: "number", Required: false, Description: "Condition: value is less than or equal to this."},
				{Name: "in", Type: "string", Required: false, Description: `Condition: value equals one of a comma-separated list, e.g. in="a,b,c".`},
				{Name: "contains", Type: "string", Required: false, Description: "Condition: value contains this substring."},
				{Name: "matches", Type: "string", Required: false, Description: "Condition: value matches this Go regular expression. An invalid pattern, or one past the regular expression allowance, evaluates to false."},
				{Name: "before", Type: "string", Required: false, Description: `Condition: value is a date before this one: today, yesterday, tomorrow, a signed offset (-7d, +2w, -6m, +1y; m is months), a date (2026-05-01), now, or a time (2026-05-01T14:00). All but now and a time are whole days, compared as calendar days on the server's clock.`},
				{Name: "after", Type: "string", Required: false, Description: `Condition: value is a date after this one. Takes what before takes; after="today" is false for any time today.`},
				{Name: "on", Type: "string", Required: false, Description: `Condition: value is on this day, whatever its time. Takes what before takes, except now and a time.`},
				{Name: "empty", Type: "boolean", Required: false, Description: `Condition: value is empty or missing. Write empty="true".`, Enum: []string{"true"}},
				{Name: "not-empty", Type: "boolean", Required: false, Description: `Condition: value is present and non-empty. Write not-empty="true".`, Enum: []string{"true"}},
				{Name: "combine", Type: "enum", Default: "all", Description: "How to fold multiple operators and numbered-suffix conditions: all (AND) or any (OR).", Enum: []string{"all", "any"}},
				{Name: "aggregate", Type: "string", Required: false, Description: "Column name to read from an aggregated MRQL result, or \"total\" to compare the number of matches of a query that lists entities; without it at most limit rows are counted."},
				{Name: "scope", Type: "enum", Default: "entity", Description: "Group subtree for the mrql condition: entity (the current entity's group), parent, root, global, or a numeric group ID.", Enum: []string{"entity", "parent", "root", "global"}},
				{Name: "limit", Type: "number", Default: "20", Description: "Result limit for the mrql condition: at most this many rows are counted."},
				{Name: "buckets", Type: "number", Default: "5", Description: "Bucket count for a grouped mrql condition."},
				{Name: "param-", Type: "string", Wildcard: true, Description: "Binds an MRQL $name placeholder for the mrql condition."},
			},
			Examples: []DocExample{
				{Title: "Show when field set", Code: "[conditional path=\"rating\" not-empty=\"true\"]\n  Rated: [meta path=\"rating\"]\n[/conditional]"},
				{Title: "Numeric range (AND)", Code: "[conditional path=\"score\" gte=\"1\" lte=\"10\"]\n  In range\n[/conditional]"},
				{Title: "elseif chain", Code: "[conditional path=\"tier\" eq=\"gold\"]\n  Gold\n[elseif path=\"tier\" eq=\"silver\"]\n  Silver\n[else]\n  Basic\n[/conditional]"},
				{Title: "Tagged or not", Code: "[conditional tag=\"urgent\"]\n  <strong>Urgent</strong>\n[/conditional]\n[conditional tag=\"paid\"][else]Open[/conditional]"},
				{Title: "With else branch", Code: "[conditional field=\"Name\" eq=\"Draft\"]\n  Draft\n[else]\n  Published\n[/conditional]"},
				{Title: "Overdue and due today", Code: "[conditional path=\"due\" before=\"today\"]Overdue[elseif path=\"due\" on=\"today\"]Due today[/conditional]", Notes: "A missing value or text that is not a date matches neither."},
				{Title: "Test each element of a loop", Code: "[each path=\"tasks\"]<li>[conditional item=\"done\" eq=\"true\"]&#10003; [/conditional][item path=\"title\"]</li>[/each]"},
				{Title: "Due within 30 days", Code: "[conditional path=\"warranty_until\" after=\"yesterday\" before=\"+30d\"]Warranty ends soon[/conditional]"},
				{Title: "Branch on group subtree statistics", Code: "[conditional stat=\"tree_subgroups\" gt=\"0\"][stats metric=\"tree_resources\" format=\"grouped\"] resources in tree[else][stats metric=\"own_resources\" format=\"grouped\"] resources[/conditional]"},
			},
		},
		{
			Name:        "stats",
			Syntax:      `[stats metric="..." format="..."]`,
			Description: "Renders a direct, subtree, or association statistic for the current group entity (or a group targeted with [using type=\"group\" …]). Storage metrics (own_resource_size, tree_resource_size) report the logical sum of resources.file_size in bytes; pass format=\"filesize\" to display human-readable units. Multiple [stats] calls for the same group on one page share a single cached database query.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "metric", Type: "enum", Required: true, Description: "Which group statistic to render: direct (own_resources, own_resource_size, own_subgroups, own_notes), recursive subtree inclusive of self (tree_resources, tree_resource_size, tree_subgroups, tree_depth, tree_notes), or visible associations (related_resources, related_notes, related_groups, relations, tags).", Enum: groupStatMetrics},
				{Name: "format", Type: "enum", Required: false, Description: "Numeric value format (plain integer when omitted)."},
				{Name: "default", Type: "string", Required: false, Description: "Fallback text when the group cannot be resolved (0 renders as 0; use format=\"plural\" with zero= to customize zero text)."},
			},
			Examples: []DocExample{
				{Title: "Direct and subtree resource counts", Code: `[stats metric="own_resources" format="grouped"] direct / [stats metric="tree_resources" format="grouped"] in tree`},
				{Title: "Subtree storage size", Code: `[stats metric="tree_resource_size" format="filesize"]`},
				{Title: "Pluralized subgroup label with zero text", Code: `[stats metric="tree_subgroups" format="plural" one="subgroup" other="subgroups" zero="No subgroups"]`},
			},
		},
		{
			Name:        "link",
			Syntax:      `[link to="..."]` + " or " + `[link to="..."]inner[/link]`,
			Description: "Resolves a detail-page URL for the entity or a related target. Inline, it renders just the URL (write <a href=\"[link]\">…</a>); as a block, it wraps its processed inner content in an anchor. When the target cannot be resolved, the inline form renders nothing and the block form renders its inner content without a link.",
			IsBlock:     BlockOptional,
			Attrs: []DocAttr{
				{Name: "to", Type: "enum", Default: "self", Description: "Link target: self (this entity's page), owner (its group), root (top of the ownership chain), or category (its category/type page).", Enum: []string{"self", "owner", "root", "category"}},
			},
			Examples: []DocExample{
				{Title: "Inline URL in an anchor", Code: `<a href="[link]">Open</a>`},
				{Title: "Block anchor", Code: "[link to=\"owner\"]Back to group[/link]"},
				{Title: "Category page", Code: `[link to="category"]View type[/link]`},
			},
		},
		{
			Name:        "each",
			Syntax:      `[each path="..."]...[item ...]...[/each]`,
			Description: "Iterates an array value from the entity's Meta JSON, rendering its inner content once per element. Reference the current element with [item] directly in the item branch, before [else]. A non-array or empty value renders the [else] branch (nothing when there is no [else]); [else] is a divider with no closing tag, so end the block with [/each], never [/else]. Inner [meta], [mrql] and [conditional path=] read the parent entity, not the element: test the element with [conditional item=\"…\"], which can also hold [item].",
			IsBlock:     BlockRequired,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: true, Description: "Dot-notation path to an array in the entity Meta, e.g. ingredients."},
				{Name: "limit", Type: "number", Default: "100", Description: "Maximum number of elements to render."},
			},
			Examples: []DocExample{
				{Title: "List a scalar array", Code: "[each path=\"tags\"]\n  <span>[item]</span>\n[/each]"},
				{Title: "Objects with fields and empty state", Code: "[each path=\"ingredients\"]\n  <li>[item path=\"name\"] — [item path=\"qty\" default=\"?\"]</li>\n[else]\n  <p>No ingredients.</p>\n[/each]"},
				{Title: "Numbered list", Code: "[each path=\"steps\"]\n  <p>[item index=\"true\"]. [item]</p>\n[/each]"},
			},
		},
		{
			Name:        "item",
			Syntax:      `[item path="..."]`,
			Description: "Renders the current [each] element or [relations] entry: the element itself (scalar) or a dot-path into it (object). Uses the same format/layout/default helpers as [property] and is HTML-escaped unless raw is set. It binds only at the top level of the item branch, before [else], and directly in a [conditional] there. It renders nothing in any other nested block (including eager and lazy tabs). A nested loop binds its own item.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Required: false, Description: "Dot-path into the current element when it is an object, e.g. name. Omit to render a scalar element directly."},
				{Name: "index", Type: "boolean", Default: "false", Description: "When true, renders the element's 1-based position instead of its value.", Enum: []string{"true", "false"}},
				{Name: "format", Type: "enum", Required: false, Description: "Post-processes the value (date/datetime/time for time values, filesize for byte counts). Unknown values and non-matching types pass through unchanged.", Enum: []string{"date", "datetime", "time", "filesize"}},
				{Name: "layout", Type: "string", Required: false, Description: "Custom Go time layout for time values (e.g. Jan 2, 2006). Wins over date/datetime/time and reshapes unix; the other new value formats ignore it, while filesize, an unknown format and no format keep the older rule that it applies to any time value."},
				{Name: "default", Type: "string", Required: false, Description: "Text rendered when the resolved value is empty."},
				{Name: "raw", Type: "boolean", Default: "false", Description: "When true, output is not HTML-escaped.", Enum: []string{"true", "false"}},
			},
			Examples: []DocExample{
				{Title: "Scalar element", Code: `[item]`},
				{Title: "Object field with fallback", Code: `[item path="qty" default="?"]`},
				{Title: "1-based position", Code: `[item index="true"]`},
			},
		},
		{
			Name:        "relations",
			Syntax:      `[relations kind="typed|links|groups|resources|notes" type="..." direction="out|in" limit="20"]`,
			Description: "Lists what this entity is linked to: a resource's groups and notes, a note's groups and resources, or a group's typed relations and its related groups, resources and notes. Use it, not [mrql], to list the entities linked to this one; [mrql] matches a linked entity by name, and names are not unique. Ownership is not a link: read the owner with [using rel=\"owner\"] and list what a group owns with [mrql query='type = note AND owner = $this.id']. The output is nested lists with one run per relation type or link kind, each entry a link to the entity at the far end followed by its category, resource category or note type. kind picks what is listed. The default on a group is typed: its typed relations to other groups, one run per relation type in type-name order. The default on a resource or note is links: every link kind it has, labelled Groups, Resources and Notes, in that order. kind=\"links\" on a group lists its related groups, resources and notes (the Related Groups, Resources and Notes of its page), and groups, resources or notes lists one kind. A kind the entity does not have (typed on a resource or note, resources on a resource, notes on a note) renders a comment. Links are listed in the order the far entities were created. direction applies to typed relations and to a group's related groups: out (the default) lists the edges from this group, in the edges to it, labelled \"Incoming: <label>\". Every other link has no direction, and in lists the same entries as out. A relation type with a back relation stores its reverse edge too, so out already shows both halves of such a pair from this group's side; use in for types without one. With a block body each entry renders the body instead, against this entity's context, with a top-level [item] reading the entry: Kind (typed, groups, resources or notes); Type (the relation type, or the link label Groups, Resources or Notes); Name and Description (a typed relation's own, empty on a link); Direction (empty on a link without one); EntityType (group, resource or note); EntityID; EntityName; EntityCategory; EntityURL; and the far entity's EntityDescription and EntityMeta (its Meta, e.g. [item path=\"EntityMeta.status\"]). An entry whose far end is a group also has GroupID, GroupName, GroupCategory, GroupURL, GroupDescription and GroupMeta, with the same values. Shortcodes in the body read this entity, not the far one. To read the far entity, wrap them in [using type-item=\"EntityType\" id-item=\"EntityID\"]; a [relations] inside that block lists the far entity's relations. A block whose item branch is empty renders the default list and keeps its [else], so nest the default list inside another [relations] body as [relations kind=\"notes\"][/relations]: an inline [relations] there takes the outer block's closing tag. With no visible relations, it renders the [else] branch or nothing. Setting raw on [item] emits unsanitized values, including the far entity's description and Meta. An entry is listed only when the viewer may see the entity at the far end (for a typed relation, both groups), and hidden entries do not count toward limit, which caps all runs together. Each kind listed costs one page-query budget unit, so links costs two on a resource or note and three on a group. For typed relations, when there are visible relations, an [item], [calc] item operand, [conditional item=] or id-item that reads GroupDescription, GroupMeta, EntityDescription or EntityMeta adds one more unit; fallback text and references to the current entity do not trigger that query. A link reads the far entity's Description and Meta in its own query. Unavailable lookups spend no budget. The incoming indexes are built concurrently on PostgreSQL and before serving on SQLite. It renders on display pages and their cards, the lightbox, deferred bodies, MRQL results and the template and description previews; elsewhere (share pages, the entity picker, generation-run tools) it renders an \"unavailable\" comment. Confined viewers can use MRQL render=list but not render=1.",
			IsBlock:     BlockOptional,
			Attrs: []DocAttr{
				{Name: "kind", Type: "enum", Default: "typed on a group, links on a resource or note", Description: "What to list. typed: a group's typed relations. links: every link kind the entity has (a group's related groups, resources and notes; a resource's groups and notes; a note's groups and resources). groups, resources or notes: one link kind.", Enum: []string{"typed", "links", "groups", "resources", "notes"}},
				{Name: "type", Type: "string", Description: "With kind=\"typed\" only: relations of this type, an exact, case-sensitive name. Types are unique by name and their from and to categories, so every type of that name matches. Empty lists every type. With any other kind it is an error."},
				{Name: "direction", Type: "enum", Default: "out", Description: "For typed relations and a group's related groups: out lists the edges from this group, in the edges to it. Other links have no direction and ignore it.", Enum: []string{"out", "in"}},
				{Name: "limit", Type: "number", Default: "20", Description: "The most entries listed across all runs, a whole number from 1 to 100. Larger values are capped at 100; anything else falls back to 20."},
			},
			Examples: []DocExample{
				{Title: "A resource's groups and notes, or a note's groups and resources", Code: `[relations]`},
				{Title: "Only the notes linked to this resource", Code: `[relations kind="notes" limit="10"]`},
				{Title: "A group's related groups, resources and notes", Code: `[relations kind="links"]`},
				{Title: "A group's typed relations of one type", Code: `[relations type="Depends on" limit="10"]`},
				{Title: "Custom rows with an empty state", Code: "[relations kind=\"resources\"]\n  <a href=\"/resource?id=[item path='EntityID']\">[item path=\"EntityName\"]</a>: [item path=\"EntityMeta.status\" default=\"no status\"]\n[else]\n  <p>No resources linked.</p>\n[/relations]", Notes: "Each entry renders inside its own list item."},
				{Title: "Each linked note with its own resources", Code: "[relations kind=\"notes\"]\n  [using type-item=\"EntityType\" id-item=\"EntityID\"]\n    <h4>[link][property path=\"Name\"][/link]</h4>\n    [relations kind=\"resources\" limit=\"5\"][/relations]\n  [/using]\n[/relations]", Notes: "The inner [relations] is an empty block, not an inline tag, so it does not take the outer closing tag."},
			},
		},
		{
			Name:        "partial",
			Syntax:      `[partial name="..."]`,
			Description: "Expands a reusable template partial by name, rendered with the current entity context so the partial's own shortcodes resolve against the carrier entity. An unknown name renders an HTML comment. Partials are managed under Template Partials.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "name", Type: "string", Required: true, Description: "Kebab-case name of the partial to expand, e.g. status-badge."},
			},
			Examples: []DocExample{
				{Title: "Include a partial", Code: `[partial name="status-badge"]`},
			},
		},
		{
			Name:        "lazy",
			Syntax:      `[lazy]...[/lazy]`,
			Description: "Defers its inner content: on a display page the body is rendered on the server only when the block scrolls into view, keeping expensive shortcodes (especially [mrql]) out of the initial page render. Ideal for per-card slots on long lists. Off the display page (share pages, live preview) the body renders inline. The body renders against the entity, so an [item] from an enclosing [each] is not available inside it.",
			IsBlock:     BlockRequired,
			Attrs:       []DocAttr{},
			Examples: []DocExample{
				{Title: "Defer an expensive query", Code: "[lazy]\n  [mrql query='type = \"resource\"' format=\"list\"]\n[/lazy]"},
			},
		},
		{
			Name:        "details",
			Syntax:      `[details summary="..."]...[/details]`,
			Description: "A disclosure (like the HTML details/summary element) whose inner content is rendered on the server only the first time it is opened. Keyboard- and screen-reader-accessible. Off the display page (share pages, live preview) it renders as a plain collapsible <details> with the body inline. The body renders against the entity, so an [item] from an enclosing [each] is not available inside it.",
			IsBlock:     BlockRequired,
			Attrs: []DocAttr{
				{Name: "summary", Type: "string", Default: "Details", Description: "The always-visible label that toggles the disclosure."},
				{Name: "open", Type: "boolean", Default: "false", Description: "When true, the disclosure starts expanded (and loads its content immediately).", Enum: []string{"true", "false"}},
			},
			Examples: []DocExample{
				{Title: "Collapsible section", Code: "[details summary=\"Nutrition\"]\n  [meta path=\"calories\"] kcal\n[/details]"},
				{Title: "Start expanded", Code: "[details summary=\"Notes\" open=\"true\"]\n  [property path=\"Description\"]\n[/details]"},
			},
		},
		{
			Name:        "tabs",
			Syntax:      `[tabs label="..."][tab label="..."]...[/tab][/tabs]`,
			Description: "Alternative sections as an accessible tab set. Only the open panel takes up space; its content determines the height. Each [tab label=\"…\" lazy=\"true|false\"]…[/tab] directly inside the block is one tab; the first is selected when the page loads. label is the tab's visible text and accessible name (blank shows \"Tab N\"). An eager tab renders with the page, hidden or not, so put lazy=\"true\" on every tab after the first that holds [mrql], a gallery or a plugin view: a lazy tab is a [lazy] block, rendered on the server only when the tab is first shown (a lazy first tab loads right after the page). A lazy tab's body renders against the entity, so an [item] from an enclosing [each] is not available inside it. Keyboard: Left and Right arrows (wrapping), Home and End move between tabs, and Enter or Space opens the focused one; Tab moves into the open panel. In lightbox Info, Left and Right move between tabs without changing the resource. A lazy tab inside [using] renders its shortcodes against the target without changing a different entity in the surrounding Alpine scope. Without JavaScript and in hover cards, all panels show stacked under their labels. Refreshes keep the selected tab only when the same set can be matched unambiguously. Focus follows a matched tab during an [autorefresh] or page re-render, or the equivalent [reload] button in the same panel when it replaces the set. A [tab] outside a [tabs] body, or inside a nested block such as [conditional], is literal text and does not hide other shortcodes. To make tab content conditional, put the [conditional] inside the tab. A [tabs] inside a tab works. Off the display page (share pages, live preview, list headers) lazy tabs render inline.",
			IsBlock:     BlockRequired,
			Attrs: []DocAttr{
				{Name: "label", Type: "string", Description: "The accessible name of the tab list. Set it whenever a page has more than one [tabs]."},
			},
			Examples: []DocExample{
				{Title: "Two views", Code: "[tabs label=\"Recipe\"]\n  [tab label=\"Ingredients\"]<ul>[each path=\"ingredients\"]<li>[item]</li>[/each]</ul>[/tab]\n  [tab label=\"Steps\"][each path=\"steps\"]<p>[item]</p>[/each][/tab]\n[/tabs]"},
				{Title: "Lazy query tabs", Code: "[tabs label=\"Project views\"]\n  [tab label=\"Overview\"][property path=\"Description\"][/tab]\n  [tab label=\"Open tasks\" lazy=\"true\"][mrql query='type = note AND tags = \"todo\"' format=\"list\"][/tab]\n  [tab label=\"Files\" lazy=\"true\"][mrql query='type = resource' format=\"list\"][/tab]\n[/tabs]", Notes: "The two query tabs run nothing until a reader opens them."},
			},
		},
		{
			Name:        "reload",
			Syntax:      `[reload]`,
			Description: "A button that re-renders content on the server without navigating. It reloads the innermost [lazy], [details] or [autorefresh] block it sits inside. Outside those it reloads the whole custom-content slot it was written in (header, sidebar, summary or avatar). Where neither can be re-rendered on its own (share pages, live preview) it reloads the page. Self-closing it renders a circular-arrow icon button; wrap a block body to use that content as the button face instead. Keep the body to text or icons: a button may not contain links or other interactive elements.",
			IsBlock:     BlockOptional,
			Attrs: []DocAttr{
				{Name: "label", Type: "string", Default: "Reload", Description: "Accessible name for the button. The default applies whenever the button face carries no text of its own (the icon, or a body that is only an image or an svg), and that case also gets it as a tooltip. When the button has visible text, keep that text inside this value."},
			},
			Examples: []DocExample{
				{Title: "Icon button", Code: `[reload]`},
				{Title: "Refresh one deferred block", Code: "[lazy]\n  [reload label=\"Refresh open tasks\"]\n  [mrql query='type = \"note\"' format=\"list\"]\n[/lazy]"},
				{Title: "Labelled button", Code: `[reload]Refresh[/reload]`},
			},
		},
		{
			Name:        "autorefresh",
			Syntax:      `[autorefresh]...[/autorefresh]`,
			Description: "Re-renders its body on the server whenever an inline editor saves, without reloading the page. It refreshes after a [meta], [pills] or [datetime] with editable=\"true\" saves this entity anywhere on the page, or saves any entity from inside the block (an editor in an [mrql] result list, say). An [action] button for this entity, or inside the block, refreshes it the same way when its run succeeds. Edits made within a quarter of a second of each other cause one refresh. Wrap only what depends on the edited values: everything in the body is replaced, so an editor inside it closes and loses unsaved input when another edit lands. A [reload] inside it reloads this block. On share pages and in the live preview the body renders once and does not refresh. Refreshing a hover card's body still omits the controls suppressed there, such as [action]. An [item] from an enclosing [each] is not available inside it.",
			IsBlock:     BlockRequired,
			Attrs: []DocAttr{
				{Name: "on", Type: "enum", Default: "edit", Description: "What triggers a refresh. edit is the only trigger.", Enum: []string{"edit"}},
			},
			Examples: []DocExample{
				{Title: "A badge that follows an editable field", Code: "[pills path=\"status\" editable=\"true\"]\n[autorefresh]\n  [conditional path=\"status\" eq=\"done\"]<span class=\"badge\">Done</span>[/conditional]\n[/autorefresh]"},
				{Title: "Bare values in attributes", Code: "[autorefresh]\n  <span data-status=\"[meta path='status' inline='true']\">[meta path=\"status\" inline=\"true\"]</span>\n[/autorefresh]", Notes: "A value written with inline=\"true\" is plain text, so it never updates on its own after an edit."},
			},
		},
		{
			Name:        "action",
			Syntax:      `[action plugin="..." name="..."]`,
			Description: "A button that runs a registered plugin action (mah.action) on this entity, with the permissions of whoever clicks it, through the same endpoint as the actions menu. An action that starts a request to an AI opens the window where the person reviews and sends it, and is left out where none is set up for plugins. If the button is removed or its action payload changes before confirmation, the run is cancelled. An in-place list refresh keeps an unchanged button busy; retargeting releases it and stops watching the old Job without cancelling it. If the refresh retargets a focused button, focus moves to the unique button in the list with the original plugin, action, entity and parameters, or to the list if no unique match can take focus. It reports progress and the result next to the button and to screen readers. A synchronous result shows its message even with a legacy job_id. After an observed success it refreshes the [autorefresh] blocks for the submitted entity and, if the button is unchanged, the block around it. It does not reload the page. Placement is ignored; a visible, required bulk-selection parameter cannot be filled from a template. It renders an HTML comment for guests and other read-only accounts, group-limited accounts the plugin is not opened to, a missing or disabled plugin or action, or an entity that fails the action's filters or those of a visible trigger reference, even if other required values are missing. It also renders a comment in a Description or note text block when login is on, on share pages, in the live preview, in hover cards and in direct MRQL API renders (render=1). Authorized /mrql list cards (render=list) can show the button. Wrap the content the action changes in [autorefresh], with the button first in that block or outside it.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "plugin", Type: "string", Required: true, Description: "The plugin's name, as in [plugin:<name>:…]."},
				{Name: "name", Type: "string", Required: true, Description: "The action's id, as registered with mah.action({ id = … }) (ids are lowercase)."},
				{Name: "label", Type: "string", Description: "The button text, which is also its accessible name. Blank means the action's own label."},
				{Name: "confirm", Type: "string", Description: "Confirmation question asked before the run, replacing the action's own. Blank keeps the action's confirmation; a template cannot remove one."},
				{Name: "param-", Type: "string", Wildcard: true, Description: "Sets an action parameter, e.g. param-scale=\"2\". The parameter must be declared by the action; number takes a number, boolean true or false, select one of its options, and entity_ref and info parameters cannot be set. Unset parameters take the action's defaults, and an entity_ref that defaults to the trigger gets this entity. Values are literal: shortcodes inside them are not expanded."},
			},
			Examples: []DocExample{
				{Title: "A button beside the value it changes", Code: "[autorefresh]\n  [action plugin=\"project-management\" name=\"pm-set-status\" label=\"Mark done\" param-status=\"done\"]\n  Status: [meta path=\"status\"]\n[/autorefresh]", Notes: "For the PM Task note type of the bundled project-management plugin. The button comes first in the block, so focus returns to it after the refresh."},
				{Title: "With a parameter and a confirmation", Code: `[action plugin="fal-ai" name="upscale" label="Upscale (Topaz)" confirm="Upscale this image on fal.ai? This is billed." param-model="topaz"]`, Notes: "The bundled fal-ai plugin's upscale action, which applies to images only; it runs as a Job and the button reports when it finishes."},
				{Title: "One button per result row", Code: "[mrql query='type = note AND tags = \"triage\"']\n  <div>[property path=\"Name\"] [action plugin=\"project-management\" name=\"pm-set-status\" label=\"Start\" param-status=\"in_progress\"]</div>\n[/mrql]", Notes: "Each row's button runs the action on that row's note; rows the action's filters exclude get no button. The result's stylesheet, like CustomCSS elsewhere, renders the unavailable comment instead of a button. In CSS, form[action] remains a literal selector."},
			},
		},
		{
			Name:        "using",
			Syntax:      `[using type="..." id="..."]...[else]...[/using]`,
			Description: "Renders its body with another group, resource or note as the entity, so every shortcode inside ([property], [meta], [conditional], [each], [link], [relations], [mrql scope=…]) reads that entity instead of this one. Name the target with exactly one of id, id-path, id-prop, id-item, rel or query. id-item reads the target's ID from the current [each] element or [relations] entry, so it works only at the top level of their item branch, before [else], and directly in a [conditional] there; anywhere else it renders the [else] branch. In a [relations] body, [using type-item=\"EntityType\" id-item=\"EntityID\"] switches to the entity at the far end. When there is no target, or it is one you cannot see, the [else] branch renders against this entity (nothing when there is no [else]); [else] is a divider with no closing tag, so end the block with [/using]. Each block runs one query per render. Inside the block, [item] reads nothing from an enclosing [each] or [relations], and the target's category CustomCSS is not added to the page.",
			IsBlock:     BlockRequired,
			Attrs: []DocAttr{
				{Name: "type", Type: "enum", Required: false, Description: "Entity type of the target. Required with id, id-path and id-prop, and with id-item unless type-item is set; not used with rel (always a group) or query (the query names its type).", Enum: []string{"group", "resource", "note"}},
				{Name: "id", Type: "number", Required: false, Description: "The target's ID, a positive whole number."},
				{Name: "id-path", Type: "string", Required: false, Description: "Dot-path into this entity's Meta holding the target's ID (a number or a numeric string), e.g. links.client."},
				{Name: "id-prop", Type: "string", Required: false, Description: "Field of this entity holding the target's ID, e.g. OwnerId."},
				{Name: "id-item", Type: "string", Required: false, Description: "Dot-path into the current [each] element or [relations] entry holding the target's ID (a number or a numeric string), e.g. EntityID in a [relations] body; \".\" is the element itself, for an [each] over a list of IDs."},
				{Name: "type-item", Type: "string", Required: false, Description: "With id-item only, in place of type: dot-path into the element holding the target's type, e.g. EntityType in a [relations] body. A value other than group, resource or note renders the [else] branch."},
				{Name: "rel", Type: "enum", Required: false, Description: "A group related to this entity: owner (the group that owns it) or root (the top of its ownership chain). Same meaning as [link to=].", Enum: []string{"owner", "root"}},
				{Name: "query", Type: "string", Required: false, Description: "MRQL query whose first result is the target. Name the entity type, and add ORDER BY so the first result is a stable one. GROUP BY is not allowed. $this.id and the other $this values work as in [mrql query=]."},
				{Name: "scope", Type: "enum", Default: "entity", Description: "With query only: group subtree to scope the query to, as on [mrql]: entity, parent, root, global, or a numeric group ID. Lookups by ID ignore it.", Enum: []string{"entity", "parent", "root", "global"}},
				{Name: "param-", Type: "string", Wildcard: true, Description: "With query only: binds an MRQL $name placeholder, e.g. param-name=\"Index\" binds $name."},
			},
			Examples: []DocExample{
				{Title: "The owning group", Code: "[using rel=\"owner\"]\n  <h3>[link][property path=\"Name\"][/link]</h3>\n  Status: [meta path=\"status\" inline=\"true\"]\n[else]\n  <p>No owner.</p>\n[/using]"},
				{Title: "An ID stored in Meta", Code: "[using type=\"group\" id-path=\"client\"]\n  Client: [property path=\"Name\"]\n[/using]"},
				{Title: "The entity at the far end of each relation", Code: "[relations kind=\"groups\"]\n  [using type-item=\"EntityType\" id-item=\"EntityID\"]\n    [property path=\"Name\"]: [meta path=\"status\" inline=\"true\"]\n  [/using]\n[/relations]"},
				{Title: "First result of a query", Code: "[using query='type = note AND name = $name ORDER BY created DESC' param-name=\"Index\"]\n  [property path=\"Description\"]\n[/using]"},
			},
		},
		{
			Name:        "inspect",
			Syntax:      `[inspect path="..."]`,
			Description: "An author aid for the template editor's live preview: a collapsed, keyboard-operable panel listing what this point of the template can read. It shows every Meta path with its JSON type, a sample value and a ready-to-copy shortcode; the entity's own fields for [property] (associations such as Owner or Tags are named but never read, and credential fields are left out); and, at the top level of an [each] body, the first element's [item] paths. Inside [mrql], [using] or a CustomMRQLResult it shows the switched entity. It renders only in the live preview: on display pages, share pages, deferred bodies, query results and every other surface it renders nothing at all, so a template saved with it left in is harmless. It runs no query. Limits: 200 rows per panel, 10 panels per preview, samples cut at 80 characters, Meta walked 6 levels deep.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "path", Type: "string", Description: "A Meta dot-path, written as for [meta path=]. Limits the Meta section to the subtree at that path; the other sections are unaffected. Empty lists all of Meta."},
			},
			Examples: []DocExample{
				{Title: "Everything in context", Code: `[inspect]`},
				{Title: "One Meta subtree", Code: `[inspect path="project"]`},
				{Title: "Inside a loop", Code: "[each path=\"steps\"]\n  [inspect]\n  [item path=\"title\"]\n[/each]", Notes: "Only the first element gets a panel. An [inspect] nested in another block inside the loop, a [conditional] included, shows the entity."},
			},
		},
		{
			Name:        "adjacent",
			Syntax:      `[adjacent]`,
			Description: "Previous and next links to this entity's siblings, in creation order (created_at, then id, so the order is total and editing a row never moves it). With series=\"true\" a resource steps through the members of its Series, whatever their owner or category. Otherwise siblings are the entities of the same type with the same owner (or, for an ownerless entity, the other ownerless ones) and the same category, resource category or note type (a note or group with none pairs with the others that have none). It renders a <nav> landmark with a rel=\"prev\" and a rel=\"next\" link; a side with no sibling is left out, and with neither it renders nothing. Siblings are read as the viewer, so a group-confined user only ever sees siblings inside their subtree, and an entity the viewer cannot see renders nothing. Each [adjacent] costs one unit of the page query budget and is bounded by the MRQL query timeout. It renders on display pages (their slots and list cards), deferred bodies and the template and description previews; elsewhere (MRQL render API, share pages, the lightbox, hover cards, the entity picker, generation-run tools) it renders an \"unavailable\" comment. Put it in CustomHeader or CustomSidebar rather than a per-card slot.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "series", Type: "boolean", Default: "false", Description: "Resources only. true takes the siblings from the resource's Series; a resource with no Series renders nothing. On a group or note, true renders an error marker.", Enum: []string{"true", "false"}},
				{Name: "label", Type: "string", Default: "Previous and next", Description: "The accessible name (aria-label) of the <nav> landmark. A name already used on the page gets a number, e.g. \"Previous and next (2)\"; a label of your own reads better."},
			},
			Examples: []DocExample{
				{Title: "Owner and category siblings", Code: `[adjacent]`},
				{Title: "Pages of a Series", Code: `[adjacent series="true" label="Pages"]`},
			},
		},
		{
			Name:        "similar",
			Syntax:      `[similar]`,
			Description: "Thumbnails of the resources that look like this one, from the perceptual-hash pairs the hash worker stores, nearest first. Each thumbnail links to its resource and shows a tier badge with the distance: Duplicate for a distance of 2 or less (a near-certain duplicate), Similar above that, the same cut-off as the resource page's Similar Resources panel. Its alt text gives the name, tier and distance, and a Compare link under it opens the side-by-side compare page. It works only on a resource; to show the lookalikes of another resource, such as a group's cover, wrap it in [using type=\"resource\" …]. With no stored pairs within the distance it renders nothing; it never hashes images at render time. Lookalikes are read as the viewer, so a group-confined user only sees resources inside their subtree. Each [similar] costs one unit of the page query budget. It renders on display pages, deferred bodies, the lightbox and the template previews; on share pages it renders an \"unavailable\" comment. Put it in CustomSidebar, CustomLightbox or CustomDetailFooter rather than a per-card slot.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "max-distance", Type: "number", Description: "The largest perceptual distance shown, a whole number from 0 to 11. Unset, the hash similarity threshold from the settings applies, the one the Similar Resources panel uses."},
				{Name: "limit", Type: "number", Default: "8", Description: "The most thumbnails shown, a whole number from 1 to 24."},
				{Name: "size", Type: "enum", Default: "md", Description: "Thumbnail edge: sm is 48 px, md 96 px, lg 200 px.", Enum: []string{"sm", "md", "lg"}},
				{Name: "label", Type: "string", Default: "Similar resources", Description: "The visible caption, which is also the strip's accessible name. Blank means the default."},
			},
			Examples: []DocExample{
				{Title: "Lookalikes of this resource", Code: `[similar]`},
				{Title: "Only near-certain duplicates", Code: `[similar max-distance="2" limit="12" size="sm" label="Possible duplicates"]`},
				{Title: "A group's cover image", Code: `[using type="resource" id-path="cover"][similar label="Lookalikes of the cover"][/using]`, Notes: "The strip belongs to the cover resource; a cover the viewer cannot see renders nothing."},
			},
		},
		{
			Name:        "thumbnail",
			Syntax:      `[thumbnail size="sm|md|lg"]`,
			Description: "The preview picture of the current resource, as one image with its name as alt text. The size is a height and the width follows the picture; [similar] and [gallery] crop to a square of the same edge instead. It adds no link: wrap it in [link] for one. It works on a resource, inside an [mrql] body over resources, and inside [using type=\"resource\" …]; on anything else it renders an error. It looks nothing up and costs no query budget. A file with no preview shows the placeholder picture. The server makes previews of at most 600 by 600 px, so a taller height scales that picture up. On share pages it renders an \"unavailable\" comment.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "size", Type: "enum", Default: "md", Description: "The height: sm is 48 px, md 96 px, lg 200 px.", Enum: []string{"sm", "md", "lg"}},
				{Name: "height", Type: "number", Description: "An exact height in pixels, a whole number from 16 to 1024. Not together with size."},
				{Name: "alt", Type: "string", Description: "The alt text. Unset, it is the resource's name. alt=\"\" marks the picture as decoration, for one that sits next to the name."},
			},
			Examples: []DocExample{
				{Title: "This resource's picture", Code: `[thumbnail]`},
				{Title: "A row of linked pictures", Code: `[mrql query='type = resource AND contentType ~ "image/*"' limit="12"][link][thumbnail size="sm"][/link][/mrql]`},
				{Title: "The cover of a group", Code: `[using type="resource" id-path="cover_id"][thumbnail size="lg" alt="Cover"][/using]`, Notes: "cover_id is a Meta field holding a resource ID."},
			},
		},
		{
			Name:        "gallery",
			Syntax:      `[gallery]`,
			Description: "Square tiles of images. Clicking a tile opens it in the lightbox, which steps through the images of this gallery only and gives focus back to the tile when it closes. On a group it shows the images the group owns and the ones linked to it, each once; on a note, the ones linked to the note; newest first. Images of subgroups are not included. query shows the images an MRQL query finds instead; with query=, the default scope is the group and everything below it, not only its own images. When there are more images than limit, a line below says \"Showing 12 of 87\", and with query it links to the full list. Use it for images; [relations kind=\"resources\"] lists linked files as text, and [mrql] with [thumbnail] makes a layout of your own. It costs one unit of the page query budget. Images are read as the viewer, so a group-confined user only sees resources inside their subtree. In a hover card the pictures have no links, and in the lightbox's own info panel they link to their resource pages. On share pages it renders an \"unavailable\" comment, and without query= also in the entity picker, generation-run tools and, for confined viewers, MRQL render=1.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "query", Type: "string", Description: "An MRQL query whose images are shown instead of the entity's own. Images are always the only results kept, and type = resource may be left out. SCOPE and ORDER BY are allowed; GROUP BY, LIMIT, OFFSET and $name parameters are not. $this.id and the other $this values work as in [mrql query=]. Without ORDER BY the newest come first. Required on a resource and in the slots that render a category, such as CustomListHeader and CustomFormGuide, which have no images of their own."},
				{Name: "scope", Type: "enum", Default: "entity", Description: "With query only: group subtree to search, as on [mrql]: entity (the current entity's group), parent, root, global, or a numeric group ID.", Enum: []string{"entity", "parent", "root", "global"}},
				{Name: "limit", Type: "number", Default: "12", Description: "The most images shown, a whole number from 1 to 60."},
				{Name: "size", Type: "enum", Default: "md", Description: "The edge of each square tile: sm is 48 px, md 96 px, lg 200 px.", Enum: []string{"sm", "md", "lg"}},
				{Name: "label", Type: "string", Default: "Gallery", Description: "The accessible name of the list of tiles."},
				{Name: "default", Type: "string", Description: "Text shown when there is no image. Unset, an empty gallery renders nothing."},
			},
			Examples: []DocExample{
				{Title: "The images of this group or note", Code: `[gallery]`},
				{Title: "Large tiles with a text for an empty group", Code: `[gallery limit="24" size="lg" default="No photos yet"]`},
				{Title: "On a resource: the other images of its group", Code: `[gallery query="owner = $this.owner AND id != $this.id" label="More from this group"]`},
				{Title: "The newest images everywhere, in a list header", Code: `[gallery query="type = resource" scope="global" label="Latest images"]`},
			},
		},
		{
			Name:        "calendar",
			Syntax:      `[calendar mrql='type = "note"' date="meta.due"]`,
			Description: "One month as an accessible grid, Monday first, of the entities an MRQL filter matches, placed by a date field. Each day shows its count, links to the day's full list on the MRQL page, and lists up to 3 linked titles followed by a \"+k more\" link. Prev/Next buttons swap the month in place on display pages, cards, the lightbox and deferred bodies; share pages, the live preview and list headers show the month without them. A month of up to 100 entities costs one query of the page query budget and its titles and counts come from the same rows; a denser month costs two and shows counts only, with a note. A day is a date on the server's local clock; a Meta date counts only when it is a string starting YYYY-MM-DD (a JSON-Schema date or an RFC3339 date-time), and its day is the date as written. Counts are read as the viewer, so a group-confined user only sees their subtree. Put it in CustomSidebar or CustomHeader rather than a per-card slot, where every card runs its own queries.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "mrql", Type: "string", Required: true, Description: "An MRQL filter naming exactly one entity type through a top-level type = …. No GROUP BY, ORDER BY, LIMIT, OFFSET, SCOPE or $parameters: the calendar adds its own month range and order."},
				{Name: "date", Type: "string", Default: "created", Description: "The date field that places an entity on a day: created, updated, or meta.<path> (letters, digits and underscores, dot-separated)."},
				{Name: "month", Type: "string", Default: "current", Description: "current (the server's current month) or YYYY-MM, year 1000 to 9999."},
				{Name: "scope", Type: "string", Description: "Group scope, as on [mrql]: global, parent, root or a group ID. Unset, or any other value, is the entity's own group."},
			},
			Examples: []DocExample{
				{Title: "Notes by due date", Code: `[calendar mrql='type = "note"' date="meta.due"]`, Notes: "Notes whose meta.due is not a YYYY-MM-DD string are left out."},
				{Title: "Uploads in one month, everywhere", Code: `[calendar mrql='type = "resource"' date="created" month="2026-03" scope="global"]`},
			},
		},
		{
			Name:        "pivot",
			Syntax:      `[pivot query="..." rows="..." cols="..."]`,
			Description: "A cross-tab of two fields over the entities an MRQL filter matches: one row per value of rows, one column per value of cols, a count (or a sum of field) in each cell, and row, column and grand totals. It renders an accessible <table> with a caption and row and column headers in a scroll region. Tab reaches the region; Left and Right scroll it instead of changing the resource in lightbox Info. Values that differ only in ASCII case share a row or column, as do related entities with the same name. A multi-valued relation (tags, groups, notes, resources, children) counts an entity once per value, so the totals across it are left out. Eligible counts link to /mrql; sum and truncated tables and scopes narrower than a confined viewer's subtree do not link. A count above the default MRQL result limit or whose composed filter exceeds 32 KiB or contains a carriage return is plain text. Date and (none) buckets, and SQLite Meta dimensions that contain numeric keys, do not support dimension-dependent links. The pivot keeps at most 5000 combinations with the most items; when truncated, count totals show + and sum totals are marked partial. One aggregate statement, plus a scope check for a confined viewer with a concrete group scope, costs one page-query budget unit on a cache miss. Counts and labels are read as the viewer. In hover cards and on share pages it renders an \"unavailable\" comment instead of running a query. Put it in CustomHeader or CustomSidebar rather than a per-card slot.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "query", Type: "string", Required: true, Description: "An MRQL filter naming exactly one entity type through a top-level type = …. No GROUP BY, ORDER BY, LIMIT, OFFSET, SCOPE or $parameters: the pivot adds its own grouping and order."},
				{Name: "rows", Type: "string", Required: true, Description: "The row field: meta.<path>, a scalar field such as name or contentType, owner, groups, tags (or parent and children on groups), or a date bucket of a timestamp such as created.month or created.year. Not a bare timestamp, an ID field (id, category, noteType), a traversal such as owner.name, or unbounded text (description, originalName, originalLocation, url). The SQL alias must fit in 63 bytes."},
				{Name: "cols", Type: "string", Required: true, Description: "The column field, with the same forms as rows. It must be a different field (group and groups are the same field)."},
				{Name: "value", Type: "enum", Default: "count", Description: "What each cell holds: count (entities) or sum (of field).", Enum: []string{"count", "sum"}},
				{Name: "field", Type: "string", Description: "With value=\"sum\", the field to add up: meta.<path>, or fileSize, width or height on resources. The generated sum_ alias must fit in 63 bytes. How a Meta string or boolean counts differs between SQLite and PostgreSQL. Sums use float64; integers above 2^53 in magnitude can round."},
				{Name: "scope", Type: "enum", Default: "entity", Description: "Group subtree to count in, as on [mrql]: entity (the current entity's group), parent, root, global, or a numeric group ID.", Enum: []string{"entity", "parent", "root", "global"}},
				{Name: "max-rows", Type: "number", Default: "20", Description: "How many row values are kept, ranked by highest total count or sum, as set by value; at most 50."},
				{Name: "max-cols", Type: "number", Default: "10", Description: "How many column values are kept, ranked by highest total count or sum, as set by value; at most 20."},
				{Name: "rows-label", Type: "string", Description: "The heading of the row-label column, also used in the caption and link names. Unset or blank, the rows field without meta."},
				{Name: "cols-label", Type: "string", Description: "The name of the column field in the caption and link names. Unset or blank, the cols field without meta."},
				{Name: "caption", Type: "string", Description: "The table caption, which also names the scroll region. Unset or blank: \"Count by <rows> and <cols>\" or \"Sum of <field> by <rows> and <cols>\"."},
			},
			Examples: []DocExample{
				{Title: "Resources by type and year", Code: `[pivot query="type = resource" rows="contentType" cols="created.year"]`},
				{Title: "Open work by owner", Code: `[pivot query="type = note AND meta.status IS NOT NULL" rows="meta.status" cols="owner" caption="Open work by owner"]`},
				{Title: "Bytes by type and year", Code: `[pivot query="type = resource" rows="contentType" cols="created.year" value="sum" field="fileSize"]`},
			},
		},
		{
			Name:        "chart",
			Syntax:      `[chart query="type = resource GROUP BY contentType COUNT()"]`,
			Description: "Plots grouped MRQL results as horizontal bars, a line for date buckets or a histogram for BIN. Paste in CustomHeader or CustomSidebar and preview against a group with data. Hover or tap to inspect a value, or focus the plot and use the arrow keys. Home and End jump to the first and last values. Escape clears the selection. Measure switches numeric aggregates without another query. Open Data table for every returned row, even without JavaScript.",
			IsBlock:     BlockNo,
			Attrs: []DocAttr{
				{Name: "query", Type: "string", Required: true, Description: "Inline MRQL with one GROUP BY key and at least one numeric aggregate. Give columns distinct names with AS. Use single quotes around a query containing double-quoted strings. ORDER BY chooses which groups LIMIT keeps (1 to 500, default 100). Omit SCOPE, OFFSET and $parameters."},
				{Name: "title", Type: "string", Default: "Chart", Description: "Plain-text heading and accessible name for this chart."},
				{Name: "scope", Type: "enum", Default: "entity", Description: "Group subtree to query. The default uses the current group or the group that owns the note or resource. Also accepts parent, root, global or a positive group ID. The viewer's access limits always apply.", Enum: []string{"entity", "parent", "root", "global"}},
			},
			Examples: []DocExample{
				{Title: "Bar chart", Code: `[chart title="Files by type" query="type = resource GROUP BY contentType COUNT() SUM(fileSize) AS bytes ORDER BY count DESC, contentType ASC"]`, Notes: "Switch from count to bytes to compare storage in the same order. Bars show the first 50 groups."},
				{Title: "Time series", Code: `[chart title="Uploads" query="type = resource GROUP BY created.month COUNT() ORDER BY created.month"]`, Notes: "The line shows uploads by UTC month, oldest first."},
				{Title: "Histogram", Code: `[chart title="File sizes" query="type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize"]`, Notes: "Each bar counts files in one 5 MB range."},
			},
		},
		{
			Name:        "comment",
			Syntax:      `[comment]...[/comment]`,
			Description: "Comments out part of a template or Description. Everything between [comment] and [/comment] is removed on the server before any other shortcode is read, so nothing inside runs and none of it is rendered. An HTML comment is different: the shortcodes inside it still run and the comment is sent to the browser. Comments nest. An unclosed [comment] hides everything after it, and a [/comment] with no opener is removed; the linter reports both. The opener accepts any attributes, such as reason=\"…\", and ignores them; it ends at its first ], so a value cannot contain one, and it must fit on one line. There is no way to write a literal [comment] on the page.",
			IsBlock:     BlockRequired,
			Attrs:       []DocAttr{},
			Examples: []DocExample{
				{Title: "Hide a section", Code: "[comment]\n  <h3>Related</h3>\n  [mrql query=\"type = note\"]\n[/comment]"},
				{Title: "Say why", Code: "[comment reason=\"old sidebar\"]<aside>[meta path=\"legacy\"]</aside>[/comment]"},
			},
		},
	}
}
