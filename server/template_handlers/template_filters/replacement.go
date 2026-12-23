package template_filters

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"strings"

	"github.com/flosch/pongo2/v8"
	"golang.org/x/net/html"
	"mahresources/shortcodes"
)

// StaticReplacementContext gives titles and previews the editor's eager,
// non-refreshing expansion. Dynamic hosts cannot live inside these links.
// Only shadow the signers for this slot, retaining the shared query budget.
func StaticReplacementContext(ctx context.Context) context.Context {
	return shortcodes.WithRefreshSigner(shortcodes.WithDeferredSigner(ctx, nil), nil)
}

// ReplacementWarning is shared by the sample preview and the rendered page.
// These slots live inside an existing heading or link. Keep controls, including
// widgets that become interactive after initialization, out of that host.
func ReplacementWarning(slot, rendered string) string {
	switch slot {
	case "CustomCardTitle", "CustomDetailTitle":
		if !validReplacement(rendered, false) {
			return `The built-in title will appear. Use readable inline text without links or controls. For metadata, use [meta path="…" inline="true"].`
		}
	case "CustomCellHeader":
		if !validReplacement(rendered, false) {
			return `The column heading will read "Custom". Use readable inline text without links or controls.`
		}
	case "CustomListEmpty":
		if !showsContent(rendered) {
			return "The built-in message will appear, because this shows a reader nothing. Add text, or an image with a description."
		}
	case "CustomCardPreview", "CustomDetailPreview":
		if !validReplacement(rendered, true) {
			return "The built-in preview will appear. Use static artwork or text without links, widgets or controls."
		}
	}
	return ""
}

func validReplacementFilter(in, kind *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsValue(validReplacement(in.String(), kind.String() == "preview")), nil
}

func showsContentFilter(in, _ *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsValue(showsContent(in.String())), nil
}

