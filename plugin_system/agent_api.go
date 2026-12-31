package plugin_system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// mah.agent: a plugin describes a request to an AI, and a person sends it
// (docs/plans/2026-12-30-plugin-agent.md). This file registers the tasks and runs
// their Lua. Nothing in this package calls a provider: PrepareAgentTask answers a
// description, and FinishAgentTask takes an answer that is there.

const (
	agentMaxInstructions = 8000 // characters
	agentMaxSchemaBytes  = 24 << 10
	agentMaxStateBytes   = 64 << 10
	agentMaxValues       = 10000 // in params or a reply
	agentMaxFiles        = 10
	agentMaxLabelRunes   = 120
	agentMaxPurposeRunes = 500
	agentMaxAbortRunes   = 500
	agentPrepareTimeout  = defaultAPITimeout
)

var validAgentTaskID = regexp.MustCompile(`^[a-z0-9_-]{1,50}$`)

// agentFileKinds are the values of files.accept.
var agentFileKinds = []string{"image", "pdf", "text"}

// AgentRouteNames are the paths under /v1/plugins/{name}/agent/ that belong to the
// host. A plugin's own endpoint of the same path is never reached.
var AgentRouteNames = []string{"prepare", "review", "send", "state", "stop", "finish", "discard"}

// agentTask is one registered task.
type agentTask struct {
	id, label, purpose string
	accept             []string
	maxFiles           int
	hasDBRead          bool
	prepare, done      *lua.LFunction
	state              *lua.LState
}

// AgentTaskInfo is what the host knows of a task. Generation names the load of the
// plugin it belongs to, so that a request outlives neither an update nor a disable.
type AgentTaskInfo struct {
	Plugin, ID, Label, Purpose string
	Accept                     []string
	MaxFiles                   int
	Generation                 uint64
	HasDBRead                  bool
}

// AgentFile is an uploaded file as the plugin sees it: never the bytes of a picture
// or a PDF.
type AgentFile struct {
	Field, Name, Kind string
	Size              int64
	Width, Height     int
	Text              string
}

type AgentResource struct {
	ID                uint
	Name, ContentType string
}

type AgentEntity struct {
	Type string
	ID   uint
}

// AgentCall is one run of a task's Lua. FollowUp, Previous and State belong to a
// message after the first; Reply and Conversation to done.
type AgentCall struct {
	Plugin, Task string
	Generation   uint64
	Params       map[string]any
	Files        []AgentFile
	Resources    []AgentResource
	Entity       *AgentEntity
	Principal    map[string]any
	Conversation string
	FollowUp     bool
	Previous     any
	State        any
	Reply        any
}

// AgentPart is one part of a message. Kind is text (the plugin's words), material
// (text from elsewhere, with a name), attached, file (File counts from 1) or resource.
type AgentPart struct {
	Kind, Text, Name string
	File             int
	Resource         uint
}

type AgentRequest struct {
	Instructions string
	Parts        []AgentPart
	Schema       json.RawMessage
	State        any
}

// AgentOutcome is what done returned: a result for the page, or one more message.
type AgentOutcome struct {
	Result any
	Ask    *AgentRequest
}

// ErrAgentTaskGone means that the plugin was switched off or loaded anew.
var ErrAgentTaskGone = errors.New("the agent task is no longer there")

// AgentRefusal is mah.abort in a task: a sentence for the person.
type AgentRefusal struct{ Message string }

func (r *AgentRefusal) Error() string { return r.Message }

// AgentStatus says whether an AI is set up for plugins. Reason is off or
// not_configured where Available is false.
type AgentStatus struct {
	Available               bool
	Reason, Provider, Model string
	Images, PDF             bool
}

type AgentProviders interface{ AgentStatus() AgentStatus }

// SetAgentProviders wires what mah.agent.status answers from.
func (pm *PluginManager) SetAgentProviders(p AgentProviders) {
	pm.agentProviders.Store(&p)
}

// AgentStatus is what the providers say, whoever asks.
func (pm *PluginManager) AgentStatus() AgentStatus {
	if p, ok := pm.agentProviders.Load().(*AgentProviders); ok {
		return (*p).AgentStatus()
	}
	return AgentStatus{Reason: "off"}
}

// Why the person whose request is served could not approve a request to an AI.
const (
	AgentNotAllowed = "not_allowed"
	AgentPlainHTTP  = "plain_http"
)

type agentApprovalKey struct{}

