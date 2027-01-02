package application_context

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mahresources/constants"
	"mahresources/contracts"
)

const GroupAI SettingGroup = "ai"

var aiProviders = []string{"deepseek", "openrouter", "openai", "anthropic", aiCustomProvider}

// aiCustomProvider is the OpenAI-compatible server an administrator names with
// settingAICustomBaseURL (llama.cpp, vLLM, LM Studio and the like). Its key is
// optional.
const (
	aiCustomProvider       = "custom"
	settingAICustomBaseURL = "ai_custom_base_url"
)

var aiFeatures = []string{"mrql", "template", aiPluginFeature, aiAssistantFeature}

// aiOptInFeatures are off until an administrator chooses a provider, also on a
// server that has keys, and they imply no model. Each can offer further providers
// beside the chosen one, and says per provider what its model reads.
var aiOptInFeatures = []string{aiPluginFeature, aiAssistantFeature}

// aiPluginFeature is what plugins may ask through mah.agent, aiAssistantFeature
// the chat.
const (
	aiPluginFeature               = "plugin"
	aiAssistantFeature            = "assistant"
	aiProviderOff                 = "off"
	settingAIPluginAllowPlainHTTP = "ai_plugin_allow_plain_http"
	// Whether the assistant may see the names of all tags, and if not, the ids of
	// those it may see beside the ones on the entities it reads.
	settingAIAssistantAllTags = "ai_assistant_all_tags"
	settingAIAssistantTags    = "ai_assistant_tags"
	defaultAIOptInTimeout     = 120 * time.Second
)

// Values of ai_<feature>_<provider>_input: what that model can read.
const (
	aiInputText      = "text"
	aiInputImages    = "images"
	aiInputImagesPDF = "images_pdf"
)

func aiProviderKey(feature string) string  { return "ai_" + feature + "_provider" }
func aiAlsoOfferKey(feature string) string { return "ai_" + feature + "_also_offer" }

func aiProfileKey(feature, provider, kind, field string) string {
	if kind != "" {
		kind += "_"
	}
	return "ai_" + feature + "_" + provider + "_" + kind + field
}

func addAISettingSpecs(specs map[string]SettingSpec) {
	addAIHarnessSettingSpecs(specs)
	for _, provider := range aiProviders {
		key := "ai_" + provider + "_api_key"
		specs[key] = SettingSpec{Key: key, Label: provider + " API key", Description: "Write-only provider credential. Clear disables the environment fallback; reset restores it.", Group: GroupAI, Type: SettingTypeString, Secret: true, StringValidator: validateAIKey}
	}
	specs[settingAICustomBaseURL] = SettingSpec{Key: settingAICustomBaseURL, Label: "custom provider base URL", Description: "API base of an OpenAI-compatible server, such as http://host:8080/v1; requests go to <base>/chat/completions. Empty leaves the custom provider unconfigured.", Group: GroupAI, Type: SettingTypeString, StringValidator: validateAICustomBaseURL}
	for _, feature := range aiFeatures {
		key := aiProviderKey(feature)
		specs[key] = SettingSpec{Key: key, Label: feature + " provider", Group: GroupAI, Type: SettingTypeString, StringValidator: validateAIProvider}
		kinds := []string{""}
		if feature == "template" {
			kinds = append(kinds, templateKinds...)
		}
		for _, provider := range aiProviders {
			for _, kind := range kinds {
				for _, field := range []string{"model", "max_tokens", "timeout"} {
					key := aiProfileKey(feature, provider, kind, field)
					spec := SettingSpec{Key: key, Label: strings.ReplaceAll(key, "_", " "), Group: GroupAI}
					switch field {
					case "model":
						spec.Type = SettingTypeString
						spec.StringValidator = validateAIModel
					case "max_tokens":
						spec.Type = SettingTypeInt
						spec.MinNumeric = 0
						spec.MaxNumeric = 65536
						spec.AllowZero = true
					case "timeout":
						spec.Type = SettingTypeDuration
						spec.MinNumeric = 0
						spec.MaxNumeric = int64(10 * time.Minute)
					}
					specs[key] = spec
				}
			}
		}
	}
	addAIOptInSettingSpecs(specs)
}

