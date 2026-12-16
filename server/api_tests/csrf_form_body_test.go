package api_tests

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mahresources/models"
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

// Whichever way a request authenticates, a plugin never sees a csrf_token
// field of the urlencoded body it is handed: a form-field token, a header
// token with a stray field, and a Bearer request with a stray field.
func TestPluginBodyNeverCarriesCSRFToken(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	bearer := newPasswordUser(t, tc, "bodybearer", "password1", models.RoleAdmin)

	cases := []struct {
		name    string
		headers map[string]string
		cookies []*http.Cookie
		body    string
	}{
		{"form field", nil, []*http.Cookie{cookie}, "forget=42&csrf_token=" + token + "&keep=x%20y"},
		{"header and field", map[string]string{"X-CSRF-Token": token}, []*http.Cookie{cookie}, "forget=42&csrf_token=stray&keep=x%20y"},
		{"bearer and field", map[string]string{"Authorization": bearer}, nil, "forget=42&csrf%5Ftoken=stray&CSRF_TOKEN=s2&keep=x%20y"},
	}
	for _, c := range cases {
		for _, path := range []string{"/plugins/formecho/echo", "/v1/plugins/formecho/echo"} {
			h := map[string]string{"Content-Type": urlEncoded}
			for k, v := range c.headers {
				h[k] = v
			}
			rr := doReq(tc, http.MethodPost, path, h, c.cookies, strings.NewReader(c.body))
			if rr.Code != http.StatusOK {
				t.Fatalf("%s POST %s: want 200, got %d: %s", c.name, path, rr.Code, rr.Body.String())
			}
			out := rr.Body.String()
			// A page response carries the layout, whose meta tag holds the
			// session token; look only at what the plugin echoed.
			if i := strings.Index(out, "<p>forget="); i >= 0 {
				out = out[i : i+strings.Index(out[i:], "</p>")]
			}
			if strings.Contains(strings.ToLower(out), "csrf") && !strings.Contains(out, "token=nil") {
				t.Errorf("%s POST %s: plugin saw a csrf field: %s", c.name, path, out)
			}
			if strings.Contains(out, "stray") || strings.Contains(out, token) || strings.Contains(out, "s2") {
				t.Errorf("%s POST %s: plugin saw a token value: %s", c.name, path, out)
			}
			if !strings.Contains(strings.ReplaceAll(out, `\u0026`, "&"), "forget=42&keep=x%20y") {
				t.Errorf("%s POST %s: plugin lost the form: %s", c.name, path, out)
			}
		}
	}
}

// A mixed-case URL-encoded type is still stripped broadly when the token came
// as a header: the plugin never sees a stray csrf_token on either mount. A
// body-only token in such a form is not accepted (master's lowercase prefix).
func TestPluginFormMixedCaseContentType(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	const mixed = "Application/X-WWW-Form-Urlencoded; charset=UTF-8"

	for _, path := range []string{"/plugins/formecho/echo", "/v1/plugins/formecho/echo"} {
		rr := doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": mixed},
			[]*http.Cookie{cookie}, strings.NewReader("forget=42&csrf_token="+token+"&keep=x%20y"))
		if rr.Code != http.StatusForbidden {
			t.Errorf("POST %s with only a body token: want 403, got %d", path, rr.Code)
		}

		rr = doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": mixed, "X-CSRF-Token": token},
			[]*http.Cookie{cookie}, strings.NewReader("forget=42&csrf_token=stray&keep=x%20y"))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST %s with a header token: want 200, got %d: %s", path, rr.Code, rr.Body.String())
		}
		out := rr.Body.String()
		if i := strings.Index(out, "<p>forget="); i >= 0 {
			out = out[i : i+strings.Index(out[i:], "</p>")]
		}
		out = strings.ReplaceAll(out, `\u0026`, "&")
		if strings.Contains(out, "stray") || strings.Contains(out, "csrf_token=") {
			t.Errorf("POST %s: plugin saw the token: %s", path, out)
		}
		if !strings.Contains(out, "forget=42&keep=x%20y") {
			t.Errorf("POST %s: plugin lost the form: %s", path, out)
		}
	}
}

