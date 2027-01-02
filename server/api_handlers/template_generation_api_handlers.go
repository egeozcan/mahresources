package api_handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"mahresources/application_context"
	"mahresources/auth"
	"mahresources/constants"
	"mahresources/models"
	"mahresources/models/query_models"
	"mahresources/plugin_system"
	"mahresources/server/http_utils"
	"mahresources/shortcodes"
)

// templateGenerateSharedSlots are the slot fields every carrier has, in a stable
// order. templateGenerateCarrierSlots adds the ones whose render surface exists
// for a single carrier only: there is no group table view, no note lightbox and
// no resource share page, so those fields are not on the other two models and generating one would
// produce markup with nowhere to go.
var templateGenerateSharedSlots = []string{
	"CustomHeader", "CustomDetailFooter", "CustomSidebar", "CustomSummary", "CustomAvatar",
	"CustomHoverCard", "CustomPanelSummary", "CustomListHeader", "CustomListFooter", "CustomMRQLResult", "CustomEntityPickerResult",
	"CustomDetailTitle", "CustomDetailDescription", "CustomCardTitle", "CustomCardDescription",
	"CustomDetailBody", "CustomRelatedEntities", "CustomSidebarFooter", "CustomCardFooter", "CustomCalendarEntry", "CustomListEmpty", "CustomFormGuide",
	"CustomCSS",
}

var templateGenerateCarrierSlots = map[string][]string{
	"group":    {"CustomOwnEntities", "CustomStatistics"},
	"resource": {"CustomPreview", "CustomLightbox", "CustomCell", "CustomCellHeader", "CustomDetailPreview", "CustomCardPreview"},
	"note":     {"CustomShareHeader", "CustomShareFooter"},
}

// templateGenerateBundleSlots is the ordered slot list a whole-template
// ("bundle") generation fills for one carrier.
func templateGenerateBundleSlots(entityType string) []string {
	extra := templateGenerateCarrierSlots[entityType]
	slots := make([]string, 0, len(templateGenerateSharedSlots)+len(extra))
	slots = append(slots, templateGenerateSharedSlots...)
	slots = append(slots, extra...)
	for _, slot := range append([]string(nil), slots...) {
		if !strings.HasSuffix(slot, "CSS") {
			slots = append(slots, slot+"CSS")
		}
	}
	return slots
}

// templateGenerateSelectedSlots validates a bundle request's section selection
// and expands it for the generator: each selected HTML slot followed by its CSS
// companion, in the carrier's own order whatever order the client sent, then
// CustomCSS. A present but empty list, a companion, an unknown name and a
// CustomCSS-only selection are errors: CustomCSS only ever gains the new rules a
// fan-out plans for its sections, so a selection without a section has nothing
// to add them to (the CustomCSS slot has its own Generate button).
func templateGenerateSelectedSlots(entityType string, selected []string) ([]string, error) {
	if len(selected) == 0 {
		return nil, errors.New("slots must name at least one section; omit it to let the generator choose")
	}
	picked := map[string]bool{}
	for _, name := range selected {
		name = strings.TrimSpace(name)
		switch {
		case name == "CustomCSS":
		case strings.HasSuffix(name, "CSS") && templateGenerateSlotAllowed(entityType, name):
			return nil, fmt.Errorf("%s is the companion of %s; select %s and it is generated with it", name, strings.TrimSuffix(name, "CSS"), strings.TrimSuffix(name, "CSS"))
		case !templateGenerateSlotAllowed(entityType, name):
			return nil, fmt.Errorf("unknown section %q for this template", name)
		}
		picked[name] = true
	}
	var slots []string
	for _, slot := range templateGenerateBundleSlots(entityType) {
		if !strings.HasSuffix(slot, "CSS") && picked[slot] {
			slots = append(slots, slot, slot+"CSS")
		}
	}
	if len(slots) == 0 {
		return nil, errors.New("slots must include a section; CustomCSS alone has nothing to add its rules to, use the CustomCSS slot's own Generate button")
	}
	if picked["CustomCSS"] {
		slots = append(slots, "CustomCSS")
	}
	return slots, nil
}

// templateGenerateSlotAllowed reports whether a single-slot generation may
// target this slot on this carrier.
func templateGenerateSlotAllowed(entityType, slot string) bool {
	for _, s := range templateGenerateBundleSlots(entityType) {
		if s == slot {
			return true
		}
	}
	return false
}

// maxTemplatePartialsForPrompt caps how many partial names are injected into the
// generation prompt.
const maxTemplatePartialsForPrompt = 200

// Plugin documentation is authored outside the application binary. Keep a
// malicious or accidentally enormous enabled-plugin catalogue from exhausting
// the provider context. Entries are included whole or omitted whole, so the
// model never receives a misleading partial attribute contract. Built-in docs
// are trusted source and sit outside this budget.
const maxPluginShortcodePromptBytes = 128 << 10

// maxPluginContextPromptBytes independently caps the enabled-plugin and note
// block reference. Block schemas and defaults are plugin-authored and can be
// large, so each plugin's context is included whole or omitted whole.
const maxPluginContextPromptBytes = 128 << 10

// The enabled plugins' x-display values go into the MetaSchema prompt. They
// are plugin-authored, so the list is bounded: entries are kept whole, in sorted
// order, up to these limits.
const (
	maxPromptDisplayTypes     = 100
	maxPromptDisplayTypeBytes = 8 << 10
)

