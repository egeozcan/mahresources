package application_context

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"mahresources/plugin_system"

	"github.com/jmoiron/sqlx"
	"github.com/spf13/afero"
)

func pluginAIRuntime(t *testing.T, values map[string]string) (*runtimeAIGeneration, *RuntimeSettings) {
	t.Helper()
	boot := TemplateGenerationConfig{APIKey: "boot-key", Model: "deepseek-env", Timeout: 3 * time.Second}
	s := newAITestSettings(t, boot)
	if len(values) > 0 {
		if err := s.Apply(values, nil, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	return newRuntimeAIGeneration(s, boot, nil), s
}

func offered(g *runtimeAIGeneration) []string {
	names := []string{}
	for _, d := range g.destinations(aiPluginFeature) {
		names = append(names, d.Provider)
	}
	return names
}

func TestPluginAIIsOffUntilAnAdministratorChooses(t *testing.T) {
	// Keys and models of the other features are there, and even plugin models
	// and a tick: none of it chooses a provider.
	g, s := pluginAIRuntime(t, map[string]string{
		"ai_openai_api_key": "key", "ai_mrql_provider": "openai", "ai_mrql_openai_model": "m",
		"ai_plugin_openai_model": "m", "ai_plugin_also_offer": "openai",
	})
	if got := s.snapshot([]string{"ai_plugin_provider"})["ai_plugin_provider"]; got != "off" {
		t.Fatalf("default provider = %v", got)
	}
	if got := offered(g); len(got) != 0 {
		t.Fatalf("on offer while off: %v", got)
	}
	if p := g.profiles().Plugin; p.Provider != "off" || p.Configured || p.Model != "" || len(p.Destinations) != 0 {
		t.Fatalf("profile while off: %+v", p)
	}
	// No model is implied for any provider, DeepSeek's boot model included.
	for _, provider := range aiProviders {
		if err := s.Set("ai_plugin_provider", provider, "", ""); err != nil {
			t.Fatal(err)
		}
		if p := g.profiles().Plugin; provider != "openai" && (p.Model != "" || p.Configured) {
			t.Fatalf("%s: implied a model: %+v", provider, p)
		}
	}
}

func TestPluginAISettingsValidation(t *testing.T) {
	_, s := pluginAIRuntime(t, nil)
	for _, c := range []struct {
		key, value string
		ok         bool
	}{
		{"ai_plugin_provider", "off", true},
		{"ai_plugin_provider", "custom", true},
		{"ai_plugin_provider", "", false},
		{"ai_plugin_provider", "other", false},
		{"ai_mrql_provider", "off", false},
		{"ai_template_provider", "off", false},
		{"ai_plugin_also_offer", "", true},
		{"ai_plugin_also_offer", "openai", true},
		{"ai_plugin_also_offer", "openai, custom", true},
		{"ai_plugin_also_offer", "openai,off", false},
		{"ai_plugin_also_offer", "openai,", false},
		{"ai_plugin_also_offer", "other", false},
		{"ai_plugin_openai_input", "text", true},
		{"ai_plugin_openai_input", "images", true},
		{"ai_plugin_openai_input", "images_pdf", true},
		{"ai_plugin_openai_input", "pdf", false},
		{"ai_plugin_openai_input", "", false},
		{"ai_plugin_openai_max_tokens", "65537", false},
		{"ai_plugin_openai_timeout", "11m", false},
		{"ai_plugin_allow_plain_http", "1", true},
		{"ai_plugin_allow_plain_http", "0", true},
		{"ai_plugin_allow_plain_http", "2", false},
	} {
		if err := s.Set(c.key, c.value, "", ""); (err == nil) != c.ok {
			t.Errorf("Set(%s, %q) error = %v, want ok=%v", c.key, c.value, err, c.ok)
		}
	}
}

func TestPluginAIInputDefaults(t *testing.T) {
	_, s := pluginAIRuntime(t, nil)
	for provider, want := range map[string]string{"deepseek": "images", "custom": "images", "openrouter": "images_pdf", "openai": "images_pdf", "anthropic": "images_pdf"} {
		key := "ai_plugin_" + provider + "_input"
		if got := s.snapshot([]string{key})[key]; got != want {
			t.Errorf("%s = %v, want %s", key, got, want)
		}
	}
}

func TestPluginAIDestinationCarriesItsProfile(t *testing.T) {
	g, s := pluginAIRuntime(t, map[string]string{"ai_plugin_provider": "deepseek", "ai_plugin_deepseek_model": "ds"})
	d := g.destinations(aiPluginFeature)
	if len(d) != 1 {
		t.Fatalf("destinations: %+v", d)
	}
	// The feature's own defaults, not the short ones of DeepSeek's MRQL calls.
	if d[0].Label != "DeepSeek" || d[0].Model != "ds" || d[0].Host != "api.deepseek.com" || d[0].Unencrypted ||
		!d[0].Images || d[0].PDF || d[0].MaxTokens != 8192 || d[0].Timeout != 120*time.Second {
		t.Fatalf("deepseek: %+v", d[0])
	}
	if err := s.Apply(map[string]string{
		"ai_openai_api_key": "key", "ai_plugin_provider": "openai", "ai_plugin_openai_model": "gpt",
		"ai_plugin_openai_max_tokens": "1000", "ai_plugin_openai_timeout": "30s",
	}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	d = g.destinations(aiPluginFeature)
	if len(d) != 1 || d[0].Endpoint != defaultOpenAIResponsesURL || d[0].Host != "api.openai.com" || !d[0].PDF ||
		d[0].MaxTokens != 1000 || d[0].Timeout != 30*time.Second {
		t.Fatalf("openai: %+v", d)
	}
	if err := s.Apply(map[string]string{
		"ai_custom_base_url": "http://nas.example.org:8080/v1/", "ai_plugin_provider": "custom",
		"ai_plugin_custom_model": "local", "ai_plugin_custom_input": "text",
	}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	d = g.destinations(aiPluginFeature)
	if len(d) != 1 || d[0].Label != "the model at nas.example.org" || d[0].Host != "nas.example.org:8080" || !d[0].Unencrypted ||
		d[0].Endpoint != "http://nas.example.org:8080/v1/chat/completions" || d[0].Images || d[0].PDF {
		t.Fatalf("custom: %+v", d)
	}
}

// An administrator who tried a cloud provider and then chose the model at home
// has decided that the letters stay at home, though the key and the model of
// the first are still saved, and though it alone reads PDFs.
func TestPluginAIOffersTheChosenProviderAndNobodyElseUnlessTicked(t *testing.T) {
	g, s := pluginAIRuntime(t, map[string]string{
		"ai_openai_api_key": "key", "ai_plugin_openai_model": "gpt",
		"ai_anthropic_api_key": "key", "ai_plugin_anthropic_model": "cl",
		"ai_openrouter_api_key": "key", // no plugin model
		"ai_custom_base_url":    "http://nas.example.org/v1", "ai_plugin_custom_model": "local",
		"ai_plugin_provider": "custom",
	})
	expect := func(want ...string) {
		t.Helper()
		if got := offered(g); !reflect.DeepEqual(got, want) {
			t.Fatalf("on offer = %v, want %v", got, want)
		}
	}
	set := func(key, value string) {
		t.Helper()
		if err := s.Set(key, value, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	expect("custom")
	// The chosen one first, once, and nobody without a key and a plugin model.
	set("ai_plugin_also_offer", "openrouter, openai, custom, openai, anthropic")
	expect("custom", "openai", "anthropic")
	set("ai_plugin_also_offer", "anthropic")
	expect("custom", "anthropic")
	set("ai_anthropic_api_key", "")
	expect("custom")
	// A ticked one stays on offer when the chosen one is not set up.
	set("ai_plugin_also_offer", "openai")
	set("ai_custom_base_url", "")
	expect("openai")

	p := g.profiles().Plugin
	if p.Provider != "custom" || p.Configured || len(p.Destinations) != 1 || p.Destinations[0].Provider != "openai" || p.Destinations[0].Host != "api.openai.com" {
		t.Fatalf("profile: %+v", p)
	}
}

func TestPluginConversationGoesToItsDestination(t *testing.T) {
	rec := newConversationRecorder(fixedReply(`{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`))
	s := newAITestSettings(t, TemplateGenerationConfig{})
	g := newRuntimeAIGeneration(s, TemplateGenerationConfig{}, rec.client())
	if _, err := g.conversationTo(aiDestination{Provider: "openai"}); !errors.Is(err, ErrPluginAINotConfigured) {
		t.Fatalf("a destination without a profile: %v", err)
	}
	if err := s.Apply(map[string]string{
		"ai_custom_base_url": "http://nas.example.org/v1", "ai_custom_api_key": "local-key",
		"ai_plugin_provider": "custom", "ai_plugin_custom_model": "local",
	}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	d := g.destinations(aiPluginFeature)[0]
	conv, err := g.conversationTo(d)
	if err != nil {
		t.Fatal(err)
	}
	if rec.count() != 0 {
		t.Fatal("looking up a destination called the provider")
	}
	resp, err := conv.Converse(context.Background(), ConversationRequest{System: "S", MaxTokens: d.MaxTokens, Messages: []ConversationMessage{{Role: "user", Text: "x"}}})
	if err != nil || resp.Text != "ok" {
		t.Fatalf("resp = %+v err = %v", resp, err)
	}
	if rec.urls[0] != d.Endpoint || rec.headers[0].Get("Authorization") != "Bearer local-key" || rec.body(t, 0)["model"] != "local" {
		t.Fatalf("sent to %s with %v", rec.urls[0], rec.body(t, 0))
	}
}

func TestPluginAgentProvidersStatus(t *testing.T) {
	s := newAITestSettings(t, TemplateGenerationConfig{})
	sqlDB, _ := s.db.DB()
	ctx := NewMahresourcesContext(afero.NewMemMapFs(), s.db, sqlx.NewDb(sqlDB, "sqlite3"), &MahresourcesConfig{PluginsDisabled: true})
	t.Cleanup(func() { ctx.DownloadManager().Shutdown() })
	// Handed over once, before the settings are there, and asked for ever after.
	providers := ctx.PluginAgentProviders()
	if got := providers.AgentStatus(); got != (plugin_system.AgentStatus{Reason: "off"}) {
		t.Fatalf("without settings: %+v", got)
	}
	if ctx.PluginAIAllowPlainHTTP() {
		t.Fatal("plain HTTP allowed without settings")
	}
	ctx.SetSettings(s)
	ctx.InstallAIGeneration(TemplateGenerationConfig{}, &http.Client{Transport: aiTestTransport(func(*http.Request) (*http.Response, error) {
		t.Error("status called a provider")
		return nil, errors.New("no calls")
	})})
	expect := func(want plugin_system.AgentStatus) {
		t.Helper()
		if got := providers.AgentStatus(); got != want {
			t.Fatalf("status = %+v, want %+v", got, want)
		}
	}
	apply := func(values map[string]string) {
		t.Helper()
		if err := s.Apply(values, nil, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	expect(plugin_system.AgentStatus{Reason: "off"})
	apply(map[string]string{"ai_plugin_provider": "custom", "ai_plugin_custom_model": "local", "ai_plugin_custom_input": "text"})
	expect(plugin_system.AgentStatus{Reason: "not_configured"})
	apply(map[string]string{"ai_custom_base_url": "http://nas.example.org/v1"})
	expect(plugin_system.AgentStatus{Available: true, Provider: "custom", Model: "local"})
	// images and pdf: whether any provider on offer reads them.
	apply(map[string]string{"ai_openai_api_key": "key", "ai_plugin_openai_model": "gpt"})
	expect(plugin_system.AgentStatus{Available: true, Provider: "custom", Model: "local"})
	apply(map[string]string{"ai_plugin_also_offer": "openai"})
	expect(plugin_system.AgentStatus{Available: true, Provider: "custom", Model: "local", Images: true, PDF: true})

	if ctx.PluginAIAllowPlainHTTP() {
		t.Fatal("plain HTTP is off by default")
	}
	apply(map[string]string{"ai_plugin_allow_plain_http": "1"})
	if !ctx.PluginAIAllowPlainHTTP() {
		t.Fatal("the switch has no effect")
	}
}

// Whoever chose "your own model" chose that the letter stays at home.
func TestCustomDestinationName(t *testing.T) {
	for host, own := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "::1": true, "192.168.1.5": true, "10.0.0.2": true, "ollama": true, "nas.local": true, "GPU.lan": true, "host.docker.internal": true, "llm.corp.internal": false,
		"api.example.com": false, "8.8.8.8": false, "2001:db8::1": false, "local.example.com": false, "mylan": true, "notlocal.example": false,
	} {
		want := "the model at " + host
		if own {
			want = "your own model"
		}
		if got := customDestinationName(host); got != want {
			t.Errorf("%s: %q", host, got)
		}
	}
}

// The chat has the plugins' rules for who is on offer, over settings of its own.
func TestAssistantAISettings(t *testing.T) {
	g, s := pluginAIRuntime(t, map[string]string{
		"ai_openai_api_key": "key", "ai_plugin_provider": "openai", "ai_plugin_openai_model": "m",
	})
	if d := g.destinations(aiAssistantFeature); len(d) != 0 {
		t.Fatalf("on offer while off: %+v", d)
	}
	if err := s.Apply(map[string]string{
		"ai_custom_base_url": "http://127.0.0.1:8080/v1", "ai_assistant_provider": "custom", "ai_assistant_custom_model": "home",
		"ai_assistant_also_offer": "openai", "ai_assistant_openai_model": "gpt", "ai_assistant_openai_input": "images",
	}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	d := g.destinations(aiAssistantFeature)
	if len(d) != 2 || d[0].Model != "home" || d[1].Model != "gpt" || !d[1].Images || d[1].PDF || d[1].Timeout != 120*time.Second || d[1].MaxTokens != 8192 {
		t.Fatalf("destinations: %+v", d)
	}
	if p := g.profiles(); len(p.Assistant.Destinations) != 2 || len(p.Plugin.Destinations) != 1 {
		t.Fatalf("profiles: %+v", p)
	}
	for _, c := range []struct {
		key, value string
		ok         bool
	}{
		{"ai_assistant_provider", "off", true},
		{"ai_assistant_all_tags", "1", true},
		{"ai_assistant_all_tags", "2", false},
		{"ai_assistant_tags", "", true},
		{"ai_assistant_tags", "3, 14", true},
		{"ai_assistant_tags", "nature", false},
		{"ai_assistant_tags", "0", false},
		{"ai_assistant_tags", "3,,4", false},
	} {
		if err := s.Set(c.key, c.value, "", ""); (err == nil) != c.ok {
			t.Errorf("Set(%s, %q) error = %v, want ok=%v", c.key, c.value, err, c.ok)
		}
	}
}
