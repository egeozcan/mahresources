package noteapplint

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Severity is how a finding is treated by the save.
type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Finding is one lint result. Line and Column are 1-based; Line 0 means the
// position is unknown.
type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Message  string   `json:"message"`
}

func (f Finding) String() string {
	if f.Line > 0 {
		return fmt.Sprintf("line %d: %s", f.Line, f.Message)
	}
	return f.Message
}

// Result splits the findings by severity, each ordered by line.
type Result struct {
	Errors   []Finding `json:"errors"`
	Warnings []Finding `json:"warnings"`
}

// HasErrors reports whether the save must be refused.
func (r Result) HasErrors() bool { return len(r.Errors) > 0 }

// Options carries what the lint needs to know about the block around the HTML.
type Options struct {
	// GrantNames are the block's grant names. nil means unknown, which skips
	// the unknown-grant warning; an empty non-nil slice means no grants.
	GrantNames []string
	// HasWriteGrant is true when the block has a grant that can create or
	// update entries.
	HasWriteGrant bool
}

// MaxScriptErrors caps the syntax errors reported per script.
const MaxScriptErrors = 5

type startTag struct{ line, col int }

type scriptInfo struct {
	text      string
	line      int // line of the first character of text
	module    bool
	jsChecked bool // type is empty, text/javascript or module
}

type scan struct {
	tags    map[string][]startTag
	scripts []scriptInfo
	fatal   []Finding // structural errors found while tokenizing
}

// Lint checks a fragment.
func Lint(fragment string, opts Options) Result {
	var res Result
	add := func(f Finding) {
		if f.Severity == Error {
			res.Errors = append(res.Errors, f)
		} else {
			res.Warnings = append(res.Warnings, f)
		}
	}

	sc := tokenize(fragment)
	for _, f := range sc.fatal {
		add(f)
	}

	nodes, err := html.ParseFragment(strings.NewReader(fragment), &html.Node{Type: html.ElementNode, DataAtom: atom.Body, Data: "body"})
	if err == nil {
		l := &linter{sc: sc, opts: opts, add: add, counters: map[string]int{}, ids: map[string]bool{}, labelFor: map[string]bool{}}
		root := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
		for _, n := range nodes {
			root.AppendChild(n)
		}
		l.prescan(root)
		l.walk(root, false)
		l.finish()
	}

	lintScripts(sc, opts, add)
	checkLiveRegion(fragment, sc, opts, add, err == nil)

	sortFindings(res.Errors)
	sortFindings(res.Warnings)
	return res
}

func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Line != fs[j].Line {
			return fs[i].Line < fs[j].Line
		}
		return fs[i].Column < fs[j].Column
	})
}

// tokenize walks the raw tokens to record each start tag's position, the
// scripts' text, and structure the fragment parser would silently drop.
func tokenize(src string) *scan {
	sc := &scan{tags: map[string][]startTag{}}
	z := html.NewTokenizer(strings.NewReader(src))
	line, col := 1, 1
	advance := func(raw []byte) {
		for _, b := range raw {
			if b == '\n' {
				line++
				col = 1
			} else {
				col++
			}
		}
	}
	var pending *scriptInfo
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		raw := z.Raw()
		startLine, startCol := line, col
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			name := tok.Data
			sc.tags[name] = append(sc.tags[name], startTag{startLine, startCol})
			switch name {
			case "html", "head", "body":
				sc.fatal = append(sc.fatal, Finding{Rule: "fragment-structure", Severity: Error, Line: startLine, Column: startCol,
					Message: fmt.Sprintf("the app is a body fragment: remove <%s>; the wrapper provides the document", name)})
			case "main":
				sc.fatal = append(sc.fatal, Finding{Rule: "no-main", Severity: Error, Line: startLine, Column: startCol,
					Message: "the wrapper already provides <main>; remove it from the fragment"})
			case "script":
				typ := strings.ToLower(strings.TrimSpace(attr(tok, "type")))
				si := scriptInfo{module: typ == "module", jsChecked: typ == "" || typ == "text/javascript" || typ == "module"}
				if tt == html.StartTagToken {
					pending = &si
				}
			}
		case html.DoctypeToken:
			sc.fatal = append(sc.fatal, Finding{Rule: "fragment-structure", Severity: Error, Line: startLine, Column: startCol,
				Message: "the app is a body fragment: remove the doctype; the wrapper provides the document"})
		case html.TextToken:
			if pending != nil {
				pending.text = string(z.Text())
				pending.line = startLine
				sc.scripts = append(sc.scripts, *pending)
				pending = nil
			}
		case html.EndTagToken:
			if pending != nil { // an empty <script></script>
				pending = nil
			}
		}
		advance(raw)
	}
	return sc
}

