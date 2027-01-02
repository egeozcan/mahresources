package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/flosch/pongo2/v8"
	"github.com/gorilla/mux"
	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/contracts"
	"mahresources/models"
	"mahresources/mrql"
	"mahresources/plugin_system"
	"mahresources/server/api_handlers"
	"mahresources/server/template_handlers"
	"mahresources/server/template_handlers/template_context_providers"
	template_filters "mahresources/server/template_handlers/template_filters"
	"mahresources/shortcodes"
)

type templateInformation struct {
	contextFn    templateContextFn
	templateName string
	method       string
}

// templateContextFn is the uniform shape the route table stores.
type templateContextFn = func(context *application_context.MahresourcesContext) func(request *http.Request) pongo2.Context

// API, SSE, page, and redirect must flip together after the complete-Kind and
// retirement gates pass. Legacy Jobs routes remain available for compatibility.
const canonicalJobAPICutoverComplete = template_context_providers.JobCenterCutoverEnabled

// adaptTemplate lets each template provider declare the narrow interface it
// actually needs while the route table stays a single uniform map. Go has no
// function-parameter contravariance, so a func(TagPageContext) cannot be stored
// as a func(*MahresourcesContext) without this.
//
// The returned function is invoked PER REQUEST with the principal-scoped
// context (see the loop below), never bound once here. Binding at wiring time
// would hand every provider the unscoped singleton and silently unscope every
// HTML page for group-limited users; TestScopedUser_TemplatePagesConfined
// covers that.
//
// The assertion cannot fail: template_context_providers declares a compile-time
// `var _ T = (*application_context.MahresourcesContext)(nil)` for each of these
// interfaces.
func adaptTemplate[T any](fn func(T) func(request *http.Request) pongo2.Context) templateContextFn {
	return func(c *application_context.MahresourcesContext) func(request *http.Request) pongo2.Context {
		typed, ok := any(c).(T)
		if !ok {
			return func(*http.Request) pongo2.Context {
				return pongo2.Context{"errorMessage": "internal template wiring error"}
			}
		}
		return fn(typed)
	}
}

var templates = map[string]templateInformation{
	"/dashboard": {adaptTemplate(template_context_providers.DashboardContextProvider), "dashboard.tpl", http.MethodGet},

	// WS6 finding 32: the full results page behind the Cmd+K dialog's "see all"
	// row. /search answered 404 before this.
	"/search": {adaptTemplate(template_context_providers.SearchPageContextProvider), "searchResults.tpl", http.MethodGet},

	"/note/new":           {adaptTemplate(template_context_providers.NoteCreateContextProvider), "createNote.tpl", http.MethodGet},
	"/notes":              {adaptTemplate(template_context_providers.NoteListContextProvider), "listNotes.tpl", http.MethodGet},
	"/note":               {adaptTemplate(template_context_providers.NoteContextProvider), "displayNote.tpl", http.MethodGet},
	"/note/text":          {adaptTemplate(template_context_providers.NoteContextProvider), "displayNoteText.tpl", http.MethodGet},
	"/note/edit":          {adaptTemplate(template_context_providers.NoteCreateContextProvider), "createNote.tpl", http.MethodGet},
	"/noteType/new":       {adaptTemplate(template_context_providers.NoteTypeCreateContextProvider), "createNoteType.tpl", http.MethodGet},
	"/noteTypes":          {adaptTemplate(template_context_providers.NoteTypeListContextProvider), "listNoteTypes.tpl", http.MethodGet},
	"/noteType":           {adaptTemplate(template_context_providers.NoteTypeContextProvider), "displayNoteType.tpl", http.MethodGet},
	"/noteType/edit":      {adaptTemplate(template_context_providers.NoteTypeCreateContextProvider), "createNoteType.tpl", http.MethodGet},
	"/noteType/revisions": {adaptTemplate(template_context_providers.TemplateRevisionsContextProvider(models.TemplateCarrierNoteType)), "templateRevisions.tpl", http.MethodGet},

	"/templatePartial/new":  {adaptTemplate(template_context_providers.TemplatePartialCreateContextProvider), "createTemplatePartial.tpl", http.MethodGet},
	"/templatePartials":     {adaptTemplate(template_context_providers.TemplatePartialListContextProvider), "listTemplatePartials.tpl", http.MethodGet},
	"/templatePartial":      {adaptTemplate(template_context_providers.TemplatePartialContextProvider), "displayTemplatePartial.tpl", http.MethodGet},
	"/templatePartial/edit": {adaptTemplate(template_context_providers.TemplatePartialCreateContextProvider), "createTemplatePartial.tpl", http.MethodGet},

	"/resource/new":      {adaptTemplate(template_context_providers.ResourceCreateContextProvider), "createResource.tpl", http.MethodGet},
	"/resources":         {adaptTemplate(template_context_providers.ResourceListContextProvider), "listResources.tpl", http.MethodGet},
	"/resources/details": {adaptTemplate(template_context_providers.ResourceListContextProvider), "listResourcesDetails.tpl", http.MethodGet},
	"/resources/simple":  {adaptTemplate(template_context_providers.ResourceListContextProvider), "listResourcesSimple.tpl", http.MethodGet},
	"/resource":          {adaptTemplate(template_context_providers.ResourceContextProvider), "displayResource.tpl", http.MethodGet},
	"/resource/edit":     {adaptTemplate(template_context_providers.ResourceCreateContextProvider), "createResource.tpl", http.MethodGet},
	"/resource/compare":  {adaptTemplate(template_context_providers.CompareContextProvider), "compare.tpl", http.MethodGet},

	"/series": {adaptTemplate(template_context_providers.SeriesContextProvider), "displaySeries.tpl", http.MethodGet},

	"/group/new":     {adaptTemplate(template_context_providers.GroupCreateContextProvider), "createGroup.tpl", http.MethodGet},
	"/groups":        {adaptTemplate(template_context_providers.GroupsListContextProvider), "listGroups.tpl", http.MethodGet},
	"/groups/text":   {adaptTemplate(template_context_providers.GroupsListContextProvider), "listGroupsText.tpl", http.MethodGet},
	"/group":         {adaptTemplate(template_context_providers.GroupContextProvider), "displayGroup.tpl", http.MethodGet},
	"/group/compare": {adaptTemplate(template_context_providers.GroupCompareContextProvider), "groupCompare.tpl", http.MethodGet},
	"/group/edit":    {adaptTemplate(template_context_providers.GroupCreateContextProvider), "createGroup.tpl", http.MethodGet},
	"/group/tree":    {adaptTemplate(template_context_providers.GroupTreeContextProvider), "displayGroupTree.tpl", http.MethodGet},

	"/tag/new":  {adaptTemplate(template_context_providers.TagCreateContextProvider), "createTag.tpl", http.MethodGet},
	"/tags":     {adaptTemplate(template_context_providers.TagListContextProvider), "listTags.tpl", http.MethodGet},
	"/tag":      {adaptTemplate(template_context_providers.TagContextProvider), "displayTag.tpl", http.MethodGet},
	"/tag/edit": {adaptTemplate(template_context_providers.TagCreateContextProvider), "createTag.tpl", http.MethodGet},

	"/relationType/edit": {adaptTemplate(template_context_providers.RelationTypeEditContextProvider), "createRelationType.tpl", http.MethodGet},
	"/relationType/new":  {adaptTemplate(template_context_providers.RelationTypeCreateContextProvider), "createRelationType.tpl", http.MethodGet},
	"/relation/new":      {adaptTemplate(template_context_providers.RelationCreateContextProvider), "createRelation.tpl", http.MethodGet},
	"/relation/edit":     {adaptTemplate(template_context_providers.RelationEditContextProvider), "createRelation.tpl", http.MethodGet},
	"/relationTypes":     {adaptTemplate(template_context_providers.RelationTypeListContextProvider), "listRelationTypes.tpl", http.MethodGet},
	"/relations":         {adaptTemplate(template_context_providers.RelationListContextProvider), "listRelations.tpl", http.MethodGet},
	"/relationType":      {adaptTemplate(template_context_providers.RelationTypeContextProvider), "displayRelationType.tpl", http.MethodGet},
	"/relation":          {adaptTemplate(template_context_providers.RelationContextProvider), "displayRelation.tpl", http.MethodGet},

	"/category/new":       {adaptTemplate(template_context_providers.CategoryCreateContextProvider), "createCategory.tpl", http.MethodGet},
	"/categories":         {adaptTemplate(template_context_providers.CategoryListContextProvider), "listCategories.tpl", http.MethodGet},
	"/category":           {adaptTemplate(template_context_providers.CategoryContextProvider), "displayCategory.tpl", http.MethodGet},
	"/category/edit":      {adaptTemplate(template_context_providers.CategoryCreateContextProvider), "createCategory.tpl", http.MethodGet},
	"/category/revisions": {adaptTemplate(template_context_providers.TemplateRevisionsContextProvider(models.TemplateCarrierCategory)), "templateRevisions.tpl", http.MethodGet},

	"/resourceCategory/new":       {adaptTemplate(template_context_providers.ResourceCategoryCreateContextProvider), "createResourceCategory.tpl", http.MethodGet},
	"/resourceCategories":         {adaptTemplate(template_context_providers.ResourceCategoryListContextProvider), "listResourceCategories.tpl", http.MethodGet},
	"/resourceCategory":           {adaptTemplate(template_context_providers.ResourceCategoryContextProvider), "displayResourceCategory.tpl", http.MethodGet},
	"/resourceCategory/edit":      {adaptTemplate(template_context_providers.ResourceCategoryCreateContextProvider), "createResourceCategory.tpl", http.MethodGet},
	"/resourceCategory/revisions": {adaptTemplate(template_context_providers.TemplateRevisionsContextProvider(models.TemplateCarrierResourceCategory)), "templateRevisions.tpl", http.MethodGet},

	"/query/new":  {adaptTemplate(template_context_providers.QueryCreateContextProvider), "createQuery.tpl", http.MethodGet},
	"/queries":    {adaptTemplate(template_context_providers.QueryListContextProvider), "listQueries.tpl", http.MethodGet},
	"/query":      {adaptTemplate(template_context_providers.QueryContextProvider), "displayQuery.tpl", http.MethodGet},
	"/query/edit": {adaptTemplate(template_context_providers.QueryCreateContextProvider), "createQuery.tpl", http.MethodGet},

	"/resources/timeline":  {adaptTemplate(template_context_providers.ResourceTimelineContextProvider), "listResourcesTimeline.tpl", http.MethodGet},
	"/notes/timeline":      {adaptTemplate(template_context_providers.NoteTimelineContextProvider), "listNotesTimeline.tpl", http.MethodGet},
	"/groups/timeline":     {adaptTemplate(template_context_providers.GroupTimelineContextProvider), "listGroupsTimeline.tpl", http.MethodGet},
	"/tags/timeline":       {adaptTemplate(template_context_providers.TagTimelineContextProvider), "listTagsTimeline.tpl", http.MethodGet},
	"/categories/timeline": {adaptTemplate(template_context_providers.CategoryTimelineContextProvider), "listCategoriesTimeline.tpl", http.MethodGet},
	"/resources/calendar":  {adaptTemplate(template_context_providers.ResourceCalendarContextProvider), "listResourcesCalendar.tpl", http.MethodGet},
	"/notes/calendar":      {adaptTemplate(template_context_providers.NoteCalendarContextProvider), "listNotesCalendar.tpl", http.MethodGet},
	"/groups/calendar":     {adaptTemplate(template_context_providers.GroupCalendarContextProvider), "listGroupsCalendar.tpl", http.MethodGet},
	"/queries/timeline":    {adaptTemplate(template_context_providers.QueryTimelineContextProvider), "listQueriesTimeline.tpl", http.MethodGet},

	"/logs": {adaptTemplate(template_context_providers.LogListContextProvider), "listLogs.tpl", http.MethodGet},
	"/log":  {adaptTemplate(template_context_providers.LogContextProvider), "displayLog.tpl", http.MethodGet},

	"/admin/overview": {adaptTemplate(template_context_providers.AdminOverviewContextProvider), "adminOverview.tpl", http.MethodGet},
	"/admin/users":    {adaptTemplate(template_context_providers.AdminUsersContextProvider), "adminUsers.tpl", http.MethodGet},
	// Admin-only, like the list page. isSystemPath matches template paths by exact
	// string, so this one is listed there too — omitted, it would fall through to
	// capRead and be readable by every authenticated role.
	"/admin/users/edit":          {adaptTemplate(template_context_providers.AdminUserEditContextProvider), "adminUserEdit.tpl", http.MethodGet},
	"/account":                   {adaptTemplate(template_context_providers.AccountContextProvider), "account.tpl", http.MethodGet},
	"/admin/export":              {adaptTemplate(template_context_providers.AdminExportContextProvider), "adminExport.tpl", http.MethodGet},
	"/admin/import":              {adaptTemplate(template_context_providers.AdminImportContextProvider), "adminImport.tpl", http.MethodGet},
	"/admin/shares":              {adaptTemplate(template_context_providers.AdminSharesContextProvider), "adminShares.tpl", http.MethodGet}, // BH-035
	"/admin/settings":            {adaptTemplate(template_context_providers.AdminSettingsContextProvider), "adminSettings.tpl", http.MethodGet},
	"/admin/plugin-command-runs": {adaptTemplate(template_context_providers.PluginCommandHistoryContextProvider), "pluginCommandHistory.tpl", http.MethodGet},

	"/mrql": {adaptTemplate(template_context_providers.MRQLContextProvider), "mrql.tpl", http.MethodGet},

	// Not /admin/reductions, for the same reason /downloads is not: every role
	// owns Reductions and each principal sees only its own, and an /admin path
	// would have to be listed in isSystemPath, whose exact-match table is the
	// footgun documented there.
	"/reductions":    {adaptTemplate(template_context_providers.ResourceReductionListContextProvider), "listResourceReductions.tpl", http.MethodGet},
	"/reduction/new": {adaptTemplate(template_context_providers.ResourceReductionCreateContextProvider), "createResourceReduction.tpl", http.MethodGet},
	"/reduction":     {adaptTemplate(template_context_providers.ResourceReductionContextProvider), "displayResourceReduction.tpl", http.MethodGet},
}