// addAIOptInSettingSpecs adds what only the opt-in features have, and lets their
// provider be off.
func addAIOptInSettingSpecs(specs map[string]SettingSpec) {
	what := map[string][2]string{
		aiPluginFeature: {
			"Where requests that a person approves in a plugin's review window go. off keeps plugins from asking an AI at all.",
			"Further providers a person may send a plugin's request to, by name, separated by commas. Empty: nobody but the chosen provider, whatever keys and models are saved.",
		},
		aiAssistantFeature: {
			"Who answers in the chat with the assistant. off hides the chat.",
			"Further providers a person may choose for a chat, by name, separated by commas. Empty: nobody but the chosen provider, whatever keys and models are saved.",
		},
	}
	for _, feature := range aiOptInFeatures {
		key := aiProviderKey(feature)
		specs[key] = SettingSpec{Key: key, Label: feature + " provider", Description: what[feature][0], Group: GroupAI, Type: SettingTypeString, StringValidator: validateAIOptInProvider}
		key = aiAlsoOfferKey(feature)
		specs[key] = SettingSpec{Key: key, Label: feature + " providers also on offer", Description: what[feature][1], Group: GroupAI, Type: SettingTypeString, StringValidator: validateAIAlsoOffer}
		for _, provider := range aiProviders {
			key := aiProfileKey(feature, provider, "", "input")
			specs[key] = SettingSpec{Key: key, Label: strings.ReplaceAll(key, "_", " "), Description: "What this model can read: text, images or images_pdf.", Group: GroupAI, Type: SettingTypeString, StringValidator: validateAIInput}
		}
	}
	specs[settingAIPluginAllowPlainHTTP] = SettingSpec{Key: settingAIPluginAllowPlainHTTP, Label: "plugin AI over plain HTTP", Description: "Set to 1 to let plugins ask an AI over plain HTTP too. A plugin written to do so could then send without anybody pressing Send, so turn it on only if you trust every plugin that has this permission. 0 = a secure connection (https) is needed.", Group: GroupAI, Type: SettingTypeInt, MinNumeric: 0, MaxNumeric: 1, AllowZero: true}
	specs[settingAIAssistantAllTags] = SettingSpec{Key: settingAIAssistantAllTags, Label: "assistant sees all tag names", Description: "Set to 1 to let the assistant read the names of all tags, not only of those on what was added to a chat. 0 = it also sees the tags of the allow list, if there is one.", Group: GroupAI, Type: SettingTypeInt, MinNumeric: 0, MaxNumeric: 1, AllowZero: true}
	specs[settingAIAssistantTags] = SettingSpec{Key: settingAIAssistantTags, Label: "tags the assistant may see", Description: "IDs of tags whose names the assistant may read and suggest in any chat, separated by commas.", Group: GroupAI, Type: SettingTypeString, StringValidator: validateAITagList}
}

// Runtime settings of template generation runs (plan section 7), in the "ai"
// group beside the per-kind profiles.
const (
	settingTemplateGenerationMode = "ai_template_generation_mode"
	settingTemplateMaxTurns       = "ai_template_max_turns"
	settingTemplateRunDeadline    = "ai_template_run_deadline"
	settingTemplateRunTokenBudget = "ai_template_run_token_budget"
	settingTemplatePrivacyMode    = "ai_template_privacy_mode"
)

// Values of ai_template_privacy_mode.
const (
	TemplatePrivacyModePerRun = "per-run"
	TemplatePrivacyModeAlways = "always"
)