// WithAgentApproval marks a request with whether its person could approve a request
// to an AI: "" for yes, or one of the reasons. Work without the mark, such as a hook
// or a job, has nobody who could.
func WithAgentApproval(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, agentApprovalKey{}, reason)
}

func agentStatusFor(ctx context.Context, providers AgentStatus) AgentStatus {
	reason, marked := ctx.Value(agentApprovalKey{}).(string)
	switch {
	case !marked || reason == AgentNotAllowed:
		return AgentStatus{Reason: AgentNotAllowed}
	case !providers.Available:
		return AgentStatus{Reason: providers.Reason}
	case reason != "":
		return AgentStatus{Reason: reason}
	}
	return providers
}

// While a task's Lua runs, the plugin may read, compute, fetch and use its own
// store, and may not change the library: what a photo dictated is not kept before
// somebody saw it. guardMahTable refuses what is not listed.

type agentTaskKey struct{}

func isAgentTask(ctx context.Context) bool { return ctx.Value(agentTaskKey{}) != nil }

// agentTaskAllowed is what a model preview may do and this.
var agentTaskAllowed = map[string]bool{
	"abort": true, "agent.status": true, "db.mrql_query": true,
	"http.get_sync": true, "http.post_sync": true,
	"kv.get": true, "kv.set": true, "kv.compare_and_set": true, "kv.delete": true, "kv.list": true,
}

// agentTaskRefused is what a model preview may do and a task may not.
var agentTaskRefused = map[string]bool{"doc": true}

func mayCallInAgentTask(name string) bool {
	return agentTaskAllowed[name] || modelPreviewAllowed[name] && !agentTaskRefused[name]
}

func agentTaskRefusal(name string) string {
	if strings.HasPrefix(name, "db.") {
		return fmt.Sprintf("mah.%s is not available in an agent task: return the result to your page and save it from your own endpoint", name)
	}
	return fmt.Sprintf("mah.%s is not available in an agent task", name)
}

func (pm *PluginManager) registerAgentModule(L *lua.LState, mahMod *lua.LTable, pluginNamePtr *string, hasDBRead bool) {
	agent := L.NewTable()
	agent.RawSetString("task", L.NewFunction(func(L *lua.LState) int {
		task, err := parseAgentTask(L.CheckTable(1))
		if err != nil {
			L.ArgError(1, err.Error())
			return 0
		}
		task.state, task.hasDBRead = mainState(L), hasDBRead
		name := *pluginNamePtr
		pm.mu.Lock()
		if !pm.stateMayRegisterLocked(L) {
			pm.mu.Unlock()
			return 0
		}
		if slices.ContainsFunc(pm.agentTasks[name], func(t *agentTask) bool { return t.id == task.id && t.state == task.state }) {
			pm.mu.Unlock()
			L.ArgError(1, fmt.Sprintf("duplicate agent task id %q", task.id))
			return 0
		}
		pm.agentTasks[name] = append(pm.agentTasks[name], task)
		pm.mu.Unlock()
		return 0
	}))
	agent.RawSetString("status", L.NewFunction(func(L *lua.LState) int {
		status := agentStatusFor(pm.luaContext(L), pm.AgentStatus())
		answer := map[string]any{"available": status.Available, "images": status.Images, "pdf": status.PDF}
		if status.Available {
			answer["provider"], answer["model"] = status.Provider, status.Model
		} else {
			answer["reason"] = status.Reason
		}
		L.Push(goToLuaTable(L, answer))
		return 1
	}))
	mahMod.RawSetString("agent", agent)
}

// unregisterAgentTasksLocked drops the tasks of one VM. pm.mu must be held.
func (pm *PluginManager) unregisterAgentTasksLocked(name string, state *lua.LState) {
	pm.agentTasks[name] = slices.DeleteFunc(pm.agentTasks[name], func(t *agentTask) bool { return t.state == state })
	if len(pm.agentTasks[name]) == 0 {
		delete(pm.agentTasks, name)
	}
}

func agentKeys(tbl *lua.LTable, what string, known ...string) error {
	var err error
	tbl.ForEach(func(k, _ lua.LValue) {
		if name, ok := k.(lua.LString); err == nil && (!ok || !slices.Contains(known, string(name))) {
			err = fmt.Errorf("%s has %q, which is not one of %s", what, k.String(), strings.Join(known, ", "))
		}
	})
	return err
}

