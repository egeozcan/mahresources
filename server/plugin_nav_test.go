package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"mahresources/auth"
	"mahresources/plugin_system"
)

type countingNavSource struct {
	calls  int
	groups []plugin_system.PluginNav
}

func (c *countingNavSource) AllPluginNav() []plugin_system.PluginNav {
	c.calls++
	return c.groups
}

func navGroup(name string, entries int) plugin_system.PluginNav {
	g := plugin_system.PluginNav{Name: name, Label: name}
	for i := 0; i < entries; i++ {
		g.Entries = append(g.Entries, plugin_system.NavEntry{Title: fmt.Sprintf("e%d", i), URL: fmt.Sprintf("/plugins/%s/e%d", name, i)})
	}
	return g
}

func TestOfferedPluginNav_FiltersByPluginName(t *testing.T) {
	groups := []plugin_system.PluginNav{navGroup("open", 1), navGroup("shut", 2), navGroup("also-open", 1)}
	access := func(name string) bool { return name != "shut" }
	got := offeredPluginNav(access, groups)
	if len(got) != 2 || got[0].Name != "open" || got[1].Name != "also-open" {
		t.Fatalf("offered = %+v", got)
	}
	if len(groups) != 3 {
		t.Fatal("the input slice must not be modified")
	}
}

func TestOfferedPluginNav_NilPrincipalAndNilAccessOfferNothing(t *testing.T) {
	groups := []plugin_system.PluginNav{navGroup("a", 1)}
	if got := offeredPluginNav(auth.PluginAccessFor(context.Background(), nil), groups); len(got) != 0 {
		t.Fatalf("a request with no principal was offered %+v", got)
	}
	if got := offeredPluginNav(nil, groups); len(got) != 0 {
		t.Fatalf("a nil access function was offered %+v", got)
	}
}