func attr(t html.Token, key string) string {
	for _, a := range t.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

type linter struct {
	sc       *scan
	opts     Options
	add      func(Finding)
	counters map[string]int
	ids      map[string]bool
	labelFor map[string]bool
	lastHead int
	seenID   map[string]bool
	hasLive  bool
	refs     []idRef
}

type idRef struct {
	attr, id string
	line     int
	col      int
}

func (l *linter) pos(n *html.Node) (int, int) {
	i := l.counters[n.Data] - 1
	tags := l.sc.tags[n.Data]
	if i >= 0 && i < len(tags) {
		return tags[i].line, tags[i].col
	}
	return 0, 0
}

func getAttr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// prescan collects every id and every label-for target, since a label may
// follow its control.
func (l *linter) prescan(n *html.Node) {
	if n.Type == html.ElementNode {
		if id, ok := getAttr(n, "id"); ok && id != "" {
			l.ids[id] = true
		}
		if n.Data == "label" {
			if f, ok := getAttr(n, "for"); ok && f != "" {
				l.labelFor[f] = true
			}
		}
		if live, ok := getAttr(n, "aria-live"); ok && live != "" && live != "off" {
			l.hasLive = true
		}
		if r, _ := getAttr(n, "role"); r == "alert" || r == "status" {
			l.hasLive = true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		l.prescan(c)
	}
}

func (l *linter) report(sev Severity, rule string, n *html.Node, format string, args ...any) {
	line, col := l.pos(n)
	l.add(Finding{Rule: rule, Severity: sev, Line: line, Column: col, Message: fmt.Sprintf(format, args...)})
}

// decide returns Error when the static HTML makes the problem certain and
// Warning when it may be fixed at run time (inside a template).
func decide(inTemplate bool) Severity {
	if inTemplate {
		return Warning
	}
	return Error
}

func (l *linter) walk(n *html.Node, inTemplate bool) {
	if n.Type == html.ElementNode {
		l.counters[n.Data]++
		if n.Data != "body" || n.Parent != nil {
			l.element(n, inTemplate)
		}
		if n.Data == "template" {
			inTemplate = true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		l.walk(c, inTemplate)
	}
}

func hasAttr(n *html.Node, key string) bool { _, ok := getAttr(n, key); return ok }

func nonEmptyAttr(n *html.Node, key string) bool {
	v, ok := getAttr(n, key)
	return ok && strings.TrimSpace(v) != ""
}

// accessibleText reports whether the element has text, an aria-label, or an
// image with alt text among its descendants.
func accessibleText(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			if strings.TrimSpace(c.Data) != "" {
				return true
			}
		case html.ElementNode:
			if nonEmptyAttr(c, "aria-label") || nonEmptyAttr(c, "aria-labelledby") {
				return true
			}
			if c.Data == "img" && nonEmptyAttr(c, "alt") {
				return true
			}
			if accessibleText(c) {
				return true
			}
		}
	}
	return false
}

func hasAncestor(n *html.Node, name string) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == name {
			return true
		}
	}
	return false
}