// capDisplayTypes keeps the leading whole entries of a sorted list within the
// prompt limits and reports whether any were left out.
func capDisplayTypes(types []string) (kept []string, truncated bool) {
	used := 0
	for _, t := range types {
		if len(kept) == maxPromptDisplayTypes || used+len(t) > maxPromptDisplayTypeBytes {
			return kept, true
		}
		kept = append(kept, t)
		used += len(t)
	}
	return kept, false
}

type templateGenerateRequest struct {
	Target     string `json:"target" schema:"target"`
	Mode       string `json:"mode" schema:"mode"`
	Slot       string `json:"slot" schema:"slot"`
	Content    string `json:"content" schema:"content"`
	MetaSchema string `json:"metaSchema" schema:"metaSchema"` // current, possibly unsaved, schema editor value
	Prompt     string `json:"prompt" schema:"prompt"`
	CategoryID uint   `json:"categoryId" schema:"categoryId"`
	EntityID   uint   `json:"entityId" schema:"entityId"`
	// Name, Description and SectionConfig are the category form's current,
	// possibly unsaved, values; empty falls back to the saved category.
	Name          string `json:"name" schema:"name"`
	Description   string `json:"description" schema:"description"`
	SectionConfig string `json:"sectionConfig" schema:"sectionConfig"`
	// SiblingSlots is a JSON object of the form's current slot values by
	// field name. A key that is present wins over the saved value, even empty.
	SiblingSlots string `json:"siblingSlots" schema:"siblingSlots"`
	// DryRun returns the disclosure (what would be sent, and its
	// groundingHash) and calls no provider.
	DryRun bool `json:"dryRun" schema:"dryRun"`
	// GroundingHash is the hash of the disclosure the user approved; a real
	// request without it is refused.
	GroundingHash string `json:"groundingHash" schema:"groundingHash"`
	// Slots selects the sections of a whole-template (bundle) request: HTML
	// slot fields, each generated with its CSS companion, and CustomCSS. Omitted
	// lets the generator choose; a present list is forced.
	Slots []string `json:"slots" schema:"slots"`
	// PreviewMRQL and PreviewPlugins are the run's two opt-ins (harness mode):
	// previews execute [mrql] queries, previews run plugin shortcodes read-only.
	// Both default to off, are part of the Disclosure and so of its hash, and
	// are ignored by classic mode.
	PreviewMRQL    bool `json:"previewMRQL" schema:"previewMRQL"`
	PreviewPlugins bool `json:"previewPlugins" schema:"previewPlugins"`
	// PrivacyOff turns Privacy mode off for this request. It is a negative name
	// so that a client that omits it, whose zero value is false, gets Privacy
	// mode. The administrator setting ai_template_privacy_mode=always refuses
	// it. Privacy mode applies in both generation modes.
	PrivacyOff bool `json:"privacyOff" schema:"privacyOff"`
}

// TemplateRunAccessFactory returns, for one request, a function that re-checks
// the request's credential under the context it is given and returns an
// application context bound to the same principal. It returns
// application_context.ErrTemplateRunAccessChanged (possibly wrapped) when the
// credential is no longer valid or its role or scope changed. It lives in
// server because credential resolution is private to that package.
type TemplateRunAccessFactory func(r *http.Request) func(ctx context.Context) (*application_context.MahresourcesContext, error)

