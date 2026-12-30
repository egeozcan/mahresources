package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"mahresources/application_context"
	"mahresources/contracts"
)

type runtimeSettingsTransport func(*http.Request) (*http.Response, error)

func (f runtimeSettingsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRuntimeAISettings_RouterEnablesIndependentProvidersAfterKeylessStartup(t *testing.T) {
	tc := SetupTestEnv(t)
	var calls atomic.Int32
	client := &http.Client{Transport: runtimeSettingsTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		var payload any
		switch r.URL.Host {
		case "api.openai.com":
			if body.Model != "runtime-openai" || r.Header.Get("Authorization") != "Bearer openai-test-credential" {
				return nil, fmt.Errorf("wrong OpenAI request routing")
			}
			payload = map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": `{"query":"type = resource LIMIT 5","explanation":"Resources."}`}}}}
		case "api.anthropic.com":
			if body.Model != "runtime-claude" || r.Header.Get("Authorization") != "Bearer anthropic-test-credential" || r.Header.Get("Anthropic-Version") != application_context.AnthropicGenerationAPIVersion {
				return nil, fmt.Errorf("wrong Anthropic request routing")
			}
			payload = map[string]any{"stop_reason": "end_turn", "content": []any{map[string]string{"type": "text", "text": `{"content":".runtime-title{color:red}","explanation":"Red text."}`}}}
		default:
			return nil, fmt.Errorf("unexpected provider destination")
		}
		encoded, _ := json.Marshal(payload)
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded))}, nil
	})}
	tc.AppCtx.InstallAIGeneration(application_context.TemplateGenerationConfig{RepairDisabled: true}, client)
	request := func(method, path string, body any) *http.Response {
		t.Helper()
		var input io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			input = bytes.NewReader(encoded)
		}
		rec := doReq(tc, method, path, map[string]string{"Content-Type": "application/json", "Accept": "application/json"}, nil, input)
		for _, secret := range []string{"openai-test-credential", "anthropic-test-credential"} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Fatalf("%s exposed a credential", path)
			}
		}
		return rec.Result()
	}
	genBody := map[string]any{"prompt": "show five resources"}
	if response := request(http.MethodPost, "/v1/mrql/generate", genBody); response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("keyless generation status = %d", response.StatusCode)
	}
	if calls.Load() != 0 {
		t.Fatal("keyless generation called a provider")
	}
	update := map[string]any{"values": map[string]string{
		"ai_openai_api_key": "openai-test-credential", "ai_mrql_provider": "openai", "ai_mrql_openai_model": "runtime-openai",
		"ai_anthropic_api_key": "anthropic-test-credential", "ai_template_provider": "anthropic", "ai_template_anthropic_model": "runtime-claude",
		// This test pins the classic single-call path; harness is the default.
		"ai_template_generation_mode": "classic",
	}}
	if response := request(http.MethodPut, "/v1/admin/settings", update); response.StatusCode != http.StatusOK {
		t.Fatalf("save status = %d", response.StatusCode)
	}
	response := request(http.MethodGet, "/v1/admin/settings/ai-profiles", nil)
	var profiles contracts.AIGenerationProfiles
	if err := json.NewDecoder(response.Body).Decode(&profiles); err != nil {
		t.Fatal(err)
	}
	if !profiles.MRQL.Configured || profiles.MRQL.Provider != "openai" || profiles.MRQL.Model != "runtime-openai" || !profiles.Template.Configured || profiles.Template.Provider != "anthropic" || profiles.Template.Model != "runtime-claude" || len(profiles.Template.Profiles) != 5 {
		t.Fatalf("unexpected effective profiles: %+v", profiles)
	}
	for _, profile := range profiles.Template.Profiles {
		if profile.Model != "runtime-claude" || profile.MaxTokens <= 0 || profile.Timeout == "" || profile.ReasoningMode != "provider_default" {
			t.Fatalf("incorrect effective call profile: %+v", profile)
		}
	}
	if response := request(http.MethodPost, "/v1/mrql/generate", genBody); response.StatusCode != http.StatusOK {
		t.Fatalf("runtime MRQL generation status = %d", response.StatusCode)
	}
	templateBody := map[string]any{"prompt": "red text", "target": "slot", "slot": "CustomCSS", "dryRun": true}
	response = request(http.MethodPost, "/v1/noteType/generateTemplate", templateBody)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("disclosure status = %d", response.StatusCode)
	}
	var disclosure application_context.TemplateDisclosure
	if err := json.NewDecoder(response.Body).Decode(&disclosure); err != nil {
		t.Fatal(err)
	}
	if disclosure.Destination.Provider != "anthropic" || disclosure.Destination.Host != "api.anthropic.com" || !strings.HasPrefix(disclosure.Transport.Authorization, "Bearer") || disclosure.Transport.ResponseFormat != "prompt_json" || disclosure.Transport.APIVersion != application_context.AnthropicGenerationAPIVersion {
		t.Fatalf("disclosure did not match the active provider: destination=%+v transport=%+v", disclosure.Destination, disclosure.Transport)
	}
	delete(templateBody, "dryRun")
	templateBody["groundingHash"] = disclosure.GroundingHash
	if response := request(http.MethodPost, "/v1/noteType/generateTemplate", templateBody); response.StatusCode != http.StatusOK {
		t.Fatalf("runtime template generation status = %d", response.StatusCode)
	}
	if calls.Load() != 2 {
		t.Fatalf("want one MRQL and one template call, got %d", calls.Load())
	}
}

