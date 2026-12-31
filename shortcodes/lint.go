package shortcodes

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mahresources/mrql"
	"mahresources/templatecomment"
)

// Lint severity levels.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// LintIssue is a single diagnostic anchored to a byte range in the input.
type LintIssue struct {
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// KnownShortcode is what the linter knows about one shortcode name.
type KnownShortcode struct {
	Name  string
	Block BlockCapability
	// Attrs is keyed by exact attribute name. Wildcard families are stored under
	// their prefix (e.g. "param-") with Wildcard=true on the DocAttr.
	Attrs map[string]DocAttr
	// Documented is true when the attribute set is authoritative (built-ins and
	// documented plugins). When false, attribute-level checks are skipped so an
	// undocumented plugin shortcode is not flagged for "unknown" attributes.
	Documented bool
}

// MRQLCheckOptions are what a shortcode's own attributes do to its query at
// render time: param-<name> binds $name, limit replaces any LIMIT in the
// query, and buckets caps the buckets of a GROUP BY.
type MRQLCheckOptions struct {
	// This says the shortcode binds $this references (runTemplateQuery), so
	// they are checked with stand-in values. Elsewhere they are an error.
	This    bool
	Params  map[string]string
	Limit   int
	Buckets int
	// ParseOnly asks only whether the query parses. A plugin shortcode's
	// query attribute is the plugin's own, so the built-in execution rules do
	// not apply to it.
	ParseOnly bool
}

// mrqlCheckOptionsWith is mrqlCheckOptions over params the caller already
// collected from attrs, shared read-only across the numbered queries.
func mrqlCheckOptionsWith(attrs map[string]string, suffix string, params map[string]string) MRQLCheckOptions {
	return MRQLCheckOptions{
		This:    true,
		Params:  params,
		Limit:   parseIntAttr(attrs["limit"+suffix], defaultMRQLShortcodeLimit),
		Buckets: parseIntAttr(attrs["buckets"+suffix], defaultMRQLShortcodeBuckets),
	}
}

// KnownShortcodes maps a shortcode name to its descriptor.
type KnownShortcodes map[string]KnownShortcode

// LintOptions configures a Lint run.
type LintOptions struct {
	// Known is the shortcode catalogue (built-ins plus enabled plugins). When
	// nil, only structural checks that don't need the catalogue run.
	Known KnownShortcodes
	// ValidateMRQL, when non-nil, validates every query the runtime would
	// execute, with the options the runtime applies to it, and its error is
	// surfaced as a lint issue. nil skips MRQL checks.
	ValidateMRQL func(query string, opts MRQLCheckOptions) error
	// PartialName, when non-empty, is the name of the partial whose content is
	// being linted. A [partial name="<PartialName>"] reference inside it is a
	// direct self-reference and is flagged as a warning.
	PartialName string
	// CSSMode marks content that is a stylesheet rather than markup, which is
	// what a CustomCSS slot holds. Nothing in the text says so — it carries no
	// <style> wrapper of its own — so an inline [meta] there has to be judged as
	// landing in CSS rather than as ordinary text.
	CSSMode bool
	// Carrier marks content that renders for a category or type rather than for
	// a group, resource or note (IsCarrierSlot), so $this has nothing to read.
	Carrier bool
	// PublicShare marks content that renders on a note's public share page only
	// (IsShareSlot), where queries, plugins and actions render nothing.
	PublicShare bool
	// EntityType is the type the content renders for ("group", "resource",
	// "note"), "" when it is not known. With it, a shortcode that works only on
	// another type is flagged.
	EntityType string
	// PartialExists, when non-nil, reports whether a template partial with that
	// name exists. A [partial] reference to a name it rejects is flagged
	// (finding 155: a reference to a partial that does not exist rendered nothing
	// at all and produced no diagnostic, while an invalid [mrql] query right
	// beside it was reported). nil disables the check, so a caller with no way to
	// resolve names behaves as before rather than reporting every partial as
	// missing. Lint memoizes it, so a template referencing one partial ten times
	// asks once.
	PartialExists func(name string) bool
	// TagExists, when non-nil, reports whether a tag has that name, ignoring
	// case. A [conditional tag=] it rejects is flagged as a warning. nil
	// disables the check. Lint memoizes it.
	TagExists func(name string) bool
	// ActionExists, when non-nil, reports whether the caller could see an
	// [action] button for that plugin action: the plugin is reachable for them
	// and the action is registered. An [action] it rejects is flagged as a
	// warning, with one wording for "missing" and "not yours", so lint cannot be
	// used to enumerate plugins. nil disables the check. Lint memoizes it.
	ActionExists func(plugin, name string) bool
	// SavedQuery, when non-nil, returns the text of a saved MRQL query, or false
	// when there is none. It lets lint see a LIMIT that [mrql saved=] replaces.
	// nil skips that check.
	SavedQuery func(name string) (string, bool)
	// Context, when set, cancels the lint. A lint that is cancelled or runs past
	// its work allowance reports one error issue instead of its findings.
	Context context.Context
	// MetaSchema, when set, is the carrier's metadata JSON Schema. A [meta]
	// path whose first segment is not one of its top-level properties is
	// flagged, since it renders empty. Empty, or a schema without properties,
	// skips the check.
	MetaSchema string
	// CheckHTMLBalance flags elements left open and closing tags that close
	// nothing (lintUnbalancedHTML). Off by default: template slots are
	// fragments, and the attribute-context checks read malformed markup on
	// purpose.
	CheckHTMLBalance bool

	work      *schemaWork // set by Lint; nil-safe everywhere it is used
	metaProps []string    // MetaSchema's top-level property names, set by Lint
}

// KnownFromBuiltins builds a KnownShortcodes catalogue seeded with the built-in
// shortcodes. Callers add plugin shortcodes on top. Keeping this
// derived from BuiltinDocs keeps lint in sync with the docs endpoint.
func KnownFromBuiltins() KnownShortcodes {
	k := make(KnownShortcodes)
	for _, d := range BuiltinDocs() {
		attrs := make(map[string]DocAttr, len(d.Attrs))
		for _, a := range d.Attrs {
			attrs[a.Name] = a
		}
		k[d.Name] = KnownShortcode{Name: d.Name, Block: d.IsBlock, Attrs: attrs, Documented: true}
	}
	return k
}

// conditionalOperators are the operator attributes on [conditional]; at least
// one must be present. Every operator present must pass (or any, with
// combine="any"). Shared with the conditional handler so lint and evaluation
// agree on the operator vocabulary.
var conditionalOperators = []string{"eq", "neq", "gt", "lt", "gte", "lte", "in", "contains", "matches", "before", "after", "on", "empty", "not-empty"}

// builtinBaseNames is used for near-miss detection of misspelled shortcodes.
var builtinBaseNames = []string{"meta", "datetime", "pills", "property", "calc", "mrql", "conditional", "link", "each", "item", "partial", "lazy", "details", "reload", "autorefresh", "using", "similar", "thumbnail", "gallery", "calendar", "inspect", "adjacent", "excerpt", "comment", "action", "tabs", "pivot", "chart", "relations", "stats"}

// looseBracketPattern finds bracket expressions that lead with an identifier,
// used to detect shortcode-looking brackets that did not parse as real
// shortcodes (typos, malformed plugin refs).
var looseBracketPattern = regexp.MustCompile(`\[/?([a-zA-Z][a-zA-Z0-9_:-]*)`)

// Lint parses shortcode markup and returns diagnostics. It never executes any
// shortcode: all checks are pure parsing plus (optionally) an MRQL syntax check
// on query attributes. Issues are returned sorted by start offset.
//
// Template comments are removed before rendering, so the text linted is the
// text with them removed: what is inside one is not checked, and what removing
// one joins together is. Offsets are mapped back to input.
func Lint(input string, opts LintOptions) []LintIssue {
	if len(input) > MaxLintSourceBytes {
		return lintTooLarge("template")
	}
	w := newLintWork(opts.Context)
	opts.work = w
	opts.metaProps = metaSchemaProperties(opts.MetaSchema)
	if !w.poll() || !w.charge(1+len(input)/64) {
		return lintTooComplex()
	}
	comments := templatecomment.StripMapped(input)
	toOriginal := comments.ToOriginal
	issues := lintText(comments.Text, opts)
	if !w.poll() {
		return lintTooComplex()
	}
	for i := range issues {
		start := toOriginal(issues[i].Start)
		end := templatecomment.EndToOriginal(toOriginal, issues[i].End)
		issues[i].Start, issues[i].End = start, max(end, start)
	}
	for _, o := range comments.Unclosed {
		issues = append(issues, LintIssue{Start: o.Start, End: o.End, Severity: SeverityError,
			Message: "[comment] is never closed, so everything after it is hidden: add [/comment]"})
	}
	for _, c := range comments.Strays {
		issues = append(issues, LintIssue{Start: c.Start, End: c.End, Severity: SeverityWarning,
			Message: "[/comment] has no matching [comment] and is removed"})
	}
	sortLintIssues(issues)
	return issues
}

// MaxLintSourceBytes is the largest source Lint and LintMetaSchema read. Every
// lint allocation is linear in at most this much, whoever the caller is; the
// harness caps generated content far below it.
const MaxLintSourceBytes = 1 << 20

// lintTooLarge is the single issue for a source over MaxLintSourceBytes.
func lintTooLarge(what string) []LintIssue {
	return []LintIssue{{Severity: SeverityError, Message: "The " + what + " is too large to check: lint reads at most 1 MiB."}}
}

// lintTooComplex is the single issue a lint reports when it ran past its work
// allowance or was cancelled; the partial findings are not trustworthy.
func lintTooComplex() []LintIssue {
	return []LintIssue{{Severity: SeverityError, Message: "The template is too complex to check: it ran past the lint's work allowance or was cancelled. Split it up or simplify it."}}
}

func sortLintIssues(issues []LintIssue) {
	sort.SliceStable(issues, func(i, j int) bool {
		if issues[i].Start != issues[j].Start {
			return issues[i].Start < issues[j].Start
		}
		return issues[i].End < issues[j].End
	})
}

// lintText is Lint over text with no template comments left in it.
func lintText(input string, opts LintOptions) []LintIssue {
	var issues []LintIssue
	w := opts.work
	regexes := NewRegexAllowance(opts.Context) // one compile budget for every matches* of this lint
	add := func(start, end int, severity, msg string) {
		// The message is reserved before it is kept.
		if !w.chargeBytes(len(msg) + 32) {
			return
		}
		issues = append(issues, LintIssue{Start: start, End: end, Severity: severity, Message: msg})
	}

	// Finding 155: memoized so a template that references the same partial many
	// times resolves it once per lint run.
	var partialExists func(string) bool
	if opts.PartialExists != nil {
		seen := map[string]bool{}
		partialExists = func(name string) bool {
			if got, ok := seen[name]; ok {
				return got
			}
			got := opts.PartialExists(name)
			seen[name] = got
			return got
		}
	}

	var tagExists func(string) bool
	if opts.TagExists != nil {
		seen := map[string]bool{}
		tagExists = func(name string) bool {
			if got, ok := seen[name]; ok {
				return got
			}
			got := opts.TagExists(name)
			seen[name] = got
			return got
		}
	}

	// Memoized like partialExists: a list template with one [action] per row
	// type asks once per (plugin, name).
	var actionExists func(plugin, name string) bool
	if opts.ActionExists != nil {
		seen := map[[2]string]bool{}
		actionExists = func(plugin, name string) bool {
			key := [2]string{plugin, name}
			if got, ok := seen[key]; ok {
				return got
			}
			got := opts.ActionExists(plugin, name)
			seen[key] = got
			return got
		}
	}

	// Tokens are collected under the parser's caps (a meter forced into its
	// limited mode): the match collection is bounded before it is retained and
	// the collection loops consult the context. A source past a cap is "too
	// complex to check", through the lint's own work object.
	lm := &renderMeter{ctx: opts.Context, budget: RenderBudget{ParsedSourceBytes: 1 << 62}, cssMode: opts.CSSMode, renderUsage: &renderUsage{}}
	tokens, scan := scanTokensM(lm, input, false)
	if lm.Err() != nil {
		w.fail()
		return nil
	}
	if !w.charge(1 + len(tokens)) {
		return nil
	}

	// A shortcode inside an HTML comment still runs, and the comment reaches the
	// browser. A stylesheet has no HTML comments, so CSS is left alone.
	if htmlComments := htmlCommentSpans(input); !opts.CSSMode && len(htmlComments) > 0 {
		next := 0
		for _, tk := range tokens { // sorted by start, like htmlComments
			if !w.step() {
				return nil
			}
			for next < len(htmlComments) && htmlComments[next].End <= tk.start {
				next++
			}
			if next == len(htmlComments) {
				break
			}
			if !tk.closing && htmlComments[next].Start < tk.start {
				add(tk.start, tk.end, SeverityInfo,
					"["+tk.name+"] inside an HTML comment still runs and is sent to the browser: use [comment]…[/comment] to remove it")
			}
		}
	}

	// Track real token start offsets so the loose-bracket scan can skip them.
	realStarts := make(map[int]bool, len(tokens))
	for _, tk := range tokens {
		realStarts[tk.start] = true
	}

	// Inner content per conditional block (opener.start -> inner text), for
	// counting [else] dividers.
	condInner := conditionalInnerRanges(input, tokens)

	bindings := lintElementBindings(w, lm, input, tokens)
	if !w.ok() {
		return nil
	}
	reloadSpans := namedBlockSpans(tokens, "reload")
	linkSpans := namedBlockSpans(tokens, "link")

	// --- Structural checks over the token stream ---
	for _, tk := range tokens {
		if !w.step() {
			return nil
		}
		known, isKnown := opts.Known[tk.name]

		if tk.closing {
			if tk.name == "gallery" && tk.matched {
				continue // lintGallery reports it on the opener
			}
			if isKnown && known.Block == BlockNo {
				add(tk.start, tk.end, SeverityError,
					"["+tk.name+"] is an inline shortcode and cannot have a closing tag")
				continue
			}
			if !tk.matched {
				add(tk.start, tk.end, SeverityError,
					"orphan closing tag [/"+tk.name+"] has no matching opener")
			}
			continue
		}

		// Opener: a block-required shortcode with no closer is unclosed.
		if isKnown && known.Block == BlockRequired && !tk.matched {
			add(tk.start, tk.end, SeverityError,
				"["+tk.name+"] must be a block: ["+tk.name+"]…[/"+tk.name+"]")
		}
	}

	// One markup scan for every bare value in the template, rather than one per
	// shortcode: the scan is forward-only from the start of the document, so
	// doing it per token made a template with many of them quadratic.
	// Every shortcode that emits a bare value gets the placement analysis, not
	// just [meta inline]: the danger is the value landing where escaping does
	// not reach, and [property], [item] and [mrql value=] put values in exactly
	// the same places. [property path="Description" raw="true"] is in this
	// repo's own reference panel.
	var valueSpans []bareValueSpan
	for _, tk := range tokens {
		if !tk.closing && emitsBareValue(tk.name, tk.attrs) {
			valueSpans = append(valueSpans, bareValueSpan{start: tk.start, end: tk.end})
		}
	}
	valueContexts, valueContextsOff := attributeContextsForW(w, input, valueSpans)
	if !w.ok() {
		return nil
	}

	// [meta] inside these bodies reads another entity (or a query row), whose
	// schema is not the one being edited, so the schema check skips them.
	// path= on a [conditional] still reads the page's entity in an [each].
	otherEntity := otherEntitySpans(w, lm, input, tokens)
	if !w.ok() {
		return nil
	}
	var otherContext [][2]int
	if len(opts.metaProps) > 0 {
		otherContext = append(append(otherContext, otherEntity...), namedBlockSpans(tokens, "each")...)
	}

	// pageProps is what a Meta path read off the entity at pos is checked
	// against: only the page's own entity has the schema.
	pageProps := func(pos int) []string {
		if withinSpans(pos, otherEntity) {
			return nil
		}
		return opts.metaProps
	}

	mrqlSpans := namedBlockSpans(tokens, "mrql")

	// --- Attribute and semantic checks over opener tokens ---
	zones := &zoneLookups{} // one tz= lookup allowance for the whole pass
	for i, tk := range tokens {
		if tk.closing {
			continue
		}
		if !w.charge(1 + len(tk.attrs)) {
			return nil
		}
		if opts.PublicShare {
			lintPublicShare(tk, add)
		}
		known, isKnown := opts.Known[tk.name]
		if !isKnown || !known.Documented {
			continue
		}

		// Missing required attributes.
		for name, a := range known.Attrs {
			if a.Wildcard || !a.Required {
				continue
			}
			if v, ok := tk.attrs[name]; !ok || strings.TrimSpace(v) == "" {
				add(tk.start, tk.end, SeverityError,
					"["+tk.name+"] is missing required attribute \""+name+"\"")
			}
		}

		// Unknown attributes (warning — documented shortcodes only).
		for attrName := range tk.attrs {
			if knownAttr(known, attrName) {
				continue
			}
			// [conditional] accepts numbered-suffix source/operator attrs
			// (path2, eq2, …) for multi-value conditions.
			if tk.name == "conditional" {
				if base := stripTrailingDigits(attrName); base != attrName && knownAttr(known, base) {
					continue
				}
			}
			add(tk.start, tk.end, SeverityWarning,
				"unknown attribute \""+attrName+"\" on ["+tk.name+"]")
		}

		// Escaping the value keeps it from breaking out of a quoted attribute,
		// and nothing more. Three surrounding contexts defeat it entirely, and
		// they matter because the boundary is real: category templates are
		// authored by admins/editors, but the Meta values they interpolate are
		// written by ordinary users.
		if emitsBareValue(tk.name, tk.attrs) {
			label := "[" + tk.name + "]"
			if tk.name == "meta" {
				label = "[meta inline]"
			}
			// [calc] and [stats] have no raw= and always escape.
			raw := tk.attrs["raw"] == "true" && tk.name != "calc" && tk.name != "stats"
			on := valueContexts[tk.start]
			off, differs := valueContextsOff[tk.start]
			seen := map[string]bool{}
			for _, msg := range unsafeAttributeContexts(on, raw, opts.CSSMode, label) {
				if seen[msg] {
					continue
				}
				seen[msg] = true
				add(tk.start, tk.end, SeverityWarning, msg)
			}
			if tk.name == "excerpt" && strings.TrimSpace(tk.attrs["more"]) != "" &&
				(on.attr != "" || on.inName || off.attr != "" || off.inName) {
				add(tk.start, tk.end, SeverityError, "[excerpt] more= cannot be used in an attribute: it can emit link markup")
			}
			// The scripting-disabled reading, for the occurrences whose two
			// browser readings differ. Its warnings carry the scripting-mode
			// qualifier; identical strings are not repeated.
			if differs {
				for _, msg := range unsafeAttributeContexts(off, raw, opts.CSSMode, label) {
					if seen[msg] {
						continue
					}
					seen[msg] = true
					add(tk.start, tk.end, SeverityWarning, msg)
				}
			}
		}

		if valueFormatShortcodes[tk.name] {
			lintValueFormat(tk, zones, add)
		}

		onPage := !withinSpans(tk.start, otherEntity)
		noEntity := opts.Carrier && onPage
		if onPage {
			if problem := entityProblem(tk, opts.EntityType, noEntity); problem != "" {
				add(tk.start, tk.end, SeverityError, problem)
			}
		}

		// Name-specific semantic checks.
		switch tk.name {
		case "item":
			if !bindings[tk.start] {
				add(tk.start, tk.end, SeverityWarning, "[item] is only bound at "+elementBindingPlacement)
			}
		case "using":
			lintUsing(w, tk, bindings[tk.start], add)
		case "similar":
			// The renderer's own validation, so lint and page say the same thing.
			if _, problem := parseSimilarAttrs(tk.attrs); problem != "" {
				add(tk.start, tk.end, SeverityError, problem)
			}
			if insideSpans(tk.start, reloadSpans) {
				add(tk.start, tk.end, SeverityError,
					"[similar] cannot be used inside a [reload] button face")
			}
		case "thumbnail":
			lintThumbnail(tk, add)
		case "gallery":
			lintGallery(w, tk, reloadSpans, linkSpans, add)
		case "link":
			lintLinkedThumbnail(input, tokens, i, add)
		case "calendar":
			lintCalendar(tk, reloadSpans, add)
		case "chart":
			if insideSpans(tk.start, reloadSpans) {
				add(tk.start, tk.end, SeverityError, chartReloadError)
			}
			if strings.TrimSpace(tk.attrs["query"]) != "" {
				start, end := attrOffsetW(w, tk, "query")
				if plan, err := parseChart(tk.attrs); err != nil {
					add(start, end, SeverityError, err.Error())
				} else if opts.ValidateMRQL != nil {
					if err := opts.ValidateMRQL(tk.attrs["query"], MRQLCheckOptions{Limit: plan.limit}); err != nil {
						add(start, end, SeverityError, "MRQL error in query: "+err.Error())
					}
				}
			}
		case "pivot":
			lintPivot(w, tk, reloadSpans, add)
		case "action":
			lintAction(tk, reloadSpans, actionExists, add)
		case "calc":
			lintCalc(tk, opts, otherContext, bindings[tk.start], add)
		case "excerpt":
			lintExcerpt(tk, opts, otherContext, reloadSpans, add)
		case "relations":
			lintRelations(tk, reloadSpans, add)
		case "reload":
			// A <button> may not contain another button. The renderer refuses the
			// whole thing rather than emit invalid interactive nesting, so say so
			// here while the author can still see which one is at fault.
			if insideSpans(tk.start, reloadSpans) {
				add(tk.start, tk.end, SeverityError,
					"[reload] cannot contain another [reload]")
			}
		case "autorefresh":
			if on, set := tk.attrs["on"]; set && strings.TrimSpace(on) != "edit" {
				add(tk.start, tk.end, SeverityError,
					`[autorefresh] on= accepts only "edit"`)
			}
			if insideSpans(tk.start, reloadSpans) {
				add(tk.start, tk.end, SeverityError,
					"[autorefresh] cannot be used inside a [reload] button face")
			}
		case "lazy", "details", "inspect", "adjacent":
			// Each emits a block, and a button takes phrasing content only. The
			// renderer refuses them here for the same reason.
			if tk.name == "adjacent" {
				if v, set := tk.attrs["series"]; set && strings.TrimSpace(v) != "true" && strings.TrimSpace(v) != "false" {
					add(tk.start, tk.end, SeverityError, `[adjacent] series must be "true" or "false"`)
				}
			}
			if insideSpans(tk.start, reloadSpans) {
				add(tk.start, tk.end, SeverityError,
					"["+tk.name+"] cannot be used inside a [reload] button face")
			}
		case "partial":
			refName := strings.TrimSpace(tk.attrs["name"])
			if opts.PartialName != "" && tk.attrs["name"] == opts.PartialName {
				add(tk.start, tk.end, SeverityWarning,
					"[partial] references itself; this recursion stops at the depth limit")
			} else if partialExists != nil && refName != "" && !partialExists(refName) {
				// Finding 155. A warning rather than an error: the partial may be
				// about to be created, and lint must never block a save.
				add(tk.start, tk.end, SeverityWarning,
					`no template partial named "`+refName+`" exists; this renders nothing`)
			}
		case "meta":
			if !withinSpans(tk.start, otherContext) {
				if msg := metaPathIssue(tk.attrs["path"], opts.metaProps); msg != "" {
					add(tk.start, tk.end, SeverityWarning, msg)
				}
			}
			if strings.TrimSpace(tk.attrs["default"]) != "" && tk.attrs["hide-empty"] == "true" {
				add(tk.start, tk.end, SeverityWarning,
					`[meta] has both hide-empty and default; hide-empty wins and the default is never shown`)
			}
			// raw, format and layout are documented attributes of [meta], so
			// they no longer draw an "unknown attribute" warning — but only the
			// inline renderer reads them (RenderMetaShortcode branches on
			// inline=="true"), so without it they do nothing and, until this,
			// nothing said so. raw is the one that matters: an author who wrote
			// it believes escaping is off when it is not.
			//
			// raw="false" is deliberately quiet. It is a no-op the author asked
			// for and is the default anyway, so reporting it is noise; only a
			// raw= that was meant to change something is worth a line.
			if tk.attrs["inline"] != "true" {
				if tk.attrs["raw"] == "true" {
					add(tk.start, tk.end, SeverityWarning,
						`[meta] has raw="true" without inline="true"; only the inline form reads it, so it is ignored and the value is still escaped`)
				}
				// Not TrimSpace: formatTimeValue reads layout != "", so
				// layout=" " is an active layout that formats a date as one
				// space. An attribute that does something is worth a line even
				// when what it does is silly.
				for _, attr := range metaInlineOnlyAttrs(tk.attrs) {
					// format/layout keep their old non-empty test; a value-format
					// attribute counts when present, since ellipsis="" means
					// something.
					if v, set := tk.attrs[attr]; v != "" || (set && attr != "format" && attr != "layout") {
						add(tk.start, tk.end, SeverityWarning,
							`[meta] has `+attr+`= without inline="true"; only the inline form reads it, so the formatting you asked for is ignored`)
					}
				}
			} else if tk.attrs["editable"] == "true" {
				// The mirror of the same rule: inline emits the bare value, so
				// there is no widget for editable to turn on.
				add(tk.start, tk.end, SeverityWarning,
					`[meta] has editable="true" with inline="true", which renders the bare value and no widget, so editable is ignored`)
			}
		case "mrql":
			if strings.TrimSpace(tk.attrs["query"]) == "" && strings.TrimSpace(tk.attrs["saved"]) == "" {
				add(tk.start, tk.end, SeverityError,
					"[mrql] requires a \"query\" or \"saved\" attribute")
			}
			lintTableColumns(w, tk, mrqlItemTemplate(lm, input, tk, mrqlSpans), add)
			// Inline scalar mode (value=) and a block body are mutually exclusive:
			// value= renders a single value, so the body is silently ignored.
			// The renderer's predicate: any non-empty value=, even blank.
			if tk.attrs["value"] != "" && tk.matched {
				add(tk.start, tk.end, SeverityError,
					"[mrql value=…] renders a single value and cannot have a block body; the body is ignored")
			}
		case "property":
			lintRelationPath(w, tk, "path", otherEntity, add)
		case "stats":
			if metric := strings.TrimSpace(tk.attrs["metric"]); metric != "" && !isValidGroupStatMetric(metric) {
				start, end := attrOffsetW(w, tk, "metric")
				add(start, end, SeverityError, fmt.Sprintf(`[stats] unknown metric %q`, metric))
			}
			if format := strings.TrimSpace(tk.attrs["format"]); format != "" && !statsFormatAllowed(format) {
				start, end := attrOffsetW(w, tk, "format")
				add(start, end, SeverityError, fmt.Sprintf(`[stats] format %q is not a numeric format supported by [stats]`, format))
			}
		case "conditional":
			lintRelationPath(w, tk, "field", otherEntity, add)
			_, isTag := tk.attrs["tag"]
			_, isStat := tk.attrs["stat"]
			if _, item := tk.attrs["item"]; !item && !isTag && !isStat &&
				strings.TrimSpace(tk.attrs["path"]) == "" &&
				strings.TrimSpace(tk.attrs["field"]) == "" &&
				strings.TrimSpace(tk.attrs["mrql"]) == "" {
				add(tk.start, tk.end, SeverityError,
					"[conditional] needs a \"path\", \"field\", or \"mrql\" attribute to test, or a \"tag\", \"stat\", or \"item\" in a loop")
			}
			if !isTag && !hasAnyOperator(tk.attrs) {
				add(tk.start, tk.end, SeverityError,
					"[conditional] needs a comparison operator (eq, neq, gt, lt, gte, lte, in, contains, matches, before, after, on, empty, not-empty)")
			}
			// Invalid regex in any matches operator (matches, matches2, …) is an
			// error at edit time — at render it silently evaluates to false.
			for attrName, attrVal := range tk.attrs {
				if stripTrailingDigits(attrName) == "matches" {
					if !w.step() {
						return nil
					}
					if _, err := regexes.Compile(attrVal); err != nil {
						start, end := attrOffsetW(w, tk, attrName)
						var tooBig *RegexTooComplexError
						if errors.As(err, &tooBig) {
							add(start, end, SeverityError,
								"regular expression in "+attrName+" is too complex ("+tooBig.Reason+"), so it is never evaluated and never matches")
						} else if opts.Context != nil && opts.Context.Err() != nil {
							w.poll()
							return nil
						} else {
							add(start, end, SeverityError,
								"invalid regular expression in "+attrName+": "+err.Error())
						}
					}
				}
			}
			condEntityType := ""
			if onPage {
				condEntityType = opts.EntityType
			}
			lintConditionSets(w, lm, tk, condInner[tk.start], bindings[tk.start], noEntity, condEntityType, pageProps(tk.start), tagExists, add)
			if inner, ok := condInner[tk.start]; ok && w.charge(1+len(inner)/8) && countTopLevelElseM(lm, inner) > 1 {
				add(tk.start, tk.end, SeverityError,
					"[conditional] has more than one [else] divider")
			}
		}

		// MRQL check on every query the runtime executes, with its options.
		if opts.ValidateMRQL != nil {
			// The param-* attributes are the same for every numbered query of
			// one opener, so they are collected once and the map is shared
			// read-only.
			sharedParams := collectShortcodeParams(tk.attrs)
			checkOptions := func(attrs map[string]string, suffix string) MRQLCheckOptions {
				return mrqlCheckOptionsWith(attrs, suffix, sharedParams)
			}
			check := func(query string, checkOpts MRQLCheckOptions, start, end int, label string) {
				if strings.TrimSpace(query) == "" {
					return
				}
				if err := opts.ValidateMRQL(query, checkOpts); err != nil {
					add(start, end, SeverityError, "MRQL error in "+label+": "+err.Error())
				} else if checkOpts.This {
					lintThis(query, noEntity, pageProps(tk.start), func(severity, msg string) {
						add(start, end, severity, msg)
					})
				}
			}
			switch tk.name {
			case "mrql":
				// The runtime prefers a non-empty inline query over saved=, so a
				// saved query alone is the only one left unchecked.
				start, end := attrOffsetW(w, tk, "query")
				check(tk.attrs["query"], checkOptions(tk.attrs, ""), start, end, "query")
				text := tk.attrs["query"]
				if saved := tk.attrs["saved"]; text == "" && saved != "" && opts.SavedQuery != nil {
					start, end = attrOffsetW(w, tk, "saved")
					text, _ = opts.SavedQuery(saved)
				}
				note := func(severity, msg string) { add(start, end, severity, msg) }
				if strings.TrimSpace(text) != "" {
					lintMRQLCount(tk.attrs, text, note)
				}
				lintMRQLPager(tk.attrs, text, insideSpans(tk.start, reloadSpans), note)
			case "using":
				start, end := attrOffsetW(w, tk, "query")
				check(tk.attrs["query"], MRQLCheckOptions{This: true, Params: sharedParams, Limit: 1}, start, end, "query")
			case "gallery":
				if query, limit, ok := galleryLintQuery(tk.attrs); ok {
					start, end := attrOffsetW(w, tk, "query")
					check(query, MRQLCheckOptions{This: true, Limit: limit}, start, end, "query")
				}
			case "calendar":
				start, end := attrOffsetW(w, tk, "mrql")
				for _, q := range calendarLintQueries(tk.attrs) {
					check(q.query, q.opts, start, end, "mrql")
				}
			case "pivot":
				// Only a pivot that composes runs a query; lintPivot reported
				// why one does not.
				if composed, _, err := pivotQuery(tk.attrs); err == nil {
					start, end := attrOffsetW(w, tk, "query")
					check(composed, MRQLCheckOptions{Limit: pivotFetchLimit + 1}, start, end, "query")
				}
			case "conditional":
				forEachConditionalQuery(tk.attrs, func(attr, suffix string) {
					start, end := attrOffsetW(w, tk, attr)
					check(tk.attrs[attr], checkOptions(tk.attrs, suffix), start, end, attr)
					lintConditionCount(tk.attrs, suffix, func(severity, msg string) { add(start, end, severity, msg) })
				})
				// [elseif] is a divider, not a token, but its guard runs.
				if inner, ok := condInner[tk.start]; ok {
					// SlotTagSpans and SplitBranches re-parse the body for every
					// conditional, nested ones included: charge each.
					if !w.charge(1 + 2*len(inner)/8) {
						return nil
					}
					dividers := slotTagSpansM(lm, "conditional", inner)
					for i, branch := range splitBranchesM(lm, inner) {
						if i == 0 || branch.IsElse {
							continue
						}
						span := dividers[i-1]
						guard := token{start: tk.end + span[0], end: tk.end + span[1], raw: inner[span[0]:span[1]]}
						guardParams := collectShortcodeParams(branch.Attrs)
						forEachConditionalQuery(branch.Attrs, func(attr, suffix string) {
							start, end := attrOffsetW(w, guard, attr)
							check(branch.Attrs[attr], mrqlCheckOptionsWith(branch.Attrs, suffix, guardParams), start, end, "[elseif] "+attr)
							lintConditionCount(branch.Attrs, suffix, func(severity, msg string) { add(start, end, severity, msg) })
						})
					}
				}
			default:
				// A plugin shortcode's query is the plugin's own: only parsed.
				// No other built-in runs a query.
				if strings.HasPrefix(tk.name, "plugin:") {
					for _, attr := range []string{"query", "mrql"} {
						start, end := attrOffsetW(w, tk, attr)
						check(tk.attrs[attr], MRQLCheckOptions{ParseOnly: true}, start, end, attr)
					}
				}
			}
		}
	}

	lintStrayCloseTags(w, lm, input, tokens, scan.tabOpeners, add)
	lintTabs(w, lm, input, tokens, scan, opts.CSSMode, add)
	if opts.CheckHTMLBalance && !opts.CSSMode {
		lintUnbalancedHTML(w, input, tokens, scan.tabOpeners, add)
	}
	if lm.Err() != nil {
		w.fail()
		return nil
	}

	// --- Loose bracket scan for shortcode-looking typos (info) ---
	// Inside a stylesheet a bracket can be an attribute selector ([disabled]).
	looseMatches := looseBracketPattern.FindAllStringSubmatchIndex(input, budgetedTokenCap+1)
	if len(looseMatches) > budgetedTokenCap {
		w.fail()
		return nil
	}
	// Bracket text quoted inside a real opener's attributes is attribute text.
	var openerSpans [][2]int
	for _, tk := range tokens {
		if !tk.closing {
			openerSpans = append(openerSpans, [2]int{tk.start, tk.end})
		}
	}
	for _, m := range looseMatches {
		if !w.step() {
			return nil
		}
		pos := m[0]
		if realStarts[pos] || insideSortedSpans(pos, scan.tabOpeners) || insideSortedSpans(pos, openerSpans) {
			continue
		}
		name := input[m[2]:m[3]]
		// [tab] is [tabs]' slot tag, which lintTabs reports where it is literal.
		if name == "else" || name == "elseif" || name == "tab" {
			continue
		}
		if strings.HasPrefix(name, "plugin:") {
			add(pos, m[1], SeverityInfo,
				"malformed plugin shortcode; expected [plugin:<plugin>:<name> …]")
			continue
		}
		inCSS := opts.CSSMode || insideSortedSpans(pos, scan.styles)
		if suggestion := nearMissBuiltin(name); suggestion != "" {
			if suggestion == name && inCSS && cssLiteralOpener(input, pos, m[3]) {
				continue
			}
			if suggestion == name && attachedToWord(input, pos) {
				// A CSS arbitrary value such as max-w-[calc(100%-1rem)]: the
				// name is followed by neither whitespace nor "]", so it is text.
				continue
			}
			if suggestion == name {
				add(pos, m[1], SeverityInfo,
					"["+name+"…] looks like an incomplete or malformed shortcode")
			} else {
				add(pos, m[1], SeverityInfo,
					"unknown shortcode \"["+name+"]\"; did you mean ["+suggestion+"]?")
			}
		} else if !inCSS && looksLikeShortcode(input, pos, m[3], name) {
			add(pos, m[1], SeverityInfo,
				"["+name+"] is not a shortcode, so it renders as literal text")
		}
	}

	sortLintIssues(issues)
	return issues
}

// lintUsing checks a [using] opener: exactly one target source, a type exactly
// where the source needs one, and values the handler would refuse. Each error
// here is a case RenderUsingShortcode renders as an error marker, and each
// warning one where it silently ignores what the author wrote.
func lintUsing(w *schemaWork, tk token, itemBound bool, add func(start, end int, severity, msg string)) {
	var sources []string
	for _, name := range usingSources {
		if strings.TrimSpace(tk.attrs[name]) != "" {
			sources = append(sources, name)
		}
	}
	switch len(sources) {
	case 0:
		add(tk.start, tk.end, SeverityError,
			"[using] needs one of id, id-path, id-prop, id-item, rel or query to name its target")
		return
	case 1:
	default:
		add(tk.start, tk.end, SeverityError,
			"[using] takes exactly one of id, id-path, id-prop, id-item, rel or query; found "+strings.Join(sources, ", "))
		return
	}
	source := sources[0]

	typ := strings.TrimSpace(tk.attrs["type"])
	typeItem := strings.TrimSpace(tk.attrs["type-item"])
	if source == "id-item" && !itemBound {
		add(tk.start, tk.end, SeverityWarning,
			"[using] id-item has no element here, so this renders the [else] branch: id-item is only bound at "+elementBindingPlacement)
	}
	switch {
	case typeItem != "" && source != "id-item":
		add(tk.start, tk.end, SeverityError, "[using] type-item works only with id-item")
	case typeItem != "" && typ != "":
		add(tk.start, tk.end, SeverityError, "[using] takes type or type-item, not both")
	case typeItem != "":
	case source == "rel" || source == "query":
		if typ != "" {
			add(tk.start, tk.end, SeverityWarning,
				`[using] ignores type= with `+source+`=: `+map[string]string{"rel": "rel always names a group", "query": "the query names its own type"}[source])
		}
	default:
		if typ == "" {
			msg := `[using] with ` + source + `= needs type="group", "resource" or "note"`
			if source == "id-item" {
				msg += `, or type-item naming the element's type`
			}
			add(tk.start, tk.end, SeverityError, msg)
		} else if !usingTypes[typ] {
			start, end := attrOffsetW(w, tk, "type")
			add(start, end, SeverityError,
				`[using] type must be "group", "resource" or "note", not "`+typ+`"`)
		}
	}

	if source != "query" {
		_, hasScope := tk.attrs["scope"]
		if hasScope || len(collectShortcodeParams(tk.attrs)) > 0 {
			add(tk.start, tk.end, SeverityWarning,
				"[using] reads scope= and param-… only with query=; a lookup by ID ignores them")
		}
	}

	switch source {
	case "id":
		if _, ok := parseEntityID(strings.TrimSpace(tk.attrs["id"])); !ok {
			start, end := attrOffsetW(w, tk, "id")
			add(start, end, SeverityError, "[using] id must be a positive whole number")
		}
	case "id-prop":
		prop := strings.TrimSpace(tk.attrs["id-prop"])
		if strings.HasSuffix(prop, "CategoryId") || strings.HasSuffix(prop, "TypeId") {
			start, end := attrOffsetW(w, tk, "id-prop")
			add(start, end, SeverityWarning,
				"[using] id-prop=\""+prop+"\" holds a category ID, and categories are not a [using] target; this renders the [else] branch or the wrong entity")
		}
	case "rel":
		if rel := strings.TrimSpace(tk.attrs["rel"]); rel != "owner" && rel != "root" {
			start, end := attrOffsetW(w, tk, "rel")
			add(start, end, SeverityError, `[using] rel must be "owner" or "root", not "`+rel+`"`)
		}
	case "query":
		// Shape checks only; whether the query is valid at all is the
		// ValidateMRQL pass's job, so a parse failure is left to it.
		parsed, err := mrql.Parse(tk.attrs["query"])
		if err != nil {
			return
		}
		start, end := attrOffsetW(w, tk, "query")
		if parsed.IsSummary() {
			add(start, end, SeverityError,
				"[using] query cannot use aggregates: it needs one entity, not a summary row")
			return
		}
		if parsed.GroupBy != nil {
			add(start, end, SeverityError,
				"[using] query cannot use GROUP BY: it needs one entity, not buckets")
			return
		}
		// The type can come from a param (type = $t), so bind before reading it,
		// as the executor does. A binding failure is ValidateMRQL's to report.
		params := map[string]any{}
		for k, v := range collectShortcodeParams(tk.attrs) {
			params[k] = v
		}
		if mrql.BindParams(parsed, params) == nil && mrql.ExtractEntityType(parsed) == mrql.EntityUnspecified {
			add(start, end, SeverityWarning,
				"[using] query does not name an entity type (type = group, resource or note), so its first result may be any of the three")
		}
		if len(parsed.OrderBy) == 0 {
			add(start, end, SeverityWarning,
				"[using] query has no ORDER BY, so which match becomes the target is not stable")
		}
	}
}

// knownAttr reports whether attrName is a recognized attribute on known,
// honoring wildcard prefix families (e.g. "param-tag" matches "param-").
func knownAttr(known KnownShortcode, attrName string) bool {
	if _, ok := known.Attrs[attrName]; ok {
		return true
	}
	for _, a := range known.Attrs {
		if a.Wildcard && len(attrName) > len(a.Name) && strings.HasPrefix(attrName, a.Name) {
			return true
		}
	}
	return false
}

// stripTrailingDigits removes a trailing run of ASCII digits, so "eq2" → "eq"
// and "path10" → "path". Used to recognize numbered-suffix conditional attrs.
func stripTrailingDigits(s string) string {
	end := len(s)
	for end > 0 && s[end-1] >= '0' && s[end-1] <= '9' {
		end--
	}
	return s[:end]
}

func hasAnyOperator(attrs map[string]string) bool {
	for _, op := range conditionalOperators {
		if _, ok := attrs[op]; ok {
			return true
		}
	}
	return false
}

// attrOffsetW is attrOffset that charges the scan of the opener, which restarts
// at its beginning for every diagnostic.
func attrOffsetW(w *schemaWork, tk token, attr string) (int, int) {
	if !w.charge(1 + len(tk.raw)/8) {
		return tk.start, tk.end
	}
	needle := attr + "="
	for from := 0; ; {
		idx := strings.Index(tk.raw[from:], needle)
		if idx < 0 {
			break
		}
		idx += from
		if idx > 0 {
			switch tk.raw[idx-1] {
			case ' ', '\t', '\n', '\r':
				return tk.start + idx, tk.end
			}
		}
		from = idx + 1
	}
	return tk.start, tk.end
}

// nearMissBuiltin returns a suggested built-in name for a misspelled bracket
// identifier, or "" if none is close. An exact match returns the name itself
// (signaling a malformed-but-recognizable bracket). Names that contain a
// built-in as a prefix ("[metas]", "[calculated]") reach here too: the
// shortcode regex ends a name at whitespace or "]", so they are literal text,
// and a one-character extension is reported as a typo.
func nearMissBuiltin(name string) string {
	for _, base := range builtinBaseNames {
		if name == base {
			return base
		}
	}
	if len(name) < 3 {
		return ""
	}
	for _, base := range builtinBaseNames {
		// Abbreviation: "condition" / "prop" for a longer built-in.
		if len(name) >= 4 && strings.HasPrefix(base, name) {
			return base
		}
		// Single-character typo (substitution / insertion / deletion).
		if editDistanceAtMost1(name, base) {
			return base
		}
	}
	return ""
}

// attachedToWord reports whether the bracket at pos directly follows an
// identifier or class-name character, as in a Tailwind arbitrary value.
func attachedToWord(input string, pos int) bool {
	if pos == 0 {
		return false
	}
	c := input[pos-1]
	return c == '-' || c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// editDistanceAtMost1 reports whether a and b differ by at most one single-
// character edit (substitution, insertion, or deletion). Cheaper and less
// noisy than a full Levenshtein threshold for typo detection.
func editDistanceAtMost1(a, b string) bool {
	la, lb := len(a), len(b)
	if la > lb {
		a, b = b, a
		la, lb = lb, la
	}
	if lb-la > 1 {
		return false
	}
	if la == lb {
		diff := 0
		for i := 0; i < la; i++ {
			if a[i] != b[i] {
				diff++
				if diff > 1 {
					return false
				}
			}
		}
		return diff == 1
	}
	// Lengths differ by exactly 1: check b is a with one extra character.
	i, j := 0, 0
	edited := false
	for i < la && j < lb {
		if a[i] == b[j] {
			i++
			j++
			continue
		}
		if edited {
			return false
		}
		edited = true
		j++ // skip the extra character in the longer string
	}
	return true
}

// conditionalInnerRanges returns, for each conditional block, the inner content
// keyed by the opener token's start offset. Nested conditionals are included.
func conditionalInnerRanges(input string, tokens []token) map[int]string {
	result := make(map[int]string)
	var stack []int // indices into tokens of open conditional openers
	for i := range tokens {
		tk := tokens[i]
		if tk.name != "conditional" {
			continue
		}
		if !tk.closing {
			stack = append(stack, i)
			continue
		}
		// Closing conditional — pair with the nearest unclosed opener.
		if len(stack) == 0 {
			continue
		}
		openIdx := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		innerStart := tokens[openIdx].end
		innerEnd := tk.start
		if innerEnd > innerStart {
			result[tokens[openIdx].start] = input[innerStart:innerEnd]
		} else {
			result[tokens[openIdx].start] = ""
		}
	}
	return result
}

// namedBlockSpans returns the inner-content byte ranges [openerEnd, closerStart)
// of every block with the given name, pairing openers with closers by depth
// over the token stream. Used to place a token relative to a block, e.g. a
// [reload] token sitting inside another [reload].
// (Distinct from blockInnerSpans in split_else.go, which scans raw text for any
// block rather than the token stream for one name.)
func namedBlockSpans(tokens []token, name string) [][2]int {
	var spans [][2]int
	var stack []int
	for i := range tokens {
		if tokens[i].name != name {
			continue
		}
		if !tokens[i].closing {
			stack = append(stack, i)
			continue
		}
		if len(stack) == 0 {
			continue
		}
		openIdx := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		spans = append(spans, [2]int{tokens[openIdx].end, tokens[i].start})
	}
	return spans
}

// countTopLevelElse counts [else] dividers in content that are not nested
// inside a block shortcode, mirroring SplitElse's skip logic.
func countTopLevelElse(content string) int { return countTopLevelElseM(nil, content) }

func countTopLevelElseM(m *renderMeter, content string) int {
	spans := blockInnerSpansM(m, content)
	count := 0
	if m.Err() != nil {
		return 0
	}
	for i := 0; i < len(content); {
		if i&0x3ff == 0 && !m.alive() {
			return count
		}
		if content[i] == '[' && strings.HasPrefix(content[i:], elseTag) && !insideSortedSpans(i, spans) {
			count++
			i += len(elseTag)
			continue
		}
		i++
	}
	return count
}

// forEachConditionalQuery visits the mrql sources a condition set runs, in
// the order evaluateConditionSet runs them: the base condition, then the
// numbered ones until the first number with no source of any kind.
func forEachConditionalQuery(attrs map[string]string, visit func(attr, suffix string)) {
	for i := 1; ; i++ {
		suffix := ""
		if i >= 2 {
			suffix = strconv.Itoa(i)
			if !hasConditionSource(attrs, suffix) {
				return
			}
		}
		if attrs["mrql"+suffix] != "" {
			visit("mrql"+suffix, suffix)
		}
	}
}

// lintStrayCloseTags reports closing tags the runtime leaves on the page as
// literal text when their body renders. [else] and [elseif] are dividers with no closing tag, so a
// written [/else] is never consumed. [header] and [footer] are real pairs, but
// only the first complete top-level pair inside an [mrql] block is read
// (SlotTagSpans), so any other [/header] or [/footer] is literal too.
func lintStrayCloseTags(w *schemaWork, lm *renderMeter, input string, tokens []token, tabOpeners [][2]int, add func(start, end int, severity, msg string)) {
	consumed := map[int]bool{}
	for _, span := range namedBlockSpans(tokens, "mrql") {
		// SlotTagSpans copies and re-parses the body, once per nested [mrql].
		if !w.charge(1 + (span[1]-span[0])/8) {
			return
		}
		for _, s := range slotTagSpansM(lm, "mrql", input[span[0]:span[1]]) {
			consumed[span[0]+s[0]] = true
		}
	}
	for _, name := range []string{"else", "elseif", mrqlHeaderTag, mrqlFooterTag} {
		closer := "[/" + name + "]"
		for from := 0; ; {
			i := strings.Index(input[from:], closer)
			if i < 0 {
				break
			}
			i += from
			from = i + len(closer)
			if insideSortedSpans(i, tabOpeners) {
				continue
			}
			switch name {
			case "else", "elseif":
				add(i, from, SeverityError,
					"["+name+"] has no closing tag; remove "+closer+", it may be ignored or left as literal text")
			default:
				if !consumed[i] {
					add(i, from, SeverityError,
						closer+" closes no slot; ["+name+"]…"+closer+" is read once, as the first top-level pair directly inside an [mrql] block, and anything else may be ignored or left as literal text")
				}
			}
		}
	}
}

// lintCalc checks a [calc] opener with the parser the renderer uses: every
// error here is one RenderCalcShortcode renders as its error marker, and every
// warning a reference that has no value.
func lintCalc(tk token, opts LintOptions, otherContext [][2]int, itemBound bool, add func(start, end int, severity, msg string)) {
	if _, format, err := calcOptions(tk.attrs); err != nil {
		add(tk.start, tk.end, SeverityError, "[calc] "+err.Error())
	} else if raw, set := tk.attrs["decimals"]; set && !calcOwnFormat(format) {
		if len(raw) > maxAttrBytes {
			add(tk.start, tk.end, SeverityWarning, fmt.Sprintf(`[calc] decimals= is longer than %d bytes, so it is ignored`, maxAttrBytes))
		} else if _, ok := calcDecimals(raw); !ok {
			add(tk.start, tk.end, SeverityWarning, fmt.Sprintf(`[calc] decimals must be a whole number from 0 to %d, not %q, so it is ignored`, calcMaxDecimals, raw))
		}
	}
	expr := tk.attrs["expr"]
	if strings.TrimSpace(expr) == "" {
		return // the missing required attribute is already reported
	}
	prog, err := parseCalcExpr(expr)
	if err != nil {
		add(tk.start, tk.end, SeverityError, "[calc] expr: "+err.Error())
		return
	}
	usesItem := false
	seen := map[string]bool{}
	for _, ref := range prog.refs {
		switch ref.root {
		case "item":
			usesItem = true
		case "meta":
			if seen[ref.path] || withinSpans(tk.start, otherContext) {
				continue
			}
			seen[ref.path] = true
			if msg := metaPathIssueFor("[calc]", "it has no value, so the expression falls back to coalesce or the default attribute", ref.path, opts.metaProps); msg != "" {
				add(tk.start, tk.end, SeverityWarning, msg)
			}
		}
	}
	if usesItem && !itemBound {
		add(tk.start, tk.end, SeverityWarning,
			"[calc] item operands have no value here: item is only bound at "+elementBindingPlacement)
	}
}

const elementBindingPlacement = "the top level of the item branch of [each] or [relations], before [else], and directly in a [conditional] there"

// lintElementBindings returns the start offsets of the tokens that have a loop
// element: it uses the same branch split and top-level parser as markItems, and
// a bound [conditional] passes its element on to its branches. An unrelated
// nested block has no binding of its own, but it can contain another loop that
// binds its own item.
func lintElementBindings(w *schemaWork, lm *renderMeter, input string, tokens []token) map[int]bool {
	hasLoop, hasItem := false, false
	for _, tk := range tokens {
		if !tk.closing {
			hasLoop = hasLoop || tk.matched && (tk.name == "each" || tk.name == "relations")
			hasItem = hasItem || tk.name == "item" || tk.name == "calc" || tk.name == "conditional" || tk.name == "using" && strings.TrimSpace(tk.attrs["id-item"]) != ""
		}
	}
	if !hasLoop || !hasItem {
		return nil
	}

	bound := map[int]bool{}
	var walk func(body string, offset int, itemBranch bool)
	walk = func(body string, offset int, itemBranch bool) {
		if !w.charge(1 + len(body)/8) {
			return
		}
		blocks := parseWithBlocksM(lm, body)
		if lm.Err() != nil {
			w.fail()
			return
		}
		for _, sc := range blocks {
			if !w.step() {
				return
			}
			if itemBranch {
				switch sc.Name {
				case "item", "calc", "conditional":
					bound[offset+sc.Start] = true
				case "using":
					// A [using id-item] block is bound itself, while its body
					// is a nested block with no element of its own.
					bound[offset+sc.Start] = strings.TrimSpace(sc.Attrs["id-item"]) != ""
				}
			}
			if !sc.IsBlock {
				continue
			}
			inner := sc.InnerContent
			start := offset + sc.End - len("[/"+sc.Name+"]") - len(inner)
			if sc.Name != "each" && sc.Name != "relations" {
				walk(inner, start, itemBranch && sc.Name == "conditional")
				continue
			}
			if !w.charge(1 + len(inner)/8) {
				return
			}
			items, empty := splitElseM(lm, inner)
			if lm.Err() != nil {
				w.fail()
				return
			}
			walk(items, start, true)
			if empty != "" {
				walk(empty, start+len(items)+len(elseTag), false)
			}
		}
	}
	walk(input, 0, false)
	return bound
}

// lintRelations checks a [relations] opener against what
// RenderRelationsShortcode does with it: a direction or kind it refuses, a
// type it cannot apply, a limit it silently replaces, and the button face it
// will not render in. Lint does not know the carrier's type, so a kind the
// carrier lacks is left to the renderer's comment.
func lintRelations(tk token, reloadSpans [][2]int, add func(start, end int, severity, msg string)) {
	kind, problem := relationsKindAttr(tk.attrs)
	if problem != "" {
		add(tk.start, tk.end, SeverityError, "[relations] "+problem)
	}
	if kind != "" && kind != RelationsKindTyped && strings.TrimSpace(tk.attrs["type"]) != "" {
		add(tk.start, tk.end, SeverityError, `[relations] type applies only to kind="typed"`)
	}
	if v, set := tk.attrs["direction"]; set {
		if d := strings.TrimSpace(v); d != RelationsDirectionOut && d != RelationsDirectionIn {
			add(tk.start, tk.end, SeverityError, `[relations] direction must be "out" or "in"`)
		}
	}
	if v, set := tk.attrs["limit"]; set {
		if n, err := strconv.Atoi(v); err != nil || n <= 0 {
			add(tk.start, tk.end, SeverityWarning,
				"[relations] limit must be a whole number from 1 to "+strconv.Itoa(MaxRelationsLimit)+"; it falls back to "+strconv.Itoa(defaultRelationsLimit))
		} else if n > MaxRelationsLimit {
			add(tk.start, tk.end, SeverityWarning, "[relations] limit is capped at "+strconv.Itoa(MaxRelationsLimit))
		}
	}
	if insideSpans(tk.start, reloadSpans) {
		add(tk.start, tk.end, SeverityError, "[relations] cannot be used inside a [reload] button face")
	}
}