// GetGenerateTemplateHandler handles POST /v1/{category|resourceCategory|noteType}/generateTemplate.
// entityType selects the carrier ("group", "resource", or "note"). It assembles
// grounding (MetaSchema, a sample entity's Meta, the shortcode docs, partial
// names) and asks the template generator to draft a slot / metaschema / whole
// template. Mounted under the taxonomy/editor path prefixes, so it inherits the
// same capability gate as saving the corresponding template (admin for
// category/resourceCategory, editor for noteType).
//
// access rebuilds the request's access under a run's own context (see
// TemplateRunAccessFactory). The harness executor and the handler's final
// check before releasing a Draft call it. Nil is allowed for callers that never
// start a harness run; a run then cannot see its access change.
func GetGenerateTemplateHandler(ctx TemplateGenerationContext, entityType string, access TemplateRunAccessFactory) func(http.ResponseWriter, *http.Request) {
	return func(writer http.ResponseWriter, request *http.Request) {
		var req templateGenerateRequest
		if err := tryFillStructValuesFromRequest(&req, request); err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Prompt) == "" {
			http_utils.HandleError(errors.New("prompt is required"), writer, request, http.StatusBadRequest)
			return
		}

		target := strings.TrimSpace(req.Target)
		if target == "" {
			target = application_context.TemplateTargetSlot
		}
		switch target {
		case application_context.TemplateTargetSlot, "cluster":
			if !templateGenerateSlotAllowed(entityType, req.Slot) {
				http_utils.HandleError(errors.New("unknown template slot"), writer, request, http.StatusBadRequest)
				return
			}
		case application_context.TemplateTargetMetaSchema, application_context.TemplateTargetBundle:
			// no slot required
		default:
			http_utils.HandleError(errors.New("unknown generation target"), writer, request, http.StatusBadRequest)
			return
		}

		var selectedSlots []string
		if req.Slots != nil {
			if target != application_context.TemplateTargetBundle {
				http_utils.HandleError(errors.New("slots applies only to a whole-template (bundle) request"), writer, request, http.StatusBadRequest)
				return
			}
			var err error
			if selectedSlots, err = templateGenerateSelectedSlots(entityType, req.Slots); err != nil {
				http_utils.HandleError(err, writer, request, http.StatusBadRequest)
				return
			}
		}

		if ctx.TemplateGenerator() == nil {
			http_utils.HandleError(errors.New("template generation is not configured"), writer, request, http.StatusServiceUnavailable)
			return
		}
		if !req.DryRun && strings.TrimSpace(req.GroundingHash) == "" {
			http_utils.HandleError(application_context.ErrTemplateGenerationGroundingRequired, writer, request, http.StatusBadRequest)
			return
		}
		// One settings snapshot drives the refusal, the grounding, the Disclosure
		// and the run, so a mode change while grounding is paused changes none
		// of them.
		prep, err := ctx.PrepareTemplateGeneration()
		if err != nil {
			writeTemplateGenerationError(writer, request, err)
			return
		}
		generator := prep.Generator
		harness := prep.GenerationMode == application_context.TemplateGenerationModeHarness
		// Privacy mode is on unless this request turns it off. Both refusals come
		// before any grounding read, so nothing is loaded for a refused request.
		privacyLocked := prep.PrivacyMode == application_context.TemplatePrivacyModeAlways
		privacyOn := !req.PrivacyOff
		if privacyLocked && req.PrivacyOff {
			//lint:ignore ST1005 the message is shown to the user as written
			http_utils.HandleError(errors.New("Privacy mode is required on this server"), writer, request, http.StatusBadRequest)
			return
		}
		if privacyOn && req.PreviewPlugins {
			http_utils.HandleError(errors.New("plugin previews are not available in Privacy mode"), writer, request, http.StatusBadRequest)
			return
		}
		principal := auth.PrincipalFromContext(request.Context())
		// A run reads live data over many Turns. A group-limited account could
		// have an entity moved out of its subtree mid-run after earlier Turns put
		// its content in the conversation, so such an account cannot start one.
		// Refused before any provider call, a dry run included.
		if harness && (principal.IsScoped() || principal.RequiresScope()) {
			//lint:ignore ST1005 the message is shown to the user as written
			http_utils.HandleError(errors.New("Generation runs are not available to group-limited accounts"), writer, request, http.StatusForbidden)
			return
		}
		// A dry run calls no provider, so it has its own limiter and reviewing
		// does not use up generation slots.
		key := GenerationRateKey(ctx, request)
		if req.DryRun {
			if !ctx.TemplateDisclosureRateLimiter().Allow(key, time.Now()) {
				http_utils.HandleError(errors.New("template generation review rate limit exceeded"), writer, request, http.StatusTooManyRequests)
				return
			}
		} else if !ctx.TemplateGenerationRateLimiter().Allow(key, time.Now()) {
			http_utils.HandleError(errors.New("template generation rate limit exceeded"), writer, request, http.StatusTooManyRequests)
			return
		}
		// Rebase before the first grounding read, so leaving the editor during
		// grounding cancels those reads and no provider is called.
		var runCtx *application_context.MahresourcesContext
		if harness {
			runCtx = ctx.WithParentContext(request.Context())
			ctx = runCtx
		}

		// The saved carrier, loaded once: the MetaSchema fallback and the pair
		// partner below both read it. nil on the create form or when it cannot
		// be loaded.
		g, err := groundTemplateInput(ctx, request, entityType, target, req, privacyOn, privacyLocked)
		if err != nil {
			http_utils.HandleError(err, writer, request, http.StatusBadRequest)
			return
		}
		input, carrier, name, sampleRefs := g.input, g.carrier, g.name, g.sampleRefs
		siblings, metaSchema, sectionConfig := g.siblings, g.metaSchema, g.sectionConfig
		if target == "cluster" || (target == application_context.TemplateTargetSlot && req.Slot != "CustomCSS") {
			base := strings.TrimSuffix(req.Slot, "CSS")
			if !templateGenerateSlotAllowed(entityType, base) || !templateGenerateSlotAllowed(entityType, base+"CSS") {
				http_utils.HandleError(errors.New("slot has no CSS companion"), writer, request, http.StatusBadRequest)
				return
			}
			input.Target = application_context.TemplateTargetBundle
			input.BundleSlots = []string{base, base + "CSS"}
			// Legacy single-slot requests still draft a pair. Preserve the saved partner
			// as context, while the requested field uses the caller's current value.
			if target == application_context.TemplateTargetSlot {
				current := map[string]string{base: "", base + "CSS": ""}
				if req.CategoryID != 0 {
					if carrier == nil {
						http_utils.HandleError(errors.New("cannot load the existing template pair"), writer, request, http.StatusBadRequest)
						return
					}
					value := reflect.Indirect(reflect.ValueOf(carrier))
					for _, field := range input.BundleSlots {
						current[field] = value.FieldByName(field).String()
					}
				}
				current[req.Slot] = req.Content
				content, _ := json.Marshal(current)
				input.CurrentContent = string(content)
			}
		}
		if target == application_context.TemplateTargetBundle {
			input.BundleSlots = templateGenerateBundleSlots(entityType)
			if selectedSlots != nil {
				input.BundleSlots, input.SlotsSelected = selectedSlots, true
			}
		}

		if harness {
			// Grounding degrades to fewer samples when a read fails, so a client
			// that left during it must be noticed here, before any provider call.
			if request.Context().Err() != nil {
				return
			}
			prepared := harnessPreparation{
				ctx: runCtx, r: request, entityType: entityType, carrier: carrier, carrierID: req.CategoryID,
				carrierName: name, sampleRefs: sampleRefs, request: req, principal: principal,
				access: access, siblings: siblings, metaSchema: metaSchema, sectionConfig: sectionConfig,
			}
			if req.DryRun {
				input.Run = prepared.env(&input)
				result, err := generator.DiscloseTemplate(request.Context(), input, req.Prompt)
				if err != nil {
					writeTemplateGenerationError(writer, request, err)
					return
				}
				writer.Header().Set("Content-Type", constants.JSON)
				_ = json.NewEncoder(writer).Encode(result)
				return
			}
			serveHarnessRun(ctx, writer, request, harnessServe{
				generator: generator, input: input, prepared: prepared,
				prompt: req.Prompt, hash: strings.TrimSpace(req.GroundingHash),
			})
			return
		}

		var result any
		if req.DryRun {
			result, err = generator.DiscloseTemplate(request.Context(), input, req.Prompt)
		} else {
			result, err = generator.GenerateTemplate(request.Context(), input, req.Prompt, strings.TrimSpace(req.GroundingHash))
		}
		if err != nil {
			writeTemplateGenerationError(writer, request, err)
			return
		}

		writer.Header().Set("Content-Type", constants.JSON)
		_ = json.NewEncoder(writer).Encode(result)
	}
}

