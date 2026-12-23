package api_handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/plugin_system"
	"mahresources/server/http_utils"
	"mahresources/shortcodes"
)

// shortcodeDocAttrResponse is the JSON shape of one documented attribute.
type shortcodeDocAttrResponse struct {
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"`
	Required    bool     `json:"required"`
	Default     string   `json:"default,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	Wildcard    bool     `json:"wildcard,omitempty"`
	// ValueModeEnum is the closed set when the shortcode has value= ([mrql]'s
	// format then takes the value formats, not the layouts).
	ValueModeEnum []string `json:"valueModeEnum,omitempty"`
}

// shortcodeDocExampleResponse is the JSON shape of one usage example.
type shortcodeDocExampleResponse struct {
	Title string `json:"title,omitempty"`
	Code  string `json:"code"`
	Notes string `json:"notes,omitempty"`
}

// shortcodeDocResponse is one entry in the /v1/shortcodes/docs response: a
// built-in or plugin shortcode described uniformly for the editor tooling.
type shortcodeDocResponse struct {
	Name        string                        `json:"name"`   // "meta" or "plugin:foo:badge"
	Syntax      string                        `json:"syntax"` // one-line usage hint
	Description string                        `json:"description"`
	IsBlock     string                        `json:"isBlock"` // "no" | "optional" | "required"
	Source      string                        `json:"source"`  // "builtin" | "plugin"
	Attrs       []shortcodeDocAttrResponse    `json:"attrs"`
	Examples    []shortcodeDocExampleResponse `json:"examples"`
}

// GetShortcodeDocsHandler handles GET /v1/shortcodes/docs — a machine-readable
// catalogue of the built-in shortcodes plus every shortcode registered by
// an enabled plugin. It powers editor lint, autocomplete, and hover docs.
func GetShortcodeDocsHandler(ctx ShortcodeDocsContext) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		docs := make([]shortcodeDocResponse, 0, 8)

		for _, d := range shortcodes.BuiltinDocs() {
			docs = append(docs, shortcodeDocResponse{
				Name:        d.Name,
				Syntax:      d.Syntax,
				Description: d.Description,
				IsBlock:     string(d.IsBlock),
				Source:      "builtin",
				Attrs:       convertBuiltinAttrs(d.Attrs),
				Examples:    convertBuiltinExamples(d.Examples),
			})
		}

		if pm := ctx.PluginManager(); pm != nil {
			access := auth.PluginAccessFor(request.Context(), ctx.PluginAllowsScopedPrincipals)
			for _, sc := range offeredShortcodeDocs(access, pm.AllShortcodeDocs()) {
				docs = append(docs, shortcodeDocResponse{
					Name:        sc.FullName,
					Syntax:      pluginShortcodeSyntax(sc),
					Description: sc.Description,
					// Plugin shortcodes declare no block capability; the render
					// context carries is_block, so both forms are accepted.
					IsBlock:  string(shortcodes.BlockOptional),
					Source:   "plugin",
					Attrs:    convertPluginAttrs(sc.Attrs),
					Examples: convertPluginExamples(sc.Examples),
				})
			}
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(docs)
	}
}

func convertBuiltinAttrs(attrs []shortcodes.DocAttr) []shortcodeDocAttrResponse {
	out := make([]shortcodeDocAttrResponse, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, shortcodeDocAttrResponse{
			Name:          a.Name,
			Type:          a.Type,
			Required:      a.Required,
			Default:       a.Default,
			Description:   a.Description,
			Enum:          a.Enum,
			Wildcard:      a.Wildcard,
			ValueModeEnum: a.ValueModeEnum,
		})
	}
	return out
}

func convertBuiltinExamples(examples []shortcodes.DocExample) []shortcodeDocExampleResponse {
	out := make([]shortcodeDocExampleResponse, 0, len(examples))
	for _, e := range examples {
		out = append(out, shortcodeDocExampleResponse{Title: e.Title, Code: e.Code, Notes: e.Notes})
	}
	return out
}

func convertPluginAttrs(attrs []plugin_system.ShortcodeDocAttr) []shortcodeDocAttrResponse {
	out := make([]shortcodeDocAttrResponse, 0, len(attrs))
	for _, a := range attrs {
		out = append(out, shortcodeDocAttrResponse{
			Name:        a.Name,
			Type:        a.Type,
			Required:    a.Required,
			Default:     a.Default,
			Description: a.Description,
		})
	}
	return out
}

func convertPluginExamples(examples []plugin_system.ShortcodeDocExample) []shortcodeDocExampleResponse {
	out := make([]shortcodeDocExampleResponse, 0, len(examples))
	for _, e := range examples {
		out = append(out, shortcodeDocExampleResponse{Title: e.Title, Code: e.Code, Notes: e.Notes})
	}
	return out
}

type shortcodeLintRequest struct {
	Content string `json:"content" schema:"content"`
	// Mode is the editor's language for this slot ("html", "css", "json"). A
	// CustomCSS slot is a stylesheet with no <style> wrapper of its own, so
	// nothing in its text says so and the linter has to be told.
	Mode string `json:"mode" schema:"mode"`
	// Slot is the template field the content is for ("CustomHeader"), if any.
	Slot string `json:"slot" schema:"slot"`
	// EntityType is what the template renders for: "group", "resource" or
	// "note". Without it a shortcode is not checked against that type.
	EntityType string `json:"entityType" schema:"entityType"`
}

type shortcodeLintResponse struct {
	Issues []shortcodes.LintIssue `json:"issues"`
}

// GetShortcodeLintHandler handles POST /v1/shortcodes/lint — pure-parse linting
// of shortcode markup. It never executes shortcodes, plugin code, or the DB;
// query attributes are checked by building their SQL without a connection. Listed in
// isReadViaPost so read-only principals may lint while authoring templates.
func GetShortcodeLintHandler(ctx ShortcodeLintContext) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var req shortcodeLintRequest
		if err := tryFillStructValuesFromRequest(&req, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}

		known := buildKnownShortcodes(ctx, auth.PluginAccessFor(request.Context(), ctx.PluginAllowsScopedPrincipals))
		issues := shortcodes.Lint(req.Content, shortcodes.LintOptions{
			Known:         known,
			ValidateMRQL:  templateMRQLValidator(ctx.MRQLStaticEnv()),
			PartialExists: partialExistsFn(ctx),
			TagExists:     tagExistsFn(ctx),
			SavedQuery:    savedQueryTextFn(ctx),
			ActionExists:  actionExistsFn(ctx.PluginManager(), auth.PluginActionAccessFor(request.Context(), ctx.PluginAllowsScopedPrincipals)),
			CSSMode:       strings.EqualFold(req.Mode, "css"),
			Carrier:       shortcodes.IsCarrierSlot(req.Slot),
			PublicShare:   shortcodes.IsShareSlot(req.Slot),
			EntityType:    req.EntityType,
		})
		if issues == nil {
			issues = []shortcodes.LintIssue{}
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(shortcodeLintResponse{Issues: issues})
	}
}

// templateMRQLValidator is the lint seam every template surface shares: the
// editor gutter, the preview and generation. It gives a query the verdict
// rendering would, without a database (application_context.CheckTemplateMRQL).
func templateMRQLValidator(env application_context.MRQLStaticEnv) func(string, shortcodes.MRQLCheckOptions) error {
	return func(query string, opts shortcodes.MRQLCheckOptions) error {
		return application_context.CheckTemplateMRQL(query, opts, env)
	}
}

// buildKnownShortcodes assembles the linter catalogue from the built-in registry
// plus every enabled plugin shortcode. A plugin shortcode is treated as
// "documented" (attribute checks enabled) only when it declares attributes.
//
// The catalogue is filtered by the request's reach predicate: lint verdicts on a
// plugin the caller cannot reach would otherwise confirm it exists.
func buildKnownShortcodes(ctx PluginManagerProvider, access auth.PluginAccess) shortcodes.KnownShortcodes {
	pm := ctx.PluginManager()
	if pm == nil {
		return buildKnownShortcodesFromPluginDocs(nil)
	}
	return buildKnownShortcodesFromPluginDocs(offeredShortcodeDocs(access, pm.AuthoringSnapshot().Shortcodes))
}

// buildKnownShortcodesFromPluginDocs derives lint rules from an already
// captured plugin catalogue. Template generation uses this form so the model's
// prompt and the result linter see the same request-time plugin state.
func buildKnownShortcodesFromPluginDocs(docs []plugin_system.PluginShortcodeInfo) shortcodes.KnownShortcodes {
	known := shortcodes.KnownFromBuiltins()
	for _, sc := range docs {
		attrs := make(map[string]shortcodes.DocAttr, len(sc.Attrs))
		for _, a := range sc.Attrs {
			attrs[a.Name] = shortcodes.DocAttr{
				Name:        a.Name,
				Type:        a.Type,
				Required:    a.Required,
				Default:     a.Default,
				Description: a.Description,
			}
		}
		known[sc.FullName] = shortcodes.KnownShortcode{
			Name:       sc.FullName,
			Block:      shortcodes.BlockOptional,
			Attrs:      attrs,
			Documented: len(sc.Attrs) > 0,
		}
	}
	return known
}

// offeredShortcodeDocs keeps the shortcodes of plugins the caller may reach, the
// one filter the docs endpoint and the lint catalogue share.
func offeredShortcodeDocs(access auth.PluginAccess, docs []plugin_system.PluginShortcodeInfo) []plugin_system.PluginShortcodeInfo {
	offered := make([]plugin_system.PluginShortcodeInfo, 0, len(docs))
	for _, sc := range docs {
		if access(sc.PluginName) {
			offered = append(offered, sc)
		}
	}
	return offered
}

// pluginShortcodeSyntax builds a one-line usage hint, marking required attrs.
func pluginShortcodeSyntax(sc plugin_system.PluginShortcodeInfo) string {
	syntax := "[" + sc.FullName
	for _, a := range sc.Attrs {
		if a.Required {
			syntax += fmt.Sprintf(` %s="…"`, a.Name)
		}
	}
	return syntax + "]"
}

// partialExistsFn is the resolver the linter uses to flag a [partial] reference
// that names nothing (finding 155). It reads by name only: no partial content is
// loaded and nothing is rendered, so it stays inside what a read-only principal
// linting a template is already allowed to do. Lint memoizes the callback, so a
// template referencing one partial repeatedly asks once.
//
// A lookup error is treated as "exists", because reporting a partial as missing
// because a query failed would be worse than reporting nothing.
func partialExistsFn(ctx partialNameResolver) func(string) bool {
	return func(name string) bool {
		partial, err := ctx.GetTemplatePartialByName(name)
		return err == nil && partial != nil
	}
}

// tagExistsFn is the resolver the linter uses to flag a [conditional tag=] no
// entity can match. Tags are visible to every reader. Like a partial, a tag
// whose lookup failed counts as existing.
func tagExistsFn(ctx tagNameResolver) func(string) bool {
	return func(name string) bool {
		exists, err := ctx.TagNameExists(name)
		return err != nil || exists
	}
}

// savedQueryTextFn reads the text of the saved queries a template names, once
// per name. A name that cannot be read has no text, so lint says nothing.
func savedQueryTextFn(ctx savedQueryNameReader) func(string) (string, bool) {
	seen := map[string]string{}
	return func(name string) (string, bool) {
		text, ok := seen[name]
		if !ok {
			if saved, err := ctx.GetSavedMRQLQueryByName(name); err == nil && saved != nil {
				text = saved.Query
			}
			seen[name] = text
		}
		return text, text != ""
	}
}

// actionExistsFn is the resolver the linter uses to flag an [action] that would
// render nothing for this caller: the plugin is not one they may run actions of
// (access is auth.PluginActionAccessFor, the run endpoint's rule), or it has no
// such action. Both answer false, so lint says the same thing for "missing" and
// "not yours" and cannot be used to enumerate plugins. With no plugin manager
// every [action] renders nothing, so every one is reported. It runs no plugin
// code and reads no database: FindAction is an in-memory lookup.
func actionExistsFn(pm *plugin_system.PluginManager, access auth.PluginAccess) func(plugin, name string) bool {
	return func(plugin, name string) bool {
		if pm == nil || !access(plugin) {
			return false
		}
		_, _, err := pm.FindAction(plugin, name)
		return err == nil
	}
}

// partialNameResolver is the one method partialExistsFn needs. Spelled locally
// rather than reusing template_filters.PartialResolverContext so this file does
// not depend on the render layer for a name lookup.
type partialNameResolver interface {
	GetTemplatePartialByName(name string) (*models.TemplatePartial, error)
}

// tagNameResolver is the one method tagExistsFn needs.
type tagNameResolver interface {
	TagNameExists(name string) (bool, error)
}
