package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"mahresources/shortcodes"
)

const (
	// MaxTemplateGenerationPromptLength caps the user's natural-language request
	// (not the embedded documentation, which is guidance).
	MaxTemplateGenerationPromptLength = 2000
	// MaxTemplateGeneratedContentLength caps a single generated slot / metaschema.
	MaxTemplateGeneratedContentLength = 20000
	// MaxTemplateGeneratedExplanationLength caps the human explanation.
	MaxTemplateGeneratedExplanationLength = 1000
	// DefaultTemplateGenerationMaxTokens is the provider's fallback budget for
	// a request that names none. Generation always names one, from the kind's
	// profile (templateTokenBudget).
	DefaultTemplateGenerationMaxTokens = 4000
)

// Generation targets.
const (
	TemplateTargetSlot       = "slot"
	TemplateTargetMetaSchema = "metaschema"
	TemplateTargetBundle     = "bundle"
)

var (
	ErrTemplateGenerationNotConfigured = errors.New("template generation is not configured")
	ErrTemplateGenerationBadRequest    = errors.New("bad template generation request")
	ErrTemplateGenerationProvider      = errors.New("template generation provider error")
	ErrTemplateGenerationTimeout       = errors.New("template generation provider timeout")
	// ErrTemplateGenerationGroundingRequired is a real request without the
	// groundingHash of the disclosure the user approved.
	ErrTemplateGenerationGroundingRequired = errors.New("groundingHash is required: request a dry run and review what will be sent first")
	// ErrTemplateGenerationGroundingChanged is a groundingHash that no longer
	// matches what the request would send.
	ErrTemplateGenerationGroundingChanged = errors.New("the data to be sent changed; review it again")
)

type TemplateGenerationConfig struct {
	APIKey string
	// KeyOptional lets a generator run without APIKey: the custom provider's
	// server may need none, and the runtime has checked its endpoint instead.
	KeyOptional bool
	Model       string
	Timeout     time.Duration
	// Postgres gates dialect-specific MRQL in the prompt's reference, as
	// MRQLGenerationConfig.Postgres does for the MRQL generator.
	Postgres bool
	// Overrides are the per-kind deviations from the shipped profiles, by
	// TemplateKind*. Model and Timeout above are their fallbacks.
	Overrides map[string]TemplateCallOverride
	// RepairDisabled turns off the automatic repair round.
	RepairDisabled bool
	// ProviderSlots bounds the provider calls in flight across the process
	// (DefaultTemplateProviderSlots when 0).
	ProviderSlots int
	// Logf receives one line per provider call (log.Printf when nil).
	Logf func(format string, args ...any)
	// BundleDeadline bounds a whole-template fan-out, the plan call and every
	// pair call together (DefaultTemplateBundleDeadline when 0). Each call keeps
	// its own profile timeout inside it.
	BundleDeadline time.Duration
	// Harness holds the run limits of harness mode; NewTemplateHarnessGenerator
	// fills the shipped defaults for what it leaves zero. Classic ignores it.
	Harness *TemplateHarnessSettings
}

// TemplateGenerationInput is the pure, DB-free grounding assembled by the
// handler. The generator never touches the database or plugin manager.
type TemplateGenerationInput struct {
	Target         string // slot | metaschema | bundle
	Mode           string // html | css | json
	Slot           string // CustomHeader ... CustomMRQLResult / CustomCSS; "" for metaschema/bundle
	EntityType     string // group | resource | note
	CurrentContent string // current editor content of the slot being refined
	// CategoryName and CategoryDescription identify the category, unsaved
	// values first.
	CategoryName        string
	CategoryDescription string
	// SectionConfig is the category's (possibly unsaved) Section Config JSON.
	SectionConfig string
	// SiblingSlots holds the category's other slot values by field name, the
	// saved ones overlaid with the client's unsaved ones.
	SiblingSlots map[string]string
	MetaSchema   string // the (possibly unsaved) MetaSchema being authored
	// Samples are up to five projected members of the category, the
	// client's chosen entity first; none on the create form.
	Samples []TemplateSample
	// SamplesArePreview marks Samples as the one preview entity the user chose
	// on the create form, which has no category members to sample yet.
	SamplesArePreview bool
	DocsBlock         string // pre-serialized built-in + plugin shortcode docs
	// PluginContext describes the enabled plugins and their note block types.
	// It is separate from DocsBlock because blocks are selected in the note
	// editor, not invoked as shortcodes in template markup.
	PluginContext string
	// Partials summarises the partial catalogue, at most
	// maxTemplatePartialsForPrompt of it; PartialCount is how many partials
	// exist, so the prompt can say when the list is incomplete.
	Partials     []TemplatePartialSummary
	PartialCount int
	BundleSlots  []string // target=bundle: which slot fields to fill
	// SlotsSelected is true when the user ticked the sections in BundleSlots, so
	// a fan-out must fill every one of them; false lets the planner choose.
	SlotsSelected bool
	// DisplayTypes are the enabled plugins' x-display values, taught to the
	// MetaSchema call and known to its lint. DisplayTypesTruncated is true
	// when the list was cut to fit the prompt, so the lint does not report a
	// plugin value that may exist beyond the cut.
	DisplayTypes          []string
	DisplayTypesTruncated bool

	// Postgres chooses the dialect the MRQL reference teaches (regex is
	// PostgreSQL-only). The generator sets it from
	// TemplateGenerationConfig.Postgres, so a caller cannot change it.
	Postgres bool

	// Validation seams (keep the generator plugin-agnostic and DB-free).
	Known        shortcodes.KnownShortcodes
	ValidateMRQL func(query string, opts shortcodes.MRQLCheckOptions) error

	// Harness-mode fields; classic generation ignores them.
	//
	// Run is the harness run environment (nil for classic). PartialExists
	// answers whether a partial exists, under the caller's context, for the one
	// harness validator. StartingPoints names the carrier and samples the
	// model can open first with get_entity. GenerationMode is harness or
	// classic, kept apart from Mode above.
	Run            *TemplateRunEnv
	PartialExists  func(ctx context.Context, name string) (bool, error)
	StartingPoints TemplateStartingPoints
	GenerationMode string

	// PrivacyLocked reports that the administrator requires Privacy mode
	// (ai_template_privacy_mode=always). The Disclosure shows and hashes it.
	PrivacyLocked bool

	// Privacy is the request's masker (nil when Privacy mode is off). The handler
	// builds it before loading samples; the generator masks identity, starting
	// points and partial descriptions with it and puts it on the request context
	// for the transport guard.
	Privacy *TemplatePrivacy
}