func (l *linter) element(n *html.Node, inTemplate bool) {
	if id, ok := getAttr(n, "id"); ok && id != "" {
		if l.seenID == nil {
			l.seenID = map[string]bool{}
		}
		if l.seenID[id] {
			l.report(Warning, "duplicate-id", n, "duplicate id %q; ids must be unique", id)
		}
		l.seenID[id] = true
	}
	for _, k := range []string{"aria-labelledby", "aria-describedby"} {
		if v, ok := getAttr(n, k); ok {
			for _, id := range strings.Fields(v) {
				line, col := l.pos(n)
				l.refs = append(l.refs, idRef{k, id, line, col})
			}
		}
	}
	if v, ok := getAttr(n, "tabindex"); ok {
		var t int
		if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &t); err == nil && t > 0 {
			l.report(Warning, "tabindex-positive", n, "tabindex=%d breaks the natural focus order; use 0 or -1", t)
		}
	}
	for _, a := range n.Attr {
		if strings.HasPrefix(a.Key, "on") && len(a.Key) > 2 {
			l.report(Warning, "inline-handler", n, "inline %s= handler works, but addEventListener is preferred", a.Key)
		}
	}
	for _, k := range []string{"src", "href"} {
		if v, ok := getAttr(n, k); ok && isExternalURL(v) {
			l.report(Warning, "external-url", n, "external %s %q will be blocked: the app frame has no network access", k, v)
		}
	}
	if t, _ := getAttr(n, "target"); strings.EqualFold(t, "_blank") {
		l.report(Warning, "target-blank", n, "target=\"_blank\" does nothing: the sandbox does not allow popups")
	}
	if style, ok := getAttr(n, "style"); ok {
		if ratio, bad := lowContrast(style); bad {
			l.report(Warning, "contrast", n, "inline color and background have a contrast ratio of %.1f:1, below 4.5:1", ratio)
		}
	}

	switch n.Data {
	case "input", "select", "textarea":
		l.control(n, inTemplate)
	case "img":
		if !hasAttr(n, "alt") {
			l.report(decide(inTemplate), "img-alt", n, "<img> needs an alt attribute (alt=\"\" for a decorative image)")
		}
	case "button":
		if !accessibleText(n) && !nonEmptyAttr(n, "aria-label") && !nonEmptyAttr(n, "aria-labelledby") {
			l.report(decide(inTemplate), "button-name", n, "<button> has no text, aria-label or aria-labelledby")
		}
	case "a":
		if !hasAttr(n, "href") {
			l.report(Warning, "anchor-href", n, "<a> without href is not focusable or a link; use a <button>")
		}
		if !accessibleText(n) && !nonEmptyAttr(n, "aria-label") && !nonEmptyAttr(n, "aria-labelledby") {
			l.report(Warning, "anchor-name", n, "<a> has no text or aria-label")
		}
	case "table":
		if !hasDescendant(n, "th") {
			l.report(Warning, "table-header", n, "<table> has no <th> header cells")
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(n.Data[1] - '0')
		if l.lastHead != 0 && level > l.lastHead+1 {
			l.report(Warning, "heading-skip", n, "heading level jumps from h%d to h%d", l.lastHead, level)
		}
		l.lastHead = level
	}
}

func hasDescendant(n *html.Node, name string) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == name || hasDescendant(c, name)) {
			return true
		}
	}
	return false
}

func (l *linter) control(n *html.Node, inTemplate bool) {
	if n.Data == "input" {
		switch strings.ToLower(strings.TrimSpace(attrOf(n, "type"))) {
		case "hidden", "submit", "button", "reset", "image":
			return
		}
	}
	if nonEmptyAttr(n, "aria-label") || nonEmptyAttr(n, "aria-labelledby") {
		return
	}
	if id, _ := getAttr(n, "id"); id != "" && l.labelFor[id] {
		return
	}
	if hasAncestor(n, "label") {
		return
	}
	l.report(decide(inTemplate), "control-label", n,
		"<%s> has no label: add <label for>, wrap it in a <label>, or set aria-label or aria-labelledby", n.Data)
}

func attrOf(n *html.Node, k string) string { v, _ := getAttr(n, k); return v }

func (l *linter) finish() {
	for _, r := range l.refs {
		if !l.ids[r.id] {
			l.add(Finding{Rule: "aria-ref", Severity: Warning, Line: r.line, Column: r.col,
				Message: fmt.Sprintf("%s points to id %q, which does not exist", r.attr, r.id)})
		}
	}
}

func isExternalURL(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "//")
}