// A form type whose optional parameter does not parse is still a form to
// net/http (ParseForm parses the body; mime.ParseMediaType returns the type
// with ErrInvalidMediaParameter), so, as on master, its body token is honoured.
// Either way the plugin gets the form fields and never the token.
func TestPluginFormMalformedParameterIsStillAForm(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	for _, malformed := range []string{
		"application/x-www-form-urlencoded; charset",
		"application/x-www-form-urlencoded; charset=UTF-8; charset=ISO-8859-1",
	} {
		t.Run(malformed, func(t *testing.T) { checkMalformedFormType(t, tc, cookie, token, malformed) })
	}
}

func checkMalformedFormType(t *testing.T, tc *TestContext, cookie *http.Cookie, token, malformed string) {
	t.Helper()

	rr := doReq(tc, http.MethodPost, "/plugins/formecho/echo", map[string]string{"Content-Type": malformed},
		[]*http.Cookie{cookie}, strings.NewReader("forget=42&csrf_token="+token))
	if rr.Code != http.StatusOK {
		t.Fatalf("plugin page with a body token: want 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if out := rr.Body.String(); !strings.Contains(out, "forget=42|token=nil|body=forget=42</p>") {
		t.Errorf("plugin page with a body token: got %s", out)
	}

	rr = doReq(tc, http.MethodPost, "/plugins/formecho/echo", map[string]string{"Content-Type": malformed, "X-CSRF-Token": token},
		[]*http.Cookie{cookie}, strings.NewReader("forget=42&csrf_token=stray"))
	if rr.Code != http.StatusOK {
		t.Fatalf("plugin page with a header token: want 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if out := rr.Body.String(); !strings.Contains(out, "forget=42|token=nil|body=forget=42</p>") {
		t.Errorf("plugin page with a header token: got %s", out)
	}

	for _, hdr := range []map[string]string{
		{"Content-Type": malformed},
		{"Content-Type": malformed, "X-CSRF-Token": token},
	} {
		body := "forget=42&csrf_token=" + token
		if hdr["X-CSRF-Token"] != "" {
			body = "forget=42&csrf_token=stray"
		}
		rr = doReq(tc, http.MethodPost, "/v1/plugins/formecho/echo", hdr, []*http.Cookie{cookie}, strings.NewReader(body))
		if rr.Code != http.StatusOK {
			t.Fatalf("mah.api %v: want 200, got %d: %s", hdr, rr.Code, rr.Body.String())
		}
		if out := rr.Body.String(); !strings.Contains(out, `"body":"forget=42"`) {
			t.Errorf("mah.api %v: plugin body %s", hdr, out)
		}
	}
}

// A type that only starts with the URL-encoded type is not a form: the body is
// not searched for a token (403 without a header token) and reaches the plugin
// unchanged when a header token is used.
func TestPluginFormNonMatchingContentType(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	const other = "application/x-www-form-urlencodedX"

	for _, path := range []string{"/plugins/formecho/echo", "/v1/plugins/formecho/echo"} {
		rr := doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": other},
			[]*http.Cookie{cookie}, strings.NewReader("forget=42&csrf_token="+token))
		if rr.Code != http.StatusForbidden {
			t.Errorf("POST %s with a body token: want 403, got %d", path, rr.Code)
		}

		rr = doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": other, "X-CSRF-Token": token},
			[]*http.Cookie{cookie}, strings.NewReader("forget=42&csrf_token=keepme"))
		if rr.Code != http.StatusOK {
			t.Fatalf("POST %s with a header token: want 200, got %d: %s", path, rr.Code, rr.Body.String())
		}
		out := strings.ReplaceAll(rr.Body.String(), `\u0026`, "&")
		if !strings.Contains(out, "forget=42&csrf_token=keepme") {
			t.Errorf("POST %s: a non-form body must reach the plugin unchanged, got %s", path, out)
		}
	}
}

