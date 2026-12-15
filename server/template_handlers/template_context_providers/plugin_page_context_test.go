package template_context_providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flosch/pongo2/v4"
	"mahresources/plugin_system"
	"mahresources/server/template_handlers/template_entities"
)

// fakePluginPages lets a test change the world between the snapshot and the
// handler run, which a real manager makes hard to time.
type fakePluginPages struct {
	resolve func(name, path string) (plugin_system.ResolvedPage, bool)
	nav     func(name string) (plugin_system.PluginNav, bool)
	handle  func(name, path string) (string, error)
	handled []string
}

func (f *fakePluginPages) ResolvePluginPage(name, path string) (plugin_system.ResolvedPage, bool) {
	return f.resolve(name, path)
}

func (f *fakePluginPages) PluginNav(name string) (plugin_system.PluginNav, bool) {
	if f.nav == nil {
		return plugin_system.PluginNav{}, false
	}
	return f.nav(name)
}

func (f *fakePluginPages) HandlePage(_ context.Context, name, path string, _ plugin_system.PageContext) (string, error) {
	f.handled = append(f.handled, path)
	return f.handle(name, path)
}

func testNav() plugin_system.PluginNav {
	return plugin_system.PluginNav{
		Name: "demo", Label: "Demo", HomeURL: "/plugins/demo",
		Entries: []plugin_system.NavEntry{
			{Title: "Alpha", URL: "/plugins/demo/alpha", Path: "alpha"},
			{Title: "Beta", URL: "/plugins/demo/beta", Path: "beta"},
		},
	}
}

func breadcrumbEntries(ctx pongo2.Context) []template_entities.Entry {
	bc := ctx["breadcrumb"].(pongo2.Context)
	return bc["Entries"].([]template_entities.Entry)
}

func provide(pm PluginPages, path string) pongo2.Context {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	return PluginPageContextProvider(pm)(req)
}

func TestPluginPageProvider_ListedPage(t *testing.T) {
	nav := testNav()
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: plugin_system.PageKindPage, Path: path, Title: "Alpha", Description: "First", Nav: nav, Current: 0, HideSidebar: true}, true
		},
		handle: func(string, string) (string, error) { return "<p>hi</p>", nil },
	}
	ctx := provide(pm, "/plugins/demo/alpha")
	if ctx["pageTitle"] != "Alpha · Demo" || ctx["headingTitle"] != "Alpha" || ctx["pluginPageDescription"] != "First" {
		t.Fatalf("titles: %v %v %v", ctx["pageTitle"], ctx["headingTitle"], ctx["pluginPageDescription"])
	}
	if ctx["pluginContent"] != "<p>hi</p>" || ctx["hideSidebar"] != true {
		t.Fatalf("content/hideSidebar: %v %v", ctx["pluginContent"], ctx["hideSidebar"])
	}
	if _, has := ctx["_statusCode"]; has {
		t.Fatal("a found page must not set a status code")
	}
	crumbs := breadcrumbEntries(ctx)
	if len(crumbs) != 3 || crumbs[0].Name != "Plugins" || crumbs[1].Name != "Demo" || crumbs[2].Name != "Alpha" || crumbs[2].Url != "/plugins/demo/alpha" {
		t.Fatalf("breadcrumb = %+v", crumbs)
	}
	view := ctx["pluginNav"].(pongo2.Context)
	entries := view["Entries"].([]PluginNavEntryView)
	if !entries[0].Current || entries[1].Current || view["ShowStrip"] != true {
		t.Fatalf("pluginNav = %+v", view)
	}
}

