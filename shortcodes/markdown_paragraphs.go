package shortcodes

import (
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/html"
)

// Markdown puts every run of text into a <p>, shortcodes included. A browser
// ends a <p> at the first <div>, <table> or other block element inside it, so
// a shortcode that renders one inside its own element, as <mrql-pager> does,
// would be closed before its content and left empty. The same happens to a
// shortcode whose tags stand in two paragraphs with its body between them.
//
// FreeBlockShortcodes takes such shortcodes out of their paragraph.

// slotTagPattern matches the tags a block shortcode's handler reads out of its
// body (slotTags).
var slotTagPattern = regexp.MustCompile(`\[else\]|\[/?(?:` + mrqlHeaderTag + `|` + mrqlFooterTag + `)\]|\[/tab\]|` +
	tabOpenPattern.String() + `|` + elseifPattern.String())

var slotTagName = regexp.MustCompile(`[a-z]+`)

var (
	leadingBreaks  = regexp.MustCompile(`^(?:\s|<br\s*/?>)+`)
	trailingBreaks = regexp.MustCompile(`(?:\s|<br\s*/?>)+$`)
)

// markdownParagraph is one <p>…</p> of rendered Markdown.
type markdownParagraph struct {
	start, bodyStart, bodyEnd, end int
	// texts are the runs of text directly in the paragraph, not in an element
	// such as <strong>. Only there can the paragraph be split.
	texts [][2]int
	// asDiv says the paragraph can hold a block element in a place it cannot
	// be split at, so it is written as a <div>.
	asDiv bool
	// half says a tag of a pair that reaches out of the paragraph stays in it.
	// The render can drop what is on one side of that tag, and half a <div>
	// closes or opens an element around it, so the paragraph stays a <p>.
	half bool
	cuts [][2]int
}

// shortcodeNode is one shortcode of a parsed text.
type shortcodeNode struct {
	open, close token // close is the zero token for an inline shortcode
	paired      bool
	parent      int // index of the enclosing pair, -1 at the top level
	free        bool
	slots       [][2]int
}

// rendersBlock reports whether a shortcode's own output is block markup.
func rendersBlock(name string, attrs map[string]string) bool {
	switch name {
	case "mrql":
		return attrs["value"] == ""
	case "adjacent", "calendar", "chart", "details", "gallery", "inspect", "pivot", "relations", "similar", "tabs":
		return true
	}
	return false
}

// rendersUnknown reports whether only the render can tell what a shortcode's
// output is.
func rendersUnknown(name string) bool {
	return name == "partial" || strings.HasPrefix(name, "plugin:")
}

// repeatsBody reports whether a shortcode renders its body once per row, where
// a line break at the edge separates the rows.
func repeatsBody(name string) bool {
	return name == "mrql" || name == "each" || name == "relations"
}