func addAIHarnessSettingSpecs(specs map[string]SettingSpec) {
	specs[settingTemplateGenerationMode] = SettingSpec{Key: settingTemplateGenerationMode, Label: "template generation mode", Description: "harness runs a tool-calling Generation run; classic keeps the single-call draft with repair and fan-out.", Group: GroupAI, Type: SettingTypeString, StringValidator: validateTemplateGenerationMode}
	specs[settingTemplatePrivacyMode] = SettingSpec{Key: settingTemplatePrivacyMode, Label: "template privacy mode", Description: "per-run lets each generation choose Privacy mode in its Disclosure (on by default); always requires it and refuses a request that turns it off.", Group: GroupAI, Type: SettingTypeString, StringValidator: validateTemplatePrivacyMode}
	specs[settingTemplateMaxTurns] = SettingSpec{Key: settingTemplateMaxTurns, Label: "template run max turns", Description: "Turns a Generation run may take, 1 to 20.", Group: GroupAI, Type: SettingTypeInt, MinNumeric: 1, MaxNumeric: 20}
	specs[settingTemplateRunDeadline] = SettingSpec{Key: settingTemplateRunDeadline, Label: "template run deadline", Description: "Wall-clock limit of a Generation run, 30s to 15m.", Group: GroupAI, Type: SettingTypeDuration, MinNumeric: int64(30 * time.Second), MaxNumeric: int64(15 * time.Minute)}
	specs[settingTemplateRunTokenBudget] = SettingSpec{Key: settingTemplateRunTokenBudget, Label: "template run token budget", Description: "Token budget of a Generation run, 100000 to 2000000; cached prompt tokens count a quarter.", Group: GroupAI, Type: SettingTypeInt, MinNumeric: 100000, MaxNumeric: 2000000}
}

func validateTemplatePrivacyMode(value string) error {
	if value == TemplatePrivacyModePerRun || value == TemplatePrivacyModeAlways {
		return nil
	}
	return fmt.Errorf("privacy mode must be per-run or always")
}

func validateTemplateGenerationMode(value string) error {
	if value == TemplateGenerationModeHarness || value == TemplateGenerationModeClassic {
		return nil
	}
	return fmt.Errorf("mode must be harness or classic")
}

func validateAIProvider(value string) error {
	for _, provider := range aiProviders {
		if value == provider {
			return nil
		}
	}
	return fmt.Errorf("provider must be deepseek, openrouter, openai, anthropic or custom")
}

// validateAIOptInProvider also takes off.
func validateAIOptInProvider(value string) error {
	if value == aiProviderOff || validateAIProvider(value) == nil {
		return nil
	}
	return fmt.Errorf("provider must be off, deepseek, openrouter, openai, anthropic or custom")
}

func validateAIAlsoOffer(value string) error {
	for _, provider := range splitAIList(value) {
		if validateAIProvider(provider) != nil {
			return fmt.Errorf("%q is not a provider: name deepseek, openrouter, openai, anthropic or custom, separated by commas", provider)
		}
	}
	return nil
}

func splitAIList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	names := strings.Split(value, ",")
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return names
}

func validateAIInput(value string) error {
	switch value {
	case aiInputText, aiInputImages, aiInputImagesPDF:
		return nil
	}
	return fmt.Errorf("input must be text, images or images_pdf")
}

func validateAITagList(value string) error {
	_, err := parseAITagList(value)
	return err
}

func parseAITagList(value string) ([]uint, error) {
	var ids []uint
	for _, text := range splitAIList(value) {
		id, err := strconv.ParseUint(text, 10, 32)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("%q is not the ID of a tag: give IDs, separated by commas", text)
		}
		ids = append(ids, uint(id))
	}
	return ids, nil
}

// validateAICustomBaseURL accepts an empty value or an absolute http(s) URL.
// The base is shown in the Disclosure, so it may not carry credentials, a
// query or a fragment.
func validateAICustomBaseURL(value string) error {
	if value == "" {
		return nil
	}
	if strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("base URL must not contain whitespace or control characters")
	}
	if err := validateHTTPBaseURL(value); err != nil {
		return err
	}
	u, _ := url.Parse(value)
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(value, "#") {
		return fmt.Errorf("base URL must not contain user info, a query or a fragment")
	}
	return nil
}

// aiCustomEndpoint is the Chat Completions URL under a custom base URL.
func aiCustomEndpoint(base string) string {
	return strings.TrimRight(base, "/") + "/chat/completions"
}

func validateAIKey(value string) error {
	if len(value) > 8192 || strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("API key must contain at most 8192 bytes and no whitespace or control characters")
	}
	return nil
}

func validateAIModel(value string) error {
	if len(value) > 256 || strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("model ID must contain at most 256 bytes and no whitespace or control characters")
	}
	return nil
}

