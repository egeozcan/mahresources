package application_context

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"
)

// Streamed replies. An adapter that is asked to stream (ConversationRequest.OnDelta)
// sends the same request with "stream": true. What comes back is put together here
// into the JSON a whole reply has, and the adapter reads that as it reads any other,
// so there is one reading of each provider's answer.

// maxGenerationStreamBytes caps a stream as received. Every few characters of an
// answer come with a frame of their own, so it is far above the cap of a whole reply,
// which the assembled one still has to keep.
const maxGenerationStreamBytes = 16 * maxGenerationProviderResponseBytes

// replyAssembler takes the events of a stream in order.
type replyAssembler interface {
	// event takes one event's data and answers the text it adds to the answer.
	event(data []byte) (text string, err error)
	// reply is the whole reply, or nil when the stream ended before it was whole.
	reply() any
}

// exchange posts payload and decodes the reply into out, streamed when onDelta is set.
func (p *generationProviderClient) exchange(ctx context.Context, endpoint string, payload []byte, onDelta func(string), a replyAssembler, out any) error {
	if onDelta == nil {
		return p.postPayload(ctx, endpoint, payload, out)
	}
	req, err := p.newPost(ctx, endpoint, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	return p.do(ctx, req, func(resp *http.Response) error {
		// A model server at home may not know "stream" and answer as a whole.
		if kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); kind != "text/event-stream" {
			return decodeWholeReply(ctx, resp.Body, out)
		}
		if err := readEventStream(ctx, resp.Body, a, onDelta); err != nil {
			return err
		}
		whole := a.reply()
		if whole == nil {
			return decodeFailure()
		}
		encoded, err := json.Marshal(whole)
		if err != nil {
			return decodeFailure()
		}
		if len(encoded) > maxGenerationProviderResponseBytes {
			return newGenerationFailure("provider response exceeded the size limit", GenerationErrorClassSize, 0)
		}
		if err := json.Unmarshal(encoded, out); err != nil {
			return decodeFailure()
		}
		return nil
	})
}

// readEventStream feeds the data of each server-sent event to a. Every provider puts
// the kind of an event into its data, so the event name is not needed.
func readEventStream(ctx context.Context, body io.Reader, a replyAssembler, onDelta func(string)) error {
	limited := &io.LimitedReader{R: body, N: maxGenerationStreamBytes + 1}
	lines := bufio.NewReaderSize(limited, 64<<10)
	var data []byte
	for {
		line, err := lines.ReadBytes('\n')
		if limited.N <= 0 {
			return newGenerationFailure("provider response exceeded the size limit", GenerationErrorClassSize, 0)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return generationTransportError(ctx, err)
		}
		ended := err != nil
		line = bytes.TrimRight(line, "\r\n")
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
		}
		if (len(line) == 0 || ended) && len(data) > 0 {
			if string(data) == "[DONE]" {
				return nil
			}
			text, err := a.event(data)
			if err != nil {
				return err
			}
			onDelta(text)
			data = nil
		} else if len(line) > 0 {
			onDelta("") // a comment that keeps the line open is a sign of life too
		}
		if ended {
			return nil
		}
	}
}