// The settings page tells an administrator who is here over plain HTTP why
// plugins cannot ask an AI, since a plugin's page only hides its button.
// Browsers send Sec-Fetch-* over https and to localhost alone.
func TestAdminSettingsPage_SaysThatPluginsNeedASecureConnection(t *testing.T) {
	tc := SetupTestEnv(t)
	const sentence = "You are here without a secure connection. Plugins cannot ask an AI from here until this is https or the switch is on."
	for _, c := range []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"secure", map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Dest": "document"}, false},
		{"plain HTTP", nil, true},
		{"one of the two", map[string]string{"Sec-Fetch-Site": "none"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := doReq(tc, http.MethodGet, "/admin/settings", c.headers, nil, nil)
			page := rec.Body.String()
			if rec.Code != http.StatusOK || !strings.Contains(page, `id="ai-plugin-plain-http"`) {
				t.Fatalf("status %d, or no plain-HTTP switch", rec.Code)
			}
			if got := strings.Contains(page, sentence); got != c.want {
				t.Fatalf("sentence shown = %v, want %v", got, c.want)
			}
			if got := strings.Contains(page, "ai-plugin-plain-http-here"); got != c.want {
				t.Fatalf("aria-describedby names the sentence = %v, want %v", got, c.want)
			}
		})
	}
}

func TestRuntimeAISettings_PluginsAreOffUntilChosen(t *testing.T) {
	tc := SetupTestEnv(t)
	tc.AppCtx.InstallAIGeneration(application_context.TemplateGenerationConfig{}, &http.Client{Transport: runtimeSettingsTransport(func(*http.Request) (*http.Response, error) {
		t.Error("settings called a provider")
		return nil, fmt.Errorf("no calls")
	})})
	put := func(values map[string]string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"values": values})
		if rec := doReq(tc, http.MethodPut, "/v1/admin/settings", map[string]string{"Content-Type": "application/json"}, nil, bytes.NewReader(body)); rec.Code != http.StatusOK {
			t.Fatalf("save status = %d: %s", rec.Code, rec.Body.String())
		}
	}
	profile := func() contracts.AIGenerationProfile {
		t.Helper()
		rec := doReq(tc, http.MethodGet, "/v1/admin/settings/ai-profiles", nil, nil, nil)
		if strings.Contains(rec.Body.String(), "private-key") {
			t.Fatal("profiles expose a credential")
		}
		var profiles contracts.AIGenerationProfiles
		if err := json.Unmarshal(rec.Body.Bytes(), &profiles); err != nil {
			t.Fatal(err)
		}
		return profiles.Plugin
	}
	put(map[string]string{"ai_openai_api_key": "private-key", "ai_mrql_provider": "openai", "ai_mrql_openai_model": "gpt", "ai_plugin_openai_model": "gpt",
		"ai_custom_base_url": "http://nas.example.org:8080/v1", "ai_plugin_custom_model": "local"})
	if p := profile(); p.Provider != "off" || p.Configured || len(p.Destinations) != 0 {
		t.Fatalf("on without a choice: %+v", p)
	}
	put(map[string]string{"ai_plugin_provider": "custom"})
	if p := profile(); !p.Configured || p.MaxTokens != 8192 || p.Timeout != "2m0s" || len(p.Destinations) != 1 || p.Destinations[0].Host != "nas.example.org:8080" {
		t.Fatalf("the chosen provider is not alone on offer: %+v", p)
	}
	put(map[string]string{"ai_plugin_also_offer": "openai"})
	if p := profile(); len(p.Destinations) != 2 || p.Destinations[1].Provider != "openai" {
		t.Fatalf("ticked: %+v", p.Destinations)
	}
}
