package server

import (
	"net/http"
	"strings"

	"github.com/flosch/pongo2/v8"
	"mahresources/auth"
	"mahresources/plugin_system"
	"mahresources/server/http_utils"
)

// pluginNavFilterThreshold is the entry count above which the Plugins panel
// offers a filter field. It counts the caller's own entries, after the access
// filter, so a guest with two plugins opened never sees a filter for pages it
// cannot reach.
const pluginNavFilterThreshold = 12

// pluginNavMenu is what the nav bar's Plugins section renders from.
type pluginNavMenu struct {
	Groups     []plugin_system.PluginNav
	Active     bool
	EntryCount int
	ShowFilter bool
}

// pluginNavSource is the slice of the plugin manager the nav needs. A test
// double counts calls through it.
type pluginNavSource interface {
	AllPluginNav() []plugin_system.PluginNav
}

// offeredPluginNav keeps the navigation groups of the plugins the caller may
// reach. It is the single access filter for every plugin navigation surface
// (the dropdown, the mobile panel and the /plugins directory): the rule is
// per plugin, keyed by name, and any per-page rule belongs here too. A nil
// access function offers nothing.
func offeredPluginNav(access auth.PluginAccess, groups []plugin_system.PluginNav) []plugin_system.PluginNav {
	offered := make([]plugin_system.PluginNav, 0, len(groups))
	if access == nil {
		return offered
	}
	for _, g := range groups {
		if access(g.Name) {
			offered = append(offered, g)
		}
	}
	return offered
}

// withoutDocsEntries drops the generated Documentation entry from every group
// and then the groups left with nothing. Documentation is reference material,
// reached from the strip and the plugin home, not a page a plugin lists, so the
// dropdown and its filter count leave it out. The exception is a Documentation
// entry a mah.menu link to "docs" listed (MenuListed): the author listed it,
// so it stays. The input is not modified.
func withoutDocsEntries(groups []plugin_system.PluginNav) []plugin_system.PluginNav {
	out := make([]plugin_system.PluginNav, 0, len(groups))
	for _, g := range groups {
		entries := make([]plugin_system.NavEntry, 0, len(g.Entries))
		for _, e := range g.Entries {
			if !e.IsDocs || e.MenuListed {
				entries = append(entries, e)
			}
		}
		if len(entries) == 0 {
			continue
		}
		g.Entries = entries
		out = append(out, g)
	}
	return out
}

// pluginNavMenuContext builds the nav bar's plugin section for a request path.
func pluginNavMenuContext(access auth.PluginAccess, src pluginNavSource, path string) pluginNavMenu {
	menu := pluginNavMenu{
		Groups: withoutDocsEntries(offeredPluginNav(access, src.AllPluginNav())),
		Active: path == "/plugins" || path == "/plugins.body" || strings.HasPrefix(path, "/plugins/"),
	}
	for _, g := range menu.Groups {
		menu.EntryCount += len(g.Entries)
	}
	menu.ShowFilter = menu.EntryCount > pluginNavFilterThreshold
	return menu
}

// setPluginNavMenu publishes pluginNavMenu on a template context. JSON
// responses discard the key, so the walk over every plugin is skipped for them.
func setPluginNavMenu(ctx pongo2.Context, r *http.Request, access auth.PluginAccess, src pluginNavSource) {
	if http_utils.TemplateRequestWantsJSON(r) {
		return
	}
	ctx["pluginNavMenu"] = pluginNavMenuContext(access, src, r.URL.Path)
}
