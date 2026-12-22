package template_filters

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"mahresources/shortcodes"
)

func TestFreeBlockShortcodesInMarkdown(t *testing.T) {
	cases := []struct{ name, markdown, want string }{
		{"alone", `[calendar query="type = note"]`, `[calendar query=&quot;type = note&quot;]`},
		{"inline shortcodes stay", `Due [meta path="due" inline="true"] with [mrql query="type = note" value="count"] [link][property path="Name"][/link]`,
			`<p>Due [meta path=&quot;due&quot; inline=&quot;true&quot;] with [mrql query=&quot;type = note&quot; value=&quot;count&quot;] [link][property path=&quot;Name&quot;][/link]</p>`},
		{"text around", "Before **bold** [calendar]\nafter", "<p>Before <strong>bold</strong></p>[calendar]<p>after</p>"},
		{"several in a paragraph", "[calendar]\n[gallery]\n[mrql pager=\"true\"]", `[calendar][gallery][mrql pager=&quot;true&quot;]`},
		{"in an inline element", "**All: [calendar]** done", "<div class=\"md-paragraph\"><strong>All: [calendar]</strong> done</div>"},
		{"unknown output", `See [partial name="x"] or [plugin:a:b]`, `<div class="md-paragraph">See [partial name=&quot;x&quot;] or [plugin:a:b]</div>`},
		{"unknown and block", "a [partial name=x] [calendar] b", "<div class=\"md-paragraph\">a [partial name=x]</div>[calendar]<div class=\"md-paragraph\">b</div>"},
		{"tabs on lines", "[tabs]\n[tab label=\"A\"]\none\ntwo\n[/tab]\n[tab label=\"B\"]\nthree\n[/tab]\n[/tabs]",
			"[tabs][tab label=&quot;A&quot;]one<br>\ntwo[/tab][tab label=&quot;B&quot;]three[/tab][/tabs]"},
		{"tabs over paragraphs", "Intro\n[tabs]\n[tab label=\"A\"]\n\none\n\n- item\n\n[/tab]\n[/tabs]\nOutro",
			"<p>Intro</p>[tabs][tab label=&quot;A&quot;]\n<p>one</p>\n<ul>\n<li>item</li>\n</ul>\n[/tab][/tabs]<p>Outro</p>"},
		{"autorefresh around text stays inline", "Now [autorefresh][meta path=x][/autorefresh] left", "<p>Now [autorefresh][meta path=x][/autorefresh] left</p>"},
		{"lazy around text stays inline", "Open: [lazy][mrql query=x value=count][/lazy] tasks", "<p>Open: [lazy][mrql query=x value=count][/lazy] tasks</p>"},
		{"lazy around a block", "Open: [lazy][calendar][/lazy]", "<p>Open:</p>[lazy][calendar][/lazy]"},
		{"autorefresh around a block", "[autorefresh]\n[calendar]\n[/autorefresh]", "[autorefresh][calendar][/autorefresh]"},
		{"autorefresh over paragraphs", "[autorefresh] one\n\ntwo\n\nthree [/autorefresh] four", "[autorefresh]<p>one</p>\n<p>two</p>\n<p>three</p>[/autorefresh]<p>four</p>"},
		{"conditional around a block", "x [conditional path=a eq=1][calendar][else]no[/conditional]", "<p>x</p>[conditional path=a eq=1][calendar][else]no[/conditional]"},
		{"conditional over paragraphs", "[conditional path=a eq=1]\n\nyes\n\n[else]\n\nno\n\n[/conditional]",
			"[conditional path=a eq=1]\n<p>yes</p>\n[else]\n<p>no</p>\n[/conditional]"},
		{"the else of an inner pair stays", "[lazy]\n\na [conditional path=a eq=1]b[else]c[/conditional]\n\n[/lazy]",
			"[lazy]\n<p>a [conditional path=a eq=1]b[else]c[/conditional]</p>\n[/lazy]"},
		{"a row keeps its line break", "[mrql query=x]\n[property path=Name]\n[/mrql]", "[mrql query=x]<br>\n[property path=Name]<br>\n[/mrql]"},
		{"query slots over paragraphs", "[mrql query=x]\n[header]\n\n# H\n\n[/header]\n\n[property path=Name]\n\n[else]\n\nnone\n\n[/mrql]",
			"[mrql query=x][header]\n<h1 id=\"h\">H</h1>\n[/header]\n<p>[property path=Name]</p>\n[else]\n<p>none</p>\n[/mrql]"},
		{"tight list and table", "- [calendar]\n\n| a |\n|---|\n| [gallery] |\n", "<ul>\n<li>[calendar]</li>\n</ul>\n<table>\n<thead>\n<tr>\n<th>a</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td>[gallery]</td>\n</tr>\n</tbody>\n</table>"},
		{"loose list and quote", "- [calendar]\n\n- b\n\n> [gallery]", "<ul>\n<li>\n[calendar]\n</li>\n<li>\n<p>b</p>\n</li>\n</ul>\n<blockquote>\n[gallery]\n</blockquote>"},
		{"spaces around an inline pair in one that moves", "[autorefresh]Status: [conditional path=a eq=1]ok[else][calendar][/conditional] today[/autorefresh]",
			"[autorefresh]Status: [conditional path=a eq=1]ok[else][calendar][/conditional] today[/autorefresh]"},
		{"a slot in an inline element of another paragraph", "[conditional path=a eq=2]\n\nyes\n\n**[else]**\n\nno\n\n[/conditional]\n\nrest",
			"[conditional path=a eq=2]\n<p>yes</p>\n<p><strong>[else]</strong></p>\n<p>no</p>\n[/conditional]\n<p>rest</p>"},
		{"a closer in an inline element of another paragraph", "[lazy]\n\nyes\n\n**Note [calendar] [/lazy]**\n\nrest",
			"[lazy]\n<p>yes</p>\n<p><strong>Note [calendar] [/lazy]</strong></p>\n<p>rest</p>"},
		{"a slot in a paragraph between list items", "- [conditional path=a eq=2]\n\n[plugin:a:b] [else] x\n\n- [/conditional]",
			"<ul>\n<li>[conditional path=a eq=2]</li>\n</ul>\n<div class=\"md-paragraph\">[plugin:a:b]</div>[else]<div class=\"md-paragraph\">x</div>\n<ul>\n<li>[/conditional]</li>\n</ul>"},
		{"code and unknown names", "`[calendarx]` [calendars] [note]", "<p><code>[calendarx]</code> [calendars] [note]</p>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, authEnabled := range []bool{false, true} {
				got := strings.TrimSpace(shortcodes.FreeBlockShortcodes(RenderDescriptionMarkup(c.markdown, authEnabled)))
				if got != c.want {
					t.Errorf("auth %v:\n got %q\nwant %q", authEnabled, got, c.want)
				}
				if again := shortcodes.FreeBlockShortcodes(got); again != got {
					t.Errorf("a second pass changes it to %q", again)
				}
			}
		})
	}
}