// classifyTemplateGenerationError maps a generation failure to the status and
// the error shown to the caller. Provider failures are reported by a fixed
// text, never the provider's own.
func classifyTemplateGenerationError(err error) (int, error) {
	switch {
	case errors.Is(err, application_context.ErrTemplatePrivacyLeak):
		//lint:ignore ST1005 the message is shown to the user as written
		return http.StatusInternalServerError, errors.New("Privacy mode stopped a request that contained an entity value. Nothing was sent")
	case errors.Is(err, application_context.ErrTemplatePrivacyLimit):
		return http.StatusBadRequest, errors.New("too much entity data for Privacy mode")
	case errors.Is(err, application_context.ErrTemplateRunAccessChanged):
		return http.StatusForbidden, application_context.ErrTemplateRunAccessChanged
	case errors.Is(err, application_context.ErrTemplateRunLimit):
		return http.StatusTooManyRequests, application_context.ErrTemplateRunLimit
	case errors.Is(err, application_context.ErrTemplateGenerationNotConfigured):
		return http.StatusServiceUnavailable, errors.New("template generation is not configured")
	case errors.Is(err, application_context.ErrTemplateGenerationBadRequest), errors.Is(err, application_context.ErrTemplateGenerationGroundingRequired):
		return http.StatusBadRequest, err
	case errors.Is(err, application_context.ErrTemplateGenerationGroundingChanged):
		return http.StatusConflict, err
	case errors.Is(err, application_context.ErrTemplateGenerationTimeout):
		return http.StatusGatewayTimeout, errors.New("template generation timed out")
	}
	return http.StatusBadGateway, errors.New("template generation provider error")
}

// writeTemplateGenerationError answers a failed generation with its status code.
func writeTemplateGenerationError(writer http.ResponseWriter, request *http.Request, err error) {
	status, shown := classifyTemplateGenerationError(err)
	if status == http.StatusBadGateway {
		// A repair that was attempted is reported with the error, so a
		// failed repair is not mistaken for none.
		if repair := application_context.TemplateRepairFromError(err); repair != nil && !http_utils.RequestAcceptsHTML(request) {
			fmt.Printf("\n[ERROR]: %v\n", err)
			writer.Header().Set("Content-Type", constants.JSON)
			writer.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(writer).Encode(map[string]any{"error": "template generation provider error", "repair": repair})
			return
		}
	}
	http_utils.HandleError(shown, writer, request, status)
}

// carrierMetaSchema pulls the MetaSchema string off a loaded carrier.
func carrierMetaSchema(carrier any) string {
	switch c := carrier.(type) {
	case *models.Category:
		return c.MetaSchema
	case *models.ResourceCategory:
		return c.MetaSchema
	case *models.NoteType:
		return c.MetaSchema
	}
	return ""
}

// carrierIdentity is the saved category's name, description and Section
// Config, or empty values on the create form.
func carrierIdentity(carrier any) (name, description, sectionConfig string) {
	switch c := carrier.(type) {
	case *models.Category:
		return c.Name, c.Description, string(c.SectionConfig)
	case *models.ResourceCategory:
		return c.Name, c.Description, string(c.SectionConfig)
	case *models.NoteType:
		return c.Name, c.Description, string(c.SectionConfig)
	}
	return "", "", ""
}

// templateSiblingSlots is every slot of the carrier: the saved values, with
// the client's unsaved ones laid over them. A key the client sends wins even
// when empty, since clearing a slot is an edit. Unknown keys are dropped.
func templateSiblingSlots(entityType string, carrier any, unsaved string) (map[string]string, error) {
	slots := map[string]string{}
	if carrier != nil {
		value := reflect.Indirect(reflect.ValueOf(carrier))
		for _, field := range templateGenerateBundleSlots(entityType) {
			if v := value.FieldByName(field); v.IsValid() && v.Kind() == reflect.String {
				slots[field] = v.String()
			}
		}
	}
	if strings.TrimSpace(unsaved) == "" {
		return slots, nil
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(unsaved), &sent); err != nil {
		return nil, fmt.Errorf("siblingSlots must be a JSON object of slot values: %w", err)
	}
	for field, content := range sent {
		if templateGenerateSlotAllowed(entityType, field) {
			slots[field] = content
		}
	}
	return slots, nil
}

