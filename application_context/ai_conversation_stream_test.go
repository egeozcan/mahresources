package application_context

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// streamClient answers every request with the events given, one SSE frame each.
func streamClient(events ...string) *http.Client {
	return &http.Client{Transport: generationRoundTripFunc(func(*http.Request) (*http.Response, error) {
		body := ": hello\n\n"
		for _, e := range events {
			body += "event: whatever\r\ndata: " + e + "\r\n\r\n"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream; charset=utf-8"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func converseStreamed(t *testing.T, provider string, client *http.Client) (ConversationResponse, string, error) {
	t.Helper()
	var streamed strings.Builder
	req := seedOnly()
	req.OnDelta = func(text string) { streamed.WriteString(text) }
	resp, err := converse(t, provider, "m", client, req)
	return resp, streamed.String(), err
}

// What comes out of a stream is what the same reply sent whole would have been.
func TestStreamedRepliesReadLikeWholeOnes(t *testing.T) {
	responsesWhole := `{"status":"completed","output":[{"type":"reasoning","id":"rs_1","encrypted_content":"abc="},{"type":"message","content":[{"type":"output_text","text":"Checking both."}]},{"type":"function_call","call_id":"c1","name":"get_entity","arguments":"{\"id\":1}","status":"completed"}],"usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":64},"output_tokens_details":{"reasoning_tokens":5}}}`
	cases := []struct {
		name, provider, whole string
		events                []string
	}{
		{"anthropic with thinking and two calls", "anthropic",
			anthropicReply("tool_use", anthropicToolContent, anthropicUsage),
			[]string{
				`{"type":"message_start","message":{"id":"msg_1","role":"assistant","content":[],"stop_reason":null,"usage":{"input_tokens":120,"cache_read_input_tokens":2000,"cache_creation_input_tokens":300,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
				`{"type":"ping"}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Look  at"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":" both."}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig=="}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Check"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"ing."}}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_a","name":"get_entity","input":{}}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"id\""}}`,
				`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":":1}"}}`,
				`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_b","name":"get_entity","input":{}}}`,
				`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"id\":2}"}}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":55,"output_tokens_details":{"thinking_tokens":25}}}`,
				`{"type":"message_stop"}`,
			}},
		{"responses", "openai", responsesWhole,
			[]string{
				`{"type":"response.created","response":{"status":"in_progress","output":[]}}`,
				`{"type":"response.output_text.delta","delta":"Checking"}`,
				`{"type":"response.output_text.delta","delta":" both."}`,
				`{"type":"response.function_call_arguments.delta","delta":"{\"id\":1}"}`,
				`{"type":"response.completed","response":` + responsesWhole + `}`,
			}},
		{"chat with reasoning and calls in pieces", "deepseek",
			`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":"Hm.","reasoning_content":"look  at it","tool_calls":[{"id":"a","type":"function","function":{"name":"get_entity","arguments":"{\"id\":1}"}},{"id":"b","type":"function","function":{"name":"get_entity","arguments":"{\"id\":2}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":4,"prompt_cache_hit_tokens":2,"prompt_cache_miss_tokens":8}}`,
			[]string{
				`{"choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":"look"},"finish_reason":null}],"usage":null}`,
				`{"choices":[{"index":0,"delta":{"reasoning_content":"  at it"},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{"content":"Hm."},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"get_entity","arguments":""}}]},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"id\":"}}]},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"get_entity","arguments":"{\"id\":2}"}},{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":4,"prompt_cache_hit_tokens":2,"prompt_cache_miss_tokens":8}}`,
				`[DONE]`,
			}},
		{"openrouter's reasoning details, one piece after the finish", "openrouter",
			`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"Yes.","reasoning_details":[{"type":"reasoning.text","index":0,"text":"one two","signature":"s1"},{"type":"reasoning.encrypted","index":1,"data":"xx"}]}}]}`,
			[]string{
				`{"choices":[{"delta":{"role":"assistant","content":"","reasoning_details":[{"type":"reasoning.text","index":0,"text":"one"}]}}]}`,
				`{"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.text","index":0,"text":" two","signature":null}]}}]}`,
				`{"choices":[{"delta":{"content":"Yes.","reasoning_details":[{"type":"reasoning.text","index":0,"signature":"s1"}]},"finish_reason":"stop"}]}`,
				`{"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.encrypted","index":1,"data":"xx"}]}}]}`,
				`[DONE]`,
			}},
		{"a server that gives calls no index", "openrouter",
			`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"a","type":"function","function":{"name":"get_entity","arguments":"{\"id\":1}"}},{"id":"b","type":"function","function":{"name":"submit","arguments":"{}"}}]}}]}`,
			[]string{
				`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"get_entity","arguments":"{\"id\":1}"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"id":"b","function":{"name":"submit","arguments":"{}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := converse(t, tc.provider, "m", newConversationRecorder(fixedReply(tc.whole)).client(), seedOnly())
			if err != nil {
				t.Fatal(err)
			}
			got, text, err := converseStreamed(t, tc.provider, streamClient(tc.events...))
			if err != nil {
				t.Fatal(err)
			}
			if text != want.Text {
				t.Errorf("streamed %q, the answer is %q", text, want.Text)
			}
			mustJSONEqual(t, got.Replay, string(want.Replay))
			for i := range want.Calls { // spacing inside the arguments is the provider's
				mustJSONEqual(t, json.RawMessage(got.Calls[i].Arguments), want.Calls[i].Arguments)
				got.Calls[i].Arguments = want.Calls[i].Arguments
			}
			got.Replay, want.Replay = nil, nil
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestStreamingIsAskedFor(t *testing.T) {
	for _, provider := range []string{"anthropic", "openai", "deepseek", "openrouter", "custom"} {
		rec := newConversationRecorder(func(int, string, []byte) (int, string) { return 500, "" })
		client := rec.client()
		p := NewGenerationConversationProvider(provider, "k", "m", client)
		pointProviderAt(p, "https://example.test/v1")
		req := seedOnly()
		req.OnDelta = func(string) {}
		if _, err := p.Converse(context.Background(), req); err == nil {
			t.Fatalf("%s: an HTTP 500 was no error", provider)
		}
		body := rec.body(t, 0)
		if body["stream"] != true {
			t.Errorf("%s: stream = %v", provider, body["stream"])
		}
		if _, has := body["stream_options"]; has != (provider != "anthropic" && provider != "openai") {
			t.Errorf("%s: stream_options = %v", provider, body["stream_options"])
		}
	}
}

// A server that does not stream answers whole, and that is read too.
func TestStreamingFallsBackToAWholeReply(t *testing.T) {
	rec := newConversationRecorder(fixedReply(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"Hello"}}]}`))
	resp, _, err := converseStreamed(t, "deepseek", rec.client())
	if err != nil || resp.Text != "Hello" {
		t.Fatalf("resp = %+v, %v", resp, err)
	}
}

