package application_context

import (
	"fmt"
	"html"
	"html/template"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"mahresources/mrql"
)

// The plain-language summary of a grant (docs/plans/2026-12-14-note-apps.md,
// "Saved summaries"). It is rendered on the server from the stored or dry-run
// config, never guessed on the client, and it is the text a person approves in
// the UI and in the MCP elicitation. Every value that affects what visitors can
// reach appears in it, and the MRQL appears verbatim.

// AppSummaryNames resolves ids to the names shown in a summary. A missing entry
// falls back to "group 42".
type AppSummaryNames struct {
	Groups    map[uint]string
	NoteTypes map[uint]string
	Tags      map[uint]string
	// OwnReach lists, per query scope (the scope group's id, 0 for the whole
	// system), the collection grants whose visitors see only their own entries
	// but whose group the query reaches, so the query shows everyone's.
	OwnReach map[uint][]AppOwnReach
}

// AppOwnReach is one own-scoped collection grant a query reaches: the group
// holding its entries and the grant's label.
type AppOwnReach struct {
	GroupID uint
	Grant   string
}

// ownReachKey is the OwnReach key of a query's scope.
func ownReachKey(q *AppQueryConfig) uint {
	if q.Scope == AppScopeEverything {
		return 0
	}
	return q.ScopeGroupID
}

// appOwnReachMarker is the short form of the warning, in the headline and the
// brief, where the full line does not fit.
const appOwnReachMarker = "shows every visitor's entries"

// maxOwnReachLines bounds the warning lines of one query grant.
const maxOwnReachLines = 5

// AppSummaryLine is one line of a summary. Strong lines are the ones that widen
// exposure beyond a visitor's own data; they render in bold.
type AppSummaryLine struct {
	Text   string
	Strong bool
}

// AppGrantSummary is a rendered summary. Lines never contain a newline, so a
// value cannot start a new line. MRQL is the grant's query text, verbatim, shown
// after the lines.
type AppGrantSummary struct {
	Lines []AppSummaryLine
	MRQL  string
	// Brief is the one line a confirmation shows for the grant: what visitors
	// can do, the target group, the fields, and the agent label last. It is at
	// most AppSummaryBriefMax characters, and only the label is ever cut.
	Brief string
}

// AppSummaryBriefMax is the cap on a summary's Brief, in characters.
const AppSummaryBriefMax = 200

// composeBrief is lead + sep + the names that fit + ": " + the label. The lead
// is the system's wording (what visitors can do and the target), the names get
// the room the lead leaves minus a small reserve for the label, and only the
// label is cut to fit what remains, so a long label can never push the target
// or the fields out.
func composeBrief(lead, sep string, names []string, label string) string {
	const labelReserve = 24
	prefix := lead
	if len(names) > 0 {
		budget := AppSummaryBriefMax - utf8.RuneCountInString(lead) - utf8.RuneCountInString(sep) - labelReserve
		prefix += sep + briefNames(names, budget)
	}
	room := AppSummaryBriefMax - utf8.RuneCountInString(prefix) - 2
	if room < 8 {
		return appTruncateRunes(prefix, AppSummaryBriefMax)
	}
	return prefix + ": " + appTruncateRunes(oneLine(label), room)
}

// briefNames lists the names that fit in budget characters, each clipped to 24,
// then "+N more" for the rest. A name keeps its suffix (a " (private)" marker).
func briefNames(names []string, budget int) string {
	if budget < 14 {
		budget = 14
	}
	var out []string
	used := 0
	for i, n := range names {
		item := n
		if base, suffix, ok := strings.Cut(n, " (private)"); ok && suffix == "" {
			item = appTruncateRunes(oneLine(base), 24) + " (private)"
		} else {
			item = appTruncateRunes(oneLine(n), 24)
		}
		more := fmt.Sprintf("+%d more", len(names)-i)
		w := utf8.RuneCountInString(item)
		if i > 0 {
			w += 2
		}
		// Keep room for "+N more" unless this is the last name.
		reserve := 0
		if i < len(names)-1 {
			reserve = utf8.RuneCountInString(more) + 2
		}
		if used+w+reserve > budget {
			out = append(out, more)
			break
		}
		out = append(out, item)
		used += w
	}
	return strings.Join(out, ", ")
}

// FirstLineMax is the cap on a summary's first line, so 20 grants fit in a
// confirmation message and truncation by a client never hides what matters.
const AppSummaryFirstLineMax = 120

