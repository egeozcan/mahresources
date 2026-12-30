package api_tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/plugin_system"
	"mahresources/server/api_handlers"
)

type fakeAgentProviders plugin_system.AgentStatus

func (p fakeAgentProviders) AgentStatus() plugin_system.AgentStatus {
	return plugin_system.AgentStatus(p)
}

func writeAgentActionPlugin(t *testing.T, root, name string) {
	t.Helper()
	capabilities, optional := `"actions", "agent"`, ""
	if name == "asks-maybe" {
		capabilities, optional = `"actions"`, `"agent"`
	}
	source := fmt.Sprintf(`plugin = { name = %q, version = "1.0", api_version = 1, capabilities = { %s }, optional_capabilities = { %s } }
function init()
  if not mah.agent then return end
  mah.agent.task({ id = "describe", label = "Describe", prepare = function() return { instructions = "i", content = "c" } end })
  mah.action({ id = "ask", label = "Ask about it", entity = "resource", placement = { "detail", "card" }, agent = "describe" })
  mah.action({ id = "ask-png", label = "Ask about the PNG", entity = "resource", agent = "describe",
    filters = { content_types = { "image/png" } },
    params = {
      { name = "mode", type = "select", options = { "a", "b" }, default = "a", required = true },
      { name = "extra", type = "text", show_when = { mode = "b" } },
      { name = "other", type = "entity_ref", entity = "resource" },
    } })
end`, name, capabilities, optional)
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAgentAction_TheRunRouteRefusesIt(t *testing.T) {
	tc := setupPluginEnv(t, true, writeAgentActionPlugin, "asks")
	tc.AppCtx.PluginManager().SetAgentProviders(fakeAgentProviders{Available: true, Images: true})
	png := tc.CreateResourceWithType(t, "a-png", "image/png")
	body, _ := json.Marshal(map[string]any{"plugin": "asks", "action": "ask", "entity_ids": []uint{png.ID}})
	rr := doReq(tc, http.MethodPost, "/v1/jobs/action/run", map[string]string{
		"Accept": "application/json", "Content-Type": "application/json", "Authorization": roleBearer(t, tc, models.RoleAdmin),
	}, nil, bytes.NewReader(body))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "this action asks an AI") {
		t.Errorf("run = %d %s", rr.Code, rr.Body.String())
	}
}

// The actions route and the page of a resource read the same list.
func TestAgentAction_IsOfferedWhereItCanWork(t *testing.T) {
	tc := setupPluginEnv(t, true, writeAgentActionPlugin, "asks")
	admin := roleBearer(t, tc, models.RoleAdmin)
	png := tc.CreateResourceWithType(t, "a-png", "image/png")
	for name, c := range map[string]struct {
		status  fakeAgentProviders
		offered bool
	}{
		"off":           {fakeAgentProviders{Reason: "off"}, false},
		"no pictures":   {fakeAgentProviders{Available: true}, false},
		"with pictures": {fakeAgentProviders{Available: true, Images: true}, true},
	} {
		tc.AppCtx.PluginManager().SetAgentProviders(c.status)
		_, list, _ := navGet(tc, "/v1/plugin/actions?entity=resource&content_type=image/png", admin, "application/json")
		if got := strings.Contains(list, `"agent":"describe"`); got != c.offered {
			t.Errorf("%s: the route lists %s", name, list)
		}
		page := getHTML(t, tc, admin, fmt.Sprintf("/resource?id=%d", png.ID))
		if got := strings.Contains(page, "Ask about it"); got != c.offered {
			t.Errorf("%s: on the page of the resource: %v", name, got)
		}
	}
}

// pickyRunner sees some resources only and answers the rest as a deployment would.
type pickyRunner struct {
	*testPluginRunner
	visible []uint
	opened  bool
	most    int
}

func (r *pickyRunner) ResourceVisible(id uint) bool             { return slices.Contains(r.visible, id) }
func (r *pickyRunner) PluginAllowsScopedPrincipals(string) bool { return r.opened }
func (r *pickyRunner) MaxActionEntities() int                   { return r.most }