// showsContent reports whether rendered markup gives a reader anything: text
// outside comments, scripts, styles and templates, or an image that describes
// itself. A slot that replaces a built-in message uses it to decide whether the
// message is still needed, so a comment or an unavailable shortcode never
// leaves the page blank.
func showsContent(markup string) bool {
	z := html.NewTokenizer(strings.NewReader(markup))
	skip, depth := "", 0
	for {
		switch typ := z.Next(); typ {
		case html.ErrorToken:
			return false
		case html.TextToken:
			if skip == "" && strings.TrimSpace(string(z.Text())) != "" {
				return true
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			switch tok.Data {
			case "script", "style", "template":
				if typ == html.StartTagToken && (skip == "" || skip == tok.Data) {
					skip = tok.Data
					depth++
				}
			case "img":
				for _, a := range tok.Attr {
					if skip == "" && a.Key == "alt" && strings.TrimSpace(a.Val) != "" {
						return true
					}
				}
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); skip != "" && string(name) == skip {
				if depth--; depth == 0 {
					skip = ""
				}
			}
		}
	}
}

var hiddenStyle = regexp.MustCompile(`(?i)(?:^|;)\s*(?:display\s*:\s*none|visibility\s*:\s*hidden)\b`)

// Check the original tokens, since an HTML parser repairs stray end tags and
// nested anchors. This is a layout contract for trusted authors, not sanitization.
func validReplacement(markup string, preview bool) bool {
	if strings.TrimSpace(markup) == "" {
		return false
	}
	z := html.NewTokenizer(strings.NewReader(markup))
	var stack []string
	hiddenAt, svgDepth := 0, 0
	content := false
	for {
		switch typ := z.Next(); typ {
		case html.ErrorToken:
			// A truncated tag leaves its unfinished bytes on the EOF token.
			return z.Err() == io.EOF && len(z.Raw()) == 0 && len(stack) == 0 && content
		case html.CommentToken:
			// The editor and read-only views omit action buttons. Reject their
			// placeholder just as we reject the button a writer would receive.
			if bytes.Equal(z.Text(), []byte(" mr:"+shortcodes.ErrActionUnavailable.Error()+" ")) {
				return false
			}
			if !bytes.HasPrefix(z.Raw(), []byte("<!--")) || !bytes.HasSuffix(z.Raw(), []byte("-->")) {
				return false
			}
		case html.TextToken:
			if hiddenAt == 0 && strings.TrimSpace(string(z.Text())) != "" {
				content = true
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if len(stack) == 0 || stack[len(stack)-1] != string(name) {
				return false
			}
			if string(name) == "svg" {
				svgDepth--
			}
			if hiddenAt == len(stack) {
				hiddenAt = 0
			}
			stack = stack[:len(stack)-1]
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			name := tok.Data
			void := false
			switch name {
			case "span", "b", "i", "em", "strong", "small", "sup", "sub", "del", "s", "u", "mark", "code", "time", "abbr", "bdi", "bdo", "q", "cite", "kbd", "samp", "var", "ins", "ruby", "rt", "rp":
			case "br", "wbr", "img":
				void = true
			case "div", "p", "figure", "figcaption", "picture", "source":
				if !preview {
					return false
				}
				void = name == "source"
			case "svg":
				void = typ == html.SelfClosingTagToken
			case "g", "defs", "path", "rect", "circle", "ellipse", "polygon", "polyline", "line", "text", "tspan", "lineargradient", "radialgradient", "stop", "clippath", "mask", "title", "desc":
				if svgDepth == 0 {
					return false
				}
				void = typ == html.SelfClosingTagToken
			default:
				return false
			}
			allowed, hidden := replacementAttributes(tok.Attr, preview)
			if !allowed {
				return false
			}
			switch name {
			case "defs", "title", "desc", "clippath", "mask":
				hidden = true
			}
			if preview && !hidden && hiddenAt == 0 && previewArtwork(tok) {
				content = true
			}
			if !void {
				if typ == html.SelfClosingTagToken {
					return false
				}
				if name == "svg" {
					svgDepth++
				}
				stack = append(stack, name)
				if hidden && hiddenAt == 0 {
					hiddenAt = len(stack)
				}
			}
		default:
			return false
		}
	}
}

// A decorative picture still works in a preview. The enclosing link supplies
// its accessible name. Titles must supply readable text of their own.
func replacementAttributes(attrs []html.Attribute, preview bool) (allowed, hidden bool) {
	for _, a := range attrs {
		key := a.Key
		if strings.HasPrefix(key, "on") || strings.HasPrefix(key, "x-") || strings.HasPrefix(key, ":") || strings.HasPrefix(key, "@") {
			return false, false
		}
		switch key {
		case "tabindex", "contenteditable", "autofocus", "is", "href", "xlink:href":
			return false, false
		case "focusable":
			if !strings.EqualFold(a.Val, "false") {
				return false, false
			}
		case "hidden", "inert":
			hidden = true
		case "aria-hidden":
			hidden = hidden || (!preview && strings.EqualFold(a.Val, "true"))
		case "style":
			hidden = hidden || hiddenStyle.MatchString(a.Val)
		case "class":
			for _, class := range strings.Fields(a.Val) {
				switch class {
				case "shortcode-error", "mrql-error":
					return false, false
				case "hidden", "invisible", "sr-only":
					hidden = true
				}
			}
		}
	}
	return true, hidden
}

func previewArtwork(tok html.Token) bool {
	has := func(key string) bool {
		for _, attr := range tok.Attr {
			if attr.Key == key && strings.TrimSpace(attr.Val) != "" {
				return true
			}
		}
		return false
	}
	switch tok.Data {
	case "img":
		return has("src") || has("srcset")
	case "path":
		return has("d")
	case "polygon", "polyline":
		return has("points")
	case "rect":
		return has("width") && has("height")
	case "circle":
		return has("r")
	case "ellipse":
		return has("rx") || has("ry")
	case "line":
		return has("x1") || has("y1") || has("x2") || has("y2")
	}
	return false
}