// loadTemplateSamples projects up to five members of the category for the
// prompt: the client's entityId first, when it loads through the (scoped)
// context and belongs to this category, then the newest members, without
// repeats. Only the first sample carries relations. Failures degrade to
// fewer samples. The create form has no category to sample, so there the
// preview entity the user chose is the only sample, loaded through the same
// scope, and preview reports it.
func loadTemplateSamples(ctx TemplateGenerationContext, entityType string, categoryID, entityID uint, privacy *application_context.TemplatePrivacy, metaSchema string) (samples []application_context.TemplateSample, refs []application_context.TemplateRef, preview bool) {
	if categoryID == 0 {
		if entityID == 0 {
			return nil, nil, false
		}
		entity, _, err := loadPreviewEntity(ctx, entityType, entityID)
		if err != nil {
			return nil, nil, false
		}
		return []application_context.TemplateSample{application_context.ProjectTemplateSampleFor(entity, true, privacy, metaSchema)},
			[]application_context.TemplateRef{templateSampleRef(entityType, entity)}, true
	}
	var entities []any
	seen := map[uint]bool{}
	if entityID != 0 {
		if entity, entityCategory, err := loadPreviewEntity(ctx, entityType, entityID); err == nil && entityCategory == categoryID {
			entities = append(entities, entity)
			seen[entityID] = true
		}
	}
	for _, id := range categoryMemberIDs(ctx, entityType, categoryID) {
		if len(entities) == application_context.MaxTemplateSamples {
			break
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if entity, _, err := loadPreviewEntity(ctx, entityType, id); err == nil {
			entities = append(entities, entity)
		}
	}
	samples = make([]application_context.TemplateSample, 0, len(entities))
	for i, entity := range entities {
		samples = append(samples, application_context.ProjectTemplateSampleFor(entity, i == 0, privacy, metaSchema))
		refs = append(refs, templateSampleRef(entityType, entity))
	}
	return samples, refs, false
}

// templateSampleRef names a loaded sample by type, ID and name, for the harness
// Seed's starting points: the IDs the model opens it by with get_entity.
func templateSampleRef(entityType string, entity any) application_context.TemplateRef {
	switch e := entity.(type) {
	case *models.Group:
		return application_context.TemplateRef{Type: entityType, ID: e.ID, Name: e.Name}
	case *models.Resource:
		return application_context.TemplateRef{Type: entityType, ID: e.ID, Name: e.Name}
	case *models.Note:
		return application_context.TemplateRef{Type: entityType, ID: e.ID, Name: e.Name}
	}
	return application_context.TemplateRef{Type: entityType}
}

// templateSampleOrder orders sample candidates canonically: newest first, the
// id breaking ties, so two members with one created_at cannot swap between a
// dry run and the request that follows it and change the grounding hash.
var templateSampleOrder = []string{"created_at desc", "id desc"}

// categoryMemberIDs lists the newest members of a category, enough to fill
// the samples after skipping the client's own entity.
func categoryMemberIDs(ctx TemplateGenerationContext, entityType string, categoryID uint) []uint {
	limit := application_context.MaxTemplateSamples + 1
	var ids []uint
	switch entityType {
	case "group":
		if list, err := ctx.GetGroups(0, limit, &query_models.GroupQuery{CategoryId: categoryID, SortBy: templateSampleOrder}); err == nil {
			for _, e := range list {
				ids = append(ids, e.ID)
			}
		}
	case "resource":
		if list, err := ctx.GetResources(0, limit, &query_models.ResourceSearchQuery{ResourceCategoryId: categoryID, SortBy: templateSampleOrder}); err == nil {
			for _, e := range list {
				ids = append(ids, e.ID)
			}
		}
	case "note":
		if list, err := ctx.GetNotes(0, limit, &query_models.NoteQuery{NoteTypeId: categoryID, SortBy: templateSampleOrder}); err == nil {
			for _, e := range list {
				ids = append(ids, e.ID)
			}
		}
	}
	return ids
}

// templatePartialSummaries summarises the first maxTemplatePartialsForPrompt
// partials by name, with how many exist, so the model won't invent
// [partial name=…] references that render as empty comments and knows what
// each one reads.
func templatePartialSummaries(ctx TemplateGenerationContext) ([]application_context.TemplatePartialSummary, int) {
	query := &query_models.TemplatePartialQuery{}
	partials, err := ctx.GetTemplatePartials(query, 0, maxTemplatePartialsForPrompt)
	if err != nil {
		return nil, 0
	}
	count := len(partials)
	if count == maxTemplatePartialsForPrompt {
		if total, err := ctx.GetTemplatePartialsCount(query); err == nil {
			count = int(total)
		}
	}
	summaries := make([]application_context.TemplatePartialSummary, 0, len(partials))
	for i := range partials {
		summaries = append(summaries, application_context.SummarizeTemplatePartial(partials[i].Name, partials[i].Description, partials[i].Content))
	}
	return summaries, count
}

// serializeShortcodeDocsForPrompt renders the complete authoring catalogue for
// the generation prompt. In particular, built-ins retain every attribute's
// type, required/default/enum contract and description, plus every example and
// its notes. A names-only summary made the model aware that an attribute
// existed without teaching it what the attribute did, and keeping only the
// first example hid most block/slot forms.
func serializeShortcodeDocsForPrompt(ctx PluginManagerProvider) string {
	return serializeTemplateGenerationPluginReferencesForPrompt(ctx).DocsBlock
}

// serializeTemplateGenerationPluginReferencesForPrompt reads every
// plugin-derived prompt component from one AuthoringSnapshot. A generation
// request therefore sees shortcode contracts, plugins, and blocks from one
// real registry state even while an administrator enables or disables plugins.
type templateGenerationPluginReferences struct {
	DocsBlock     string
	PluginContext string
	Known         shortcodes.KnownShortcodes
	// DisplayTypes are the enabled plugins' x-display values, sorted and
	// capped for the MetaSchema prompt.
	DisplayTypes          []string
	DisplayTypesTruncated bool
}

func serializeTemplateGenerationPluginReferencesForPrompt(ctx PluginManagerProvider) templateGenerationPluginReferences {
	if pm := ctx.PluginManager(); pm != nil {
		return templateGenerationPluginReferencesFromSnapshot(pm.AuthoringSnapshot())
	}
	var b strings.Builder
	for _, d := range shortcodes.BuiltinDocs() {
		writeBuiltinShortcodeDoc(&b, d)
	}
	return templateGenerationPluginReferences{DocsBlock: b.String(), Known: shortcodes.KnownFromBuiltins()}
}

// templateGenerationPluginReferencesFromSnapshot serializes one snapshot. The
// output is part of the shared prompt prefix, so it orders every collection
// itself rather than trusting the order it was handed: the same plugins must
// give the same bytes whatever order they registered in.
func templateGenerationPluginReferencesFromSnapshot(snapshot plugin_system.AuthoringSnapshot) templateGenerationPluginReferences {
	var b strings.Builder
	for _, d := range shortcodes.BuiltinDocs() {
		writeBuiltinShortcodeDoc(&b, d)
	}
	docs := make([]plugin_system.PluginShortcodeInfo, 0, len(snapshot.Shortcodes))
	for _, doc := range snapshot.Shortcodes {
		docs = append(docs, canonicalPluginShortcodeDoc(doc))
	}
	sort.SliceStable(docs, func(i, j int) bool { return docs[i].FullName < docs[j].FullName })
	if omitted := appendPluginShortcodeDocsForPrompt(&b, docs); omitted > 0 {
		fmt.Fprintf(&b, "- %d enabled plugin shortcode reference(s) omitted because the plugin documentation exceeded the generation prompt safety limit.\n", omitted)
	}
	displayTypes := append([]string(nil), snapshot.DisplayTypes...)
	sort.Strings(displayTypes)
	displayTypes, displayTypesTruncated := capDisplayTypes(displayTypes)
	return templateGenerationPluginReferences{
		DocsBlock:             b.String(),
		PluginContext:         serializePluginContextFromSnapshot(snapshot),
		Known:                 buildKnownShortcodesFromPluginDocs(docs),
		DisplayTypes:          displayTypes,
		DisplayTypesTruncated: displayTypesTruncated,
	}
}

// canonicalPluginShortcodeDoc orders a plugin shortcode's attributes and
// notes by name and text. Both can come from keyed Lua tables, whose iteration
// order is not fixed, so the same plugin loaded twice could otherwise
// serialise differently and break the shared prompt prefix. The slices are
// copied; the snapshot's are left as they are.
func canonicalPluginShortcodeDoc(doc plugin_system.PluginShortcodeInfo) plugin_system.PluginShortcodeInfo {
	doc.Attrs = append([]plugin_system.ShortcodeDocAttr(nil), doc.Attrs...)
	sort.SliceStable(doc.Attrs, func(i, j int) bool { return doc.Attrs[i].Name < doc.Attrs[j].Name })
	doc.Notes = append([]string(nil), doc.Notes...)
	sort.Strings(doc.Notes)
	return doc
}

func appendPluginShortcodeDocsForPrompt(b *strings.Builder, docs []plugin_system.PluginShortcodeInfo) int {
	used := 0
	omitted := 0
	for _, sc := range docs {
		var entry strings.Builder
		writePluginShortcodeDoc(&entry, sc)
		if entry.Len() > maxPluginShortcodePromptBytes-used {
			omitted++
			continue
		}
		b.WriteString(entry.String())
		used += entry.Len()
	}
	return omitted
}

// serializePluginContextForPrompt describes the plugins that are actually
// loaded now, including their registered note block types. Shortcode contracts
// remain in DocsBlock; this separate reference gives the model the surrounding
// plugin capabilities and the structured-block usage needed to design a
// complementary note template.
func serializePluginContextForPrompt(ctx PluginManagerProvider) string {
	pm := ctx.PluginManager()
	if pm == nil {
		return ""
	}
	return serializePluginContextFromSnapshot(pm.AuthoringSnapshot())
}

func serializePluginContextFromSnapshot(snapshot plugin_system.AuthoringSnapshot) string {
	plugins := append([]plugin_system.AuthoringPluginInfo(nil), snapshot.Plugins...)
	if len(plugins) == 0 {
		return ""
	}
	sort.SliceStable(plugins, func(i, j int) bool { return plugins[i].Name < plugins[j].Name })

	blocksByPlugin := make(map[string][]plugin_system.PluginBlockInfo)
	for _, block := range snapshot.Blocks {
		blocksByPlugin[block.PluginName] = append(blocksByPlugin[block.PluginName], block)
	}
	for _, blocks := range blocksByPlugin {
		sort.Slice(blocks, func(i, j int) bool { return blocks[i].TypeName < blocks[j].TypeName })
	}

	var b strings.Builder
	b.WriteString("Active plugins and their registered note blocks:\n")
	used, omitted := 0, 0
	for _, plugin := range plugins {
		var entry strings.Builder
		writePluginContextEntry(&entry, plugin, blocksByPlugin[plugin.Name])
		if entry.Len() > maxPluginContextPromptBytes-used {
			omitted++
			continue
		}
		b.WriteString(entry.String())
		used += entry.Len()
	}
	if omitted > 0 {
		fmt.Fprintf(&b, "- %d enabled plugin reference(s) omitted because their complete metadata and block registration exceeded the generation prompt safety limit.\n", omitted)
	}
	return b.String()
}

func writePluginContextEntry(b *strings.Builder, plugin plugin_system.AuthoringPluginInfo, blocks []plugin_system.PluginBlockInfo) {
	b.WriteString("- Plugin: ")
	b.WriteString(plugin.Name)
	if plugin.Version != "" {
		b.WriteString(" (version ")
		b.WriteString(plugin.Version)
		b.WriteByte(')')
	}
	if description := oneLine(plugin.Description); description != "" {
		b.WriteString("\n  Description: ")
		b.WriteString(description)
	}
	if len(blocks) == 0 {
		b.WriteString("\n  Note blocks: none registered.\n")
		return
	}
	b.WriteString("\n  Note blocks:\n")
	for _, block := range blocks {
		writePluginBlockContext(b, block)
	}
}

func writePluginBlockContext(b *strings.Builder, block plugin_system.PluginBlockInfo) {
	b.WriteString("  - ")
	b.WriteString(block.TypeName)
	if block.Label != "" {
		b.WriteString(" (label: ")
		b.WriteString(oneLine(block.Label))
		b.WriteByte(')')
	}
	if description := oneLine(block.Description); description != "" {
		b.WriteString("\n    Description: ")
		b.WriteString(description)
	}
	b.WriteString("\n    Usage: Add this structured block to a Note with the note block editor; its type is ")
	b.WriteString(block.TypeName)
	b.WriteString(". It is not template shortcode markup.")
	writePluginBlockJSON(b, "Default content", block.DefaultContent)
	writePluginBlockJSON(b, "Default state", block.DefaultState)
	writePluginBlockJSON(b, "Content validation schema", block.ContentSchema)
	writePluginBlockJSON(b, "State validation schema", block.StateSchema)
	if len(block.Filters.NoteTypeIDs) > 0 || len(block.Filters.CategoryIDs) > 0 {
		b.WriteString("\n    Availability: requires")
		if len(block.Filters.NoteTypeIDs) > 0 {
			b.WriteString(" note type IDs ")
			b.WriteString(formatPluginBlockFilterIDs(block.Filters.NoteTypeIDs))
		}
		if len(block.Filters.NoteTypeIDs) > 0 && len(block.Filters.CategoryIDs) > 0 {
			b.WriteString(" and")
		}
		if len(block.Filters.CategoryIDs) > 0 {
			b.WriteString(" owning-group category IDs ")
			b.WriteString(formatPluginBlockFilterIDs(block.Filters.CategoryIDs))
		}
		b.WriteByte('.')
	}
	b.WriteByte('\n')
}

func writePluginBlockJSON(b *strings.Builder, label string, value json.RawMessage) {
	if len(value) == 0 {
		return
	}
	b.WriteString("\n    ")
	b.WriteString(label)
	b.WriteString(": ")
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err == nil {
		b.WriteString(compact.String())
		return
	}
	// Plugin block registration has already validated these values as JSON. The
	// fallback keeps malformed data visible without rewriting its string values.
	b.Write(value)
}

func formatPluginBlockFilterIDs(ids []uint) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, fmt.Sprintf("%d", id))
	}
	return strings.Join(parts, ", ")
}