// The plugin API's 1 MiB limit applies to the request as sent: a body over it
// is refused whether the token came as a header or as a form field, with a known
// or unknown length, even when removing the token field would bring it under.
// A body exactly at the limit is accepted across the same matrix.
func TestPluginAPIBodyLimitAppliesBeforeCSRFRedaction(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)

	const limit = 1 << 20
	fieldPrefix := "csrf_token=" + token + "&pad="
	build := func(viaHeader bool, size int) (map[string]string, string) {
		if viaHeader {
			p := "pad="
			return map[string]string{"X-CSRF-Token": token}, p + strings.Repeat("a", size-len(p))
		}
		return nil, fieldPrefix + strings.Repeat("a", size-len(fieldPrefix))
	}
	for _, viaHeader := range []bool{false, true} {
		for _, chunked := range []bool{false, true} {
			for _, c := range []struct {
				size int
				want int
			}{{limit, http.StatusOK}, {limit + 1, http.StatusRequestEntityTooLarge}} {
				extra, body := build(viaHeader, c.size)
				h := map[string]string{"Content-Type": urlEncoded}
				for k, v := range extra {
					h[k] = v
				}
				var rd io.Reader = strings.NewReader(body)
				if chunked {
					// Hide the length so only the read-side limit can catch it.
					rd = struct{ io.Reader }{rd}
				}
				rr := doReq(tc, http.MethodPost, "/v1/plugins/formecho/echo", h, []*http.Cookie{cookie}, rd)
				if rr.Code != c.want {
					t.Errorf("header=%v chunked=%v size=%d: want %d, got %d", viaHeader, chunked, c.size, c.want, rr.Code)
				}
			}
		}
	}
}

// The body-token lookup accepts exactly what master did: a mixed-case form
// type is not searched for a token, so a body-only token is refused and
// nothing is created. (The handler would decode such a form from the query.)
func TestCSRF_MixedCaseFormBodyTokenRefused(t *testing.T) {
	tc := setupAuthEnv(t)
	cookie, token := loginCookieAndCSRF(t, tc)
	rr := doReq(tc, http.MethodPost, "/v1/tag?name=from-query",
		map[string]string{"Content-Type": "Application/X-WWW-Form-Urlencoded; charset=UTF-8", "Accept": "application/json"},
		[]*http.Cookie{cookie}, strings.NewReader("csrf_token="+token+"&name=from-body"))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d: %s", rr.Code, rr.Body.String())
	}
	var n int64
	if err := tc.DB.Model(&models.Tag{}).Where("name IN ?", []string{"from-query", "from-body"}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("a refused request created %d tags", n)
	}
}

// ParseForm reads no body for DELETE, so master never took a CSRF token from a
// DELETE body; neither may the middleware.
func TestCSRF_DeleteBodyTokenRefused(t *testing.T) {
	tc := setupAuthEnv(t)
	cookie, token := loginCookieAndCSRF(t, tc)
	rr := doReq(tc, http.MethodDelete, "/v1/tag?id=1",
		map[string]string{"Content-Type": urlEncoded, "Accept": "application/json"},
		[]*http.Cookie{cookie}, strings.NewReader("csrf_token="+token+"&id=2"))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d: %s", rr.Code, rr.Body.String())
	}
}

// pinFormFieldLimit fixes net/url's field-count limit at 10000 fields, whatever
// GODEBUG the test process started with. net/url re-reads GODEBUG when the
// environment changes (its own tests set it with t.Setenv), and a custom limit
// of N admits N-1 fields, so 10001 admits exactly 10000.
func pinFormFieldLimit(t *testing.T) {
	t.Helper()
	t.Setenv("GODEBUG", "urlmaxqueryparams=10001")
	pairs := func(n int) string { return strings.TrimPrefix(strings.Repeat("&a=1", n), "&") }
	if _, err := url.ParseQuery(pairs(10000)); err != nil {
		t.Fatalf("pinned limit must admit 10000 fields: %v", err)
	}
	if _, err := url.ParseQuery(pairs(10001)); err == nil {
		t.Fatalf("pinned limit must refuse 10001 fields")
	}
}