func TestPluginNavMenuContext(t *testing.T) {
	all := func(string) bool { return true }
	src := &countingNavSource{groups: []plugin_system.PluginNav{navGroup("a", 7), navGroup("b", 5)}}

	m := pluginNavMenuContext(all, src, "/notes")
	if m.EntryCount != 12 || m.ShowFilter || m.Active || len(m.Groups) != 2 {
		t.Fatalf("12 entries: %+v", m)
	}

	src.groups = append(src.groups, navGroup("c", 1))
	m = pluginNavMenuContext(all, src, "/plugins/a/e0")
	if m.EntryCount != 13 || !m.ShowFilter || !m.Active {
		t.Fatalf("13 entries: %+v", m)
	}

	// The filter counts the caller's own entries, after the access filter.
	m = pluginNavMenuContext(func(n string) bool { return n == "c" }, src, "/notes")
	if m.EntryCount != 1 || m.ShowFilter || len(m.Groups) != 1 {
		t.Fatalf("filtered: %+v", m)
	}

	for path, want := range map[string]bool{
		"/plugins": true, "/plugins.body": true, "/plugins/manage": true, "/plugins/x/y": true,
		"/pluginsx": false, "/notes": false, "/": false,
	} {
		if got := pluginNavMenuContext(all, src, path).Active; got != want {
			t.Errorf("Active(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestSetPluginNavMenu_SkipsTheWalkForJSON(t *testing.T) {
	all := func(string) bool { return true }
	for name, tc := range map[string]struct {
		path, accept string
		wantCalls    int
	}{
		"html page":          {"/notes", "text/html", 1},
		"no accept":          {"/notes", "", 1},
		"accept json":        {"/notes", "application/json", 0},
		"json suffix":        {"/notes.json", "", 0},
		"json among others":  {"/notes", "text/html, application/json", 0},
		"body fragment html": {"/notes.body", "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			src := &countingNavSource{groups: []plugin_system.PluginNav{navGroup("a", 1)}}
			ctx := map[string]any{}
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			setPluginNavMenu(ctx, req, all, src)
			if src.calls != tc.wantCalls {
				t.Fatalf("AllPluginNav called %d times, want %d", src.calls, tc.wantCalls)
			}
			if _, has := ctx["pluginNavMenu"]; has != (tc.wantCalls > 0) {
				t.Fatalf("pluginNavMenu present = %v", has)
			}
		})
	}
}

func TestPluginsDirectoryAuthorizationShape(t *testing.T) {
	for _, path := range []string{"/plugins", "/plugins.json", "/plugins.body"} {
		if got := requiredCapability(http.MethodGet, path); got != capRead {
			t.Errorf("requiredCapability(GET, %q) = %v, want capRead", path, got)
		}
	}
	if name, isPlugin := pluginCodePathName("/plugins"); name != "" || isPlugin {
		t.Errorf("pluginCodePathName(/plugins) = %q, %v; the directory is not plugin code", name, isPlugin)
	}
	if name, isPlugin := pluginCodePathName("/plugins/"); name != "" || !isPlugin {
		t.Errorf("pluginCodePathName(/plugins/) = %q, %v; unchanged: refused unless exempted", name, isPlugin)
	}
}

// Generated documentation is reference material, not a destination a plugin
// lists: the dropdown and its filter count leave it out.
func TestPluginNavMenuContext_LeavesDocsOutOfTheDropdown(t *testing.T) {
	all := func(string) bool { return true }
	withDocs := navGroup("a", 2)
	withDocs.Entries = append(withDocs.Entries, plugin_system.NavEntry{Title: "Documentation", URL: "/plugins/a/docs", IsDocs: true})
	docsOnly := plugin_system.PluginNav{Name: "docsonly", Label: "docsonly", HasDocs: true,
		Entries: []plugin_system.NavEntry{{Title: "Documentation", URL: "/plugins/docsonly/docs", IsDocs: true}}}
	src := &countingNavSource{groups: []plugin_system.PluginNav{withDocs, docsOnly}}

	m := pluginNavMenuContext(all, src, "/notes")
	if len(m.Groups) != 1 || m.Groups[0].Name != "a" || len(m.Groups[0].Entries) != 2 || m.EntryCount != 2 {
		t.Fatalf("docs leaked into the dropdown: %+v", m)
	}
	for _, e := range m.Groups[0].Entries {
		if e.IsDocs {
			t.Fatalf("docs entry in dropdown: %+v", e)
		}
	}
	if len(src.groups[0].Entries) != 3 {
		t.Fatal("the source groups must not be modified")
	}

	// 12 listed entries plus docs entries must not turn the filter on.
	big := navGroup("big", 12)
	big.Entries = append(big.Entries, plugin_system.NavEntry{Title: "Documentation", IsDocs: true})
	src = &countingNavSource{groups: []plugin_system.PluginNav{big}}
	if m := pluginNavMenuContext(all, src, "/notes"); m.EntryCount != 12 || m.ShowFilter {
		t.Fatalf("docs counted toward the filter: %+v", m)
	}
}

// A mah.menu link to "docs" was listed by the author, so the dropdown keeps it
// even though it is also the plugin's Documentation entry.
func TestPluginNavMenuContext_KeepsAMenuListedDocsLink(t *testing.T) {
	all := func(string) bool { return true }
	g := plugin_system.PluginNav{Name: "legacy", Label: "legacy", HasDocs: true,
		Entries: []plugin_system.NavEntry{{Title: "Docs", URL: "/plugins/legacy/docs", Path: "docs", IsDocs: true, MenuListed: true}}}
	m := pluginNavMenuContext(all, &countingNavSource{groups: []plugin_system.PluginNav{g}}, "/notes")
	if len(m.Groups) != 1 || len(m.Groups[0].Entries) != 1 || m.Groups[0].Entries[0].Title != "Docs" || m.EntryCount != 1 {
		t.Fatalf("the mah.menu docs link left the dropdown: %+v", m)
	}
}