func agentText(tbl *lua.LTable, what, key string, most int, required bool) (string, error) {
	switch v := tbl.RawGetString(key).(type) {
	case lua.LString:
		text := strings.TrimSpace(string(v))
		if text == "" && required {
			return "", fmt.Errorf("%s needs a non-empty %s", what, key)
		}
		if n := utf8.RuneCountInString(text); n > most {
			return "", fmt.Errorf("the %s of %s has %d characters; at most %d are allowed", key, what, n, most)
		}
		return text, nil
	case *lua.LNilType:
		if required {
			return "", fmt.Errorf("%s needs %s, a string", what, key)
		}
		return "", nil
	default:
		return "", fmt.Errorf("the %s of %s must be a string, not a %s", key, what, v.Type())
	}
}

func agentFunction(tbl *lua.LTable, key string, required bool) (*lua.LFunction, error) {
	switch v := tbl.RawGetString(key).(type) {
	case *lua.LFunction:
		return v, nil
	case *lua.LNilType:
		if !required {
			return nil, nil
		}
	}
	return nil, fmt.Errorf("an agent task needs %s to be a function", key)
}

func parseAgentTask(tbl *lua.LTable) (*agentTask, error) {
	if err := agentKeys(tbl, "an agent task", "id", "label", "purpose", "files", "prepare", "done"); err != nil {
		return nil, err
	}
	task := &agentTask{}
	id, ok := tbl.RawGetString("id").(lua.LString)
	if !ok || !validAgentTaskID.MatchString(string(id)) {
		return nil, fmt.Errorf("an agent task needs an id of a-z, 0-9, _ and -, at most 50 characters")
	}
	task.id = string(id)
	var err error
	what := fmt.Sprintf("agent task %q", task.id)
	if task.label, err = agentText(tbl, what, "label", agentMaxLabelRunes, true); err != nil {
		return nil, err
	}
	if task.purpose, err = agentText(tbl, what, "purpose", agentMaxPurposeRunes, false); err != nil {
		return nil, err
	}
	if task.prepare, err = agentFunction(tbl, "prepare", true); err != nil {
		return nil, err
	}
	if task.done, err = agentFunction(tbl, "done", false); err != nil {
		return nil, err
	}
	switch files := tbl.RawGetString("files").(type) {
	case *lua.LNilType:
	case *lua.LTable:
		if err := task.parseFiles(files, what); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("files of %s must be a table such as { accept = { \"image\" }, max = 1 }", what)
	}
	return task, nil
}

func (t *agentTask) parseFiles(files *lua.LTable, what string) error {
	if err := agentKeys(files, "files of "+what, "accept", "max"); err != nil {
		return err
	}
	t.accept, t.maxFiles = []string{"image"}, 1
	switch accept := files.RawGetString("accept").(type) {
	case *lua.LNilType:
	case *lua.LTable:
		t.accept = nil
		for i := 1; i <= accept.Len(); i++ {
			kind := accept.RawGetInt(i).String()
			if !slices.Contains(agentFileKinds, kind) {
				return fmt.Errorf("files.accept of %s has %q, which is not one of %s", what, kind, strings.Join(agentFileKinds, ", "))
			}
			if !slices.Contains(t.accept, kind) {
				t.accept = append(t.accept, kind)
			}
		}
		if len(t.accept) == 0 {
			return fmt.Errorf("files.accept of %s must be a list of %s", what, strings.Join(agentFileKinds, ", "))
		}
	default:
		return fmt.Errorf("files.accept of %s must be a list of %s", what, strings.Join(agentFileKinds, ", "))
	}
	switch most := files.RawGetString("max").(type) {
	case *lua.LNilType:
	case lua.LNumber:
		if float64(most) != math.Trunc(float64(most)) || most < 1 || most > agentMaxFiles {
			return fmt.Errorf("files.max of %s must be a whole number from 1 to %d", what, agentMaxFiles)
		}
		t.maxFiles = int(most)
	default:
		return fmt.Errorf("files.max of %s must be a whole number from 1 to %d", what, agentMaxFiles)
	}
	return nil
}

// agentTaskRegistered reports whether a plugin registered a task, also while it is
// still loading.
func (pm *PluginManager) agentTaskRegistered(plugin, id string) bool {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return slices.ContainsFunc(pm.agentTasks[plugin], func(t *agentTask) bool { return t.id == id })
}

// findAgentTask answers a task of a plugin that has finished loading.
func (pm *PluginManager) findAgentTask(plugin, id string) (*agentTask, uint64) {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	at := slices.IndexFunc(pm.plugins, func(info PluginInfo) bool { return info.Name == plugin })
	if at < 0 {
		return nil, 0
	}
	generation := pm.plugins[at].Generation
	for _, task := range pm.agentTasks[plugin] {
		if task.id == id && pm.generations[task.state] == generation {
			return task, generation
		}
	}
	return nil, 0
}