// setPrincipalTemplateFields publishes the who-is-asking fields the base layout
// and menu guards read: authEnabled, currentUser and csrfToken. Shared by normal
// routes and the error pages so the two cannot drift; a page missing authEnabled
// makes the menu's `not authEnabled or ...` guards fail open.
func setPrincipalTemplateFields(appContext *application_context.MahresourcesContext, request *http.Request, ctx pongo2.Context) {
	// The implicit super-user used when auth is disabled is intentionally not
	// surfaced, so the no-auth UI is unchanged.
	ctx["authEnabled"] = appContext.AuthEnabled()
	if p := auth.PrincipalFromContext(request.Context()); p != nil && !p.SuperUser {
		ctx["currentUser"] = p
	}
	// CSRF synchronizer token for the page (meta tag + form fields). Empty
	// when auth is off or for Bearer requests, where CSRF is not enforced.
	ctx["csrfToken"] = auth.CSRFTokenFromContext(request.Context())
}

func wrapContextWithPlugins(appContext *application_context.MahresourcesContext, ctxFn func(request *http.Request) pongo2.Context) func(request *http.Request) pongo2.Context {
	pm := appContext.PluginManager()
	return func(request *http.Request) pongo2.Context {
		// Taken before the page's own data is read: a download the Jobs drawer
		// sees succeed at or after this time may be missing from what the page
		// lists, so the drawer refreshes the lists for it, and for nothing older.
		renderedAt := time.Now()
		ctx := ctxFn(request)
		ctx["jobsPanelRenderedAt"] = renderedAt.UTC().Format("2006-01-02T15:04:05.000000Z07:00")

		// Always set — needed for [mrql] shortcodes even without plugins
		ctx["_appContext"] = appContext
		ctx["_requestContext"] = request.Context()
		// Per-plugin, not per-request: an operator may mark individual plugins
		// as reachable by group-limited users, so the seams need the name to
		// decide. Absence still fails closed, exactly as the whole-request
		// gate did.
		pluginAccess := auth.PluginAccessFor(request.Context(), appContext.PluginAllowsScopedPrincipals)
		ctx["_pluginAccess"] = pluginAccess
		// The action lists below are filtered by a stricter predicate, because
		// they answer a different question. The seams ask whether this caller may
		// reach a plugin, which for an opened plugin a guest may; the lists ask
		// whether it could run one of its actions, which a guest never can,
		// because that is a write. Reachability is still decided once:
		// PluginActionAccessFor delegates to PluginAccessFor for that half.
		actionAccess := auth.PluginActionAccessFor(request.Context(), appContext.PluginAllowsScopedPrincipals)

		setPrincipalTemplateFields(appContext, request, ctx)
		ctx["assistantOpen"] = assistantOpen(appContext, request) && len(appContext.Assistants().Destinations()) > 0
		// An atomic read, so the menu badge costs no query per page.
		ctx["pluginUpdateCount"] = appContext.PluginUpdateCount()
		ctx["jobCenterCutoverEnabled"] = template_context_providers.JobCenterCutoverEnabled
		if p := auth.PrincipalFromContext(request.Context()); p != nil && !p.SuperUser {
			// An administrator's Jobs drawer lists their own Jobs unless they
			// chose every account's; rendered with the page, so the first read
			// already has the right scope.
			if p.IsAdmin() && !appContext.JobsPanelShowsEveryone(p.UserID) {
				ctx["jobsPanelOwnerScope"] = "me"
			}
		}

		// Keep the export-retention helper in the admin export template.
		//
		// Finding 104: this was retention.String(), so the helper text read
		// "24h0m0s" while /admin/settings showed the same setting as "24h".
		// ShortDuration is the Go twin of that page's nanosToShort.
		retention := appContext.Settings().ExportRetention()
		ctx["exportRetention"] = template_context_providers.ShortDuration(retention)
		// The client-side bulk upload widget on /resource/new. Read through the
		// context accessors, not Settings(), for the same reason as above: a 0
		// here would read as "every selection crosses the threshold" and "start
		// no workers". maxUploadSize travels with them so the widget can reject
		// an oversized file before transferring it — the server's own answer is
		// a raw MaxBytesError at HTTP 400.
		// The Jobs drawer's finished-row limit, read through the zero-guarded
		// accessor for the same reason.
		ctx["jobsPanelFinishedLimit"] = appContext.DownloadCockpitLimit()
		ctx["uploadConcurrency"] = appContext.UploadConcurrency()
		ctx["uploadWidgetFileCount"] = appContext.UploadWidgetFileCount()
		ctx["uploadWidgetSizeBytes"] = appContext.UploadWidgetSizeBytes()
		ctx["maxUploadSize"] = appContext.Settings().MaxUploadSize()
		docsLinksEnabled := !appContext.Settings().DocsLinksDisabled() && appContext.Settings().DocsSiteBaseURL() != ""
		ctx["docsLinksEnabled"] = docsLinksEnabled
		ctx["docsURL"] = func(slug string) string {
			if !docsLinksEnabled {
				return ""
			}
			return template_context_providers.DocsURL(appContext.Settings().DocsSiteBaseURL(), slug)
		}

		if pm == nil {
			if strings.HasSuffix(request.URL.Path, ".json") ||
				strings.Contains(request.Header.Get("Accept"), constants.JSON) {
				processShortcodesForJSON(ctx, nil, appContext, request.Context(), jsonSlotsFor(request))
			}
			return ctx
		}

		ctx["_pluginManager"] = pm
		ctx["currentPath"] = request.URL.Path
		setPluginNavMenu(ctx, request, pluginAccess, pm)
		ctx["hasPluginManager"] = true

		// Compute plugin actions for detail pages
		if mainEntity := ctx["mainEntity"]; mainEntity != nil {
			if entityType, ok := ctx["mainEntityType"].(string); ok && entityType != "" {
				entityData := template_filters.ActionEntityData(mainEntity, entityType)
				ctx["pluginDetailActions"] = offeredActions(actionAccess, pm.GetActionsForPlacement(entityType, "detail", entityData))
			}
		}

		// A list constrains taxonomy only; other action dimensions remain unknown.
		listConstraints := map[string]any{}
		switch carrier := ctx["listHeaderCarrier"].(type) {
		case *models.NoteType:
			if carrier != nil {
				listConstraints["note_type_id"] = carrier.ID
			}
		case *models.Category:
			if carrier != nil {
				listConstraints["category_id"] = carrier.ID
			}
		case *models.ResourceCategory:
			if carrier != nil {
				listConstraints["category_id"] = carrier.ID
			}
		}
		if ctx["mrqlLists"] == true {
			byEntity := map[string]interface{}{}
			for _, entity := range []string{"resource", "note", "group"} {
				byEntity[entity] = offeredActions(actionAccess, pm.GetListActionsForPlacement(entity, "bulk", nil))
			}
			ctx["mrqlBulkActions"] = byEntity
		}
		path := request.URL.Path
		if id, ok := ctx["listTaxonomyID"].(uint); ok && id != 0 {
			if strings.HasPrefix(path, "/notes") {
				listConstraints["note_type_id"] = id
			} else {
				listConstraints["category_id"] = id
			}
		}
		switch {
		case strings.HasPrefix(path, "/resources"):
			ctx["pluginCardActions"] = offeredActions(actionAccess, pm.GetListActionsForPlacement("resource", "card", listConstraints))
			ctx["pluginBulkActions"] = offeredActions(actionAccess, pm.GetListActionsForPlacement("resource", "bulk", listConstraints))
		case strings.HasPrefix(path, "/notes"):
			ctx["pluginBulkActions"] = offeredActions(actionAccess, pm.GetListActionsForPlacement("note", "bulk", listConstraints))
			ctx["pluginCardActions"] = offeredActions(actionAccess, pm.GetListActionsForPlacement("note", "card", listConstraints))
		case strings.HasPrefix(path, "/groups"):
			ctx["pluginCardActions"] = offeredActions(actionAccess, pm.GetListActionsForPlacement("group", "card", listConstraints))
			ctx["pluginBulkActions"] = offeredActions(actionAccess, pm.GetListActionsForPlacement("group", "bulk", listConstraints))
		}

		// For JSON responses, process shortcodes in Custom* fields since the
		// pongo2 template (and its {% process_shortcodes %} tag) won't execute.
		if strings.HasSuffix(request.URL.Path, ".json") ||
			strings.Contains(request.Header.Get("Accept"), constants.JSON) {
			processShortcodesForJSON(ctx, pm, appContext, request.Context(), jsonSlotsFor(request))
		}

		return ctx
	}
}

// offeredActions drops the actions whose plugin this caller may not reach.
//
// These lists are where a user actually meets a plugin action: the detail
// sidebar, the card menu and the bulk bar all render straight out of them, and
// none of them consults GET /v1/plugin/actions. Offering one that
// /v1/jobs/action/run refuses (403) draws a button whose only outcome is that
// refusal, and the operator's decision is per plugin, so the filter has to be
// too.
//
// It removes a dead control rather than closing anything: drawing a button runs
// no plugin code, and the run path is the boundary. Which is also why it takes
// the predicate rather than owning one: auth.PluginActionAccessFor is what the
// two action handlers ask, so the buttons and the endpoint they post to cannot
// answer differently.
func offeredActions(access auth.PluginAccess, actions []plugin_system.ActionRegistration) []plugin_system.ActionRegistration {
	offered := make([]plugin_system.ActionRegistration, 0, len(actions))
	for _, action := range actions {
		if access(action.PluginName) {
			offered = append(offered, action)
		}
	}
	return offered
}

// resolveEntityScope computes the three scope IDs (scope, parent, root) for a
// resource or note. ownerID is the entity's OwnerId pointer. A group is its own
// scope and asks appCtx for its parent and root.
func resolveEntityScope(appCtx *application_context.MahresourcesContext, entityType string, ownerID *uint) (scopeID, parentID, rootID uint) {
	// Resources and notes: scope = owner group
	if ownerID != nil && *ownerID > 0 {
		scopeID = *ownerID
		parentID = appCtx.ResolveParentScopeID(*ownerID)
		rootID = appCtx.ResolveRootScopeID(*ownerID)
	} else {
		scopeID = mrql.UnresolvedScopeSentinel
		parentID = mrql.UnresolvedScopeSentinel
		rootID = mrql.UnresolvedScopeSentinel
	}
	return scopeID, parentID, rootID
}

// CustomListHeader, CustomListFooter and CustomCell are deliberately not
// processed here. The first two bind the carrier rather than the entity; the
// third is processed per table row against the carrier's field, not the entity's
// category. This hook only ever has a single entity in hand, so any of the three
// would be bound differently here than at the surface that renders it.
// jsonSlots names which Custom* slots a JSON detail response renders.
type jsonSlots int

