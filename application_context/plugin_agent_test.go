package application_context

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/models"
)

// fakeAI stands in for every provider and keeps what it was sent.
type fakeAI struct {
	mu     sync.Mutex
	bodies []string
	answer func(n int, r *http.Request) (status int, text string)
}

func (f *fakeAI) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.bodies = append(f.bodies, string(body))
	n, answer := len(f.bodies), f.answer
	f.mu.Unlock()
	status, text := http.StatusOK, "An answer."
	if answer != nil {
		status, text = answer(n, r)
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(text)
	reply := `{"choices":[{"message":{"role":"assistant","content":` + string(encoded) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`
	if strings.HasSuffix(r.URL.Path, "/responses") {
		reply = `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":` + string(encoded) + `}]}],"usage":{"input_tokens":12,"output_tokens":3}}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Request: r, Body: io.NopCloser(strings.NewReader(reply))}, nil
}

func (f *fakeAI) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.bodies)
}

const agentTestPlugin = `plugin = { name = "ag", label = "The Plugin", version = "1.0", api_version = 1, capabilities = { "db:read", "kv" }, optional_capabilities = { "agent" } }
local asked = 0
function init()
	if not mah.agent then return end
	mah.agent.task({ id = "text", label = "Ask", files = { accept = { "text", "image", "pdf" }, max = 3 },
		prepare = function(ctx)
			if ctx.params.no then mah.abort("Not like this.") end
			if ctx.params.broken then error("secret detail") end
			if ctx.previous then return { content = "again: " .. ctx.params.q .. " after " .. tostring(ctx.previous) .. " in state " .. tostring(ctx.state and ctx.state.n) } end
			return { instructions = "Answer.", content = { ctx.params.q or "", { attached = true } }, state = { n = 1 } }
		end })
	mah.agent.task({ id = "form", label = "Fill in", prepare = function(ctx)
			return { instructions = "Fill in.", content = ctx.params.q, reply = { type = "object", required = { "name" }, properties = { name = { type = "string" } } } }
		end,
		done = function(ctx)
			if ctx.params.fails and asked < 1 then asked = asked + 1; error("not this time") end
			asked = asked + 1
			return { fields = ctx.reply, runs = asked }
		end })
	mah.agent.task({ id = "loop", label = "Again", prepare = function() return { instructions = "i", content = "0", state = { n = 0 } } end,
		done = function(ctx)
			if ctx.state.n < ctx.params.rounds then return { ask = { content = tostring(ctx.state.n + 1), state = { n = ctx.state.n + 1 } } } end
			return { last = ctx.reply }
		end })
end`

type agentTest struct {
	*testing.T
	ctx    *MahresourcesContext
	agents *PluginAgents
	ai     *fakeAI
	owner  PluginAgentOwner
}

// newAgentTest enables the test plugin and offers the custom provider, and OpenAI
// beside it.
func newAgentTest(t *testing.T) *agentTest {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ag"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ag", "plugin.lua"), []byte(agentTestPlugin), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := createTestContextWithPlugins(t, dir)
	t.Cleanup(ctx.PluginManager().Close)
	t.Cleanup(ctx.PluginAgents().Close)
	settings := newAITestSettings(t, TemplateGenerationConfig{})
	ctx.SetSettings(settings)
	ai := &fakeAI{}
	ctx.InstallAIGeneration(TemplateGenerationConfig{}, &http.Client{Transport: ai})
	a := &agentTest{T: t, ctx: ctx, agents: ctx.PluginAgents(), ai: ai, owner: PluginAgentOwner{Account: "1", Session: "s1"}}
	a.set(map[string]string{
		"ai_custom_base_url": "http://127.0.0.1:9/v1", "ai_plugin_custom_model": "home", "ai_plugin_custom_input": "images_pdf",
		"ai_openai_api_key": "k", "ai_plugin_openai_model": "gpt", "ai_plugin_provider": "custom", "ai_plugin_also_offer": "openai",
	})
	a.enable()
	return a
}