func writeBuiltinShortcodeDoc(b *strings.Builder, d shortcodes.BuiltinDoc) {
	b.WriteString("- ")
	b.WriteString(d.Syntax)
	b.WriteString(" (block form: ")
	b.WriteString(string(d.IsBlock))
	b.WriteString(")\n  Description: ")
	b.WriteString(oneLine(d.Description))
	writeBuiltinAttrs(b, d.Attrs)
	for _, example := range d.Examples {
		writePromptExample(b, example.Title, example.Code, example.Notes)
	}
	b.WriteByte('\n')
}

func writeBuiltinAttrs(b *strings.Builder, attrs []shortcodes.DocAttr) {
	b.WriteString("\n  Attributes:")
	if len(attrs) == 0 {
		b.WriteString(" none")
		return
	}
	for _, attr := range attrs {
		b.WriteString("\n  - ")
		b.WriteString(attr.Name)
		b.WriteString(" (")
		b.WriteString(attr.Type)
		if attr.Wildcard {
			b.WriteString(", wildcard prefix")
		}
		if attr.Required {
			b.WriteString(", required")
		} else {
			b.WriteString(", optional")
		}
		if attr.Default != "" {
			b.WriteString(", default=")
			b.WriteString(attr.Default)
		}
		if len(attr.Enum) > 0 {
			b.WriteString(", values=")
			b.WriteString(strings.Join(attr.Enum, "|"))
		}
		b.WriteString("): ")
		b.WriteString(oneLine(attr.Description))
	}
}

