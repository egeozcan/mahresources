package server

import (
	"net/http"

	"github.com/flosch/pongo2/v4"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/server/template_handlers/template_context_providers"
	"mahresources/server/template_handlers/template_entities"
)

// pluginDirectoryEntry and pluginDirectoryGroup are the /plugins.json shape:
// [{name, label, description, homeUrl, entries: [{title, description, url}]}].
type pluginDirectoryEntry struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
}

type pluginDirectoryGroup struct {
	Name        string                 `json:"name"`
	Label       string                 `json:"label"`
	Description string                 `json:"description"`
	HomeURL     string                 `json:"homeUrl"`
	Entries     []pluginDirectoryEntry `json:"entries"`
}

// pluginDirectoryContextProvider builds the /plugins page: every reachable
// enabled plugin that has pages or documentation. It reads through
// offeredPluginNav, the same filter as the nav bar, so the directory and the
// dropdown cannot disagree about what a caller may reach.
func pluginDirectoryContextProvider(appContext *application_context.MahresourcesContext, src pluginNavSource) func(*http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		ctx := template_context_providers.StaticTemplateCtx(request)
		access := auth.PluginAccessFor(request.Context(), appContext.PluginAllowsScopedPrincipals)

		groups := offeredPluginNav(access, src.AllPluginNav())
		directory := make([]pluginDirectoryGroup, 0, len(groups))
		for _, g := range groups {
			entries := make([]pluginDirectoryEntry, len(g.Entries))
			for i, e := range g.Entries {
				entries[i] = pluginDirectoryEntry{Title: e.Title, Description: e.Description, URL: e.URL}
			}
			directory = append(directory, pluginDirectoryGroup{
				Name: g.Name, Label: g.Label, Description: g.Description, HomeURL: g.HomeURL, Entries: entries,
			})
		}

		ctx["pageTitle"] = "Plugins"
		ctx["breadcrumb"] = pongo2.Context{
			"HomeName": "Home",
			"HomeUrl":  "/",
			"Entries":  []template_entities.Entry{{Name: "Plugins", Url: "/plugins"}},
		}
		ctx["pluginDirectory"] = directory
		if auth.PrincipalFromContext(request.Context()).IsAdmin() {
			ctx["action"] = template_entities.Entry{Name: "Manage plugins", Url: "/plugins/manage"}
			ctx["pluginDirectoryCanManage"] = true
		}
		return ctx
	}
}