func TestPluginPageProvider_ContextPageCrumbsThroughParent(t *testing.T) {
	nav := testNav()
	parent := nav.Entries[0]
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: plugin_system.PageKindContext, Path: path, Title: "Item", Nav: nav, Current: 0, Parent: &parent}, true
		},
		handle: func(string, string) (string, error) { return "x", nil },
	}
	crumbs := breadcrumbEntries(provide(pm, "/plugins/demo/item?id=3"))
	if len(crumbs) != 4 || crumbs[2].Name != "Alpha" || crumbs[2].Url != "/plugins/demo/alpha" || crumbs[3].Name != "Item" {
		t.Fatalf("breadcrumb = %+v", crumbs)
	}
}

func TestPluginPageProvider_HomeAndIndex(t *testing.T) {
	nav := testNav()
	var kind plugin_system.PageKind
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: kind, Path: path, Title: "Demo", Nav: nav, Current: -1}, true
		},
		handle: func(string, string) (string, error) { return "<p>index</p>", nil },
	}

	kind = plugin_system.PageKindHome
	for _, p := range []string{"/plugins/demo", "/plugins/demo/"} {
		ctx := provide(pm, p)
		if ctx["pluginHome"] == nil || ctx["pageTitle"] != "Demo" {
			t.Fatalf("%s: home = %v title = %v", p, ctx["pluginHome"], ctx["pageTitle"])
		}
		if len(pm.handled) != 0 {
			t.Fatal("the generated home must not run a plugin handler")
		}
		if got := breadcrumbEntries(ctx); len(got) != 2 || got[1].Name != "Demo" {
			t.Fatalf("home breadcrumb = %+v", got)
		}
	}

	kind = plugin_system.PageKindIndex
	ctx := provide(pm, "/plugins/demo")
	if ctx["pluginHome"] != nil || ctx["pluginContent"] != "<p>index</p>" {
		t.Fatalf("index: %v %v", ctx["pluginHome"], ctx["pluginContent"])
	}
	if len(pm.handled) != 1 || pm.handled[0] != "index" {
		t.Fatalf("index page must be run as \"index\", ran %v", pm.handled)
	}
	if got := breadcrumbEntries(ctx); len(got) != 2 {
		t.Fatalf("index at the home path shares the home breadcrumb, got %+v", got)
	}
}

func TestPluginPageProvider_NotFound(t *testing.T) {
	nav := testNav()
	pm := &fakePluginPages{
		resolve: func(string, string) (plugin_system.ResolvedPage, bool) { return plugin_system.ResolvedPage{}, false },
		nav: func(name string) (plugin_system.PluginNav, bool) {
			if name == "demo" {
				return nav, true
			}
			return plugin_system.PluginNav{}, false
		},
		handle: func(string, string) (string, error) { t.Fatal("handler ran for a missing page"); return "", nil },
	}
	known := provide(pm, "/plugins/demo/nope")
	if known["_statusCode"] != http.StatusNotFound || known["_statusKeepsPage"] != true ||
		known["pluginError"] != "Page not found" || known["headingTitle"] != "Page not found" {
		t.Fatalf("known plugin: %v", known)
	}
	if got := breadcrumbEntries(known); len(got) != 2 || got[0].Name != "Plugins" || got[1].Name != "Demo" {
		t.Fatalf("breadcrumb = %+v", got)
	}
	if known["pluginNotFound"].(pongo2.Context)["KnownPlugin"] != true || known["pluginNav"] == nil {
		t.Fatalf("not-found data: %v", known["pluginNotFound"])
	}

	unknown := provide(pm, "/plugins/ghost/anything")
	if unknown["_statusCode"] != http.StatusNotFound || unknown["pluginNav"] != nil ||
		unknown["pluginNotFound"].(pongo2.Context)["KnownPlugin"] != false {
		t.Fatalf("unknown plugin: %v", unknown)
	}
	if got := breadcrumbEntries(unknown); len(got) != 1 || got[0].Name != "Plugins" {
		t.Fatalf("breadcrumb = %+v", got)
	}

	// The bare prefix has an empty plugin name and must not panic or resolve.
	if empty := provide(pm, "/plugins/"); empty["_statusCode"] != http.StatusNotFound {
		t.Fatalf("/plugins/ = %v", empty["_statusCode"])
	}
}