const (
	// jsonSlotsAll renders every slot, for a generic JSON consumer.
	jsonSlotsAll jsonSlots = iota
	// jsonSlotsLightbox renders only the slots the lightbox panel shows, asked
	// for with ?slots=lightbox. The lightbox fetches a resource for every image
	// it steps to and prefetches the next five, so every slot it does not show
	// (DetailFooter, Header, Summary, ...) would run its queries for nothing.
	jsonSlotsLightbox
)

func jsonSlotsFor(request *http.Request) jsonSlots {
	if request.URL.Query().Get("slots") == "lightbox" {
		return jsonSlotsLightbox
	}
	return jsonSlotsAll
}

// renderLightboxSlots expands the one slot the lightbox panel shows, by its own
// rule (templates/partials/lightbox.tpl): the rendered CustomLightbox when it
// is not empty, otherwise CustomSidebar. The rule tests rendered output, so a
// CustomLightbox whose [conditional] renders nothing still falls back. Every
// other slot is emptied rather than left as raw template text, which a JSON
// consumer could mistake for rendered output.
func renderLightboxSlots(rc *models.ResourceCategory, metaCtx shortcodes.MetaShortcodeContext, processSlot func(string, shortcodes.MetaShortcodeContext) string) {
	if rc.CustomLightbox != "" {
		rc.CustomLightbox = processSlot(rc.CustomLightbox, metaCtx)
	}
	if rc.CustomLightbox != "" {
		rc.CustomSidebar = ""
	} else {
		rc.CustomSidebar = processSlot(rc.CustomSidebar, metaCtx)
	}
	rc.CustomHeader = ""
	rc.CustomSummary = ""
	rc.CustomAvatar = ""
	rc.CustomDetailFooter = ""
	rc.CustomHoverCard = ""
	rc.CustomPanelSummary = ""
	rc.CustomDetailBody = ""
	rc.CustomRelatedEntities = ""
	rc.CustomSidebarFooter = ""
	rc.CustomCardFooter = ""
	rc.CustomCalendarEntry = ""
	rc.CustomPreview = ""
	rc.CustomDetailTitle = ""
	rc.CustomDetailDescription = ""
	rc.CustomCardTitle = ""
	rc.CustomCardDescription = ""
	rc.CustomDetailPreview = ""
	rc.CustomCardPreview = ""
}

// processShortcodesForJSON processes shortcode markup in Custom* fields of
// entity categories/types so that JSON API consumers (e.g., the lightbox)
// receive expanded HTML instead of raw [meta ...] shortcode text.
// Only called for JSON responses — HTML responses use the process_shortcodes template tag.
func processShortcodesForJSON(ctx pongo2.Context, pm *plugin_system.PluginManager, appCtx *application_context.MahresourcesContext, reqCtx context.Context, slots jsonSlots) {
	reqCtx = plugin_system.WithMRQLCache(reqCtx)
	reqCtx = shortcodes.WithPartialResolver(reqCtx, template_filters.BuildPartialResolver(appCtx))
	// [autorefresh] can be asked for again here. [lazy]/[details] stay inline
	// for a generic JSON consumer, which has nothing to hydrate a placeholder
	// with; the lightbox does (its panel mounts <lazy-shortcode> and
	// <details-shortcode> like a display page), so it gets them deferred.
	if appCtx != nil {
		// One query budget and render-data cache across every slot of the
		// response, as the process_shortcodes tag gives an HTML page; without
		// them each query shortcode here would run unbudgeted and uncached.
		reqCtx = application_context.WithMRQLRenderDataCache(reqCtx)
		reqCtx = shortcodes.WithQueryBudget(reqCtx, appCtx.MRQLPageQueryBudget())
		var preloadedStats []*contracts.GroupStatistics
		if gs, ok := ctx["groupStats"].(*contracts.GroupStatistics); ok && gs != nil {
			preloadedStats = append(preloadedStats, gs)
		}
		reqCtx = template_filters.WithEntityListers(reqCtx, appCtx, preloadedStats...)
		if slots == jsonSlotsLightbox {
			// Before the signer, which seals it into deferred bodies.
			reqCtx = shortcodes.WithinLightbox(reqCtx)
		}
		seal := template_filters.BuildDeferredSigner(reqCtx, appCtx.DeferredSigningKey())
		reqCtx = shortcodes.WithRefreshSigner(reqCtx, seal)
		if slots == jsonSlotsLightbox {
			reqCtx = shortcodes.WithDeferredSigner(reqCtx, seal)
		}
	}
	mainEntity := ctx["mainEntity"]
	entityType, _ := ctx["mainEntityType"].(string)
	if mainEntity == nil || entityType == "" {
		return
	}

	// Plugin Lua runs against the unscoped DB handle, so a group-confined
	// principal must not reach it through the JSON render path either.
	var pluginRenderer shortcodes.PluginRenderer
	if pm != nil && appCtx != nil {
		access := auth.PluginAccessFor(reqCtx, appCtx.PluginAllowsScopedPrincipals)
		pluginRenderer = func(pluginName string, sc shortcodes.Shortcode, mctx shortcodes.MetaShortcodeContext) (string, error) {
			if !access(pluginName) {
				return "", shortcodes.ErrPluginUnavailable
			}
			return pm.RenderShortcodeContext(reqCtx, pluginName, sc.Name, mctx, sc.Attrs, sc.InnerContent, sc.IsBlock)
		}
	}

	var executor shortcodes.QueryExecutor
	if appCtx != nil {
		executor = template_filters.BuildQueryExecutor(appCtx)
	}

	// Each slot gets the same reloadable region the process_shortcodes tag gives
	// it, so a [reload] button in the lightbox re-renders its slot in place
	// instead of falling back to reloading the whole page.
	//
	// [action] buttons are drawn by the run endpoint's own rule. The slots get
	// the resolver and CustomCSS does not, as on the HTML page, where the
	// custom_css tag renders without one. With no plugin manager every [action]
	// is the unavailable comment.
	slotCtx := reqCtx
	if appCtx != nil {
		slotCtx = shortcodes.WithActionResolver(reqCtx, template_filters.BuildActionResolver(pm, auth.PluginActionAccessFor(reqCtx, appCtx.PluginAllowsScopedPrincipals)))
	}
	processSlot := func(raw string, metaCtx shortcodes.MetaShortcodeContext) string {
		if principal := auth.PrincipalFromContext(slotCtx); principal != nil {
			metaCtx.ForceReadOnly = metaCtx.ForceReadOnly || !principal.CanWrite()
		}
		rendered := shortcodes.Process(slotCtx, raw, metaCtx, pluginRenderer, executor)
		return template_filters.WrapReloadableRegion(slotCtx, rendered, raw, metaCtx, appCtx)
	}
	// As on HTML pages, invalid linked content falls back to the built-in
	// title or image. JSON signals that fallback with an empty slot.
	processReplacement := func(slot string, raw string, metaCtx shortcodes.MetaShortcodeContext) string {
		if strings.TrimSpace(raw) == "" {
			return ""
		}
		if principal := auth.PrincipalFromContext(slotCtx); principal != nil {
			metaCtx.ForceReadOnly = metaCtx.ForceReadOnly || !principal.CanWrite()
		}
		if strings.HasSuffix(slot, "Description") {
			return processSlot(raw, metaCtx)
		}
		rendered := shortcodes.Process(template_filters.StaticReplacementContext(slotCtx), raw, metaCtx, pluginRenderer, executor)
		if template_filters.ReplacementWarning(slot, rendered) != "" {
			return ""
		}
		return rendered
	}
	cssCtx := shortcodes.WithinCSS(reqCtx)

	switch entityType {
	case "resource":
		if r, ok := mainEntity.(*models.Resource); ok && r.ResourceCategory != nil {
			scopeID, parentID, rootID := resolveEntityScope(appCtx, "resource", r.OwnerId)
			metaCtx := shortcodes.MetaShortcodeContext{
				EntityType:    "resource",
				EntityID:      r.ID,
				Meta:          json.RawMessage(r.Meta),
				MetaSchema:    r.ResourceCategory.MetaSchema,
				Entity:        r,
				ScopeGroupID:  scopeID,
				ParentGroupID: parentID,
				RootGroupID:   rootID,
			}
			template_filters.EnrichMetaContextPresentation(&metaCtx, r)
			if appCtx != nil {
				metaCtx.Relations = template_filters.EntityRelations(appCtx, &metaCtx)
			}
			if slots == jsonSlotsLightbox {
				renderLightboxSlots(r.ResourceCategory, metaCtx, processSlot)
				r.ResourceCategory.CustomCSS = shortcodes.Process(cssCtx, shortcodes.JoinCSS(r.ResourceCategory.TemplateCSSParts()...), metaCtx, pluginRenderer, executor)
				// The lightbox reads data.resource and data.versions only.
				// mainEntity is the same resource serialized a second time, and
				// seriesSiblings carries each sibling's whole category.
				delete(ctx, "mainEntity")
				delete(ctx, "seriesSiblings")
				return
			}
			r.ResourceCategory.CustomHeader = processSlot(r.ResourceCategory.CustomHeader, metaCtx)
			r.ResourceCategory.CustomSidebar = processSlot(r.ResourceCategory.CustomSidebar, metaCtx)
			r.ResourceCategory.CustomSummary = processSlot(r.ResourceCategory.CustomSummary, metaCtx)
			r.ResourceCategory.CustomAvatar = processSlot(r.ResourceCategory.CustomAvatar, metaCtx)
			r.ResourceCategory.CustomDetailFooter = processSlot(r.ResourceCategory.CustomDetailFooter, metaCtx)
			r.ResourceCategory.CustomHoverCard = processSlot(r.ResourceCategory.CustomHoverCard, metaCtx)
			r.ResourceCategory.CustomPanelSummary = processSlot(r.ResourceCategory.CustomPanelSummary, metaCtx)
			r.ResourceCategory.CustomDetailBody = processSlot(r.ResourceCategory.CustomDetailBody, metaCtx)
			r.ResourceCategory.CustomRelatedEntities = processSlot(r.ResourceCategory.CustomRelatedEntities, metaCtx)
			r.ResourceCategory.CustomSidebarFooter = processSlot(r.ResourceCategory.CustomSidebarFooter, metaCtx)
			r.ResourceCategory.CustomCardFooter = processSlot(r.ResourceCategory.CustomCardFooter, metaCtx)
			r.ResourceCategory.CustomCalendarEntry = processSlot(r.ResourceCategory.CustomCalendarEntry, metaCtx)
			r.ResourceCategory.CustomPreview = processSlot(r.ResourceCategory.CustomPreview, metaCtx)
			r.ResourceCategory.CustomLightbox = processSlot(r.ResourceCategory.CustomLightbox, metaCtx)
			r.ResourceCategory.CustomDetailTitle = processReplacement("CustomDetailTitle", r.ResourceCategory.CustomDetailTitle, metaCtx)
			r.ResourceCategory.CustomDetailDescription = processReplacement("CustomDetailDescription", r.ResourceCategory.CustomDetailDescription, metaCtx)
			r.ResourceCategory.CustomCardTitle = processReplacement("CustomCardTitle", r.ResourceCategory.CustomCardTitle, metaCtx)
			r.ResourceCategory.CustomCardDescription = processReplacement("CustomCardDescription", r.ResourceCategory.CustomCardDescription, metaCtx)
			r.ResourceCategory.CustomDetailPreview = processReplacement("CustomDetailPreview", r.ResourceCategory.CustomDetailPreview, metaCtx)
			r.ResourceCategory.CustomCardPreview = processReplacement("CustomCardPreview", r.ResourceCategory.CustomCardPreview, metaCtx)
			r.ResourceCategory.CustomCSS = shortcodes.Process(cssCtx, shortcodes.JoinCSS(r.ResourceCategory.TemplateCSSParts()...), metaCtx, pluginRenderer, executor)
		}
	case "group":
		if g, ok := mainEntity.(*models.Group); ok && g.Category != nil {
			// Not g.OwnerId: a scope root's parent is outside the subtree (#122).
			parentID := appCtx.ResolveParentScopeID(g.ID)
			metaCtx := shortcodes.MetaShortcodeContext{
				EntityType:    "group",
				EntityID:      g.ID,
				Meta:          json.RawMessage(g.Meta),
				MetaSchema:    g.Category.MetaSchema,
				Entity:        g,
				ScopeGroupID:  g.ID,
				ParentGroupID: parentID,
				RootGroupID:   appCtx.ResolveRootScopeID(g.ID),
			}
			template_filters.EnrichMetaContextPresentation(&metaCtx, g)
			if appCtx != nil {
				metaCtx.Relations = template_filters.EntityRelations(appCtx, &metaCtx)
			}
			g.Category.CustomHeader = processSlot(g.Category.CustomHeader, metaCtx)
			g.Category.CustomSidebar = processSlot(g.Category.CustomSidebar, metaCtx)
			g.Category.CustomSummary = processSlot(g.Category.CustomSummary, metaCtx)
			g.Category.CustomAvatar = processSlot(g.Category.CustomAvatar, metaCtx)
			g.Category.CustomDetailFooter = processSlot(g.Category.CustomDetailFooter, metaCtx)
			g.Category.CustomHoverCard = processSlot(g.Category.CustomHoverCard, metaCtx)
			g.Category.CustomPanelSummary = processSlot(g.Category.CustomPanelSummary, metaCtx)
			g.Category.CustomDetailBody = processSlot(g.Category.CustomDetailBody, metaCtx)
			g.Category.CustomRelatedEntities = processSlot(g.Category.CustomRelatedEntities, metaCtx)
			g.Category.CustomSidebarFooter = processSlot(g.Category.CustomSidebarFooter, metaCtx)
			g.Category.CustomCardFooter = processSlot(g.Category.CustomCardFooter, metaCtx)
			g.Category.CustomCalendarEntry = processSlot(g.Category.CustomCalendarEntry, metaCtx)
			g.Category.CustomOwnEntities = processSlot(g.Category.CustomOwnEntities, metaCtx)
			g.Category.CustomStatistics = processSlot(g.Category.CustomStatistics, metaCtx)
			g.Category.CustomDetailTitle = processReplacement("CustomDetailTitle", g.Category.CustomDetailTitle, metaCtx)
			g.Category.CustomDetailDescription = processReplacement("CustomDetailDescription", g.Category.CustomDetailDescription, metaCtx)
			g.Category.CustomCardTitle = processReplacement("CustomCardTitle", g.Category.CustomCardTitle, metaCtx)
			g.Category.CustomCardDescription = processReplacement("CustomCardDescription", g.Category.CustomCardDescription, metaCtx)
			g.Category.CustomCSS = shortcodes.Process(cssCtx, shortcodes.JoinCSS(g.Category.TemplateCSSParts()...), metaCtx, pluginRenderer, executor)
		}
	case "note":
		if n, ok := mainEntity.(*models.Note); ok && n.NoteType != nil {
			scopeID, parentID, rootID := resolveEntityScope(appCtx, "note", n.OwnerId)
			metaCtx := shortcodes.MetaShortcodeContext{
				EntityType:    "note",
				EntityID:      n.ID,
				Meta:          json.RawMessage(n.Meta),
				Entity:        n,
				ScopeGroupID:  scopeID,
				ParentGroupID: parentID,
				RootGroupID:   rootID,
			}
			template_filters.EnrichMetaContextPresentation(&metaCtx, n)
			if appCtx != nil {
				metaCtx.Relations = template_filters.EntityRelations(appCtx, &metaCtx)
			}
			n.NoteType.CustomHeader = processSlot(n.NoteType.CustomHeader, metaCtx)
			n.NoteType.CustomSidebar = processSlot(n.NoteType.CustomSidebar, metaCtx)
			n.NoteType.CustomSummary = processSlot(n.NoteType.CustomSummary, metaCtx)
			n.NoteType.CustomAvatar = processSlot(n.NoteType.CustomAvatar, metaCtx)
			n.NoteType.CustomDetailFooter = processSlot(n.NoteType.CustomDetailFooter, metaCtx)
			n.NoteType.CustomHoverCard = processSlot(n.NoteType.CustomHoverCard, metaCtx)
			n.NoteType.CustomPanelSummary = processSlot(n.NoteType.CustomPanelSummary, metaCtx)
			n.NoteType.CustomDetailBody = processSlot(n.NoteType.CustomDetailBody, metaCtx)
			n.NoteType.CustomRelatedEntities = processSlot(n.NoteType.CustomRelatedEntities, metaCtx)
			n.NoteType.CustomSidebarFooter = processSlot(n.NoteType.CustomSidebarFooter, metaCtx)
			n.NoteType.CustomCardFooter = processSlot(n.NoteType.CustomCardFooter, metaCtx)
			n.NoteType.CustomCalendarEntry = processSlot(n.NoteType.CustomCalendarEntry, metaCtx)
			metaCtx.MetaSchema = n.NoteType.MetaSchema
			n.NoteType.CustomDetailTitle = processReplacement("CustomDetailTitle", n.NoteType.CustomDetailTitle, metaCtx)
			n.NoteType.CustomDetailDescription = processReplacement("CustomDetailDescription", n.NoteType.CustomDetailDescription, metaCtx)
			n.NoteType.CustomCardTitle = processReplacement("CustomCardTitle", n.NoteType.CustomCardTitle, metaCtx)
			n.NoteType.CustomCardDescription = processReplacement("CustomCardDescription", n.NoteType.CustomCardDescription, metaCtx)
			n.NoteType.CustomCSS = shortcodes.Process(cssCtx, shortcodes.JoinCSS(n.NoteType.TemplateCSSParts()...), metaCtx, pluginRenderer, executor)
		}
	}
}

