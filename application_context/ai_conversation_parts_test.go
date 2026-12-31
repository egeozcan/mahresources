package application_context

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// partsConversation is a provider over rec, with the custom one pointed at a
// server as the runtime does it.
func partsConversation(provider string, client *http.Client) TemplateConversationProvider {
	conv := NewGenerationConversationProvider(provider, "secret-key", "m", client)
	if provider == aiCustomProvider {
		pointProviderAt(conv, "http://nas.example.org:8080/v1/chat/completions")
	}
	return conv
}

func wireBody(t *testing.T, provider string, req ConversationRequest) []byte {
	t.Helper()
	rec := newConversationRecorder(fixedReply(`{}`))
	_, _ = partsConversation(provider, rec.client()).Converse(context.Background(), req)
	if rec.count() != 1 {
		t.Fatalf("%s: %d requests", provider, rec.count())
	}
	return rec.raw(0)
}

// The template runs' requests carry tools and plain text. Their bytes are what
// the providers cache by, so parts and tool-less requests must not move them.
func TestConversationBytesWithToolsAndTextAreUnchanged(t *testing.T) {
	const chatMessages = `"messages":[{"content":"SYS","role":"system"},{"content":"one \u003cb\u003e","role":"user"},{"content":"two","role":"assistant"},{"content":"three","role":"user"}],"model":"anthropic/m"`
	const chatTools = `"tool_choice":"auto","tools":[{"function":{"description":"read one entity","name":"get_entity","parameters":{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}},"type":"function"}]}`
	want := map[string]string{
		"deepseek":   `{"max_tokens":77,` + chatMessages + `,"stream":false,"thinking":{"type":"disabled"},` + chatTools,
		"openrouter": `{"cache_control":{"type":"ephemeral"},"max_tokens":77,` + chatMessages + `,"provider":{"require_parameters":true},"stream":false,` + chatTools,
		"custom":     `{"max_tokens":77,` + chatMessages + `,"stream":false,` + chatTools,
		"openai":     `{"include":["reasoning.encrypted_content"],"input":[{"content":"one \u003cb\u003e","role":"user"},{"content":"two","role":"assistant"},{"content":"three","role":"user"}],"instructions":"SYS","max_output_tokens":77,"model":"anthropic/m","store":false,"stream":false,"tool_choice":"auto","tools":[{"description":"read one entity","name":"get_entity","parameters":{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]},"strict":false,"type":"function"}]}`,
		"anthropic":  `{"cache_control":{"type":"ephemeral"},"max_tokens":77,"messages":[{"content":[{"text":"one \u003cb\u003e","type":"text"}],"role":"user"},{"content":[{"text":"two","type":"text"}],"role":"assistant"},{"content":[{"text":"three","type":"text"}],"role":"user"}],"model":"anthropic/m","stream":false,"system":"SYS","tool_choice":{"type":"auto"},"tools":[{"description":"read one entity","input_schema":{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]},"name":"get_entity"}]}`,
	}
	for _, provider := range aiProviders {
		got := wireBody(t, provider, ConversationRequest{System: "SYS", Model: "anthropic/m", MaxTokens: 77, Tools: sampleTools()[:1], Messages: []ConversationMessage{
			{Role: "user", Text: "one <b>"}, {Role: "assistant", Text: "two"}, {Role: "user", Text: "three"},
		}})
		if string(got) != want[provider] {
			t.Errorf("%s:\n got %s\nwant %s", provider, got, want[provider])
		}
	}
}

// A follow-up with parts: system, user with parts, assistant as plain text,
// user with one text part. "AQID" is 1, 2, 3 in base64.
func partsRequest(tools []ToolSpec) ConversationRequest {
	return ConversationRequest{System: "SYS", Model: "m", MaxTokens: 77, Tools: tools, Messages: []ConversationMessage{
		{Role: "user", Text: "ignored", Parts: []ConversationPart{
			{Type: ConversationPartText, Text: "The card:"},
			{Type: ConversationPartImage, Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte{1, 2, 3}},
			{Type: ConversationPartDocument, Name: "letter.pdf", MediaType: "application/pdf", Data: []byte{1, 2, 3}},
			{Type: ConversationPartText, Text: "after"},
		}},
		{Role: "assistant", Text: "{}"},
		{Role: "user", Parts: []ConversationPart{{Type: ConversationPartText, Text: "fix"}}},
	}}
}