// AddAIGenerationDefaults seeds boot fallbacks before RuntimeSettings.Load.
// Only DeepSeek has an implicit model, and not for the opt-in features; everything
// else requires an explicit ID.
func AddAIGenerationDefaults(values map[string]any, boot TemplateGenerationConfig, keys map[string]string) {
	if boot.Model == "" {
		boot.Model = DefaultDeepSeekMRQLGenerationModel
	}
	values[settingTemplateGenerationMode] = TemplateGenerationModeHarness
	values[settingTemplatePrivacyMode] = TemplatePrivacyModePerRun
	values[settingTemplateMaxTurns] = DefaultTemplateMaxTurns
	values[settingTemplateRunDeadline] = DefaultTemplateRunDeadline
	values[settingTemplateRunTokenBudget] = DefaultTemplateRunTokenBudget
	values[settingAICustomBaseURL] = ""
	for _, provider := range aiProviders {
		values["ai_"+provider+"_api_key"] = keys[provider]
		if provider == "deepseek" {
			values["ai_"+provider+"_api_key"] = boot.APIKey
		}
	}
	for _, feature := range aiFeatures {
		values[aiProviderKey(feature)] = "deepseek"
		kinds := []string{""}
		if feature == "template" {
			kinds = append(kinds, templateKinds...)
		}
		for _, provider := range aiProviders {
			for _, kind := range kinds {
				model := ""
				if provider == "deepseek" && !slices.Contains(aiOptInFeatures, feature) {
					if kind == "" {
						model = boot.Model
					} else {
						model = boot.Overrides[kind].Model
					}
				}
				values[aiProfileKey(feature, provider, kind, "model")] = model
				values[aiProfileKey(feature, provider, kind, "max_tokens")] = 0
				values[aiProfileKey(feature, provider, kind, "timeout")] = time.Duration(0)
			}
		}
	}
	for _, feature := range aiOptInFeatures {
		values[aiProviderKey(feature)] = aiProviderOff
		values[aiAlsoOfferKey(feature)] = ""
		for _, provider := range aiProviders {
			input := aiInputImagesPDF
			if provider == "deepseek" || provider == aiCustomProvider {
				input = aiInputImages
			}
			values[aiProfileKey(feature, provider, "", "input")] = input
		}
	}
	values[settingAIPluginAllowPlainHTTP] = 0
	values[settingAIAssistantAllTags] = 0
	values[settingAIAssistantTags] = ""
}

type runtimeAIGeneration struct {
	settings *RuntimeSettings
	boot     TemplateGenerationConfig
	client   *http.Client
	slots    chan struct{}
	// wrapDraft and wrapConversation decorate the providers this instance
	// builds (the template eval's recorder). Nil leaves them untouched.
	wrapDraft        func(TemplateDraftProvider) TemplateDraftProvider
	wrapConversation func(TemplateConversationProvider) TemplateConversationProvider
}

func newRuntimeAIGeneration(settings *RuntimeSettings, boot TemplateGenerationConfig, client *http.Client) *runtimeAIGeneration {
	if boot.Model == "" {
		boot.Model = DefaultDeepSeekMRQLGenerationModel
	}
	if boot.Timeout <= 0 {
		boot.Timeout = DefaultDeepSeekMRQLGenerationTimeout
	}
	if boot.ProviderSlots <= 0 {
		boot.ProviderSlots = DefaultTemplateProviderSlots
	}
	// Do not retain a caller-owned mutable map across runtime operations.
	overrides := make(map[string]TemplateCallOverride, len(boot.Overrides))
	for kind, override := range boot.Overrides {
		overrides[kind] = override
	}
	boot.Overrides = overrides
	return &runtimeAIGeneration{settings: settings, boot: boot, client: client, slots: make(chan struct{}, boot.ProviderSlots)}
}

// InstallAIGeneration installs shared runtime-aware generators even without keys.
// Call once after settings load and before serving requests/context copies.
func (ctx *MahresourcesContext) InstallAIGeneration(boot TemplateGenerationConfig, client *http.Client) {
	boot.Postgres = ctx.Config.DbType == constants.DbTypePosgres
	g := newRuntimeAIGeneration(ctx.Settings(), boot, client)
	ctx.SetMRQLGenerator(g)
	ctx.SetTemplateGenerator(g)
}