// The plugin is disabled after the snapshot resolved the page: the handler
// reports the page gone, and the answer is a 404 inside the chrome with none of
// the stale page's state left behind.
func TestPluginPageProvider_VanishesAfterSnapshot(t *testing.T) {
	nav := testNav()
	enabled := true
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: plugin_system.PageKindPage, Path: path, Title: "Alpha", Description: "d", Nav: nav, Current: 0, HideSidebar: true}, true
		},
		nav: func(string) (plugin_system.PluginNav, bool) { return nav, enabled },
		handle: func(string, string) (string, error) {
			enabled = false // the disable lands between the snapshot and the run
			return "", plugin_system.ErrPageGone
		},
	}
	ctx := provide(pm, "/plugins/demo/alpha")
	if ctx["_statusCode"] != http.StatusNotFound || ctx["_statusKeepsPage"] != true || ctx["pluginError"] != "Page not found" {
		t.Fatalf("vanished page: %v", ctx)
	}
	if ctx["pluginContent"] != nil || ctx["hideSidebar"] != nil || ctx["pluginPageDescription"] != nil || ctx["pluginNav"] != nil {
		t.Fatalf("stale state survived: %v", ctx)
	}
	if ctx["pluginNotFound"].(pongo2.Context)["KnownPlugin"] != false {
		t.Fatalf("the plugin is gone, so the page must not claim it is known: %v", ctx["pluginNotFound"])
	}
}

func TestPluginPageProvider_IndexGoneAfterSnapshotIsNotAMixedRender(t *testing.T) {
	nav := testNav()
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: plugin_system.PageKindIndex, Path: path, Title: "Start", Nav: nav, Current: -1}, true
		},
		nav:    func(string) (plugin_system.PluginNav, bool) { return nav, true },
		handle: func(string, string) (string, error) { return "", plugin_system.ErrPageGone },
	}
	ctx := provide(pm, "/plugins/demo")
	if ctx["_statusCode"] != http.StatusNotFound || ctx["pluginHome"] != nil {
		t.Fatalf("an index that vanished must 404, not fall back to the home: %v", ctx)
	}
}

func TestPluginPageProvider_HandlerErrorKeepsTheChrome(t *testing.T) {
	nav := testNav()
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: plugin_system.PageKindPage, Path: path, Title: "Alpha", Nav: nav, Current: 0}, true
		},
		handle: func(string, string) (string, error) { return "", context.DeadlineExceeded },
	}
	ctx := provide(pm, "/plugins/demo/alpha")
	if _, has := ctx["_statusCode"]; has || ctx["pluginError"] != context.DeadlineExceeded.Error() || ctx["pageTitle"] != "Alpha · Demo" {
		t.Fatalf("handler error: %v", ctx)
	}
}

func TestPluginPageProvider_HomeCardsExcludeDocs(t *testing.T) {
	nav := testNav()
	nav.HasDocs = true
	nav.Entries = append(nav.Entries, plugin_system.NavEntry{Title: "Documentation", URL: "/plugins/demo/docs", Path: "docs", IsDocs: true})
	pm := &fakePluginPages{
		resolve: func(name, path string) (plugin_system.ResolvedPage, bool) {
			return plugin_system.ResolvedPage{Kind: plugin_system.PageKindHome, Path: path, Title: "Demo", Nav: nav, Current: -1}, true
		},
	}
	home := provide(pm, "/plugins/demo")["pluginHome"].(pongo2.Context)
	cards := home["Entries"].([]PluginNavEntryView)
	if len(cards) != 2 || cards[0].Title != "Alpha" || cards[1].Title != "Beta" {
		t.Fatalf("home cards = %+v", cards)
	}
	if home["HasDocs"] != true || home["DocsURL"] != "/plugins/demo/docs" {
		t.Fatalf("the Documentation section must remain: %v", home)
	}
}
