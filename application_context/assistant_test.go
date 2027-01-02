package application_context

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/auth"
	"mahresources/models"
)

// modelStep is one answer of the scripted model.
type modelStep struct {
	text   string
	calls  []ToolCall
	finish string
	status int
	// hold makes the answer arrive piece by piece and stay open after its text until
	// the request ends.
	hold bool
}

// scriptedModel answers a chat's steps in order and keeps what it was sent.
type scriptedModel struct {
	mu    sync.Mutex
	sent  []scriptedRequest
	steps func(n int, sent scriptedRequest) modelStep
}

type scriptedRequest struct {
	raw      string
	Model    string `json:"model"`
	Messages []struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolCallID string          `json:"tool_call_id"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func (r scriptedRequest) tools() string {
	var names []string
	for _, tool := range r.Tools {
		names = append(names, tool.Function.Name)
	}
	return strings.Join(names, " ")
}

// last is the content of the last message of a role.
func (r scriptedRequest) last(role string) string {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if r.Messages[i].Role == role {
			return string(r.Messages[i].Content)
		}
	}
	return ""
}

func (m *scriptedModel) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	in := scriptedRequest{raw: string(body)}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.sent = append(m.sent, in)
	n, steps := len(m.sent), m.steps
	m.mu.Unlock()
	step := modelStep{text: "An answer."}
	if steps != nil {
		step = steps(n, in)
	}
	answer := func(kind string, body io.ReadCloser) *http.Response {
		if step.status == 0 {
			step.status = http.StatusOK
		}
		return &http.Response{StatusCode: step.status, Header: http.Header{"Content-Type": {kind}}, Request: r, Body: body}
	}
	if step.hold {
		reader, writer := io.Pipe()
		go func() {
			for _, word := range strings.SplitAfter(step.text, " ") {
				piece, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": word}}}})
				_, _ = writer.Write([]byte("data: " + string(piece) + "\n\n"))
			}
			<-r.Context().Done()
			_ = writer.CloseWithError(r.Context().Err())
		}()
		return answer("text/event-stream", reader), nil
	}
	message := map[string]any{"role": "assistant", "content": step.text}
	finish := "stop"
	if len(step.calls) > 0 {
		var calls []any
		for _, call := range step.calls {
			calls = append(calls, map[string]any{"id": call.ID, "type": "function", "function": map[string]any{"name": call.Name, "arguments": call.Arguments}})
		}
		message["tool_calls"], finish = calls, "tool_calls"
	}
	if step.finish != "" {
		finish = step.finish
	}
	encoded, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": message, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
	})
	return answer("application/json", io.NopCloser(bytes.NewReader(encoded))), nil
}

func (m *scriptedModel) requests() []scriptedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]scriptedRequest(nil), m.sent...)
}

type assistantTest struct {
	*testing.T
	*reachLibrary
	model   *scriptedModel
	a       *Assistants
	account *models.User
	person  *MahresourcesContext
	target  AssistantTarget
	// templates is the workshop of the session.
	templates AssistantTemplates
	// access answers what the turn is given of the person; nil: as they are.
	access func(ctx context.Context) (*MahresourcesContext, error)
}

func newAssistantTest(t *testing.T, newCtx func(*testing.T) *MahresourcesContext) *assistantTest {
	t.Helper()
	ctx := newCtx(t)
	if ctx.db.Dialector.Name() == "sqlite" {
		// One connection: the database is in memory, and whoever wants a second one
		// inside of a transaction waits here for ever.
		db, err := ctx.db.DB()
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
	}
	if err := ctx.db.AutoMigrate(&models.LogEntry{}, &models.ImageHash{}, &models.Preview{}); err != nil {
		t.Fatal(err)
	}
	migrateNoteAppTables(t, ctx.db)
	t.Cleanup(ctx.Assistants().Close)
	ctx.SetSettings(newAITestSettings(t, TemplateGenerationConfig{}))
	model := &scriptedModel{}
	ctx.InstallAIGeneration(TemplateGenerationConfig{}, &http.Client{Transport: model})
	e := &assistantTest{T: t, reachLibrary: newReachLibrary(t, ctx), model: model, a: ctx.Assistants()}
	e.set(map[string]string{
		"ai_custom_base_url": "http://127.0.0.1:9/v1", "ai_assistant_custom_model": "home", "ai_assistant_custom_input": "images_pdf",
		"ai_openai_api_key": "k", "ai_assistant_openai_model": "gpt", "ai_assistant_provider": "custom", "ai_assistant_also_offer": "openai",
		KeyMRQLQueryTimeout: "10s", KeyMRQLDefaultLimit: "500",
	})
	e.account = e.addUser("anna", models.RoleUser, nil)
	e.person = e.as(e.account)
	e.target = e.a.Destinations()[0].AssistantTarget
	return e
}

func (e *assistantTest) set(values map[string]string) {
	e.Helper()
	if err := e.ctx.settings.Apply(values, nil, "", ""); err != nil {
		e.Fatal(err)
	}
}

func (e *assistantTest) addUser(name string, role models.Role, scope *uint) *models.User {
	e.Helper()
	user, err := e.ctx.CreateUser(&UserInput{Username: name, Password: "password1", Role: role, ScopeGroupId: scope})
	if err != nil {
		e.Fatal(err)
	}
	return user
}

func (e *assistantTest) as(user *models.User) *MahresourcesContext {
	return e.ctx.WithPrincipal(&auth.Principal{UserID: user.ID, Username: user.Username, Role: user.Role, ScopeGroupID: user.ScopeGroupId})
}

func (e *assistantTest) session(person *MahresourcesContext) AssistantSession {
	return AssistantSession{Log: person.Logger(), Templates: e.templates, Access: func(ctx context.Context) (*MahresourcesContext, error) {
		if e.access != nil {
			return e.access(ctx)
		}
		return person.WithParentContext(ctx), nil
	}}
}

// send sends and waits for the end of the turn.
func (e *assistantTest) send(in AssistantSend) uint {
	e.Helper()
	id := e.begin(in)
	e.settle(id)
	return id
}

func (e *assistantTest) begin(in AssistantSend) uint {
	e.Helper()
	if in.Target == (AssistantTarget{}) {
		in.Target = e.target
	}
	id, err := e.a.Send(e.person, e.session(e.person), in)
	if err != nil {
		e.Fatal(err)
	}
	return id
}

func (e *assistantTest) settle(id uint) {
	e.Helper()
	e.a.mu.Lock()
	turn := e.a.turns[id]
	e.a.mu.Unlock()
	if turn == nil {
		return
	}
	select {
	case <-turn.done:
	case <-time.After(20 * time.Second):
		e.Fatal("the turn does not end")
	}
}

func (e *assistantTest) transcript(id uint) *AssistantTranscript {
	e.Helper()
	t, err := e.person.AssistantTranscript(id)
	if err != nil {
		e.Fatal(err)
	}
	return t
}

// roles is the shape of a chat: one letter a message.
func (t *AssistantTranscript) roles() string {
	shape := ""
	for _, m := range t.Messages {
		shape += m.Role[:1]
	}
	return shape
}

func (e *assistantTest) count(model any) int64 {
	e.Helper()
	var n int64
	if err := e.ctx.db.Model(model).Count(&n).Error; err != nil {
		e.Fatal(err)
	}
	return n
}

func toolCall(id, name string, arguments any) ToolCall {
	encoded, _ := json.Marshal(arguments)
	return ToolCall{ID: id, Name: name, Arguments: string(encoded)}
}

func testPicture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
