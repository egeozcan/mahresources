package template_filters

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	"github.com/flosch/pongo2/v8"
)

// ResourcePathToken is one contiguous slice of a path-like resource name.
// Concatenating Text across all tokens reproduces the original name verbatim.
type ResourcePathToken struct {
	Text   string
	Prefix string // Non-empty for clickable directory/prefix segments (e.g. "/foo/bar/").
	IsSep  bool   // True for separator characters and leading scheme/UNC prefixes.
}

// ParseResourceNamePath parses a resource name that resembles a filesystem path
// or URL path into lossless tokens where each directory segment carries the
// exact prefix (including its trailing separator) to search for resources under
// that path.
//
// Returns (nil, false) when name does not resemble a path so ordinary titles
// like "Before / After", "yes/no", "10/10" or "photo.jpg" render untouched.
func ParseResourceNamePath(name string) ([]ResourcePathToken, bool) {
	if name == "" || strings.ContainsAny(name, "\n\r\t\x00") {
		return nil, false
	}

	hasSlash := strings.ContainsRune(name, '/')
	hasBackslash := strings.ContainsRune(name, '\\')
	if hasSlash == hasBackslash {
		// Neither separator, or mixed separators.
		return nil, false
	}

	sep := byte('/')
	if hasBackslash {
		sep = '\\'
	}
	sepStr := string(sep)

	// Prose like "Before / After", "1 /2", "1/ 2" puts spaces directly next to
	// the separator; paths may hold spaces inside a segment ("My Photos/2026/a.jpg")
	// but not adjacent to the separator.
	if strings.Contains(name, " "+sepStr) || strings.Contains(name, sepStr+" ") {
		return nil, false
	}

	var tokens []ResourcePathToken
	pos := 0
	isAbsSlash := false
	isURL := false
	isUNC := false
	isWinDrive := false

	if sep == '/' {
		if idx := strings.Index(name, "://"); idx > 0 && isURLScheme(name[:idx]) {
			isURL = true
			pos = idx + 3
			tokens = append(tokens, ResourcePathToken{
				Text:  name[:pos],
				IsSep: true,
			})
		} else if name[0] == '/' {
			isAbsSlash = true
		}
	} else {
		if strings.HasPrefix(name, `\\`) {
			isUNC = true
			pos = 2
			tokens = append(tokens, ResourcePathToken{
				Text:  name[:pos],
				IsSep: true,
			})
		} else if len(name) >= 3 && isASCIIAlpha(name[0]) && name[1] == ':' && name[2] == '\\' {
			isWinDrive = true
		}
	}

	clickableCount := 0
	for pos < len(name) {
		if name[pos] == sep {
			tokens = append(tokens, ResourcePathToken{
				Text:  name[pos : pos+1],
				IsSep: true,
			})
			pos++
			continue
		}
		end := pos
		for end < len(name) && name[end] != sep {
			end++
		}
		seg := name[pos:end]
		if end < len(name) && name[end] == sep {
			clickableCount++
			tokens = append(tokens, ResourcePathToken{
				Text:   seg,
				Prefix: name[:end+1],
			})
		} else {
			tokens = append(tokens, ResourcePathToken{
				Text: seg,
			})
		}
		pos = end
	}

	if clickableCount == 0 {
		return nil, false
	}

	if isAbsSlash || isURL || isUNC || isWinDrive {
		return tokens, true
	}

	// Relative paths without a leading anchor:
	// - Two or more directory segments (e.g. "foo/bar/1.jpg", "foo/bar/baz", "foo/bar/")
	//   unambiguously resemble a path.
	// - A single directory segment (e.g. "photos/1.jpg" vs "yes/no" or "AC/DC")
	//   requires a trailing separator ("foo/"), a path anchor (".", "..", "~"),
	//   or a filename-like extension on the leaf ("photos/1.jpg").
	if clickableCount >= 2 {
		return tokens, true
	}
	if name[len(name)-1] == sep {
		return tokens, true
	}
	firstSeg := ""
	lastLeaf := ""
	for _, tok := range tokens {
		if !tok.IsSep && firstSeg == "" {
			firstSeg = tok.Text
		}
		if !tok.IsSep && tok.Prefix == "" {
			lastLeaf = tok.Text
		}
	}
	if firstSeg == "." || firstSeg == ".." || firstSeg == "~" || looksLikeFilename(lastLeaf) {
		return tokens, true
	}
	return nil, false
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isURLScheme(s string) bool {
	if len(s) == 0 || !isASCIIAlpha(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// looksLikeFilename reports whether s ends with a plausible file extension
// (e.g. "1.jpg", "archive.tar.gz", "data.7z"), excluding pure numeric decimals
// like "2.5".
func looksLikeFilename(s string) bool {
	dot := strings.LastIndexByte(s, '.')
	if dot <= 0 || dot == len(s)-1 {
		return false
	}
	ext := s[dot+1:]
	if len(ext) > 10 {
		return false
	}
	hasLetter := false
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if isASCIIAlpha(c) {
			hasLetter = true
		} else if c < '0' || c > '9' {
			return false
		}
	}
	return hasLetter
}

func resourcePrefixHref(basePath, prefix string) string {
	if basePath == "" {
		basePath = "/resources"
	}
	return basePath + "?NamePrefix=" + url.QueryEscape(prefix)
}

func writePathSegmentLink(b *strings.Builder, basePath, text, prefix string) {
	href := resourcePrefixHref(basePath, prefix)
	title := "Resources starting with " + prefix
	fmt.Fprintf(b, `<a href="%s" class="resource-name-path-link" title="%s">%s</a>`,
		html.EscapeString(href),
		html.EscapeString(title),
		html.EscapeString(text),
	)
}

// RenderResourceNamePathHTML renders a resource name for detail views (<h1> and
// metadata card): clickable directory segments linking to /resources?NamePrefix=...
// and plain text for separators and the trailing leaf. Non-path names return
// plain HTML-escaped text.
func RenderResourceNamePathHTML(name string) string {
	tokens, ok := ParseResourceNamePath(name)
	if !ok {
		return html.EscapeString(name)
	}
	var b strings.Builder
	b.WriteString(`<span class="resource-name-path">`)
	for _, tok := range tokens {
		switch {
		case tok.Prefix != "":
			writePathSegmentLink(&b, "/resources", tok.Text, tok.Prefix)
		case tok.IsSep:
			fmt.Fprintf(&b, `<span class="resource-name-path-sep">%s</span>`, html.EscapeString(tok.Text))
		default:
			fmt.Fprintf(&b, `<span class="resource-name-path-leaf">%s</span>`, html.EscapeString(tok.Text))
		}
	}
	b.WriteString(`</span>`)
	return b.String()
}

// RenderResourceNamePathLinkHTML renders a resource name for cards and table
// rows, where the resource itself must remain directly reachable via
// /resource?id=<id>. Directory segments link to /resources?NamePrefix=..., and
// the trailing leaf links to /resource?id=<id>. For trailing-separator names
// (no leaf), the final directory segment (with its trailing separator) links to
// the resource so the card always retains a direct resource link.
func RenderResourceNamePathLinkHTML(name string, id uint) string {
	escapedName := html.EscapeString(name)
	plainLink := fmt.Sprintf(`<a href="/resource?id=%d" title="%s">%s</a>`, id, escapedName, escapedName)

	tokens, ok := ParseResourceNamePath(name)
	if !ok || id == 0 {
		return plainLink
	}

	hasLeaf := false
	lastClickable := -1
	clickableCount := 0
	for i, tok := range tokens {
		if tok.Prefix != "" {
			lastClickable = i
			clickableCount++
		} else if !tok.IsSep {
			hasLeaf = true
		}
	}

	// Trailing-separator name with only one segment (e.g. "/foo/"): keep the
	// whole title as the link to the resource so the card has a clear entry link.
	if !hasLeaf && clickableCount <= 1 {
		return plainLink
	}

	var b strings.Builder
	b.WriteString(`<span class="resource-name-path">`)
	if hasLeaf {
		for _, tok := range tokens {
			switch {
			case tok.Prefix != "":
				writePathSegmentLink(&b, "/resources", tok.Text, tok.Prefix)
			case tok.IsSep:
				fmt.Fprintf(&b, `<span class="resource-name-path-sep">%s</span>`, html.EscapeString(tok.Text))
			default:
				fmt.Fprintf(&b, `<a href="/resource?id=%d" class="resource-name-path-leaf-link" title="%s">%s</a>`,
					id, escapedName, html.EscapeString(tok.Text))
			}
		}
	} else {
		// Trailing separator with >= 2 segments (e.g. "/foo/bar/"): link earlier
		// segments to their prefixes and the final segment + trailing separators
		// to the resource itself.
		var tail strings.Builder
		for i, tok := range tokens {
			if i >= lastClickable {
				tail.WriteString(tok.Text)
				continue
			}
			if tok.Prefix != "" {
				writePathSegmentLink(&b, "/resources", tok.Text, tok.Prefix)
			} else {
				fmt.Fprintf(&b, `<span class="resource-name-path-sep">%s</span>`, html.EscapeString(tok.Text))
			}
		}
		fmt.Fprintf(&b, `<a href="/resource?id=%d" class="resource-name-path-leaf-link" title="%s">%s</a>`,
			id, escapedName, html.EscapeString(tail.String()))
	}
	b.WriteString(`</span>`)
	return b.String()
}

// RenderActiveNamePrefixHTML renders the active ?NamePrefix=... value on the
// resources list banner so users can click any parent path segment to widen
// the prefix filter directly from the list view.
func RenderActiveNamePrefixHTML(prefix, basePath string) string {
	if basePath == "" || !strings.HasPrefix(basePath, "/resources") {
		basePath = "/resources"
	}
	tokens, ok := ParseResourceNamePath(prefix)
	if !ok {
		return fmt.Sprintf(`<span class="resource-name-path-current">%s</span>`, html.EscapeString(prefix))
	}

	// Find the last clickable segment whose Prefix equals the full active prefix;
	// render it as the current segment (not a redundant link to the same URL)
	// while earlier parent segments link up the path hierarchy.
	var b strings.Builder
	b.WriteString(`<span class="resource-name-path">`)
	for _, tok := range tokens {
		switch {
		case tok.Prefix != "" && tok.Prefix != prefix:
			writePathSegmentLink(&b, basePath, tok.Text, tok.Prefix)
		case tok.Prefix != "":
			fmt.Fprintf(&b, `<span class="resource-name-path-current" aria-current="page">%s</span>`, html.EscapeString(tok.Text))
		case tok.IsSep:
			fmt.Fprintf(&b, `<span class="resource-name-path-sep">%s</span>`, html.EscapeString(tok.Text))
		default:
			fmt.Fprintf(&b, `<span class="resource-name-path-current" aria-current="page">%s</span>`, html.EscapeString(tok.Text))
		}
	}
	b.WriteString(`</span>`)
	return b.String()
}

func isResourceNamePathFilter(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, error) {
	_, ok := ParseResourceNamePath(in.String())
	return pongo2.AsValue(ok), nil
}

func resourceNamePathFilter(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsSafeValue(RenderResourceNamePathHTML(in.String())), nil
}

func resourceNamePathLinkFilter(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, error) {
	var id uint
	if param != nil {
		switch v := param.Interface().(type) {
		case uint:
			id = v
		case int:
			if v > 0 {
				id = uint(v)
			}
		case int64:
			if v > 0 {
				id = uint(v)
			}
		case uint64:
			id = uint(v)
		}
	}
	return pongo2.AsSafeValue(RenderResourceNamePathLinkHTML(in.String(), id)), nil
}

func activeNamePrefixPathFilter(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, error) {
	basePath := "/resources"
	if param != nil && param.String() != "" {
		basePath = param.String()
	}
	return pongo2.AsSafeValue(RenderActiveNamePrefixHTML(in.String(), basePath)), nil
}
