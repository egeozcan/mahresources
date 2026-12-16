package plugin_system

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestAPluginNeverSeesTheCallersCredentials.
//
// Without this, a plugin serving a mah.api endpoint or a mah.page is a confused
// deputy: it receives whatever the browser or CLI sent, and the Authorization
// header or session cookie is enough to call this server's own API as that
// user. POST /v1/download/submit or /v1/resource/remote with an internal URL,
// and the app — which carries no plugin egress policy on those paths — fetches
// the cloud metadata endpoint and persists the answer as a resource the plugin
// can read back. That defeats the manifest's network allowlist entirely, and
// needs no db:write either, because the app does the writing.
func TestAPluginNeverSeesTheCallersCredentials(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer sk-live-do-not-leak")
	header.Set("Cookie", "mahresources_session=abcdef123456")
	header.Set("X-CSRF-Token", "csrf-abcdef")
	header.Set("Proxy-Authorization", "Basic cHJveHk6c2VjcmV0")
	header.Set("Content-Type", "application/json")
	header.Set("User-Agent", "mr/1.0")
	header.Add("X-Plugin-Custom", "one")
	header.Add("X-Plugin-Custom", "two")

	safe := SafeRequestHeaders(header)

	for _, withheld := range []string{"authorization", "cookie", "x-csrf-token", "proxy-authorization"} {
		if v, present := safe[withheld]; present {
			t.Errorf("%s reached the plugin: %v", withheld, v)
		}
	}

	// Nothing else may be lost: plugins read their own callers' headers, and a
	// redaction that took the rest would break every one of them.
	if got := safe["content-type"]; got != "application/json" {
		t.Errorf("content-type = %v, want application/json", got)
	}
	if got := safe["user-agent"]; got != "mr/1.0" {
		t.Errorf("user-agent = %v, want mr/1.0", got)
	}
	multi, ok := safe["x-plugin-custom"].([]any)
	if !ok || len(multi) != 2 {
		t.Fatalf("a repeated custom header was not preserved as a list: %#v", safe["x-plugin-custom"])
	}
}

// TestCredentialRedactionIsCaseInsensitive: http.Header canonicalises on Set,
// but a header can also arrive on the wire in any case, and Go preserves what
// it was given when the key is set directly on the map.
func TestCredentialRedactionIsCaseInsensitive(t *testing.T) {
	header := http.Header{
		"AUTHORIZATION": []string{"Bearer leak"},
		"CoOkIe":        []string{"session=leak"},
	}
	safe := SafeRequestHeaders(header)
	if len(safe) != 0 {
		t.Fatalf("credential headers survived a case difference: %#v", safe)
	}
}

// TestRedactionCoversThisAppsCredentialSurface pins the list against what this
// application actually authenticates with, so a new credential header cannot be
// added to the app without someone deciding whether a plugin may see it.
func TestRedactionCoversThisAppsCredentialSurface(t *testing.T) {
	// Bearer token (the mr CLI), session cookie (the browser), and the
	// per-session synchronizer token. See
	// docs/architecture/authentication-and-roles.md.
	for _, name := range []string{"authorization", "cookie", "x-csrf-token"} {
		if !credentialHeaders[name] {
			t.Errorf("%s is one of this app's credentials but is not withheld from plugins", name)
		}
	}
}

// TestTheCSRFTokenIsWithheldInEverySpellingItIsAccepted.
//
// server/csrf.go accepts the token as the X-CSRF-Token header, a csrf_token
// urlencoded form field, or the first part of a multipart body; a stale client
// may still send it in the query string. Withholding only the header leaves the
// stated invariant — a plugin never sees the caller's credentials — false for
// the others. The raw URL and body (ctx.path, ctx.body) are covered by
// TestRawPathAndBodyWithholdTheCSRFToken.
func TestTheCSRFTokenIsWithheldInEverySpellingItIsAccepted(t *testing.T) {
	query := map[string]any{
		"csrf_token": "tok-do-not-leak",
		"page":       "2",
	}
	if got := StripCredentialParams(query); len(got) != 1 || got["page"] != "2" {
		t.Fatalf("expected only the credential removed, got %#v", got)
	}

	form := map[string]any{"CSRF_TOKEN": "tok", "title": "hello"}
	stripped := StripCredentialParams(form)
	if _, present := stripped["CSRF_TOKEN"]; present {
		t.Error("the form field survived a case difference")
	}
	if stripped["title"] != "hello" {
		t.Error("an ordinary form field was removed")
	}
}

