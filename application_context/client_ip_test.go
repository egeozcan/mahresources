package application_context

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func clientIPReq(remote string, hdr map[string]string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestClientIP_TrustGating(t *testing.T) {
	both := map[string]string{"X-Forwarded-For": "10.9.9.9", "X-Real-IP": "10.8.8.8"}
	cases := []struct {
		name  string
		req   *http.Request
		trust bool
		want  string
	}{
		{"untrusted ignores headers", clientIPReq("203.0.113.7:5555", both), false, "203.0.113.7"},
		{"trusted uses XFF", clientIPReq("203.0.113.7:5555", both), true, "10.9.9.9"},
		{"untrusted ipv6", clientIPReq("[2001:db8::1]:443", both), false, "2001:db8::1"},
		{"trusted no XFF falls back to peer", clientIPReq("203.0.113.7:5555", nil), true, "203.0.113.7"},
	}
	for _, c := range cases {
		if got := ClientIP(c.req, c.trust); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}

	junk := clientIPReq("203.0.113.7:1", map[string]string{"X-Forwarded-For": strings.Repeat("a", 60)})
	if got := ClientIP(junk, true); got != "203.0.113.7" {
		t.Errorf("unparseable XFF must fall back to the peer, got %q", got)
	}
	// Proxies such as Azure Application Gateway append the client as ip:port.
	for xff, want := range map[string]string{
		"1.2.3.4:5678":       "1.2.3.4",
		"[2001:db8::1]:443":  "2001:db8::1",
		"evil.example:80":    "203.0.113.7",
		"6.6.6.6, garbage:1": "203.0.113.7",
	} {
		r := clientIPReq("203.0.113.7:1", map[string]string{"X-Forwarded-For": xff})
		if got := ClientIP(r, true); got != want {
			t.Errorf("XFF %q: got %q want %q", xff, got, want)
		}
	}
	multi := clientIPReq("203.0.113.7:1", map[string]string{"X-Forwarded-For": "6.6.6.6, 10.9.9.9"})
	if got := ClientIP(multi, true); got != "10.9.9.9" {
		t.Errorf("rightmost XFF entry expected, got %q", got)
	}

	r := clientIPReq("203.0.113.7:5555", both)
	if got := (&MahresourcesContext{}).ClientIP(r); got != "203.0.113.7" {
		t.Errorf("nil Config must mean trust off, got %q", got)
	}
	trusted := &MahresourcesContext{Config: &MahresourcesConfig{TrustProxyHeaders: true}}
	if got := trusted.ClientIP(r); got != "10.9.9.9" {
		t.Errorf("trusted ctx got %q", got)
	}
}

func TestRateLimitAddress(t *testing.T) {
	cases := map[string]string{
		"192.0.2.9":                 "192.0.2.9",
		"::ffff:192.0.2.9":          "192.0.2.9",
		"2001:db8:1:2::1":           "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff::9": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":           "2001:db8:1:3::/64",
		"fe80::1%eth0":              "fe80::/64",
		"not-an-ip":                 "not-an-ip",
	}
	for in, want := range cases {
		if got := RateLimitAddress(in); got != want {
			t.Errorf("RateLimitAddress(%q) = %q, want %q", in, got, want)
		}
	}
}
