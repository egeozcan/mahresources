package template_filters

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flosch/pongo2/v8"
)

const (
	// Bound immediately rendered directory segments so pathological names with
	// hundreds of segments stay O(L) in output HTML size rather than O(L^2).
	maxVisiblePathSegments  = 6
	headVisiblePathSegments = 2
	tailVisiblePathSegments = 2
	maxAriaPrefixRunes      = 160
	// Must match MAX_EXPAND_CHUNK in src/webcomponents/resourceNamePath.js.
	maxPathExpandChunk = 64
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
// like "Before / After", "yes/no", "10/10", "2026/12/21", or "photo.jpg" render
// untouched.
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

	// Prose like "Before / After", "1 /2", "1/ 2" puts spaces directly next to
	// the separator. Apply this heuristic only when unanchored so unambiguous
	// absolute, URL, UNC, and Windows drive paths preserve exact whitespace.
	if !isAbsSlash && !isURL && !isUNC && !isWinDrive {
		if strings.Contains(name, " "+sepStr) || strings.Contains(name, sepStr+" ") {
			return nil, false
		}
	}

	pathEnd := len(name)
	if isURL {
		if qIdx := strings.IndexAny(name[pos:], "?#"); qIdx >= 0 {
			pathEnd = pos + qIdx
		}
	}

	clickableCount := 0
	for pos < pathEnd {
		if name[pos] == sep {
			sepEnd := pos
			for sepEnd < pathEnd && name[sepEnd] == sep {
				sepEnd++
			}
			tokens = append(tokens, ResourcePathToken{
				Text:  name[pos:sepEnd],
				IsSep: true,
			})
			pos = sepEnd
			continue
		}
		end := pos
		for end < pathEnd && name[end] != sep {
			end++
		}
		if end < pathEnd && name[end] == sep {
			clickableCount++
			tokens = append(tokens, ResourcePathToken{
				Text:   name[pos:end],
				Prefix: name[:end+1],
			})
			pos = end
		} else {
			tokens = append(tokens, ResourcePathToken{
				Text: name[pos:],
			})
			pos = len(name)
		}
	}
	if pos < len(name) {
		tokens = append(tokens, ResourcePathToken{
			Text: name[pos:],
		})
	}

	if clickableCount == 0 {
		return nil, false
	}

	if isAbsSlash || isURL || isUNC || isWinDrive {
		return tokens, true
	}

	if name[len(name)-1] == sep {
		return tokens, true
	}

	// Exclude unanchored pure-numeric dates and ratios such as "2026/12/21",
	// "12/21/2026", or "1/2/3" when there is no leading anchor or trailing
	// separator. Paths like "/2026/12/21/photo.jpg", "2026/12/21/photo.jpg",
	// and "2026/12/21/" still parse above or via a non-numeric segment.
	allNumeric := true
	for _, tok := range tokens {
		if !tok.IsSep && !isAllASCIIDigits(tok.Text) {
			allNumeric = false
			break
		}
	}
	if allNumeric {
		return nil, false
	}

	// Relative paths without a leading anchor:
	// - Two or more directory segments (e.g. "foo/bar/1.jpg", "foo/bar/baz")
	//   unambiguously resemble a path.
	// - A single directory segment (e.g. "photos/1.jpg" vs "yes/no" or "AC/DC")
	//   requires a path anchor (".", "..", "~") or a filename-like extension on
	//   the leaf ("photos/1.jpg").
	if clickableCount >= 2 {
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

func isAllASCIIDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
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

func canonicalResourceListPath(basePath string) string {
	basePath = strings.TrimSuffix(basePath, ".body")
	basePath = strings.TrimSuffix(basePath, ".json")
	if basePath == "" || !strings.HasPrefix(basePath, "/resources") {
		return "/resources"
	}
	return basePath
}

func cleanNamePrefixQuery(baseQuery url.Values) url.Values {
	if len(baseQuery) == 0 {
		return nil
	}
	cleaned := url.Values{}
	for key, vals := range baseQuery {
		if strings.EqualFold(key, "NamePrefix") || strings.EqualFold(key, "page") || strings.EqualFold(key, "MaxResults") {
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		cleaned[key] = cp
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func resourcePrefixHref(basePath string, baseQuery url.Values, prefix string) string {
	basePath = canonicalResourceListPath(basePath)
	if len(baseQuery) == 0 {
		return basePath + "?NamePrefix=" + url.QueryEscape(prefix)
	}
	q := url.Values{}
	for key, vals := range baseQuery {
		cp := make([]string, len(vals))
		copy(cp, vals)
		q[key] = cp
	}
	q.Set("NamePrefix", prefix)
	return basePath + "?" + q.Encode()
}

func truncateMiddleRunes(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	head := (maxLen - 1) / 2
	tail := maxLen - 1 - head
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

func isDefaultIgnorableOrFormatRune(r rune) bool {
	return r == '\u2800' ||
		unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Variation_Selector, r) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
		(unicode.IsControl(r) && !unicode.IsSpace(r))
}

func isInvisibleOrBlankRune(r rune) bool {
	return unicode.IsSpace(r) || isDefaultIgnorableOrFormatRune(r)
}

func blankPathDisplayLabel(s string) string {
	if s == "" {
		return ""
	}
	allSpace := true
	hasInvisible := false
	for _, r := range s {
		if !isInvisibleOrBlankRune(r) {
			return ""
		}
		if r != ' ' {
			allSpace = false
		}
		if isDefaultIgnorableOrFormatRune(r) {
			hasInvisible = true
		}
	}
	if allSpace {
		return "(space)"
	}
	if hasInvisible {
		return "(invisible)"
	}
	return "(whitespace)"
}

func describeBlankPrefixDetail(prefix, label string) string {
	n := utf8.RuneCountInString(prefix)
	unit := "character"
	if n != 1 {
		unit = "characters"
	}
	kind := "whitespace"
	switch label {
	case "(space)":
		kind = "space"
	case "(invisible)":
		kind = "invisible"
	}
	return fmt.Sprintf("%d %s %s", n, kind, unit)
}

func formatSegmentAriaLabel(segText, prefix string) string {
	return segText + " — resources starting with " + truncateMiddleRunes(prefix, maxAriaPrefixRunes)
}

func formatLeafAriaLabel(leafText, fullName string) string {
	return leafText + " — " + truncateMiddleRunes(fullName, maxAriaPrefixRunes)
}

func formatOpenAriaLabel(fullName string) string {
	return "Open " + truncateMiddleRunes(fullName, maxAriaPrefixRunes)
}

func formatSimpleTriggerAriaLabel(fullName string) string {
	return "Path segments for " + truncateMiddleRunes(fullName, maxAriaPrefixRunes)
}

func isRepeatedSeparatorRun(s string) bool {
	if len(s) <= 2 {
		return false
	}
	first := s[0]
	if first != '/' && first != '\\' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] != first {
			return false
		}
	}
	return true
}

func writePathSeparator(b *strings.Builder, text string) {
	if isRepeatedSeparatorRun(text) {
		fmt.Fprintf(b, `<span class="resource-name-path-sep resource-name-path-sep--run" title="%s">%s</span>`,
			html.EscapeString(truncateMiddleRunes(text, maxAriaPrefixRunes)),
			html.EscapeString(text),
		)
		return
	}
	fmt.Fprintf(b, `<span class="resource-name-path-sep">%s</span>`, html.EscapeString(text))
}

func writePathSegmentLink(b *strings.Builder, basePath string, baseQuery url.Values, text, prefix string) {
	href := resourcePrefixHref(basePath, baseQuery, prefix)
	displayText := text
	cls := "resource-name-path-link"
	if blankLabel := blankPathDisplayLabel(text); blankLabel != "" {
		displayText = blankLabel
		cls = "resource-name-path-link resource-name-path-blank-seg"
	}
	ariaLabel := formatSegmentAriaLabel(displayText, prefix)
	fmt.Fprintf(b, `<a href="%s" class="%s" aria-label="%s">%s</a>`,
		html.EscapeString(href),
		cls,
		html.EscapeString(ariaLabel),
		html.EscapeString(displayText),
	)
}

func writePathSpan(b *strings.Builder, baseClass, text string, current bool) {
	displayText := text
	cls := baseClass
	if blankLabel := blankPathDisplayLabel(text); blankLabel != "" {
		displayText = blankLabel
		cls = baseClass + " resource-name-path-blank-seg"
	}
	if current {
		fmt.Fprintf(b, `<span class="%s" aria-current="page">%s</span>`, cls, html.EscapeString(displayText))
		return
	}
	fmt.Fprintf(b, `<span class="%s">%s</span>`, cls, html.EscapeString(displayText))
}

type pathRenderOptions struct {
	basePath     string
	baseQuery    url.Values
	activePrefix string
	rawInput     string
}

func formatExpandButtonLabels(hiddenCount int) (label string, ariaLabel string) {
	revealCount := hiddenCount
	if revealCount > maxPathExpandChunk {
		revealCount = maxPathExpandChunk
	}
	label = fmt.Sprintf("Show %d more", revealCount)
	if hiddenCount > revealCount {
		return label, fmt.Sprintf("Show %d more of %d hidden path segments", revealCount, hiddenCount)
	}
	if revealCount == 1 {
		return label, "Show 1 more hidden path segment"
	}
	return label, fmt.Sprintf("Show %d more hidden path segments", revealCount)
}

func renderPathTokens(b *strings.Builder, tokens []ResourcePathToken, opts pathRenderOptions) {
	basePath := canonicalResourceListPath(opts.basePath)
	cleanedQuery := cleanNamePrefixQuery(opts.baseQuery)
	encodedQuery := ""
	if len(cleanedQuery) > 0 {
		encodedQuery = cleanedQuery.Encode()
	}

	clickableIndices := make([]int, 0, len(tokens))
	for i, tok := range tokens {
		if tok.Prefix != "" {
			clickableIndices = append(clickableIndices, i)
		}
	}

	collapse := len(clickableIndices) > maxVisiblePathSegments
	hideStartClick := 0
	hideEndClick := 0
	hideStartTok := -1
	hideEndTok := -1
	if collapse {
		hideStartClick = headVisiblePathSegments
		hideEndClick = len(clickableIndices) - tailVisiblePathSegments
		hideStartTok = clickableIndices[hideStartClick]
		hideEndTok = clickableIndices[hideEndClick-1]
	}

	for i := 0; i < len(tokens); i++ {
		if collapse && i == hideStartTok {
			hiddenCount := hideEndClick - hideStartClick
			btnLabel, btnAria := formatExpandButtonLabels(hiddenCount)
			fmt.Fprintf(b, `<button type="button" class="resource-name-path-expand" data-path-expand="%s" data-path-base="%s"`,
				html.EscapeString(opts.rawInput),
				html.EscapeString(basePath),
			)
			if encodedQuery != "" {
				fmt.Fprintf(b, ` data-path-query="%s"`, html.EscapeString(encodedQuery))
			}
			fmt.Fprintf(b, ` data-path-start="%d" data-path-end="%d" aria-expanded="false" aria-label="%s">%s</button>`,
				hideStartClick,
				hideEndClick,
				html.EscapeString(btnAria),
				html.EscapeString(btnLabel),
			)
			i = hideEndTok
			continue
		}

		tok := tokens[i]
		switch {
		case tok.Prefix != "" && opts.activePrefix != "" && tok.Prefix == opts.activePrefix:
			writePathSpan(b, "resource-name-path-current", tok.Text, true)
		case tok.Prefix != "":
			writePathSegmentLink(b, basePath, cleanedQuery, tok.Text, tok.Prefix)
		case tok.IsSep:
			writePathSeparator(b, tok.Text)
		case opts.activePrefix != "":
			writePathSpan(b, "resource-name-path-current", tok.Text, true)
		default:
			writePathSpan(b, "resource-name-path-leaf", tok.Text, false)
		}
	}
}

// RenderResourceNamePathHTML renders a resource name for detail views (<h1> and
// metadata card): clickable directory segments linking to /resources?NamePrefix=...
// and plain text for separators and the trailing leaf. Deep paths collapse
// middle segments behind an expand button so output size stays O(L). Non-path
// names return plain HTML-escaped text.
func RenderResourceNamePathHTML(name string) string {
	tokens, ok := ParseResourceNamePath(name)
	if !ok {
		return html.EscapeString(name)
	}
	var b strings.Builder
	b.WriteString(`<span class="resource-name-path">`)
	renderPathTokens(&b, tokens, pathRenderOptions{
		basePath: "/resources",
		rawInput: name,
	})
	b.WriteString(`</span>`)
	return b.String()
}

// RenderResourceNamePathLinkHTML renders a resource name for cards and table
// rows, where the resource itself must remain directly reachable via
// /resource?id=<id>. Every directory segment always links to
// /resources?NamePrefix=... inside a bounded breadcrumb row, followed by a
// guaranteed-visible target row linking directly to /resource?id=<id> (the
// filename leaf when present, or an explicit "Open" link for trailing-separator
// names).
func RenderResourceNamePathLinkHTML(name string, id uint) string {
	escapedName := html.EscapeString(name)
	if id == 0 {
		return fmt.Sprintf(`<a href="/resource?id=%d" title="%s">%s</a>`, id, escapedName, escapedName)
	}

	href := fmt.Sprintf("/resource?id=%d", id)
	syncAttrs := fmt.Sprintf(` data-resource-path-links="true" data-resource-path-id="%d" data-resource-href="%s"`, id, href)

	tokens, ok := ParseResourceNamePath(name)
	if !ok {
		return fmt.Sprintf(`<a href="%s"%s title="%s">%s</a>`, href, syncAttrs, escapedName, escapedName)
	}

	dirTokens := tokens
	leafText := ""
	if last := tokens[len(tokens)-1]; !last.IsSep && last.Prefix == "" {
		dirTokens = tokens[:len(tokens)-1]
		leafText = last.Text
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<span class="resource-name-path resource-name-path--card"%s>`, syncAttrs)
	b.WriteString(`<span class="resource-name-path-dirs">`)
	renderPathTokens(&b, dirTokens, pathRenderOptions{
		basePath: "/resources",
		rawInput: name,
	})
	b.WriteString(`</span><span class="resource-name-path-target">`)
	if leafText != "" && blankPathDisplayLabel(leafText) == "" {
		displayTitle := truncateMiddleRunes(name, maxAriaPrefixRunes)
		fmt.Fprintf(&b, `<a href="%s" class="resource-name-path-leaf-link" aria-label="%s" title="%s">%s</a>`,
			href,
			html.EscapeString(formatLeafAriaLabel(leafText, name)),
			html.EscapeString(displayTitle),
			html.EscapeString(leafText),
		)
	} else {
		openLabel := formatOpenAriaLabel(name)
		fmt.Fprintf(&b, `<a href="%s" class="resource-name-path-leaf-link resource-name-path-open-link" aria-label="%s" title="%s">Open</a>`,
			href,
			html.EscapeString(openLabel),
			html.EscapeString(openLabel),
		)
	}
	b.WriteString(`</span></span>`)
	return b.String()
}

// RenderResourceNamePathSimpleTriggerHTML renders the compact "Path" button
// on a contact-sheet (/resources/simple) card (sibling to .card-header so
// touch devices can tap it without hover) to open the top-layer path-segments
// popover. Returns an empty string for non-path names so ordinary tiles emit
// no extra markup.
func RenderResourceNamePathSimpleTriggerHTML(name string, id uint) string {
	if id == 0 {
		return ""
	}
	if _, ok := ParseResourceNamePath(name); !ok {
		return ""
	}
	return fmt.Sprintf(
		`<button type="button" popovertarget="resource-path-popover-%d" class="resource-name-path-simple-trigger" aria-label="%s">Path</button>`,
		id,
		html.EscapeString(formatSimpleTriggerAriaLabel(name)),
	)
}

// RenderResourceNamePathSimplePopoverHTML renders the native HTML popover
// (placed outside .card-header so opacity/overflow on the square tile never
// clips or hides it) holding clickable directory segments and the direct
// resource link for contact-sheet (/resources/simple) cards. Returns an empty
// string for non-path names.
func RenderResourceNamePathSimplePopoverHTML(name string, id uint) string {
	if id == 0 {
		return ""
	}
	if _, ok := ParseResourceNamePath(name); !ok {
		return ""
	}
	return fmt.Sprintf(
		`<div id="resource-path-popover-%d" popover="auto" class="resource-name-path-popover" role="region" aria-labelledby="resource-path-popover-title-%d"><div class="resource-name-path-popover-header"><span id="resource-path-popover-title-%d" class="resource-name-path-popover-title">Path segments</span><button type="button" popovertarget="resource-path-popover-%d" popovertargetaction="hide" class="resource-name-path-popover-close" aria-label="Close path segments">Close</button></div><div class="resource-name-path-popover-body">%s</div></div>`,
		id,
		id,
		id,
		id,
		RenderResourceNamePathLinkHTML(name, id),
	)
}

// RenderActiveNamePrefixHTML renders the active ?NamePrefix=... value on the
// resources list banner so users can click any parent path segment to widen
// the prefix filter directly from the list view.
func RenderActiveNamePrefixHTML(prefix, basePath string) string {
	return RenderActiveNamePrefixWithQueryHTML(prefix, basePath, nil)
}

// RenderActiveNamePrefixWithQueryHTML renders the active ?NamePrefix=... value
// while preserving unrelated query parameters (and dropping any page,
// MaxResults, or case-variant NamePrefix parameter) on every parent segment link.
func RenderActiveNamePrefixWithQueryHTML(prefix, basePath string, baseQuery url.Values) string {
	basePath = canonicalResourceListPath(basePath)
	tokens, ok := ParseResourceNamePath(prefix)
	if !ok {
		if blankLabel := blankPathDisplayLabel(prefix); blankLabel != "" {
			detail := describeBlankPrefixDetail(prefix, blankLabel)
			desc := blankLabel + " — " + detail
			return fmt.Sprintf(`<span class="resource-name-path-current resource-name-path-blank-seg" title="%s">%s<span class="sr-only"> — %s</span></span>`,
				html.EscapeString(desc),
				html.EscapeString(blankLabel),
				html.EscapeString(detail),
			)
		}
		return fmt.Sprintf(`<span class="resource-name-path-current">%s</span>`, html.EscapeString(prefix))
	}

	var b strings.Builder
	b.WriteString(`<span class="resource-name-path">`)
	renderPathTokens(&b, tokens, pathRenderOptions{
		basePath:     basePath,
		baseQuery:    baseQuery,
		activePrefix: prefix,
		rawInput:     prefix,
	})
	b.WriteString(`</span>`)
	return b.String()
}

func resourceNamePathFilter(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsSafeValue(RenderResourceNamePathHTML(in.String())), nil
}

func pongo2Uint(param *pongo2.Value) uint {
	if param == nil {
		return 0
	}
	switch v := param.Interface().(type) {
	case uint:
		return v
	case int:
		if v > 0 {
			return uint(v)
		}
	case int64:
		if v > 0 {
			return uint(v)
		}
	case uint64:
		return uint(v)
	}
	return 0
}

func resourceNamePathLinkFilter(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsSafeValue(RenderResourceNamePathLinkHTML(in.String(), pongo2Uint(param))), nil
}

func resourceNamePathSimpleTriggerFilter(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsSafeValue(RenderResourceNamePathSimpleTriggerHTML(in.String(), pongo2Uint(param))), nil
}

func resourceNamePathSimplePopoverFilter(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, error) {
	return pongo2.AsSafeValue(RenderResourceNamePathSimplePopoverHTML(in.String(), pongo2Uint(param))), nil
}