// FirstLine is the one-line headline, at most 120 characters. It leads with what
// the system says visitors can do and puts the agent-authored label last, so the
// cut can only shorten the label. The full label and every other value are on
// the later lines.
func (s AppGrantSummary) FirstLine() string {
	if len(s.Lines) == 0 {
		return ""
	}
	return appTruncateRunes(s.Lines[0].Text, AppSummaryFirstLineMax)
}

// Text is the plain-text form: the lines (with the first line in full), then
// the MRQL verbatim. Consumers that put it in HTML must escape it; HTML does.
func (s AppGrantSummary) Text() string {
	var b strings.Builder
	for i, l := range s.Lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(l.Text)
	}
	if s.MRQL != "" {
		b.WriteString("\nQuery:\n")
		b.WriteString(s.MRQL)
	}
	return b.String()
}

// HTML renders the summary with every value escaped: Strong lines in <strong>,
// the MRQL in a <pre>. It is the only place the summary becomes markup.
func (s AppGrantSummary) HTML() template.HTML {
	var b strings.Builder
	for _, l := range s.Lines {
		b.WriteString("<p>")
		if l.Strong {
			b.WriteString("<strong>")
		}
		b.WriteString(html.EscapeString(l.Text))
		if l.Strong {
			b.WriteString("</strong>")
		}
		b.WriteString("</p>")
	}
	if s.MRQL != "" {
		b.WriteString(`<pre class="note-app-mrql">`)
		b.WriteString(html.EscapeString(s.MRQL))
		b.WriteString("</pre>")
	}
	return template.HTML(b.String())
}

// SummarizeAppGrant renders the grant's summary. The first line is the headline
// (capped for display by FirstLine); the rest state each exposure.
func SummarizeAppGrant(g AppGrant, names AppSummaryNames) AppGrantSummary {
	switch {
	case g.Kind == AppKindCollection && g.Collection != nil:
		return summarizeCollection(g, names)
	case g.Kind == AppKindQuery && g.Query != nil:
		return summarizeQuery(g, names)
	}
	return AppGrantSummary{Lines: []AppSummaryLine{{Text: oneLine(g.Label) + ": no readable configuration"}}}
}

func summarizeCollection(g AppGrant, names AppSummaryNames) AppGrantSummary {
	c := g.Collection
	var lines []AppSummaryLine
	add := func(text string) { lines = append(lines, AppSummaryLine{Text: text}) }
	strong := func(text string) { lines = append(lines, AppSummaryLine{Text: text, Strong: true}) }

	// A grant that is wider than a visitor's own entries says so in the
	// headline, before the label, so a client that shows only the headline (the
	// MCP confirmation) still shows it and a long label can only lose its tail.
	var wide []string
	if c.Permits(AppPermList) && c.ListScope == AppScopeAll {
		wide = append(wide, "everyone sees every entry")
	}
	if (c.Permits(AppPermUpdate) || c.Permits(AppPermDelete)) && c.EditScope == AppScopeAll {
		wide = append(wide, "anyone can edit any entry")
	}
	headline := fmt.Sprintf("Visitors can %s entries", joinWords(c.Permissions, "and"))
	if len(wide) > 0 {
		headline += " (" + strings.Join(wide, "; ") + ")"
	}
	if len(wide) > 0 {
		strong(headline + ": " + oneLine(g.Label))
	} else {
		add(headline + ": " + oneLine(g.Label))
	}

	fieldNames := make([]string, len(c.Fields))
	for i, f := range c.Fields {
		fieldNames[i] = f.Name
		if f.Private {
			fieldNames[i] += " (private)"
		}
	}
	brief := composeBrief(fmt.Sprintf("%s in %s", headline, groupRef(names.Groups, c.GroupID, 40)),
		"; fields: ", fieldNames, g.Label)

	where := fmt.Sprintf("Entries are saved as notes in %s", groupRef(names.Groups, c.GroupID, 0))
	if c.NoteTypeID != 0 {
		where += " with " + nameOf(names.NoteTypes, c.NoteTypeID, "note type")
	}
	if len(c.Tags) > 0 {
		tags := make([]string, len(c.Tags))
		for i, id := range c.Tags {
			tags[i] = nameOf(names.Tags, id, "tag")
		}
		where += " and tagged " + strings.Join(tags, ", ")
	}
	add(where)

	add(fmt.Sprintf("The note's title comes from the %s field", oneLine(c.TitleField)))
	for _, f := range c.Fields {
		add(describeField(f))
	}

	if c.Permits(AppPermList) {
		visible := make([]string, 0, len(c.Fields))
		for _, f := range c.Fields {
			if !f.Private {
				visible = append(visible, oneLine(f.Name))
			}
		}
		if c.ListScope == AppScopeAll {
			strong(fmt.Sprintf("Everyone with the link sees every entry's %s", strings.Join(visible, ", ")))
		} else {
			add("A visitor lists only the entries made in their own browser")
		}
	} else {
		add("Visitors cannot list entries")
	}
	if c.Permits(AppPermUpdate) || c.Permits(AppPermDelete) {
		var verbs []string
		if c.Permits(AppPermUpdate) {
			verbs = append(verbs, "change")
		}
		if c.Permits(AppPermDelete) {
			verbs = append(verbs, "delete")
		}
		if c.EditScope == AppScopeAll {
			strong(fmt.Sprintf("Anyone with the link can %s any entry.", strings.Join(verbs, " or ")))
		} else {
			add(fmt.Sprintf("A visitor can %s only entries made in their own browser", strings.Join(verbs, " or ")))
		}
	} else {
		add("Entries cannot be changed or deleted by visitors")
	}
	add(fmt.Sprintf("Scopes: listScope: %s, editScope: %s", c.ListScope, c.EditScope))
	add(fmt.Sprintf("At most %s entries; each stores up to 16 KiB. New entries are refused beyond that", formatThousands(c.MaxEntries)))
	return AppGrantSummary{Lines: lines, Brief: brief}
}

