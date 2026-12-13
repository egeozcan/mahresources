package application_context

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestValidateAICustomBaseURL(t *testing.T) {
	for _, ok := range []string{"", "http://100.70.71.55:8080/v1", "https://llm.example.com/v1/", "http://localhost:1234"} {
		if err := validateAICustomBaseURL(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"100.70.71.55:8080/v1", "ftp://host/v1", "http:///v1", "http://user:pass@host/v1", "http://host/v1?key=x", "http://host/v1#frag", "http://host/v1 x", "http://host/\x00"} {
		if err := validateAICustomBaseURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// customAIServer is an OpenAI-compatible server that records each request's
// path, Authorization header and decoded body, and replies with reply.
type customAIServer struct {
	mu     sync.Mutex
	paths  []string
	auths  []string
	bodies []map[string]any
	reply  func(body map[string]any) any
	*httptest.Server
}

func newCustomAIServer(t *testing.T, reply func(body map[string]any) any) *customAIServer {
	t.Helper()
	s := &customAIServer{reply: reply}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		auth, present := r.Header["Authorization"]
		if present {
			s.auths = append(s.auths, strings.Join(auth, ","))
		} else {
			s.auths = append(s.auths, "<absent>")
		}
		s.bodies = append(s.bodies, body)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.reply(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *customAIServer) last() (path, auth string, body map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.paths) - 1
	return s.paths[n], s.auths[n], s.bodies[n]
}

func customChatReply(content string) func(map[string]any) any {
	return func(map[string]any) any {
		return map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}, "finish_reason": "stop"}}}
	}
}

// Fields only another provider's adapter may send.
var otherProviderFields = []string{"thinking", "provider", "reasoning", "cache_control", "max_completion_tokens"}

func assertNoOtherProviderFields(t *testing.T, body map[string]any) {
	t.Helper()
	for _, field := range otherProviderFields {
		if _, ok := body[field]; ok {
			t.Errorf("custom request carries %q: %v", field, body[field])
		}
	}
}

