package api_tests

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// countingBody counts the bytes a handler chain pulls from a request body.
type countingBody struct {
	r    io.Reader
	read int
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

// An anonymous urlencoded POST to a public path has no session, so it can never
// pass the CSRF check; the middleware must refuse it without reading the body
// (#170).
func TestCSRF_AnonymousPublicPathPostReadsNoBody(t *testing.T) {
	tc := setupAuthEnv(t)
	for _, path := range []string{"/favicon.ico", "/public/x.css"} {
		body := &countingBody{r: strings.NewReader("a=" + strings.Repeat("b", 2<<20))}
		rr := doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": urlEncoded}, nil, body)
		if rr.Code != http.StatusForbidden {
			t.Errorf("POST %s: want 403, got %d", path, rr.Code)
		}
		if body.read != 0 {
			t.Errorf("POST %s: the CSRF middleware read %d body bytes for a request with no session", path, body.read)
		}
	}
}

func writeFormEchoPlugin(t *testing.T, root, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
		t.Fatal(err)
	}
	lua := `
plugin = { name = "` + name + `", version = "1.0", description = "form echo" }

local function describe(ctx)
    return "forget=" .. tostring(ctx.params and ctx.params.forget) ..
        "|token=" .. tostring(ctx.params and ctx.params.csrf_token) ..
        "|body=" .. tostring(ctx.body)
end

function init()
    mah.page("echo", function(ctx) return "<p>" .. describe(ctx) .. "</p>" end)
    mah.api("POST", "echo", function(ctx) ctx.json({ body = ctx.body }) end)
end
`
	if err := os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(lua), 0644); err != nil {
		t.Fatal(err)
	}
}

// A native form POST to a plugin page under a cookie session sends its CSRF
// token as a body field. The plugin must still receive the form (#98), and
// must not receive the session's CSRF token.
func TestPluginPageFormPost_CookieSessionKeepsTheBody(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)

	post := func(path string, headers map[string]string, body string) string {
		t.Helper()
		h := map[string]string{"Content-Type": urlEncoded}
		for k, v := range headers {
			h[k] = v
		}
		rr := doReq(tc, http.MethodPost, path, h, []*http.Cookie{cookie}, strings.NewReader(body))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST %s: want 200, got %d: %s", path, rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}

	field := post("/plugins/formecho/echo", nil, "forget=42&csrf_token="+token+"&keep=x%20y")
	if !strings.Contains(field, "forget=42|token=nil|body=forget=42&keep=x%20y") {
		t.Fatalf("form-field token: plugin page saw %q", field)
	}
	header := post("/plugins/formecho/echo", map[string]string{"X-CSRF-Token": token}, "forget=42&keep=x%20y")
	if !strings.Contains(header, "forget=42|token=nil|body=forget=42&keep=x%20y") {
		t.Fatalf("header token: plugin page saw %q", header)
	}

	api := post("/v1/plugins/formecho/echo", nil, "forget=42&csrf_token="+token)
	if !strings.Contains(api, `"body":"forget=42"`) {
		t.Fatalf("plugin API saw %q", api)
	}
}

// Native application forms still read their fields after the middleware took
// the token from the body.
func TestCSRF_FormFieldTokenLeavesTheFormForTheHandler(t *testing.T) {
	tc := setupAuthEnv(t)
	cookie, token := loginCookieAndCSRF(t, tc)
	rr := doReq(tc, http.MethodPost, "/v1/tag",
		map[string]string{"Content-Type": urlEncoded, "Accept": "application/json"},
		[]*http.Cookie{cookie}, strings.NewReader("csrf_token="+token+"&name=csrf-field-tag"))
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /v1/tag with a csrf_token field: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "csrf-field-tag") {
		t.Fatalf("handler did not see the name field: %s", rr.Body.String())
	}
}