func writePluginShortcodeDoc(b *strings.Builder, sc plugin_system.PluginShortcodeInfo) {
	b.WriteString("- ")
	b.WriteString(pluginShortcodeSyntax(sc))
	b.WriteString(" (plugin shortcode; block form: optional)\n  Description: ")
	b.WriteString(oneLine(sc.Description))
	b.WriteString("\n  Attributes:")
	if len(sc.Attrs) == 0 {
		b.WriteString(" none")
	} else {
		for _, attr := range sc.Attrs {
			b.WriteString("\n  - ")
			b.WriteString(attr.Name)
			b.WriteString(" (")
			b.WriteString(attr.Type)
			if attr.Required {
				b.WriteString(", required")
			} else {
				b.WriteString(", optional")
			}
			if attr.Default != "" {
				b.WriteString(", default=")
				b.WriteString(attr.Default)
			}
			b.WriteString("): ")
			b.WriteString(oneLine(attr.Description))
		}
	}
	for _, example := range sc.Examples {
		writePromptExample(b, example.Title, example.Code, example.Notes)
	}
	for _, note := range sc.Notes {
		b.WriteString("\n  Note: ")
		b.WriteString(oneLine(note))
	}
	b.WriteByte('\n')
}

func writePromptExample(b *strings.Builder, title, code, notes string) {
	b.WriteString("\n  Example")
	if title != "" {
		b.WriteString(" (")
		b.WriteString(oneLine(title))
		b.WriteString(")")
	}
	b.WriteString(": ")
	b.WriteString(oneLine(code))
	if notes != "" {
		b.WriteString(" | Notes: ")
		b.WriteString(oneLine(notes))
	}
}

