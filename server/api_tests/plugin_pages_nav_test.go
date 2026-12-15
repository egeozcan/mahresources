package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mahresources/models"
)

// writeNavPlugin writes a plugin with a listed page, a context page, a menu
// link and one documented shortcode. Its label is "<Name> Label".
func writeNavPlugin(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, name, "public")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.js"), []byte("// asset"), 0644); err != nil {
		t.Fatal(err)
	}
	lua := fmt.Sprintf(`
plugin = { name = %q, version = "1.0", description = "nav test plugin", label = "%s Label" }

function init()
    mah.page("alpha", function(ctx) return "<p data-testid='alpha-body'>alpha</p>" end,
        { title = "Alpha page", description = "The alpha page." })
    mah.page("item", function(ctx) return "<p>item</p>" end, { parent = "alpha" })
    mah.menu("Beta link", "beta")
    mah.page("beta", function(ctx) return "<p>beta</p>" end)
    mah.shortcode({
        name = "thing", label = "Thing", description = "A thing.",
        render = function(ctx) return "t" end,
    })
end
`, name, name)
	if err := os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(lua), 0644); err != nil {
		t.Fatal(err)
	}
}

func navGet(tc *TestContext, path, bearer, accept string) (int, string, http.Header) {
	headers := map[string]string{}
	if accept != "" {
		headers["Accept"] = accept
	}
	if bearer != "" {
		headers["Authorization"] = bearer
	}
	rr := doReq(tc, http.MethodGet, path, headers, nil, nil)
	return rr.Code, rr.Body.String(), rr.Header()
}

var pluginHrefRe = regexp.MustCompile(`href="(/plugins/[^"]*)"`)