func describeField(f AppField) string {
	parts := []string{f.Type}
	if f.Required {
		parts = append(parts, "required")
	}
	if f.Private {
		parts = append(parts, "private (visitors can write it but never read it)")
	}
	if f.Searchable {
		parts = append(parts, "searchable")
	}
	if f.MaxLength != nil {
		parts = append(parts, fmt.Sprintf("up to %d characters", *f.MaxLength))
	}
	if r := rangeText(f.Min, f.Max); r != "" {
		parts = append(parts, r)
	}
	if f.Integer {
		parts = append(parts, "integer")
	}
	if f.Format != "" {
		parts = append(parts, f.Format+" format")
	}
	if len(f.Options) > 0 {
		opts := make([]string, len(f.Options))
		for i, o := range f.Options {
			opts[i] = oneLine(o)
		}
		parts = append(parts, strings.Join(opts, ", "))
	}
	return fmt.Sprintf("Field %s: %s", oneLine(f.Name), strings.Join(parts, ", "))
}

func rangeText(min, max *float64) string {
	switch {
	case min != nil && max != nil:
		return formatAppNumber(*min) + " to " + formatAppNumber(*max)
	case min != nil:
		return "at least " + formatAppNumber(*min)
	case max != nil:
		return "at most " + formatAppNumber(*max)
	}
	return ""
}

func summarizeQuery(g AppGrant, names AppSummaryNames) AppGrantSummary {
	q := g.Query
	var lines []AppSummaryLine
	add := func(text string) { lines = append(lines, AppSummaryLine{Text: text}) }
	strong := func(text string) { lines = append(lines, AppSummaryLine{Text: text, Strong: true}) }

	fields := make([]string, len(q.Fields))
	for i, f := range q.Fields {
		fields[i] = oneLine(f)
	}
	reach := names.OwnReach[ownReachKey(q)]
	marker := ""
	if len(reach) > 0 {
		marker = " (" + appOwnReachMarker + ")"
	}
	switch {
	case q.Scope == AppScopeEverything:
		strong("Visitors can run a fixed query over the whole system" + marker + ": " + oneLine(g.Label))
	case len(reach) > 0:
		strong(fmt.Sprintf("Visitors can run a fixed query%s: %s", marker, oneLine(g.Label)))
	default:
		add(fmt.Sprintf("Visitors can run a fixed query: %s", oneLine(g.Label)))
	}
	add("Visitors read: " + strings.Join(fields, ", "))
	var brief string
	if q.Scope == AppScopeEverything {
		brief = composeBrief("Visitors can run a fixed query over the whole system"+marker, "; reads: ", fields, g.Label)
	} else {
		brief = composeBrief(fmt.Sprintf("Visitors can run a fixed query in %s and its subgroups%s",
			groupRef(names.Groups, q.ScopeGroupID, 40), marker), "; reads: ", fields, g.Label)
	}

	entity := "rows"
	if parsed, err := mrql.Parse(q.MRQL); err == nil {
		if et := mrql.ExtractEntityType(parsed); et != mrql.EntityUnspecified {
			entity = et.String() + "s"
		}
	}
	if q.Scope == AppScopeEverything {
		strong("Can read anything in the whole system that matches this query")
	} else {
		add(fmt.Sprintf("Reads %s inside %s and its subgroups", entity, groupRef(names.Groups, q.ScopeGroupID, 0)))
	}

	for i, r := range reach {
		if i == maxOwnReachLines {
			strong(fmt.Sprintf("and %d more own-entries grants whose entries this query also shows to every visitor", len(reach)-i))
			break
		}
		strong(fmt.Sprintf("Visitors see every visitor's entries in %s through this query, although grant “%s” shows each visitor only their own",
			groupRef(names.Groups, r.GroupID, 0), oneLine(r.Grant)))
	}

	if len(q.Params) == 0 {
		add("Visitors cannot supply any values to the query")
	} else {
		for _, p := range q.Params {
			add("Visitors can supply " + describeParam(p))
		}
	}

	add(fmt.Sprintf("Returns up to %d per page, %s in total (pages are capped at %d)",
		q.Limit, formatThousands(q.Limit*AppMaxQueryPages), AppMaxQueryPages))
	if q.Total {
		add("Also reports the total number of matches")
	}
	add("Visitors see whatever matches this query at the time they look.")
	return AppGrantSummary{Lines: lines, MRQL: EscapeDisplay(q.MRQL, true), Brief: brief}
}