func (a *agentTest) set(values map[string]string) {
	a.Helper()
	if err := a.ctx.settings.Apply(values, nil, "", ""); err != nil {
		a.Fatal(err)
	}
}

func (a *agentTest) enable() {
	a.Helper()
	if err := a.ctx.SetPluginEnabledWithOptions("ag", true, PluginEnableOptions{DecideOptional: true, Optional: []string{"agent"}}); err != nil {
		a.Fatal(err)
	}
}

func (a *agentTest) try(in PluginAgentPrepare) (string, error) {
	if in.Owner == (PluginAgentOwner{}) {
		in.Owner = a.owner
	}
	if in.Params == nil {
		in.Params = map[string]any{"q": "Why?"}
	}
	in.Plugin, in.Log = "ag", a.ctx.Logger()
	return a.agents.Prepare(context.Background(), a.ctx, in)
}

func (a *agentTest) prepare(task string, params map[string]any) string {
	a.Helper()
	id, err := a.try(PluginAgentPrepare{Task: task, Params: params})
	if err != nil {
		a.Fatalf("prepare %s: %v", task, err)
	}
	return id
}

func (a *agentTest) review(id string) *PluginAgentView {
	a.Helper()
	v := a.agents.Review(a.owner, "ag", id, false)
	if v == nil {
		a.Fatal("there is no such request")
	}
	return v
}

func (a *agentTest) send(id, token string) string {
	a.Helper()
	state, err := a.agents.Send(a.ctx.Logger(), a.owner, "ag", id, token)
	if err != nil {
		a.Fatalf("send: %v", err)
	}
	return state
}

