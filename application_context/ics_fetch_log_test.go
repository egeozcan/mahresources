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
	// The operator's entry names the address the host resolved to, taken from
	// the typed refusal; the userinfo, path and query stay out.
	msg := entries[0].Message
	if !strings.HasPrefix(msg, srv.URL+" (resolved ") || !strings.HasSuffix(msg, "): egress refused") ||
		!(strings.Contains(msg, "127.0.0.1") || strings.Contains(msg, "::1")) {
		t.Errorf("audit message = %q, want %q plus the resolved address", msg, srv.URL+" (resolved <addr>): egress refused")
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
	if got := classifyICSFetchFailure(calendarFeedRefused{errors.New("m")}); got != "egress refused" {
		t.Errorf("egress: %q", got)
	}
}

// #164: the text a reader sees for a refused feed is fixed. The policy's own
// message names the requested host, and for a malformed redirect target the
// whole raw target.
func TestICSEgressRefusalErrorTextIsFixed(t *testing.T) {
	ctx := newHostFetchContext(t)
	srv := internalService(t)
	feed := feedWithSecrets(strings.TrimPrefix(srv.URL, "http://"))

	_, _, err := ctx.fetchAndCacheICS(feed, nil)
	if err == nil {
		t.Fatal("expected an egress refusal")
	}
	if err.Error() != "calendar feed refused by the egress policy" {
		t.Errorf("refusal text = %q", err)
	}
}

// #164: a resource-backed feed that cannot be read reports a fixed message, not
// the storage path.
func TestICSResourceFailureTextOmitsStoragePath(t *testing.T) {
	ctx := createBlockTestContext(t)
	buf := captureStdLog(t)

	_, _, err := ctx.fetchICSFromResource(999999)
	if err == nil || err.Error() != "calendar file not found" {
		t.Errorf("missing resource: %v", err)
	}

	loc := "/private/STORAGESECRET/feed.ics"
	res := &models.Resource{Name: "feed", Location: loc}
	if cerr := ctx.db.Create(res).Error; cerr != nil {
		t.Fatal(cerr)
	}
	_, _, err = ctx.fetchICSFromResource(res.ID)
	if err == nil || err.Error() != "calendar file not found" {
		t.Errorf("missing file: %v", err)
	}
	if strings.Contains(err.Error(), "STORAGESECRET") {
		t.Errorf("error leaks storage path: %v", err)
	}
	if !strings.Contains(buf.String(), "STORAGESECRET") {
		t.Errorf("operator log should keep the path: %s", buf.String())
	}
}

// #164: a feed that is fetched but does not parse is reported with a fixed
// message, and the operator log carries a classification, because the parser's
// text can quote feed-supplied names. Neither output may carry the parser's
// own error text or the feed's content.
func TestMalformedICSFeedErrorAndLogAreFixed(t *testing.T) {
	const feedSecret = "FEEDSUPPLIEDSECRET"
	feed := fmt.Sprintf("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nEND:%s\r\nEND:VCALENDAR\r\n", feedSecret)
	_, parserErr := ParseICSEvents([]byte(feed), "c1", time.Now(), time.Now())
	if parserErr == nil {
		t.Fatal("fixture must make the parser fail")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/calendar")
		fmt.Fprint(w, feed)
	}))
	t.Cleanup(srv.Close)

	ctx := newHostFetchContext(t, "127.0.0.1", "::1")
	note := &models.Note{Name: "n"}
	if err := ctx.db.Create(note).Error; err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf(`{"calendars":[{"id":"c1","name":"Feed","color":"#fff","source":{"type":"url","url":%q}}]}`, srv.URL+"/feed.ics")
	block := &models.NoteBlock{NoteID: note.ID, Type: "calendar", Position: "a", Content: []byte(content), State: []byte("{}")}
	if err := ctx.db.Create(block).Error; err != nil {
		t.Fatal(err)
	}

	buf := captureStdLog(t)
	now := time.Now()
	resp, err := ctx.GetCalendarEvents(block.ID, now.Add(-24*time.Hour), now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].Error != "calendar feed is invalid" {
		t.Fatalf("errors = %+v, want the fixed message", resp.Errors)
	}
	for where, out := range map[string]string{"response": resp.Errors[0].Error, "log": buf.String()} {
		if strings.Contains(out, feedSecret) || strings.Contains(out, parserErr.Error()) {
			t.Errorf("%s carries feed or parser text: %q", where, out)
		}
	}
	if !strings.Contains(buf.String(), "failed to parse ICS: malformed feed") {
		t.Errorf("log lacks the classification: %s", buf.String())
	}
}
