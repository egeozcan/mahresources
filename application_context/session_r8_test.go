package application_context

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"
)

func markNormalised(t *testing.T, ctx *MahresourcesContext) {
	t.Helper()
	if err := normalizeSessionTimestampsOnce(t.Context(), ctx.db); err != nil {
		t.Fatal(err)
	}
	if !sessionTextOrderExact(ctx.db) {
		t.Fatal("normalisation did not mark the handle exact")
	}
}

// A cutoff and an expiry in the same millisecond but different microseconds:
// the row is live, and julianday() cannot tell (R8-8).
func TestCapKeepsRowExpiringMicrosecondsAfterTheCutoff(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	markNormalised(t, ctx)
	base := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	stamp := func(frac string) string { return base.Format("2006-01-02 15:04:05") + frac + "+00:00" }
	a := seedRaw(t, ctx, u.ID, 1, stamp(".123400"), stamp(".000100"))
	b := seedRaw(t, ctx, u.ID, 2, stamp(".123400"), stamp(".000200"))
	keep := seedRaw(t, ctx, u.ID, 3, stamp(".123400"), stamp(".000300"))
	cutoff := base.Add(123200 * time.Microsecond)
	if err := evictSessionsOverCap(ctx.db, true, u.ID, keep, cutoff); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint{a, b, keep} {
		if !sessionExists(ctx, id) {
			t.Fatalf("live session %d deleted below the cap", id)
		}
	}
}

func TestListKeepsRowExpiringMicrosecondsAfterNow(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	markNormalised(t, ctx)
	base := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	stamp := func(frac string) string { return base.Format("2006-01-02 15:04:05") + frac + "+00:00" }
	id := seedRaw(t, ctx, u.ID, 1, stamp(".123400"), stamp(".000100"))
	prev := sessionNow
	sessionNow = func() time.Time { return base.Add(123200 * time.Microsecond) }
	t.Cleanup(func() { sessionNow = prev })
	list, err := ctx.GetSessionsForUser(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != id {
		t.Fatalf("live session missing from list: %+v", list)
	}
}

// A touch that read a stale last_seen_at must not overwrite a newer committed
// one, even when its write lands last (R8-6), and so must not skew the cap.
func TestTouchNeverMovesLastSeenBackwards(t *testing.T) {
	for _, normalised := range []bool{true, false} {
		ctx, u := newSweepTestContext(t)
		if normalised {
			markNormalised(t, ctx)
		}
		prevMax := maxSessionsPerUser
		maxSessionsPerUser = 2
		t.Cleanup(func() { maxSessionsPerUser = prevMax })
		base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
		stamp := func(d time.Duration) string {
			return base.Add(d).Format("2006-01-02 15:04:05.000000") + "+00:00"
		}
		exp := base.Add(48*time.Hour).Format("2006-01-02 15:04:05") + "+00:00"
		a := seedRaw(t, ctx, u.ID, 1, exp, stamp(0))
		b := seedRaw(t, ctx, u.ID, 2, exp, stamp(time.Second))

		t2 := base.Add(10 * time.Second)
		t1 := base.Add(5 * time.Second) // read earlier, written later
		touchSessionLastSeen(ctx.db, normalised, a, t2)
		touchSessionLastSeen(ctx.db, normalised, a, t1)

		if _, _, _, err := ctx.AuthenticateAndCreateSession("sweep", "password1", time.Hour, "", ""); err != nil {
			t.Fatal(err)
		}
		if !sessionExists(ctx, a) {
			t.Fatalf("normalised=%v: the regressed touch got the newer session evicted", normalised)
		}
		if sessionExists(ctx, b) {
			t.Fatalf("normalised=%v: the cap kept the older session", normalised)
		}
	}
}

// The normalisation flag follows the database, not one *gorm.DB value: a
// request-scoped WithContext copy and a transaction see it as the sweep's
// handle does.
func TestSessionTextOrderExactSharedAcrossDerivedHandles(t *testing.T) {
	ctx, _ := newSweepTestContext(t)
	if err := normalizeSessionTimestampsOnce(context.Background(), ctx.db); err != nil {
		t.Fatal(err)
	}
	if !sessionTextOrderExact(ctx.db.WithContext(context.Background())) {
		t.Error("a WithContext copy does not see the normalised flag")
	}
	err := ctx.db.Transaction(func(tx *gorm.DB) error {
		if !sessionTextOrderExact(tx) {
			t.Error("a transaction does not see the normalised flag")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
