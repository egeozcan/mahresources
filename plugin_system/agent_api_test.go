package plugin_system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func enableAgentPlugin(t *testing.T, name, caps, init string) (*PluginManager, error) {
	t.Helper()
	dir := t.TempDir()
	writePlugin(t, dir, name, fmt.Sprintf("plugin = { name = %q, label = \"The Plugin\", version = \"1.0\", api_version = 1, capabilities = { %s } }\nfunction init()\n%s\nend\n", name, caps, init))
	pm, err := NewPluginManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pm.Close)
	w := &previewWriter{}
	pm.SetEntityQuerier(w)
	pm.SetEntityWriter(w)
	pm.SetMRQLExecutor(&mockMRQLExecutor{})
	approve(t, pm, name)
	return pm, pm.EnablePlugin(name)
}

// agentPlugin enables a plugin whose init is given.
func agentPlugin(t *testing.T, init string) *PluginManager {
	t.Helper()
	pm, err := enableAgentPlugin(t, "ag", `"agent", "db:read", "kv"`, init)
	if err != nil {
		t.Fatal(err)
	}
	return pm
}

// agentCall is a call of the task t as it is loaded now.
func agentCall(t *testing.T, pm *PluginManager) AgentCall {
	t.Helper()
	info, ok := pm.AgentTask("ag", "t")
	if !ok {
		t.Fatal("the task is not there")
	}
	return AgentCall{Plugin: "ag", Task: "t", Generation: info.Generation}
}

func TestAgentTaskRegistration(t *testing.T) {
	const functions = `prepare = function() return { instructions = "i", content = "c" } end`
	pm := agentPlugin(t, `mah.agent.task({ id = "t", label = " Read a card ", purpose = "Fills in the form.", files = { accept = { "pdf", "image", "pdf" }, max = 3 }, `+functions+` })
		mah.agent.task({ id = "plain", label = "Ask", `+functions+` })
		mah.agent.task({ id = "picture", label = "Look", files = {}, `+functions+` })`)
	info, ok := pm.AgentTask("ag", "t")
	if !ok || info.Label != "Read a card" || info.Purpose != "Fills in the form." || !reflect.DeepEqual(info.Accept, []string{"pdf", "image"}) || info.MaxFiles != 3 || !info.HasDBRead || info.Generation == 0 {
		t.Errorf("info = %+v, %v", info, ok)
	}
	if info, _ := pm.AgentTask("ag", "plain"); info.MaxFiles != 0 || len(info.Accept) != 0 {
		t.Errorf("a task without files takes some: %+v", info)
	}
	if info, _ := pm.AgentTask("ag", "picture"); info.MaxFiles != 1 || !reflect.DeepEqual(info.Accept, []string{"image"}) {
		t.Errorf("the defaults of files are one picture, not %+v", info)
	}
	if pm.PluginLabel("ag") != "The Plugin" || pm.PluginLabel("nobody") != "" {
		t.Errorf("label = %q", pm.PluginLabel("ag"))
	}
	if !pm.agentTaskRegistered("ag", "t") || pm.agentTaskRegistered("ag", "other") {
		t.Error("agentTaskRegistered is wrong")
	}
	if err := pm.DisablePlugin("ag"); err != nil {
		t.Fatal(err)
	}
	if _, ok := pm.AgentTask("ag", "t"); ok || pm.agentTaskRegistered("ag", "t") {
		t.Error("the task outlived its plugin")
	}
	call := AgentCall{Plugin: "ag", Task: "t", Generation: info.Generation}
	if _, err := pm.PrepareAgentTask(context.Background(), call); !errors.Is(err, ErrAgentTaskGone) {
		t.Errorf("prepare of a disabled plugin: %v", err)
	}
	if err := pm.EnablePlugin("ag"); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() error{
		"prepare": func() error { _, err := pm.PrepareAgentTask(context.Background(), call); return err },
		"done":    func() error { _, err := pm.FinishAgentTask(context.Background(), call); return err },
	} {
		if err := run(); !errors.Is(err, ErrAgentTaskGone) {
			t.Errorf("%s of the load before: %v", name, err)
		}
	}
}

