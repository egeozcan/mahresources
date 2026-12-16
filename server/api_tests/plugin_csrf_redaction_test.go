package api_tests

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeEchoPlugin(t *testing.T, root, name string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, name), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, name, "plugin.lua"), []byte(`
plugin = {name="`+name+`",version="1.0.0",description="echo",api_version=1,capabilities={"pages","api"}}
local function dump(ctx)
    local parts = {"PATH=" .. tostring(ctx.path), "BODY=" .. tostring(ctx.body)}
    for k, v in pairs(ctx.query or {}) do parts[#parts + 1] = "Q:" .. k .. "=" .. tostring(v) end
    for k, v in pairs(ctx.params or {}) do parts[#parts + 1] = "P:" .. k .. "=" .. tostring(v) end
    return table.concat(parts, "\n")
end
function init()
    mah.page("form", function(ctx) return "<pre>" .. dump(ctx) .. "</pre>" end)
    mah.api("POST", "form", function(ctx) ctx.json({ dump = dump(ctx) }) end)
end`), 0644))
}

// ctx.query and ctx.params withhold csrf_token, but the same request also
// reaches a plugin as ctx.path (the raw URL) and ctx.body (the raw body). Both
// must withhold it too, on a plugin page and a mah.api endpoint alike (#118).
func TestPluginNeverSeesTheCSRFTokenInPathOrBody(t *testing.T) {
	tc := setupPluginEnv(t, false, writeEchoPlugin, "echo")
	const tok = "TOKdoNotLeak123"

	multipartBody := "--BOUNDARY\r\n" +
		"Content-Disposition: form-data; name=\"csrf_token\"\r\n\r\n" + tok + "\r\n" +
		"--BOUNDARY\r\n" +
		"Content-Disposition: form-data; name=\"title\"\r\n\r\nkeep-me\r\n" +
		"--BOUNDARY--\r\n"

	// The field name sits on a folded continuation line. Go's multipart reader,
	// which the CSRF middleware uses, unfolds it. These tests run with auth off,
	// so they pin what the plugin receives, not that the request authenticates.
	foldedBody := "--BOUNDARY\r\n" +
		"Content-Disposition: form-data;\r\n name=\"csrf_token\"\r\n\r\n" + tok + "\r\n" +
		"--BOUNDARY\r\n" +
		"Content-Disposition: form-data; name=\"title\"\r\n\r\nkeep-me\r\n" +
		"--BOUNDARY--\r\n"

	cases := []struct {
		name, query, contentType, body, keep string
		header                               bool
	}{
		{name: "query", query: "?a=1&csrf_token=" + tok + "&b=2", contentType: "application/x-www-form-urlencoded", body: "title=keep-me", keep: "a=1&b=2"},
		{name: "multipart", contentType: "multipart/form-data; boundary=BOUNDARY", body: multipartBody, keep: "keep-me"},
		{name: "multipart folded header", contentType: "multipart/form-data; boundary=BOUNDARY", body: foldedBody, keep: "keep-me"},
		{name: "urlencoded with header", contentType: "application/x-www-form-urlencoded", body: "a=1&csrf_token=" + tok + "&title=keep-me", keep: "a=1&title=keep-me", header: true},
	}
	for _, c := range cases {
		for _, target := range []string{"/plugins/echo/form", "/v1/plugins/echo/form"} {
			t.Run(c.name+" "+target, func(t *testing.T) {
				headers := map[string]string{"Content-Type": c.contentType}
				if c.header {
					headers["X-CSRF-Token"] = tok
				}
				rr := doReq(tc, http.MethodPost, target+c.query, headers, nil, strings.NewReader(c.body))
				require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
				out := rr.Body.String()
				if strings.HasPrefix(target, "/v1/") {
					var resp struct{ Dump string }
					require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &resp), out)
					out = resp.Dump
				}
				require.NotContains(t, out, tok)
				require.NotContains(t, out, "csrf_token")
				require.Contains(t, out, c.keep)
			})
		}
	}
}
