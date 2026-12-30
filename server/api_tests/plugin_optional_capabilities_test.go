package api_tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"mahresources/models"
)

// The manage page's forms, submitted as a browser submits them: what a box or a
// button of the page decides is what the server records.

func writeOptionalPlugins(t *testing.T, root, _ string) {
	t.Helper()
	for name, source := range map[string]string{
		"helper": `plugin = { name = "helper", version = "1.0", api_version = 1, capabilities = {"pages"} }
function init() end`,
		"opt": `plugin = { name = "opt", version = "1.0", api_version = 1, capabilities = {"pages"},
  optional_capabilities = {"kv", "agent", "agnet"} }
function init() end`,
		"runner": `plugin = { name = "runner", version = "1.0", api_version = 1, capabilities = {"commands"},
  optional_capabilities = {"agent"}, commands = {{ name = "greet", argv = {"echo", "hello"} }} }
function init() end`,
	} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func setupOptionalPlugins(t *testing.T) (*TestContext, string) {
	t.Helper()
	tc := setupPluginEnv(t, true, writeOptionalPlugins, "helper")
	return tc, roleBearer(t, tc, models.RoleAdmin)
}

func nodeAttr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, name string) bool {
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == name })
}

// pageForm is a form of a page with the controls that belong to it, those
// outside it that name it included.
type pageForm struct {
	action   string
	controls []*html.Node
}

func findPageForm(t *testing.T, tc *TestContext, bearer, path string, wanted func(form *html.Node, controls []*html.Node) bool) pageForm {
	t.Helper()
	code, body, _ := navGet(tc, path, bearer, "text/html")
	if code != http.StatusOK {
		t.Fatalf("%s = %d", path, code)
	}
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	controls := map[*html.Node][]*html.Node{}
	byID := map[string]*html.Node{}
	var forms, loose []*html.Node
	var walk func(n, form *html.Node)
	walk = func(n, form *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "form":
				form = n
				forms = append(forms, n)
				byID[nodeAttr(n, "id")] = n
			case "input", "button":
				if hasAttr(n, "form") {
					loose = append(loose, n)
				} else if form != nil {
					controls[form] = append(controls[form], n)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, form)
		}
	}
	walk(doc, nil)
	for _, n := range loose {
		if form := byID[nodeAttr(n, "form")]; form != nil {
			controls[form] = append(controls[form], n)
		}
	}
	for _, form := range forms {
		if wanted(form, controls[form]) {
			return pageForm{action: nodeAttr(form, "action"), controls: controls[form]}
		}
	}
	t.Fatalf("%s has no such form", path)
	return pageForm{}
}

// box answers whether the form has a box for a capability, and whether it is ticked.
func (f pageForm) box(capability string) (ticked, found bool) {
	for _, n := range f.controls {
		if nodeAttr(n, "type") == "checkbox" && nodeAttr(n, "value") == capability {
			return hasAttr(n, "checked"), true
		}
	}
	return false, false
}

// submit posts the form as a browser does, with the boxes in untick unticked.
func (f pageForm) submit(t *testing.T, tc *TestContext, bearer string, untick ...string) (int, string) {
	t.Helper()
	values := url.Values{}
	for _, n := range f.controls {
		if n.Data != "input" || nodeAttr(n, "name") == "" {
			continue
		}
		if nodeAttr(n, "type") == "checkbox" && (!hasAttr(n, "checked") || slices.Contains(untick, nodeAttr(n, "value"))) {
			continue
		}
		values.Add(nodeAttr(n, "name"), nodeAttr(n, "value"))
	}
	rr := doReq(tc, http.MethodPost, f.action, map[string]string{
		"Authorization": bearer, "Accept": "text/html", "Content-Type": "application/x-www-form-urlencoded",
	}, nil, strings.NewReader(values.Encode()))
	return rr.Code, rr.Header().Get("Location")
}

