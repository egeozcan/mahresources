package plugin_system

import (
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// credentialHeaders are the request headers that authenticate the caller to
// *this* application, and are therefore never handed to a plugin.
//
// The list is exactly this app's own credential surface, as described in
// docs/architecture/authentication-and-roles.md: a Bearer token, the session cookie, and the
// per-session CSRF token. proxy-authorization is included because it
// authenticates to an intermediary the operator controls and a plugin has no
// business replaying it either.
//
// It is a denylist rather than an allowlist because plugins legitimately read
// arbitrary headers — content-type, accept, and whatever custom header their
// own callers send — and an allowlist would break every one of those. The cost
// is that a credential header added to this app later must be added here too;
// an architecture test pins the list against the middleware that reads them.
var credentialHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"x-csrf-token":        true,
}

// SafeRequestHeaders renders a request's headers for a plugin, omitting the
// ones that authenticate the caller.
//
// Handing a plugin the caller's credentials makes it a confused deputy against
// the application that hosts it. A plugin serving a mah.api endpoint or a
// mah.page receives whatever the browser or CLI sent; with the Authorization
// header or session cookie in hand it can call this server's own API as that
// user — POST /v1/download/submit or /v1/resource/remote with a URL of its
// choosing. Those are operator paths, so they carry no plugin egress policy and
// fetch unrestricted: the plugin reaches any internal address, including the
// cloud metadata endpoint, and has the response persisted as a resource it can
// then read back. That defeats the manifest's network allowlist completely, and
// it needs no db:write either, since the app does the writing.
//
// Redacting at the boundary is the fix rather than policing the outbound
// request, because the credential is the capability. A plugin that cannot see
// it cannot replay it, whatever it is aimed at.
func SafeRequestHeaders(header http.Header) map[string]any {
	out := make(map[string]any, len(header))
	for name, values := range header {
		lower := strings.ToLower(name)
		if credentialHeaders[lower] {
			continue
		}
		if len(values) == 1 {
			out[lower] = values[0]
			continue
		}
		items := make([]any, len(values))
		for i, v := range values {
			items[i] = v
		}
		out[lower] = items
	}
	return out
}

// credentialParams are the request PARAMETER names that carry a credential.
//
// The CSRF token is accepted as the X-CSRF-Token header or as a csrf_token
// form field, urlencoded or multipart (see server/csrf.go). The query string
// no longer carries it, but a stale client may still send it there, and the
// query string is handed to plugins in full. A redaction that covers only the
// header spelling leaves the invariant it claims ("a plugin never sees the
// caller's credentials") false for the others.
var credentialParams = map[string]bool{
	"csrf_token": true,
}

// StripCredentialParams removes credential-carrying entries from a query or
// form map built for a plugin. It mutates and returns the map it was given.
func StripCredentialParams(values map[string]any) map[string]any {
	for name := range values {
		if credentialParams[strings.ToLower(name)] {
			delete(values, name)
		}
	}
	return values
}

// isCredentialPair reports whether one raw "name=value" pair of a query string
// or urlencoded body names a credential parameter.
func isCredentialPair(pair string) bool {
	name, _, _ := strings.Cut(pair, "=")
	if unescaped, err := url.QueryUnescape(name); err == nil {
		name = unescaped
	}
	return credentialParams[strings.ToLower(name)]
}

// stripCredentialPairs drops the credential pairs from a raw query string or
// urlencoded body, keeping every other pair byte for byte and in order.
func stripCredentialPairs(raw string) string {
	if raw == "" {
		return raw
	}
	pairs := strings.Split(raw, "&")
	kept := pairs[:0]
	for _, pair := range pairs {
		if !isCredentialPair(pair) {
			kept = append(kept, pair)
		}
	}
	return strings.Join(kept, "&")
}

// RedactedRequestURL is the request URL a plugin receives as ctx.path: the
// URL as the client sent it, minus credential query parameters. ctx.query has
// them stripped (StripCredentialParams), and a plugin given the raw URL beside
// it would read them back from there.
func RedactedRequestURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	redacted := *u
	redacted.RawQuery = stripCredentialPairs(u.RawQuery)
	return redacted.String()
}

// RedactCredentialBody is the request body a plugin receives as ctx.body,
// minus credential form fields: a csrf_token pair of an urlencoded body (or of
// a body with no content type, which the page handler parses the same way),
// and a csrf_token part of a multipart body. server/csrf.go reads the token
// from the header first, so a body that also carries it reaches the handler
// unread, and src/csrf.js prepends the field to every native multipart form.
// Any other body is returned unchanged.
func RedactCredentialBody(contentType, body string) string {
	if body == "" {
		return body
	}
	mediaType, params, err := mime.ParseMediaType(contentType)
	switch {
	case contentType == "" || (err == nil && mediaType == "application/x-www-form-urlencoded"):
		return stripCredentialPairs(body)
	case err == nil && mediaType == "multipart/form-data" && params["boundary"] != "":
		return stripCredentialParts(body, params["boundary"])
	}
	return body
}

// stripCredentialParts removes the parts of a multipart body whose form field
// name is a credential parameter, keeping every other byte. It splits on the
// delimiter line ("--" + boundary at the start of a line), so both CRLF and a
// bare LF line ending are covered.
func stripCredentialParts(body, boundary string) string {
	sep := "\n--" + boundary
	pieces := strings.Split("\n"+body, sep)
	kept := pieces[:1]
	for _, piece := range pieces[1:] {
		if !isCredentialPart(piece) {
			kept = append(kept, piece)
		}
	}
	return strings.TrimPrefix(strings.Join(kept, sep), "\n")
}

// isCredentialPart reports whether one multipart piece (what follows a
// delimiter, up to the next one) is a form field named as a credential. The
// closing delimiter's piece starts with "--" and is never one.
func isCredentialPart(piece string) bool {
	if strings.HasPrefix(piece, "--") {
		return false
	}
	headerEnd := strings.Index(piece, "\r\n\r\n")
	if lf := strings.Index(piece, "\n\n"); headerEnd < 0 || (lf >= 0 && lf < headerEnd) {
		headerEnd = lf
	}
	if headerEnd < 0 {
		return false
	}
	for _, line := range strings.Split(piece[:headerEnd], "\n") {
		name, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found || !strings.EqualFold(strings.TrimSpace(name), "Content-Disposition") {
			continue
		}
		if _, params, err := mime.ParseMediaType(strings.TrimSpace(value)); err == nil {
			return credentialParams[strings.ToLower(params["name"])]
		}
	}
	return false
}
