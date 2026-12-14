package noteapplint

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// RenderGrant is a grant as Describe needs it: its name, its kind and the
// operations it permits (list, create, update, delete for a collection; query
// for a query grant).
type RenderGrant struct {
	Name string
	Kind string
	Ops  []string
}

// Report is a static description of a fragment: what an agent cannot see because
// it cannot open the frame. It is built from the parsed fragment and the scripts'
// text, never by running anything, so a call assembled at run time
// (mah['cr'+'eate']) is not in it. Lint is the gate; this is the readable view.
type Report struct {
	Controls    []ReportControl `json:"controls"`
	Buttons     []ReportButton  `json:"buttons"`
	Headings    []ReportHeading `json:"headings"`
	Calls       []ReportCall    `json:"calls"`
	Forms       int             `json:"forms"`
	LiveRegions int             `json:"liveRegions"`
	// Problems are calls that cannot work: a grant that does not exist, or an
	// operation the grant does not permit.
	Problems []string `json:"problems"`
}

// ReportControl is a form control with its computed accessible name ("" when it
// has none).
type ReportControl struct {
	Tag  string `json:"tag"`
	Type string `json:"type,omitempty"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Line int    `json:"line,omitempty"`
}

// ReportButton is a button with its accessible name.
type ReportButton struct {
	Name string `json:"name"`
	Line int    `json:"line,omitempty"`
}

// ReportHeading is one entry of the heading outline.
type ReportHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line,omitempty"`
}

// ReportCall is one mah call found in a script. Method is the bridge method
// (list, create, update, remove, query); Grant is the literal first argument.
// Dynamic is true when the grant name is not a string literal.
type ReportCall struct {
	Method  string `json:"method"`
	Grant   string `json:"grant,omitempty"`
	Dynamic bool   `json:"dynamic,omitempty"`
	Line    int    `json:"line,omitempty"`
}

var (
	reportCallRe    = regexp.MustCompile(`\bmah\.(list|create|update|remove|query)\s*\(`)
	reportLiteralRe = regexp.MustCompile("^\\s*(?:'([^'\\n]*)'|\"([^\"\\n]*)\"|`([^`\\n]*)`)")
)

// opOf maps a bridge method to the operation a grant permits for it.
func opOf(method string) string {
	if method == "remove" {
		return "delete"
	}
	return method
}