// InstallAIGenerationWrapped is InstallAIGeneration with each template provider
// the runtime generator builds passed through a decorator (either may be nil).
// The eval uses it to record calls while exercising the production mode
// dispatch and profile resolution.
func (ctx *MahresourcesContext) InstallAIGenerationWrapped(boot TemplateGenerationConfig, client *http.Client, wrapDraft func(TemplateDraftProvider) TemplateDraftProvider, wrapConversation func(TemplateConversationProvider) TemplateConversationProvider) {
	boot.Postgres = ctx.Config.DbType == constants.DbTypePosgres
	g := newRuntimeAIGeneration(ctx.Settings(), boot, client)
	g.wrapDraft, g.wrapConversation = wrapDraft, wrapConversation
	ctx.SetMRQLGenerator(g)
	ctx.SetTemplateGenerator(g)
}

func (g *runtimeAIGeneration) snapshot() map[string]any {
	keys := make([]string, 0)
	for key, spec := range g.settings.specs {
		if spec.Group == GroupAI {
			keys = append(keys, key)
		}
	}
	return g.settings.snapshot(keys)
}

type aiResolvedProfile struct {
	provider, key, model string
	// endpoint is set only for the custom provider, from its base URL.
	endpoint  string
	maxTokens int
	timeout   time.Duration
	template  TemplateGenerationConfig
}

func (g *runtimeAIGeneration) resolve(values map[string]any, feature string) aiResolvedProfile {
	provider, _ := values[aiProviderKey(feature)].(string)
	return g.resolveProvider(values, feature, provider)
}

// resolveProvider resolves a provider's profile for a feature whether or not
// the feature has chosen it.
func (g *runtimeAIGeneration) resolveProvider(values map[string]any, feature, provider string) aiResolvedProfile {
	getString := func(kind, field string) string {
		v, _ := values[aiProfileKey(feature, provider, kind, field)].(string)
		return v
	}
	getTokens := func(kind string) int {
		v, _ := values[aiProfileKey(feature, provider, kind, "max_tokens")].(int)
		return v
	}
	getTimeout := func(kind string) time.Duration {
		v, _ := values[aiProfileKey(feature, provider, kind, "timeout")].(time.Duration)
		return v
	}
	key, _ := values["ai_"+provider+"_api_key"].(string)
	p := aiResolvedProfile{provider: provider, key: key, model: getString("", "model"), timeout: 60 * time.Second, maxTokens: 8192}
	if provider == aiCustomProvider {
		if base, _ := values[settingAICustomBaseURL].(string); base != "" {
			p.endpoint = aiCustomEndpoint(base)
		}
	}
	switch {
	case slices.Contains(aiOptInFeatures, feature):
		p.timeout = defaultAIOptInTimeout
	case provider == "deepseek":
		p.timeout = g.boot.Timeout
		p.maxTokens = 800
	}
	if v := getTimeout(""); v > 0 {
		p.timeout = v
	}
	if v := getTokens(""); v > 0 {
		p.maxTokens = v
	}
	if feature != "template" {
		return p
	}
	cfg := g.boot
	cfg.APIKey, cfg.Model, cfg.Timeout = key, p.model, p.timeout
	cfg.KeyOptional = provider == aiCustomProvider
	cfg.Overrides = make(map[string]TemplateCallOverride, len(templateKinds))
	if provider != "deepseek" {
		cfg.BundleDeadline = 120 * time.Second
	}
	for _, kind := range templateKinds {
		profile := g.boot.profileFor(kind)
		if provider != "deepseek" {
			profile.Thinking = false
			profile.MaxTokens = 8192
			profile.Timeout = 60 * time.Second
			if kind == TemplateKindBundle {
				profile.MaxTokens = 16384
				profile.Timeout = 120 * time.Second
			}
		}
		profile.Model = getString(kind, "model")
		if profile.Model == "" {
			profile.Model = p.model
		}
		if v := getTokens(""); v > 0 {
			profile.MaxTokens = v
		}
		if v := getTimeout(""); v > 0 {
			profile.Timeout = v
		}
		if v := getTokens(kind); v > 0 {
			profile.MaxTokens = v
		}
		if v := getTimeout(kind); v > 0 {
			profile.Timeout = v
		}
		cfg.Overrides[kind] = TemplateCallOverride{Model: profile.Model, Thinking: profile.Thinking, Timeout: profile.Timeout, MaxTokens: profile.MaxTokens}
	}
	p.template = cfg
	return p
}

