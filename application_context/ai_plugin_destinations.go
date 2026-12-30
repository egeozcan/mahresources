package application_context

import (
	"errors"
	"net/url"
	"slices"
	"time"
)

// ErrPluginAINotConfigured is returned for a destination that is not set up.
var ErrPluginAINotConfigured = errors.New("no AI provider is set up for plugins")

// aiProviderNames is how a provider is called to a person who sends to it.
var aiProviderNames = map[string]string{
	"deepseek":       "DeepSeek",
	"openrouter":     "OpenRouter",
	"openai":         "OpenAI",
	"anthropic":      "Anthropic",
	aiCustomProvider: "your own model",
}

// pluginAIDestination is one provider a plugin's request can go to, as the
// settings were when it was looked up. It holds the credential: never encode or
// log one.
type pluginAIDestination struct {
	Provider, Label, Model, Host, Endpoint string
	// Encrypted is false for an http:// address of the custom provider.
	Encrypted bool
	// Images and PDF are what the administrator says this model reads.
	Images, PDF bool
	MaxTokens   int
	Timeout     time.Duration
	profile     aiResolvedProfile
}

// pluginDestinations is who a plugin's request can go to now: the chosen
// provider, then the ones ticked beside it, and of these only those that are set
// up. Nobody else is on it, whatever keys and models are saved.
func (g *runtimeAIGeneration) pluginDestinations() []pluginAIDestination {
	return g.destinationsIn(g.snapshot())
}

func (g *runtimeAIGeneration) destinationsIn(values map[string]any) []pluginAIDestination {
	chosen, _ := values[settingAIPluginProvider].(string)
	if chosen == "" || chosen == aiPluginOff {
		return nil
	}
	also, _ := values[settingAIPluginAlsoOffer].(string)
	providers := []string{chosen}
	for _, provider := range splitAIPluginAlsoOffer(also) {
		if !slices.Contains(providers, provider) {
			providers = append(providers, provider)
		}
	}
	var destinations []pluginAIDestination
	for _, provider := range providers {
		p := g.resolveProvider(values, aiPluginFeature, provider)
		conv, err := g.pluginConversation(pluginAIDestination{profile: p})
		if err != nil {
			continue
		}
		input, _ := values[aiProfileKey(aiPluginFeature, provider, "", "input")].(string)
		d := pluginAIDestination{
			Provider: provider, Label: aiProviderNames[provider], Model: p.model, Endpoint: conv.Endpoint(),
			Images: input == aiPluginInputImages || input == aiPluginInputImagesPDF, PDF: input == aiPluginInputImagesPDF,
			MaxTokens: p.maxTokens, Timeout: p.timeout, profile: p,
		}
		if u, err := url.Parse(d.Endpoint); err == nil {
			d.Host, d.Encrypted = u.Host, u.Scheme == "https"
		}
		destinations = append(destinations, d)
	}
	return destinations
}

// pluginConversation builds the provider d was looked up with. It calls nobody.
func (g *runtimeAIGeneration) pluginConversation(d pluginAIDestination) (TemplateConversationProvider, error) {
	p := d.profile
	if !p.configured() {
		return nil, ErrPluginAINotConfigured
	}
	conv := NewGenerationConversationProvider(p.provider, p.key, p.model, g.client)
	pointProviderAt(conv, p.endpoint)
	return conv, nil
}

// PluginAIStatus says whether plugins can ask an AI on this server. Its fields
// are those of plugin_system.AgentStatus. Reason is off or not_configured when
// Available is false; Provider and Model are the first destination's; Images and
// PDF say whether any destination reads them.
type PluginAIStatus struct {
	Available               bool
	Reason, Provider, Model string
	Images, PDF             bool
}

// PluginAIProviders answers from the settings as they are when it is asked, so it
// can be handed to the plugin manager before they are loaded.
type PluginAIProviders struct{ ctx *MahresourcesContext }

func (ctx *MahresourcesContext) PluginAgentProviders() PluginAIProviders {
	return PluginAIProviders{ctx: ctx}
}

func (p PluginAIProviders) AgentStatus() PluginAIStatus {
	if p.ctx.settings == nil {
		return PluginAIStatus{Reason: "off"}
	}
	g := p.ctx.aiGeneration()
	values := g.snapshot()
	destinations := g.destinationsIn(values)
	if len(destinations) == 0 {
		if chosen, _ := values[settingAIPluginProvider].(string); chosen == "" || chosen == aiPluginOff {
			return PluginAIStatus{Reason: "off"}
		}
		return PluginAIStatus{Reason: "not_configured"}
	}
	status := PluginAIStatus{Available: true, Provider: destinations[0].Provider, Model: destinations[0].Model}
	for _, d := range destinations {
		status.Images = status.Images || d.Images
		status.PDF = status.PDF || d.PDF
	}
	return status
}

// PluginAIAllowPlainHTTP reports whether plugins may ask an AI over plain HTTP,
// where a page's script could press Send itself.
func (ctx *MahresourcesContext) PluginAIAllowPlainHTTP() bool {
	return ctx.settings != nil && ctx.settings.PluginAIAllowPlainHTTP()
}
