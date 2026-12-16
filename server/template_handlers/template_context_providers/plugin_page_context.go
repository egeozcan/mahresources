package template_context_providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/flosch/pongo2/v8"
	"mahresources/auth"
	"mahresources/plugin_system"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_entities"
)

// PluginPages is the part of the plugin manager the page provider reads. It is
// an interface so a test can change the world between the snapshot and the
// handler run, which a real manager makes hard to time.
type PluginPages interface {
	ResolvePluginPage(name, path string) (plugin_system.ResolvedPage, bool)
	PluginNav(name string) (plugin_system.PluginNav, bool)
	HandlePage(reqCtx context.Context, pluginName, path string, ctx plugin_system.PageContext) (string, error)
}

// PluginNavEntryView is one strip/home entry as the templates read it.
type PluginNavEntryView struct {
	Title       string
	Description string
	URL         string
	Path        string
	IsDocs      bool
	Current     bool
}

// pluginNavView is the template shape of a plugin's navigation, with the
// current entry marked.
func pluginNavView(nav plugin_system.PluginNav, current int) pongo2.Context {
	entries := make([]PluginNavEntryView, len(nav.Entries))
	for i, e := range nav.Entries {
		entries[i] = PluginNavEntryView{
			Title: e.Title, Description: e.Description, URL: e.URL, Path: e.Path,
			IsDocs: e.IsDocs, Current: i == current,
		}
	}
	return pongo2.Context{
		"Name":        nav.Name,
		"Label":       nav.Label,
		"Description": nav.Description,
		"Version":     nav.Version,
		"HomeURL":     nav.HomeURL,
		"Entries":     entries,
		"HasDocs":     nav.HasDocs,
		"Current":     current,
		"ShowStrip":   len(entries) >= 2,
	}
}

// homeCardEntries leaves the Documentation entry out of the home's cards: the
// home shows it once, as its own "Documentation" section.
func homeCardEntries(entries []PluginNavEntryView) []PluginNavEntryView {
	cards := make([]PluginNavEntryView, 0, len(entries))
	for _, e := range entries {
		if !e.IsDocs {
			cards = append(cards, e)
		}
	}
	return cards
}

// pluginHomeCrumb is the plugin's crumb: a link to its home, or plain text
// (an empty Url) when the plugin has no home and the link would 404.
func pluginHomeCrumb(nav plugin_system.PluginNav) template_entities.Entry {
	if !nav.HasHome() {
		return template_entities.Entry{Name: nav.Label}
	}
	return template_entities.Entry{Name: nav.Label, Url: nav.HomeURL}
}

func pluginBreadcrumb(entries ...template_entities.Entry) pongo2.Context {
	return pongo2.Context{"HomeName": "Home", "HomeUrl": "/", "Entries": entries}
}

// setPluginNotFound turns ctx into the not-found page of a plugin (nav may be
// nil when the plugin itself is unknown or disabled).
func setPluginNotFound(ctx pongo2.Context, name, path string, nav *plugin_system.PluginNav) {
	ctx["_statusCode"] = http.StatusNotFound
	ctx["_statusKeepsPage"] = true
	ctx["pluginError"] = "Page not found"
	ctx["headingTitle"] = "Page not found"
	crumbs := []template_entities.Entry{{Name: "Plugins", Url: "/plugins"}}
	notFound := pongo2.Context{"Name": name, "Path": path, "KnownPlugin": nav != nil}
	if nav != nil {
		ctx["pageTitle"] = "Page not found \u00b7 " + nav.Label
		crumbs = append(crumbs, pluginHomeCrumb(*nav))
		ctx["pluginNav"] = pluginNavView(*nav, -1)
		notFound["Label"] = nav.Label
		notFound["Entries"] = pluginNavView(*nav, -1)["Entries"]
	} else {
		ctx["pageTitle"] = "Page not found"
	}
	ctx["pluginNotFound"] = notFound
	ctx["breadcrumb"] = pluginBreadcrumb(crumbs...)
}