// pluginLinks returns the sorted, de-duplicated /plugins/... hrefs of a page.
func pluginLinks(body string) []string {
	seen := map[string]bool{}
	for _, m := range pluginHrefRe.FindAllStringSubmatch(body, -1) {
		seen[m[1]] = true
	}
	var out []string
	for h := range seen {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

func directoryNames(t *testing.T, tc *TestContext, path, bearer string) []string {
	t.Helper()
	code, body, _ := navGet(tc, path, bearer, "application/json")
	if code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, code, body)
	}
	var doc struct {
		PluginDirectory []struct {
			Name    string `json:"name"`
			Label   string `json:"label"`
			HomeURL string `json:"homeUrl"`
			Entries []struct {
				Title string `json:"title"`
				URL   string `json:"url"`
			} `json:"entries"`
		} `json:"pluginDirectory"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("decode %s: %v\n%s", path, err, body)
	}
	var names []string
	for _, g := range doc.PluginDirectory {
		names = append(names, g.Name)
		if g.Name == "opened" {
			if g.Label != "opened Label" || g.HomeURL != "/plugins/opened" || len(g.Entries) != 3 ||
				g.Entries[0].URL != "/plugins/opened/alpha" || g.Entries[1].URL != "/plugins/opened/beta" ||
				g.Entries[2].URL != "/plugins/opened/docs" {
				t.Fatalf("opened directory group = %+v", g)
			}
		}
	}
	return names
}

func TestPluginPages_AccessAndStatusTable(t *testing.T) {
	tc := setupPluginEnv(t, true, writeNavPlugin, "opened", "shut")
	if err := tc.AppCtx.SetPluginScopedAccess("opened", true); err != nil {
		t.Fatal(err)
	}
	g := &models.Group{Name: "nav-scope"}
	if err := tc.DB.Create(g).Error; err != nil {
		t.Fatal(err)
	}
	admin := roleBearer(t, tc, models.RoleAdmin)
	editor := roleBearer(t, tc, models.RoleEditor)
	guest := confinedBearer(t, tc, "nav_guest", models.RoleGuest, g.ID)
	confined := confinedBearer(t, tc, "nav_user", models.RoleUser, g.ID)

	status := func(path, bearer, accept string) int {
		code, _, _ := navGet(tc, path, bearer, accept)
		return code
	}

	// Unknown page of a reachable plugin: 404 inside the chrome.
	for who, b := range map[string]string{"admin": admin, "editor": editor, "guest": guest, "confined": confined} {
		code, body, _ := navGet(tc, "/plugins/opened/nope", b, "text/html")
		if code != http.StatusNotFound || !strings.Contains(body, "Page not found") || !strings.Contains(body, "opened Label") ||
			!strings.Contains(body, "<html") {
			t.Errorf("%s unknown page of an opened plugin: %d", who, code)
		}
	}

	// Unknown or disabled plugin, unconfined: 404.
	for _, p := range []string{"/plugins/ghost/anything", "/plugins/ghost"} {
		if c := status(p, admin, "text/html"); c != http.StatusNotFound {
			t.Errorf("admin %s = %d, want 404", p, c)
		}
		if c := status(p, editor, "text/html"); c != http.StatusNotFound {
			t.Errorf("editor %s = %d, want 404", p, c)
		}
	}

	// A plugin that is not opened, and one that does not exist, are the same
	// 403 to a confined principal, so nothing leaks.
	for who, b := range map[string]string{"guest": guest, "confined": confined} {
		for _, p := range []string{"/plugins/shut/alpha", "/plugins/ghost/alpha", "/plugins/shut", "/plugins/ghost", "/plugins/x", "/plugins//x"} {
			if c := status(p, b, "text/html"); c != http.StatusForbidden {
				t.Errorf("%s %s = %d, want 403", who, p, c)
			}
		}
		for _, p := range []string{"/plugins/opened/alpha", "/plugins/opened/item?id=3", "/plugins/opened", "/plugins/opened/", "/plugins/opened/docs"} {
			if c := status(p, b, "text/html"); c != http.StatusOK {
				t.Errorf("%s %s = %d, want 200", who, p, c)
			}
		}
	}

	// Anonymous callers are sent to log in.
	code, _, hdr := navGet(tc, "/plugins", "", "text/html")
	if code < 300 || code >= 400 || !strings.Contains(hdr.Get("Location"), "login") {
		t.Errorf("anonymous /plugins = %d Location=%q, want a login redirect", code, hdr.Get("Location"))
	}

	// The directory lists only what the caller may reach, in every format.
	for _, suffix := range []string{"", ".json", ".body"} {
		for who, b := range map[string]string{"guest": guest, "confined": confined} {
			path := "/plugins" + suffix
			if c := status(path, b, "text/html"); c != http.StatusOK {
				t.Errorf("%s %s = %d", who, path, c)
			}
			_, body, _ := navGet(tc, path, b, "text/html")
			if strings.Contains(body, "shut") || !strings.Contains(body, "opened Label") {
				t.Errorf("%s %s lists the wrong plugins", who, path)
			}
		}
		if names := directoryNames(t, tc, "/plugins"+suffix, guest); strings.Join(names, ",") != "opened" {
			t.Errorf("guest /plugins%s JSON = %v, want only the opened plugin", suffix, names)
		}
	}
	if names := directoryNames(t, tc, "/plugins", admin); strings.Join(names, ",") != "opened,shut" {
		t.Errorf("admin directory = %v", names)
	}

	// /plugins/ redirects for everyone, confined or not.
	for who, b := range map[string]string{"admin": admin, "guest": guest, "confined": confined} {
		code, _, hdr := navGet(tc, "/plugins/", b, "text/html")
		if code != http.StatusMovedPermanently || hdr.Get("Location") != "/plugins" {
			t.Errorf("%s /plugins/ = %d Location=%q", who, code, hdr.Get("Location"))
		}
	}
	// Only the GET is exempt: any other method a confined caller sends to /plugins/ still
	// meets the plugin gate.
	for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
		rr := doReq(tc, method, "/plugins/", map[string]string{"Authorization": confined, "Accept": "application/json"}, nil, nil)
		if rr.Code != http.StatusForbidden {
			t.Errorf("confined %s /plugins/ = %d, want 403", method, rr.Code)
		}
	}

	// A JSON request for an unknown page keeps the status and names the error.
	for who, b := range map[string]string{"admin": admin, "guest": guest} {
		code, body, _ := navGet(tc, "/plugins/opened/nope", b, "application/json")
		if code != http.StatusNotFound || !strings.Contains(body, `"pluginError":"Page not found"`) {
			t.Errorf("%s JSON unknown page = %d %s", who, code, body)
		}
	}

	// Disabling a plugin removes it from the directory and 404s its pages at once.
	if err := tc.AppCtx.PluginManager().DisablePlugin("shut"); err != nil {
		t.Fatal(err)
	}
	if names := directoryNames(t, tc, "/plugins", admin); strings.Join(names, ",") != "opened" {
		t.Errorf("directory after disable = %v", names)
	}
	if c := status("/plugins/shut/alpha", admin, "text/html"); c != http.StatusNotFound {
		t.Errorf("disabled plugin page = %d, want 404", c)
	}
	if err := tc.AppCtx.PluginManager().EnablePlugin("shut"); err != nil {
		t.Fatal(err)
	}
	if c := status("/plugins/shut/alpha", admin, "text/html"); c != http.StatusOK {
		t.Errorf("re-enabled plugin page = %d, want 200", c)
	}
}

// An editor and a confined guest see the same navigation for an opened
// plugin, and the guest sees none for a closed one.
func TestPluginPages_NavIsTheSameForEditorAndConfinedGuest(t *testing.T) {
	tc := setupPluginEnv(t, true, writeNavPlugin, "opened", "shut")
	if err := tc.AppCtx.SetPluginScopedAccess("opened", true); err != nil {
		t.Fatal(err)
	}
	g := &models.Group{Name: "nav-scope-2"}
	if err := tc.DB.Create(g).Error; err != nil {
		t.Fatal(err)
	}
	editor := roleBearer(t, tc, models.RoleEditor)
	guest := confinedBearer(t, tc, "nav_guest2", models.RoleGuest, g.ID)

	_, editorBody, _ := navGet(tc, "/notes", editor, "text/html")
	_, guestBody, _ := navGet(tc, "/notes", guest, "text/html")

	var editorOpened, guestOpened []string
	for _, h := range pluginLinks(editorBody) {
		if strings.HasPrefix(h, "/plugins/opened/") {
			editorOpened = append(editorOpened, h)
		}
	}
	for _, h := range pluginLinks(guestBody) {
		if strings.HasPrefix(h, "/plugins/shut") {
			t.Errorf("guest nav links a closed plugin: %s", h)
		}
		if strings.HasPrefix(h, "/plugins/opened/") {
			guestOpened = append(guestOpened, h)
		}
	}
	if len(editorOpened) == 0 || strings.Join(editorOpened, ",") != strings.Join(guestOpened, ",") {
		t.Errorf("editor nav %v vs guest nav %v", editorOpened, guestOpened)
	}
	if !strings.Contains(editorBody, "/plugins/shut/alpha") {
		t.Error("an editor is offered every enabled plugin")
	}
}

func TestPluginPages_RoutingRegressions(t *testing.T) {
	tc := setupPluginEnv(t, true, writeNavPlugin, "opened")
	admin := roleBearer(t, tc, models.RoleAdmin)

	code, body, _ := navGet(tc, "/plugins/manage", admin, "text/html")
	if code != http.StatusOK || !strings.Contains(body, "Manage Plugins") {
		t.Fatalf("/plugins/manage = %d", code)
	}
	if code, body, _ := navGet(tc, "/plugins/opened/public/x.js", admin, ""); code != http.StatusOK || !strings.Contains(body, "// asset") {
		t.Fatalf("plugin asset = %d %q", code, body)
	}
	for _, p := range []string{"/plugins/opened", "/plugins/opened/"} {
		code, body, _ := navGet(tc, p, admin, "text/html")
		if code != http.StatusOK || !strings.Contains(body, "opened Label") || !strings.Contains(body, "Alpha page") {
			t.Errorf("%s = %d (the generated home must list the plugin's pages)", p, code)
		}
	}
	code, body, _ = navGet(tc, "/plugins/opened/alpha", admin, "text/html")
	if code != http.StatusOK || !strings.Contains(body, "alpha-body") {
		t.Fatalf("a plugin page = %d", code)
	}
	if n := strings.Count(body, "<title>"); n != 1 {
		t.Fatalf("a plugin page must emit one <title>, got %d", n)
	}
	if !strings.Contains(body, "<title>Alpha page · opened Label - mahresources</title>") {
		t.Fatalf("title = %q", regexp.MustCompile(`<title>[^<]*</title>`).FindString(body))
	}

	// The Plugins dropdown draws one divider per boundary: two with plugin
	// groups between Manage Plugins and All plugin pages, one without.
	dividers := func() int {
		_, body, _ := navGet(tc, "/notes", admin, "text/html")
		start := strings.Index(body, `id="plugins-nav-panel"`)
		end := strings.Index(body, "All plugin pages")
		if start < 0 || end < start {
			t.Fatalf("Plugins dropdown not found")
		}
		return strings.Count(body[start:end], "navbar-dropdown-divider")
	}
	if n := dividers(); n != 2 {
		t.Errorf("dividers with groups = %d, want 2", n)
	}
	if err := tc.AppCtx.PluginManager().DisablePlugin("opened"); err != nil {
		t.Fatal(err)
	}
	if n := dividers(); n != 1 {
		t.Errorf("dividers without groups = %d, want 1", n)
	}
}

var htmlIDRe = regexp.MustCompile(` id="([^"]+)"`)