func enableForm(name string) func(*html.Node, []*html.Node) bool {
	return func(form *html.Node, _ []*html.Node) bool {
		return nodeAttr(form, "id") == "plugin-toggle-form-"+name
	}
}

func formWithButton(testid string) func(*html.Node, []*html.Node) bool {
	return func(_ *html.Node, controls []*html.Node) bool {
		return slices.ContainsFunc(controls, func(n *html.Node) bool { return nodeAttr(n, "data-testid") == testid })
	}
}

func confirmationForm(form *html.Node, controls []*html.Node) bool {
	return slices.ContainsFunc(controls, func(n *html.Node) bool { return nodeAttr(n, "name") == "confirm_commands" })
}

// optionalStates reads the plugin list as an API client does.
func optionalStates(t *testing.T, tc *TestContext, bearer, name string) (enabled bool, states map[string]string, unknown []string) {
	t.Helper()
	_, body, _ := navGet(tc, "/v1/plugins/manage", bearer, "application/json")
	var list []struct {
		Name     string `json:"name"`
		Enabled  bool   `json:"enabled"`
		Optional []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"optional_capabilities"`
		Unknown []string `json:"unknown_optional_capabilities"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("%v in %s", err, body)
	}
	for _, p := range list {
		if p.Name == name {
			states = map[string]string{}
			for _, c := range p.Optional {
				states[c.Name] = c.State
			}
			return p.Enabled, states, p.Unknown
		}
	}
	t.Fatalf("%s is not listed", name)
	return false, nil, nil
}

func assertOptionalStates(t *testing.T, tc *TestContext, bearer, name string, want map[string]string) {
	t.Helper()
	enabled, got, _ := optionalStates(t, tc, bearer, name)
	if !enabled {
		t.Errorf("%s does not run", name)
	}
	for capability, state := range want {
		if got[capability] != state {
			t.Errorf("%s of %s is %q, want %q", capability, name, got[capability], state)
		}
	}
}

func TestOptionalCapabilities_TheFormsOfTheManagePage(t *testing.T) {
	tc, admin := setupOptionalPlugins(t)

	form := findPageForm(t, tc, admin, "/plugins/manage", enableForm("opt"))
	for _, capability := range []string{"kv", "agent"} {
		if ticked, found := form.box(capability); !found || !ticked {
			t.Errorf("the box for %s: found %v, ticked %v; one nobody decided about is offered ticked", capability, found, ticked)
		}
	}
	if _, found := form.box("agnet"); found {
		t.Error("a capability this server does not know has a box")
	}
	if _, body, _ := navGet(tc, "/plugins/manage", admin, "text/html"); !strings.Contains(body, `data-testid="plugin-optional-unknown-opt-agnet"`) {
		t.Error("the unknown name is not shown")
	}
	if _, _, unknown := optionalStates(t, tc, admin, "opt"); !slices.Equal(unknown, []string{"agnet"}) {
		t.Errorf("unknown optional capabilities in the API: %v", unknown)
	}

	if code, _ := form.submit(t, tc, admin, "agent"); code != http.StatusSeeOther {
		t.Fatalf("enable = %d", code)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "allowed", "agent": "refused"})

	allow := findPageForm(t, tc, admin, "/plugins/manage", formWithButton("plugin-optional-toggle-opt-agent"))
	if code, location := allow.submit(t, tc, admin); code != http.StatusSeeOther || strings.Contains(location, "error") {
		t.Fatalf("Allow = %d %s", code, location)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "allowed", "agent": "allowed"})

	withdraw := findPageForm(t, tc, admin, "/plugins/manage", formWithButton("plugin-optional-toggle-opt-kv"))
	if code, location := withdraw.submit(t, tc, admin); code != http.StatusSeeOther || strings.Contains(location, "error") {
		t.Fatalf("Withdraw = %d %s", code, location)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "refused", "agent": "allowed"})

	// The boxes of the next enable are preset from the record.
	// The status is not looked at: without a command runtime, as here, a disable
	// reports that it could not clean up command work.
	findPageForm(t, tc, admin, "/plugins/manage", enableForm("opt")).submit(t, tc, admin)
	if enabled, _, _ := optionalStates(t, tc, admin, "opt"); enabled {
		t.Fatal("the disable form left the plugin running")
	}
	form = findPageForm(t, tc, admin, "/plugins/manage", enableForm("opt"))
	if ticked, _ := form.box("kv"); ticked {
		t.Error("the box of a refused capability is ticked")
	}
	if ticked, _ := form.box("agent"); !ticked {
		t.Error("the box of an allowed capability is not ticked")
	}
	if code, _ := form.submit(t, tc, admin, "agent"); code != http.StatusSeeOther {
		t.Fatalf("enable with every box unticked = %d", code)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "refused", "agent": "refused"})
}