// registerJobCenterRoutes keeps the new HTML surfaces unreachable until the
// complete-kind cutover. Task 17 flips the shared gate after its inventory passes.
func registerJobCenterRoutes(router *mux.Router, appContext *application_context.MahresourcesContext, enabled bool) {
	if !enabled {
		return
	}
	routes := map[string]templateInformation{
		"/jobs": {adaptTemplate(template_context_providers.JobCenterListContextProvider), "listJobs.tpl", http.MethodGet},
		"/job":  {adaptTemplate(template_context_providers.JobDetailContextProvider), "displayJob.tpl", http.MethodGet},
	}
	for path, templateInfo := range routes {
		info := templateInfo
		contextForRequest := func(request *http.Request) pongo2.Context {
			scoped := scopedCtx(appContext, request)
			return wrapContextWithPlugins(scoped, info.contextFn(scoped))(request)
		}
		handler := compressPage(template_handlers.RenderTemplate(info.templateName, contextForRequest))
		for _, suffix := range []string{"", ".json", ".body"} {
			router.Methods(http.MethodGet).Path(path + suffix).HandlerFunc(handler)
		}
	}
}

func registerRoutes(router *mux.Router, appContext *application_context.MahresourcesContext) {
	for path, templateInfo := range templates {
		info := templateInfo
		// All three response formats share a handler. Build the context per
		// request so each list and detail stays in the caller's subtree.
		scopedCtxFn := func(request *http.Request) pongo2.Context {
			sc := scopedCtx(appContext, request)
			return wrapContextWithPlugins(sc, info.contextFn(sc))(request)
		}

		handler := compressPage(template_handlers.RenderTemplate(info.templateName, scopedCtxFn))
		for _, suffix := range []string{"", ".json", ".body"} {
			router.Methods(info.method).Path(path + suffix).HandlerFunc(handler)
		}
	}
	registerJobCenterRoutes(router, appContext, template_context_providers.JobCenterCutoverEnabled)
	for _, path := range []string{"/downloads", "/downloads.json", "/downloads.body"} {
		router.Methods(http.MethodGet).Path(path).HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			addLegacyJobHeaders(w.Header())
			http.Redirect(w, r, legacyDownloadsLocation(r.URL.Query()), http.StatusFound)
		})
	}

	router.Methods(http.MethodGet).
		Path("/partials/autocompleter").
		HandlerFunc(template_handlers.
			RenderTemplate("partials/form/autocompleter.tpl", wrapContextWithPlugins(appContext, template_context_providers.PartialContextProvider(appContext))))

	// Hover-card preview fragment (Phase 6 item 3). Built against a principal-
	// scoped context so a group-limited user cannot preview entities outside its
	// subtree (fail-closed: out-of-scope IDs resolve to a "Preview unavailable"
	// fragment). GET → capRead via the shared authorization middleware.
	// The card is a tooltip the keyboard cannot enter, so [adjacent]'s links and
	// [calendar]'s month buttons would be unreachable there; they are left out.
	hoverCard := template_handlers.RenderTemplate("partials/hovercard.tpl", func(request *http.Request) pongo2.Context {
		sc := scopedCtx(appContext, request)
		return wrapContextWithPlugins(sc, template_context_providers.HoverCardContextProvider(sc))(request)
	})
	router.Methods(http.MethodGet).
		Path("/hovercard").
		HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			hoverCard(w, request.WithContext(shortcodes.WithinTooltip(request.Context())))
		})

	// The CustomFormGuide of the category just chosen in a create or edit form.
	// Principal-scoped like the hover card, since the guide may hold queries.
	router.Methods(http.MethodGet).
		Path("/formGuide").
		HandlerFunc(template_handlers.RenderTemplate("partials/formGuide.tpl", func(request *http.Request) pongo2.Context {
			sc := scopedCtx(appContext, request)
			return wrapContextWithPlugins(sc, template_context_providers.FormGuideContextProvider(sc))(request)
		}))

	router.Methods(http.MethodGet).Path("/").HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "/dashboard", http.StatusMovedPermanently)
	})

	// Authentication routes. The login page is a standalone template (it must be
	// reachable when logged out, so it is not wrapped with plugin context).
	// One shared rate limiter throttles failed logins from both the web form and
	// the JSON API, and failed current-password checks on POST
	// /v1/account/password (no-op when -login-max-attempts is 0).
	loginLimiter := newLoginRateLimiter(appContext.LoginRateLimit(), appContext.LoginRateWindow())
	// Bounds the audit rows refused sign-ins write, whatever the limiter allows.
	rejectedLogins := newRejectedLoginAudit()
	// Public (browsers probe it before login) and served as a static file, so an
	// anonymous request never falls through to the app-shell 404 page.
	router.Methods(http.MethodGet, http.MethodHead).Path("/favicon.ico").HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, "./public/favicon/favicon.ico")
		})
	router.Methods(http.MethodGet).Path("/login").HandlerFunc(
		template_handlers.RenderTemplate("login.tpl", template_context_providers.LoginContextProvider(appContext)))
	router.Methods(http.MethodPost).Path("/login").HandlerFunc(LoginSubmitHandler(appContext, loginLimiter, rejectedLogins))
	// Signing out is a POST with the session's CSRF token. A GET only renders the
	// form: SameSite=Lax sends the cookie on a cross-site top-level GET, so a GET
	// that ended the session would let any page sign a person out with a link.
	router.Methods(http.MethodGet).Path("/logout").HandlerFunc(
		template_handlers.RenderTemplate("logout.tpl", template_context_providers.LogoutContextProvider(appContext)))
	router.Methods(http.MethodPost).Path("/logout").HandlerFunc(LogoutHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/auth/login").HandlerFunc(APILoginHandler(appContext, loginLimiter, rejectedLogins))
	router.Methods(http.MethodPost).Path("/v1/auth/logout").HandlerFunc(APILogoutHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/auth/me").HandlerFunc(APIMeHandler(appContext))

	// User administration (admin only — enforced by the authz policy).
	router.Methods(http.MethodGet).Path("/v1/users").HandlerFunc(api_handlers.GetUsersHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/users").HandlerFunc(api_handlers.CreateUserHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/user").HandlerFunc(api_handlers.GetUserHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/user").HandlerFunc(api_handlers.UpdateUserHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/user/delete").HandlerFunc(api_handlers.DeleteUserHandler(appContext))

	// Self-service account management (any authenticated user, including guests).
	router.Methods(http.MethodPost).Path("/v1/account/password").HandlerFunc(api_handlers.ChangeOwnPasswordHandler(appContext, credentialAttemptGuard(appContext, loginLimiter)))
	router.Methods(http.MethodGet).Path("/v1/account/tokens").HandlerFunc(api_handlers.ListOwnTokensHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/account/tokens").HandlerFunc(api_handlers.CreateOwnTokenHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/account/tokens/delete").HandlerFunc(api_handlers.RevokeOwnTokenHandler(appContext))
	// Per-user UI settings (server-backed replacement for localStorage prefs).
	router.Methods(http.MethodGet).Path("/v1/account/settings").HandlerFunc(api_handlers.GetUserSettingsHandler(appContext))
	router.Methods(http.MethodPut).Path("/v1/account/settings/{key}").HandlerFunc(api_handlers.SetUserSettingHandler(appContext))
	router.Methods(http.MethodDelete).Path("/v1/account/settings/{key}").HandlerFunc(api_handlers.DeleteUserSettingHandler(appContext))
	router.Methods(http.MethodGet, http.MethodPost).Path("/v1/account/saved-searches").HandlerFunc(api_handlers.SavedSearchHandler(appContext))
	router.Methods(http.MethodPatch, http.MethodDelete).Path("/v1/account/saved-searches/{id}").HandlerFunc(api_handlers.SavedSearchHandler(appContext))

	basicTagWriter := application_context.NewEntityWriter[models.Tag](appContext)
	basicCategoryWriter := application_context.NewEntityWriter[models.Category](appContext)
	basicQueryWriter := application_context.NewEntityWriter[models.Query](appContext)
	basicRelationWriter := application_context.NewEntityWriter[models.GroupRelation](appContext)
	basicRelationTypeWriter := application_context.NewEntityWriter[models.GroupRelationType](appContext)
	basicNoteTypeWriter := application_context.NewEntityWriter[models.NoteType](appContext)
	basicSeriesWriter := application_context.NewEntityWriter[models.Series](appContext)

	router.Methods(http.MethodGet).Path("/v1/notes").HandlerFunc(scopedAPI(appContext, api_handlers.GetNotesHandler))
	router.Methods(http.MethodGet).Path("/v1/notes/meta/keys").HandlerFunc(scopedAPI(appContext, api_handlers.GetNoteMetaKeysHandler))
	router.Methods(http.MethodGet).Path("/v1/note").HandlerFunc(scopedAPI(appContext, api_handlers.GetNoteHandler))
	router.Methods(http.MethodPost).Path("/v1/note").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddNoteHandler))
	router.Methods(http.MethodPost).Path("/v1/note/delete").HandlerFunc(scopedAPI(appContext, api_handlers.GetRemoveNoteHandler))
	router.Methods(http.MethodPost).Path("/v1/note/editName").HandlerFunc(scopedEditName[models.Note](appContext, "note"))
	router.Methods(http.MethodPost).Path("/v1/note/editDescription").HandlerFunc(scopedEditDescription[models.Note](appContext, "note"))
	router.Methods(http.MethodPost).Path("/v1/note/previewDescription").HandlerFunc(scopedPreviewDescription[models.Note](appContext, "note"))
	router.Methods(http.MethodPost).Path("/v1/note/editMeta").HandlerFunc(scopedEditMeta[models.Note](appContext, "note"))
	router.Methods(http.MethodGet).Path("/v1/note/noteTypes").HandlerFunc(api_handlers.GetNoteTypesHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/note/noteType").HandlerFunc(api_handlers.GetAddNoteTypeHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/note/noteType/edit").HandlerFunc(api_handlers.GetAddNoteTypeHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/note/noteType/delete").HandlerFunc(api_handlers.GetRemoveNoteTypeHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/noteType/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.NoteType](basicNoteTypeWriter, "noteType"))
	router.Methods(http.MethodPost).Path("/v1/noteType/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.NoteType](basicNoteTypeWriter, "noteType"))
	router.Methods(http.MethodPost).Path("/v1/noteType/previewDescription").HandlerFunc(scopedPreviewDescription[models.NoteType](appContext, "noteType"))

	// Note sharing routes
	router.Methods(http.MethodPost).Path("/v1/note/share").HandlerFunc(scopedAPI(appContext, api_handlers.GetShareNoteHandler))
	router.Methods(http.MethodDelete).Path("/v1/note/share").HandlerFunc(scopedAPI(appContext, api_handlers.GetUnshareNoteHandler))
	registerNoteAppOwnerRoutes(router, appContext)
	// BH-035: centralized /admin/shares dashboard bulk-revoke endpoint. Accepts
	// form-encoded ids=<noteId> repeats; redirects browser-form consumers back
	// to /admin/shares, answers JSON for Accept: application/json callers.
	router.Methods(http.MethodPost).Path("/v1/admin/shares/bulk-revoke").HandlerFunc(api_handlers.GetBulkUnshareNotesHandler(appContext))

	// Note bulk operations
	router.Methods(http.MethodPost).Path("/v1/notes/addTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddTagsToNotesHandler))
	router.Methods(http.MethodPost).Path("/v1/notes/removeTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetRemoveTagsFromNotesHandler))
	router.Methods(http.MethodPost).Path("/v1/notes/addGroups").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddGroupsToNotesHandler))
	router.Methods(http.MethodPost).Path("/v1/notes/addMeta").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddMetaToNotesHandler))
	router.Methods(http.MethodPost).Path("/v1/notes/delete").HandlerFunc(scopedAPI(appContext, api_handlers.GetBulkDeleteNotesHandler))
	router.Methods(http.MethodPost).Path("/v1/notes/massEdit").HandlerFunc(scopedAPI(appContext, api_handlers.GetMassEditNotesHandler))

	// Block API routes
	router.Methods(http.MethodGet).Path("/v1/note/renderedTextBlocks").HandlerFunc(renderedTextBlocks(appContext))
	router.Methods(http.MethodGet).Path("/v1/note/blocks").HandlerFunc(scopedAPI(appContext, api_handlers.GetBlocksHandler))
	router.Methods(http.MethodGet).Path("/v1/note/block").HandlerFunc(scopedAPI(appContext, api_handlers.GetBlockHandler))
	router.Methods(http.MethodGet).Path("/v1/note/block/types").HandlerFunc(scopedAPI(appContext, api_handlers.GetBlockTypesHandler))
	router.Methods(http.MethodPost).Path("/v1/note/block").HandlerFunc(scopedAPI(appContext, api_handlers.CreateBlockHandler))
	router.Methods(http.MethodPut).Path("/v1/note/block").HandlerFunc(scopedAPI(appContext, api_handlers.UpdateBlockContentHandler))
	router.Methods(http.MethodPatch).Path("/v1/note/block/state").HandlerFunc(scopedAPI(appContext, api_handlers.UpdateBlockStateHandler))
	router.Methods(http.MethodDelete).Path("/v1/note/block").HandlerFunc(scopedAPI(appContext, api_handlers.DeleteBlockHandler))
	router.Methods(http.MethodPost).Path("/v1/note/block/delete").HandlerFunc(scopedAPI(appContext, api_handlers.DeleteBlockHandler))
	router.Methods(http.MethodPost).Path("/v1/note/blocks/reorder").HandlerFunc(scopedAPI(appContext, api_handlers.ReorderBlocksHandler))
	router.Methods(http.MethodPost).Path("/v1/note/blocks/rebalance").HandlerFunc(scopedAPI(appContext, api_handlers.RebalanceBlocksHandler))
	router.Methods(http.MethodGet).Path("/v1/note/block/table/query").HandlerFunc(scopedAPI(appContext, api_handlers.GetTableBlockQueryDataHandler))
	router.Methods(http.MethodGet).Path("/v1/note/block/calendar/events").HandlerFunc(scopedAPI(appContext, api_handlers.GetCalendarBlockEventsHandler))

	router.Methods(http.MethodGet).Path("/v1/groups").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupsHandler))
	router.Methods(http.MethodGet).Path("/v1/groups/meta/keys").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupMetaKeysHandler))
	router.Methods(http.MethodGet).Path("/v1/group").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupHandler))
	router.Methods(http.MethodGet).Path("/v1/group/stats").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupStatsHandler))
	router.Methods(http.MethodGet).Path("/v1/group/parents").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupsParentsHandler))
	router.Methods(http.MethodGet).Path("/v1/group/tree/children").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupTreeChildrenHandler))
	router.Methods(http.MethodPost).Path("/v1/group/clone").HandlerFunc(scopedAPI(appContext, api_handlers.GetDuplicateGroupHandler))
	router.Methods(http.MethodPost).Path("/v1/group").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddGroupHandler))
	router.Methods(http.MethodPost).Path("/v1/group/delete").HandlerFunc(scopedAPI(appContext, api_handlers.GetRemoveGroupHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/addTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddTagsToGroupsHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/removeTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetRemoveTagsFromGroupsHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/addMeta").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddMetaToGroupsHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/delete").HandlerFunc(scopedAPI(appContext, api_handlers.GetBulkDeleteGroupsHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/massEdit").HandlerFunc(scopedAPI(appContext, api_handlers.GetMassEditGroupsHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/merge").HandlerFunc(scopedAPI(appContext, api_handlers.GetMergeGroupsHandler))
	router.Methods(http.MethodPost).Path("/v1/group/editName").HandlerFunc(scopedEditName[models.Group](appContext, "group"))
	router.Methods(http.MethodPost).Path("/v1/group/editDescription").HandlerFunc(scopedEditDescription[models.Group](appContext, "group"))
	router.Methods(http.MethodPost).Path("/v1/group/previewDescription").HandlerFunc(scopedPreviewDescription[models.Group](appContext, "group"))
	router.Methods(http.MethodPost).Path("/v1/group/editMeta").HandlerFunc(scopedEditMeta[models.Group](appContext, "group"))

	router.Methods(http.MethodPost).Path("/v1/relation").HandlerFunc(api_handlers.GetAddRelationHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/relation/delete").HandlerFunc(api_handlers.GetRemoveRelationHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/relationType").HandlerFunc(api_handlers.GetAddGroupRelationTypeHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/relationType/delete").HandlerFunc(api_handlers.GetRemoveRelationTypeHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/relationType/edit").HandlerFunc(api_handlers.GetEditGroupRelationTypeHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/relationTypes").HandlerFunc(scopedAPI(appContext, api_handlers.GetRelationTypesHandler))
	router.Methods(http.MethodPost).Path("/v1/relation/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.GroupRelation](basicRelationWriter, "relation"))
	router.Methods(http.MethodPost).Path("/v1/relation/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.GroupRelation](basicRelationWriter, "relation"))
	router.Methods(http.MethodPost).Path("/v1/relation/previewDescription").HandlerFunc(scopedPreviewDescription[models.GroupRelation](appContext, "relation"))
	router.Methods(http.MethodPost).Path("/v1/relationType/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.GroupRelationType](basicRelationTypeWriter, "relationType"))
	router.Methods(http.MethodPost).Path("/v1/relationType/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.GroupRelationType](basicRelationTypeWriter, "relationType"))
	router.Methods(http.MethodPost).Path("/v1/relationType/previewDescription").HandlerFunc(scopedPreviewDescription[models.GroupRelationType](appContext, "relationType"))

	router.Methods(http.MethodGet).Path("/v1/resource").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/suggestedTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetSuggestedTagsHandler))
	router.Methods(http.MethodGet).Path("/v1/resources").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourcesHandler))
	router.Methods(http.MethodGet).Path("/v1/resources/meta/keys").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceMetaKeysHandler))
	uploadSize := func() int64 { return appContext.Settings().MaxUploadSize() }
	router.Methods(http.MethodPost).Path("/v1/resource").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceUploadHandler(scopedCtx(appContext, r), uploadSize)(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/resource/local").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceAddLocalHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/remote").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceAddRemoteHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/delete").HandlerFunc(scopedAPI(appContext, api_handlers.GetRemoveResourceHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/edit").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceEditHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/view").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceContentHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/display").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceDisplayHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/preview").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceThumbnailHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/preview").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.PostResourceCustomThumbnailHandler(scopedCtx(appContext, r), uploadSize)(w, r)
	})
	router.Methods(http.MethodDelete).Path("/v1/resource/preview").HandlerFunc(scopedAPI(appContext, api_handlers.DeleteResourceCustomThumbnailHandler))
	// Some browser environments cannot send DELETE from forms; provide a POST alias.
	router.Methods(http.MethodPost).Path("/v1/resource/preview/clear").HandlerFunc(scopedAPI(appContext, api_handlers.DeleteResourceCustomThumbnailHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/recalculateDimensions").HandlerFunc(scopedAPI(appContext, api_handlers.GetBulkCalculateDimensionsHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/setDimensions").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceSetDimensionsHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/addTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddTagsToResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/addGroups").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddGroupsToResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/removeTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetRemoveTagsFromResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/replaceTags").HandlerFunc(scopedAPI(appContext, api_handlers.GetReplaceTagsOfResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/addMeta").HandlerFunc(scopedAPI(appContext, api_handlers.GetAddMetaToResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/delete").HandlerFunc(scopedAPI(appContext, api_handlers.GetBulkDeleteResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/massEdit").HandlerFunc(scopedAPI(appContext, api_handlers.GetMassEditResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/merge").HandlerFunc(scopedAPI(appContext, api_handlers.GetMergeResourcesHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/rotate").HandlerFunc(scopedAPI(appContext, api_handlers.GetRotateResourceHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/crop").HandlerFunc(scopedAPI(appContext, api_handlers.GetCropResourceHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/trim").HandlerFunc(scopedAPI(appContext, api_handlers.GetTrimVideoHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/frame").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetSaveVideoFrameHandler(scopedCtx(appContext, r), uploadSize)(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/resource/editName").HandlerFunc(scopedEditName[models.Resource](appContext, "resource"))
	router.Methods(http.MethodPost).Path("/v1/resource/editDescription").HandlerFunc(scopedEditDescription[models.Resource](appContext, "resource"))
	router.Methods(http.MethodPost).Path("/v1/resource/previewDescription").HandlerFunc(scopedPreviewDescription[models.Resource](appContext, "resource"))
	router.Methods(http.MethodPost).Path("/v1/resource/editMeta").HandlerFunc(scopedEditMeta[models.Resource](appContext, "resource"))

	// Version routes
	router.Methods(http.MethodGet).Path("/v1/resource/versions").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetListVersionsHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/version").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetVersionHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/versions").
		HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api_handlers.GetUploadVersionHandler(scopedCtx(appContext, r), uploadSize)(w, r)
		})
	router.Methods(http.MethodPost).Path("/v1/resource/version/restore").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetRestoreVersionHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/version/fork").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetForkVersionHandler))
	router.Methods(http.MethodDelete).Path("/v1/resource/version").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetDeleteVersionHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/version/delete").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetDeleteVersionHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/version/preview").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetVersionThumbnailHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/version/file").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetVersionFileHandler))
	router.Methods(http.MethodPost).Path("/v1/resource/versions/cleanup").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetCleanupVersionsHandler))
	router.Methods(http.MethodPost).Path("/v1/resources/versions/cleanup").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetBulkCleanupVersionsHandler))
	router.Methods(http.MethodGet).Path("/v1/resource/versions/compare").
		HandlerFunc(scopedAPI(appContext, api_handlers.GetCompareVersionsHandler))

	// Series routes
	seriesReader, seriesWriter := appContext.SeriesCRUD()
	seriesFactory := api_handlers.NewCRUDHandlerFactory("series", "series", seriesReader, seriesWriter)
	router.Methods(http.MethodGet).Path("/v1/seriesList").HandlerFunc(seriesFactory.ListHandler())
	// Series is the only entity whose CREATE routes through the generic
	// CRUDHandlerFactory (whose writer captured ctx.db at startup, so a create
	// would stamp CreatedByUserId NULL). Build a request-scoped writer per request
	// so the create runs on a db carrying the acting-user context. List/Get/Delete
	// keep using the startup factory.
	router.Methods(http.MethodPost).Path("/v1/series/create").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scopedReader, scopedWriter := scopedCtx(appContext, r).SeriesCRUD()
		api_handlers.NewCRUDHandlerFactory("series", "series", scopedReader, scopedWriter).CreateHandler()(w, r)
	})
	// Scoped: the series detail preloads its Resources, which must be confined to
	// the caller's subtree (a group-limited principal must not read another
	// tenant's resources through a shared series).
	router.Methods(http.MethodGet).Path("/v1/series").HandlerFunc(scopedAPI(appContext, api_handlers.GetSeriesHandler))
	router.Methods(http.MethodPost).Path("/v1/series").HandlerFunc(api_handlers.GetUpdateSeriesHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/series/delete").HandlerFunc(api_handlers.GetDeleteSeriesHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/series/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.Series](basicSeriesWriter, "series"))
	router.Methods(http.MethodPost).Path("/v1/resource/removeSeries").HandlerFunc(api_handlers.GetRemoveResourceFromSeriesHandler(appContext))

	// Tag routes
	// Tags are global labels, but the most_used_<entity> ordering counts rows, so
	// both reads run on a principal-bound context and a group-limited caller's
	// order counts only what it can see. They confine through the scope root
	// alone (listVisibility) and load no scoped rows, so they skip the subtree
	// allow-list WithPrincipal would materialise on every keystroke. The list
	// reader is rebuilt per request because it captures the visibility when built.
	tagsCtx := func(r *http.Request) *application_context.MahresourcesContext {
		return appContext.WithListVisibilityPrincipal(r.Context(), auth.PrincipalFromContext(r.Context()))
	}
	router.Methods(http.MethodGet).Path("/v1/tags").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scopedReader, scopedWriter := tagsCtx(r).TagCRUD()
		api_handlers.NewCRUDHandlerFactory("tag", "tags", scopedReader, scopedWriter).ListHandler()(w, r)
	})
	// Lean typeahead path: same TagQuery scope as /v1/tags but skips the pagination
	// COUNT (a second full-table scan per keystroke).
	router.Methods(http.MethodGet).Path("/v1/tags/suggest").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetTagsHandler(tagsCtx(r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/tag").HandlerFunc(api_handlers.CreateTagHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/tag/delete").HandlerFunc(api_handlers.GetRemoveTagHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/tag/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.Tag](basicTagWriter, "tag"))
	router.Methods(http.MethodPost).Path("/v1/tag/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.Tag](basicTagWriter, "tag"))
	router.Methods(http.MethodPost).Path("/v1/tag/previewDescription").HandlerFunc(scopedPreviewDescription[models.Tag](appContext, "tag"))
	router.Methods(http.MethodPost).Path("/v1/tags/merge").HandlerFunc(api_handlers.GetMergeTagsHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/tags/delete").HandlerFunc(api_handlers.GetBulkDeleteTagsHandler(appContext))

	// Category routes using factory
	categoryReader, categoryWriter := appContext.CategoryCRUD()
	categoryFactory := api_handlers.NewCRUDHandlerFactory("category", "categories", categoryReader, categoryWriter)
	router.Methods(http.MethodGet).Path("/v1/categories").HandlerFunc(categoryFactory.ListHandler())
	router.Methods(http.MethodPost).Path("/v1/category").HandlerFunc(api_handlers.CreateCategoryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/category/delete").HandlerFunc(api_handlers.GetRemoveCategoryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/category/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.Category](basicCategoryWriter, "category"))
	router.Methods(http.MethodPost).Path("/v1/category/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.Category](basicCategoryWriter, "category"))
	router.Methods(http.MethodPost).Path("/v1/category/previewDescription").HandlerFunc(scopedPreviewDescription[models.Category](appContext, "category"))

	// Resource Category routes using factory
	resourceCategoryReader, resourceCategoryWriter := appContext.ResourceCategoryCRUD()
	resourceCategoryFactory := api_handlers.NewCRUDHandlerFactory("resourceCategory", "resourceCategories", resourceCategoryReader, resourceCategoryWriter)
	basicResourceCategoryWriter := application_context.NewEntityWriter[models.ResourceCategory](appContext)
	router.Methods(http.MethodGet).Path("/v1/resourceCategories").HandlerFunc(resourceCategoryFactory.ListHandler())
	router.Methods(http.MethodPost).Path("/v1/resourceCategory").HandlerFunc(api_handlers.CreateResourceCategoryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/resourceCategory/delete").HandlerFunc(api_handlers.GetRemoveResourceCategoryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/resourceCategory/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.ResourceCategory](basicResourceCategoryWriter, "resourceCategory"))
	router.Methods(http.MethodPost).Path("/v1/resourceCategory/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.ResourceCategory](basicResourceCategoryWriter, "resourceCategory"))
	router.Methods(http.MethodPost).Path("/v1/resourceCategory/previewDescription").HandlerFunc(scopedPreviewDescription[models.ResourceCategory](appContext, "resourceCategory"))

	// Template Revision routes for the three Template Carriers. Reads need the
	// carrier's edit capability too (authz_policy.go, and the operations check it
	// again). The diff route is registered before {number} so it is not read as one.
	for _, carrier := range templateRevisionCarriers {
		base := carrier.apiPrefix + "/revisions"
		router.Methods(http.MethodGet).Path(base).HandlerFunc(api_handlers.GetTemplateRevisionsHandler(carrier.carrierType, appContext))
		router.Methods(http.MethodGet).Path(base + "/diff").HandlerFunc(api_handlers.GetTemplateRevisionDiffHandler(carrier.carrierType, appContext))
		router.Methods(http.MethodGet).Path(base + "/{number}").HandlerFunc(api_handlers.GetTemplateRevisionHandler(carrier.carrierType, appContext))
		router.Methods(http.MethodPost).Path(base + "/{number}/label").HandlerFunc(api_handlers.GetLabelTemplateRevisionHandler(carrier.carrierType, appContext))
		router.Methods(http.MethodPost).Path(base + "/{number}/restore").HandlerFunc(api_handlers.GetRestoreTemplateRevisionHandler(carrier.carrierType, appContext))

		// Concrete schema conflict routes per carrier. Reads are scoped to the
		// caller's subtree (and redact global totals/jobId for scoped principals);
		// POST rechecks require the carrier's edit capability (authz_policy + ctx).
		ct := carrier.carrierType
		router.Methods(http.MethodGet).Path(carrier.apiPrefix + "/schemaConflicts").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api_handlers.GetCarrierSchemaConflictsHandler(ct, scopedCtx(appContext, r))(w, r)
		})
		router.Methods(http.MethodPost).Path(carrier.apiPrefix + "/checkSchemaConflicts").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api_handlers.GetCheckCarrierSchemaConflictsHandler(ct, scopedCtx(appContext, r))(w, r)
		})
	}

	// Single-entity concrete schema conflict endpoints (scoped to caller's subtree).
	for _, ent := range []struct {
		path       string
		entityType string
	}{
		{"/v1/group/schemaConflict", models.SchemaEntityGroup},
		{"/v1/resource/schemaConflict", models.SchemaEntityResource},
		{"/v1/note/schemaConflict", models.SchemaEntityNote},
	} {
		et := ent.entityType
		router.Methods(http.MethodGet).Path(ent.path).HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api_handlers.GetEntitySchemaConflictHandler(et, scopedCtx(appContext, r))(w, r)
		})
	}

	// Template Partial routes (admin-only writes via isTaxonomyPath; reads open)
	basicTemplatePartialWriter := application_context.NewEntityWriter[models.TemplatePartial](appContext)
	router.Methods(http.MethodGet).Path("/v1/templatePartials").HandlerFunc(api_handlers.GetTemplatePartialsHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/templatePartial").HandlerFunc(api_handlers.GetAddTemplatePartialHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/templatePartial/edit").HandlerFunc(api_handlers.GetAddTemplatePartialHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/templatePartial/delete").HandlerFunc(api_handlers.GetRemoveTemplatePartialHandler(appContext))
	// No /editName route: a partial's Name must stay kebab-case, which the
	// generic EntityWriter.UpdateName (ValidateEntityName only) does not enforce.
	// Names change through the full create/update path, which validates.
	router.Methods(http.MethodPost).Path("/v1/templatePartial/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.TemplatePartial](basicTemplatePartialWriter, "templatePartial"))
	router.Methods(http.MethodPost).Path("/v1/templatePartial/previewDescription").HandlerFunc(scopedPreviewDescription[models.TemplatePartial](appContext, "templatePartial"))

	// Starter template presets (static embedded bundles; read-only, open)
	router.Methods(http.MethodGet).Path("/v1/templatePresets").HandlerFunc(api_handlers.GetTemplatePresetsHandler())

	// Query routes using factory
	queryReader, queryWriter := appContext.QueryCRUD()
	queryFactory := api_handlers.NewCRUDHandlerFactory("query", "queries", queryReader, queryWriter)
	router.Methods(http.MethodGet).Path("/v1/queries").HandlerFunc(queryFactory.ListHandler())
	router.Methods(http.MethodGet).Path("/v1/query").HandlerFunc(queryFactory.GetHandler())
	router.Methods(http.MethodPost).Path("/v1/query").HandlerFunc(api_handlers.CreateQueryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/query/delete").HandlerFunc(api_handlers.GetRemoveQueryHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/query/schema").HandlerFunc(scopedAPI(appContext, api_handlers.GetDatabaseSchemaHandler))
	router.Methods(http.MethodPost).Path("/v1/query/run").HandlerFunc(scopedAPI(appContext, api_handlers.GetRunQueryHandler))
	router.Methods(http.MethodPost).Path("/v1/query/editName").HandlerFunc(api_handlers.GetEditEntityNameHandler[models.Query](basicQueryWriter, "query"))
	router.Methods(http.MethodPost).Path("/v1/query/editDescription").HandlerFunc(api_handlers.GetEditEntityDescriptionHandler[models.Query](basicQueryWriter, "query"))
	router.Methods(http.MethodPost).Path("/v1/query/previewDescription").HandlerFunc(scopedPreviewDescription[models.Query](appContext, "query"))

	// MRQL routes
	router.Methods(http.MethodPost).Path("/v1/mrql").HandlerFunc(scopedMRQLAPI(appContext, api_handlers.GetExecuteMRQLHandler))
	router.Methods(http.MethodPost).Path("/v1/mrql/explain").HandlerFunc(scopedMRQLAPI(appContext, api_handlers.GetExplainMRQLHandler))
	router.Methods(http.MethodGet, http.MethodPost).Path("/v1/mrql/export").HandlerFunc(scopedMRQLAPI(appContext, api_handlers.GetExportMRQLHandler))
	router.Methods(http.MethodPost).Path("/v1/mrql/validate").HandlerFunc(scopedMRQLAPI(appContext, api_handlers.GetValidateMRQLHandler))
	router.Methods(http.MethodPost).Path("/v1/mrql/complete").HandlerFunc(scopedMRQLAPI(appContext, api_handlers.GetCompleteMRQLHandler))
	router.Methods(http.MethodPost).Path("/v1/mrql/generate").HandlerFunc(api_handlers.GetGenerateMRQLHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/mrql/saved").HandlerFunc(api_handlers.GetSavedMRQLQueriesHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/mrql/saved").HandlerFunc(api_handlers.GetCreateSavedMRQLQueryHandler(appContext))
	router.Methods(http.MethodPut).Path("/v1/mrql/saved").HandlerFunc(api_handlers.GetUpdateSavedMRQLQueryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/mrql/saved/delete").HandlerFunc(api_handlers.GetDeleteSavedMRQLQueryHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/mrql/saved/run").HandlerFunc(scopedMRQLAPI(appContext, api_handlers.GetRunSavedMRQLQueryHandler))

	// Shortcode editor tooling (docs registry powers lint + autocomplete)
	router.Methods(http.MethodGet).Path("/v1/shortcodes/docs").HandlerFunc(api_handlers.GetShortcodeDocsHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/shortcodes/lint").HandlerFunc(api_handlers.GetShortcodeLintHandler(appContext))

	// On-demand render for [lazy]/[details] deferred blocks. Semantically a read
	// (listed in isReadViaPost → capRead, CSRF-exempt) and scoped so out-of-subtree
	// entities fail closed; the sealed token authenticates the server-authored body and keeps it opaque on the page.
	router.Methods(http.MethodPost).Path("/v1/shortcodes/deferred").HandlerFunc(scopedAPI(appContext, api_handlers.GetDeferredRenderHandler))

	// Live template preview — mounted per carrier so the existing path-prefix
	// authorization applies (category/resourceCategory → admin, noteType → editor),
	// and request-scoped, so the previewed entity and its [mrql] rows stay inside
	// a group-limited principal's subtree.
	router.Methods(http.MethodPost).Path("/v1/category/previewTemplate").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplatePreviewContext) func(http.ResponseWriter, *http.Request) {
		return api_handlers.GetPreviewTemplateHandler(ctx, "group")
	}))
	router.Methods(http.MethodPost).Path("/v1/resourceCategory/previewTemplate").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplatePreviewContext) func(http.ResponseWriter, *http.Request) {
		return api_handlers.GetPreviewTemplateHandler(ctx, "resource")
	}))
	router.Methods(http.MethodPost).Path("/v1/noteType/previewTemplate").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplatePreviewContext) func(http.ResponseWriter, *http.Request) {
		return api_handlers.GetPreviewTemplateHandler(ctx, "note")
	}))

	// Natural-language template generation — mounted per carrier so the existing
	// path-prefix authorization applies (category/resourceCategory → admin,
	// noteType → editor), matching the preview routes above. Request-scoped for
	// the same reason: the prompt carries sample entity values.
	runAccess := templateRunAccessFactory(appContext)
	router.Methods(http.MethodPost).Path("/v1/category/generateTemplate").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplateGenerationContext) func(http.ResponseWriter, *http.Request) {
		return api_handlers.GetGenerateTemplateHandler(ctx, "group", runAccess)
	}))
	router.Methods(http.MethodPost).Path("/v1/resourceCategory/generateTemplate").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplateGenerationContext) func(http.ResponseWriter, *http.Request) {
		return api_handlers.GetGenerateTemplateHandler(ctx, "resource", runAccess)
	}))
	router.Methods(http.MethodPost).Path("/v1/noteType/generateTemplate").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplateGenerationContext) func(http.ResponseWriter, *http.Request) {
		return api_handlers.GetGenerateTemplateHandler(ctx, "note", runAccess)
	}))
	// Template tools: a generation run's read Tools and its reference, one call
	// at a time, for clients that edit templates themselves (the MCP template
	// tools). Mounted under each carrier's prefix, so the role gate is the
	// generate route's.
	for carrier, entityType := range map[string]string{"category": "group", "resourceCategory": "resource", "noteType": "note"} {
		entityType := entityType
		router.Methods(http.MethodPost).Path("/v1/" + carrier + "/templateTool").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplateGenerationContext) func(http.ResponseWriter, *http.Request) {
			return api_handlers.GetTemplateToolHandler(ctx, entityType, runAccess)
		}))
		router.Methods(http.MethodPost).Path("/v1/" + carrier + "/templateGuide").HandlerFunc(scopedAPI(appContext, func(ctx api_handlers.TemplateGenerationContext) func(http.ResponseWriter, *http.Request) {
			return api_handlers.GetTemplateGuideHandler(ctx, entityType, runAccess)
		}))
	}
	// Finish now for a live run. Mounted under each carrier's prefix, so the
	// role gate is the generate route's; it reads no entities, so it takes no
	// request-scoped context, only the client-IP reader.
	for _, carrier := range []string{"category", "resourceCategory", "noteType"} {
		router.Methods(http.MethodPost).Path("/v1/" + carrier + "/generateTemplate/finish").HandlerFunc(api_handlers.GetFinishTemplateRunHandler(appContext))
	}

	// Global Search
	router.Methods(http.MethodGet).Path("/v1/search").HandlerFunc(scopedAPI(appContext, api_handlers.GetGlobalSearchHandler))
	router.Methods(http.MethodGet).Path("/v1/entity-picker").HandlerFunc(scopedAPI(appContext, api_handlers.GetEntityPickerHandler))
	router.Methods(http.MethodGet).Path("/v1/entity-picker/resolve").HandlerFunc(scopedAPI(appContext, api_handlers.GetEntityPickerResolveHandler))

	// Download Queue (background remote downloads)
	// Submit runs on a request-scoped context so a group-limited principal can
	// only target groups inside its subtree, refused before the transfer rather
	// than when the worker creates the resource as the submitter. Retry and
	// resume run scoped for the same reason: both hand the original payload back
	// to the worker, so both re-check it against the principal pressing the
	// button rather than trusting what was allowed once.
	router.Methods(http.MethodPost).Path("/v1/download/submit").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadSubmitHandler)))
	router.Methods(http.MethodGet).Path("/v1/download/queue").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadQueueHandler)))
	router.Methods(http.MethodPost).Path("/v1/download/cancel").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadCancelHandler)))
	router.Methods(http.MethodPost).Path("/v1/download/pause").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadPauseHandler)))
	router.Methods(http.MethodPost).Path("/v1/download/resume").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadResumeHandler)))
	router.Methods(http.MethodPost).Path("/v1/download/retry").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadRetryHandler)))
	router.Methods(http.MethodGet).Path("/v1/download/events").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := newCurrentJobEventsContext(appContext, r)
		legacyJobHandler(api_handlers.GetDownloadEventsHandler(current))(w, r)
	})

	// Jobs routes (new canonical paths — download routes above kept as aliases)
	router.Methods(http.MethodPost).Path("/v1/jobs/download/submit").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadSubmitHandler)))
	router.Methods(http.MethodGet).Path("/v1/jobs/queue").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadQueueHandler)))
	router.Methods(http.MethodPost).Path("/v1/jobs/cancel").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadCancelHandler)))
	router.Methods(http.MethodPost).Path("/v1/jobs/pause").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadPauseHandler)))
	router.Methods(http.MethodPost).Path("/v1/jobs/resume").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadResumeHandler)))
	router.Methods(http.MethodPost).Path("/v1/jobs/retry").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadRetryHandler)))
	router.Methods(http.MethodGet).Path("/v1/jobs/events").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Both wire formats read through the request's credential as it stands at
		// each read, not as it stood when the connection opened.
		current := newCurrentJobEventsContext(appContext, r)
		handler := api_handlers.GetJobsEventsHandler(current, current, canonicalJobAPICutoverComplete)
		if r.URL.Query().Get("version") == "2" {
			handler(w, r)
			return
		}
		legacyJobHandler(handler)(w, r)
	})
	router.Methods(http.MethodGet).Path("/v1/jobs/get").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetDownloadJobHandler)))
	// Finding 40: the jobs panel had no way to dismiss a finished job.
	router.Methods(http.MethodPost).Path("/v1/jobs/clearCompleted").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetJobsClearCompletedHandler)))
	registerCanonicalJobRoutes(router, appContext, canonicalJobAPICutoverComplete)

	// Download history — the durable record behind /downloads. Retry runs on a
	// request-scoped context for the same reason submit does: it enqueues a
	// download, and the stored payload has to clear the retrying principal's own
	// scope check before it can run again.
	router.Methods(http.MethodGet).Path("/v1/downloads").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyJobHandler(api_handlers.GetDownloadHistoryListHandler(scopedCtx(appContext, r)))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/downloads/retry").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyJobHandler(api_handlers.GetDownloadHistoryRetryHandler(scopedCtx(appContext, r)))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/downloads/delete").HandlerFunc(legacyJobHandler(api_handlers.GetDownloadHistoryDeleteHandler(appContext)))

	// Resource Reductions. Every one of these runs on a request-scoped context:
	// a Reduction's Extent, its plan and its apply all reach Resources, and a
	// subtree-confined principal must see and act on only its own — re-checked
	// against the *current* principal, because a scoped user's subtree can change
	// after a Reduction is created.
	router.Methods(http.MethodGet).Path("/v1/reductions").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionListHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionCreateHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction/edit").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionEditHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction/delete").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionDeleteHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction/compute").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionComputeHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction/cluster").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionOverrideHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction/clusters").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionBulkHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodGet).Path("/v1/reduction/members").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionMembersHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/reduction/apply").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetResourceReductionApplyHandler(scopedCtx(appContext, r))(w, r)
	})

	// Group exports
	router.Methods(http.MethodPost).Path("/v1/groups/export/estimate").HandlerFunc(scopedAPI(appContext, api_handlers.GetExportEstimateHandler))
	router.Methods(http.MethodPost).Path("/v1/groups/export").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Scope the context so a group-limited principal can only export groups in
		// its subtree; the background export job inherits the scoped context.
		api_handlers.GetExportSubmitHandler(scopedCtx(appContext, r), appContext.GetDefaultFs())(w, r)
	})
	router.Methods(http.MethodGet).Path("/v1/exports/{jobId}/download").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Scope the context so the download handler can enforce job ownership.
		api_handlers.GetExportDownloadHandler(scopedCtx(appContext, r), appContext.GetDefaultFs())(w, r)
	})

	// Group imports. Import creates new top-level groups, which a group-limited
	// principal could not place inside its subtree, so the whole import surface
	// is denied to scoped users/guests (fail-closed); unscoped users, editors,
	// and admins import as before.
	router.Methods(http.MethodPost).Path("/v1/groups/import/parse").HandlerFunc(denyScopedPrincipal(api_handlers.GetImportParseHandler(appContext, func() int64 { return appContext.Settings().MaxImportSize() })))
	router.Methods(http.MethodGet).Path("/v1/imports/{jobId}/plan").HandlerFunc(denyScopedPrincipal(api_handlers.GetImportPlanHandler(appContext)))
	router.Methods(http.MethodDelete).Path("/v1/imports/{jobId}").HandlerFunc(denyScopedPrincipal(api_handlers.GetImportDeleteHandler(appContext)))
	router.Methods(http.MethodPost).Path("/v1/imports/{jobId}/apply").HandlerFunc(denyScopedPrincipal(api_handlers.GetImportApplyHandler(appContext)))
	router.Methods(http.MethodGet).Path("/v1/imports/{jobId}/result").HandlerFunc(denyScopedPrincipal(api_handlers.GetImportResultHandler(appContext)))

	// Plugin action routes. The run handler is request-scoped so a group-limited
	// principal can only target entities inside its subtree.
	router.Methods(http.MethodGet).Path("/v1/plugin/actions").HandlerFunc(api_handlers.GetPluginActionsHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/plugin/displayTypes").HandlerFunc(api_handlers.GetPluginDisplayTypesHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/plugin/metaEditors").HandlerFunc(api_handlers.GetPluginMetaEditorsHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/jobs/action/run").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetActionRunHandler)))
	router.Methods(http.MethodGet).Path("/v1/jobs/action/job").HandlerFunc(legacyJobHandler(scopedAPI(appContext, api_handlers.GetActionJobHandler)))

	// Logs (read-only)
	router.Methods(http.MethodGet).Path("/v1/logs").HandlerFunc(api_handlers.GetLogEntriesHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/log").HandlerFunc(api_handlers.GetLogEntryHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/logs/entity").HandlerFunc(api_handlers.GetEntityHistoryHandler(appContext))

	// Admin stats routes
	router.Methods(http.MethodGet).Path("/v1/admin/server-stats").HandlerFunc(api_handlers.GetServerStatsHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/admin/jobs/migration-readiness").HandlerFunc(api_handlers.GetJobMigrationReadinessHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/admin/data-stats").HandlerFunc(api_handlers.GetDataStatsHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/admin/data-stats/expensive").HandlerFunc(api_handlers.GetExpensiveStatsHandler(appContext))

	// Admin similarity maintenance jobs (image similarity v2)
	// Request-scoped, because the durable Job the recompute accepts records the person
	// who asked for it as its owner and actor: the singleton's principal is the implicit
	// super-user, and a Job created from it would name nobody.
	router.Methods(http.MethodPost).Path("/v1/admin/similarity/recompute").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetRecomputeSimilaritiesHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodPost).Path("/v1/admin/similarity/retry-failed").HandlerFunc(api_handlers.GetRetryFailedHashesHandler(appContext))

	// Admin runtime settings routes
	router.Methods(http.MethodGet).Path("/v1/admin/settings/metadata-index-status").HandlerFunc(api_handlers.GetMetadataIndexStatusHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/admin/settings/ai-profiles").HandlerFunc(api_handlers.GetAIProfilesHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/admin/settings").HandlerFunc(api_handlers.GetListSettingsHandler(appContext))
	router.Methods(http.MethodPut).Path("/v1/admin/settings").HandlerFunc(api_handlers.GetUpdateSettingsHandler(appContext))
	router.Methods(http.MethodPut).Path("/v1/admin/settings/{key}").HandlerFunc(api_handlers.GetSetSettingHandler(appContext))
	router.Methods(http.MethodDelete).Path("/v1/admin/settings/{key}").HandlerFunc(api_handlers.GetResetSettingHandler(appContext))

	// Timeline routes
	router.Methods(http.MethodGet).Path("/v1/resources/timeline").HandlerFunc(scopedAPI(appContext, api_handlers.GetResourceTimelineHandler))
	router.Methods(http.MethodGet).Path("/v1/notes/timeline").HandlerFunc(scopedAPI(appContext, api_handlers.GetNoteTimelineHandler))
	router.Methods(http.MethodGet).Path("/v1/groups/timeline").HandlerFunc(scopedAPI(appContext, api_handlers.GetGroupTimelineHandler))
	router.Methods(http.MethodGet).Path("/v1/tags/timeline").HandlerFunc(api_handlers.GetTagTimelineHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/categories/timeline").HandlerFunc(api_handlers.GetCategoryTimelineHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/queries/timeline").HandlerFunc(api_handlers.GetQueryTimelineHandler(appContext))

	// Plugin management API
	router.Methods(http.MethodGet).Path("/v1/plugins/manage").HandlerFunc(api_handlers.GetPluginsManageHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/plugin/command-runs").HandlerFunc(api_handlers.GetPluginCommandRunsHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/plugin/command-run").HandlerFunc(api_handlers.GetPluginCommandRunHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/command-run/cancel").HandlerFunc(api_handlers.GetPluginCommandRunCancelHandler(appContext))
	// Request-scoped, because enabling is where the operator's identity is
	// recorded onto the plugin's schedule rows: it is the only moment both
	// exist, since init() runs with its Lua context removed and EnablePlugin
	// takes no actor. On the unscoped singleton the sync asks who is acting and
	// is told nobody, which under -auth resolves to NULL by design — and an
	// unowned schedule row is never claimed. See
	// TestPluginEnableThroughTheRouterRecordsTheOperator.
	router.Methods(http.MethodPost).Path("/v1/plugin/enable").HandlerFunc(scopedAPI(appContext, api_handlers.GetPluginEnableHandler))
	router.Methods(http.MethodPost).Path("/v1/plugin/scopedAccess").HandlerFunc(api_handlers.GetPluginScopedAccessHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/plugin/schedules").HandlerFunc(api_handlers.GetPluginSchedulesHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/schedule/run").HandlerFunc(api_handlers.GetPluginScheduleRunHandler(appContext))
	router.Methods(http.MethodGet).Path("/v1/plugin/scheduled-downloads").HandlerFunc(api_handlers.GetPluginScheduledDownloadsHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/scheduled-downloads/cancel").HandlerFunc(api_handlers.GetPluginScheduledDownloadCancelHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/disable").HandlerFunc(api_handlers.GetPluginDisableHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/settings").HandlerFunc(api_handlers.GetPluginSettingsHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/purge-data").HandlerFunc(api_handlers.GetPluginPurgeDataHandler(appContext))
	// Installing and updating from git. Update is request-scoped for the same
	// reason enable is: reloading an enabled plugin enables it again, and the
	// schedules it declares are recorded against the operator who did that.
	router.Methods(http.MethodPost).Path("/v1/plugin/install").HandlerFunc(api_handlers.GetPluginInstallHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/check-updates").HandlerFunc(api_handlers.GetPluginCheckUpdatesHandler(appContext))
	router.Methods(http.MethodPost).Path("/v1/plugin/update").HandlerFunc(scopedAPI(appContext, api_handlers.GetPluginUpdateHandler))
	router.Methods(http.MethodPost).Path("/v1/plugin/uninstall").HandlerFunc(api_handlers.GetPluginUninstallHandler(appContext))

	// Plugin block render endpoint (must be before the catch-all). Request-scoped
	// so a group-limited principal can only render blocks whose owning note is in
	// its subtree (GetBlock/GetNote enforce visibility on the scoped context).
	router.Methods(http.MethodPost).Path("/v1/plugins/block/render-batch").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetPluginBlockBatchRenderHandler(scopedCtx(appContext, r))(w, r)
	})
	router.Methods(http.MethodGet).Path("/v1/plugins/{pluginName}/block/render").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api_handlers.GetPluginBlockRenderHandler(scopedCtx(appContext, r))(w, r)
	})

	// Plugin display render endpoint (must be before the catch-all)
	router.Methods(http.MethodPost).Path("/v1/plugins/{pluginName}/display/render").HandlerFunc(
		api_handlers.GetPluginDisplayRenderHandler(appContext),
	)

	// Plugin metadata editor render endpoint (must be before the catch-all)
	router.Methods(http.MethodPost).Path("/v1/plugins/{pluginName}/meta-editor/render").HandlerFunc(
		api_handlers.GetPluginMetaEditorRenderHandler(appContext),
	)

	// A plugin's requests to an AI provider (must be before the catch-all)
	registerPluginAgentRoutes(router, appContext)
	registerAssistantRoutes(router, appContext)

	// Plugin JSON API endpoints (handler validates methods and returns JSON errors)
	router.PathPrefix("/v1/plugins/").HandlerFunc(api_handlers.PluginAPIHandler(appContext))

	// Plugin management page
	manageCtxFn := wrapContextWithPlugins(appContext, template_context_providers.PluginManageContextProvider(appContext))
	router.Methods(http.MethodGet).Path("/plugins/manage").
		HandlerFunc(template_handlers.RenderTemplate("managePlugins.tpl", manageCtxFn))

	// Plugin static assets. Registered BEFORE the page catch-all below, which
	// matches every path under /plugins/, so GET and HEAD requests for a page
	// path under public/ reach the asset route instead. A page at exactly
	// "public" is not shadowed. See registerPluginAssetRoute.
	registerPluginAssetRoute(router, appContext)

	// Plugin pages
	pm := appContext.PluginManager()
	if pm != nil {
		// The directory and the trailing-slash redirect sit before the prefix
		// catch-all below, which would otherwise take /plugins/ as a plugin
		// with an empty name. /plugins/manage was registered above, so it
		// still wins over the catch-all.
		directoryCtxFn := wrapContextWithPlugins(appContext, pluginDirectoryContextProvider(appContext, pm))
		directoryHandler := compressPage(template_handlers.RenderTemplate("pluginDirectory.tpl", directoryCtxFn))
		for _, suffix := range []string{"", ".json", ".body"} {
			router.Methods(http.MethodGet).Path("/plugins" + suffix).HandlerFunc(directoryHandler)
		}
		router.Methods(http.MethodGet).Path("/plugins/").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/plugins", http.StatusMovedPermanently)
		})

		pluginCtxFn := wrapContextWithPlugins(appContext, template_context_providers.PluginPageContextProvider(pm))
		router.Methods(http.MethodGet, http.MethodPost).
			PathPrefix("/plugins/").
			HandlerFunc(template_handlers.RenderTemplate("pluginPage.tpl", pluginCtxFn))
	}
}