func TestAgentTaskRegistrationErrors(t *testing.T) {
	for _, c := range []struct{ task, want string }{
		{`{ label = "L", prepare = f }`, "needs an id"},
		{`{ id = "Big", label = "L", prepare = f }`, "needs an id"},
		{`{ id = "` + strings.Repeat("a", 51) + `", label = "L", prepare = f }`, "needs an id"},
		{`{ id = "t", prepare = f }`, "needs label"},
		{`{ id = "t", label = "  ", prepare = f }`, "non-empty label"},
		{`{ id = "t", label = 5, prepare = f }`, "must be a string"},
		{`{ id = "t", label = "L" }`, "needs prepare to be a function"},
		{`{ id = "t", label = "L", prepare = f, done = "x" }`, "needs done to be a function"},
		{`{ id = "t", label = "L", prepare = f, prompt = "x" }`, `"prompt", which is not one of`},
		{`{ id = "t", label = "L", prepare = f, files = 1 }`, "must be a table"},
		{`{ id = "t", label = "L", prepare = f, files = { accept = "image" } }`, "must be a list"},
		{`{ id = "t", label = "L", prepare = f, files = { accept = { "video" } } }`, `"video", which is not one of image, pdf, text`},
		{`{ id = "t", label = "L", prepare = f, files = { accept = {} } }`, "must be a list"},
		{`{ id = "t", label = "L", prepare = f, files = { max = 11 } }`, "from 1 to 10"},
		{`{ id = "t", label = "L", prepare = f, files = { maximum = 1 } }`, `"maximum", which is not one of`},
		{`{ id = "twice", label = "L", prepare = f }`, "duplicate agent task"},
	} {
		_, err := enableAgentPlugin(t, "ag", `"agent"`, `local f = function() end
			mah.agent.task({ id = "twice", label = "L", prepare = f })
			mah.agent.task(`+c.task+`)`)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.task, err, c.want)
		}
	}
}

func TestAgentPrepareGetsAndGives(t *testing.T) {
	pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", files = { accept = { "image", "text" }, max = 4 }, prepare = function(ctx)
		return {
			instructions = " Read it. ",
			content = { "Seen: " .. mah.json.encode(ctx), "", 7, { attached = true }, { file = 2 }, { resource = 12 }, { text = "from the web", name = "page" } },
			reply = { type = "object", required = mah.json.array({}), properties = { name = { type = "string" } } },
			state = { list = mah.json.array({}), n = 3 },
		}
	end })`)
	call := agentCall(t, pm)
	call.Params = map[string]any{"note": "hi", "tags[]": []any{}}
	call.Files = []AgentFile{{Field: "card", Name: "a.jpg", Kind: "image", Size: 10, Width: 4, Height: 3}, {Name: "b.txt", Kind: "text", Size: 5, Text: "hello"}}
	call.Resources = []AgentResource{{ID: 12, Name: "Photo", ContentType: "image/png"}}
	call.Entity = &AgentEntity{Type: "resource", ID: 12}
	call.Principal = map[string]any{"username": "ann"}
	got, err := pm.PrepareAgentTask(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	var seen map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(got.Parts[0].Text, "Seen: ")), &seen); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"params": map[string]any{"note": "hi", "tags[]": []any{}}, "principal": map[string]any{"username": "ann"},
		"entity": map[string]any{"type": "resource", "id": 12.0},
		"files": []any{
			map[string]any{"field": "card", "name": "a.jpg", "kind": "image", "size": 10.0, "width": 4.0, "height": 3.0},
			map[string]any{"field": "", "name": "b.txt", "kind": "text", "size": 5.0, "text": "hello"},
		},
		"resources": []any{map[string]any{"id": 12.0, "name": "Photo", "content_type": "image/png"}},
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("ctx = %v\nwant  %v", seen, want)
	}
	if parts := got.Parts[1:]; !reflect.DeepEqual(parts, []AgentPart{{Kind: "text"}, {Kind: "text", Text: "7"}, {Kind: "attached"}, {Kind: "file", File: 2}, {Kind: "resource", Resource: 12}, {Kind: "material", Text: "from the web", Name: "page"}}) {
		t.Errorf("parts = %+v", parts)
	}
	if got.Instructions != "Read it." || string(got.Schema) != `{"properties":{"name":{"type":"string"}},"required":[],"type":"object"}` {
		t.Errorf("instructions %q, schema %s", got.Instructions, got.Schema)
	}
	if raw, _ := json.Marshal(got.State); string(raw) != `{"list":[],"n":3}` {
		t.Errorf("state = %s", raw)
	}
}

func TestAgentFollowUpAndDone(t *testing.T) {
	pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", prepare = function(ctx)
			if ctx.previous then return { content = mah.json.encode({ previous = ctx.previous, state = ctx.state }) } end
			return { instructions = "i", content = "c" }
		end, done = function(ctx)
			if ctx.state then return { ask = { content = { "more" }, state = { round = 2 } } } end
			return { fields = ctx.reply, conversation = ctx.conversation }
		end })
		mah.agent.task({ id = "short", label = "L", prepare = function() end })`)
	call := agentCall(t, pm)
	call.FollowUp, call.Previous, call.State = true, map[string]any{"items": []any{}}, map[string]any{"round": 1}
	got, err := pm.PrepareAgentTask(context.Background(), call)
	if err != nil || got.Parts[0].Text != `{"previous":{"items":[]},"state":{"round":1}}` || got.Instructions != "" || got.Schema != nil {
		t.Errorf("follow-up = %+v, %v", got, err)
	}
	done := agentCall(t, pm)
	done.Reply, done.Conversation = map[string]any{"name": "Ann", "phone": nil}, "c1"
	outcome, err := pm.FinishAgentTask(context.Background(), done)
	if err != nil || outcome.Ask != nil || !reflect.DeepEqual(outcome.Result, map[string]any{"fields": map[string]any{"name": "Ann"}, "conversation": "c1"}) {
		t.Errorf("done = %+v, %v", outcome, err)
	}
	done.State = map[string]any{"x": 1}
	if outcome, err = pm.FinishAgentTask(context.Background(), done); err != nil || outcome.Ask == nil || outcome.Ask.Parts[0].Text != "more" {
		t.Errorf("done that asks = %+v, %v", outcome, err)
	}
	done.Task = "short"
	if outcome, err = pm.FinishAgentTask(context.Background(), done); err != nil || !reflect.DeepEqual(outcome.Result, map[string]any{"reply": done.Reply}) {
		t.Errorf("a task without done = %+v, %v", outcome, err)
	}
}

