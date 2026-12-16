package server

import (
	"fmt"
	"testing"
	"time"
)

func newTestRejectedLoginAudit(clock *time.Time) *rejectedLoginAudit {
	a := newRejectedLoginAudit()
	a.now = func() time.Time { return *clock }
	return a
}

func TestRejectedLoginAuditFoldsRepeatsWithinWindow(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	a := newTestRejectedLoginAudit(&now)
	if !a.decide("1.2.3.4", "bob").Write {
		t.Fatal("first refusal must be written")
	}
	for i := 0; i < 49; i++ {
		if a.decide("1.2.3.4", "bob").Write {
			t.Fatalf("refusal %d inside the window was written", i+2)
		}
	}
	if !a.decide("1.2.3.5", "bob").Write || !a.decide("1.2.3.4", "alice").Write {
		t.Fatal("a different address or username has its own row")
	}
	now = now.Add(rejectedLoginWindow)
	d := a.decide("1.2.3.4", "bob")
	if !d.Write || d.SuppressedSinceLastEntry != 49 {
		t.Fatalf("after the window: %+v", d)
	}
	msg, details := rejectedLoginRow(d)
	if details["suppressedSinceLastEntry"] != 49 || msg != "Rejected login (49 more for this username and address folded in)" {
		t.Fatalf("row: %q %v", msg, details)
	}
	if again := a.decide("1.2.3.4", "bob"); again.Write {
		t.Fatal("the new window starts with one row")
	}
}

func TestRejectedLoginAuditGlobalCapReportsOnNextRow(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	a := newTestRejectedLoginAudit(&now)
	written := 0
	for i := 0; i < rejectedLoginGlobalCap+25; i++ {
		if a.decide("9.9.9.9", fmt.Sprintf("u%d", i)).Write {
			written++
		}
	}
	if written != rejectedLoginGlobalCap {
		t.Fatalf("wrote %d rows, want %d", written, rejectedLoginGlobalCap)
	}
	now = now.Add(rejectedLoginWindow)
	d := a.decide("9.9.9.9", "fresh")
	if !d.Write || d.SuppressedElsewhere != 25 {
		t.Fatalf("next row: %+v", d)
	}
	if a.decide("9.9.9.9", "fresh2").SuppressedElsewhere != 0 {
		t.Fatal("the global count is reported once")
	}
}

func TestRejectedLoginAuditBoundsKeyTable(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	a := newTestRejectedLoginAudit(&now)
	for i := 0; i < rejectedLoginMaxKeys; i++ {
		a.keys[fmt.Sprintf("k%d", i)] = &rejectedLoginKeyState{windowStart: now}
	}
	if a.decide("1.1.1.1", "new").Write {
		t.Fatal("a full table must fold new pairs into the global count")
	}
	if len(a.keys) != rejectedLoginMaxKeys || a.globalSuppressed != 1 {
		t.Fatalf("keys=%d globalSuppressed=%d", len(a.keys), a.globalSuppressed)
	}
	now = now.Add(rejectedLoginWindow)
	d := a.decide("1.1.1.1", "new")
	if !d.Write || d.SuppressedElsewhere != 1 || len(a.keys) != 1 {
		t.Fatalf("after expiry: %+v keys=%d", d, len(a.keys))
	}
}
