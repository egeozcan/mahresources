package api_handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeClientIP struct{ ip string }

func (f fakeClientIP) ClientIP(*http.Request) string { return f.ip }

func TestGenerationRateKeyAuthOffNormalizesIPv6(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil) // no principal on the context
	key := func(ip string) string { return generationRateKey(fakeClientIP{ip}, r) }

	if key("2001:db8:1:2::1") != key("2001:db8:1:2:ffff::9") {
		t.Error("addresses in one /64 must share a key")
	}
	if key("2001:db8:1:2::1") == key("2001:db8:1:3::1") {
		t.Error("different /64s must not share a key")
	}
	if got := key("203.0.113.7"); got != "ip:203.0.113.7" {
		t.Errorf("IPv4 key = %q, want ip:203.0.113.7", got)
	}
	if key("203.0.113.7") == key("203.0.113.8") {
		t.Error("distinct IPv4 addresses must not share a key")
	}
}