// FreeBlockShortcodes rewrites the paragraphs of rendered Markdown (what the
// markdown2 filter writes, sanitized or not) that a browser would break open:
//
//   - A shortcode that renders block markup, one whose tags stand in different
//     paragraphs, and one that holds either, leaves its paragraph. Text before
//     and after it keeps a paragraph of its own.
//   - A paragraph with a shortcode of unknown output (a partial, a plugin's),
//     or with block markup inside an element such as <strong>, becomes a <div>.
//
// It only removes <p>, </p> and <br> tags and writes bare <p> tags and
// <div class="md-paragraph"> in their place, so the result holds no markup the input did not allow. A <p>
// with attributes is the author's own HTML and is left alone.
func FreeBlockShortcodes(markup string) string {
	if !strings.Contains(markup, "[") || !strings.Contains(markup, "<p>") {
		return markup
	}
	tokens := matchTokens(markup)
	if len(tokens) == 0 || len(tokens) > budgetedTokenCap {
		return markup // nothing to do, or too much for the render to accept
	}
	masked := []byte(markup)
	for _, tk := range tokens {
		blankTagSpan(masked, tk.start, tk.end)
	}
	source := string(masked)
	nodes := shortcodeTree(tokens, slotTagPattern.FindAllStringIndex(source, -1), source)
	for i := range nodes {
		for _, s := range nodes[i].slots {
			blankTagSpan(masked, s[0], s[1])
		}
	}
	paragraphs := markdownParagraphs(string(masked))
	if len(paragraphs) == 0 {
		return markup
	}

	// at returns the paragraph pos is in, or -1, and whether it is directly in
	// its text.
	at := func(pos int) (int, bool) {
		i := sort.Search(len(paragraphs), func(i int) bool { return paragraphs[i].bodyEnd > pos })
		if i == len(paragraphs) || pos < paragraphs[i].bodyStart {
			return -1, false
		}
		return i, insideSortedSpans(pos, paragraphs[i].texts)
	}

	// Children come after their parent, so going backwards settles them first.
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		p, _ := at(n.open.start)
		if rendersBlock(n.open.name, n.open.attrs) {
			n.free = true
		} else if p >= 0 && rendersUnknown(n.open.name) {
			paragraphs[p].asDiv = true
		}
		if n.paired {
			if q, _ := at(n.close.start); q != p {
				n.free = true
			}
			for _, s := range n.slots {
				if q, _ := at(s[0]); q != p {
					n.free = true
				}
			}
		}
		if n.free && n.parent >= 0 {
			nodes[n.parent].free = true
		}
	}

	var drop [][2]int // line breaks next to a freed tag
	breaksAfter := func(pos int) {
		if loc := leadingBreaks.FindStringIndex(markup[pos:min(len(markup), pos+256)]); loc != nil {
			drop = append(drop, [2]int{pos, pos + loc[1]})
		}
	}
	breaksBefore := func(pos int) {
		from := max(0, pos-256)
		if loc := trailingBreaks.FindStringIndex(markup[from:pos]); loc != nil {
			drop = append(drop, [2]int{from + loc[0], pos})
		}
	}
	cut := func(start, end int) {
		p, direct := at(start)
		if p < 0 {
			return
		}
		if direct {
			paragraphs[p].cuts = append(paragraphs[p].cuts, [2]int{start, end})
		} else {
			paragraphs[p].asDiv = true
		}
	}
	cutTag := func(start, end int) {
		cut(start, end)
		if p, direct := at(start); p >= 0 && !direct {
			paragraphs[p].half = true
		}
	}
	for i := range nodes {
		n := &nodes[i]
		if !n.free {
			continue
		}
		p, _ := at(n.open.start)
		// Beside a pair that only holds a block, a space can stand between words.
		block := rendersBlock(n.open.name, n.open.attrs)
		if p >= 0 && block {
			breaksBefore(n.open.start)
		}
		if !n.paired {
			if p >= 0 && block {
				breaksAfter(n.open.end)
			}
			cut(n.open.start, n.open.end)
			continue
		}
		q, _ := at(n.close.start)
		if q >= 0 && block {
			breaksAfter(n.close.end)
		}
		if p == q && p >= 0 {
			// The whole pair moves out together, its body as it is.
			if block && !repeatsBody(n.open.name) {
				breaksAfter(n.open.end)
				breaksBefore(n.close.start)
				if n.open.name == "tabs" {
					for _, s := range n.slots {
						breaksBefore(s[0])
						breaksAfter(s[1])
					}
				}
			}
			cut(n.open.start, n.close.end)
			continue
		}
		cutTag(n.open.start, n.open.end)
		for _, s := range n.slots {
			cutTag(s[0], s[1])
		}
		cutTag(n.close.start, n.close.end)
	}
	sort.Slice(drop, func(i, j int) bool { return drop[i][0] < drop[j][0] })

	var b strings.Builder
	b.Grow(len(markup))
	pos := 0
	for i := range paragraphs {
		p := &paragraphs[i]
		if p.half {
			p.asDiv = false
		}
		if len(p.cuts) == 0 && !p.asDiv {
			continue
		}
		b.WriteString(markup[pos:p.start])
		pos = p.end
		open, shut := "<p>", "</p>"
		if p.asDiv {
			open, shut = `<div class="md-paragraph">`, "</div>"
		}
		piece := func(start, end int) {
			text := markup[start:end]
			if len(p.cuts) > 0 {
				text = trailingBreaks.ReplaceAllString(leadingBreaks.ReplaceAllString(text, ""), "")
			}
			if text != "" {
				b.WriteString(open + text + shut)
			}
		}
		sort.Slice(p.cuts, func(i, j int) bool { return p.cuts[i][0] < p.cuts[j][0] })
		from := p.bodyStart
		for _, c := range p.cuts {
			if c[0] < from {
				continue // inside a pair that moved out as a whole
			}
			piece(from, c[0])
			writeWithout(&b, markup, c[0], c[1], drop)
			from = c[1]
		}
		piece(from, p.bodyEnd)
	}
	b.WriteString(markup[pos:])
	return b.String()
}

