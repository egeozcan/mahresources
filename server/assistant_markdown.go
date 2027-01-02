package server

import (
	"log"
	"net/url"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/idna"

	"mahresources/server/template_handlers/template_filters"
)

// What the assistant writes is shown as Markdown. It may have read something that steers
// it, so its text is held to more than a stored one is, with accounts or without: HTML in
// it is text, no shortcode in it runs, and nothing in it makes the browser ask another
// site for anything. A picture's address could carry out what the assistant has read.

var assistantMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(goldmarkhtml.WithHardWraps()),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawHTMLAsText{}, 100))),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(lowerHeadings{}, 100))),
)

// lowerHeadings puts the headings of a text below those of the window: its own level four
// says whose the text is (templates/partials/assistantPanel.tpl).
type lowerHeadings struct{}

func (lowerHeadings) Transform(document *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if heading, ok := node.(*ast.Heading); ok && entering {
			heading.Level = min(heading.Level+4, 6)
		}
		return ast.WalkContinue, nil
	})
}

type rawHTMLAsText struct{}

func (rawHTMLAsText) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindRawHTML, func(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			segments := node.(*ast.RawHTML).Segments
			for i := range segments.Len() {
				segment := segments.At(i)
				_, _ = w.WriteString(html.EscapeString(string(segment.Value(source))))
			}
		}
		return ast.WalkSkipChildren, nil
	})
	r.Register(ast.KindHTMLBlock, func(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			block := node.(*ast.HTMLBlock)
			_, _ = w.WriteString("<pre><code>")
			for i := range block.Lines().Len() {
				line := block.Lines().At(i)
				_, _ = w.WriteString(html.EscapeString(string(line.Value(source))))
			}
			if block.HasClosure() {
				_, _ = w.WriteString(html.EscapeString(string(block.ClosureLine.Value(source))))
			}
			_, _ = w.WriteString("</code></pre>\n")
		}
		return ast.WalkContinue, nil
	})
}

// assistantHTML renders a text of the assistant's.
func assistantHTML(markdown string) string {
	var rendered strings.Builder
	if err := assistantMarkdown.Convert([]byte(markdown), &rendered); err != nil {
		log.Printf("assistant: render: %v", err)
		return "<p>" + html.EscapeString(markdown) + "</p>"
	}
	nodes, err := html.ParseFragment(strings.NewReader(template_filters.SanitizeUserHTML(rendered.String())),
		&html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		log.Printf("assistant: render: %v", err)
		return "<p>" + html.EscapeString(markdown) + "</p>"
	}
	var out strings.Builder
	for _, node := range nodes {
		if node.DataAtom == atom.Img {
			node = assistantPictureLink(node, false)
		}
		guardAssistantLinks(node, false)
		if err := html.Render(&out, node); err != nil {
			log.Printf("assistant: render: %v", err)
		}
	}
	return out.String()
}

// guardAssistantLinks makes links of pictures, and says of each link to another site
// where it leads.
func guardAssistantLinks(node *html.Node, inLink bool) {
	if node.DataAtom == atom.A {
		inLink = true
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.DataAtom == atom.Img {
			link := assistantPictureLink(child, inLink)
			node.InsertBefore(link, child)
			node.RemoveChild(child)
			child = link
		}
		guardAssistantLinks(child, inLink)
	}
	if node.DataAtom == atom.A {
		guardAssistantLink(node)
	}
}

func assistantPictureLink(picture *html.Node, inLink bool) *html.Node {
	alt, src := "", ""
	for _, a := range picture.Attr {
		switch a.Key {
		case "alt":
			alt = a.Val
		case "src":
			src = a.Val
		}
	}
	text := &html.Node{Type: html.TextNode, Data: strings.TrimSpace("Picture: " + alt)}
	if inLink || src == "" || strings.HasPrefix(src, "data:") {
		return text
	}
	link := &html.Node{Type: html.ElementNode, Data: "a", DataAtom: atom.A, Attr: []html.Attribute{{Key: "href", Val: src}}}
	link.AppendChild(text)
	return link
}

func guardAssistantLink(link *html.Node) {
	at := -1
	for i, a := range link.Attr {
		if a.Key == "href" {
			at = i
		}
	}
	if at < 0 {
		return
	}
	href, host, ok := assistantHref(link.Attr[at].Val)
	if !ok {
		link.Attr = append(link.Attr[:at], link.Attr[at+1:]...)
		return
	}
	link.Attr[at].Val = href
	if host == "" {
		return
	}
	link.Attr = append(link.Attr, html.Attribute{Key: "target", Val: "_blank"}, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
	if saysAssistantHost(textOf(link), host) {
		return
	}
	where := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span, Attr: []html.Attribute{{Key: "class", Val: "assistant-link-host"}}}
	where.AppendChild(&html.Node{Type: html.TextNode, Data: " (" + host + ")"})
	link.AppendChild(where)
}

// saysAssistantHost reports whether the text of a link is an address on that very host. A
// text that merely has the host somewhere in it may be meant to show another one.
func saysAssistantHost(text, host string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	_, said, ok := assistantHref(text)
	return ok && said == host && strings.Contains(text, host) && !strings.ContainsFunc(text, unicode.IsSpace)
}

func textOf(node *html.Node) string {
	if node.Type == html.TextNode {
		return node.Data
	}
	var text strings.Builder
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		text.WriteString(textOf(child))
	}
	return text.String()
}

// assistantHref reads an address as a browser does, which takes \ for /, leaves out
// control characters and does not count slashes, and answers it in a form that leaves
// nothing to read otherwise. host is empty for a page of this application.
func assistantHref(raw string) (href, host string, ok bool) {
	clean := strings.Map(func(r rune) rune {
		if r <= ' ' || r == 0x7f {
			return -1
		}
		return r
	}, raw)
	head, rest := clean, ""
	if i := strings.IndexAny(clean, "?#"); i >= 0 {
		head, rest = clean[:i], clean[i:]
	}
	head = strings.ReplaceAll(head, `\`, "/")
	lower := strings.ToLower(head)
	scheme := ""
	switch {
	case strings.HasPrefix(lower, "https:"), strings.HasPrefix(lower, "//"):
		scheme = "https"
	case strings.HasPrefix(lower, "http:"):
		scheme = "http"
	case strings.HasPrefix(lower, "mailto:"):
		return clean, "", true
	}
	if scheme == "" {
		u, err := url.Parse(head + rest)
		if err != nil || clean == "" || u.Scheme != "" || u.Host != "" {
			return "", "", false
		}
		return head + rest, "", true
	}
	if i := strings.Index(head, ":"); i >= 0 && !strings.HasPrefix(head, "//") {
		head = head[i+1:]
	}
	u, err := url.Parse(scheme + "://" + strings.TrimLeft(head, "/") + rest)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", "", false
	}
	host = strings.ToLower(u.Hostname())
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		host = ascii
	}
	return u.String(), host, true
}
