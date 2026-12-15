package plugin_system

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// navPlugin writes a plugin whose init body is `body` and enables it.
func navPlugin(t *testing.T, dir, name, header, body string) *PluginManager {
	t.Helper()
	writePlugin(t, dir, name, fmt.Sprintf(`
plugin = { name = %q, version = "1.0", description = "desc of %s"%s }
function init()
%s
end
`, name, name, header, body))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatalf("NewPluginManager: %v", err)
	}
	t.Cleanup(pm.Close)
	return pm
}

// enableNav enables a plugin and returns its navigation.
func enableNav(t *testing.T, pm *PluginManager, name string) PluginNav {
	t.Helper()
	if err := pm.EnablePlugin(name); err != nil {
		t.Fatalf("EnablePlugin(%s): %v", name, err)
	}
	nav, ok := pm.PluginNav(name)
	if !ok {
		t.Fatalf("PluginNav(%s) not found", name)
	}
	return nav
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func entryPaths(nav PluginNav) []string {
	var out []string
	for _, e := range nav.Entries {
		out = append(out, e.Path)
	}
	return out
}

func eqStrings(a, b []string) bool {
	return strings.Join(a, "|") == strings.Join(b, "|")
}

const pageFn = `function() return "x" end`

// TestPageRuleTable is §2.9: every row of the rule table, plus the derived
// title and the effect of a mah.menu call.
func TestPageRuleTable(t *testing.T) {
	rows := []struct {
		name      string
		opts      string
		menuCall  bool
		wantKind  PageKind
		wantTitle string
		wantListd bool
	}{
		{"title only is listed", `{title="T"}`, false, PageKindPage, "T", true},
		{"title with menu=false is a titled context page", `{title="T", menu=false, parent="other"}`, false, PageKindContext, "T", false},
		{"no title is a context page with a derived title", `{parent="other"}`, false, PageKindContext, "Row / sub page", false},
		{"menu call lists it, label from the menu", `{}`, true, PageKindPage, "Menu label", true},
		{"menu call lists it, title wins", `{title="T"}`, true, PageKindPage, "T", true},
		{"menu call lists a menu=false page", `{title="T", menu=false}`, true, PageKindPage, "T", true},
		{"parent ignored when a menu call lists it", `{parent="other"}`, true, PageKindPage, "Menu label", true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			body := `mah.page("other", ` + pageFn + `, {title="Other"})
mah.page("row/sub-page", ` + pageFn + `, ` + row.opts + `)`
			if row.menuCall {
				body += "\nmah.menu('Menu label', 'row/sub-page')"
			}
			dir := t.TempDir()
			pm := navPlugin(t, dir, "rules", "", body)
			enableNav(t, pm, "rules")
			res, ok := pm.ResolvePluginPage("rules", "row/sub-page")
			if !ok {
				t.Fatal("page did not resolve")
			}
			if res.Kind != row.wantKind || res.Title != row.wantTitle {
				t.Fatalf("kind=%v title=%q, want kind=%v title=%q", res.Kind, res.Title, row.wantKind, row.wantTitle)
			}
			listed := false
			for _, e := range res.Nav.Entries {
				if e.Path == "row/sub-page" {
					listed = true
				}
			}
			if listed != row.wantListd {
				t.Fatalf("listed=%v want %v", listed, row.wantListd)
			}
		})
	}
}

