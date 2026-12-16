package plugin_system

import (
	"bufio"
	"errors"
	"mime"
	"net/http"
	"net/textproto"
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
		if lower == "referer" {
			// A Referer repeats the previous page's URL, query string and
			// all, so a csrf_token a stale client put there would reach the
			// plugin through this header.
			values = redactRefererValues(values)
			if len(values) == 0 {
				continue
			}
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

// redactRefererValues strips credential query pairs from Referer values. A
// value that does not parse as a URL is dropped rather than passed on.
func redactRefererValues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		u, err := url.Parse(v)
		if err != nil {
			continue
		}
		out = append(out, RedactedRequestURL(u))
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
//
// Which bodies count is decided by CSRFTokenBodyKind, the predicate the CSRF
// middleware reads the token by. A multipart body whose Content-Type that
// predicate cannot use (no boundary, or parameters that do not parse) is
// withheld whole rather than passed on unread, since it may repeat a token the
// header carried. Any other type (JSON, text) is never rewritten: the
// middleware reads no token from it.
func RedactCredentialBody(contentType, body string) string {
	if body == "" {
		return body
	}
	kind, boundary := CSRFTokenBodyKind(contentType)
	switch {
	case kind == CSRFBodyURLEncoded || contentType == "":
		return stripCredentialPairs(body)
	case kind == CSRFBodyMultipart:
		return stripCredentialParts(body, boundary)
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "multipart/"):
		return ""
	}
	return body
}

// CSRFBodyKind says where in a request body the CSRF token can be carried.
type CSRFBodyKind int

const (
	// CSRFBodyNone: the body carries no token the middleware reads.
	CSRFBodyNone CSRFBodyKind = iota
	// CSRFBodyURLEncoded: a csrf_token field of an urlencoded form.
	CSRFBodyURLEncoded
	// CSRFBodyMultipart: a csrf_token part of a multipart form.
	CSRFBodyMultipart
)

// CSRFTokenBodyKind classifies a request's Content-Type for the CSRF token. It
// is the one predicate both server/csrf.go (where it reads the token from) and
// RedactCredentialBody (what it strips before a plugin sees the body) use, so
// the two cannot disagree. It follows Go's own form parsing: the media type is
// compared case-insensitively, an urlencoded type with malformed parameters
// still counts (net/http parses that body), and a multipart type counts only
// with parameters that parse and name a boundary (the multipart reader needs
// one). The boundary is returned for CSRFBodyMultipart.
func CSRFTokenBodyKind(contentType string) (CSRFBodyKind, string) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter) {
		return CSRFBodyNone, ""
	}
	switch mediaType {
	case "application/x-www-form-urlencoded":
		return CSRFBodyURLEncoded, ""
	case "multipart/form-data":
		if err == nil && params["boundary"] != "" {
			return CSRFBodyMultipart, params["boundary"]
		}
	}
	return CSRFBodyNone, ""
}