func PluginPageContextProvider(pm PluginPages) func(request *http.Request) pongo2.Context {
	return func(request *http.Request) pongo2.Context {
		ctx := StaticTemplateCtx(request)

		// Parse /plugins/{pluginName}/{path...} from URL
		path := strings.TrimPrefix(request.URL.Path, "/plugins/")
		parts := strings.SplitN(path, "/", 2)

		pluginName := ""
		pagePath := ""
		if len(parts) >= 1 {
			pluginName = parts[0]
		}
		if len(parts) >= 2 {
			pagePath = parts[1]
		}

		// One snapshot decides what this request is. Everything below,
		// including whether /plugins/<name> is the registered index page or
		// the generated home, follows from it.
		res, ok := pm.ResolvePluginPage(pluginName, pagePath)
		if !ok {
			var navPtr *plugin_system.PluginNav
			if nav, known := pm.PluginNav(pluginName); known {
				navPtr = &nav
			}
			setPluginNotFound(ctx, pluginName, pagePath, navPtr)
			return ctx
		}

		nav := res.Nav
		ctx["pluginNav"] = pluginNavView(nav, res.Current)
		ctx["pluginPageDescription"] = res.Description
		ctx["headingTitle"] = res.Title
		if res.Kind == plugin_system.PageKindHome {
			ctx["pageTitle"] = nav.Label
		} else {
			ctx["pageTitle"] = res.Title + " \u00b7 " + nav.Label
		}
		if res.HideSidebar {
			ctx["hideSidebar"] = true
		}

		crumbs := []template_entities.Entry{{Name: "Plugins", Url: "/plugins"}, pluginHomeCrumb(nav)}
		switch {
		case res.Kind == plugin_system.PageKindHome || (res.Kind == plugin_system.PageKindIndex && pagePath == ""):
			// The label is the current crumb: this page is the plugin's home.
		default:
			if res.Parent != nil {
				crumbs = append(crumbs, template_entities.Entry{Name: res.Parent.Title, Url: res.Parent.URL})
			}
			crumbs = append(crumbs, template_entities.Entry{Name: res.Title, Url: request.URL.Path})
		}
		ctx["breadcrumb"] = pluginBreadcrumb(crumbs...)

		if res.Kind == plugin_system.PageKindHome {
			ctx["pluginHome"] = pongo2.Context{
				"Label":       nav.Label,
				"Description": nav.Description,
				"Version":     nav.Version,
				"Entries":     homeCardEntries(pluginNavView(nav, -1)["Entries"].([]PluginNavEntryView)),
				"HasDocs":     nav.HasDocs,
				"DocsURL":     nav.HomeURL + "/docs",
			}
			return ctx
		}

		handlerPath := pagePath
		if res.Kind == plugin_system.PageKindIndex {
			handlerPath = "index"
		}

		// Build query map
		queryMap := make(map[string]any)
		for k, v := range request.URL.Query() {
			if len(v) == 1 {
				queryMap[k] = v[0]
			} else {
				items := make([]any, len(v))
				for i, val := range v {
					items[i] = val
				}
				queryMap[k] = items
			}
		}

		// Build headers map (array when multiple values, like query params),
		// minus the ones that authenticate the caller — a plugin page receives
		// whatever the browser sent, and the session cookie is enough to call
		// this server's own API as that user. See
		// plugin_system.SafeRequestHeaders.
		headerMap := plugin_system.SafeRequestHeaders(request.Header)

		// Read body for POST requests (limited to 50MB)
		var body string
		paramsMap := make(map[string]any)
		if request.Method == http.MethodPost && request.Body != nil {
			const maxBodySize = 50 << 20 // 50MB
			limited := io.LimitReader(request.Body, maxBodySize)
			bodyBytes, err := io.ReadAll(limited)
			if err == nil {
				body = string(bodyBytes)
				// Parse URL-encoded form data into params
				ct := request.Header.Get("Content-Type")
				if http_utils.MayBeURLEncodedForm(ct) {
					body = plugin_system.StripCredentialFormFields(body)
				}
				if http_utils.IsURLEncodedForm(ct) || (ct == "" && len(bodyBytes) > 0) {
					// The plugin never sees the session's CSRF token, whichever
					// way the request authenticated.
					// Params come from the original bytes, so Go's field-count
					// limit applies to the form as sent; the credential pairs
					// are dropped from the parsed map (StripCredentialParams
					// below) and from the raw body separately.
					formValues, parseErr := url.ParseQuery(string(bodyBytes))
					if !http_utils.MayBeURLEncodedForm(ct) {
						body = plugin_system.StripCredentialFormFields(body)
					}
					if parseErr == nil {
						for k, v := range formValues {
							if len(v) == 1 {
								paramsMap[k] = v[0]
							} else {
								items := make([]any, len(v))
								for i, val := range v {
									items[i] = val
								}
								paramsMap[k] = items
							}
						}
					}
				}
			}
		}

		pageCtx := plugin_system.PageContext{
			Path:      plugin_system.RedactedRequestURL(request.URL),
			Method:    request.Method,
			Query:     plugin_system.StripCredentialParams(queryMap),
			Params:    plugin_system.StripCredentialParams(paramsMap),
			Headers:   headerMap,
			Body:      plugin_system.RedactCredentialBody(request.Header.Get("Content-Type"), body),
			Principal: auth.DescribeContext(request.Context()),
		}

		// The request context, so an abandoned page render stops instead of
		// holding this plugin's VM lock for the full 30s, and so identical MRQL
		// queries within the page collapse to one execution.
		html, err := pm.HandlePage(plugin_system.WithMRQLCache(request.Context()), pluginName, handlerPath, pageCtx)
		switch {
		case errors.Is(err, plugin_system.ErrPageGone):
			// Disabled, reloaded or replaced between the snapshot and now.
			var navPtr *plugin_system.PluginNav
			if cur, known := pm.PluginNav(pluginName); known {
				navPtr = &cur
			}
			delete(ctx, "hideSidebar")
			delete(ctx, "pluginPageDescription")
			setPluginNotFound(ctx, pluginName, pagePath, navPtr)
			if navPtr == nil {
				delete(ctx, "pluginNav")
			}
		case err != nil:
			ctx["pluginError"] = err.Error()
		default:
			ctx["pluginContent"] = html
		}

		return ctx
	}
}
