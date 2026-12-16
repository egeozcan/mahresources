package application_context

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"mahresources/models"
)

// captureStdLog redirects the process logger into a buffer and restores the
// writer and flags when the test ends.
func captureStdLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	oldW, oldF := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() {
		log.SetOutput(oldW)
		log.SetFlags(oldF)
	})
	return &buf
}

var icsFeedSecrets = []string{"alice", "APPPASS", "PATHSECRET", "QSECRET", "LOCSECRET"}

func assertNoICSSecret(t *testing.T, where, out string) {
	t.Helper()
	for _, secret := range icsFeedSecrets {
		if strings.Contains(out, secret) {
			t.Errorf("%s leaks %s: %s", where, secret, out)
		}
	}
}

func feedWithSecrets(hostport string) string {
	return fmt.Sprintf("http://alice:APPPASS@%s/private-PATHSECRET/basic.ics?token=QSECRET", hostport)
}

// #164: the operator's log line for a failed calendar fetch names the scheme
// and host and a classified reason, never the userinfo, path, query or raw
// error text of the feed URL.
func TestICSFetchFailureLogOmitsFeedCredential(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hostport := ln.Addr().String()
	_ = ln.Close()
	feed := feedWithSecrets(hostport)

	buf := captureStdLog(t)
	ctx := newHostFetchContext(t, "127.0.0.1", "::1")

	if _, _, err := ctx.fetchAndCacheICS(feed, nil); err == nil {
		t.Fatal("expected a transport error")
	} else if err.Error() != "calendar feed unreachable" {
		t.Errorf("user-facing error changed: %q", err)
	}
	out := buf.String()
	assertNoICSSecret(t, "log", out)
	if !strings.Contains(out, "http://"+hostport+" failed: transport error") {
		t.Errorf("log lacks host and reason: %s", out)
	}
}

// A failed refresh of a stale cache entry serves the cached data and logs the
// failure without the URL.
func TestICSStaleRefreshFailureLogOmitsFeedCredential(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hostport := ln.Addr().String()
	_ = ln.Close()
	feed := feedWithSecrets(hostport)

	buf := captureStdLog(t)
	ctx := newHostFetchContext(t, "127.0.0.1", "::1")
	ctx.Config.ICSCacheTTL = time.Nanosecond
	ctx.icsCache.Set(feed, []byte("BEGIN:VCALENDAR"), "", "")
	time.Sleep(5 * time.Millisecond)

	content, _, err := ctx.fetchICSFromURL(feed)
	if err != nil || string(content) != "BEGIN:VCALENDAR" {
		t.Fatalf("stale data not served: %q, %v", content, err)
	}
	out := buf.String()
	assertNoICSSecret(t, "log", out)
	if !strings.Contains(out, "using cached data") || !strings.Contains(out, "http://"+hostport) ||
		!strings.Contains(out, "transport error") {
		t.Errorf("stale refresh log lacks host or reason: %s", out)
	}
}

// An egress refusal writes an audit entry with the feed's scheme and host and
// the reason, not the URL or userinfo password.
func TestICSEgressRefusalAuditOmitsFeedCredential(t *testing.T) {
	buf := captureStdLog(t)
	ctx := newHostFetchContext(t)
	srv := internalService(t)
	feed := feedWithSecrets(strings.TrimPrefix(srv.URL, "http://"))

	if _, _, err := ctx.fetchAndCacheICS(feed, nil); err == nil {
		t.Fatal("expected an egress refusal")
	}
	assertNoICSSecret(t, "log", buf.String())

	var entries []models.LogEntry
	if err := ctx.db.Where("entity_name = ?", "Calendar fetch refused").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 audit entry, got %d", len(entries))
	}
	want := srv.URL + ": egress refused"
	if entries[0].Message != want {
		t.Errorf("audit message = %q, want %q", entries[0].Message, want)
	}
	assertNoICSSecret(t, "audit entry", entries[0].Message+string(entries[0].Details))
}

// A redirect failure, including a Location Go cannot parse (whose error text
// quotes the Location value), is logged by class only.
func TestICSRedirectFailureLogOmitsFeedCredential(t *testing.T) {
	cases := []struct{ name, location, reason string }{
		{"non-http scheme", "gopher://alice:APPPASS@example.com/LOCSECRET", "redirect refused"},
		{"unparseable location", "http://alice:APPPASS@bad host/LOCSECRET", "transport error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", tc.location)
				w.WriteHeader(http.StatusFound)
			}))
			t.Cleanup(srv.Close)
			buf := captureStdLog(t)
			ctx := newHostFetchContext(t, "127.0.0.1", "::1")
			feed := feedWithSecrets(strings.TrimPrefix(srv.URL, "http://"))

			if _, _, err := ctx.fetchAndCacheICS(feed, nil); err == nil {
				t.Fatal("expected a redirect failure")
			}
			out := buf.String()
			assertNoICSSecret(t, "log", out)
			if !strings.Contains(out, srv.URL+" failed: "+tc.reason) {
				t.Errorf("want reason %q: %s", tc.reason, out)
			}
		})
	}
}

func TestClassifyICSFetchFailure(t *testing.T) {
	if got := classifyICSFetchFailure(icsStatusError{503}); got != "HTTP status 503" {
		t.Errorf("status: %q", got)
	}
	if got := classifyICSFetchFailure(fmt.Errorf("x: %w", errICSRedirectBlocked)); got != "redirect refused" {
		t.Errorf("redirect: %q", got)
	}
	if got := classifyICSFetchFailure(&neturl.Error{Op: "parse", URL: "http://u:p@h/\x7f", Err: errors.New("bad")}); got != "bad URL" {
		t.Errorf("parse: %q", got)
	}
	if got := classifyICSFetchFailure(calendarFeedUnreachable{context.DeadlineExceeded}); got != "timeout" {
		t.Errorf("timeout: %q", got)
	}
	if got := classifyICSFetchFailure(calendarFeedRefused{"m"}); got != "egress refused" {
		t.Errorf("egress: %q", got)
	}
}