func (a *agentTest) wait(id string, while string) string {
	a.Helper()
	for range 500 {
		if state, _ := a.agents.State(a.owner, "ag", id); state != while {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.Fatalf("still %s", while)
	return ""
}

// start sends to the first destination and waits until the provider has the call.
func (a *agentTest) start(id string) {
	a.Helper()
	before := len(a.ai.sent())
	if state := a.send(id, a.review(id).Destinations[0].Token); state != "sending" {
		a.Fatalf("send answered %s: %s", state, a.review(id).Outcome)
	}
	for range 500 {
		if len(a.ai.sent()) > before {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.Fatal("the call never reached the provider")
}

// approve sends to the first destination and waits for the end of the call.
func (a *agentTest) approve(id string) string {
	a.Helper()
	if state := a.send(id, a.review(id).Destinations[0].Token); state != "sending" {
		a.Fatalf("send answered %s: %s", state, a.review(id).Outcome)
	}
	return a.wait(id, "sending")
}

func (a *agentTest) finish(id string) *PluginAgentFinished {
	a.Helper()
	done, err := a.agents.Finish(context.Background(), a.owner, "ag", id, nil)
	if err != nil {
		a.Fatalf("finish: %v", err)
	}
	return done
}

func (a *agentTest) calls(want int) {
	a.Helper()
	if got := len(a.ai.sent()); got != want {
		a.Errorf("%d calls, want %d", got, want)
	}
}

// problem checks what the person is told.
func problem(t *testing.T, err error, code, text string) {
	t.Helper()
	var p *PluginAgentProblem
	if !errors.As(err, &p) || p.Code != code || !strings.Contains(p.Message, text) {
		t.Errorf("err = %v, want %s: …%s…", err, code, text)
	}
}

func TestPluginAgentOnlyATokenOfTheWindowSends(t *testing.T) {
	a := newAgentTest(t)
	id := a.prepare("text", nil)
	if state := a.send(id, ""); state != "ready" {
		t.Errorf("no token: %s", state)
	}
	first := a.review(id)
	second := a.review(id)
	if len(first.Destinations) != 2 || first.Destinations[0].Provider != "custom" || first.Destinations[1].Provider != "openai" {
		t.Fatalf("destinations = %+v", first.Destinations)
	}
	other := a.prepare("text", nil)
	for name, token := range map[string]string{
		"made up": strings.Repeat("0", 48), "of an earlier window": first.Destinations[0].Token, "of another request": a.review(other).Destinations[0].Token,
		"cut short": second.Destinations[0].Token[:47], "the id": id,
	} {
		if state := a.send(id, token); state != "ready" {
			t.Errorf("a token that is %s: %s", name, state)
		}
	}
	stranger := PluginAgentOwner{Account: "1", Session: "s2"}
	if state, err := a.agents.Send(a.ctx.Logger(), stranger, "ag", id, second.Destinations[0].Token); err != nil || state != "gone" {
		t.Errorf("another session: %s, %v", state, err)
	}
	if v := a.agents.Review(stranger, "ag", id, false); v != nil {
		t.Error("another session sees the request")
	}
	if _, err := a.agents.Finish(context.Background(), a.owner, "ag", id, nil); err == nil {
		t.Error("finish without an answer worked")
	}
	a.agents.Discard(a.owner, "ag", other)
	a.calls(0)

	// A wrong token in between used nothing up.
	if state := a.send(id, second.Destinations[1].Token); state != "sending" {
		t.Fatalf("the right token: %s", state)
	}
	if state := a.wait(id, "sending"); state != "answered" {
		t.Fatalf("state = %s: %s", state, a.review(id).Outcome)
	}
	for _, d := range second.Destinations {
		if state := a.send(id, d.Token); state != "answered" {
			t.Errorf("used token of %s: %s", d.Provider, state)
		}
	}
	a.calls(1)
	if !strings.Contains(a.ai.sent()[0], `"model":"gpt"`) {
		t.Error("it went to the other destination")
	}
	if strings.Contains(a.ai.sent()[0], "encrypted_content") {
		t.Error("OpenAI was asked for reasoning that is never sent back; its models without reasoning refuse that")
	}
	if done := a.finish(id); string(done.Result) != `{"reply":"An answer."}` {
		t.Errorf("result = %s", done.Result)
	}
	a.calls(1)
}

// Whoever sent to one provider and has to press Send again must not find another one chosen.
func TestPluginAgentKeepsWhoWasChosen(t *testing.T) {
	a := newAgentTest(t)
	a.ai.answer = func(int, *http.Request) (int, string) { return http.StatusInternalServerError, "" }
	id := a.prepare("text", nil)
	names := func() (list []string) {
		for _, d := range a.review(id).Destinations {
			list = append(list, d.Provider)
		}
		return list
	}
	if got := names(); !slices.Equal(got, []string{"custom", "openai"}) {
		t.Fatalf("offered %v", got)
	}
	a.send(id, a.review(id).Destinations[1].Token)
	if state := a.wait(id, "sending"); state != "ready" {
		t.Fatal(state)
	}
	if got := names(); !slices.Equal(got, []string{"openai", "custom"}) {
		t.Errorf("after the failure: %v", got)
	}
	a.set(map[string]string{"ai_plugin_also_offer": ""})
	if got := names(); !slices.Equal(got, []string{"custom"}) {
		t.Errorf("without the chosen one: %v", got)
	}
	if got := a.review(id).NotOffered; !slices.Equal(got, []string{"OpenAI, which is no longer set up for plugins"}) {
		t.Errorf("not offered: %v", got)
	}
}

func TestPluginAgentTokensGoAfterEveryTry(t *testing.T) {
	a := newAgentTest(t)
	a.ai.answer = func(int, *http.Request) (int, string) { return http.StatusUnauthorized, "" }
	id := a.prepare("text", nil)
	v := a.review(id)
	a.send(id, v.Destinations[0].Token)
	if state := a.wait(id, "sending"); state != "ready" {
		t.Fatalf("state = %s", state)
	}
	if state := a.send(id, v.Destinations[1].Token); state != "ready" {
		t.Errorf("the sibling's token after a failure: %s", state)
	}
	a.calls(1)
	if got := a.review(id).Outcome; got != "Your own model did not accept the key (401). An administrator can check it in the settings." {
		t.Errorf("outcome = %q", got)
	}
}

func TestPluginAgentFollowUpAndLimit(t *testing.T) {
	a := newAgentTest(t)
	id := a.prepare("text", nil)
	a.approve(id)
	conversation := a.finish(id).Conversation
	follow := func() (string, error) {
		return a.try(PluginAgentPrepare{Task: "text", Conversation: conversation, Params: map[string]any{"q": "And?"}})
	}
	for n := 2; n <= pluginAgentMaxAnswers; n++ {
		next, err := follow()
		if err != nil {
			t.Fatal(err)
		}
		v := a.review(next)
		if len(v.Earlier) != n-1 || len(v.Destinations) != 1 || v.Destinations[0].Provider != "custom" {
			t.Fatalf("message %d: %d earlier, %d destinations", n, len(v.Earlier), len(v.Destinations))
		}
		if state := a.approve(next); state != "answered" {
			t.Fatal(state)
		}
		if n == 2 && !strings.Contains(a.ai.sent()[1], "again: And? after An answer. in state 1") {
			t.Errorf("the second message lacks the first one's answer or state: %s", a.ai.sent()[1])
		}
		if n == 2 && !strings.Contains(a.ai.sent()[1], "Why?") {
			t.Error("the second call lacks the first message")
		}
	}
	_, err := follow()
	problem(t, err, PluginAgentExpired, "Start again")
	if _, err := a.try(PluginAgentPrepare{Task: "form", Conversation: conversation}); err == nil {
		t.Error("another task went on with the conversation")
	}
	if _, err := a.try(PluginAgentPrepare{Task: "text", Conversation: conversation, Owner: PluginAgentOwner{Account: "1", Session: "s2"}}); err == nil {
		t.Error("another session went on with the conversation")
	}
}

func TestPluginAgentTwoFollowUpsOfOneConversation(t *testing.T) {
	a := newAgentTest(t)
	id := a.prepare("text", nil)
	a.approve(id)
	conversation := a.finish(id).Conversation
	var ids [2]string
	for i := range ids {
		var err error
		if ids[i], err = a.try(PluginAgentPrepare{Task: "text", Conversation: conversation}); err != nil {
			t.Fatal(err)
		}
	}
	token := a.review(ids[1]).Destinations[0].Token
	a.approve(ids[0])
	_, err := a.agents.Send(a.ctx.Logger(), a.owner, "ag", ids[1], token)
	problem(t, err, PluginAgentExpired, "went on somewhere else")
	a.calls(2)
}

func TestPluginAgentDone(t *testing.T) {
	a := newAgentTest(t)
	a.ai.answer = func(int, *http.Request) (int, string) {
		return 200, "```json\n{\"name\":\"Ann\",\"ask\":{\"content\":\"x\"}}\n```"
	}
	id := a.prepare("form", map[string]any{"q": "?", "fails": true})
	if state := a.approve(id); state != "answered" {
		t.Fatalf("%s: %s", state, a.review(id).Outcome)
	}
	if done := a.finish(id); !done.Failed {
		t.Errorf("done that raises: %+v", done)
	}
	if v := a.review(id); v.State != "done_failed" || !strings.Contains(v.Outcome, "The Plugin could not use the answer") || strings.Contains(v.Outcome, "not this time") || len(v.Destinations) != 0 {
		t.Errorf("view = %+v", v)
	}
	first, second := a.finish(id), a.finish(id)
	if string(first.Result) != `{"fields":{"name":"Ann"},"runs":2}` || string(second.Result) != string(first.Result) || first.Conversation == "" {
		t.Errorf("results %s and %s", first.Result, second.Result)
	}
	a.calls(1)
}

func TestPluginAgentDoneAsksAgain(t *testing.T) {
	a := newAgentTest(t)
	id := a.prepare("loop", map[string]any{"rounds": 2})
	for range 2 {
		a.approve(id)
		if done := a.finish(id); !done.Next {
			t.Fatalf("done = %+v", done)
		}
		// Asking once more finds the message that waits, and runs nothing.
		if done := a.finish(id); !done.Next {
			t.Errorf("finish twice = %+v", done)
		}
		if v := a.review(id); v.State != "ready" || v.Destinations[0].Token == "" {
			t.Errorf("the next message is not there to approve: %+v", v)
		}
	}
	a.approve(id)
	if done := a.finish(id); string(done.Result) != `{"last":"An answer."}` {
		t.Errorf("result = %s", done.Result)
	}
	a.calls(3)

	id = a.prepare("loop", map[string]any{"rounds": 99})
	for range pluginAgentMaxAnswers - 1 {
		a.approve(id)
		if done := a.finish(id); !done.Next {
			t.Fatalf("done = %+v", done)
		}
	}
	a.approve(id)
	if done := a.finish(id); !done.Failed || !strings.Contains(a.review(id).Outcome, "had its 6 messages") {
		t.Errorf("a seventh message: %+v, %s", done, a.review(id).Outcome)
	}
}

// What a library trips over in a stranger's answer ends the call and not the server.
func TestPluginAgentSurvivesAPanic(t *testing.T) {
	a := newAgentTest(t)
	job := &pluginAgentJob{plugin: "ag", task: "text", destination: a.agents.destinations()[0]} // without a provider
	if _, _, err := a.agents.ask(context.Background(), job); err == nil || err.Error() != "The answer cannot be read. The server's log says why." {
		t.Errorf("err = %v", err)
	}
}

func TestPluginAgentRepeat(t *testing.T) {
	a := newAgentTest(t)
	a.ai.answer = func(n int, _ *http.Request) (int, string) {
		return 200, []string{"", `{"name": 5}`, `{"name": "Ann"}`, "no", "no"}[n]
	}
	id := a.prepare("form", nil)
	if state := a.approve(id); state != "answered" {
		t.Fatalf("%s: %s", state, a.review(id).Outcome)
	}
	a.calls(2)
	repeat := a.ai.sent()[1]
	for _, want := range []string{`{\"name\": 5}`, "This answer does not have the form", "Give the whole answer once more"} {
		if !strings.Contains(repeat, want) {
			t.Errorf("the repeat lacks %q: %s", want, repeat)
		}
	}
	id = a.prepare("form", nil)
	if state := a.approve(id); state != "ready" || !strings.Contains(a.review(id).Outcome, "not even when asked again") {
		t.Errorf("%s: %s", state, a.review(id).Outcome)
	}
	a.calls(4)
}

// blocked makes the provider wait until its call is cancelled or it is released.
func (a *agentTest) blocked() (cancelled chan struct{}, release func()) {
	cancelled, gate := make(chan struct{}, 10), make(chan struct{})
	a.ai.mu.Lock()
	a.ai.answer = func(_ int, r *http.Request) (int, string) {
		select {
		case <-r.Context().Done():
			cancelled <- struct{}{}
		case <-gate:
		}
		return 200, "Late."
	}
	a.ai.mu.Unlock()
	return cancelled, func() { close(gate) }
}

func within(t *testing.T, what string, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not cancel the call", what)
	}
}

func TestPluginAgentCallsAreCancelled(t *testing.T) {
	a := newAgentTest(t)
	cancelled, _ := a.blocked()
	start := func() string {
		id := a.prepare("text", nil)
		a.start(id)
		return id
	}
	outcome := func(what, id, want string) {
		t.Helper()
		if v := a.review(id); v.State != "ready" || !strings.Contains(v.Outcome, want) {
			t.Errorf("%s: %s, %q", what, v.State, v.Outcome)
		}
	}
	id := start()
	if v := a.review(id); v.State != "sending" || v.Destinations[0].Token != "" || v.Destinations[0].Label == "" {
		t.Errorf("a running call's view = %+v", v)
	}
	if state := a.agents.Stop(a.owner, "ag", id); state != "ready" {
		t.Errorf("stop answered %s", state)
	}
	within(t, "stop", cancelled)
	outcome("stop", id, "This was stopped")

	id = start()
	a.agents.Discard(a.owner, "ag", id)
	within(t, "discard", cancelled)
	if state, _ := a.agents.State(a.owner, "ag", id); state != "gone" {
		t.Errorf("after discard: %s", state)
	}

	a.agents.silence = 100 * time.Millisecond
	id = start()
	for range 6 {
		time.Sleep(40 * time.Millisecond)
		if state, _ := a.agents.State(a.owner, "ag", id); state != "sending" {
			t.Fatalf("a page that asks lost its call: %s", state)
		}
	}
	within(t, "silence", cancelled)
	outcome("silence", id, "Nobody was here for two minutes")
	a.agents.silence = time.Minute

	a.agents.silence = 2 * time.Second
	id = start()
	_ = a.ctx.SetPluginEnabled("ag", false)
	within(t, "switching the plugin off", cancelled)
	outcome("switching the plugin off", id, "This was stopped")
	a.enable()
	a.agents.silence = time.Minute

	a.set(map[string]string{"ai_plugin_custom_timeout": "1s"})
	id = start()
	within(t, "the timeout", cancelled)
	a.wait(id, "sending")
	outcome("the timeout", id, "did not answer within 1 seconds")
	a.set(map[string]string{"ai_plugin_custom_timeout": "1m"})

	id = start()
	a.agents.Close()
	within(t, "shutdown", cancelled)
	if len(a.ai.sent()) != 6 {
		t.Errorf("%d calls", len(a.ai.sent()))
	}
	if state := a.send(id, a.review(id).Destinations[0].Token); state != "ready" || !strings.Contains(a.review(id).Outcome, "about to restart") {
		t.Errorf("a send while shutting down: %s, %s", state, a.review(id).Outcome)
	}
}

func TestPluginAgentOneRunningCallPerAccount(t *testing.T) {
	a := newAgentTest(t)
	cancelled, release := a.blocked()
	first, second := a.prepare("text", nil), a.prepare("text", nil)
	a.start(first)
	if state := a.send(second, a.review(second).Destinations[0].Token); state != "ready" {
		t.Fatalf("second = %s", state)
	}
	v := a.review(second)
	if !v.StopOther || !strings.Contains(v.Outcome, "Another request of yours is still running: The Plugin, Ask") {
		t.Errorf("view = %+v", v)
	}
	if state := a.send(second, v.Destinations[0].Token); state != "sending" {
		t.Fatalf("second = %s", state)
	}
	within(t, "the second request", cancelled)
	if state, _ := a.agents.State(a.owner, "ag", first); state != "ready" {
		t.Errorf("first = %s", state)
	}
	release()
	if state := a.wait(second, "sending"); state != "answered" {
		t.Errorf("second = %s", state)
	}
}

func TestPluginAgentWhatChangedInBetween(t *testing.T) {
	change := map[string]struct {
		do         func(*agentTest)
		code, text string // "" where the window shows the text and offers it again
	}{
		"another model":   {func(a *agentTest) { a.set(map[string]string{"ai_plugin_custom_model": "bigger"}) }, "", "settings changed"},
		"another address": {func(a *agentTest) { a.set(map[string]string{"ai_custom_base_url": "http://127.0.0.1:10/v1"}) }, "", "settings changed"},
		"taken off offer": {func(a *agentTest) {
			a.set(map[string]string{"ai_plugin_provider": "openai", "ai_plugin_also_offer": ""})
		}, "", "settings changed"},
		"nothing left":   {func(a *agentTest) { a.set(map[string]string{"ai_plugin_custom_model": ""}) }, "", "since this was shown."},
		"plugin off":     {func(a *agentTest) { _ = a.ctx.SetPluginEnabled("ag", false) }, PluginAgentNotAvailable, "switched off"},
		"plugin updated": {func(a *agentTest) { _ = a.ctx.SetPluginEnabled("ag", false); a.enable() }, PluginAgentNotAvailable, "was updated"},
	}
	for name, c := range change {
		t.Run(name, func(t *testing.T) {
			a := newAgentTest(t)
			id := a.prepare("text", nil)
			token := a.review(id).Destinations[0].Token
			c.do(a)
			state, err := a.agents.Send(a.ctx.Logger(), a.owner, "ag", id, token)
			if c.code != "" {
				problem(t, err, c.code, c.text)
			} else if err != nil || state != "ready" || !strings.Contains(a.review(id).Outcome, c.text) {
				t.Errorf("%s, %v", state, err)
			}
			a.calls(0)
		})
	}
	t.Run("before a follow-up", func(t *testing.T) {
		a := newAgentTest(t)
		id := a.prepare("text", nil)
		a.approve(id)
		conversation := a.finish(id).Conversation
		a.set(map[string]string{"ai_plugin_provider": "openai", "ai_plugin_also_offer": ""})
		_, err := a.try(PluginAgentPrepare{Task: "text", Conversation: conversation})
		problem(t, err, PluginAgentExpired, "no longer kept")
	})
	t.Run("the plugin before done", func(t *testing.T) {
		a := newAgentTest(t)
		id := a.prepare("form", nil)
		a.ai.answer = func(int, *http.Request) (int, string) { return 200, `{"name":"Ann"}` }
		a.approve(id)
		_ = a.ctx.SetPluginEnabled("ag", false)
		if done := a.finish(id); !done.Gone || !strings.Contains(done.Message, "switched off") {
			t.Errorf("done = %+v", done)
		}
	})
}

func TestPluginAgentPrepareRefusals(t *testing.T) {
	a := newAgentTest(t)
	picture := PluginAgentUpload{Field: "f", Name: "a.png", Data: encodedJPEG(t, halfRedPicture(4, 3))}
	text := PluginAgentUpload{Name: "a.txt", Data: []byte("hello")}
	for name, c := range map[string]struct {
		in         PluginAgentPrepare
		code, text string
	}{
		"no such task":      {PluginAgentPrepare{Task: "nothing"}, PluginAgentNotAvailable, "Reload"},
		"mah.abort":         {PluginAgentPrepare{Task: "text", Params: map[string]any{"no": true}}, PluginAgentRefused, "Not like this."},
		"a Lua error":       {PluginAgentPrepare{Task: "text", Params: map[string]any{"broken": true}}, PluginAgentAuthorError, "The Plugin could not prepare this. The server's log says why."},
		"only blanks":       {PluginAgentPrepare{Task: "text", Params: map[string]any{"q": " \n\t"}}, PluginAgentRefused, "nothing to send"},
		"nothing to send":   {PluginAgentPrepare{Task: "text", Params: map[string]any{"q": ""}}, PluginAgentRefused, "nothing to send"},
		"no files taken":    {PluginAgentPrepare{Task: "form", Uploads: []PluginAgentUpload{text}}, PluginAgentRefused, "takes no files"},
		"too many files":    {PluginAgentPrepare{Task: "text", Uploads: []PluginAgentUpload{text, text, text, text}}, PluginAgentRefused, "at most 3 files, and there are 4"},
		"too much text":     {PluginAgentPrepare{Task: "text", Params: map[string]any{"q": strings.Repeat("ä", pluginAgentMaxTextRunes+1)}}, PluginAgentTooLarge, "200001 characters"},
		"a missing file":    {PluginAgentPrepare{Task: "text", Resources: []uint{999}}, PluginAgentRefused, "no such file"},
		"gone conversation": {PluginAgentPrepare{Task: "text", Conversation: "x"}, PluginAgentExpired, "no longer kept"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := a.try(c.in)
			problem(t, err, c.code, c.text)
		})
	}
	a.set(map[string]string{"ai_plugin_custom_input": "text", "ai_plugin_openai_input": "text"})
	_, err := a.try(PluginAgentPrepare{Task: "text", Uploads: []PluginAgentUpload{picture}})
	problem(t, err, PluginAgentRefused, "No model that is set up for plugins reads pictures")
	a.set(map[string]string{"ai_plugin_provider": "off"})
	_, err = a.try(PluginAgentPrepare{Task: "text"})
	problem(t, err, PluginAgentNotAvailable, "No AI is set up")
	a.calls(0)
}

func TestPluginAgentLimitsAreLogged(t *testing.T) {
	a := newAgentTest(t)
	now := time.Now()
	a.agents.store.now = func() time.Time { return now }
	a.agents.prepares, a.agents.sends = NewMRQLGenerationRateLimiter(2, time.Minute), NewMRQLGenerationRateLimiter(1, time.Minute)
	first, second := a.prepare("text", nil), a.prepare("text", nil)
	_, err := a.try(PluginAgentPrepare{Task: "text"})
	problem(t, err, PluginAgentLimited, "too many requests")
	a.approve(first)
	if state := a.send(second, a.review(second).Destinations[0].Token); state != "ready" || !strings.Contains(a.review(second).Outcome, "too many requests") {
		t.Errorf("a second send in the minute: %s", state)
	}
	var entries []models.LogEntry
	if err := a.ctx.db.Where("action = ?", models.LogActionPlugin).Order("id").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, e := range entries {
		told = append(told, e.Message+" "+string(e.Details))
	}
	all := strings.Join(told, "\n")
	for _, want := range []string{"requests per minute", "sends per minute", `"provider":"custom"`, `"promptTokens":12`, `"textBytes"`} {
		if !strings.Contains(all, want) {
			t.Errorf("the log lacks %s:\n%s", want, all)
		}
	}
	for _, secret := range []string{"Why?", "An answer.", "Answer."} {
		if strings.Contains(all, secret) {
			t.Errorf("the log holds %q:\n%s", secret, all)
		}
	}
}

func TestPluginAgentFilesOnTheWire(t *testing.T) {
	a := newAgentTest(t)
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n1 0 obj<</Type/Page>>endobj\ntrailer<<>>\n%%EOF\n")
	id, err := a.try(PluginAgentPrepare{Task: "text", Uploads: []PluginAgentUpload{
		{Name: `C:\dir\photo "x".png`, Data: encodedJPEG(t, halfRedPicture(4, 3))}, {Name: "a.pdf", Data: pdf.Bytes()}, {Name: "a.txt", Data: []byte("hello\nthere")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a.approve(id)
	sent := a.ai.sent()[0]
	for _, want := range []string{`File 1, a picture, \"photo \\\"x\\\".png\":`, `File 2, a PDF, \"a.pdf\":`, `File 3, a text, \"a.txt\":\nhello\nthere\n[`, base64.StdEncoding.EncodeToString(pdf.Bytes()), "data:image/"} {
		if !strings.Contains(sent, want) {
			t.Errorf("the call lacks %s:\n%.2000s", want, sent)
		}
	}
	if strings.Contains(sent, `"tools"`) {
		t.Error("the custom provider got a tool")
	}
	blank := wireMessage([]PluginAgentSegment{{Text: " "}, {File: &PluginAgentFile{Kind: PluginAgentImage}}, {Text: ""}})
	if len(blank.Parts) != 1 || blank.Parts[0].Type != "image" {
		t.Errorf("a blank text goes out, which Anthropic refuses: %+v", blank.Parts)
	}
	// A code that stands in the material is not used for the marker.
	r := &pluginAgentRequest{message: []pluginAgentPart{{text: "x"}}}
	if code := r.newCode(); len(code) != 10 {
		t.Errorf("code = %q", code)
	}
}

func TestPluginAgentUnderManyHands(t *testing.T) {
	a := newAgentTest(t)
	a.agents.sends = NewMRQLGenerationRateLimiter(1000, time.Minute)
	id := a.prepare("text", nil)
	token := a.review(id).Destinations[0].Token
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			switch i % 4 {
			case 0, 1:
				_, _ = a.agents.Send(a.ctx.Logger(), a.owner, "ag", id, token)
			case 2:
				a.agents.State(a.owner, "ag", id)
			case 3:
				_, _ = a.agents.Finish(context.Background(), a.owner, "ag", id, nil)
			}
		})
	}
	wg.Wait()
	a.wait(id, "sending")
	a.calls(1)
	results := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			done, err := a.agents.Finish(context.Background(), a.owner, "ag", id, nil)
			results <- fmt.Sprintf("%s %v", done.Result, err)
		})
	}
	wg.Wait()
	close(results)
	for r := range results {
		if r != `{"reply":"An answer."} <nil>` {
			t.Errorf("finish: %s", r)
		}
	}
}