// Group heading ids stay unique whatever the plugin names: "foo-mobile"'s
// desktop heading must not take "foo"'s mobile id, and a plugin named
// "filter" must not take the filter field's id.
func TestPluginNavIdsAreUniqueAcrossPluginNames(t *testing.T) {
	tc := setupPluginEnv(t, true, writeNavPlugin, "foo", "foo-mobile", "filter")
	admin := roleBearer(t, tc, models.RoleAdmin)
	_, body, _ := navGet(tc, "/notes", admin, "text/html")
	seen := map[string]int{}
	for _, m := range htmlIDRe.FindAllStringSubmatch(body, -1) {
		seen[m[1]]++
	}
	for id, n := range seen {
		if n > 1 {
			t.Errorf("id %q appears %d times", id, n)
		}
	}
	for _, id := range []string{"plugin-nav-filter", "plugin-nav-filter-mobile"} {
		if seen[id] != 0 {
			t.Errorf("a plugin group heading took the filter field's id %q", id)
		}
	}
	if !strings.Contains(body, "foo-mobile Label") || !strings.Contains(body, "filter Label") {
		t.Fatal("the plugin groups did not render")
	}
}

const hostileNavText = `"><img src=x onerror=alert(1)>'`

func writeHostilePlugin(t *testing.T, root, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
		t.Fatal(err)
	}
	lua := fmt.Sprintf(`
plugin = { name = %q, version = "1.0", description = %q, label = %q }

function init()
    mah.page("one", function(ctx) return "<p>one</p>" end, { title = %q, description = %q })
    mah.page("two", function(ctx) return "<p>two</p>" end, { title = "Two" })
    mah.menu(%q, "three")
end
`, name, hostileNavText, hostileNavText, hostileNavText, hostileNavText, hostileNavText)
	if err := os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(lua), 0644); err != nil {
		t.Fatal(err)
	}
}