// TemplateRef names an entity by type, ID and name.
type TemplateRef struct {
	Type string `json:"type"`
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// TemplateStartingPoints are the harness Seed's starting references: the edited
// carrier (zero value on the create form) and the loaded samples.
type TemplateStartingPoints struct {
	Carrier TemplateRef
	Samples []TemplateRef
}

type TemplateGenerationResult struct {
	Target      string                 `json:"target"`
	Content     string                 `json:"content,omitempty"` // slot | metaschema
	Slots       map[string]string      `json:"slots,omitempty"`   // bundle
	Explanation string                 `json:"explanation"`
	Valid       bool                   `json:"valid"`
	Issues      []shortcodes.LintIssue `json:"issues,omitempty"`
	// SlotIssues groups a bundle's slot issues by slot, for the review panel.
	// Issues still lists every issue, plus those about the reply as a whole
	// (truncation), which belong to no slot.
	SlotIssues map[string][]shortcodes.LintIssue `json:"slotIssues,omitempty"`
	// Repair reports the automatic repair round, when the first draft had
	// errors a repair could address.
	Repair *TemplateRepair `json:"repair,omitempty"`
	// FailedSlots names the HTML sections of a fan-out whose pair could not be
	// generated; they are absent from Slots and each has a warning in Issues.
	FailedSlots []string `json:"failedSlots,omitempty"`
	// Harness runs only. StopReason is why the run ended, Transcript every
	// message sent and received, Submitted the fields the model explicitly
	// submitted (an empty submitted value is still a submission).
	StopReason string `json:"stopReason,omitempty"`
	// Legend maps the Placeholders of a Privacy mode request to their values, for
	// the browser only. WithheldFields names the fields whose content was dropped
	// because it carried a Placeholder; each also has an error issue.
	Legend         []TemplatePrivacyLegendEntry `json:"legend,omitempty"`
	WithheldFields []string                     `json:"withheldFields,omitempty"`
	Transcript     []TemplateTranscriptRecord   `json:"transcript,omitempty"`
	Submitted      []string                     `json:"submitted,omitempty"`
	// ContentSubmitted marks a standalone harness field the model explicitly
	// submitted, so an empty Content serializes as "content":"" instead of
	// disappearing. Classic never sets it.
	ContentSubmitted bool `json:"-"`
}

// MarshalJSON keeps Content (omitempty) in the output when the model
// explicitly submitted an empty standalone field.
func (r TemplateGenerationResult) MarshalJSON() ([]byte, error) {
	type plain TemplateGenerationResult
	// A withheld standalone field is "" and listed in withheldFields; the string
	// must stay in the response so a legitimately empty field is told apart by
	// not being listed.
	forceContent := r.ContentSubmitted || (r.Target != TemplateTargetBundle && len(r.WithheldFields) > 0)
	if !forceContent || r.Content != "" {
		return json.Marshal(plain(r))
	}
	return json.Marshal(struct {
		plain
		Content string `json:"content"`
	}{plain(r), ""})
}

// templateTruncationMessage is the issue for a reply cut off at max_tokens.
// internal/templateeval classifies it by this text.
const templateTruncationMessage = "The model's reply was cut off at its output limit, so this draft is incomplete. Try a shorter request, or generate fewer slots at once."

func templateTruncationIssue() shortcodes.LintIssue {
	return shortcodes.LintIssue{Severity: shortcodes.SeverityError, Message: templateTruncationMessage}
}

// templateOversizeIssue reports content over MaxTemplateGeneratedContentLength.
// It is returned whole and marked invalid, never sliced: a cut draft looks
// complete. internal/templateeval classifies the issue by its "Output exceeded"
// prefix.
func templateOversizeIssue(field string, size int) shortcodes.LintIssue {
	return shortcodes.LintIssue{
		Severity: shortcodes.SeverityError,
		Message:  fmt.Sprintf("Output exceeded %d bytes in %s (%d bytes). Nothing was cut; shorten it before saving.", MaxTemplateGeneratedContentLength, field, size),
	}
}

// TemplateGenerator drafts templates in two requests (decision 11 of
// docs/plans/2026-10-24-template-generation-quality.md): DiscloseTemplate
// assembles everything a request would send and calls no provider;
// GenerateTemplate rebuilds it, refuses unless its groundingHash matches the
// one the user approved, and sends exactly those messages.
type TemplateGenerator interface {
	DiscloseTemplate(ctx context.Context, in TemplateGenerationInput, prompt string) (*TemplateDisclosure, error)
	GenerateTemplate(ctx context.Context, in TemplateGenerationInput, prompt, groundingHash string) (*TemplateGenerationResult, error)
}

// TemplateGenerationPrep is a generation mode and a generator bound to one
// settings snapshot (plan section 3, "Mode").
type TemplateGenerationPrep struct {
	GenerationMode string // TemplateGenerationModeHarness | TemplateGenerationModeClassic
	Generator      TemplateGenerator
	// PrivacyMode is the ai_template_privacy_mode setting of the same snapshot:
	// TemplatePrivacyModePerRun (also the zero value) or TemplatePrivacyModeAlways.
	PrivacyMode string
}

// templateGenerationPreparer is implemented by every generator that can report
// its mode: the runtime generator binds one settings snapshot, and a fixed
// generator reports its own mode.
type templateGenerationPreparer interface {
	PrepareTemplateGeneration() (TemplateGenerationPrep, error)
}

// TemplateDraftRequest is one provider call.
type TemplateDraftRequest struct {
	System, User string
	Model        string
	Thinking     bool
	MaxTokens    int
}

// TemplateTokenUsage is the provider's token accounting for one call.
type TemplateTokenUsage struct {
	Prompt, Completion, Reasoning, CacheHit, CacheMiss int
}

// TemplateDraftResponse is one provider reply. Content is the raw JSON string
// and may be empty when FinishReason is "length".
type TemplateDraftResponse struct {
	Content, FinishReason string
	Usage                 TemplateTokenUsage
}

// TemplateDraftProvider returns the raw JSON content string from the model; the
// generator unmarshals it per target (templates have three output shapes, so —
// unlike the MRQL provider — the provider does not decode a fixed struct).
type TemplateDraftProvider interface {
	GenerateDraft(ctx context.Context, req TemplateDraftRequest) (TemplateDraftResponse, error)
	// Endpoint is the URL GenerateDraft posts to. The disclosure hashes it,
	// taken from the provider itself so the two cannot diverge.
	Endpoint() string
}

type defaultTemplateGenerator struct {
	provider TemplateDraftProvider
	config   TemplateGenerationConfig
	// slots is the process-wide provider semaphore (decision 4 of the plan). It
	// is created with the generator, which the context copies share.
	slots chan struct{}
	now   func() time.Time

	// Harness mode (plan section 3): conversation replaces provider, harness is
	// true for a generator built by NewTemplateHarnessGenerator. The timeouts
	// are fields so tests can shorten them.
	conversation   TemplateConversationProvider
	harness        bool
	toolTimeout    time.Duration
	previewTimeout time.Duration
}

// NewTemplateHarnessGenerator returns a generator that runs every request as a
// multi-Turn Generation run over conv. Its settings come from cfg.Harness.
func NewTemplateHarnessGenerator(conv TemplateConversationProvider, cfg TemplateGenerationConfig) TemplateGenerator {
	g := NewTemplateGenerator(nil, cfg).(*defaultTemplateGenerator)
	settings := TemplateHarnessSettings{}
	if cfg.Harness != nil {
		settings = *cfg.Harness
	}
	settings = settings.withDefaults()
	g.config.Harness = &settings
	g.conversation, g.harness = conv, true
	return g
}

// PrepareTemplateGeneration reports this generator's own mode.
func (g *defaultTemplateGenerator) PrepareTemplateGeneration() (TemplateGenerationPrep, error) {
	mode := TemplateGenerationModeClassic
	if g.harness {
		mode = TemplateGenerationModeHarness
	}
	return TemplateGenerationPrep{GenerationMode: mode, Generator: g}, nil
}

func (g *defaultTemplateGenerator) toolTimeoutOrDefault() time.Duration {
	if g.toolTimeout > 0 {
		return g.toolTimeout
	}
	return defaultTemplateRunToolTimeout
}

func (g *defaultTemplateGenerator) previewTimeoutOrDefault() time.Duration {
	if g.previewTimeout > 0 {
		return g.previewTimeout
	}
	return defaultTemplateRunPreviewTimout
}

func NewTemplateGenerator(provider TemplateDraftProvider, cfg TemplateGenerationConfig) TemplateGenerator {
	if cfg.Model == "" {
		cfg.Model = DefaultDeepSeekMRQLGenerationModel
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultDeepSeekMRQLGenerationTimeout
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.ProviderSlots <= 0 {
		cfg.ProviderSlots = DefaultTemplateProviderSlots
	}
	return &defaultTemplateGenerator{provider: provider, config: cfg, slots: make(chan struct{}, cfg.ProviderSlots), now: time.Now}
}

func (g *defaultTemplateGenerator) DiscloseTemplate(ctx context.Context, in TemplateGenerationInput, prompt string) (*TemplateDisclosure, error) {
	if g.harness {
		request, err := g.discloseHarness(ctx, in, prompt)
		if err != nil {
			return nil, err
		}
		return request.disclosure, nil
	}
	request, err := g.disclose(in, prompt)
	if err != nil {
		return nil, err
	}
	return request.disclosure, nil
}

// templateRequest is a validated request with everything it can send assembled.
type templateRequest struct {
	in         TemplateGenerationInput
	prompt     string
	disclosure *TemplateDisclosure
	// fan is set when the request is a planner fan-out.
	fan *templateFanOut
	// run is set in harness mode.
	run *harnessPlan
}

// normalizeSlotMode settles "is this slot CSS?" once, so the prompt and the
// linter cannot answer it differently. The handler validates Slot and does not
// validate Mode, so a request can arrive contradicting itself; left alone,
// slot=CustomCSS with mode=html asked the model for HTML and then judged the
// answer as CSS. in is a value copy, so this rewrite is local to the call.
//
// A slot draft is one of exactly two things, so the mode is rewritten to
// whichever singleSlotIsCSS says rather than passed through. That also
// canonicalises a mixed-case "CSS", which that predicate accepts and
// modeRuleLine's exact-match switch does not, and refuses "json", which
// belongs to the metaschema target and would otherwise have asked for JSON
// and linted the reply as markup. Other targets keep their own mode.
func normalizeSlotMode(in TemplateGenerationInput) TemplateGenerationInput {
	if in.Target == TemplateTargetSlot {
		if singleSlotIsCSS(in) {
			in.Mode = "css"
		} else {
			in.Mode = "html"
		}
	}
	return in
}

// disclose validates and normalizes the request, then assembles every call it
// can make. GenerateTemplate sends what this returns, so the hash the user
// approved covers the messages that go out.
func (g *defaultTemplateGenerator) disclose(in TemplateGenerationInput, prompt string) (templateRequest, error) {
	if (strings.TrimSpace(g.config.APIKey) == "" && !g.config.KeyOptional) || g.provider == nil {
		return templateRequest{}, ErrTemplateGenerationNotConfigured
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || len(prompt) > MaxTemplateGenerationPromptLength {
		return templateRequest{}, fmt.Errorf("%w: prompt must be between 1 and %d characters", ErrTemplateGenerationBadRequest, MaxTemplateGenerationPromptLength)
	}

	if in.Target == "" {
		in.Target = TemplateTargetSlot
	}
	in.Postgres = g.config.Postgres

	in = normalizeSlotMode(in)

	if fan, err := templateFanOutFor(in); err != nil {
		return templateRequest{}, err
	} else if fan != nil {
		request := g.discloseFanOut(in, prompt, fan)
		if err := privacySeedError(in); err != nil {
			return templateRequest{}, err
		}
		return request, nil
	}

	sections := buildTemplatePromptSections(in, prompt)
	if err := privacySeedError(in); err != nil {
		return templateRequest{}, err
	}
	kind := templateCallKind(in)
	profile := g.config.profileFor(kind)
	in.Privacy.Keep(profile.Model)
	registerSkeletonOf(in.Privacy, g.provider)
	maxCalls := 1
	if !g.config.RepairDisabled {
		// The possible repair call is part of what the user approves.
		maxCalls = 2
		sections = append(sections, templateRepairSections()...)
		registerReadableSections(in, templateRepairSections())
	}
	disclosure := g.newDisclosure([]TemplateDisclosedProfile{{
		Kind:      kind,
		Model:     profile.Model,
		Thinking:  profile.Thinking,
		MaxTokens: profile.MaxTokens,
		MaxCalls:  maxCalls,
	}}, sections)
	applyPrivacyDisclosure(disclosure, in)
	return templateRequest{in: in, prompt: prompt, disclosure: disclosure}, nil
}

func (g *defaultTemplateGenerator) GenerateTemplate(ctx context.Context, in TemplateGenerationInput, prompt, groundingHash string) (*TemplateGenerationResult, error) {
	if g.harness {
		return g.generateHarness(ctx, in, prompt, groundingHash)
	}
	// The transport guard reads the masker from the context the calls run on.
	result, err := g.generateClassic(WithTemplatePrivacy(ctx, in.Privacy), in, prompt, groundingHash)
	if result != nil && in.Privacy != nil {
		withholdPlaceholders(result, in)
		result.Legend = in.Privacy.Legend()
	}
	return result, err
}

func (g *defaultTemplateGenerator) generateClassic(ctx context.Context, in TemplateGenerationInput, prompt, groundingHash string) (*TemplateGenerationResult, error) {
	request, err := g.disclose(in, prompt)
	if err != nil {
		return nil, err
	}
	in, disclosure := request.in, request.disclosure
	if groundingHash == "" {
		return nil, ErrTemplateGenerationGroundingRequired
	}
	if groundingHash != disclosure.GroundingHash {
		return nil, ErrTemplateGenerationGroundingChanged
	}
	if request.fan != nil {
		return g.generateFanOut(ctx, request)
	}

	disclosed := disclosure.Destination.Profiles[0]
	profile := g.config.profileFor(disclosed.Kind)
	started := g.now()
	first := TemplateDraftRequest{
		System:    promptMessage(disclosure.Sections, 0, promptRoleSystem),
		User:      promptMessage(disclosure.Sections, 0, promptRoleUser),
		Model:     disclosed.Model,
		Thinking:  disclosed.Thinking,
		MaxTokens: disclosed.MaxTokens,
	}
	resp, err := g.callProvider(ctx, profile, first, "draft", in)
	if err != nil {
		return nil, err
	}
	draft, err := parseTemplateDraft(in, resp)
	if err != nil {
		return nil, err
	}
	draft, repair, err := g.repair(ctx, in, profile, first, resp, draft, promptMessage(disclosure.Sections, 1, promptRoleUser), started)
	if err != nil {
		return nil, err
	}
	result, err := finalizeDraft(draft)
	if err != nil {
		if repair != nil {
			err = &templateRepairError{err: err, repair: repair}
		}
		return nil, err
	}
	result.Repair = repair
	return result, nil
}

// callProvider makes one provider call under its profile's timeout and the
// process-wide slot semaphore. The deadline covers the wait for a slot, so a
// call that cannot get one in time is a timeout.
func (g *defaultTemplateGenerator) callProvider(ctx context.Context, profile TemplateCallProfile, req TemplateDraftRequest, phase string, in TemplateGenerationInput) (TemplateDraftResponse, error) {
	callCtx, cancel := context.WithTimeout(ctx, profile.Timeout)
	defer cancel()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	case <-callCtx.Done():
		return TemplateDraftResponse{}, templateCallError(callCtx, callCtx.Err())
	}
	// A slot and an expired deadline can both be ready; the deadline wins, so a
	// call past it is never made.
	if err := callCtx.Err(); err != nil {
		return TemplateDraftResponse{}, templateCallError(callCtx, err)
	}
	start := time.Now()
	resp, err := g.provider.GenerateDraft(callCtx, req)
	g.logCall(phase, profile, in, resp, err, time.Since(start))
	if tally, ok := ctx.Value(templateUsageTallyKey{}).(*templateUsageTally); ok && err == nil {
		tally.add(resp.Usage)
	}
	if err != nil {
		return resp, templateCallError(callCtx, err)
	}
	return resp, nil
}

// templateCallError sorts a failed call into the generator's two errors.
func templateCallError(callCtx context.Context, err error) error {
	// The privacy guard's refusal is fatal and keeps its identity (%w all the
	// way up), so no caller can absorb it as an ordinary provider failure.
	if errors.Is(err, ErrTemplatePrivacyLeak) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return ErrTemplateGenerationTimeout
	}
	return fmt.Errorf("%w: %v", ErrTemplateGenerationProvider, err)
}

// logCall writes the one line per provider call. Usage stays out of the HTTP
// response; this line is where cache hits are observed.
func (g *defaultTemplateGenerator) logCall(phase string, profile TemplateCallProfile, in TemplateGenerationInput, resp TemplateDraftResponse, err error, dur time.Duration) {
	kind := profile.Kind
	if kind == "" {
		kind = templateCallKind(in)
	}
	finish := resp.FinishReason
	if err != nil {
		finish = "error"
	} else if finish == "" {
		finish = "none"
	}
	u := resp.Usage
	g.config.Logf("template generation: phase=%s kind=%s carrier=%s prompt=%d cache_hit=%d cache_miss=%d completion=%d reasoning=%d finish=%s dur=%dms",
		phase, kind, in.EntityType, u.Prompt, u.CacheHit, u.CacheMiss, u.Completion, u.Reasoning, finish, dur.Milliseconds())
}

// parseTemplateDraft parses a model reply into a draft and lints it. It stops
// short of the decision to keep the draft: a repair may replace it first.
func parseTemplateDraft(in TemplateGenerationInput, resp TemplateDraftResponse) (templateDraft, error) {
	if in.Target == TemplateTargetBundle {
		return parseBundleDraft(in, resp)
	}
	return parseSingleDraft(in, in.Target, resp)
}

// parseSingleDraft parses a {content, explanation} draft for a slot or
// metaschema target and validates it. Malformed JSON is a provider error
// (mirrors MRQL); a syntactically-valid but semantically-invalid draft is
// returned with valid:false so the user can review and apply anyway. A reply
// cut off at max_tokens is never an error: whatever arrived is returned with
// valid:false and the truncation issue.
func parseSingleDraft(in TemplateGenerationInput, target string, resp TemplateDraftResponse) (templateDraft, error) {
	truncated := resp.FinishReason == "length"
	var draft struct {
		Content     string `json:"content"`
		Explanation string `json:"explanation"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(resp.Content)), &draft); err != nil {
		if truncated {
			return templateDraft{result: truncatedTemplateResult(target), truncated: true}, nil
		}
		return templateDraft{}, fmt.Errorf("%w: provider returned invalid JSON", ErrTemplateGenerationProvider)
	}
	content := strings.TrimSpace(draft.Content)
	// Nothing to review is the one shape that stays a provider error. Size and
	// truncation are judged before the explanation, which only describes the
	// draft: a draft without one is still reviewable.
	if !truncated && content == "" {
		return templateDraft{}, fmt.Errorf("%w: provider returned an invalid draft shape", ErrTemplateGenerationProvider)
	}

	issues := []shortcodes.LintIssue{}
	if truncated {
		issues = append(issues, templateTruncationIssue())
	}
	if len(content) > MaxTemplateGeneratedContentLength {
		field := in.Slot
		if target == TemplateTargetMetaSchema {
			field = "MetaSchema"
		}
		issues = append(issues, templateOversizeIssue(field, len(content)))
	}
	explanation, explanationIssues := templateExplanation(draft.Explanation, truncated)
	issues = append(issues, explanationIssues...)
	if content != "" {
		issues = append(issues, validateTemplateContent(target, in, in.Slot, content, singleSlotIsCSS(in))...)
	}
	return templateDraft{parsed: true, truncated: truncated, result: &TemplateGenerationResult{
		Target:      target,
		Content:     content,
		Explanation: explanation,
		Valid:       !hasErrorIssue(issues),
		Issues:      issues,
	}}, nil
}

// templateExplanation trims and clips the model's explanation. A missing or
// overlong one is a warning, unless the reply was cut off, which already says
// why the explanation may be missing.
func templateExplanation(raw string, truncated bool) (string, []shortcodes.LintIssue) {
	explanation := strings.TrimSpace(raw)
	var issues []shortcodes.LintIssue
	switch {
	case len(explanation) > MaxTemplateGeneratedExplanationLength:
		explanation = explanation[:MaxTemplateGeneratedExplanationLength]
		if !truncated {
			issues = append(issues, shortcodes.LintIssue{Severity: shortcodes.SeverityWarning, Message: fmt.Sprintf("The model's explanation was shortened to %d bytes.", MaxTemplateGeneratedExplanationLength)})
		}
	case explanation == "" && !truncated:
		issues = append(issues, shortcodes.LintIssue{Severity: shortcodes.SeverityWarning, Message: "The model gave no explanation for this draft."})
	}
	return explanation, issues
}

// truncatedTemplateResult is the result for a reply cut off before anything
// usable arrived: empty, or JSON that stops mid-value.
func truncatedTemplateResult(target string) *TemplateGenerationResult {
	return &TemplateGenerationResult{
		Target: target,
		Valid:  false,
		Issues: []shortcodes.LintIssue{templateTruncationIssue()},
	}
}

// parseBundleDraft parses a {slots, explanation} draft. A reply cut off at
// max_tokens degrades to a reviewable invalid result with the truncation
// issue; one that is malformed although the model stopped on its own degrades
// with a message telling the user to generate slots individually. Neither has
// a draft to repair.
func parseBundleDraft(in TemplateGenerationInput, resp TemplateDraftResponse) (templateDraft, error) {
	truncated := resp.FinishReason == "length"
	var draft struct {
		Slots       map[string]string `json:"slots"`
		Explanation string            `json:"explanation"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(resp.Content)), &draft); err != nil {
		if truncated {
			return templateDraft{result: truncatedTemplateResult(TemplateTargetBundle), truncated: true}, nil
		}
		return templateDraft{result: &TemplateGenerationResult{
			Target: TemplateTargetBundle,
			Valid:  false,
			Issues: []shortcodes.LintIssue{{
				Severity: shortcodes.SeverityError,
				Message:  "The whole-template response was too large or malformed. Try generating slots individually.",
			}},
		}}, nil
	}
	if len(draft.Slots) == 0 {
		if truncated {
			return templateDraft{result: truncatedTemplateResult(TemplateTargetBundle), truncated: true}, nil
		}
		return templateDraft{}, fmt.Errorf("%w: provider returned no slots", ErrTemplateGenerationProvider)
	}

	explanation, _ := templateExplanation(draft.Explanation, true)

	result := &TemplateGenerationResult{
		Target:      TemplateTargetBundle,
		Slots:       map[string]string{},
		Explanation: explanation,
		Issues:      []shortcodes.LintIssue{},
		SlotIssues:  map[string][]shortcodes.LintIssue{},
	}
	if truncated {
		result.Issues = append(result.Issues, templateTruncationIssue())
	}
	// Only keep slots the handler asked for, in a stable order, and lint each.
	allowed := in.BundleSlots
	if len(allowed) == 0 {
		for k := range draft.Slots {
			allowed = append(allowed, k)
		}
	}
	requested := make(map[string]bool, len(allowed))
	for _, slotName := range allowed {
		requested[slotName] = true
	}
	// A pair is applied whole or not at all. A model that stopped on its own and
	// returned half a pair broke the contract: that is a pair error, which a
	// repair may fix and which is a provider error if it stays. A reply cut off
	// part way through a pair merely ran out, so the half that arrived is kept
	// for review with an issue naming the missing companion, and the client
	// refuses to apply it.
	var pairErrors []templatePairError
	halfPair := map[string]string{}
	for _, slotName := range allowed {
		if strings.HasSuffix(slotName, "CSS") || !requested[slotName+"CSS"] {
			continue
		}
		_, htmlPresent := draft.Slots[slotName]
		_, cssPresent := draft.Slots[slotName+"CSS"]
		if htmlPresent != cssPresent {
			if !truncated {
				if htmlPresent {
					pairErrors = append(pairErrors, templatePairError{Present: slotName, Missing: slotName + "CSS"})
				} else {
					pairErrors = append(pairErrors, templatePairError{Present: slotName + "CSS", Missing: slotName})
				}
				continue
			}
			if htmlPresent {
				halfPair[slotName] = slotName + "CSS"
			} else {
				halfPair[slotName+"CSS"] = slotName
			}
		}
	}
	for _, slotName := range allowed {
		content, ok := draft.Slots[slotName]
		if !ok {
			continue
		}
		content = strings.TrimSpace(content)
		// An explicitly empty slot clears its editor; an absent key leaves it unspecified.
		result.Slots[slotName] = content
		var issues []shortcodes.LintIssue
		if missing, half := halfPair[slotName]; half {
			issues = append(issues, shortcodes.LintIssue{
				Severity: shortcodes.SeverityError,
				Message:  fmt.Sprintf("%s came back without %s before the reply was cut off, so this pair cannot be applied.", slotName, missing),
			})
		}
		if len(content) > MaxTemplateGeneratedContentLength {
			issues = append(issues, templateOversizeIssue(slotName, len(content)))
		}
		// One input covers every slot of a bundle, so its Mode says nothing
		// about the slot in hand: CustomCSS and its companions are stylesheets.
		issues = append(issues, validateTemplateContent(TemplateTargetSlot, in, slotName, content, strings.HasSuffix(slotName, "CSS"))...)
		if len(issues) > 0 {
			result.SlotIssues[slotName] = issues
		}
		result.Issues = append(result.Issues, issues...)
	}
	if len(result.Slots) == 0 && !truncated {
		return templateDraft{}, fmt.Errorf("%w: provider returned no recognized slots", ErrTemplateGenerationProvider)
	}
	result.Valid = !hasErrorIssue(result.Issues)
	return templateDraft{result: result, pairErrors: pairErrors, truncated: truncated, parsed: true}, nil
}