func TestCustomProviderNeedsBaseURLAndModelButNoKey(t *testing.T) {
	s := newAITestSettings(t, TemplateGenerationConfig{})
	g := newRuntimeAIGeneration(s, TemplateGenerationConfig{}, nil)
	if err := s.Apply(map[string]string{"ai_mrql_provider": "custom", "ai_mrql_custom_model": "qwen4"}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	if p := g.profiles().MRQL; p.Provider != "custom" || p.Configured {
		t.Fatalf("configured without a base URL: %+v", p)
	}
	if _, err := g.GenerateMRQL(context.Background(), "resources"); !errors.Is(err, ErrMRQLGenerationNotConfigured) {
		t.Fatalf("no base URL: %v", err)
	}
	if err := s.Set("ai_custom_base_url", "http://127.0.0.1:1/v1", "", ""); err != nil {
		t.Fatal(err)
	}
	if p := g.profiles().MRQL; !p.Configured {
		t.Fatalf("base URL and model without a key should be configured: %+v", p)
	}
	if err := s.Set("ai_mrql_custom_model", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if p := g.profiles().MRQL; p.Configured {
		t.Fatalf("configured without a model: %+v", p)
	}
	if err := s.Set("ai_custom_base_url", "http://host/v1?key=secret", "", ""); err == nil {
		t.Fatal("saved a base URL with a query")
	}
}

func TestCustomProviderMRQLAndClassicTemplateUseTheBaseURL(t *testing.T) {
	server := newCustomAIServer(t, customChatReply(`{"query":"type = resource LIMIT 50","explanation":"Resources."}`))
	s := newAITestSettings(t, TemplateGenerationConfig{})
	g := newRuntimeAIGeneration(s, TemplateGenerationConfig{}, server.Client())
	if err := s.Apply(map[string]string{
		"ai_custom_base_url": server.URL + "/v1/", "ai_mrql_provider": "custom", "ai_mrql_custom_model": "qwen4",
		"ai_template_provider": "custom", "ai_template_custom_model": "qwen4",
	}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	got, err := g.GenerateMRQL(context.Background(), "resources")
	if err != nil || !got.Valid {
		t.Fatalf("generation: %+v %v", got, err)
	}
	path, auth, body := server.last()
	if path != "/v1/chat/completions" || auth != "<absent>" {
		t.Fatalf("keyless request went to %s with Authorization %q", path, auth)
	}
	if body["model"] != "qwen4" || body["max_tokens"] != float64(8192) || body["stream"] != false {
		t.Fatalf("body: %v", body)
	}
	if rf, _ := body["response_format"].(map[string]any); rf["type"] != "json_object" {
		t.Fatalf("response_format: %v", body["response_format"])
	}
	assertNoOtherProviderFields(t, body)

	slotInput := TemplateGenerationInput{Target: TemplateTargetSlot, Slot: "CustomCSS", EntityType: "group"}
	d, err := g.DiscloseTemplate(context.Background(), slotInput, "a card")
	if err != nil {
		t.Fatal(err)
	}
	if d.Destination.Provider != "custom" || d.Destination.Endpoint != server.URL+"/v1/chat/completions" || d.Transport.Authorization != "none" {
		t.Fatalf("classic disclosure: %+v %+v", d.Destination, d.Transport)
	}

	if err := s.Set("ai_custom_api_key", "local-key", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := g.GenerateMRQL(context.Background(), "resources"); err != nil {
		t.Fatal(err)
	}
	if _, auth, _ := server.last(); auth != "Bearer local-key" {
		t.Fatalf("keyed Authorization = %q", auth)
	}
	if d, err := g.DiscloseTemplate(context.Background(), slotInput, "a card"); err != nil || d.Transport.Authorization != "Bearer (your API key, not shown)" {
		t.Fatalf("keyed disclosure: %+v %v", d, err)
	}
}

func TestCustomProviderHarnessConversesThroughChatCompletions(t *testing.T) {
	server := newCustomAIServer(t, func(map[string]any) any {
		return map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"content": "", "reasoning_content": "thinking", "tool_calls": []any{
				map[string]any{"id": "call-1", "type": "function", "function": map[string]string{"name": "submit", "arguments": `{"css":""}`}},
			}},
			"finish_reason": "tool_calls",
		}}, "usage": map[string]int{"prompt_tokens": 40, "completion_tokens": 9}}
	})
	s := newAIHarnessTestSettings(t, TemplateGenerationConfig{})
	g := newRuntimeAIGeneration(s, TemplateGenerationConfig{}, server.Client())
	if err := s.Apply(map[string]string{"ai_custom_base_url": server.URL + "/v1", "ai_template_provider": "custom", "ai_template_custom_model": "qwen4"}, nil, "", ""); err != nil {
		t.Fatal(err)
	}
	d, err := g.DiscloseTemplate(context.Background(), harnessCSSInput(&fakeRunExecutor{}), "a card")
	if err != nil {
		t.Fatalf("keyless harness disclosure: %v", err)
	}
	if d.Mode != TemplateGenerationModeHarness || d.Destination.Endpoint != server.URL+"/v1/chat/completions" || d.Transport.Authorization != "none" || d.Destination.Profiles[0].ReasoningMode != "provider_default" {
		t.Fatalf("harness disclosure: %s %+v %+v", d.Mode, d.Destination, d.Transport)
	}
	conv, err := g.templateConversationProvider()
	if err != nil {
		t.Fatal(err)
	}
	if conv.ProviderName() != "custom" || conv.Endpoint() != server.URL+"/v1/chat/completions" || conv.Transport().Authorization != "none" {
		t.Fatalf("provider %s endpoint %s transport %+v", conv.ProviderName(), conv.Endpoint(), conv.Transport())
	}
	resp, err := conv.Converse(context.Background(), ConversationRequest{
		System: "sys", Model: "qwen4", MaxTokens: 1000, Thinking: true,
		Messages: []ConversationMessage{{Role: "user", Text: "make a card"}},
		Tools:    []ToolSpec{{Name: "submit", Description: "Submit.", Parameters: json.RawMessage(`{"type":"object","properties":{"css":{"type":"string"}}}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Finish != "tool_calls" || len(resp.Calls) != 1 || resp.Calls[0].Name != "submit" {
		t.Fatalf("response: %+v", resp)
	}
	path, auth, body := server.last()
	if path != "/v1/chat/completions" || auth != "<absent>" || body["tool_choice"] != "auto" || body["max_tokens"] != float64(1000) {
		t.Fatalf("request %s %q %v", path, auth, body)
	}
	if tools, _ := body["tools"].([]any); len(tools) != 1 {
		t.Fatalf("tools: %v", body["tools"])
	}
	assertNoOtherProviderFields(t, body)
}