// TestAPluginNeverSeesAnEntitysShareToken.
//
// entityToMap walks every exported field reflectively, so a credential added to
// a model reaches plugins by default. Note.ShareToken is a bearer token
// granting anonymous read of that note and its resources — and a shortcode
// needs only `render`, the least privileged capability that sees an entity at
// all, to be handed one.
func TestAPluginNeverSeesAnEntitysShareToken(t *testing.T) {
	token := "sharetoken-do-not-leak"
	entity := struct {
		ID           uint
		Name         string
		ShareToken   *string
		TokenHash    string
		CsrfToken    string
		PasswordHash string
	}{ID: 7, Name: "visible", ShareToken: &token,
		TokenHash: "hash", CsrfToken: "csrf", PasswordHash: "pw"}

	got := entityToMap(&entity)

	if got["Name"] != "visible" {
		t.Fatalf("ordinary fields were lost: %#v", got)
	}
	if got["ID"] == nil {
		t.Error("ID was lost")
	}
	for _, withheld := range []string{"ShareToken", "TokenHash", "CsrfToken", "PasswordHash"} {
		if v, present := got[withheld]; present {
			t.Errorf("%s reached the plugin: %v", withheld, v)
		}
	}
}

func TestRawPathAndBodyWithholdTheCSRFToken(t *testing.T) {
	u, _ := url.Parse("/plugins/p/form?a=1&CSRF%5Ftoken=tok&b=%20x#frag")
	if got := RedactedRequestURL(u); got != "/plugins/p/form?a=1&b=%20x#frag" {
		t.Errorf("RedactedRequestURL = %q", got)
	}
	for ct, body := range map[string]string{
		"application/x-www-form-urlencoded; charset=utf-8": "csrf_token=tok&a=1",
		"": "a=1&csrf_token=tok",
	} {
		if got := RedactCredentialBody(ct, body); got != "a=1" {
			t.Errorf("RedactCredentialBody(%q, %q) = %q", ct, body, got)
		}
	}
	lf := "--B\nContent-Disposition: form-data; name=\"title\"\n\nkeep\n--B\ncontent-disposition: form-data; name=\"CSRF_TOKEN\"\n\ntok\n--B--\n"
	if got := RedactCredentialBody("multipart/form-data; boundary=B", lf); got != "--B\nContent-Disposition: form-data; name=\"title\"\n\nkeep\n--B--\n" {
		t.Errorf("multipart with LF endings = %q", got)
	}
	if got := RedactCredentialBody("application/json", `{"csrf_token":"tok"}`); got != `{"csrf_token":"tok"}` {
		t.Errorf("a JSON body was rewritten: %q", got)
	}
}

// A multipart header may be folded (RFC 5322 continuation line). Go's
// multipart reader, which server/csrf.go uses, unfolds it, so the request
// authenticates with the token in a part whose field name sits on the
// continuation line (#118 review R118-1).
func TestFoldedMultipartHeaderStillWithholdsTheCSRFToken(t *testing.T) {
	const ct = "multipart/form-data; boundary=B"
	for _, nl := range []string{"\r\n", "\n"} {
		body := "--B" + nl +
			"Content-Disposition: form-data;" + nl + " name=\"csrf_token\"" + nl + nl + "SECRETTOK" + nl +
			"--B" + nl +
			"Content-Disposition: form-data; name=\"title\"" + nl + nl + "keep" + nl +
			"--B--" + nl
		want := "--B" + nl + "Content-Disposition: form-data; name=\"title\"" + nl + nl + "keep" + nl + "--B--" + nl
		if got := RedactCredentialBody(ct, body); got != want {
			t.Errorf("folded header, nl=%q: got %q want %q", nl, got, want)
		}
	}
}