// stripCredentialParts removes the parts of a multipart body whose form field
// name is a credential parameter, keeping every other byte. It follows the
// framing and header rules of Go's mime/multipart reader, which is what
// server/csrf.go reads the token with, so a request that authenticates by a
// token in a part is redacted whatever way that part is spelled:
//
//   - a delimiter is a line of "--" + boundary, then optional spaces or tabs,
//     then the body's line ending (the first delimiter fixes it as CRLF or LF),
//     or "--" and the same for the close delimiter. A payload line that only
//     starts with the boundary is not one;
//   - a part's headers are read with net/textproto, so folded headers are
//     unfolded, and the field name is the Content-Disposition name parameter.
//
// A body that cannot be framed this way (no delimiter, no close delimiter) or
// whose part headers do not parse is withheld whole (""), since the structure
// the middleware saw cannot be reproduced and passing it through could leak.
func stripCredentialParts(body, boundary string) string {
	dash := "--" + boundary

	// The first delimiter: a line start (the body start or after a newline).
	first, nl := -1, ""
	for pos := 0; pos < len(body); {
		end := strings.IndexByte(body[pos:], '\n')
		line := body[pos:]
		next := len(body)
		if end >= 0 {
			line = body[pos : pos+end+1]
			next = pos + end + 1
		}
		if strings.HasPrefix(line, dash) {
			rest := strings.TrimLeft(line[len(dash):], " \t")
			if rest == "\r\n" || rest == "\n" {
				first, nl = pos, rest
				break
			}
			if strings.HasPrefix(rest, "--") {
				// The close delimiter before any part: nothing to redact.
				if r := strings.TrimLeft(rest[2:], " \t"); r == "" || r == "\r\n" || r == "\n" {
					return body
				}
			}
		}
		pos = next
	}
	if first < 0 {
		return ""
	}

	var out strings.Builder
	out.WriteString(body[:first])
	start := first // start of the current delimiter line
	for {
		// The delimiter line at start, up to and including its line ending.
		eol := strings.Index(body[start:], nl)
		partStart := start + eol + len(nl)

		// The next delimiter: nl + dash, then padding and a line ending, or "--".
		next, closing := -1, false
		for from := partStart; ; {
			i := strings.Index(body[from:], nl+dash)
			if i < 0 {
				return ""
			}
			i += from
			rest := body[i+len(nl)+len(dash):]
			trimmed := strings.TrimLeft(rest, " \t")
			if strings.HasPrefix(trimmed, "--") {
				if r := strings.TrimLeft(trimmed[2:], " \t"); r == "" || strings.HasPrefix(r, nl) {
					next, closing = i+len(nl), true
					break
				}
			}
			if strings.HasPrefix(trimmed, nl) {
				next = i + len(nl)
				break
			}
			from = i + 1
		}

		credential, ok := partIsCredential(body[partStart:next])
		if !ok {
			return ""
		}
		if !credential {
			out.WriteString(body[start:next])
		}
		if closing {
			out.WriteString(body[next:])
			return out.String()
		}
		start = next
	}
}

// partIsCredential reports whether the part whose header block starts text (it
// runs on through the part's body) is a form field named as a credential, and
// whether its headers parsed at all.
func partIsCredential(text string) (credential, ok bool) {
	hdr, err := textproto.NewReader(bufio.NewReader(strings.NewReader(text))).ReadMIMEHeader()
	if err != nil {
		return false, false
	}
	for _, value := range hdr.Values("Content-Disposition") {
		if _, params, err := mime.ParseMediaType(value); err == nil && credentialParams[strings.ToLower(params["name"])] {
			return true, true
		}
	}
	return false, true
}

// StripCredentialFormFields removes every credential-carrying pair (see
// credentialParams) from a URL-encoded body handed to a plugin. The other
// pairs, empty fields included, stay byte for byte and in order. The names are
// matched after percent-decoding and case-folding, as StripCredentialParams
// does, so "csrf%5Ftoken" and "CSRF_TOKEN" go too. A pair whose name does not
// decode is kept: a form parser skips it, so it names no credential.
//
// The result is built in one buffer no larger than the input, and a body with
// nothing to remove is returned as it came.
func StripCredentialFormFields(body string) string {
	var out strings.Builder
	removed := false
	rest := body
	first := true
	for {
		pair, tail, more := strings.Cut(rest, "&")
		key, _, _ := strings.Cut(pair, "=")
		drop := false
		if k, err := url.QueryUnescape(key); err == nil && credentialParams[strings.ToLower(k)] {
			drop = true
		}
		if drop && !removed {
			removed = true
			out.Grow(len(body))
			consumed := len(body) - len(rest)
			first = consumed == 0
			if !first {
				// Keep the pairs before this one, without the "&" that
				// followed them: kept pairs after it add their own.
				out.WriteString(body[:consumed-1])
			}
		}
		if removed && !drop {
			if !first {
				out.WriteByte('&')
			}
			out.WriteString(pair)
			first = false
		}
		if !more {
			break
		}
		rest = tail
	}
	if !removed {
		return body
	}
	return out.String()
}
