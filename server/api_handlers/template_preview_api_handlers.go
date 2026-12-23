package api_handlers

import (
	"context"
	"encoding/json"
	"errors"
	"mahresources/auth"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"mahresources/constants"
	"mahresources/models"
	"mahresources/server/http_utils"
	"mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

// previewMRQLLimitCap keeps preview snappy on large deployments by clamping the
// per-[mrql] result limit — a preview only needs a representative sample.
const previewMRQLLimitCap = 5

// previewUnreadableDates caps the notes about values a date condition could not
// read: a loop tests one per element.
const previewUnreadableDates = 5

type templatePreviewRequest struct {
	EntityID uint   `json:"entityId" schema:"entityId"`
	Content  string `json:"content" schema:"content"`
	CSS      string `json:"css" schema:"css"`
	// Slot names which Custom* field Content came from, and is the only thing
	// that says whether Content is markup or a stylesheet: with the CustomCSS
	// slot selected the editor sends that buffer as Content, and a stylesheet
	// carries no <style> wrapper of its own to say so. Empty is an older client;
	// Content is then linted as markup, which is what the endpoint always did,
	// and if it also arrived as CSS the stylesheet reading is reported
	// alongside rather than instead.
	Slot       string `json:"slot" schema:"slot"`
	CategoryID uint   `json:"categoryId" schema:"categoryId"` // optional: the category being edited, for a mismatch warning
	// Carrier previews the slot against the carrier (Category/ResourceCategory/
	// NoteType) itself rather than a member entity — used for the slots
	// shortcodes.IsCarrierSlot names, which render against the category, not a
	// group/resource/note.
	// CategoryID is then required and EntityID is ignored.
	Carrier bool `json:"carrier" schema:"carrier"`
	// Draft marks content nobody has read yet: a generated template under
	// review before Apply. No plugin renderer is wired for it, so a plugin
	// shortcode leaves the same "plugin unavailable" comment it leaves on any
	// surface without plugins, and no plugin code runs for unreviewed text.
	Draft bool `json:"draft" schema:"draft"`
}

type templatePreviewResponse struct {
	HTML string `json:"html"`
	CSS  string `json:"css"`
	// Entity is the carrier entity marshaled exactly like the display pages'
	// `{{ group|json }}` filter (plain json.Marshal of the model), so the
	// preview frame can recreate the `x-data="{ entity: ... }"` Alpine scope
	// those pages wrap the Custom* slots in.
	Entity json.RawMessage `json:"entity"`
	// Issues are the content buffer's, plus the whole-request notes (the
	// category mismatch, dates a condition could not read), which index nothing. CSSIssues are the css buffer's.
	// They are two lists because a LintIssue's Start/End are offsets, and one
	// list of offsets into two different buffers is not readable by anything
	// but the pane, which shows severity and message only.
	Issues    []shortcodes.LintIssue `json:"issues"`
	CSSIssues []shortcodes.LintIssue `json:"cssIssues"`
}

// Only the editor renders [inspect]. Its panel has no nested details and
// escapes all data. Keep it in the draft but omit it from the live slot check
// without executing user queries twice.
var inspectPanel = regexp.MustCompile(`(?s)<details class="inspect-shortcode">.*?</details>|<p class="inspect-shortcode__note">Further &#91;inspect].*?</p>`)

// GetPreviewTemplateHandler handles POST /v1/{category|resourceCategory|noteType}/previewTemplate.
// entityType selects the carrier ("group", "resource", or "note"). It renders a
// Custom* template slot against a real entity without saving, so authors get a
// live preview. Because it executes MRQL and plugin shortcodes it is mounted
// under the taxonomy/editor path prefixes (never in isReadViaPost), so it is
// gated at the same capability as saving the corresponding template.
func GetPreviewTemplateHandler(ctx TemplatePreviewContext, entityType string) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var req templatePreviewRequest
		if err := tryFillStructValuesFromRequest(&req, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		var entity any
		var entityCategoryID uint
		var err error
		if req.Carrier {
			if req.CategoryID == 0 {
				http_utils.HandleError(errors.New("categoryId is required to preview a template that renders against the category"), writer, request, http.StatusBadRequest)
				return
			}
			entity, err = loadPreviewCarrier(ctx, entityType, req.CategoryID)
		} else {
			if req.EntityID == 0 {
				http_utils.HandleError(errors.New("entityId is required to preview a template"), writer, request, http.StatusBadRequest)
				return
			}
			entity, entityCategoryID, err = loadPreviewEntity(ctx, entityType, req.EntityID)
		}
		if err != nil {
			http_utils.HandleError(err, writer, request, statusCodeForError(err, http.StatusNotFound))
			return
		}

		entity = auth.EntityForRender(request.Context(), entity)

		// A share slot is previewed as a visitor's page renders it: against the
		// blocks that page publishes, without queries, plugins or actions.
		shareSlot := shortcodes.IsShareSlot(req.Slot)
		rendered := entity
		if note, ok := entity.(*models.Note); ok && shareSlot {
			rendered = template_filters.SharedTemplateNote(note)
		}
		metaCtx := template_filters.BuildMetaContextForEntity(rendered, ctx)
		if metaCtx == nil {
			http_utils.HandleError(errors.New("could not build preview context for entity"), writer, request, http.StatusInternalServerError)
			return
		}
		metaCtx.Relations = template_filters.EntityRelations(ctx, metaCtx)

		// HTML and CSS share one MRQL cache, query budget, render-data cache,
		// and overall deadline.
		reqCtx, cancel := buildMRQLAPIRenderContext(request.Context(), ctx, false)
		defer cancel()
		reqCtx = template_filters.WithAdjacentResolverFor(reqCtx, ctx)

		renderer := previewPluginRenderer(reqCtx, ctx)
		if req.Draft {
			renderer = nil
		}
		executor := cappedQueryExecutor(template_filters.BuildQueryExecutor(ctx), previewMRQLLimitCap)

		// [inspect] renders its context panel here and nowhere else. This is the
		// only production setter of WithInspect: the preview routes are gated at
		// the capability that saves the template, so the reader is the author,
		// and the panel reads only what loadPreviewEntity and the scoped
		// executor already loaded. Every other surface leaves the flag unset and
		// [inspect] renders nothing there. Not for a stylesheet: the CustomCSS
		// slot sends its CSS as Content, and the css buffer is CSS, where a panel
		// is not something that can be shown.
		contentIsCSS := strings.HasSuffix(req.Slot, "CSS")
		cssCtx := shortcodes.WithinCSS(reqCtx)
		contentCtx := cssCtx
		if !contentIsCSS {
			contentCtx = shortcodes.WithInspect(reqCtx)
		}
		// A date the template's before, after or on cannot read makes the
		// condition false without a word on the page, so the author is told here.
		var unreadableDates []shortcodes.LintIssue
		observeDates := func(ctx context.Context) context.Context {
			return shortcodes.WithUnreadableDateObserver(ctx, func(message string) {
				issue := shortcodes.LintIssue{Severity: shortcodes.SeverityInfo, Message: message}
				if len(unreadableDates) < previewUnreadableDates && !slices.Contains(unreadableDates, issue) {
					unreadableDates = append(unreadableDates, issue)
				}
			})
		}
		render := func(ctx context.Context, source string) string {
			if shareSlot {
				// The error is the deadline passing, which leaves the pane empty.
				out, _ := template_filters.RenderShareSlot(ctx, source, *metaCtx)
				return out
			}
			return shortcodes.Process(ctx, source, *metaCtx, renderer, executor)
		}
		html := render(observeDates(contentCtx), req.Content)
		css := ""
		if req.CSS != "" {
			css = render(observeDates(cssCtx), req.CSS)
		}

		// Piggyback lint issues so the preview pane can show them without a second
		// call. The pane and the editor gutter (POST /v1/shortcodes/lint) read the
		// same buffers, so they have to reach the same verdict on them.
		lintOpts := shortcodes.LintOptions{
			Known:        buildKnownShortcodes(ctx, auth.PluginAccessFor(request.Context(), ctx.PluginAllowsScopedPrincipals)),
			ValidateMRQL: templateMRQLValidator(ctx.MRQLStaticEnv()),
			// Finding 155: the preview pane's issue list reports an unknown
			// [partial] too, so the diagnostic is there whether the author is
			// reading the editor gutter or the preview.
			PartialExists: partialExistsFn(ctx),
			TagExists:     tagExistsFn(ctx),
			SavedQuery:    savedQueryTextFn(ctx),
			ActionExists:  actionExistsFn(ctx.PluginManager(), auth.PluginActionAccessFor(request.Context(), ctx.PluginAllowsScopedPrincipals)),
		}
		// The slot says which document Content is, and nothing else does. An
		// unnamed slot is deliberately *not* guessed at from the buffers: at a
		// non-attribute position — where a stylesheet interpolation sits —
		// shortcodes' CSS branch returns in place of the markup checks rather
		// than adding to them, so reading markup as CSS silently drops the raw=
		// "becomes real elements on the page" warning, which is the XSS one.
		// Markup is the safe reading and was the endpoint's only one.
		lintOpts.CSSMode = contentIsCSS
		lintOpts.Carrier, lintOpts.PublicShare, lintOpts.EntityType = req.Carrier, shareSlot, entityType
		issues := shortcodes.Lint(req.Content, lintOpts)
		if strings.TrimSpace(req.Content) != "" {
			live := html
			if strings.Contains(html, "inspect-shortcode") {
				live = inspectPanel.ReplaceAllString(html, "")
			}
			if warning := template_filters.ReplacementWarning(req.Slot, live); warning != "" {
				issues = append(issues, shortcodes.LintIssue{Severity: shortcodes.SeverityWarning, Message: warning})
			}
		}

		// The css buffer is a second document needing its own pass as a
		// stylesheet — unless it is the document just linted, which is what the
		// CustomCSS slot sends, and linting it again would report everything
		// twice. Text equality alone does not establish that: with a markup slot
		// named, the two buffers are two documents however alike they read.
		var cssIssues []shortcodes.LintIssue
		if req.CSS != "" && !(contentIsCSS && req.CSS == req.Content) {
			lintOpts.CSSMode = true
			cssIssues = shortcodes.Lint(req.CSS, lintOpts)
			// An older client names no slot and sends one buffer as both, so
			// Content is under both readings at once and has just been linted
			// under the markup one. Report what the two readings agree on once
			// and keep what only one of them says — the markup XSS warnings and
			// the CSS placement warning are each visible to a single reading,
			// so dropping either pass would drop real diagnostics. Both ran over
			// one text, so a shared finding carries identical offsets and matches
			// exactly. This is the one case where CSSIssues is not the whole of
			// what the css buffer produced.
			if req.Slot == "" && req.CSS == req.Content {
				cssIssues = issuesNotAlreadyReported(issues, cssIssues)
			}
		}
		issues = append(issues, unreadableDates...)
		// Warn (don't fail) when previewing against an entity of a different
		// category than the one being edited.
		if req.CategoryID != 0 && entityCategoryID != 0 && req.CategoryID != entityCategoryID {
			issues = append(issues, shortcodes.LintIssue{
				Severity: shortcodes.SeverityInfo,
				Message:  "Previewing against an entity from a different category — its metadata schema may not match.",
			})
		}
		if issues == nil {
			issues = []shortcodes.LintIssue{}
		}
		if cssIssues == nil {
			cssIssues = []shortcodes.LintIssue{}
		}

		entityJSON, err := json.Marshal(entity)
		if err != nil {
			entityJSON = json.RawMessage("null")
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(templatePreviewResponse{
			HTML:      html,
			CSS:       css,
			Entity:    entityJSON,
			Issues:    issues,
			CSSIssues: cssIssues,
		})
	}
}

// issuesNotAlreadyReported drops from add every issue already present in have.
// LintIssue is a comparable struct of exactly the four fields the response
// carries, so equality here is the whole of what a caller could tell apart.
func issuesNotAlreadyReported(have, add []shortcodes.LintIssue) []shortcodes.LintIssue {
	if len(have) == 0 || len(add) == 0 {
		return add
	}
	seen := make(map[shortcodes.LintIssue]struct{}, len(have))
	for _, iss := range have {
		seen[iss] = struct{}{}
	}
	out := add[:0:0]
	for _, iss := range add {
		if _, dup := seen[iss]; dup {
			continue
		}
		out = append(out, iss)
	}
	return out
}

// loadPreviewEntity fetches the carrier entity with its category relation
// preloaded, returning the entity and its category/type ID (0 if none).
func loadPreviewEntity(ctx TemplatePreviewContext, entityType string, id uint) (any, uint, error) {
	switch entityType {
	case "group":
		g, err := ctx.GetGroup(id)
		if err != nil {
			return nil, 0, err
		}
		var catID uint
		if g.CategoryId != nil {
			catID = *g.CategoryId
		}
		return g, catID, nil
	case "resource":
		r, err := ctx.GetResource(id)
		if err != nil {
			return nil, 0, err
		}
		return r, r.ResourceCategoryId, nil
	case "note":
		n, err := ctx.GetNote(id)
		if err != nil {
			return nil, 0, err
		}
		var catID uint
		if n.NoteTypeId != nil {
			catID = *n.NoteTypeId
		}
		return n, catID, nil
	default:
		return nil, 0, errors.New("unknown preview entity type")
	}
}

// loadPreviewCarrier fetches the carrier itself (Category / ResourceCategory /
// NoteType) for a carrier-mode preview (shortcodes.IsCarrierSlot). entityType is the
// member entity type the carrier governs ("group"/"resource"/"note").
func loadPreviewCarrier(ctx TemplatePreviewContext, entityType string, id uint) (any, error) {
	switch entityType {
	case "group":
		return ctx.GetCategory(id)
	case "resource":
		return ctx.GetResourceCategory(id)
	case "note":
		return ctx.GetNoteType(id)
	default:
		return nil, errors.New("unknown preview entity type")
	}
}

// cappedQueryExecutor wraps a QueryExecutor to clamp the per-query limit, so a
// preview does not run unbounded queries on large deployments.
func cappedQueryExecutor(inner shortcodes.QueryExecutor, limitCap int) shortcodes.QueryExecutor {
	if inner == nil {
		return nil
	}
	return func(reqCtx context.Context, query string, opts shortcodes.QueryOptions) (*shortcodes.QueryResult, error) {
		if opts.Limit <= 0 || opts.Limit > limitCap {
			opts.Limit = limitCap
		}
		return inner(reqCtx, query, opts)
	}
}

// previewPluginRenderer renders [plugin:*] shortcodes for a preview. See
// auth.PluginCodeAllowed: plugin Lua runs unscoped, so a group-confined
// principal must not reach it through a preview. Nil without a plugin manager.
func previewPluginRenderer(reqCtx context.Context, ctx TemplatePreviewContext) shortcodes.PluginRenderer {
	pm := ctx.PluginManager()
	if pm == nil {
		return nil
	}
	access := auth.PluginAccessFor(reqCtx, ctx.PluginAllowsScopedPrincipals)
	return func(pluginName string, sc shortcodes.Shortcode, mctx shortcodes.MetaShortcodeContext) (string, error) {
		if !access(pluginName) {
			return "", shortcodes.ErrPluginUnavailable
		}
		return pm.RenderShortcodeContext(reqCtx, pluginName, sc.Name, mctx, sc.Attrs, sc.InnerContent, sc.IsBlock)
	}
}