// singleSlotIsCSS reports whether a slot-target draft is a stylesheet.
//
// The slot decides whenever there is one. It is the half the handler validates
// (templateGenerateSlotAllowed) and the half that actually names the document,
// so a client that names CustomCSS and mislabels or omits the mode still gets
// the placement warnings — and, more importantly, one that names a markup slot
// is not read as CSS because it mislabelled the mode. That direction is not a
// harmless false positive. At a non-attribute position — where a stylesheet
// interpolation sits — shortcodes' CSS branch *returns* in place of the markup
// checks rather than adding to them, so a markup draft judged as CSS loses the
// raw= "becomes real elements on the page" warning, which is the XSS one.
// (Inside an attribute value the CSS note is merely appended and nothing is
// lost; the non-attribute case is the one that costs something.) Mode answers
// only when no slot is named, and an unlabelled request then falls through to
// markup, the safe reading.
func singleSlotIsCSS(in TemplateGenerationInput) bool {
	if in.Slot != "" {
		return strings.HasSuffix(in.Slot, "CSS")
	}
	return strings.EqualFold(in.Mode, "css")
}

// validateTemplateContent lints slot/bundle content as shortcodes and validates
// metaschema content as JSON + JSON Schema. Returned issues are never fatal —
// they flag the draft for review.
//
// slot is the template field the content is for, "" when none is named.
//
// cssMode is a parameter rather than something read off in, because the caller
// is the only one who knows: a CustomCSS slot is a stylesheet with no <style>
// wrapper of its own, so nothing in the text says so, and finishBundle shares
// one input across every slot it validates.
func validateTemplateContent(target string, in TemplateGenerationInput, slot, content string, cssMode bool) []shortcodes.LintIssue {
	var issues []shortcodes.LintIssue
	// A Placeholder in a Draft is an error (P11), so repair runs and a draft
	// that still has one comes back invalid and withheld.
	if placeholder, bad := in.Privacy.ContainsIssued(content); bad {
		issues = append(issues, shortcodes.LintIssue{Severity: shortcodes.SeverityError, Message: templatePlaceholderIssuePrefix + placeholder + ", which can never be applied; reference the field with [meta]/[property] instead."})
	}
	if target == TemplateTargetMetaSchema {
		return append(issues, validateMetaSchemaJSON(content, shortcodes.MetaSchemaLintOptions{
			DisplayTypes:          in.DisplayTypes,
			DisplayTypesTruncated: in.DisplayTypesTruncated,
		})...)
	}
	linted := shortcodes.Lint(content, shortcodes.LintOptions{
		Known:        in.Known,
		ValidateMRQL: in.ValidateMRQL,
		CSSMode:      cssMode,
		Carrier:      shortcodes.IsCarrierSlot(slot),
		PublicShare:  shortcodes.IsShareSlot(slot),
		EntityType:   in.EntityType,
	})
	issues = append(issues, linted...)
	if issues == nil {
		return []shortcodes.LintIssue{}
	}
	return issues
}

