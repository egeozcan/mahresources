package application_context

import (
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"mahresources/plugin_system"
)

// ErrPluginAINotConfigured is returned for a destination that is not set up.
var ErrPluginAINotConfigured = errors.New("no AI provider is set up for plugins")

// aiProviderNames is how a provider is called to a person who sends to it. The custom
// one has the name of where it is (customDestinationName).
var aiProviderNames = map[string]string{
	"deepseek":   "DeepSeek",
	"openrouter": "OpenRouter",
	"openai":     "OpenAI",
	"anthropic":  "Anthropic",
}

// customDestinationName is "your own model" only for what is in the same house, going by
// the address alone. The custom provider can as well be a company's server.
func customDestinationName(hostname string) string {
	ip := net.ParseIP(hostname)
	local := ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) ||
		ip == nil && !strings.Contains(hostname, ".")
	for _, ending := range []string{".localhost", ".local", ".lan", ".home.arpa", ".docker.internal"} {
		local = local || strings.HasSuffix(strings.ToLower(hostname), ending)
	}
	if local {
		return "your own model"
	}
	return "the model at " + hostname
}

// pluginAIDestination is one provider a plugin's request can go to, as the
// settings were when it was looked up. It holds the credential: never encode or
// log one.
type pluginAIDestination struct {
	Provider, Label, Model, Host, Endpoint string
	// Unencrypted is set for an http:// address that is not this machine.
	Unencrypted bool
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
			ip := net.ParseIP(u.Hostname())
			d.Host, d.Unencrypted = u.Host, u.Scheme != "https" && u.Hostname() != "localhost" && !(ip != nil && ip.IsLoopback())
			if provider == aiCustomProvider {
				d.Label = customDestinationName(u.Hostname())
			}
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

// PluginAIProviders answers from the settings as they are when it is asked, so it
// can be handed to the plugin manager before they are loaded.
type PluginAIProviders struct{ ctx *MahresourcesContext }

func (ctx *MahresourcesContext) PluginAgentProviders() PluginAIProviders {
	return PluginAIProviders{ctx: ctx}
}

func (p PluginAIProviders) AgentStatus() plugin_system.AgentStatus {
	if p.ctx.settings == nil {
		return plugin_system.AgentStatus{Reason: "off"}
	}
	g := p.ctx.aiGeneration()
	values := g.snapshot()
	destinations := g.destinationsIn(values)
	if len(destinations) == 0 {
		if chosen, _ := values[settingAIPluginProvider].(string); chosen == "" || chosen == aiPluginOff {
			return plugin_system.AgentStatus{Reason: "off"}
		}
		return plugin_system.AgentStatus{Reason: "not_configured"}
	}
	status := plugin_system.AgentStatus{Available: true, Provider: destinations[0].Provider, Model: destinations[0].Model}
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
