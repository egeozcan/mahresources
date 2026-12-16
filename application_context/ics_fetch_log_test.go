package application_context

import (
	"bytes"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// #164: the operator's log line for a failed calendar fetch names the host,
// never the userinfo, path or query of the feed URL.
func TestICSFetchFailureLogOmitsFeedCredential(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	feed := fmt.Sprintf("http://alice:APPPASS@127.0.0.1:%d/private-PATHSECRET/basic.ics?token=QSECRET", port)

	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(log.Writer())

	req, _ := http.NewRequest(http.MethodGet, feed, nil)
	_, err = (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err == nil {
		t.Fatal("expected a transport error")
	}
	logICSFetchFailure(feed, err)
	bad := "http://alice:APPPASS@bad host/\x7f?token=QSECRET"
	_, perr := http.NewRequest(http.MethodGet, bad, nil)
	if perr == nil {
		t.Fatal("expected a parse error")
	}
	logICSFetchFailure(bad, perr)

	out := buf.String()
	for _, secret := range []string{"alice", "APPPASS", "PATHSECRET", "QSECRET"} {
		if strings.Contains(out, secret) {
			t.Errorf("log leaks %s: %s", secret, out)
		}
	}
	if !strings.Contains(out, fmt.Sprintf("http://127.0.0.1:%d", port)) {
		t.Errorf("log names no host: %s", out)
	}
}