// A plugin's label, titles, descriptions and menu labels reach every nav
// surface escaped: text nodes, data-filter-text and aria-label attributes.
func TestPluginNavEscapesPluginStrings(t *testing.T) {
	tc := setupPluginEnv(t, true, writeHostilePlugin, "hostile")
	admin := roleBearer(t, tc, models.RoleAdmin)
	for _, p := range []string{"/notes", "/plugins", "/plugins/hostile", "/plugins/hostile/one", "/plugins/hostile/nope"} {
		_, body, _ := navGet(tc, p, admin, "text/html")
		if strings.Contains(body, "<img src=x") {
			t.Errorf("%s renders an unescaped plugin string", p)
		}
		if !strings.Contains(body, "&lt;img src=x onerror=alert(1)&gt;") {
			t.Errorf("%s does not show the plugin string at all", p)
		}
	}
}

func writeContextOnlyPlugin(t *testing.T, root, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
		t.Fatal(err)
	}
	lua := fmt.Sprintf(`
plugin = { name = %q, version = "1.0", description = "context only", label = "Hidden Label" }

function init()
    mah.page("detail", function(ctx) return "<p>detail</p>" end, { title = "Detail", menu = false })
end
`, name)
	if err := os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(lua), 0644); err != nil {
		t.Fatal(err)
	}
}

// A plugin with no index page, entries or docs has no home: the 404 says so
// instead of naming an empty path.
func TestPluginHomeNotFoundNamesTheMissingHome(t *testing.T) {
	tc := setupPluginEnv(t, true, writeContextOnlyPlugin, "ctxonly")
	admin := roleBearer(t, tc, models.RoleAdmin)
	code, body, _ := navGet(tc, "/plugins/ctxonly", admin, "text/html")
	if code != http.StatusNotFound {
		t.Fatalf("home = %d, want 404", code)
	}
	if strings.Contains(body, "There is no page") || !strings.Contains(body, "Hidden Label has no home page.") {
		t.Fatalf("home 404 message is wrong: %s", regexp.MustCompile(`(?s)<div data-testid="plugin-not-found".*?</div>`).FindString(body))
	}
	code, body, _ = navGet(tc, "/plugins/ctxonly/detail", admin, "text/html")
	if code != http.StatusOK {
		t.Fatalf("the context page itself = %d, want 200", code)
	}
	// Its breadcrumb names the plugin without linking to the missing home.
	if strings.Contains(body, `href="/plugins/ctxonly"`) {
		t.Error("the breadcrumb links to a home that answers 404")
	}
	if !regexp.MustCompile(`data-testid="breadcrumb-text"\s*>Hidden Label</span>`).MatchString(body) {
		t.Error("the breadcrumb does not name the plugin as plain text")
	}
}