func describeParam(p AppQueryParam) string {
	parts := []string{p.Type}
	if p.MaxLength != nil {
		parts = append(parts, fmt.Sprintf("up to %d characters", *p.MaxLength))
	}
	if r := rangeText(p.Min, p.Max); r != "" {
		parts = append(parts, r)
	}
	if len(p.Options) > 0 {
		opts := make([]string, len(p.Options))
		for i, o := range p.Options {
			opts[i] = oneLine(o)
		}
		parts = append(parts, strings.Join(opts, ", "))
	}
	switch d := p.Default.(type) {
	case string:
		parts = append(parts, "default “"+oneLine(d)+"”")
	case float64:
		parts = append(parts, "default "+formatAppNumber(d))
	}
	return fmt.Sprintf("%s (%s)", oneLine(p.Name), strings.Join(parts, ", "))
}

// nameOf is "note type “RSVP”" or, when the name is unknown, "note type 7".
// Groups go through groupRef, which adds the id.
func nameOf(names map[uint]string, id uint, kind string) string {
	if n, ok := names[id]; ok && n != "" {
		return kind + " “" + oneLine(n) + "”"
	}
	return fmt.Sprintf("%s %d", kind, id)
}

// groupRef names a group by name and id: "group “Inbox” (#12)". Two groups can
// share a name, so the id is what tells the approver which one is meant. A name
// longer than maxName runes (0 for no limit) is cut, never the id after it. An
// unknown name is "group 12".
func groupRef(names map[uint]string, id uint, maxName int) string {
	n, ok := names[id]
	if !ok || n == "" {
		return fmt.Sprintf("group %d", id)
	}
	n = oneLine(n)
	if maxName > 0 {
		n = appTruncateRunes(n, maxName)
	}
	return fmt.Sprintf("group “%s” (#%d)", n, id)
}

// oneLine makes a value safe to place in a single summary line: line breaks
// and tabs become spaces, and every other control or format character shows as
// ⟨U+XXXX⟩ (see EscapeDisplay).
func oneLine(s string) string { return EscapeDisplay(s, false) }

// unsafeDisplayRune reports a rune that hides or reorders text when shown to a
// person: control and Unicode format characters (bidi marks, zero-width and
// joiner characters, the byte order mark) and the line and paragraph
// separators.
func unsafeDisplayRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

// EscapeDisplay makes text safe for an approver to read: each control, format
// or separator character becomes ⟨U+XXXX⟩ so nothing is hidden or reordered.
// Line breaks and tabs become single spaces, or with keepLayout (for multi-line
// text such as an MRQL) stay as they are; a carriage return is never kept.
func EscapeDisplay(s string, keepLayout bool) string {
	clean := true
	for _, r := range s {
		if unsafeDisplayRune(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			if keepLayout {
				b.WriteRune(r)
			} else {
				b.WriteByte(' ')
			}
		case !keepLayout && (r == '\r' || r == '\v' || r == '\f'):
			b.WriteByte(' ')
		case unsafeDisplayRune(r):
			fmt.Fprintf(&b, "⟨U+%04X⟩", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func joinWords(items []string, conj string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + conj + " " + items[len(items)-1]
}

func appTruncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "…"
}

// formatThousands writes n with comma thousands separators: 2500 is "2,500".
func formatThousands(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}