// templatePlaceholderIssuePrefix opens the error issue of a draft that carries
// an issued Placeholder, so a fan-out can tell it from other residual errors.
const templatePlaceholderIssuePrefix = "The draft contains the Placeholder "

// withholdPlaceholders is the final pass of P11 for classic mode, over the
// result as assembled (so it covers planner CSS appended into CustomCSS): any
// field that carries an issued Placeholder is emptied and listed in
// WithheldFields with an error issue; a pair is withheld whole.
func withholdPlaceholders(result *TemplateGenerationResult, in TemplateGenerationInput) {
	var bad []string
	check := func(field, content string) {
		if _, found := in.Privacy.ContainsIssued(content); found {
			bad = append(bad, field)
		}
	}
	if result.Target == TemplateTargetMetaSchema {
		check("MetaSchema", result.Content)
	} else if result.Target != TemplateTargetBundle {
		check(in.Slot, result.Content)
	}
	for slot, content := range result.Slots {
		check(slot, content)
	}
	withholdFields(result, bad, in.Slot)
}

// withholdFields empties the named fields and their pair partners, lists them in
// WithheldFields (sorted, once) and adds an error issue for each.
func withholdFields(result *TemplateGenerationResult, fields []string, standaloneField string) {
	set := map[string]bool{}
	for _, f := range result.WithheldFields {
		set[f] = true
	}
	add := func(f string) { set[f] = true }
	for _, f := range fields {
		add(f)
		if strings.HasSuffix(f, "CSS") && f != "CustomCSS" {
			if _, ok := result.Slots[strings.TrimSuffix(f, "CSS")]; ok {
				add(strings.TrimSuffix(f, "CSS"))
			}
		} else if _, ok := result.Slots[f+"CSS"]; ok {
			add(f + "CSS")
		}
	}
	names := make([]string, 0, len(set))
	for f := range set {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		already := false
		for _, w := range result.WithheldFields {
			already = already || w == f
		}
		if already {
			continue
		}
		issue := shortcodes.LintIssue{Severity: shortcodes.SeverityError, Message: f + " was withheld: it contains a Placeholder, which can never be applied."}
		if result.Target == TemplateTargetBundle {
			if _, ok := result.Slots[f]; ok {
				result.Slots[f] = ""
				if result.SlotIssues == nil {
					result.SlotIssues = map[string][]shortcodes.LintIssue{}
				}
				result.SlotIssues[f] = append(result.SlotIssues[f], issue)
			}
		} else {
			result.Content = ""
		}
		result.Issues = append(result.Issues, issue)
	}
	result.WithheldFields = names
	result.Valid = result.Valid && len(names) == 0
}