// writeWithout writes s[start:end] without the spans of drop, which are sorted
// by start.
func writeWithout(b *strings.Builder, s string, start, end int, drop [][2]int) {
	for i := sort.Search(len(drop), func(i int) bool { return drop[i][0] >= start }); i < len(drop) && drop[i][0] < end; i++ {
		if drop[i][0] > start {
			b.WriteString(s[start:drop[i][0]])
		}
		start = max(start, min(end, drop[i][1]))
	}
	b.WriteString(s[start:end])
}

// shortcodeTree nests the shortcodes of a text and gives each pair the slot
// tags directly in its body. A pair that crosses the end of the one around it
// is no pair, as when that body is rendered on its own.
func shortcodeTree(tokens []token, slots [][]int, source string) []shortcodeNode {
	var nodes []shortcodeNode
	var stack []int
	leave := func(pos int) int {
		for len(stack) > 0 && nodes[stack[len(stack)-1]].close.start <= pos {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return -1
		}
		return stack[len(stack)-1]
	}
	takeSlots := func(before int) {
		for len(slots) > 0 && slots[0][0] < before {
			start, end := slots[0][0], slots[0][1]
			slots = slots[1:]
			parent := leave(start)
			if parent < 0 {
				continue
			}
			name := slotTagName.FindString(source[start:end])
			for _, known := range slotTags[nodes[parent].open.name] {
				if name == known {
					nodes[parent].slots = append(nodes[parent].slots, [2]int{start, end})
				}
			}
		}
	}
	for _, tk := range tokens {
		if tk.closing {
			continue
		}
		takeSlots(tk.start)
		n := shortcodeNode{open: tk, parent: leave(tk.start)}
		if tk.matched {
			closer := tokens[tk.closeAt]
			if n.parent < 0 || closer.start < nodes[n.parent].close.start {
				n.close, n.paired = closer, true
			}
		}
		nodes = append(nodes, n)
		if n.paired {
			stack = append(stack, len(nodes)-1)
		}
	}
	takeSlots(len(source))
	return nodes
}

// closesParagraph are the elements whose start tag ends an open <p>.
var closesParagraph = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true, "center": true, "details": true, "dialog": true,
	"dir": true, "div": true, "dl": true, "fieldset": true, "figcaption": true, "figure": true, "footer": true, "form": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "header": true, "hgroup": true, "hr": true,
	"li": true, "listing": true, "main": true, "menu": true, "nav": true, "ol": true, "p": true, "plaintext": true, "pre": true,
	"section": true, "summary": true, "table": true, "ul": true, "xmp": true,
}

// markdownParagraphs finds every bare <p>…</p> that holds only inline markup.
// source has its shortcode and slot tags blanked, so markup inside one (a quote,
// or the paragraph break of a tag written over an empty line) does not count.
func markdownParagraphs(source string) []markdownParagraph {
	var out []markdownParagraph
	var cur *markdownParagraph
	depth, pos := 0, 0
	z := html.NewTokenizer(strings.NewReader(source))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return out
		}
		start := pos
		pos += len(z.Raw())
		switch kind {
		case html.TextToken:
			if cur != nil && depth == 0 {
				cur.texts = append(cur.texts, [2]int{start, pos})
			}
		case html.StartTagToken:
			bare := pos-start == len("<p>")
			name, _ := z.TagName()
			tag := string(name)
			switch {
			case tag == "p" && bare:
				cur, depth = &markdownParagraph{start: start, bodyStart: pos}, 0
			case closesParagraph[tag]:
				cur = nil
			case !htmlVoid[tag]:
				depth++
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch tag := string(name); {
			case tag != "p":
				depth = max(0, depth-1)
			case cur != nil:
				cur.bodyEnd, cur.end = start, pos
				out = append(out, *cur)
				cur = nil
			}
		}
	}
}
