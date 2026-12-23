package shortcodes

import "strings"

// IsShareSlot reports whether a template field, or its CSS companion, renders
// on the public share page of a note and nowhere else.
func IsShareSlot(field string) bool {
	return strings.HasPrefix(field, "CustomShareHeader") || strings.HasPrefix(field, "CustomShareFooter")
}

// shareInert are the built-ins that need a query, the viewer's own rights or a
// page this server does not serve, so a share page renders a comment for them.
var shareInert = map[string]bool{
	"mrql": true, "chart": true, "pivot": true, "calendar": true, "using": true,
	"gallery": true, "thumbnail": true, "relations": true, "adjacent": true, "action": true,
}

// lintPublicShare reports a shortcode that renders nothing on a share page.
func lintPublicShare(tk token, add func(start, end int, severity, msg string)) {
	what := ""
	switch {
	case shareInert[tk.name] || strings.HasPrefix(tk.name, "plugin:"):
		what = "[" + tk.name + "]"
	case tk.name == "conditional" && tk.attrs["tag"] != "":
		// The share server loads no tags.
		what = "[conditional tag=…]"
	case tk.name == "conditional":
		for attr, value := range tk.attrs {
			if stripTrailingDigits(attr) == "mrql" && strings.TrimSpace(value) != "" {
				what = "[conditional mrql=…]"
			}
		}
	}
	if what != "" {
		add(tk.start, tk.end, SeverityWarning, what+" renders nothing on a share page: visitors run no queries, plugins or actions, and see no tags")
	}
}