func TestAgentTaskMistakes(t *testing.T) {
	const good = `instructions = "i", content = "c"`
	for _, c := range []struct {
		followUp bool
		returns  string
		want     string
	}{
		{false, `"text"`, "it must return a table"},
		{false, `nil`, "it must return a table"},
		{false, `{ content = "c" }`, "needs instructions"},
		{false, `{ instructions = ("x"):rep(8001), content = "c" }`, "8001 characters; at most 8000"},
		{false, `{ instructions = "i" }`, "content must be"},
		{false, `{ ` + good + `, model = "x" }`, `"model", which is not one of`},
		{false, `{ instructions = "i", content = { attached = true } }`, "without gaps"},
		{false, `{ instructions = "i", content = { "a", nil, "b" } }`, "without gaps"},
		{false, `{ instructions = "i", content = { { file = 1 } } }`, "part 1 of content: there is no file 1; 0 were attached"},
		{false, `{ instructions = "i", content = { { fiel = 1 } } }`, "a part is a string"},
		{false, `{ instructions = "i", content = { { text = "x" } } }`, "needs a name"},
		{false, `{ instructions = "i", content = { { text = "x", name = "n", file = 1 } } }`, `"file", which is not one of`},
		{false, `{ ` + good + `, reply = { type = "array", items = { type = "string" } } }`, `type = "object" at its root`},
		{false, `{ ` + good + `, reply = { properties = { a = { type = "string" } } } }`, `type = "object" at its root`},
		{false, `{ ` + good + `, reply = { type = "object", required = {} } }`, "an empty list is mah.json.array"},
		{false, `{ ` + good + `, reply = { type = "object", properties = { a = { ["$ref"] = "https://example.invalid/s.json" } } } }`, "not a JSON Schema that can be used"},
		{false, `{ ` + good + `, reply = { type = "object", description = ("x"):rep(25000) } }`, "at most 24 KB"},
		{false, `{ ` + good + `, state = "x" }`, "state must be a table"},
		{false, `{ ` + good + `, state = { ("x"):rep(66000) } }`, "at most 64 KB"},
		{true, `{ instructions = "i", content = "c" }`, "keeps the instructions"},
		{true, `{ reply = {}, content = "c" }`, "keeps the instructions"},
	} {
		pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", prepare = function() return `+c.returns+` end })`)
		call := agentCall(t, pm)
		call.FollowUp = c.followUp
		_, err := pm.PrepareAgentTask(context.Background(), call)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `agent task "t" of "ag": prepare failed`) {
			t.Errorf("%s: %v, want %q", c.returns, err, c.want)
		}
	}
	for returns, want := range map[string]string{
		`nil`:                                "it must return a table",
		`{ ask = "x" }`:                      "ask must be a table",
		`{ ask = { content = "c" }, x = 1 }`: `"x", which is not one of ask`,
		`{ ask = { content = "c", reply = {} } }`: "keeps the instructions",
	} {
		pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", prepare = function() end, done = function() return `+returns+` end })`)
		if _, err := pm.FinishAgentTask(context.Background(), agentCall(t, pm)); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "done failed") {
			t.Errorf("done %s: %v, want %q", returns, err, want)
		}
	}
}