// registerCanonicalJobRoutes adds the canonical Job Center API only after the
// rollout gate passes. The boolean is explicit so route metadata can be tested
// without making the endpoints externally available in earlier releases.
func registerCanonicalJobRoutes(router *mux.Router, appContext *application_context.MahresourcesContext, enabled bool) {
	if !enabled {
		return
	}
	// Register static paths before /{id}, which can otherwise capture names such
	// as "summary". Compatibility aliases above retain their existing routing.
	router.Methods(http.MethodPost).Path("/v1/jobs/summary/export").HandlerFunc(scopedAPI(appContext, api_handlers.GetJobSummaryExportHandler))
	router.Methods(http.MethodGet).Path("/v1/jobs/summary").HandlerFunc(scopedAPI(appContext, api_handlers.GetJobSummaryHandler))
	router.Methods(http.MethodPost).Path("/v1/jobs/commands/{command}").HandlerFunc(scopedAPI(appContext, api_handlers.GetBulkJobCommandHandler))
	router.Methods(http.MethodGet).Path("/v1/jobs").HandlerFunc(scopedAPI(appContext, api_handlers.GetJobListHandler))
	router.Methods(http.MethodGet).Path("/v1/jobs/{id}/events").HandlerFunc(scopedAPI(appContext, api_handlers.GetJobTimelineHandler))
	router.Methods(http.MethodGet).Path("/v1/jobs/{id}/outputs").HandlerFunc(scopedAPI(appContext, api_handlers.GetJobOutputHandler))
	router.Methods(http.MethodPost).Path("/v1/jobs/{id}/commands/{command}").HandlerFunc(scopedAPI(appContext, api_handlers.GetJobCommandHandler))
	router.Methods(http.MethodGet).Path("/v1/jobs/{id}").MatcherFunc(notARouteName(jobRouteNames(router))).
		HandlerFunc(scopedAPI(appContext, api_handlers.GetJobDetailHandler))
}

// jobRouteNames collects the names the routes registered so far give a single
// segment under /v1/jobs/ (cancel, pause, queue, ...).
func jobRouteNames(router *mux.Router) map[string]bool {
	names := map[string]bool{}
	_ = router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		template, err := route.GetPathTemplate()
		if err != nil {
			return nil
		}
		name, ok := strings.CutPrefix(template, "/v1/jobs/")
		if ok && name != "" && !strings.ContainsAny(name, "/{}") {
			names[name] = true
		}
		return nil
	})
	return names
}

// notARouteName keeps /v1/jobs/{id} from reading a route's own name as a Job id.
// A GET of a name whose route takes only POST (/v1/jobs/cancel) is a wrong method,
// answered as every other wrong method on the API is, not "job not found".
func notARouteName(names map[string]bool) mux.MatcherFunc {
	return func(request *http.Request, _ *mux.RouteMatch) bool {
		return !names[strings.TrimPrefix(request.URL.Path, "/v1/jobs/")]
	}
}