// A plugin with commands takes two forms to enable. The second hands on what the
// first decided, the only box unticked included, which a browser sends nothing for.
func TestOptionalCapabilities_TheSecondFormForCommandsHandsTheDecisionOn(t *testing.T) {
	tc, admin := setupOptionalPlugins(t)
	code, location := findPageForm(t, tc, admin, "/plugins/manage", enableForm("runner")).submit(t, tc, admin, "agent")
	if code != http.StatusSeeOther || !strings.Contains(location, "confirm_commands=runner") {
		t.Fatalf("enable = %d %s", code, location)
	}
	confirmation := findPageForm(t, tc, admin, location, confirmationForm)
	if ticked, found := confirmation.box("agent"); !found || ticked {
		t.Fatalf("the confirmation's box: found %v, ticked %v", found, ticked)
	}
	if code, location := confirmation.submit(t, tc, admin); code != http.StatusSeeOther {
		t.Fatalf("confirm = %d %s", code, location)
	}
	assertOptionalStates(t, tc, admin, "runner", map[string]string{"agent": "refused"})
}

func TestOptionalCapabilities_TheEnableRoute(t *testing.T) {
	tc, admin := setupOptionalPlugins(t)
	post := func(bearer string, values url.Values) (int, string) {
		t.Helper()
		rr := doReq(tc, http.MethodPost, "/v1/plugin/enable", map[string]string{
			"Authorization": bearer, "Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded",
		}, nil, strings.NewReader(values.Encode()))
		return rr.Code, rr.Body.String()
	}

	// Without the field, as the CLI enables: everything nobody decided about.
	code, body := post(admin, url.Values{"name": {"opt"}})
	if code != http.StatusOK || !strings.Contains(body, `"optional_capabilities"`) {
		t.Fatalf("enable = %d %s", code, body)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "allowed", "agent": "allowed"})

	if code, body := post(admin, url.Values{"name": {"opt"}}); code == http.StatusOK {
		t.Errorf("enabling a running plugin without a decision = %d %s", code, body)
	}
	if code, body := post(admin, url.Values{"name": {"opt"}, "optional": {"", "db:write"}}); code == http.StatusOK {
		t.Errorf("allowing a capability the plugin does not ask for = %d %s", code, body)
	}
	if code, body := post(roleBearer(t, tc, models.RoleEditor), url.Values{"name": {"opt"}, "optional": {""}}); code != http.StatusForbidden {
		t.Errorf("an editor's decision = %d %s", code, body)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "allowed", "agent": "allowed"})

	if code, body := post(admin, url.Values{"name": {"opt"}, "optional": {"kv"}, "grants_fingerprint": {"of another page"}}); code != http.StatusConflict {
		t.Errorf("a decision about another page's list = %d %s", code, body)
	}
	if code, body := post(admin, url.Values{"name": {"opt"}, "optional": {"kv"}}); code != http.StatusOK {
		t.Errorf("a decision on a running plugin = %d %s", code, body)
	}
	assertOptionalStates(t, tc, admin, "opt", map[string]string{"kv": "allowed", "agent": "refused"})
}