// The route that prepares an action's request calls this in place of the run
// route's own checks, so an agent action has to meet every one of them.
func TestCheckActionRun_HoldsAnAgentActionToEveryCheck(t *testing.T) {
	tc := setupPluginEnv(t, false, writeAgentActionPlugin, "asks")
	png := tc.CreateResourceWithType(t, "a-png", "image/png")
	pdf := tc.CreateResourceWithType(t, "a-pdf", "application/pdf")
	pm := tc.AppCtx.PluginManager()
	action, _, err := pm.FindAction("asks", "ask-png")
	if err != nil {
		t.Fatal(err)
	}
	scope := uint(7)
	confined := &auth.Principal{UserID: 3, Role: models.RoleUser, ScopeGroupID: &scope}
	fine := func() map[string]any { return map[string]any{"mode": "a"} }

	for name, c := range map[string]struct {
		change    func(*pickyRunner, *plugin_system.ActionRegistration)
		principal *auth.Principal
		ids       []uint
		params    map[string]any
		status    int
		want      string
	}{
		"fine":                       {ids: []uint{png.ID}, params: fine()},
		"fine for a limited account": {principal: confined, ids: []uint{png.ID}, params: fine()},
		"the action's own maximum": {change: func(_ *pickyRunner, a *plugin_system.ActionRegistration) { a.BulkMax = 1 },
			ids: []uint{png.ID, pdf.ID}, params: fine(), status: 400, want: "at most 1 entities per request"},
		"the server's maximum": {change: func(r *pickyRunner, _ *plugin_system.ActionRegistration) { r.most = 1 },
			ids: []uint{png.ID, pdf.ID}, params: fine(), status: 400, want: "at most 1 entities may be submitted"},
		"a plugin not opened to limited accounts": {change: func(r *pickyRunner, _ *plugin_system.ActionRegistration) { r.opened = false },
			principal: confined, ids: []uint{png.ID}, params: fine(), status: 403, want: "not available to group-limited accounts"},
		"outside the scope": {principal: confined, ids: []uint{pdf.ID}, params: fine(), status: 403, want: "outside your scope"},
		"a parameter":       {ids: []uint{png.ID}, params: map[string]any{"mode": "c"}, status: 400, want: "mode"},
		"a reference":       {ids: []uint{png.ID}, params: map[string]any{"mode": "a", "other": float64(99999)}, status: 400, want: "other"},
		"the filters":       {ids: []uint{pdf.ID}, params: fine(), status: 400, want: fmt.Sprint(pdf.ID)},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &pickyRunner{visible: []uint{png.ID}, opened: true, most: 10, testPluginRunner: &testPluginRunner{
				pm: pm, reader: tc.AppCtx.ActionEntityRefReader(), dataReader: tc.AppCtx.ActionEntityDataReader(),
			}}
			action := action
			if c.change != nil {
				c.change(runner, &action)
			}
			r := httptest.NewRequest(http.MethodPost, "/v1/plugins/asks/agent/prepare", nil)
			if c.principal != nil {
				r = r.WithContext(auth.WithPrincipal(r.Context(), c.principal))
			}
			refusal := api_handlers.CheckActionRun(runner, r, action, c.ids, c.params)
			if c.status == 0 {
				if refusal != nil {
					t.Fatalf("refused: %+v", refusal)
				}
				return
			}
			if refusal == nil {
				t.Fatal("not refused")
			}
			said := fmt.Sprintf("%v %+v", refusal.Err, refusal.Errors)
			if refusal.Status != c.status || !strings.Contains(said, c.want) {
				t.Errorf("refusal = %d %s, want %d %q", refusal.Status, said, c.status, c.want)
			}
		})
	}

	// What a hidden field holds does not reach the task.
	params := map[string]any{"mode": "a", "extra": "left over"}
	runner := &testPluginRunner{pm: pm, reader: tc.AppCtx.ActionEntityRefReader(), dataReader: tc.AppCtx.ActionEntityDataReader()}
	if refusal := api_handlers.CheckActionRun(runner, httptest.NewRequest(http.MethodPost, "/", nil), action, []uint{png.ID}, params); refusal != nil {
		t.Fatalf("refused: %+v", refusal)
	}
	if _, there := params["extra"]; there {
		t.Errorf("params = %v", params)
	}
}

// The plugin runs, was allowed to ask, and nothing answers: the page says where to
// set that up, and only then.
func TestManagePage_SaysThatNoProviderIsSetUp(t *testing.T) {
	tc := setupPluginEnv(t, true, writeAgentActionPlugin, "asks", "asks-maybe")
	admin := roleBearer(t, tc, models.RoleAdmin)
	pm := tc.AppCtx.PluginManager()
	noted := func(name string) bool {
		t.Helper()
		page := getHTML(t, tc, admin, "/plugins/manage")
		_, note, found := strings.Cut(page, `data-testid="plugin-agent-unavailable-`+name+`"`)
		if found && !strings.Contains(strings.SplitN(note, "</p>", 2)[0], `href="/admin/settings#section-ai"`) {
			t.Errorf("%s: the note does not lead to the settings", name)
		}
		return found
	}

	pm.SetAgentProviders(fakeAgentProviders{Reason: "off"})
	if !noted("asks") || !noted("asks-maybe") {
		t.Error("nothing says that a plugin that may ask an AI has none")
	}
	toggle := func() {
		t.Helper()
		findPageForm(t, tc, admin, "/plugins/manage", formWithButton("plugin-optional-toggle-asks-maybe-agent")).submit(t, tc, admin)
	}
	toggle()
	assertOptionalStates(t, tc, admin, "asks-maybe", map[string]string{"agent": "refused"})
	if noted("asks-maybe") {
		t.Error("a plugin that may not ask an AI is told that none is set up")
	}
	toggle()
	if !noted("asks-maybe") {
		t.Error("the note did not come back with the permission")
	}
	pm.SetAgentProviders(fakeAgentProviders{Available: true})
	if noted("asks") || noted("asks-maybe") {
		t.Error("the note stays although a provider is set up")
	}
}
