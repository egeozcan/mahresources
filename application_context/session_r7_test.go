package application_context

import (
	"context"
	"errors"
	"testing"
	"time"

	"mahresources/models"

	"gorm.io/gorm"
)

// The cap DELETE can outlast the replacement's ttl. The clock moves on only
// once the eviction has run, so the post-insert expiry check passes and only a
// check after the eviction can notice (R7-3).
func TestLoginRollsBackWhenReplacementExpiresDuringEviction(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	prevMax := maxSessionsPerUser
	maxSessionsPerUser = 1
	t.Cleanup(func() { maxSessionsPerUser = prevMax })
	live := seedRaw(t, ctx, u.ID, 1, "2040-01-01 00:00:00+00:00", "2030-01-01 00:00:00+00:00")

	prev := sessionNow
	base := time.Now()
	calls := 0
	// Reads 1 (stamp) and 2 (pre-eviction check) see the stamp instant; the
	// third (post-eviction check) is an hour on, past the 30 minute ttl.
	sessionNow = func() time.Time {
		calls++
		if calls <= 2 {
			return base
		}
		return base.Add(time.Hour)
	}
	t.Cleanup(func() { sessionNow = prev })

	_, _, _, err := ctx.AuthenticateAndCreateSession("sweep", "password1", 30*time.Minute, "", "")
	if !errors.Is(err, ErrLoginUnavailable) {
		t.Fatalf("err = %v, want ErrLoginUnavailable", err)
	}
	if calls < 3 {
		t.Fatalf("clock read %d times, want a check after the eviction", calls)
	}
	if !sessionExists(ctx, live) {
		t.Fatal("the eviction was not rolled back with the login")
	}
	var n int64
	ctx.db.Model(&models.Session{}).Where("user_id = ?", u.ID).Count(&n)
	if n != 1 {
		t.Fatalf("%d sessions after the rolled-back login, want 1", n)
	}
}

// Until normalisation has succeeded, the cap and the list must rank by instant
// across offsets (to the millisecond), not by raw text (R7-4).
func TestRecencyRanksByInstantWhenNormalisationFailed(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	prevMax := maxSessionsPerUser
	maxSessionsPerUser = 2
	t.Cleanup(func() { maxSessionsPerUser = prevMax })
	exp := "2040-01-01 00:00:00+00:00"
	// 10:00:00.100 UTC (earlier) versus 10:00:00.300 UTC (later); the later
	// one's text starts "00:00:00" and sorts first.
	earlier := seedRaw(t, ctx, u.ID, 1, exp, "2030-01-01 10:00:00.100+00:00")
	later := seedRaw(t, ctx, u.ID, 2, exp, "2030-01-01 00:00:00.300-10:00")

	prev := normalizeSessionTimestampsFn
	normalizeSessionTimestampsFn = func(context.Context, *gorm.DB) error { return errors.New("injected") }
	t.Cleanup(func() { normalizeSessionTimestampsFn = prev })

	stop, cancel := context.WithCancel(context.Background())
	done := ctx.StartExpiredSessionSweep(stop, time.Hour)
	t.Cleanup(func() { cancel(); <-done })
	if sessionTextOrderExact(ctx.db) {
		t.Fatal("text order reported exact after a failed normalisation")
	}

	list, err := ctx.GetSessionsForUser(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != later || list[1].ID != earlier {
		t.Fatalf("list order wrong: %+v", list)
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