// validateMetaSchemaJSON reports a draft that is not JSON or does not compile
// as the only issue, and otherwise the app-specific lint of a schema that
// compiles.
func validateMetaSchemaJSON(content string, opts shortcodes.MetaSchemaLintOptions) []shortcodes.LintIssue {
	return validateMetaSchemaJSONContext(context.Background(), content, opts)
}

// validateMetaSchemaJSONContext is validateMetaSchemaJSON for a caller with a
// context, a Generation run: the context is checked between the compile's
// phases and before each regexp compile (the library's own compile cannot be
// interrupted), and a cancelled check is an error, never a clean verdict.
func validateMetaSchemaJSONContext(ctx context.Context, content string, opts shortcodes.MetaSchemaLintOptions) []shortcodes.LintIssue {
	var probe any
	if err := json.Unmarshal([]byte(content), &probe); err != nil {
		return []shortcodes.LintIssue{{Severity: shortcodes.SeverityError, Message: "Generated MetaSchema is not valid JSON: " + err.Error()}}
	}
	if err := ctx.Err(); err != nil {
		return []shortcodes.LintIssue{{Severity: shortcodes.SeverityError, Message: "MetaSchema check stopped: " + err.Error()}}
	}
	// The write paths' rule (findings 17/93), so a generated schema and an
	// authored one are held to the same compile.
	if err := ValidateMetaSchemaContext(ctx, content); err != nil {
		return []shortcodes.LintIssue{{Severity: shortcodes.SeverityError, Message: "Generated MetaSchema is not a valid JSON Schema: " + err.Error()}}
	}
	if issues := shortcodes.LintMetaSchema(content, opts); issues != nil {
		return issues
	}
	return []shortcodes.LintIssue{}
}

func hasErrorIssue(issues []shortcodes.LintIssue) bool {
	for _, i := range issues {
		if i.Severity == shortcodes.SeverityError {
			return true
		}
	}
	return false
}