// streamError is a failure a provider reports after it began to answer, when the
// HTTP status is long sent. Its message may quote the request, so only the kind goes on.
func streamError(raw json.RawMessage) error {
	var e struct {
		Type string `json:"type"`
		Code any    `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	status := 0
	if code, ok := e.Code.(float64); ok && code >= 400 && code < 600 {
		status = int(code)
	}
	switch e.Type {
	case "overloaded_error":
		status = 529
	case "rate_limit_error":
		status = http.StatusTooManyRequests
	case "api_error", "server_error":
		status = http.StatusInternalServerError
	}
	if status == 0 {
		return decodeFailure()
	}
	return newGenerationFailure("provider reported an error while answering", GenerationErrorClassHTTP, status)
}

func unmarshalNumbers(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(out)
}

// appendText appends a fragment to the text under key.
func appendText(to map[string]any, key, fragment string) {
	old, _ := to[key].(string)
	to[key] = old + fragment
}

// responsesAssembler: the last event of a Responses stream holds the whole response.
type responsesAssembler struct{ whole json.RawMessage }

func (a *responsesAssembler) event(data []byte) (string, error) {
	var e struct {
		Type     string          `json:"type"`
		Delta    json.RawMessage `json:"delta"`
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(data, &e); err != nil {
		return "", decodeFailure()
	}
	switch e.Type {
	case "response.output_text.delta":
		var text string
		_ = json.Unmarshal(e.Delta, &text)
		return text, nil
	case "response.completed", "response.incomplete":
		a.whole = e.Response
	case "response.failed":
		var failed struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(e.Response, &failed)
		kind, _ := json.Marshal(map[string]string{"type": map[string]string{
			"rate_limit_exceeded": "rate_limit_error", "server_error": "server_error"}[failed.Error.Code]})
		return "", streamError(kind)
	case "error":
		return "", streamError(data)
	}
	return "", nil
}

func (a *responsesAssembler) reply() any {
	if !nonEmptyRaw(a.whole) {
		return nil
	}
	return a.whole
}

// anthropicAssembler builds the message from its blocks. Thinking and its signature
// are kept to the letter, since a later request has to send them back unchanged.
type anthropicAssembler struct {
	message map[string]any
	blocks  map[int]map[string]any
	inputs  map[int]string
	ended   bool
}

func (a *anthropicAssembler) event(data []byte) (string, error) {
	var e struct {
		Type    string          `json:"type"`
		Index   int             `json:"index"`
		Message map[string]any  `json:"message"`
		Block   map[string]any  `json:"content_block"`
		Delta   map[string]any  `json:"delta"`
		Usage   map[string]any  `json:"usage"`
		Error   json.RawMessage `json:"error"`
	}
	if err := unmarshalNumbers(data, &e); err != nil {
		return "", decodeFailure()
	}
	switch e.Type {
	case "error":
		return "", streamError(e.Error)
	case "message_start":
		a.message, a.blocks, a.inputs = e.Message, map[int]map[string]any{}, map[int]string{}
		if a.message == nil {
			return "", decodeFailure()
		}
	case "content_block_start":
		if a.message == nil || e.Block == nil {
			return "", decodeFailure()
		}
		a.blocks[e.Index] = e.Block
		text, _ := e.Block["text"].(string)
		return text, nil
	case "content_block_delta":
		block := a.blocks[e.Index]
		if block == nil {
			return "", decodeFailure()
		}
		fragment := func(key string) string { s, _ := e.Delta[key].(string); return s }
		switch e.Delta["type"] {
		case "text_delta":
			appendText(block, "text", fragment("text"))
			return fragment("text"), nil
		case "thinking_delta":
			appendText(block, "thinking", fragment("thinking"))
		case "signature_delta":
			appendText(block, "signature", fragment("signature"))
		case "input_json_delta":
			a.inputs[e.Index] += fragment("partial_json")
		}
	case "message_delta":
		if a.message == nil {
			return "", decodeFailure()
		}
		for key, value := range e.Delta {
			a.message[key] = value
		}
		usage, _ := a.message["usage"].(map[string]any)
		if usage == nil {
			usage = map[string]any{}
		}
		for key, value := range e.Usage {
			if value != nil {
				usage[key] = value
			}
		}
		a.message["usage"] = usage
	case "message_stop":
		a.ended = true
	}
	return "", nil
}

func (a *anthropicAssembler) reply() any {
	if a.message == nil || !a.ended {
		return nil
	}
	order := make([]int, 0, len(a.blocks))
	for i := range a.blocks {
		order = append(order, i)
	}
	sort.Ints(order)
	content := make([]any, 0, len(order))
	for _, i := range order {
		if input := strings.TrimSpace(a.inputs[i]); input != "" {
			// Cut off at the output limit it is no JSON. The adapter marks the last
			// call of such a reply as incomplete, whatever it holds.
			if json.Valid([]byte(input)) {
				a.blocks[i]["input"] = json.RawMessage(input)
			}
		}
		content = append(content, a.blocks[i])
	}
	a.message["content"] = content
	return a.message
}

// chatAssembler puts the deltas of Chat Completions back into one message. Fields it
// does not know and that are text (reasoning_content, reasoning) are joined too, as a
// later request replays the message as it came.
type chatAssembler struct {
	message   map[string]any
	calls     []map[string]any
	callIndex map[int]int
	reasoning []map[string]any
	finish    string
	usage     any
}

func (a *chatAssembler) event(data []byte) (string, error) {
	var e struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Delta        map[string]any `json:"delta"`
			FinishReason *string        `json:"finish_reason"`
		} `json:"choices"`
		Usage any `json:"usage"`
	}
	if err := unmarshalNumbers(data, &e); err != nil {
		return "", decodeFailure()
	}
	if nonEmptyRaw(e.Error) {
		return "", streamError(e.Error)
	}
	if e.Usage != nil {
		a.usage = e.Usage
	}
	if len(e.Choices) == 0 {
		return "", nil
	}
	if a.message == nil {
		a.message = map[string]any{"role": "assistant", "content": nil}
	}
	choice := e.Choices[0]
	if choice.FinishReason != nil && *choice.FinishReason != "" {
		a.finish = *choice.FinishReason
	}
	for key, value := range choice.Delta {
		switch key {
		case "role":
		case "tool_calls":
			a.addCalls(value)
		case "reasoning_details":
			a.addReasoning(value)
		default:
			if fragment, ok := value.(string); ok {
				appendText(a.message, key, fragment)
			} else if value != nil {
				a.message[key] = value
			}
		}
	}
	text, _ := choice.Delta["content"].(string)
	return text, nil
}

func (a *chatAssembler) addCalls(value any) {
	list, _ := value.([]any)
	for _, item := range list {
		part, _ := item.(map[string]any)
		function, _ := part["function"].(map[string]any)
		id, _ := part["id"].(string)
		at := len(a.calls) - 1
		if number, ok := part["index"].(json.Number); ok {
			index, _ := number.Int64()
			if a.callIndex == nil {
				a.callIndex = map[int]int{}
			}
			known, seen := a.callIndex[int(index)]
			// Some servers give every call the index 0. One that comes with a name and
			// another id than the call before is the next one.
			name, _ := function["name"].(string)
			if !seen || id != "" && name != "" && a.calls[known]["id"] != "" && a.calls[known]["id"] != id {
				known = len(a.calls)
				a.callIndex[int(index)] = known
			}
			at = known
		} else if id != "" {
			at = len(a.calls) // no index: a call with an id of its own is a new one
		}
		at = max(at, 0)
		if at == len(a.calls) {
			a.calls = append(a.calls, map[string]any{"type": "function", "id": "", "function": map[string]any{"name": "", "arguments": ""}})
		}
		call := a.calls[at]
		if id != "" {
			call["id"] = id
		}
		target := call["function"].(map[string]any)
		if name, _ := function["name"].(string); name != "" {
			target["name"] = name
		}
		if fragment, _ := function["arguments"].(string); fragment != "" {
			appendText(target, "arguments", fragment)
		}
	}
}

// addReasoning joins the pieces of OpenRouter's reasoning_details: a piece continues
// the last one when type and index are the same.
func (a *chatAssembler) addReasoning(value any) {
	list, _ := value.([]any)
	for _, item := range list {
		piece, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if n := len(a.reasoning); n > 0 && piece["index"] != nil &&
			a.reasoning[n-1]["type"] == piece["type"] && a.reasoning[n-1]["index"] == piece["index"] {
			last := a.reasoning[n-1]
			for key, v := range piece {
				fragment, isText := v.(string)
				switch {
				case key == "type" || v == nil:
				case isText && (key == "text" || key == "summary" || key == "data"):
					appendText(last, key, fragment)
				default:
					last[key] = v
				}
			}
			continue
		}
		a.reasoning = append(a.reasoning, piece)
	}
}

func (a *chatAssembler) reply() any {
	if a.message == nil || a.finish == "" {
		return nil
	}
	if len(a.calls) > 0 {
		a.message["tool_calls"] = a.calls
	}
	if len(a.reasoning) > 0 {
		a.message["reasoning_details"] = a.reasoning
	}
	return map[string]any{
		"choices": []any{map[string]any{"message": a.message, "finish_reason": a.finish}},
		"usage":   a.usage,
	}
}
