package plugin_system

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const describeTask = `mah.agent.task({ id = "describe", label = "Describe", prepare = function() return { instructions = "i", content = "c" } end })`

func agentActionPlugin(init string) string {
	return fmt.Sprintf(`plugin = { name = "asks", version = "1.0", api_version = 1, capabilities = { "actions", "agent" } }
local function ok() return { success = true } end
function init()
%s
end`, init)
}

// countingProviders answers a status and checks that nobody asks it under pm.mu:
// the answer is made from settings, which take locks of their own.
type countingProviders struct {
	t      *testing.T
	pm     *PluginManager
	status AgentStatus
	asked  int
}

func (p *countingProviders) AgentStatus() AgentStatus {
	p.asked++
	if !p.pm.mu.TryLock() {
		p.t.Error("the providers were asked while pm.mu was held")
	} else {
		p.pm.mu.Unlock()
	}
	return p.status
}

func actionIDs(actions []ActionRegistration) []string {
	ids := make([]string, 0, len(actions))
	for _, a := range actions {
		ids = append(ids, a.ID)
	}
	return ids
}

func TestAgentAction_NamesATaskInPlaceOfAHandler(t *testing.T) {
	// The task may come after the action that names it.
	pm := mustEnableApproved(t, t.TempDir(), "asks", agentActionPlugin(`
		mah.action({ id = "describe", label = "Describe with AI", entity = "resource", agent = "describe" })
		mah.action({ id = "plain", label = "Plain", entity = "resource", handler = ok })
		`+describeTask))
	for id, want := range map[string]string{"describe": `"agent":"describe"`, "plain": ""} {
		action, _, err := pm.FindAction("asks", id)
		if err != nil {
			t.Fatal(err)
		}
		// The page's scripts tell the two apart by this field.
		out, err := json.Marshal(action)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(out), `"agent"`); got != (want != "") || !strings.Contains(string(out), want) {
			t.Errorf("%s as JSON: %s", id, out)
		}
	}
}

func TestAgentAction_WhatRegistrationRefuses(t *testing.T) {
	const base = `id = "a", label = "A", entity = "resource", agent = "describe"`
	for name, tc := range map[string]struct{ action, want string }{
		"handler":      {base + `, handler = ok`, "'handler' cannot stand beside 'agent'"},
		"async":        {base + `, async = true`, "'async' cannot stand beside 'agent'"},
		"async false":  {base + `, async = false`, "'async' cannot stand beside 'agent'"},
		"bulk_max":     {base + `, bulk_max = 5`, "'bulk_max' cannot stand beside 'agent'"},
		"confirm":      {base + `, confirm = "Sure?"`, "'confirm' cannot stand beside 'agent'"},
		"retry":        {base + `, retry = true`, "'retry' cannot stand beside 'agent'"},
		"cancel":       {base + `, cancel = true`, "'cancel' cannot stand beside 'agent'"},
		"bulk":         {base + `, placement = { "detail", "bulk" }`, "cannot be placed in 'bulk'"},
		"no text":      {`id = "a", label = "A", entity = "resource", agent = function() end`, "agent must be the id"},
		"empty":        {`id = "a", label = "A", entity = "resource", agent = ""`, "agent must be the id"},
		"no such task": {`id = "a", label = "A", entity = "resource", agent = "other"`, `action "a" names the agent task "other", which the plugin does not register`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writePlugin(t, dir, "asks", agentActionPlugin(describeTask+"\nmah.action({ "+tc.action+" })"))
			pm, err := NewPluginManager(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pm.Close)
			approve(t, pm, "asks")
			if err := pm.EnablePlugin("asks"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, _, err := pm.FindAction("asks", "a"); err == nil {
				t.Error("the action stayed behind when its plugin failed to load")
			}
		})
	}
}

func TestAgentAction_NoExecutorRunsIt(t *testing.T) {
	pm := mustEnableApproved(t, t.TempDir(), "asks", agentActionPlugin(describeTask+`
		mah.action({ id = "a", label = "A", entity = "resource", agent = "describe" })`))
	if _, err := pm.RunAction(t.Context(), "asks", "a", 1, nil, ""); !errors.Is(err, ErrAgentAction) {
		t.Errorf("RunAction: %v", err)
	}
	if _, err := pm.RunActionAsyncForHost(nil, nil, "asks", "a", 1, nil, ""); !errors.Is(err, ErrAgentAction) {
		t.Errorf("RunActionAsyncForHost: %v", err)
	}
	// A run that waited while a reload put a task in the place of its handler.
	if _, _, err := pm.resolveQueuedAction(&ActionJob{PluginName: "asks", ActionID: "a", EntityType: "resource"}, nil, ""); !errors.Is(err, ErrAgentAction) {
		t.Errorf("resolveQueuedAction: %v", err)
	}
}

func TestAgentAction_IsListedWhereItCanWork(t *testing.T) {
	pm := mustEnableApproved(t, t.TempDir(), "asks", agentActionPlugin(describeTask+`
		mah.action({ id = "ask", label = "Ask", entity = "resource", placement = { "detail", "card" }, agent = "describe" })
		mah.action({ id = "plain", label = "Plain", entity = "resource", placement = { "detail", "card" }, handler = ok })
		mah.action({ id = "of-group", label = "Plain", entity = "group", handler = ok })`))
	on := func(contentType string) map[string]any { return map[string]any{"content_type": contentType} }
	both, plain := []string{"ask", "plain"}, []string{"plain"}

	if got := actionIDs(pm.GetActions("resource", nil)); !slices.Equal(got, plain) {
		t.Errorf("without providers: %v", got)
	}
	providers := &countingProviders{t: t, pm: pm}
	pm.SetAgentProviders(providers)
	for name, tc := range map[string]struct {
		status AgentStatus
		data   map[string]any
		want   []string
	}{
		"off":                        {AgentStatus{Reason: "off", Images: true, PDF: true}, on("image/png"), plain},
		"not configured":             {AgentStatus{Reason: "not_configured"}, nil, plain},
		"a picture":                  {AgentStatus{Available: true, Images: true}, on("image/png"), both},
		"a picture nobody reads":     {AgentStatus{Available: true, PDF: true}, on("image/png"), plain},
		"a PDF":                      {AgentStatus{Available: true, PDF: true}, on("application/pdf"), both},
		"a PDF nobody reads":         {AgentStatus{Available: true, Images: true}, on("application/pdf"), plain},
		"text":                       {AgentStatus{Available: true}, on("text/plain"), both},
		"a card, whatever it is for": {AgentStatus{Available: true}, nil, both},
	} {
		providers.status = tc.status
		if got := actionIDs(pm.GetActions("resource", tc.data)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: GetActions = %v, want %v", name, got, tc.want)
		}
		if got := actionIDs(pm.GetActionsForPlacement("resource", "detail", tc.data)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: GetActionsForPlacement = %v, want %v", name, got, tc.want)
		}
		ask, _, err := pm.FindAction("asks", "ask")
		if err != nil {
			t.Fatal(err)
		}
		if got := pm.AgentActionOffered(ask, tc.data); got != (len(tc.want) == 2) {
			t.Errorf("%s: AgentActionOffered = %v", name, got)
		}
		if got := actionIDs(pm.GetListActionsForPlacement("resource", "card", nil)); slices.Contains(got, "ask") != tc.status.Available {
			t.Errorf("%s: on a card = %v", name, got)
		}
	}
	providers.asked = 0
	if got := actionIDs(pm.GetActions("group", nil)); len(got) != 1 || providers.asked != 0 {
		t.Errorf("a list without such an action asked the providers %d times (%v)", providers.asked, got)
	}
}