func TestStreamFailures(t *testing.T) {
	start := `{"type":"message_start","message":{"role":"assistant","content":[]}}`
	cases := []struct {
		name, provider string
		events         []string
		class          string
		status         int
	}{
		{"anthropic overloaded", "anthropic", []string{start, `{"type":"error","error":{"type":"overloaded_error","message":"secret"}}`}, GenerationErrorClassHTTP, 529},
		{"anthropic cut off", "anthropic", []string{start, `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hal"}}`}, GenerationErrorClassDecode, 0},
		{"anthropic out of order", "anthropic", []string{`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"}}`}, GenerationErrorClassDecode, 0},
		{"openai failed", "openai", []string{`{"type":"response.failed","response":{"status":"failed","error":{"code":"rate_limit_exceeded","message":"secret"}}}`}, GenerationErrorClassHTTP, 429},
		{"openai cut off", "openai", []string{`{"type":"response.output_text.delta","delta":"Hal"}`}, GenerationErrorClassDecode, 0},
		{"openrouter's error in a chunk", "openrouter", []string{`{"error":{"code":502,"message":"secret"},"choices":[{"delta":{"content":""},"finish_reason":"error"}]}`}, GenerationErrorClassHTTP, 502},
		{"chat cut off", "deepseek", []string{`{"choices":[{"delta":{"content":"Hal"}}]}`}, GenerationErrorClassDecode, 0},
		{"no JSON", "deepseek", []string{`<html>`}, GenerationErrorClassDecode, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := converseStreamed(t, tc.provider, streamClient(tc.events...))
			wantProviderError(t, err, tc.class, tc.status)
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("the provider's message got out: %v", err)
			}
		})
	}
}

// A call that the output limit cut off is no call, streamed or not.
func TestStreamedCallCutOffIsIncomplete(t *testing.T) {
	resp, _, err := converseStreamed(t, "anthropic", streamClient(
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"a","name":"submit","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"fields\":{\"a"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Finish != "length" || len(resp.Calls) != 1 || !resp.Calls[0].Incomplete {
		t.Fatalf("resp = %+v", resp)
	}
}

// Some servers number every call 0. Others repeat the id, or send a new one with every
// piece of the same call.
func TestStreamedCallsUnderOneIndex(t *testing.T) {
	piece := func(call string) string {
		return `{"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"type":"function",` + call + `}]}}]}`
	}
	resp, _, err := converseStreamed(t, "deepseek", streamClient(
		piece(`"id":"a","function":{"name":"get_entity","arguments":"{\"id\""}`), piece(`"id":"a","function":{"name":"get_entity","arguments":":1"}`), piece(`"id":"x","function":{"arguments":"}"}`),
		piece(`"id":"b","function":{"name":"submit","arguments":"{\"id\":2"}`), piece(`"function":{"arguments":"}"}`),
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`))
	if err != nil || len(resp.Calls) != 2 || resp.Calls[0].Name != "get_entity" || resp.Calls[0].Arguments != `{"id":1}` || resp.Calls[1].Name != "submit" || resp.Calls[1].Arguments != `{"id":2}` {
		t.Errorf("%v, %+v", err, resp.Calls)
	}
}

func TestStreamSizeIsCapped(t *testing.T) {
	endless := &http.Client{Transport: generationRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(endlessReader{})}, nil
	})}
	_, _, err := converseStreamed(t, "deepseek", endless)
	wantProviderError(t, err, GenerationErrorClassSize, 0)
}

type endlessReader struct{}

func (endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ':'
	}
	return len(p), nil
}