func TestPageOptionErrors(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	rows := []struct {
		name string
		opts string
		want string
	}{
		{"numeric title", `{title=5}`, `page option "title" must be a string`},
		{"empty title", `{title=""}`, `page option "title" must be 1 to 80 characters`},
		{"whitespace title", `{title="   "}`, `page option "title" must be 1 to 80 characters`},
		{"81 rune title", `{title="` + long(81) + `"}`, `page option "title" must be 1 to 80 characters`},
		{"control char title", `{title="a\0011b"}`, `page option "title" must not contain control characters`},
		{"numeric description", `{description=5}`, `page option "description" must be a string`},
		{"281 rune description", `{description="` + long(281) + `"}`, `page option "description" must be at most 280 characters`},
		{"control char description", `{description="a\tb"}`, `page option "description" must not contain control characters other than newlines`},
		{"order 1.5", `{title="T", order=1.5}`, `page option "order" must be an integer between -1000 and 1000`},
		{"order NaN", `{title="T", order=0/0}`, `page option "order" must be an integer between -1000 and 1000`},
		{"order 2000", `{title="T", order=2000}`, `page option "order" must be an integer between -1000 and 1000`},
		{"order string", `{title="T", order="1"}`, `page option "order" must be an integer between -1000 and 1000`},
		{"menu string", `{menu="yes"}`, `page option "menu" must be a boolean`},
		{"menu without title", `{menu=true}`, `page option "menu" needs a "title"`},
		{"parent number", `{parent=5}`, `page option "parent" must be a string`},
		{"parent invalid path", `{parent="a b"}`, `page option "parent" must be a page path: letters, digits, hyphens, underscores and slashes`},
		{"listed page with parent (explicit)", `{title="T", menu=true, parent="p"}`, `a listed page cannot have a "parent"`},
		{"listed page with parent (default)", `{title="T", parent="p"}`, `a listed page cannot have a "parent"`},
		{"hide_sidebar string", `{hide_sidebar="x"}`, `hide_sidebar must be a boolean`},
		{"third argument not a table", `"nope"`, `table expected`},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			dir := t.TempDir()
			pm := navPlugin(t, dir, "bad", "", `mah.page("p", `+pageFn+`, `+row.opts+`)`)
			err := pm.EnablePlugin("bad")
			if err == nil {
				t.Fatalf("expected an error containing %q", row.want)
			}
			if !strings.Contains(err.Error(), row.want) {
				t.Fatalf("error %q does not contain %q", err, row.want)
			}
			if !strings.Contains(err.Error(), "bad argument #3") && row.name != "third argument not a table" {
				t.Fatalf("error %q is not an argument error for position 3", err)
			}
			if pm.IsEnabled("bad") {
				t.Fatal("plugin stayed enabled after a failing init")
			}
		})
	}
}

func TestPageOptionsAccepted(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "ok", "", `
mah.page("a", `+pageFn+`)
mah.page("b", `+pageFn+`, nil)
mah.page("c", `+pageFn+`, {})
mah.page("d", `+pageFn+`, {title="  Padded  ", description=" line one\nline two ", order=2.0})
mah.page("e", `+pageFn+`, {title="Edge", order=-1000})
mah.page("f", `+pageFn+`, {title="Edge2", order=1000})
`)
	nav := enableNav(t, pm, "ok")
	if got, want := entryPaths(nav), []string{"e", "a"}; len(nav.Entries) != 3 || got[0] != "e" {
		_ = want
		t.Fatalf("entries = %v", got)
	}
	d, ok := pm.ResolvePluginPage("ok", "d")
	if !ok || d.Title != "Padded" || d.Description != "line one line two" {
		t.Fatalf("d = %+v ok=%v", d, ok)
	}
	for _, p := range []string{"a", "b", "c"} {
		r, ok := pm.ResolvePluginPage("ok", p)
		if !ok || r.Kind != PageKindContext || r.Title != strings.ToUpper(p) {
			t.Fatalf("%s: %+v ok=%v", p, r, ok)
		}
	}
}

func TestUnknownPageOptionWarns(t *testing.T) {
	buf := captureLog(t)
	dir := t.TempDir()
	pm := navPlugin(t, dir, "warny", "", `mah.page("p", `+pageFn+`, {title="T", colour="red", [1]="x"})`)
	nav := enableNav(t, pm, "warny")
	if len(nav.Entries) != 1 {
		t.Fatalf("plugin should still load: %v", nav.Entries)
	}
	want := `[plugin] warning: warny: mah.page("p"): unknown option "colour"`
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("log %q lacks %q", buf.String(), want)
	}
	if !strings.Contains(buf.String(), `unknown option "1"`) {
		t.Fatalf("a non-string key should warn too: %q", buf.String())
	}
}

func TestNavOrderingAndSequence(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "ord", "", `
mah.page("c", `+pageFn+`, {title="C", order=5})
mah.page("a", `+pageFn+`, {title="A"})
mah.menu("Link B", "b-link")
mah.page("d", `+pageFn+`, {title="D"})
mah.page("neg", `+pageFn+`, {title="Neg", order=-3})
-- re-registering a keeps its original place among the order-0 entries
mah.page("a", `+pageFn+`, {title="A2"})
`)
	nav := enableNav(t, pm, "ord")
	want := []string{"neg", "a", "b-link", "d", "c"}
	if got := entryPaths(nav); !eqStrings(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	if nav.Entries[1].Title != "A2" {
		t.Fatalf("re-registration should replace the title, got %q", nav.Entries[1].Title)
	}
	if nav.Entries[2].URL != "/plugins/ord/b-link" {
		t.Fatalf("link url = %q", nav.Entries[2].URL)
	}
}