var (
	mahCallRe   = regexp.MustCompile("\\bmah\\.\\w+\\(\\s*['\"`]([^'\"`]+)['\"`]")
	mahWriteRe  = regexp.MustCompile(`\bmah\.(create|update)\s*\(`)
	quietRe     = regexp.MustCompile(`\bquiet\s*:\s*true\b`)
	storageRe   = regexp.MustCompile(`\b(localStorage|sessionStorage)\b`)
	popupRe     = regexp.MustCompile(`\bwindow\.open\s*\(`)
	modalRe     = regexp.MustCompile(`(?:^|[^.\w])(alert|confirm|prompt)\s*\(`)
	innerHTMLRe = regexp.MustCompile(`\.(innerHTML|outerHTML|insertAdjacentHTML)\b`)
)

func lineAt(text string, off int) int { return strings.Count(text[:off], "\n") }

func lintScripts(sc *scan, opts Options, add func(Finding)) {
	grants := map[string]bool{}
	for _, g := range opts.GrantNames {
		grants[g] = true
	}
	for _, s := range sc.scripts {
		if !s.jsChecked {
			continue
		}
		for _, f := range syntaxErrors(s.text, s.module, s.line) {
			add(f)
		}
		emit := func(re *regexp.Regexp, rule, msg string) {
			for _, m := range re.FindAllStringIndex(s.text, -1) {
				add(Finding{Rule: rule, Severity: Warning, Line: s.line + lineAt(s.text, m[0]), Message: msg})
			}
		}
		if opts.GrantNames != nil {
			for _, m := range mahCallRe.FindAllStringSubmatchIndex(s.text, -1) {
				name := s.text[m[2]:m[3]]
				if !grants[name] {
					add(Finding{Rule: "unknown-grant", Severity: Warning, Line: s.line + lineAt(s.text, m[0]),
						Message: fmt.Sprintf("mah call names grant %q, which this app does not have", name)})
				}
			}
		}
		emit(storageRe, "storage", "localStorage and sessionStorage throw in the app frame (opaque origin); keep state in memory or in a grant")
		emit(popupRe, "popup", "window.open does nothing: the sandbox does not allow popups")
		emit(modalRe, "modal", "alert, confirm and prompt silently do nothing: the sandbox does not allow modals; use an in-page dialog")
		emit(innerHTMLRe, "inner-html", "innerHTML, outerHTML and insertAdjacentHTML render entry values from other visitors as HTML (stored XSS); use textContent")
	}
}

// checkLiveRegion implements the live-region rule: a form that writes entries
// needs a status region, or visitors never hear success or field errors.
func checkLiveRegion(fragment string, sc *scan, opts Options, add func(Finding), parsed bool) {
	if !parsed {
		return
	}
	var all strings.Builder
	for _, s := range sc.scripts {
		if s.jsChecked {
			all.WriteString(s.text)
			all.WriteByte('\n')
		}
	}
	scripts := all.String()
	writes := mahWriteRe.MatchString(scripts)
	nodes, _ := html.ParseFragment(strings.NewReader(fragment), &html.Node{Type: html.ElementNode, DataAtom: atom.Body, Data: "body"})
	hasLive, hasForm := false, false
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "form" {
				hasForm = true
			}
			if v, ok := getAttr(n, "aria-live"); ok && v != "" && v != "off" {
				hasLive = true
			}
			if r, _ := getAttr(n, "role"); r == "alert" || r == "status" {
				hasLive = true
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	for _, n := range nodes {
		visit(n)
	}
	line := 0
	if f := sc.tags["form"]; len(f) > 0 {
		line = f[0].line
	}
	switch {
	case writes && hasForm && !hasLive:
		add(Finding{Rule: "live-region", Severity: Error, Line: line,
			Message: "add a status region (aria-live or role=\"status\"/\"alert\") so visitors hear success and field errors"})
	case !hasLive && quietRe.MatchString(scripts):
		add(Finding{Rule: "quiet-no-live-region", Severity: Warning,
			Message: "quiet: true turns off the automatic error toast, but the app has no aria-live or role=\"alert\"/\"status\" region to report errors itself"})
	case !hasLive && opts.HasWriteGrant:
		add(Finding{Rule: "no-live-region", Severity: Warning,
			Message: "the app can create or update entries but has no aria-live or role=\"alert\"/\"status\" region for results"})
	}
}
