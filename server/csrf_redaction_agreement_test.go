package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mahresources/plugin_system"
)

// The CSRF middleware and the plugin body redactor (#118) must agree on which
// bodies carry the token. Both decide through plugin_system.CSRFTokenBodyKind;
// this pins the agreement for content types spelled in ways a simple prefix
// match and a MIME parser would read differently. A form body the middleware
// reads a token from never reaches a plugin with it, and a multipart body whose
// type cannot be classified is withheld, so a token that authenticated through
// the header and is repeated there does not reach the plugin either. A body of
// another type (here text/plain, and a type that only starts like a form's) is the plugin's own payload and is passed on
// unchanged; the middleware reads no token from it.
func TestCSRFMiddlewareAndRedactorAgreeOnTokenBodies(t *testing.T) {
	const secret = "TOKEN-SECRET-123"
	urlencoded := "a=1&csrf_token=" + secret + "&b=2"
	multipartBody := func(boundary string) string {
		return "--" + boundary + "\r\n" +
			"Content-Disposition: form-data; name=\"csrf_token\"\r\n\r\n" + secret + "\r\n" +
			"--" + boundary + "\r\n" +
			"Content-Disposition: form-data; name=\"a\"\r\n\r\n1\r\n" +
			"--" + boundary + "--\r\n"
	}
	cases := []struct{ contentType, body string }{
		{"application/x-www-form-urlencoded", urlencoded},
		{"application/x-www-form-urlencoded; charset=utf-8", urlencoded},
		{"Application/X-WWW-Form-URLEncoded", urlencoded},
		{"application/x-www-form-urlencoded;;", urlencoded},
		{"application/x-www-form-urlencoded; charset=UTF-8; charset=ISO-8859-1", urlencoded},
		{"multipart/form-data; boundary=BND", multipartBody("BND")},
		{"Multipart/Form-Data; boundary=BND", multipartBody("BND")},
		{"multipart/form-data; boundary=BND; boundary=OTHER", multipartBody("BND")},
		{"multipart/form-data", multipartBody("BND")},
	}
	for _, c := range cases {
		t.Run(c.contentType, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/plugins/p/page", strings.NewReader(c.body))
			r.Header.Set("Content-Type", c.contentType)
			read := tokenFromRequest(t, r) == secret
			redacted := plugin_system.RedactCredentialBody(c.contentType, c.body)
			if strings.Contains(redacted, secret) {
				t.Errorf("the token reached the plugin body (middleware read it from the body: %v): %q", read, redacted)
			}
		})
	}

	for _, ct := range []string{"text/plain", "application/x-www-form-urlencodedx"} {
		r := httptest.NewRequest("POST", "/plugins/p/page", strings.NewReader(urlencoded))
		r.Header.Set("Content-Type", ct)
		if tokenFromRequest(t, r) != "" {
			t.Errorf("the middleware read a token from a %s body", ct)
		}
		if got := plugin_system.RedactCredentialBody(ct, urlencoded); got != urlencoded {
			t.Errorf("a %s body was rewritten: %q", ct, got)
		}
	}
}

// tokenFromRequest is csrfTokenFromRequest's token, giving back the body budget
// an urlencoded body held, as withCSRFProtection does when the request ends.
func tokenFromRequest(t *testing.T, r *http.Request) string {
	t.Helper()
	token, err := csrfTokenFromRequest(r)
	if err != nil {
		t.Fatalf("csrfTokenFromRequest: %v", err)
	}
	if held, ok := requestBodySpooler.heldInMemory(r.Body); ok {
		_ = held.Close()
	}
	return token
}
