package server

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"

	"mahresources/models"
)

// An account refused for its stored role is logged once per interval, not on
// every request it makes (the recheck would double that again).
func TestInvalidAccountRefusalIsLoggedOncePerInterval(t *testing.T) {
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })

	now := time.Unix(2_000_000, 0)
	prevClock := refusedAccountLogClock
	refusedAccountLogClock = func() time.Time { return now }
	t.Cleanup(func() { refusedAccountLogClock = prevClock })
	refusedAccountLogged.Clear()

	bad := &models.User{ID: 77, Username: "bad", Role: "viewer"}
	other := &models.User{ID: 78, Username: "other", Role: ""}
	for i := 0; i < 5; i++ {
		if acceptAccountRole(bad) {
			t.Fatal("an invalid role was accepted")
		}
	}
	acceptAccountRole(other)
	if n := strings.Count(buf.String(), "refusing account 77"); n != 1 {
		t.Fatalf("account 77 logged %d times, want 1:\n%s", n, buf.String())
	}
	if n := strings.Count(buf.String(), "refusing account 78"); n != 1 {
		t.Fatalf("account 78 logged %d times, want 1", n)
	}

	now = now.Add(refusedAccountLogInterval)
	acceptAccountRole(bad)
	if n := strings.Count(buf.String(), "refusing account 77"); n != 2 {
		t.Fatalf("after the interval account 77 logged %d times, want 2", n)
	}
}