func (p aiResolvedProfile) configured() bool {
	if p.provider == aiCustomProvider {
		return p.endpoint != "" && p.model != ""
	}
	return validateAIProvider(p.provider) == nil && strings.TrimSpace(p.key) != "" && p.model != ""
}

func (g *runtimeAIGeneration) GenerateMRQL(ctx context.Context, prompt string) (*MRQLGenerationResult, error) {
	p := g.resolve(g.snapshot(), "mrql")
	if !p.configured() {
		return nil, ErrMRQLGenerationNotConfigured
	}
	provider := NewGenerationMRQLDraftProvider(p.provider, p.key, p.model, p.maxTokens, g.client)
	pointProviderAt(provider, p.endpoint)
	return NewMRQLGenerator(provider, MRQLGenerationConfig{APIKey: p.key, KeyOptional: p.provider == aiCustomProvider, Model: p.model, Timeout: p.timeout, Postgres: g.boot.Postgres}).GenerateMRQL(ctx, prompt)
}

// newTemplateConversationProvider builds the tool-calling provider for a
// harness run. It is a variable so tests can install a scripted conversation;
// production always uses NewGenerationConversationProvider.
var newTemplateConversationProvider = NewGenerationConversationProvider

// afterTemplateSnapshot, when set by a test, runs right after
// templateGenerator takes its settings snapshot, so a test can change a setting
// at the one moment a second read would see it.
var afterTemplateSnapshot func()

// templateGenerator binds the generation mode and a generator to one settings
// snapshot.
func (g *runtimeAIGeneration) templateGenerator() (TemplateGenerationPrep, error) {
	values := g.snapshot()
	if afterTemplateSnapshot != nil {
		afterTemplateSnapshot()
	}
	p := g.resolve(values, "template")
	if !p.configured() {
		return TemplateGenerationPrep{}, ErrTemplateGenerationNotConfigured
	}
	mode, _ := values[settingTemplateGenerationMode].(string)
	privacyMode, _ := values[settingTemplatePrivacyMode].(string)
	if mode != TemplateGenerationModeClassic {
		if newTemplateConversationProvider == nil {
			return TemplateGenerationPrep{}, ErrTemplateGenerationNotConfigured
		}
		turns, _ := values[settingTemplateMaxTurns].(int)
		deadline, _ := values[settingTemplateRunDeadline].(time.Duration)
		budget, _ := values[settingTemplateRunTokenBudget].(int)
		cfg := p.template
		cfg.Harness = &TemplateHarnessSettings{MaxTurns: turns, Deadline: deadline, TokenBudget: budget}
		conv, err := g.conversationProviderFor(p)
		if err != nil {
			return TemplateGenerationPrep{}, err
		}
		gen := NewTemplateHarnessGenerator(conv, cfg).(*defaultTemplateGenerator)
		gen.slots = g.slots
		return TemplateGenerationPrep{GenerationMode: TemplateGenerationModeHarness, Generator: gen, PrivacyMode: privacyMode}, nil
	}
	provider := NewGenerationTemplateDraftProvider(p.provider, p.key, p.model, g.client)
	pointProviderAt(provider, p.endpoint)
	if g.wrapDraft != nil {
		provider = g.wrapDraft(provider)
	}
	gen := NewTemplateGenerator(provider, p.template).(*defaultTemplateGenerator)
	gen.slots = g.slots
	return TemplateGenerationPrep{GenerationMode: TemplateGenerationModeClassic, Generator: gen, PrivacyMode: privacyMode}, nil
}

// templateConversationProvider builds the harness-mode (tool-calling) provider
// for the template feature's resolved provider, key and model, from a fresh
// settings snapshot.
func (g *runtimeAIGeneration) templateConversationProvider() (TemplateConversationProvider, error) {
	return g.conversationProviderFor(g.resolve(g.snapshot(), "template"))
}