// A line that merely starts with the boundary is payload, not a delimiter, and
// a plugin must see it byte for byte (R118-2).
func TestMultipartBoundaryPrefixInsideAPartIsPreserved(t *testing.T) {
	const ct = "multipart/form-data; boundary=BOUNDARY"
	payload := "line one\r\n--BOUNDARYx\r\nContent-Disposition: form-data; name=\"csrf_token\"\r\n\r\nnot a header\r\n--BOUNDARY-- trailing\r\nend"
	body := "--BOUNDARY\r\nContent-Disposition: form-data; name=\"csrf_token\"\r\n\r\nTOK\r\n" +
		"--BOUNDARY\r\nContent-Disposition: form-data; name=\"notes\"\r\n\r\n" + payload + "\r\n" +
		"--BOUNDARY \t\r\nContent-Disposition: form-data; name=\"b\"\r\n\r\nv\r\n" +
		"--BOUNDARY--\r\nepilogue"
	want := "--BOUNDARY\r\nContent-Disposition: form-data; name=\"notes\"\r\n\r\n" + payload + "\r\n" +
		"--BOUNDARY \t\r\nContent-Disposition: form-data; name=\"b\"\r\n\r\nv\r\n" +
		"--BOUNDARY--\r\nepilogue"
	if got := RedactCredentialBody(ct, body); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// A multipart body that cannot be parsed the way the CSRF middleware parses it
// is withheld whole rather than passed through.
func TestUnparseableMultipartBodyIsWithheld(t *testing.T) {
	const ct = "multipart/form-data; boundary=B"
	for name, body := range map[string]string{
		"no close delimiter": "--B\r\nContent-Disposition: form-data; name=\"csrf_token\"\r\n\r\nTOK\r\n",
		"bad header line":    "--B\r\nnot a header\r\n\r\nx\r\n--B--\r\n",
		"no delimiter":       "csrf_token=TOK",
	} {
		if got := RedactCredentialBody(ct, body); got != "" {
			t.Errorf("%s: body not withheld: %q", name, got)
		}
	}
}

// A Referer repeats the previous page's query string, so a csrf_token a stale
// client put in a URL is stripped from it too; the rest of the URL is kept.
func TestSafeRequestHeadersStripTheCSRFTokenFromReferer(t *testing.T) {
	header := http.Header{}
	header.Set("Referer", "https://mah.example/plugins/p/page?a=1&csrf_token=SECRET&b=2")
	got, _ := SafeRequestHeaders(header)["referer"].(string)
	if strings.Contains(got, "SECRET") || strings.Contains(got, "csrf_token") {
		t.Fatalf("referer still carries the token: %q", got)
	}
	if got != "https://mah.example/plugins/p/page?a=1&b=2" {
		t.Fatalf("referer changed beyond the token: %q", got)
	}
}

// The urlencoded half of RedactCredentialBody (#98, #118).
func TestStripCredentialPairs(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"&&&", "&&&"},
		{"csrf_token", ""},
		{"csrf_token=", ""},
		{"csrf_token=abc", ""},
		{"a=1&csrf_token=abc", "a=1"},
		{"csrf_token=abc&a=1", "a=1"},
		{"a=1&csrf_token=abc&b=x%20y", "a=1&b=x%20y"},
		{"a=1&csrf%5Ftoken=abc&b=2", "a=1&b=2"},
		{"a=1&CSRF_TOKEN=abc&b=2&Csrf_Token=z", "a=1&b=2"},
		{"csrf_token=a&csrf_token=b", ""},
		{"a=1&&csrf_token=x&&b=2", "a=1&&&b=2"},
		{"&csrf_token=x", ""},
		{"a=1&", "a=1&"},
		{"csrf_tokens=1&xcsrf_token=2&a=%zz", "csrf_tokens=1&xcsrf_token=2&a=%zz"},
		{"%zz=1&csrf_token=x", "%zz=1"},
	}
	for _, c := range cases {
		if got := stripCredentialPairs(c.in); got != c.want {
			t.Errorf("stripCredentialPairs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