// oneLine collapses newlines/tabs so a multi-line description or example stays on
// one prompt line.
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.Join(strings.Fields(s), " ")
}

// groundedTemplate is what grounding read for one template request: the
// generation input and the parts the harness preparation keeps.
type groundedTemplate struct {
	input         application_context.TemplateGenerationInput
	carrier       any
	name          string
	sampleRefs    []application_context.TemplateRef
	siblings      map[string]string
	metaSchema    string
	sectionConfig string
}

// groundTemplateInput reads everything a template request is grounded in: the
// carrier, its metadata schema, sibling slots, identity and layout, the plugin
// and partial references and the samples. The generate handler and the
// template tools (GetTemplateToolHandler, GetTemplateGuideHandler) share it, so
// a model authoring through either sees the same facts.
func groundTemplateInput(ctx TemplateGenerationContext, request *http.Request, entityType, target string, req templateGenerateRequest, privacyOn, privacyLocked bool) (groundedTemplate, error) {
	var carrier any
	if req.CategoryID != 0 {
		if loaded, err := loadPreviewCarrier(ctx, entityType, req.CategoryID); err == nil {
			carrier = loaded
		}
	}

	// MetaSchema: prefer the client's (possibly unsaved) value; else the saved carrier's.
	metaSchema := req.MetaSchema
	if strings.TrimSpace(metaSchema) == "" && carrier != nil {
		metaSchema = carrierMetaSchema(carrier)
	}

	siblings, err := templateSiblingSlots(entityType, carrier, req.SiblingSlots)
	if err != nil {
		return groundedTemplate{}, err
	}
	name, description, sectionConfig := carrierIdentity(carrier)
	if strings.TrimSpace(req.Name) != "" {
		name = req.Name
	}
	if strings.TrimSpace(req.Description) != "" {
		description = req.Description
	}
	if strings.TrimSpace(req.SectionConfig) != "" {
		sectionConfig = req.SectionConfig
	}

	pluginReferences := serializeTemplateGenerationPluginReferencesForPrompt(ctx)
	partials, partialCount := templatePartialSummaries(ctx)
	// The masker exists before the first sample is projected, so every value the
	// Seed shows is masked in the same order for the dry run and the request.
	var privacy *application_context.TemplatePrivacy
	if privacyOn {
		privacy = application_context.NewTemplatePrivacy(application_context.TemplatePrivacyTag(templateRunAccountKey(ctx, request), entityType, req.CategoryID))
	}
	samples, sampleRefs, samplesArePreview := loadTemplateSamples(ctx, entityType, req.CategoryID, req.EntityID, privacy, metaSchema)
	input := application_context.TemplateGenerationInput{
		Target:                target,
		Mode:                  req.Mode,
		Slot:                  req.Slot,
		EntityType:            entityType,
		CurrentContent:        req.Content,
		CategoryName:          name,
		CategoryDescription:   description,
		SectionConfig:         sectionConfig,
		SiblingSlots:          siblings,
		MetaSchema:            metaSchema,
		Samples:               samples,
		SamplesArePreview:     samplesArePreview,
		DocsBlock:             pluginReferences.DocsBlock,
		PluginContext:         pluginReferences.PluginContext,
		DisplayTypes:          pluginReferences.DisplayTypes,
		DisplayTypesTruncated: pluginReferences.DisplayTypesTruncated,
		Known:                 pluginReferences.Known,
		ValidateMRQL:          templateMRQLValidator(ctx.MRQLStaticEnv()),
		Partials:              partials,
		PartialCount:          partialCount,
		Privacy:               privacy,
		PrivacyLocked:         privacyLocked,
	}
	return groundedTemplate{
		input: input, carrier: carrier, name: name, sampleRefs: sampleRefs,
		siblings: siblings, metaSchema: metaSchema, sectionConfig: sectionConfig,
	}, nil
}
