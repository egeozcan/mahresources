package template_filters

import (
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/flosch/pongo2/v8"
)

func init() {
	registerExtensions(pongo2.DefaultSet)
}

// NewSet creates a template set with the same application filters and tags
// as pongo2.FromString. Pongo2 v8 keeps each set's registrations separate.
func NewSet(name string, loader pongo2.TemplateLoader) *pongo2.TemplateSet {
	set := pongo2.NewSet(name, loader)
	registerExtensions(set)
	return set
}

func registerExtensions(set *pongo2.TemplateSet) {
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}

	must(set.RegisterFilter("base64", base64Filter))
	must(set.RegisterFilter("datetime", filterDateTime))
	must(set.RegisterFilter("humanReadableSize", humanReadableSize))
	must(set.RegisterFilter("nanoid", nanoidFilter))
	must(set.RegisterFilter("json", jsonFilter))
	must(set.RegisterFilter("printUrl", urlFilter))
	must(set.RegisterFilter("markdown2", markDownFilter))
	must(set.RegisterFilter("lookup", lookupFilter))
	must(set.RegisterFilter("timeago", timeagoFilter))
	must(set.RegisterFilter("entityPath", entityPathFilter))
	must(set.RegisterFilter("strip_template_comments", stripTemplateCommentsFilter))
	must(set.RegisterFilter("render_mentions", renderMentionsFilter))
	must(set.RegisterFilter("sanitize_under_auth", sanitizeUnderAuthFilter))
	must(set.RegisterFilter("sanitize_html", sanitizeHTMLFilter))
	must(set.RegisterFilter("validReplacement", validReplacementFilter))
	must(set.RegisterFilter("showsContent", showsContentFilter))
	must(set.RegisterFilter("sectionConfig", sectionConfigFilter))
	must(set.RegisterFilter("relationPanel", relationPanelFilter))
	must(set.RegisterFilter("relationListRows", relationListRowsFilter))
	must(set.RegisterFilter("resourceNamePath", resourceNamePathFilter))
	must(set.RegisterFilter("resourceNamePathLink", resourceNamePathLinkFilter))
	must(set.RegisterFilter("resourceNamePathSimpleTrigger", resourceNamePathSimpleTriggerFilter))
	must(set.RegisterFilter("resourceNamePathSimplePopover", resourceNamePathSimplePopoverFilter))
	must(set.ReplaceFilter("escapejs", escapeJsFilter))

	must(set.RegisterTag("card_entity", cardEntityTagParser))
	must(set.RegisterTag("card_entity_attr", cardEntityAttrTagParser))
	must(set.RegisterTag("custom_css", customCSSTagParser))
	must(set.RegisterTag("plugin_slot", pluginSlotTagParser))
	must(set.RegisterTag("process_shortcodes", processShortcodesTagParser))
}

// escapeJsFilter escapes a string for embedding in a JavaScript string literal.
// Pongo2 v8's escapejs interprets literal \n and \r as line breaks. Preserve
// those sequences in copied text and use UTF-16 pairs for runes above U+FFFF.
func escapeJsFilter(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, error) {
	var b strings.Builder
	s := in.String()

	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ':
			b.WriteRune(r)
		case r > 0xFFFF:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04X\u%04X`, r1, r2)
		default:
			fmt.Fprintf(&b, `\u%04X`, r)
		}
	}

	return pongo2.AsValue(b.String()), nil
}