func TestMenuMergeRules(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "mrg", "", `
mah.menu("First", "x")          -- seq 1, link first
mah.page("y", `+pageFn+`, {title="Y"})  -- seq 2
mah.page("x", `+pageFn+`, {})   -- seq 3: the page arrives after the link
mah.menu("Second", "x")         -- last label wins
mah.menu("Late", "dup")
mah.menu("Later", "dup")
`)
	nav := enableNav(t, pm, "mrg")
	if got, want := entryPaths(nav), []string{"x", "y", "dup"}; !eqStrings(got, want) {
		t.Fatalf("entries = %v, want %v (lower seq kept)", got, want)
	}
	if nav.Entries[0].Title != "Second" {
		t.Fatalf("x title = %q, want the last menu label", nav.Entries[0].Title)
	}
	if nav.Entries[2].Title != "Later" {
		t.Fatalf("dup title = %q", nav.Entries[2].Title)
	}
}

func TestParentResolution(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "par", "", `
mah.page("reports", `+pageFn+`, {title="Reports", order=1})
mah.page("reports/monthly", `+pageFn+`, {title="Monthly", order=2})
mah.page("reports/monthly/detail", `+pageFn+`)
mah.page("reports/other/deep", `+pageFn+`)
mah.page("alpha", `+pageFn+`, {title="Alpha", order=3})
mah.page("item", `+pageFn+`, {parent="alpha"})
mah.page("ctx", `+pageFn+`)
mah.page("bad-parent", `+pageFn+`, {parent="ctx"})
mah.page("missing-parent", `+pageFn+`, {parent="nope"})
mah.page("self", `+pageFn+`, {parent="self"})
mah.page("reports/override", `+pageFn+`, {parent="alpha"})
`)
	enableNav(t, pm, "par")
	cases := []struct{ path, parent string }{
		{"reports/monthly/detail", "reports/monthly"}, // longest prefix
		{"reports/other/deep", "reports"},
		{"item", "alpha"},
		{"ctx", ""},
		{"bad-parent", ""}, // parent names a context page
		{"missing-parent", ""},
		{"self", ""},
		{"reports/override", "alpha"}, // explicit parent beats the prefix
	}
	for _, c := range cases {
		res, ok := pm.ResolvePluginPage("par", c.path)
		if !ok || res.Kind != PageKindContext {
			t.Fatalf("%s: ok=%v kind=%v", c.path, ok, res.Kind)
		}
		got := ""
		if res.Parent != nil {
			got = res.Parent.Path
			if res.Nav.Entries[res.Current].Path != got {
				t.Fatalf("%s: current entry %q is not the parent %q", c.path, res.Nav.Entries[res.Current].Path, got)
			}
		} else if res.Current != -1 {
			t.Fatalf("%s: no parent but current = %d", c.path, res.Current)
		}
		if got != c.parent {
			t.Fatalf("%s: parent = %q, want %q", c.path, got, c.parent)
		}
	}

	// reports and reports/monthly are each current only on their own path.
	for _, p := range []string{"reports", "reports/monthly"} {
		res, _ := pm.ResolvePluginPage("par", p)
		if res.Kind != PageKindPage || res.Current < 0 || res.Nav.Entries[res.Current].Path != p {
			t.Fatalf("%s: kind=%v current=%d", p, res.Kind, res.Current)
		}
	}
}