// AgentTask answers a task of a running plugin.
func (pm *PluginManager) AgentTask(plugin, id string) (AgentTaskInfo, bool) {
	task, generation := pm.findAgentTask(plugin, id)
	if task == nil {
		return AgentTaskInfo{}, false
	}
	return AgentTaskInfo{
		Plugin: plugin, ID: task.id, Label: task.label, Purpose: task.purpose,
		Accept: slices.Clone(task.accept), MaxFiles: task.maxFiles, Generation: generation, HasDBRead: task.hasDBRead,
	}, true
}

// PluginLabel is the name a running plugin goes by with people, or "".
func (pm *PluginManager) PluginLabel(name string) string {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	for _, info := range pm.plugins {
		if info.Name == name {
			return info.Label
		}
	}
	return ""
}

// PrepareAgentTask runs a task's prepare as the person whose request ctx is, and
// answers the message it describes. A follow-up has neither instructions nor schema.
func (pm *PluginManager) PrepareAgentTask(ctx context.Context, call AgentCall) (*AgentRequest, error) {
	var request *AgentRequest
	err := pm.runAgentTask(ctx, call, "prepare", func(task *agentTask) *lua.LFunction { return task.prepare }, func(value lua.LValue) (err error) {
		tbl, ok := value.(*lua.LTable)
		if !ok {
			return fmt.Errorf("prepare returned a %s; it must return a table with content", value.Type())
		}
		request, err = parseAgentRequest(tbl, "prepare", call.FollowUp, len(call.Files))
		return err
	})
	return request, err
}

// FinishAgentTask runs a task's done on an answer. A task without one hands the
// answer to the page as reply.
func (pm *PluginManager) FinishAgentTask(ctx context.Context, call AgentCall) (*AgentOutcome, error) {
	outcome := &AgentOutcome{}
	if task, generation := pm.findAgentTask(call.Plugin, call.Task); task == nil || generation != call.Generation {
		return nil, ErrAgentTaskGone
	} else if task.done == nil {
		outcome.Result = map[string]any{"reply": call.Reply}
		return outcome, nil
	}
	err := pm.runAgentTask(ctx, call, "done", func(task *agentTask) *lua.LFunction { return task.done }, func(value lua.LValue) error {
		tbl, ok := value.(*lua.LTable)
		if !ok {
			return fmt.Errorf("done returned a %s; it must return a table for the page", value.Type())
		}
		ask := tbl.RawGetString("ask")
		if ask == lua.LNil {
			var err error
			if outcome.Result, err = luaValueToGoForJson(tbl); err != nil {
				return fmt.Errorf("what done returned cannot be sent to the page: %w", err)
			}
			return nil
		}
		asked, ok := ask.(*lua.LTable)
		if !ok {
			return errors.New("ask must be a table with content and, if needed, state")
		}
		if err := agentKeys(tbl, "what done returned", "ask"); err != nil {
			return err
		}
		var err error
		outcome.Ask, err = parseAgentRequest(asked, "ask", true, len(call.Files))
		return err
	})
	if err != nil {
		return nil, err
	}
	return outcome, nil
}

