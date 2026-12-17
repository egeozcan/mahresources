package application_context

import (
	"context"
	"errors"
	"testing"
	"time"

	"mahresources/models"
)

// Legacy rows whose activity falls in one millisecond under different offsets
// must rank by true order once the background normalisation has run (R6-8, R8-5):
// raw text says the -10:00 row is older, the instants say it is newer.
func TestStartExpiredSessionSweepNormalisesInBackgroundSoCapRanksExactly(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	prev := maxSessionsPerUser
	maxSessionsPerUser = 2
	t.Cleanup(func() { maxSessionsPerUser = prev })
	exp := "2040-01-01 00:00:00+00:00"
	// 10:00:00.1234 UTC (earlier) versus 10:00:00.1236 UTC (later, but its text
	// starts "00:00:00" and sorts first).
	earlier := seedRaw(t, ctx, u.ID, 1, exp, "2030-01-01 10:00:00.1234+00:00")
	later := seedRaw(t, ctx, u.ID, 2, exp, "2030-01-01 00:00:00.1236-10:00")

	stop, cancel := context.WithCancel(context.Background())
	done := ctx.StartExpiredSessionSweep(stop, time.Hour)
	t.Cleanup(func() { cancel(); <-done })

	for deadline := time.Now().Add(5 * time.Second); !sessionTextOrderExact(ctx.db); {
		if time.Now().After(deadline) {
			t.Fatal("background normalisation never completed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	var left int64
	ctx.db.Raw("SELECT COUNT(*) FROM sessions WHERE last_seen_at NOT LIKE '%+00:00'").Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows still carry a legacy offset after normalisation", left)
	}
	if _, _, _, err := ctx.AuthenticateAndCreateSession("sweep", "password1", time.Hour, "", ""); err != nil {
		t.Fatal(err)
	}
	if !sessionExists(ctx, later) {
		t.Fatal("the cap evicted the more recently used session")
	}
	if sessionExists(ctx, earlier) {
		t.Fatal("the cap kept the less recently used session")
	}
}

// The stamp is taken after the user-management lock is held (R6-9). With one
// pooled connection, a query from inside the clock hook blocks exactly when a
// transaction is open.
func TestLoginStampsSessionUnderTheLock(t *testing.T) {
	ctx, _ := newSweepTestContext(t)
	var inTx []bool
	prev := sessionNow
	sessionNow = func() time.Time {
		c, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		err := ctx.db.WithContext(c).Exec("SELECT 1").Error
		inTx = append(inTx, err != nil)
		return time.Now()
	}
	t.Cleanup(func() { sessionNow = prev })

	if _, _, _, err := ctx.AuthenticateAndCreateSession("sweep", "password1", time.Hour, "", ""); err != nil {
		t.Fatal(err)
	}
	if len(inTx) == 0 {
		t.Fatal("the clock hook never ran")
	}
	// The first read stamps; every later read is the expiry check, also locked.
	for i, held := range inTx {
		if !held {
			t.Fatalf("clock read %d ran outside the login transaction", i)
		}
	}
}

// A replacement that is already expired when the cap runs must roll the login
// back instead of evicting a live session (R6-9).
func TestLoginDoesNotEvictForAnAlreadyExpiredReplacement(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	prevMax := maxSessionsPerUser
	maxSessionsPerUser = 1
	t.Cleanup(func() { maxSessionsPerUser = prevMax })
	live := seedRaw(t, ctx, u.ID, 1, "2040-01-01 00:00:00+00:00", "2030-01-01 00:00:00+00:00")

	prev := sessionNow
	calls := 0
	base := time.Now()
	// First read stamps the session; every later read is an hour on, past a
	// 30 minute ttl, as if the lock wait had outlasted it.
	sessionNow = func() time.Time {
		calls++
		if calls == 1 {
			return base
		}
		return base.Add(time.Hour)
	}
	t.Cleanup(func() { sessionNow = prev })

	_, _, _, err := ctx.AuthenticateAndCreateSession("sweep", "password1", 30*time.Minute, "", "")
	if !errors.Is(err, ErrLoginUnavailable) {
		t.Fatalf("err = %v, want ErrLoginUnavailable", err)
	}
	if !sessionExists(ctx, live) {
		t.Fatal("a live session was evicted for a replacement that was already expired")
	}
	var n int64
	ctx.db.Model(&models.Session{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 1 {
		t.Fatalf("%d sessions after the rolled-back login, want 1", n)
	}
}