// Describe builds the report. grants nil means the block's grants are unknown
// and no problem is raised for them; an empty slice means it has none.
func Describe(fragment string, grants []RenderGrant) Report {
	r := Report{
		Controls: []ReportControl{}, Buttons: []ReportButton{}, Headings: []ReportHeading{},
		Calls: []ReportCall{}, Problems: []string{},
	}
	sc := tokenize(fragment)
	nodes, err := html.ParseFragment(strings.NewReader(fragment), &html.Node{Type: html.ElementNode, DataAtom: atom.Body, Data: "body"})
	if err == nil {
		root := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
		for _, n := range nodes {
			root.AppendChild(n)
		}
		d := &describer{rep: &r, sc: sc, counters: map[string]int{}, labelFor: map[string][]*html.Node{}, byID: map[string]*html.Node{}}
		d.index(root)
		d.walk(root)
	}
	for _, s := range sc.scripts {
		if !s.jsChecked {
			continue
		}
		for _, m := range reportCallRe.FindAllStringSubmatchIndex(s.text, -1) {
			c := ReportCall{Method: s.text[m[2]:m[3]], Line: s.line + lineAt(s.text, m[0])}
			if lit := reportLiteralRe.FindStringSubmatch(s.text[m[1]:]); lit != nil {
				c.Grant = lit[1] + lit[2] + lit[3]
			} else {
				c.Dynamic = true
			}
			r.Calls = append(r.Calls, c)
		}
	}
	if grants != nil {
		byName := map[string]RenderGrant{}
		for _, g := range grants {
			byName[g.Name] = g
		}
		for _, c := range r.Calls {
			if c.Dynamic {
				continue
			}
			g, ok := byName[c.Grant]
			op := opOf(c.Method)
			switch {
			case !ok:
				r.Problems = append(r.Problems, fmt.Sprintf("line %d: mah.%s(%q) names a grant this app does not have", c.Line, c.Method, c.Grant))
			case !contains(g.Ops, op):
				r.Problems = append(r.Problems, fmt.Sprintf("line %d: mah.%s(%q) needs the %s permission, which the grant does not have (it has: %s)",
					c.Line, c.Method, c.Grant, op, strings.Join(g.Ops, ", ")))
			}
		}
	}
	return r
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

type describer struct {
	rep      *Report
	sc       *scan
	counters map[string]int
	labelFor map[string][]*html.Node
	byID     map[string]*html.Node
}

func (d *describer) index(n *html.Node) {
	if n.Type == html.ElementNode {
		if id, ok := getAttr(n, "id"); ok && id != "" {
			if _, dup := d.byID[id]; !dup {
				d.byID[id] = n
			}
		}
		if n.Data == "label" {
			if f, ok := getAttr(n, "for"); ok && f != "" {
				d.labelFor[f] = append(d.labelFor[f], n)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		d.index(c)
	}
}

func (d *describer) line(n *html.Node) int {
	i := d.counters[n.Data] - 1
	tags := d.sc.tags[n.Data]
	if i >= 0 && i < len(tags) {
		return tags[i].line
	}
	return 0
}

// text is the visible text under n, whitespace collapsed. Scripts and styles
// have none, and a control inside n is represented by its value or selected text.
func text(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(x *html.Node) {
		switch x.Type {
		case html.TextNode:
			b.WriteString(x.Data)
			b.WriteByte(' ')
		case html.ElementNode:
			if x.Data == "script" || x.Data == "style" {
				return
			}
			if x.Data == "img" {
				if alt, ok := getAttr(x, "alt"); ok {
					b.WriteString(alt)
					b.WriteByte(' ')
				}
			}
			if x.Data == "select" {
				// A select inside a label contributes its first option's text.
				for o := x.FirstChild; o != nil; o = o.NextSibling {
					if o.Type == html.ElementNode && o.Data == "option" {
						b.WriteString(text(o))
						b.WriteByte(' ')
						return
					}
				}
				return
			}
			for c := x.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
		}
	}
	visit(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

func (d *describer) labelledBy(n *html.Node) string {
	var parts []string
	for _, id := range strings.Fields(attrOf(n, "aria-labelledby")) {
		if t := d.byID[id]; t != nil {
			if s := text(t); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, " ")
}

func (d *describer) controlName(n *html.Node) string {
	if v := strings.TrimSpace(attrOf(n, "aria-label")); v != "" {
		return v
	}
	if v := d.labelledBy(n); v != "" {
		return v
	}
	if id, _ := getAttr(n, "id"); id != "" {
		for _, l := range d.labelFor[id] {
			if s := text(l); s != "" {
				return s
			}
		}
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "label" {
			return text(p)
		}
	}
	return ""
}

func (d *describer) buttonName(n *html.Node) string {
	if v := strings.TrimSpace(attrOf(n, "aria-label")); v != "" {
		return v
	}
	if v := d.labelledBy(n); v != "" {
		return v
	}
	return text(n)
}

func (d *describer) walk(n *html.Node) {
	if n.Type == html.ElementNode {
		d.counters[n.Data]++
		d.element(n)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		d.walk(c)
	}
}

func (d *describer) element(n *html.Node) {
	line := d.line(n)
	if live, ok := getAttr(n, "aria-live"); ok && live != "" && live != "off" {
		d.rep.LiveRegions++
	} else if role := attrOf(n, "role"); role == "alert" || role == "status" {
		d.rep.LiveRegions++
	}
	switch n.Data {
	case "form":
		d.rep.Forms++
	case "input":
		typ := strings.ToLower(strings.TrimSpace(attrOf(n, "type")))
		switch typ {
		case "hidden":
		case "submit", "button", "reset", "image":
			name := strings.TrimSpace(attrOf(n, "aria-label"))
			if name == "" {
				name = strings.TrimSpace(attrOf(n, "value"))
			}
			if name == "" && typ == "image" {
				name = strings.TrimSpace(attrOf(n, "alt"))
			}
			d.rep.Buttons = append(d.rep.Buttons, ReportButton{Name: name, Line: line})
		default:
			d.rep.Controls = append(d.rep.Controls, ReportControl{Tag: "input", Type: typ, ID: attrOf(n, "id"), Name: d.controlName(n), Line: line})
		}
	case "select", "textarea":
		d.rep.Controls = append(d.rep.Controls, ReportControl{Tag: n.Data, ID: attrOf(n, "id"), Name: d.controlName(n), Line: line})
	case "button":
		d.rep.Buttons = append(d.rep.Buttons, ReportButton{Name: d.buttonName(n), Line: line})
	case "h1", "h2", "h3", "h4", "h5", "h6":
		d.rep.Headings = append(d.rep.Headings, ReportHeading{Level: int(n.Data[1] - '0'), Text: text(n), Line: line})
	}
}