// runAgentTask calls one function of a task under the plugin's lock and hands what it
// returned to read, which must not keep anything of Lua's.
func (pm *PluginManager) runAgentTask(ctx context.Context, call AgentCall, stage string, pick func(*agentTask) *lua.LFunction, read func(lua.LValue) error) error {
	if pm.closed.Load() {
		return ErrAgentTaskGone
	}
	task, generation := pm.findAgentTask(call.Plugin, call.Task)
	if task == nil || generation != call.Generation {
		return ErrAgentTaskGone
	}
	L := task.state
	mu, err := pm.LockVMWithContext(ctx, L)
	if err != nil {
		return err
	}
	if mu == nil {
		return ErrAgentTaskGone
	}
	defer mu.Unlock()

	timeoutCtx, cancel := context.WithTimeout(context.WithValue(vmParentContext(ctx), agentTaskKey{}, true), agentPrepareTimeout)
	defer cancel()
	L.SetContext(timeoutCtx)
	defer L.RemoveContext()
	top := L.GetTop()
	defer L.SetTop(top)
	err = L.CallByParam(lua.P{Fn: pick(task), NRet: 1, Protect: true}, agentCallTable(L, call, stage))
	if err == nil {
		err = read(L.Get(-1))
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if abort, reason := parseAbortError(err); abort {
		if runes := []rune(reason); len(runes) > agentMaxAbortRunes {
			reason = string(runes[:agentMaxAbortRunes]) + "…"
		}
		return &AgentRefusal{Message: pm.RedactPluginSecrets(call.Plugin, reason)}
	}
	if timeoutCtx.Err() != nil {
		err = fmt.Errorf("it took longer than %v", agentPrepareTimeout)
	}
	message := pm.RedactPluginSecrets(call.Plugin, err.Error())
	log.Printf("[plugin] warning: agent task %q of %q: %s failed: %s", call.Task, call.Plugin, stage, message)
	return fmt.Errorf("agent task %q of %q: %s failed: %s", call.Task, call.Plugin, stage, message)
}

// AgentValuesFit says whether a decoded JSON value may be handed to a task. A text is
// one value whatever its length, but each list and object becomes a Lua table of some
// kilobytes, however little JSON it was.
func AgentValuesFit(v any) bool {
	left := agentMaxValues
	var count func(any)
	count = func(v any) {
		if left--; left < 0 {
			return
		}
		switch val := v.(type) {
		case map[string]any:
			for _, item := range val {
				count(item)
			}
		case []any:
			for _, item := range val {
				count(item)
			}
		}
	}
	count(v)
	return left >= 0
}

// forLua is a copy of a JSON-like value whose lists stay lists when the plugin hands
// them on, also empty ones.
func forLua(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return DecodeJSONForLua(raw)
}

func agentCallTable(L *lua.LState, call AgentCall, stage string) *lua.LTable {
	files := make(JSONArray, 0, len(call.Files))
	for _, f := range call.Files {
		file := map[string]any{"field": f.Field, "name": f.Name, "kind": f.Kind, "size": f.Size}
		switch f.Kind {
		case "image":
			file["width"], file["height"] = f.Width, f.Height
		case "text":
			file["text"] = f.Text
		}
		files = append(files, file)
	}
	resources := make(JSONArray, 0, len(call.Resources))
	for _, r := range call.Resources {
		resources = append(resources, map[string]any{"id": r.ID, "name": r.Name, "content_type": r.ContentType})
	}
	params := forLua(call.Params)
	if params == nil {
		params = map[string]any{}
	}
	ctx := map[string]any{"params": params, "files": files, "resources": resources, "principal": call.Principal}
	if call.Entity != nil {
		ctx["entity"] = map[string]any{"type": call.Entity.Type, "id": call.Entity.ID}
	}
	switch {
	case stage == "done":
		ctx["reply"], ctx["state"], ctx["conversation"] = forLua(call.Reply), forLua(call.State), call.Conversation
	case call.FollowUp:
		ctx["previous"], ctx["state"] = forLua(call.Previous), forLua(call.State)
	}
	return goToLuaTable(L, ctx)
}

// parseAgentRequest reads what prepare returned or done asks. where is its name in a
// message for the author, and files how many the person attached.
func parseAgentRequest(tbl *lua.LTable, where string, followUp bool, files int) (*AgentRequest, error) {
	known := []string{"instructions", "content", "reply", "state"}
	if followUp {
		if tbl.RawGetString("instructions") != lua.LNil || tbl.RawGetString("reply") != lua.LNil {
			return nil, fmt.Errorf("%s: a conversation keeps the instructions and the reply of its first message; give content and state only", where)
		}
		known = []string{"content", "state"}
	}
	if err := agentKeys(tbl, where, known...); err != nil {
		return nil, err
	}
	request := &AgentRequest{}
	var err error
	if !followUp {
		if request.Instructions, err = agentText(tbl, where, "instructions", agentMaxInstructions, true); err != nil {
			return nil, err
		}
		if request.Schema, err = parseAgentSchema(tbl.RawGetString("reply")); err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
	}
	if request.Parts, err = parseAgentContent(tbl.RawGetString("content"), files); err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	if state := tbl.RawGetString("state"); state != lua.LNil {
		if _, ok := state.(*lua.LTable); !ok {
			return nil, fmt.Errorf("%s: state must be a table, not a %s", where, state.Type())
		}
		raw, err := luaValueToJSON(state)
		if err != nil {
			return nil, fmt.Errorf("%s: state cannot be kept: %w", where, err)
		}
		if len(raw) > agentMaxStateBytes {
			return nil, fmt.Errorf("%s: state is %d KB; at most %d KB are kept", where, len(raw)>>10, agentMaxStateBytes>>10)
		}
		request.State = DecodeJSONForLua(raw)
	}
	return request, nil
}

func parseAgentSchema(value lua.LValue) (json.RawMessage, error) {
	if value == lua.LNil {
		return nil, nil
	}
	tbl, ok := value.(*lua.LTable)
	if !ok {
		return nil, fmt.Errorf("reply must be a table with a JSON Schema, not a %s", value.Type())
	}
	plain, err := luaValueToGoForJson(tbl)
	if err != nil {
		return nil, fmt.Errorf("reply is not JSON: %w", err)
	}
	schema, ok := plain.(map[string]any)
	if !ok || schema["type"] != "object" {
		return nil, errors.New(`reply must have type = "object" at its root, which is all that providers take; put a list into one of its properties`)
	}
	// Unescaped, since a person reads it in the review window.
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(schema); err != nil {
		return nil, fmt.Errorf("reply is not JSON: %w", err)
	}
	raw := json.RawMessage(bytes.TrimSpace(encoded.Bytes()))
	if len(raw) > agentMaxSchemaBytes {
		return nil, fmt.Errorf("reply is %d KB; at most %d KB are allowed", len(raw)>>10, agentMaxSchemaBytes>>10)
	}
	if _, err := CompileAgentReplyFormat(raw); err != nil {
		return nil, fmt.Errorf("reply is not a JSON Schema that can be used (an empty list is mah.json.array({})): %w", err)
	}
	return raw, nil
}

func countKeys(tbl *lua.LTable) (n int) {
	tbl.ForEach(func(_, _ lua.LValue) { n++ })
	return n
}

func parseAgentContent(value lua.LValue, files int) ([]AgentPart, error) {
	switch v := value.(type) {
	case lua.LString:
		return []AgentPart{{Kind: "text", Text: string(v)}}, nil
	case *lua.LTable:
		keys := countKeys(v)
		if keys != v.MaxN() {
			return nil, errors.New("content must be a string or a list of parts without gaps, such as { \"The card:\", { attached = true } }; a value that may be nil needs an or \"\"")
		}
		parts := make([]AgentPart, 0, keys)
		for i := 1; i <= keys; i++ {
			part, err := parseAgentPart(v.RawGetInt(i), files)
			if err != nil {
				return nil, fmt.Errorf("part %d of content: %w", i, err)
			}
			parts = append(parts, part)
		}
		return parts, nil
	}
	return nil, fmt.Errorf("content must be a string or a list of parts, not a %s", value.Type())
}

func parseAgentPart(value lua.LValue, files int) (AgentPart, error) {
	const shape = "a part is a string, { attached = true }, { file = 1 }, { resource = 12 } or { text = \"…\", name = \"…\" }"
	number := func(v lua.LValue) (int, bool) {
		n, ok := v.(lua.LNumber)
		return int(n), ok && n >= 1 && float64(n) == math.Trunc(float64(n)) && n <= math.MaxInt32
	}
	switch v := value.(type) {
	case lua.LString:
		return AgentPart{Kind: "text", Text: string(v)}, nil
	case lua.LNumber:
		return AgentPart{Kind: "text", Text: v.String()}, nil
	case *lua.LTable:
		if text, ok := v.RawGetString("text").(lua.LString); ok {
			if err := agentKeys(v, "it", "text", "name"); err != nil {
				return AgentPart{}, err
			}
			name, ok := v.RawGetString("name").(lua.LString)
			if !ok || strings.TrimSpace(string(name)) == "" {
				return AgentPart{}, errors.New("text from elsewhere needs a name, such as \"recipe page\"")
			}
			return AgentPart{Kind: "material", Text: string(text), Name: string(name)}, nil
		}
		if countKeys(v) != 1 {
			return AgentPart{}, errors.New(shape)
		}
		if v.RawGetString("attached") == lua.LTrue {
			return AgentPart{Kind: "attached"}, nil
		}
		if n, ok := number(v.RawGetString("file")); ok {
			if n > files {
				return AgentPart{}, fmt.Errorf("there is no file %d; %d were attached", n, files)
			}
			return AgentPart{Kind: "file", File: n}, nil
		}
		if id, ok := number(v.RawGetString("resource")); ok {
			return AgentPart{Kind: "resource", Resource: uint(id)}, nil
		}
	}
	return AgentPart{}, errors.New(shape)
}