// conversationProviderFor builds the provider from an already-resolved profile,
// so a generator's provider and its limits come from one snapshot.
func (g *runtimeAIGeneration) conversationProviderFor(p aiResolvedProfile) (TemplateConversationProvider, error) {
	if !p.configured() {
		return nil, ErrTemplateGenerationNotConfigured
	}
	if newTemplateConversationProvider == nil {
		return nil, ErrTemplateGenerationNotConfigured
	}
	conv := newTemplateConversationProvider(p.provider, p.key, p.model, g.client)
	pointProviderAt(conv, p.endpoint)
	if g.wrapConversation != nil {
		conv = g.wrapConversation(conv)
	}
	return conv, nil
}

// PrepareTemplateGeneration binds the generation mode and a generator to one
// settings snapshot, so a handler's refusal, grounding, Disclosure and run all
// agree.
func (g *runtimeAIGeneration) PrepareTemplateGeneration() (TemplateGenerationPrep, error) {
	return g.templateGenerator()
}

func (g *runtimeAIGeneration) DiscloseTemplate(ctx context.Context, in TemplateGenerationInput, prompt string) (*TemplateDisclosure, error) {
	prep, err := g.templateGenerator()
	if err != nil {
		return nil, err
	}
	return prep.Generator.DiscloseTemplate(ctx, in, prompt)
}

func (g *runtimeAIGeneration) GenerateTemplate(ctx context.Context, in TemplateGenerationInput, prompt, hash string) (*TemplateGenerationResult, error) {
	prep, err := g.templateGenerator()
	if err != nil {
		return nil, err
	}
	return prep.Generator.GenerateTemplate(ctx, in, prompt, hash)
}

func (g *runtimeAIGeneration) profiles() contracts.AIGenerationProfiles {
	values := g.snapshot()
	view := func(feature string) contracts.AIGenerationProfile {
		p := g.resolve(values, feature)
		v := contracts.AIGenerationProfile{Provider: p.provider, Model: p.model, Configured: p.configured(), MaxTokens: p.maxTokens, Timeout: p.timeout.String()}
		if feature == "template" {
			v.MaxTokens = 0
			deadline := p.template.BundleDeadline
			if deadline <= 0 {
				deadline = DefaultTemplateBundleDeadline
			}
			v.BundleDeadline = deadline.String()
			for _, kind := range templateKinds {
				profile := p.template.profileFor(kind)
				reasoning := "provider_default"
				if p.provider == "deepseek" {
					reasoning = "disabled"
					if profile.Thinking {
						reasoning = "enabled"
					}
				}
				v.Profiles = append(v.Profiles, contracts.AIGenerationCallProfile{Kind: kind, Model: profile.Model, ReasoningMode: reasoning, MaxTokens: profile.MaxTokens, Timeout: profile.Timeout.String()})
			}
		}
		return v
	}
	optIn := func(feature string) contracts.AIGenerationProfile {
		v := view(feature)
		for _, d := range g.destinationsIn(values, feature) {
			v.Destinations = append(v.Destinations, contracts.AIGenerationDestination{Provider: d.Provider, Label: d.Label, Model: d.Model, Host: d.Host})
		}
		return v
	}
	return contracts.AIGenerationProfiles{MRQL: view("mrql"), Template: view("template"), Plugin: optIn(aiPluginFeature), Assistant: optIn(aiAssistantFeature)}
}

// aiGeneration is the generator InstallAIGeneration shared, or, where something
// else was installed, one over the same settings.
func (ctx *MahresourcesContext) aiGeneration() *runtimeAIGeneration {
	if g, ok := ctx.TemplateGenerator().(*runtimeAIGeneration); ok {
		return g
	}
	boot := TemplateGenerationConfig{Model: ctx.Config.DeepSeekModel, Timeout: ctx.Config.DeepSeekTimeout}
	return newRuntimeAIGeneration(ctx.Settings(), boot, nil)
}

func (ctx *MahresourcesContext) AIGenerationProfiles() contracts.AIGenerationProfiles {
	return ctx.aiGeneration().profiles()
}