// Raw HTML passes through Markdown when auth is off. A "<p>" in an attribute, a
// script or a comment is no paragraph, and the author's own <p class> is kept.
func TestFreeBlockShortcodesLeavesOtherMarkupAlone(t *testing.T) {
	for _, in := range []string{
		`<div x-data="{ h: '<p>[calendar]</p>' }">x</div>`,
		`<script>var h = "<p>[calendar]</p>";</script>`,
		`<!-- <p>[calendar]</p> -->`,
		`<p class="lead">[calendar]</p>`,
		`<p>[calendar]<div>x</div></p>`,
		`<p>[calendar]`,
		`<p>[/calendar] [else]</p>`,
	} {
		if got := shortcodes.FreeBlockShortcodes(in); got != in {
			t.Errorf("%s\nbecame %s", in, got)
		}
	}
}

// What the pass writes must be as safe as what it was given: the same elements
// and attributes, but for the paragraphs, line breaks and the <div>s it writes.
func FuzzFreeBlockShortcodes(f *testing.F) {
	for _, s := range []string{
		"[tabs]\n\n[tab label=\"<img src=x onerror=1>\"]\n\nx\n\n[/tab][/tabs]", "a [autorefresh] **b\n\n[calendar]** [/autorefresh]",
		"[conditional path=\"a\" eq='\">']\n<b title=\"[calendar]\">x\n\n[else]</b>[/conditional]", "[tabs][tab 0\n\n][/tabs]", "- [lazy]\n\n  [mrql]\n[/lazy]\n\n[/mrql]",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, markdown string) {
		before := RenderDescriptionMarkup(markdown, true)
		after := shortcodes.FreeBlockShortcodes(before)
		if a, b := tagsOf(before), tagsOf(after); a != b {
			t.Errorf("tags changed\nbefore %s\nafter  %s", before, after)
		}
		if a, b := textOf(before), textOf(after); a != b {
			t.Errorf("text changed\nbefore %q\nafter  %q", a, b)
		}
	})
}

func tagsOf(s string) string {
	var out []string
	for z := html.NewTokenizer(strings.NewReader(s)); z.Next() != html.ErrorToken; {
		tk := z.Token()
		if tk.Type == html.TextToken || tk.DataAtom == atom.P || tk.DataAtom == atom.Br || tk.DataAtom == atom.Div && (len(tk.Attr) == 0 || tk.String() == `<div class="md-paragraph">`) {
			continue
		}
		out = append(out, tk.String())
	}
	return strings.Join(out, "")
}

func textOf(s string) string {
	var out strings.Builder
	for z := html.NewTokenizer(strings.NewReader(s)); z.Next() != html.ErrorToken; {
		if tk := z.Token(); tk.Type == html.TextToken {
			out.WriteString(tk.Data)
		}
	}
	return strings.Join(strings.Fields(out.String()), "")
}