// The plugin page's params come from the form as sent: a form one field over
// Go's limit gets no params on the header-token path even though dropping its
// csrf_token pair would bring it under; one at the limit is parsed.
func TestPluginPageParamsFieldLimitBoundary(t *testing.T) {
	pinFormFieldLimit(t)
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	pad := func(n int) string { return strings.Repeat("&a=1", n) }
	run := func(headers map[string]string, body string) (int, string) {
		h := map[string]string{"Content-Type": urlEncoded}
		for k, v := range headers {
			h[k] = v
		}
		rr := doReq(tc, http.MethodPost, "/plugins/formecho/echo", h, []*http.Cookie{cookie}, strings.NewReader(body))
		return rr.Code, rr.Body.String()
	}
	hdr := map[string]string{"X-CSRF-Token": token}
	// 10001 pairs including csrf_token: over the limit as sent. The page renders
	// with no params.
	code, out := run(hdr, "forget=42&csrf_token=x"+pad(9999))
	if code != http.StatusOK || !strings.Contains(out, "forget=nil|") || !strings.Contains(out, "token=nil|") {
		t.Errorf("header path, 10001 fields: want 200 with empty params, got %d: %s", code, out)
	}
	// 10000 pairs including csrf_token: at the limit.
	code, out = run(hdr, "forget=42&csrf_token=x"+pad(9998))
	if code != http.StatusOK || !strings.Contains(out, "forget=42|") {
		t.Errorf("header path, 10000 fields: want 200 with parsed params, got %d: %s", code, out)
	}
	// Body-token path: 10000 passes, 10001 is refused by CSRF.
	code, out = run(nil, "forget=42&csrf_token="+token+pad(9998))
	if code != http.StatusOK || !strings.Contains(out, "forget=42|") {
		t.Errorf("body path, 10000 fields: want 200 with parsed params, got %d: %s", code, out)
	}
	if code, out = run(nil, "forget=42&csrf_token="+token+pad(9999)); code != http.StatusForbidden {
		t.Errorf("body path, 10001 fields: want 403, got %d: %s", code, out)
	}
}

// A form with more fields than the standard parser accepts is refused by the
// parser, so a valid token inside it does not get the request dispatched.
func TestCSRF_OverLimitFormWithValidTokenIsRefused(t *testing.T) {
	pinFormFieldLimit(t)
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	body := "csrf_token=" + token + strings.Repeat("&a=1", 10001)
	for _, path := range []string{"/plugins/formecho/echo", "/v1/plugins/formecho/echo", "/v1/tag"} {
		rr := doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": urlEncoded},
			[]*http.Cookie{cookie}, strings.NewReader(body))
		if rr.Code != http.StatusForbidden {
			t.Errorf("POST %s: an over-limit form must not pass on its body token, got %d", path, rr.Code)
		}
	}
}

// Multipart acceptance is unchanged: a mixed-case multipart type is not
// recognised, so a body token in it is refused.
func TestCSRF_MixedCaseMultipartBodyTokenRefused(t *testing.T) {
	tc := setupPluginEnv(t, true, writeFormEchoPlugin, "formecho")
	cookie, token := loginCookieAndCSRF(t, tc)
	body := "--b\r\nContent-Disposition: form-data; name=\"csrf_token\"\r\n\r\n" + token + "\r\n--b--\r\n"
	for _, path := range []string{"/plugins/formecho/echo", "/v1/plugins/formecho/echo"} {
		rr := doReq(tc, http.MethodPost, path, map[string]string{"Content-Type": "Multipart/Form-Data; boundary=b"},
			[]*http.Cookie{cookie}, strings.NewReader(body))
		if rr.Code != http.StatusForbidden {
			t.Errorf("POST %s: want 403, got %d", path, rr.Code)
		}
	}
}
