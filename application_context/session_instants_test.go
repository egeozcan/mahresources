package application_context

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mahresources/models"
)

// seedSessionText inserts a session whose timestamps are raw driver-style text
// in the given offsets, simulating rows written by an app running in another
// time zone before timestamps were stored in UTC.
func seedSessionText(t *testing.T, ctx *MahresourcesContext, userID uint, n int, expires, seen time.Time, expZone, seenZone *time.Location) uint {
	t.Helper()
	const layout = "2006-01-02 15:04:05.000-07:00"
	err := ctx.db.Exec(
		"INSERT INTO sessions (created_at, updated_at, user_id, token_hash, csrf_token, expires_at, last_seen_at) VALUES (?,?,?,?,?,?,?)",
		"2026-01-01 00:00:00+00:00", "2026-01-01 00:00:00+00:00", userID, fmt.Sprintf("%064d", n), "c",
		expires.In(expZone).Format(layout), seen.In(seenZone).Format(layout)).Error
	if err != nil {
		t.Fatalf("seed raw session: %v", err)
	}
	var id uint
	ctx.db.Raw("SELECT id FROM sessions WHERE token_hash = ?", fmt.Sprintf("%064d", n)).Scan(&id)
	return id
}

func sessionExists(ctx *MahresourcesContext, id uint) bool {
	var n int64
	ctx.db.Model(&models.Session{}).Where("id = ?", id).Count(&n)
	return n == 1
}

// The sweep must compare instants. A row that expires later in real time but
// whose offset-bearing text sorts before the cutoff must survive, and one that
// expired already but whose text sorts after it must go (R3-2).
func TestDeleteExpiredSessionsComparesInstantsAcrossOffsets(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	now := time.Now()
	west := time.FixedZone("west", -10*3600)
	east := time.FixedZone("east", 14*3600)
	liveWest := seedSessionText(t, ctx, u.ID, 1, now.Add(30*time.Minute), now, west, west)
	deadEast := seedSessionText(t, ctx, u.ID, 2, now.Add(-30*time.Minute), now, east, east)
	liveEast := seedSessionText(t, ctx, u.ID, 3, now.Add(30*time.Minute), now, east, east)
	deadWest := seedSessionText(t, ctx, u.ID, 4, now.Add(-30*time.Minute), now, west, west)

	n, err := ctx.DeleteExpiredSessions()
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if n != 2 {
		t.Fatalf("removed %d rows, want 2", n)
	}
	if !sessionExists(ctx, liveWest) || !sessionExists(ctx, liveEast) {
		t.Fatal("a live session was purged because of its stored offset")
	}
	if sessionExists(ctx, deadEast) || sessionExists(ctx, deadWest) {
		t.Fatal("an expired session survived because of its stored offset")
	}

	// The rewritten rows read back as the same instants.
	var got models.Session
	if err := ctx.db.First(&got, liveWest).Error; err != nil {
		t.Fatal(err)
	}
	if d := got.ExpiresAt.Sub(now.Add(30 * time.Minute)); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("normalised expiry drifted by %v", d)
	}
	if _, off := got.ExpiresAt.Zone(); off != 0 {
		t.Fatalf("row not normalised to UTC, offset %d", off)
	}
}

// The batch must seek on the expires_at index rather than scan the table in id
// order (R3-6).
func TestExpiredSessionBatchUsesExpiryIndex(t *testing.T) {
	ctx, _ := newSweepTestContext(t)
	var plan []string
	rows, err := ctx.db.Raw("EXPLAIN QUERY PLAN SELECT id FROM sessions WHERE expires_at <= ? ORDER BY expires_at, id LIMIT ?",
		time.Now().UTC(), expiredSessionBatch).Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	all := strings.Join(plan, "; ")
	if !strings.Contains(all, "idx_sessions_expires_at") || strings.Contains(all, "TEMP B-TREE") {
		t.Fatalf("batch plan does not seek on the expiry index: %s", all)
	}
}

// The cap must rank by instant of last_seen_at and judge expiry by instant,
// whatever offsets the stored text carries (R3-2).
func TestAuthenticateAndCreateSessionCapRanksByInstantAcrossOffsets(t *testing.T) {
	ctx := newAuthTestContext(t)
	prev := maxSessionsPerUser
	maxSessionsPerUser = 3
	t.Cleanup(func() { maxSessionsPerUser = prev })
	u, err := ctx.CreateUser(&UserInput{Username: "offsets", Password: "password1", Role: models.RoleUser})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Now()
	west := time.FixedZone("west", -10*3600)
	east := time.FixedZone("east", 12*3600)
	utc := time.UTC
	exp := now.Add(time.Hour)
	// Newest instant has the smallest text, oldest instant the largest.
	newest := seedSessionText(t, ctx, u.ID, 1, exp, now.Add(-1*time.Minute), utc, west)
	middle := seedSessionText(t, ctx, u.ID, 2, exp, now.Add(-2*time.Minute), utc, utc)
	oldest := seedSessionText(t, ctx, u.ID, 3, exp, now.Add(-3*time.Minute), utc, east)
	// Live by instant although its text sorts before "now" in UTC; it is the
	// least recently seen, so it goes on recency, not expiry.
	expiredByInstant := seedSessionText(t, ctx, u.ID, 4, now.Add(-time.Minute), now.Add(-time.Second), east, utc)

	if _, _, _, err := ctx.AuthenticateAndCreateSession("offsets", "password1", time.Hour, "", ""); err != nil {
		t.Fatalf("login: %v", err)
	}
	if !sessionExists(ctx, newest) || !sessionExists(ctx, middle) {
		t.Fatal("the cap kept the wrong sessions: a more recently seen one was evicted")
	}
	if sessionExists(ctx, oldest) {
		t.Fatal("the least recently seen session survived the cap")
	}
	if sessionExists(ctx, expiredByInstant) {
		t.Fatal("an expired session survived the cap")
	}
}

// Normalisation runs once per process (R4-5): rows legacy-offset text seeded
// after the first sweep are not rewritten by later sweeps, so the routine sweep
// holds no full-table UPDATE, and the one-time step itself advances by id.
func TestRoutineSweepDoesNotRenormalize(t *testing.T) {
	ctx, u := newSweepTestContext(t)
	now := time.Now()
	west := time.FixedZone("west", -10*3600)
	if _, err := ctx.DeleteExpiredSessions(); err != nil { // first sweep: the one-time step
		t.Fatal(err)
	}
	id := seedSessionText(t, ctx, u.ID, 1, now.Add(time.Hour), now, west, west)
	if _, err := ctx.DeleteExpiredSessions(); err != nil {
		t.Fatal(err)
	}
	var raw string
	ctx.db.Raw("SELECT expires_at FROM sessions WHERE id = ?", id).Scan(&raw)
	if strings.HasSuffix(raw, "+00:00") {
		t.Fatalf("a later sweep rewrote a row (%s); normalisation must not rerun", raw)
	}
	// The explicit step still converts it, across more rows than one batch.
	for i := 2; i < expiredSessionBatch+4; i++ {
		seedSessionText(t, ctx, u.ID, i, now.Add(time.Hour), now, west, west)
	}
	if err := normalizeSessionTimestamps(context.Background(), ctx.db); err != nil {
		t.Fatal(err)
	}
	var left int64
	ctx.db.Raw("SELECT COUNT(*) FROM sessions WHERE expires_at NOT LIKE '%+00:00' OR last_seen_at NOT LIKE '%+00:00'").Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left unnormalised across batches", left)
	}
}