func TestConversationPartsWireShapes(t *testing.T) {
	const chat = `[{"role":"system","content":"SYS"},
		{"role":"user","content":[
			{"type":"text","text":"The card:"},
			{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,AQID"}},
			{"type":"file","file":{"filename":"letter.pdf","file_data":"data:application/pdf;base64,AQID"}},
			{"type":"text","text":"after"}]},
		{"role":"assistant","content":"{}"},
		{"role":"user","content":[{"type":"text","text":"fix"}]}]`
	const responses = `[{"role":"user","content":[
			{"type":"input_text","text":"The card:"},
			{"type":"input_image","detail":"auto","image_url":"data:image/jpeg;base64,AQID"},
			{"type":"input_file","filename":"letter.pdf","file_data":"data:application/pdf;base64,AQID"},
			{"type":"input_text","text":"after"}]},
		{"role":"assistant","content":"{}"},
		{"role":"user","content":[{"type":"input_text","text":"fix"}]}]`
	const messages = `[{"role":"user","content":[
			{"type":"text","text":"The card:"},
			{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"AQID"}},
			{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"AQID"}},
			{"type":"text","text":"after"}]},
		{"role":"assistant","content":[{"type":"text","text":"{}"}]},
		{"role":"user","content":[{"type":"text","text":"fix"}]}]`
	for provider, want := range map[string]string{"deepseek": chat, "openrouter": chat, "custom": chat, "openai": responses, "anthropic": messages} {
		t.Run(provider, func(t *testing.T) {
			var body map[string]json.RawMessage
			raw := wireBody(t, provider, partsRequest(sampleTools()))
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			field := "messages"
			if provider == "openai" {
				field = "input"
			}
			mustJSONEqual(t, body[field], want)
			if strings.Contains(string(raw), "ignored") {
				t.Fatal("Text was sent beside Parts")
			}
			if _, ok := body["tools"]; !ok {
				t.Fatal("parts dropped the tools")
			}
		})
	}
}

// Many a local server refuses a request that names tools, even an empty list,
// and OpenRouter's require_parameters would rule out models for a parameter
// that is not sent.
func TestConversationWithoutToolsLeavesOutTheToolFields(t *testing.T) {
	for _, provider := range aiProviders {
		t.Run(provider, func(t *testing.T) {
			fields := func(tools []ToolSpec) []string {
				var body map[string]json.RawMessage
				if err := json.Unmarshal(wireBody(t, provider, partsRequest(tools)), &body); err != nil {
					t.Fatal(err)
				}
				var names []string
				for name := range body {
					names = append(names, name)
				}
				slices.Sort(names)
				return names
			}
			want := slices.DeleteFunc(fields(sampleTools()), func(name string) bool {
				return name == "tools" || name == "tool_choice" || name == "provider"
			})
			if got := fields(nil); !slices.Equal(got, want) {
				t.Fatalf("fields without tools = %v, want %v", got, want)
			}
		})
	}
}

// Beside what the request supplied, every string of a request with parts is
// one the adapter declares (see TestAdapterSkeletonStringsAreAllRegistered).
func TestAdapterSkeletonCoversParts(t *testing.T) {
	supplied := []string{"SYS", "m", "The card:", "after", "fix", "{}", "letter.pdf", "image/jpeg", "application/pdf",
		"AQID", "data:image/jpeg;base64,AQID", "data:application/pdf;base64,AQID"}
	for _, provider := range aiProviders {
		t.Run(provider, func(t *testing.T) {
			conv := partsConversation(provider, nil).(*generationConversationProvider)
			var doc any
			if err := json.Unmarshal(wireBody(t, provider, partsRequest(nil)), &doc); err != nil {
				t.Fatal(err)
			}
			var leaves []string
			stringLeaves(doc, &leaves)
			for _, leaf := range leaves {
				if !slices.Contains(supplied, leaf) && !slices.Contains(conv.SkeletonStrings(), leaf) {
					t.Errorf("string leaf %q is not in the skeleton", leaf)
				}
			}
		})
	}
}