func TestAgentTaskAbortIsASentenceForThePerson(t *testing.T) {
	pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", prepare = function() mah.abort("Add a photo first.") end, done = function() mah.abort("No.") end })`)
	var refusal *AgentRefusal
	if _, err := pm.PrepareAgentTask(context.Background(), agentCall(t, pm)); !errors.As(err, &refusal) || refusal.Message != "Add a photo first." {
		t.Errorf("prepare: %v", err)
	}
	if _, err := pm.FinishAgentTask(context.Background(), agentCall(t, pm)); !errors.As(err, &refusal) || refusal.Message != "No." {
		t.Errorf("done: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pm.PrepareAgentTask(ctx, agentCall(t, pm)); !errors.Is(err, context.Canceled) {
		t.Errorf("a page that went away: %v", err)
	}
}

type fixedProviders AgentStatus

func (p fixedProviders) AgentStatus() AgentStatus { return AgentStatus(p) }

func TestAgentStatusIsForThePersonWhoAsks(t *testing.T) {
	pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", prepare = function() return { instructions = "i", content = mah.json.encode(mah.agent.status()) } end })`)
	status := func(ctx context.Context) string {
		got, err := pm.PrepareAgentTask(ctx, agentCall(t, pm))
		if err != nil {
			t.Fatal(err)
		}
		return got.Parts[0].Text
	}
	person, guest, plain := WithAgentApproval(context.Background(), ""), WithAgentApproval(context.Background(), AgentNotAllowed), WithAgentApproval(context.Background(), AgentPlainHTTP)
	no := func(reason string) string {
		return `{"available":false,"images":false,"pdf":false,"reason":"` + reason + `"}`
	}
	if got := status(person); got != no("off") {
		t.Errorf("nothing wired: %s", got)
	}
	pm.SetAgentProviders(fixedProviders{Reason: "not_configured"})
	if got := status(plain); got != no("not_configured") {
		t.Errorf("no key: %s", got)
	}
	pm.SetAgentProviders(fixedProviders{Available: true, Provider: "openai", Model: "m", Images: true})
	for name, c := range map[string]struct {
		ctx  context.Context
		want string
	}{
		"a person": {person, `{"available":true,"images":true,"model":"m","pdf":false,"provider":"openai"}`},
		"a guest":  {guest, no("not_allowed")}, "plain http": {plain, no("plain_http")}, "a job": {context.Background(), no("not_allowed")},
	} {
		if got := status(c.ctx); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// Drift guard, as for model previews: every function a plugin with every capability
// has is on the list of an agent task or refused in one.
func TestAgentTaskEveryLiveFunctionIsAllowedOrRefused(t *testing.T) {
	L, live := everyMahFunction(t)
	for _, list := range []map[string]bool{agentTaskAllowed, agentTaskRefused} {
		for name := range list {
			if live[name] == nil {
				t.Errorf("a list names %q, which no longer exists", name)
			}
		}
	}
	L.SetContext(context.WithValue(context.Background(), agentTaskKey{}, true))
	defer L.RemoveContext()
	var refused []string
	for name, fn := range live {
		if mayCallInAgentTask(name) {
			continue
		}
		refused = append(refused, name)
		err := L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true})
		if err == nil || !strings.Contains(err.Error(), "mah."+name+" is not available in an agent task") {
			t.Errorf("mah.%s is neither allowed nor refused in an agent task (err = %v)", name, err)
		}
	}
	for _, name := range []string{"db.create_note", "db.transaction", "http.get", "start_job", "page", "agent.task", "download.submit", "commands.run", "kv.nothing"} {
		if live[name] != nil && !slices.Contains(refused, name) {
			t.Errorf("mah.%s should be refused", name)
		}
	}
}

func TestAgentTaskReadsAndUsesItsOwnStore(t *testing.T) {
	pm := agentPlugin(t, `mah.agent.task({ id = "t", label = "L", prepare = function()
		mah.kv.set("k", "v")
		mah.log("info", "in a task")
		mah.db.mrql_query("type = note", {})
		local made = pcall(function() mah.db.create_note({ name = "x" }) end)
		return { instructions = "i", content = { mah.db.get_group(1).name, tostring(mah.kv.get("k")), tostring(made) } }
	end })`)
	pm.SetKVStore(newMockKVStore())
	got, err := pm.PrepareAgentTask(context.Background(), agentCall(t, pm))
	if err != nil {
		t.Fatal(err)
	}
	if got.Parts[1].Text != "v" || got.Parts[2].Text != "false" {
		t.Errorf("parts = %+v", got.Parts)
	}
}

func TestAgentValuesFit(t *testing.T) {
	list := func(n int) []any { return make([]any, n) }
	for name, c := range map[string]struct {
		value any
		fits  bool
	}{
		"nothing": {nil, true}, "a long text": {strings.Repeat("x", 1<<20), true},
		"a long list": {list(agentMaxValues - 1), true}, "a longer one": {list(agentMaxValues), false},
		"many small ones": {map[string]any{"x": []any{list(agentMaxValues / 2), list(agentMaxValues / 2)}}, false},
	} {
		if AgentValuesFit(c.value) != c.fits {
			t.Errorf("%s: want %v", name, c.fits)
		}
	}
}