func TestDerivedTitles(t *testing.T) {
	for in, want := range map[string]string{
		"reports/monthly-sales": "Reports / monthly sales",
		"a":                     "A",
		"my_page/sub-page/x":    "My page / sub page / x",
		"über":                  "Über",
		"_internal":             "Internal",
		"reports/__x__":         "Reports / x",
		"-":                     "-",
		"a/-":                   "A / -",
	} {
		if got := derivedPageTitle(in); got != want {
			t.Errorf("derivedPageTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListedPagesEqualNavEntries(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "mix", "", `
mah.page("t", `+pageFn+`, {title="T"})
mah.page("u", `+pageFn+`)
mah.page("v", `+pageFn+`, {title="V", menu=false})
mah.page("w", `+pageFn+`)
mah.menu("W", "w")
mah.menu("Z", "z")
`)
	nav := enableNav(t, pm, "mix")
	want := map[string]bool{"t": true, "w": true, "z": true}
	got := map[string]bool{}
	for _, e := range nav.Entries {
		got[e.Path] = true
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %v", got)
	}
	for p := range want {
		if !got[p] {
			t.Fatalf("missing %q in %v", p, got)
		}
	}
	for _, p := range []string{"u", "v"} {
		if res, _ := pm.ResolvePluginPage("mix", p); res.Kind != PageKindContext {
			t.Fatalf("%s should be a context page", p)
		}
	}
}

func TestDocsEntryAndResolution(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "dox", "", `
mah.page("one", `+pageFn+`, {title="One"})
mah.doc({ name = "guide", label = "The guide", description = "Docs." })
mah.doc({ name = "undocumented", label = "Hidden" })
`)
	nav := enableNav(t, pm, "dox")
	if !nav.HasDocs || len(nav.Entries) != 2 || !nav.Entries[1].IsDocs ||
		nav.Entries[1].Title != "Documentation" || nav.Entries[1].URL != "/plugins/dox/docs" {
		t.Fatalf("nav = %+v", nav)
	}
	res, ok := pm.ResolvePluginPage("dox", "docs")
	if !ok || res.Kind != PageKindDocs || res.Current != 1 || res.Title != "Documentation" {
		t.Fatalf("docs: %+v ok=%v", res, ok)
	}
	res, ok = pm.ResolvePluginPage("dox", "docs/guide")
	if !ok || res.Kind != PageKindDocsItem || res.Current != 1 || res.Title != "The guide" || res.Parent == nil || res.Parent.Path != "docs" {
		t.Fatalf("docs/guide: %+v ok=%v", res, ok)
	}
	if _, ok := pm.ResolvePluginPage("dox", "docs/undocumented"); ok {
		t.Fatal("an undocumented item has no docs page")
	}
	if _, ok := pm.ResolvePluginPage("dox", "docs/nope"); ok {
		t.Fatal("unknown docs item resolved")
	}
}

func TestRegisteredDocsPageReplacesGeneratedEntry(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "owndocs", "", `
mah.page("docs", `+pageFn+`, {title="Handbook"})
mah.doc({ name = "guide", label = "The guide", description = "Docs." })
`)
	nav := enableNav(t, pm, "owndocs")
	if nav.HasDocs || len(nav.Entries) != 1 || nav.Entries[0].Title != "Handbook" {
		t.Fatalf("nav = %+v", nav)
	}
	res, ok := pm.ResolvePluginPage("owndocs", "docs")
	if !ok || res.Kind != PageKindPage {
		t.Fatalf("docs should be the plugin's own page: %+v", res)
	}
	res, ok = pm.ResolvePluginPage("owndocs", "docs/guide")
	if !ok || res.Kind != PageKindDocsItem || res.Current != 0 {
		t.Fatalf("docs items still resolve, current = the registered docs entry: %+v ok=%v", res, ok)
	}
}

func TestIndexPageAndHome(t *testing.T) {
	t.Run("generated home", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "home", "", `mah.page("one", `+pageFn+`, {title="One"})`)
		enableNav(t, pm, "home")
		res, ok := pm.ResolvePluginPage("home", "")
		if !ok || res.Kind != PageKindHome || res.Title != "home" || res.Current != -1 || res.Description != "desc of home" {
			t.Fatalf("%+v ok=%v", res, ok)
		}
		if _, ok := pm.ResolvePluginPage("home", "index"); ok {
			t.Fatal("/index must not resolve without an index page")
		}
	})
	t.Run("nothing to show", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "empty", "", `mah.page("ctx", `+pageFn+`)`)
		enableNav(t, pm, "empty")
		if _, ok := pm.ResolvePluginPage("empty", ""); ok {
			t.Fatal("a plugin with no entries and no docs has no home")
		}
	})
	t.Run("docs only still has a home", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "donly", "", `mah.doc({ name = "g", label = "G", description = "d" })`)
		enableNav(t, pm, "donly")
		if res, ok := pm.ResolvePluginPage("donly", ""); !ok || res.Kind != PageKindHome {
			t.Fatalf("%+v ok=%v", res, ok)
		}
	})
	t.Run("listed index", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "idx", "", `
mah.page("a", `+pageFn+`, {title="A", order=2})
mah.page("index", `+pageFn+`, {title="Start", order=1, hide_sidebar=true})`)
		nav := enableNav(t, pm, "idx")
		if !nav.HasIndexPage || nav.Entries[0].Path != "index" || nav.Entries[0].URL != "/plugins/idx" {
			t.Fatalf("nav = %+v", nav)
		}
		for _, p := range []string{"", "index"} {
			res, ok := pm.ResolvePluginPage("idx", p)
			if !ok || res.Kind != PageKindIndex || res.Title != "Start" || !res.HideSidebar ||
				res.Current != 0 || res.Path != p {
				t.Fatalf("path %q: %+v ok=%v", p, res, ok)
			}
		}
	})
	t.Run("context index", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "cidx", "", `mah.page("index", `+pageFn+`)`)
		enableNav(t, pm, "cidx")
		res, ok := pm.ResolvePluginPage("cidx", "")
		if !ok || res.Kind != PageKindIndex || res.Current != -1 || res.Title != "Index" {
			t.Fatalf("%+v ok=%v", res, ok)
		}
	})
	t.Run("menu lists index", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "midx", "", `
mah.page("index", `+pageFn+`)
mah.menu("Welcome", "index")`)
		nav := enableNav(t, pm, "midx")
		if len(nav.Entries) != 1 || nav.Entries[0].Title != "Welcome" || nav.Entries[0].URL != "/plugins/midx" {
			t.Fatalf("nav = %+v", nav.Entries)
		}
	})
	t.Run("menu link to a missing index", func(t *testing.T) {
		pm := navPlugin(t, t.TempDir(), "nidx", "", `mah.menu("Welcome", "index")`)
		nav := enableNav(t, pm, "nidx")
		if len(nav.Entries) != 1 || nav.Entries[0].URL != "/plugins/nidx/index" {
			t.Fatalf("nav = %+v", nav.Entries)
		}
		if _, ok := pm.ResolvePluginPage("nidx", "index"); ok {
			t.Fatal("a menu link does not make a page")
		}
	})
}

func TestPluginLabel(t *testing.T) {
	t.Run("valid, trimmed", func(t *testing.T) {
		labDir := t.TempDir()
		pm := navPlugin(t, labDir, "lab", `, label = "  Project Management "`, `mah.page("p", `+pageFn+`, {title="T"})`)
		nav := enableNav(t, pm, "lab")
		if nav.Label != "Project Management" {
			t.Fatalf("label = %q", nav.Label)
		}
		for _, info := range pm.Plugins() {
			if info.DisplayName() != "Project Management" {
				t.Fatalf("DisplayName = %q", info.DisplayName())
			}
		}
		if dp, err := pm.InspectPluginDir(filepath.Join(labDir, "lab")); err != nil || dp.Label != "Project Management" {
			t.Fatalf("discovery label = %q err=%v", dp.Label, err)
		}
	})
	for name, header := range map[string]string{
		"number":    `, label = 5`,
		"empty":     `, label = "  "`,
		"too long":  `, label = "` + strings.Repeat("a", 61) + `"`,
		"control":   `, label = "a\0011"`,
		"not a str": `, label = {}`,
	} {
		t.Run("invalid "+name, func(t *testing.T) {
			buf := captureLog(t)
			pm := navPlugin(t, t.TempDir(), "labbad", header, `mah.page("p", `+pageFn+`, {title="T"})`)
			nav := enableNav(t, pm, "labbad")
			if nav.Label != "labbad" {
				t.Fatalf("an invalid label must be ignored, got %q", nav.Label)
			}
			if !strings.Contains(buf.String(), "[plugin] warning: labbad: ignoring plugin.label") {
				t.Fatalf("no warning in %q", buf.String())
			}
		})
	}
	t.Run("absent", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "labnone", "", `mah.page("p", `+pageFn+`, {title="T"})`)
		nav := enableNav(t, pm, "labnone")
		if nav.Label != "labnone" || strings.Contains(buf.String(), "plugin.label") {
			t.Fatalf("label=%q log=%q", nav.Label, buf.String())
		}
	})
}

func TestAllPluginNavSortedAndFiltered(t *testing.T) {
	dir := t.TempDir()
	mk := func(name, label, body string) {
		hdr := ""
		if label != "" {
			hdr = fmt.Sprintf(`, label = %q`, label)
		}
		writePlugin(t, dir, name, fmt.Sprintf(`
plugin = { name = %q, version = "1.0"%s }
function init()
%s
end`, name, hdr, body))
	}
	mk("zeta", "alpha", `mah.page("p", `+pageFn+`, {title="P"})`)
	mk("beta", "Alpha", `mah.page("p", `+pageFn+`, {title="P"})`)
	mk("gamma", "", `mah.page("p", `+pageFn+`, {title="P"})`)
	mk("ctxonly", "", `mah.page("p", `+pageFn+`)`)
	mk("docsonly", "Docs", `mah.doc({ name = "g", label = "G", description = "d" })`)
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()
	for _, n := range []string{"zeta", "beta", "gamma", "ctxonly", "docsonly"} {
		if err := pm.EnablePlugin(n); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	for _, n := range pm.AllPluginNav() {
		names = append(names, n.Name)
	}
	if want := []string{"beta", "zeta", "docsonly", "gamma"}; !eqStrings(names, want) {
		t.Fatalf("AllPluginNav order = %v, want %v (label ci, then name; context-only omitted)", names, want)
	}
}

func TestEndOfInitNotices(t *testing.T) {
	t.Run("unlisted untitled pages, through enable", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "note", "", `
mah.page("zz", `+pageFn+`)
mah.page("aa", `+pageFn+`)
mah.page("titled-ctx", `+pageFn+`, {title="T", menu=false})
mah.page("listed", `+pageFn+`, {title="L"})`)
		enableNav(t, pm, "note")
		want := "[plugin] note: pages not offered in navigation (no title and no mah.menu): aa, zz"
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("log %q lacks %q", buf.String(), want)
		}
		if strings.Contains(buf.String(), "reachable only by link") {
			t.Fatalf("a plugin with a listed page must not get the context-only notice: %q", buf.String())
		}
	})
	t.Run("only context pages", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "ctxo", "", `mah.page("a", `+pageFn+`, {title="A", menu=false})`)
		enableNav(t, pm, "ctxo")
		want := "[plugin] ctxo: no page is listed in navigation; its pages are reachable only by link"
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("log %q lacks %q", buf.String(), want)
		}
		if strings.Contains(buf.String(), "pages not offered") {
			t.Fatalf("a titled context page is not an unoffered page: %q", buf.String())
		}
	})
	t.Run("an untitled index page is the home, not an unoffered page", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "homeidx", "", `
mah.page("index", `+pageFn+`)
mah.page("listed", `+pageFn+`, {title="L"})`)
		enableNav(t, pm, "homeidx")
		if strings.Contains(buf.String(), "pages not offered") {
			t.Fatalf("the index page answers /plugins/<name>; it is not unoffered: %q", buf.String())
		}
	})
	t.Run("a mah.menu link to docs counts as listed", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "mdocs", "", `
mah.page("a", `+pageFn+`, {title="A", menu=false})
mah.menu("Docs", "docs")
mah.doc({ name = "guide", label = "The guide", description = "Docs." })`)
		enableNav(t, pm, "mdocs")
		if strings.Contains(buf.String(), "reachable only by link") {
			t.Fatalf("a plugin that lists its docs with mah.menu must not get the context-only notice: %q", buf.String())
		}
	})
	t.Run("unresolved parent", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "par2", "", `
mah.page("reports", `+pageFn+`, {title="R"})
mah.page("reports/x", `+pageFn+`, {title="X", menu=false, parent="nope"})
mah.page("lonely", `+pageFn+`, {title="Y", menu=false, parent="reports/x"})
mah.page("fine", `+pageFn+`, {title="Z", menu=false, parent="reports"})`)
		enableNav(t, pm, "par2")
		for _, want := range []string{
			`[plugin] warning: par2: page "reports/x" names parent "nope", which is not a listed page; using "reports"`,
			`[plugin] warning: par2: page "lonely" names parent "reports/x", which is not a listed page; using "none"`,
		} {
			if !strings.Contains(buf.String(), want) {
				t.Fatalf("log %q lacks %q", buf.String(), want)
			}
		}
		if strings.Contains(buf.String(), `page "fine"`) {
			t.Fatalf("a resolved parent must not warn: %q", buf.String())
		}
	})
	t.Run("quiet when fine, and a failed init logs nothing", func(t *testing.T) {
		buf := captureLog(t)
		pm := navPlugin(t, t.TempDir(), "calm", "", `mah.page("a", `+pageFn+`, {title="A"})`)
		enableNav(t, pm, "calm")
		if strings.Contains(buf.String(), "calm: pages") || strings.Contains(buf.String(), "calm: no page") ||
			strings.Contains(buf.String(), "calm: warning") {
			t.Fatalf("unexpected notice: %q", buf.String())
		}
		buf.Reset()
		pm2 := navPlugin(t, t.TempDir(), "failing", "", `mah.page("a", `+pageFn+`)
error("boom")`)
		if err := pm2.EnablePlugin("failing"); err == nil {
			t.Fatal("expected init to fail")
		}
		if strings.Contains(buf.String(), "failing: pages not offered") {
			t.Fatalf("notice logged for a failed init: %q", buf.String())
		}
	})
	t.Run("through reload", func(t *testing.T) {
		dir := t.TempDir()
		pm := navPlugin(t, dir, "rl", "", `mah.page("a", `+pageFn+`, {title="A"})`)
		enableNav(t, pm, "rl")
		buf := captureLog(t)
		writePlugin(t, dir, "rl", `plugin = { name = "rl", version = "2.0" }
function init() mah.page("hidden", `+pageFn+`) end`)
		dp, err := pm.InspectPluginDir(filepath.Join(dir, "rl"))
		if err != nil {
			t.Fatal(err)
		}
		if err := pm.ReplaceDiscoveredPlugin(dp); err != nil {
			t.Fatal(err)
		}
		if err := pm.DisablePluginForReload("rl"); err != nil {
			t.Fatal(err)
		}
		if err := pm.EnablePlugin("rl"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "[plugin] rl: pages not offered in navigation (no title and no mah.menu): hidden") {
			t.Fatalf("log %q", buf.String())
		}
	})
}

func TestReservedPluginNameStillRefused(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "manage", `plugin = { name = "manage", version = "1.0" }
function init() end`)
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Close()
	if err := pm.EnablePlugin("manage"); err == nil {
		t.Fatal("a plugin named manage must not load")
	}
	if _, ok := pm.PluginNav("manage"); ok {
		t.Fatal("manage must have no nav")
	}
}

func TestUnregisterStaleGenerationKeepsNewOne(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "gen", "", `mah.page("old", `+pageFn+`, {title="Old"})`)
	enableNav(t, pm, "gen")
	stateA := stateForPlugin(t, pm, "gen")

	// Generation B registers under the same name while A's teardown is still
	// pending, then A's sweep runs.
	pm.mu.Lock()
	stateB := lua.NewState()
	defer stateB.Close()
	pm.vmLocks[stateB] = newVMMutex()
	pm.navSeq++
	pm.pages["gen"]["new"] = pageEntry{state: stateB, title: "New", menu: true, seq: pm.navSeq}
	pm.menuItems = append(pm.menuItems, MenuRegistration{PluginName: "gen", Label: "Link", FullPath: "/plugins/gen/lnk", seq: pm.navSeq, state: stateB})
	pm.unregisterPluginLocked("gen", stateA)
	pm.mu.Unlock()

	nav, ok := pm.PluginNav("gen")
	if !ok {
		t.Fatal("plugin missing")
	}
	if got, want := entryPaths(nav), []string{"new", "lnk"}; !eqStrings(got, want) {
		t.Fatalf("entries = %v, want only generation B's %v", got, want)
	}
}

func TestReloadWithChangedScript(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "chg", "", `
mah.page("keep", `+pageFn+`, {title="Keep old"})
mah.page("gone", `+pageFn+`, {title="Gone"})`)
	enableNav(t, pm, "chg")

	writePlugin(t, dir, "chg", `plugin = { name = "chg", version = "2.0", label = "Changed" }
function init()
  mah.page("keep", `+pageFn+`, {title="Keep new"})
  mah.page("added", `+pageFn+`, {title="Added"})
end`)
	dp, err := pm.InspectPluginDir(filepath.Join(dir, "chg"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.ReplaceDiscoveredPlugin(dp); err != nil {
		t.Fatal(err)
	}
	if err := pm.DisablePluginForReload("chg"); err != nil {
		t.Fatal(err)
	}
	if err := pm.EnablePlugin("chg"); err != nil {
		t.Fatal(err)
	}
	nav, _ := pm.PluginNav("chg")
	if nav.Label != "Changed" || !eqStrings(entryPaths(nav), []string{"keep", "added"}) || nav.Entries[0].Title != "Keep new" {
		t.Fatalf("nav = %+v", nav)
	}
	if _, ok := pm.ResolvePluginPage("chg", "gone"); ok {
		t.Fatal("removed page still resolves")
	}
}

func TestDisableEnableNav(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "tog", "", `mah.page("a", `+pageFn+`, {title="A"})`)
	enableNav(t, pm, "tog")
	if len(pm.AllPluginNav()) != 1 {
		t.Fatal("enabled plugin missing from AllPluginNav")
	}
	if err := pm.DisablePlugin("tog"); err != nil {
		t.Fatal(err)
	}
	if len(pm.AllPluginNav()) != 0 {
		t.Fatal("disabled plugin still in AllPluginNav")
	}
	if _, ok := pm.PluginNav("tog"); ok {
		t.Fatal("disabled plugin still has PluginNav")
	}
	if _, ok := pm.ResolvePluginPage("tog", "a"); ok {
		t.Fatal("disabled plugin's page still resolves")
	}
	if err := pm.EnablePlugin("tog"); err != nil {
		t.Fatal(err)
	}
	if len(pm.AllPluginNav()) != 1 {
		t.Fatal("re-enabled plugin missing from AllPluginNav")
	}
}

// BenchmarkAllPluginNav is the budget check: 20 plugins x 10 pages x 10 doc
// items must stay far below 1% of a page render.
func BenchmarkAllPluginNav(b *testing.B) {
	dir := b.TempDir()
	for p := 0; p < 20; p++ {
		var sb strings.Builder
		for i := 0; i < 10; i++ {
			fmt.Fprintf(&sb, "mah.page(\"page-%d\", %s, {title=\"Page %d\", description=\"d\", order=%d})\n", i, pageFn, i, i)
			fmt.Fprintf(&sb, "mah.doc({ name = \"doc-%d\", label = \"Doc %d\", description = \"d\" })\n", i, i)
		}
		name := fmt.Sprintf("bench%02d", p)
		writePlugin(b, dir, name, fmt.Sprintf(`plugin = { name = %q, version = "1.0", label = "Plugin %d" }
function init()
%s
end`, name, p, sb.String()))
	}
	pm, err := NewPluginManager(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer pm.Close()
	for p := 0; p < 20; p++ {
		if err := pm.EnablePlugin(fmt.Sprintf("bench%02d", p)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := pm.AllPluginNav(); len(got) != 20 {
			b.Fatalf("got %d plugins", len(got))
		}
	}
}

// A blank mah.menu label used to be shown as written; in the grouped nav it
// would be a nameless link in the dropdown, strip and directory. It falls back
// to the derived title, and surrounding space and control characters go.
func TestBlankMenuLabelFallsBackToDerivedTitle(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "blanky", "", `
    mah.page("weekly-report", function() return "w" end)
    mah.menu("   ", "weekly-report")
    mah.menu("  Spaced\tlabel \n", "other")
`)
	nav := enableNav(t, pm, "blanky")
	got := map[string]string{}
	for _, e := range nav.Entries {
		got[e.Path] = e.Title
	}
	if got["weekly-report"] != "Weekly report" {
		t.Errorf("blank label: title = %q, want %q", got["weekly-report"], "Weekly report")
	}
	if got["other"] != "Spaced label" {
		t.Errorf("spaced label: title = %q, want %q", got["other"], "Spaced label")
	}
	if res, ok := pm.ResolvePluginPage("blanky", "weekly-report"); !ok || res.Title != "Weekly report" {
		t.Errorf("resolved title = %q (ok=%v), want %q", res.Title, ok, "Weekly report")
	}
}

// A mah.menu link to "docs" on a plugin with generated documentation is the
// Documentation entry, not a second one: it takes the link's label and
// position.
func TestMenuLinkToGeneratedDocsIsOneEntry(t *testing.T) {
	dir := t.TempDir()
	pm := navPlugin(t, dir, "menudox", "", `
mah.menu("Handbook", "docs")
mah.page("one", `+pageFn+`, {title="One"})
mah.doc({ name = "guide", label = "The guide", description = "Docs." })
`)
	nav := enableNav(t, pm, "menudox")
	if !nav.HasDocs || len(nav.Entries) != 2 {
		t.Fatalf("nav = %+v, want two entries", nav)
	}
	d := nav.Entries[0]
	if !d.IsDocs || !d.MenuListed || d.Title != "Handbook" || d.URL != "/plugins/menudox/docs" || nav.Entries[1].Path != "one" {
		t.Fatalf("entries = %+v, want the docs entry first, labelled Handbook", nav.Entries)
	}
	res, ok := pm.ResolvePluginPage("menudox", "docs")
	if !ok || res.Kind != PageKindDocs || res.Current != 0 || res.Title != "Handbook" {
		t.Fatalf("docs: %+v ok=%v", res, ok)
	}
}
